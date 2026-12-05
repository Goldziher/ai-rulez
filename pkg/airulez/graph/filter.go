package graph

import (
	"path"
	"slices"
	"strings"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

// Filter narrows a graph to the part a reader asked about. The zero Filter keeps
// everything; every field that is set narrows the result further.
//
// Experimental.
type Filter struct {
	// Kinds keeps the items of these kinds.
	Kinds []content.Kind
	// Scope keeps the scopes at or below this directory and their items; "" and "."
	// mean the whole repository.
	Scope string
	// Path keeps what loads for this root-relative file, see Graph.Subgraph.
	Path string
	// OnlyDiagnostics keeps the nodes a diagnostic is about, with the scopes above
	// them.
	OnlyDiagnostics bool
}

func (f Filter) none() bool {
	return len(f.Kinds) == 0 && (f.Scope == "" || path.Clean(f.Scope) == content.RootDir) && f.Path == "" && !f.OnlyDiagnostics
}

// Filter returns the part of the graph f selects: the matching items, the scopes
// that own them and those above, the files and tools they point to, the edges
// between the kept nodes and the diagnostics about them. Diagnostics about the
// graph as a whole stay. The result answers the same queries as g and keeps its
// header (limits, truncation); with no filter set it is g itself.
//
// Experimental.
func (g *Graph) Filter(f Filter) (*Graph, error) {
	if f.none() {
		return g, nil
	}
	sub, err := g.pathSet(f.Path)
	if err != nil {
		return nil, err
	}
	scope := path.Clean(cmpOr(f.Scope, content.RootDir))
	diagNodes := g.diagnosticNodes()

	keep := map[string]bool{}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Type == NodeItem && g.wantItem(n, f, scope, sub, diagNodes) {
			keep[n.ID] = true
		}
	}
	g.keepScopes(keep, f, scope, sub, diagNodes)
	g.keepNeighbours(keep, f, sub, diagNodes)
	return g.restrictTo(keep), nil
}

// pathSet returns the IDs of the nodes that load for file, or nil when no file is given.
func (g *Graph) pathSet(file string) (map[string]bool, error) {
	if file == "" {
		return nil, nil
	}
	sg, err := g.Subgraph(file)
	if err != nil {
		return nil, oops.Wrapf(err, "filter graph")
	}
	return idSet(sg.Scopes, sg.Loaded, sg.Offered, sg.Imported), nil
}

// restrictTo copies g with only the kept nodes, the edges between them and the
// diagnostics about them or about the graph as a whole.
func (g *Graph) restrictTo(keep map[string]bool) *Graph {
	out := &Graph{
		SchemaVersion: g.SchemaVersion, Truncated: g.Truncated, Limits: slices.Clone(g.Limits),
		ScanTruncated: g.ScanTruncated, FilesGiven: g.FilesGiven, items: g.items,
		Nodes: []Node{}, Edges: []Edge{}, Diagnostics: []Diagnostic{},
	}
	for i := range g.Nodes {
		if keep[g.Nodes[i].ID] {
			out.Nodes = append(out.Nodes, g.Nodes[i])
		}
	}
	keptEdges := map[string]bool{}
	for i := range g.Edges {
		e := &g.Edges[i]
		if keep[e.From] && keep[e.To] {
			out.Edges = append(out.Edges, *e)
			keptEdges[e.ID] = true
		}
	}
	for i := range g.Diagnostics {
		d := &g.Diagnostics[i]
		if (d.Node == "" && d.Edge == "") || keep[d.Node] || keptEdges[d.Edge] {
			out.Diagnostics = append(out.Diagnostics, *d)
		}
	}
	return out
}

func cmpOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func idSet(lists ...[]string) map[string]bool {
	out := map[string]bool{}
	for _, l := range lists {
		for _, id := range l {
			out[id] = true
		}
	}
	return out
}

func inSubtree(dir, root string) bool {
	return root == content.RootDir || dir == root || strings.HasPrefix(dir, root+"/")
}

func (g *Graph) wantItem(n *Node, f Filter, scope string, sub, diagNodes map[string]bool) bool {
	if len(f.Kinds) > 0 && !slices.Contains(f.Kinds, n.Kind) {
		return false
	}
	if !inSubtree(g.items[n.ID].Load.Scope.Dir, scope) {
		return false
	}
	if sub != nil && !sub[n.ID] {
		return false
	}
	return !f.OnlyDiagnostics || diagNodes[n.ID]
}

// keepScopes keeps the scopes in the subtree (and on the path): all of them, or
// when the items were narrowed, those that own a kept item or are about by a
// diagnostic and the ones above them.
func (g *Graph) keepScopes(keep map[string]bool, f Filter, scope string, sub, diagNodes map[string]bool) {
	narrow := len(f.Kinds) > 0 || f.OnlyDiagnostics
	parent, owner := g.scopeLinks(keep)
	allowed := func(n *Node) bool {
		return n.Type == NodeScope && inSubtree(n.Path, scope) && (sub == nil || sub[n.ID])
	}
	var kept []string
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if allowed(n) && (!narrow || owner[n.ID] || diagNodes[n.ID]) {
			kept = append(kept, n.ID)
		}
	}
	for _, id := range kept {
		keep[id] = true
		g.keepAncestors(keep, parent, id, allowed)
	}
}

// scopeLinks maps each scope to its parent and marks the scopes that own a kept item.
func (g *Graph) scopeLinks(keep map[string]bool) (parent map[string]string, owner map[string]bool) {
	parent = map[string]string{}
	owner = map[string]bool{}
	for i := range g.Edges {
		e := &g.Edges[i]
		switch {
		case e.Kind == EdgeParentScope:
			parent[e.From] = e.To
		case e.Kind == EdgeContains && keep[e.To]:
			owner[e.From] = true
		}
	}
	return parent, owner
}

// keepAncestors keeps the scopes above id for as long as they are allowed.
func (g *Graph) keepAncestors(keep map[string]bool, parent map[string]string, id string, allowed func(*Node) bool) {
	for up := parent[id]; up != ""; up = parent[up] {
		n, ok := g.Node(up)
		if !ok || !allowed(&n) {
			return
		}
		keep[up] = true
	}
}

// keepNeighbours adds the files and tools the kept nodes point to, and the files
// those import in turn.
func (g *Graph) keepNeighbours(keep map[string]bool, f Filter, sub, diagNodes map[string]bool) {
	allowed := func(id string) bool {
		n, ok := g.Node(id)
		if !ok || (n.Type != NodeFile && n.Type != NodeTool) {
			return false
		}
		return sub == nil || sub[id]
	}
	for changed := true; changed; {
		changed = false
		for _, e := range g.Edges {
			if keep[e.From] && !keep[e.To] && allowed(e.To) {
				keep[e.To] = true
				changed = true
			}
		}
	}
	if f.OnlyDiagnostics {
		for id := range diagNodes {
			if allowed(id) {
				keep[id] = true
			}
		}
	}
}

// diagnosticNodes returns the IDs of the nodes a diagnostic is about: its node,
// the ends of its edge and the related nodes.
func (g *Graph) diagnosticNodes() map[string]bool {
	ends := map[string][2]string{}
	for _, e := range g.Edges {
		ends[e.ID] = [2]string{e.From, e.To}
	}
	out := map[string]bool{}
	for i := range g.Diagnostics {
		d := &g.Diagnostics[i]
		if d.Node != "" {
			out[d.Node] = true
		}
		if d.Edge != "" {
			out[ends[d.Edge][0]], out[ends[d.Edge][1]] = true, true
		}
		for _, r := range d.Related {
			if _, ok := g.Node(r); ok {
				out[r] = true
			}
		}
	}
	delete(out, "")
	return out
}
