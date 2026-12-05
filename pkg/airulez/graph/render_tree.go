package graph

import (
	"bytes"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/internal/safetext"
)

// painter wraps text in ANSI styles when it is on.
type painter struct{ on bool }

func (p painter) wrap(code, s string) string {
	if !p.on {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p painter) severity(s Severity, text string) string {
	switch s {
	case SeverityError:
		return p.wrap("31", text)
	case SeverityWarning:
		return p.wrap("33", text)
	default:
		return p.wrap("36", text)
	}
}

type treeBuilder struct {
	g        *Graph
	out      *bytes.Buffer
	paint    painter
	children map[string][]string // scope ID to child scope IDs
	items    map[string][]string // scope ID to item IDs
	edges    map[string][]Edge   // node ID to its outgoing edges, without structure
	diags    map[string][]Diagnostic
	nodes    map[string]Node
}

func (g *Graph) renderTree(out *bytes.Buffer, color bool) {
	t := &treeBuilder{
		g: g, out: out, paint: painter{on: color},
		children: map[string][]string{}, items: map[string][]string{}, edges: map[string][]Edge{},
		diags: map[string][]Diagnostic{}, nodes: map[string]Node{},
	}
	for i := range g.Nodes {
		t.nodes[g.Nodes[i].ID] = g.Nodes[i]
	}
	hasParent := map[string]bool{}
	for _, e := range g.sortedEdges() {
		switch e.Kind {
		case EdgeParentScope:
			t.children[e.To] = append(t.children[e.To], e.From)
			hasParent[e.From] = true
		case EdgeContains:
			t.items[e.From] = append(t.items[e.From], e.To)
		default:
			t.edges[e.From] = append(t.edges[e.From], e)
		}
	}
	var general []Diagnostic
	for i := range g.Diagnostics {
		d := g.Diagnostics[i]
		if _, ok := t.nodes[d.Node]; ok {
			t.diags[d.Node] = append(t.diags[d.Node], d)
		} else {
			general = append(general, d)
		}
	}
	nodes := g.sortedNodes()
	for i := range nodes {
		n := &nodes[i]
		if n.Type == NodeScope && !hasParent[n.ID] {
			t.scope(n.ID, 0)
		}
	}
	if len(g.Nodes) == 0 {
		t.line(0, "no scopes or items")
	}
	t.files()
	t.findings(general)
	t.notes()
}

func (t *treeBuilder) line(depth int, text string) {
	t.out.WriteString(strings.Repeat("  ", depth))
	t.out.WriteString(text)
	t.out.WriteByte('\n')
}

func (t *treeBuilder) scope(id string, depth int) {
	n := t.nodes[id]
	t.line(depth, t.paint.wrap("1", "scope "+safetext.Visible(n.Path)))
	t.diagnostics(id, depth+1)
	for _, itemID := range t.items[id] {
		t.item(itemID, depth+1)
	}
	for _, child := range t.children[id] {
		t.scope(child, depth+1)
	}
}

func (t *treeBuilder) item(id string, depth int) {
	n := t.nodes[id]
	text := string(n.Kind) + " "
	if n.Name != path.Base(n.Path) {
		text += safetext.Visible(n.Name) + " "
	}
	text += fmt.Sprintf("%s [%s]", safetext.Visible(n.Path), n.Activation)
	if len(n.Globs) > 0 {
		quoted := make([]string, len(n.Globs))
		for i, glob := range n.Globs {
			quoted[i] = strconv.Quote(safetext.Visible(glob))
		}
		text += " globs=" + strings.Join(quoted, ",")
	}
	t.line(depth, text)
	t.relations(id, depth+1)
	t.diagnostics(id, depth+1)
}

func (t *treeBuilder) relations(id string, depth int) {
	for _, e := range t.edges[id] {
		text := "-> " + string(e.Kind) + " " + t.target(e.To)
		if e.Status != "" {
			text += " (" + safetext.Visible(e.Status) + ")"
		}
		if e.Kind == EdgeImports && e.Line > 0 {
			text += " line " + strconv.Itoa(e.Line)
		}
		t.line(depth, text)
	}
}

func (t *treeBuilder) target(id string) string {
	n, ok := t.nodes[id]
	if !ok {
		return safetext.Visible(id)
	}
	if n.Type == NodeTool {
		return "tool " + safetext.Visible(n.Path)
	}
	return safetext.Visible(n.Path)
}

func (t *treeBuilder) diagnostics(id string, depth int) {
	diags := t.diags[id]
	for i := range diags {
		t.line(depth, t.diagnostic(diags[i]))
	}
}

func (t *treeBuilder) diagnostic(d Diagnostic) string {
	return t.paint.severity(d.Severity, "! "+string(d.Severity)+" "+string(d.Code)) + ": " + safetext.Visible(d.Message)
}

// files lists the file nodes that import other files.
func (t *treeBuilder) files() {
	var ids []string
	for id := range t.nodes {
		if t.nodes[id].Type == NodeFile && (len(t.edges[id]) > 0 || len(t.diags[id]) > 0) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		t.line(0, "file "+safetext.Visible(t.nodes[id].Path))
		t.relations(id, 1)
		t.diagnostics(id, 1)
	}
}

func (t *treeBuilder) findings(general []Diagnostic) {
	if len(general) == 0 {
		return
	}
	t.line(0, "diagnostics")
	for i := range general {
		t.line(1, t.diagnostic(general[i]))
	}
}

func (t *treeBuilder) notes() {
	for _, l := range t.g.Limits {
		t.line(0, fmt.Sprintf("graph cut by %s (max %d, %d skipped)", l.Limit, l.Max, l.Skipped))
	}
	if t.g.ScanTruncated {
		t.line(0, "the scan was truncated: the graph shows only the items that were kept")
	}
}
