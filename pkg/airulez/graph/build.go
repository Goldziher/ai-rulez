package graph

import (
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

// Default limits of a build.
const (
	DefaultMaxNodes       = 50000
	DefaultMaxEdges       = 200000
	DefaultMaxDiagnostics = 20000
)

// Options configure Build. A zero limit selects its default; a negative one is
// refused.
//
// Experimental.
type Options struct {
	// MaxNodes bounds the nodes of the graph.
	MaxNodes int
	// MaxEdges bounds the edges of the graph.
	MaxEdges int
	// MaxDiagnostics bounds the diagnostics of the graph.
	MaxDiagnostics int
	// Files lists the files of the repository, root-relative and slash separated.
	// With it the graph records the files each glob-scoped item applies to and
	// reports globs that match none; without it only the globs are recorded.
	Files []string
}

// Build builds the graph of a scan. The error is for a nil result, a negative
// limit or a file that is not a root-relative path; a finding about the
// configuration is a Diagnostic.
//
// Experimental.
func Build(res *content.Result, opts Options) (*Graph, error) {
	if res == nil {
		return nil, oops.Errorf("build graph: no scan result")
	}
	if opts.MaxNodes < 0 || opts.MaxEdges < 0 || opts.MaxDiagnostics < 0 {
		return nil, oops.Errorf("build graph: a limit is negative")
	}
	files, err := cleanFiles(opts.Files)
	if err != nil {
		return nil, err
	}
	b := newBuilder(res, opts, files)
	b.scopes()
	b.itemNodes()
	b.imports()
	b.skills()
	b.shadowing()
	b.exclusions()
	b.frontmatterConflicts()
	b.appliesTo()
	b.unreachable()
	b.passScan()
	return b.finish(), nil
}

// cleanFiles validates, normalizes and sorts the files of the repository.
func cleanFiles(files []string) ([]string, error) {
	if files == nil {
		return nil, nil
	}
	out := make([]string, 0, len(files))
	for _, f := range files {
		clean := path.Clean(strings.ReplaceAll(f, "\\", "/"))
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			return nil, oops.With("file", f).Errorf("build graph: the file is not a root-relative path")
		}
		out = append(out, clean)
	}
	sort.Strings(out)
	return slices.Compact(out), nil
}

type builder struct {
	res    *content.Result
	files  []string
	given  bool
	max    map[Limit]int
	skips  map[Limit]int
	items  []content.Item
	byPath map[string]int
	nodes  map[string]Node
	edges  map[string]Edge
	diags  []Diagnostic
	// seen holds the keys of findings that must be reported once.
	seen map[string]bool
}

func newBuilder(res *content.Result, opts Options, files []string) *builder {
	pick := func(v, d int) int {
		if v == 0 {
			return d
		}
		return v
	}
	items := slices.Clone(res.Items)
	sort.SliceStable(items, func(i, j int) bool { return items[i].Path < items[j].Path })
	byPath := make(map[string]int, len(items))
	for i := range items {
		byPath[items[i].Path] = i
	}
	return &builder{
		res: res, files: files, given: files != nil,
		max: map[Limit]int{
			LimitNodes:       pick(opts.MaxNodes, DefaultMaxNodes),
			LimitEdges:       pick(opts.MaxEdges, DefaultMaxEdges),
			LimitDiagnostics: pick(opts.MaxDiagnostics, DefaultMaxDiagnostics),
		},
		skips: map[Limit]int{}, items: items, byPath: byPath,
		nodes: map[string]Node{}, edges: map[string]Edge{}, seen: map[string]bool{},
	}
}

func scopeID(dir string) string                 { return "scope:" + dir }
func itemID(p string) string                    { return "item:" + p }
func fileID(p string) string                    { return "file:" + p }
func toolID(name string) string                 { return "tool:" + name }
func edgeID(k EdgeKind, from, to string) string { return string(k) + ":" + from + "->" + to }

// addNode adds n unless a node of that ID exists or the limit is reached; it
// reports whether the node is in the graph.
func (b *builder) addNode(n Node) bool {
	if _, ok := b.nodes[n.ID]; ok {
		return true
	}
	if len(b.nodes) >= b.max[LimitNodes] {
		b.skips[LimitNodes]++
		return false
	}
	b.nodes[n.ID] = n
	return true
}

// addEdge adds an edge between two nodes of the graph and returns its ID. A
// duplicate is not added twice; an edge past the limit or onto a node that was
// cut is counted as skipped.
func (b *builder) addEdge(e Edge) string {
	e.ID = edgeID(e.Kind, e.From, e.To)
	if _, ok := b.edges[e.ID]; ok {
		return e.ID
	}
	_, hasFrom := b.nodes[e.From]
	_, hasTo := b.nodes[e.To]
	if !hasFrom || !hasTo || len(b.edges) >= b.max[LimitEdges] {
		b.skips[LimitEdges]++
		return e.ID
	}
	b.edges[e.ID] = e
	return e.ID
}

func (b *builder) addDiag(d Diagnostic) {
	if len(b.diags) >= b.max[LimitDiagnostics] {
		b.skips[LimitDiagnostics]++
		return
	}
	b.diags = append(b.diags, d)
}

// once runs report the first time key is seen.
func (b *builder) once(key string, report func()) {
	if b.seen[key] {
		return
	}
	b.seen[key] = true
	report()
}

// full reports whether every bound that grows with pair counts is reached, so a
// quadratic loop can stop.
func (b *builder) full() bool {
	return len(b.diags) >= b.max[LimitDiagnostics] && len(b.edges) >= b.max[LimitEdges]
}

// pathNode returns the ID of the node for a repository file: the item at the
// path, else a file node, which is added.
func (b *builder) pathNode(p string) string {
	if _, ok := b.byPath[p]; ok {
		return itemID(p)
	}
	b.addNode(Node{ID: fileID(p), Type: NodeFile, Path: p})
	return fileID(p)
}

func (b *builder) scopes() {
	dirs := map[string]bool{}
	for i := range b.items {
		dirs[b.items[i].Dir] = true
	}
	ordered := make([]string, 0, len(dirs))
	for d := range dirs {
		ordered = append(ordered, d)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if di, dj := depth(ordered[i]), depth(ordered[j]); di != dj {
			return di < dj
		}
		return ordered[i] < ordered[j]
	})
	for _, d := range ordered {
		b.addNode(Node{ID: scopeID(d), Type: NodeScope, Path: d})
	}
	for _, d := range ordered {
		if d == content.RootDir {
			continue
		}
		for p := parentDir(d); ; p = parentDir(p) {
			if dirs[p] {
				b.addEdge(Edge{Kind: EdgeParentScope, From: scopeID(d), To: scopeID(p)})
				break
			}
			if p == content.RootDir {
				break
			}
		}
	}
}

func (b *builder) itemNodes() {
	for i := range b.items {
		it := &b.items[i]
		n := Node{
			ID: itemID(it.Path), Type: NodeItem, Path: it.Path, Name: it.Load.Name, Kind: it.Kind, Format: it.Format,
			Activation: it.Load.Activation, ScopeKind: it.Load.Scope.Kind, Globs: slices.Clone(it.Load.Scope.Globs),
		}
		if b.addNode(n) {
			b.addEdge(Edge{Kind: EdgeContains, From: scopeID(it.Dir), To: n.ID})
		}
	}
}

func (b *builder) exclusions() {
	for i := range b.items {
		it := &b.items[i]
		for _, name := range it.Load.Exclusions {
			if b.addNode(Node{ID: toolID(name), Type: NodeTool, Path: name}) {
				b.addEdge(Edge{Kind: EdgeExcludedFor, From: itemID(it.Path), To: toolID(name)})
			}
		}
	}
}

// passScan carries the problems and limits of the scan into the diagnostics.
func (b *builder) passScan() {
	for i := range b.items {
		it := &b.items[i]
		for _, p := range it.Problems {
			if p.Code == content.ProblemUnresolvedImport {
				continue
			}
			b.addDiag(Diagnostic{Code: CodeScanProblem, Severity: SeverityWarning, Node: itemID(it.Path), Message: problemText(p)})
		}
	}
	for _, p := range b.res.Problems {
		b.addDiag(Diagnostic{Code: CodeScanProblem, Severity: SeverityWarning, Message: problemText(p), Related: []string{p.Path}})
	}
	for _, l := range b.res.Limits {
		b.addDiag(Diagnostic{
			Code: CodeScanTruncated, Severity: SeverityWarning,
			Message: "the scan was cut by " + string(l.Limit) + "; the graph describes the items that were kept",
		})
	}
}

func problemText(p content.Problem) string {
	text := string(p.Code) + ": " + p.Path
	if p.Detail != "" {
		text += ": " + p.Detail
	}
	return text
}

// finish orders the graph and reports what was cut.
func (b *builder) finish() *Graph {
	g := &Graph{
		SchemaVersion: SchemaVersion, Nodes: make([]Node, 0, len(b.nodes)), Edges: make([]Edge, 0, len(b.edges)),
		Diagnostics: b.diags, ScanTruncated: b.res.Truncated, FilesGiven: b.given,
		items: make(map[string]content.Item, len(b.items)),
	}
	for _, n := range b.nodes {
		g.Nodes = append(g.Nodes, n)
	}
	for _, e := range b.edges {
		g.Edges = append(g.Edges, e)
	}
	for i := range b.items {
		g.items[itemID(b.items[i].Path)] = b.items[i]
	}
	sort.Slice(g.Nodes, func(i, j int) bool { return g.Nodes[i].ID < g.Nodes[j].ID })
	sort.Slice(g.Edges, func(i, j int) bool { return g.Edges[i].ID < g.Edges[j].ID })
	sortDiagnostics(g.Diagnostics)
	if g.Diagnostics == nil {
		g.Diagnostics = []Diagnostic{}
	}
	for _, l := range []Limit{LimitDiagnostics, LimitEdges, LimitNodes} {
		if b.skips[l] > 0 {
			g.Truncated = true
			g.Limits = append(g.Limits, LimitHit{Limit: l, Max: b.max[l], Skipped: b.skips[l]})
		}
	}
	return g
}

func sortDiagnostics(ds []Diagnostic) {
	sort.SliceStable(ds, func(i, j int) bool {
		a, b := ds[i], ds[j]
		switch {
		case a.Node != b.Node:
			return a.Node < b.Node
		case a.Code != b.Code:
			return a.Code < b.Code
		case a.Edge != b.Edge:
			return a.Edge < b.Edge
		}
		return a.Message < b.Message
	})
}

// depth is the number of directories in dir; the root has none.
func depth(dir string) int {
	if dir == content.RootDir || dir == "" {
		return 0
	}
	return strings.Count(dir, "/") + 1
}

// parentDir is the directory above dir; the root is its own parent.
func parentDir(dir string) string {
	if dir == content.RootDir || dir == "" {
		return content.RootDir
	}
	return path.Dir(dir)
}

// isAncestor reports whether far is dir near or a directory above it.
func isAncestor(far, near string) bool {
	return far == content.RootDir || far == near || strings.HasPrefix(near, far+"/")
}
