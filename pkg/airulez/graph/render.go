package graph

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/samber/oops"
)

// Format is a way to write a graph.
//
// Experimental.
type Format string

// The formats Render writes.
const (
	// FormatJSON is the graph as its structs marshal.
	FormatJSON Format = "json"
	// FormatTree is plain text: the scopes with their items, edges and findings.
	FormatTree Format = "tree"
	// FormatMermaid is a Mermaid flowchart.
	FormatMermaid Format = "mermaid"
	// FormatDOT is a Graphviz digraph.
	FormatDOT Format = "dot"
)

// Formats returns the formats Render accepts.
//
// Experimental.
func Formats() []Format {
	return []Format{FormatJSON, FormatTree, FormatMermaid, FormatDOT}
}

// RenderOptions configure Render.
//
// Experimental.
type RenderOptions struct {
	// Indent writes JSON with two-space indentation.
	Indent bool
	// Color writes the tree with ANSI colors. It is off unless asked for; the
	// library never reads the environment, so a caller that honors NO_COLOR decides
	// before it sets this.
	Color bool
}

// Render writes the graph in the format. The output depends only on the graph:
// nodes, edges and findings are written in sorted order, so two renderings can be
// compared with a text diff. Every name taken from the repository is escaped for
// the format; none can start a line, close a label or inject a control sequence.
//
// Experimental.
func (g *Graph) Render(w io.Writer, format Format, opts RenderOptions) error {
	var out bytes.Buffer
	switch format {
	case FormatJSON:
		if err := g.renderJSON(&out, opts.Indent); err != nil {
			return err
		}
	case FormatTree:
		g.renderTree(&out, opts.Color)
	case FormatMermaid:
		g.renderMermaid(&out)
	case FormatDOT:
		g.renderDOT(&out)
	default:
		return oops.With("format", string(format)).Errorf("render graph: unknown format")
	}
	if _, err := w.Write(out.Bytes()); err != nil {
		return oops.Wrapf(err, "render graph: write")
	}
	return nil
}

func (g *Graph) renderJSON(out *bytes.Buffer, indent bool) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(g); err != nil {
		return oops.Wrapf(err, "render graph: marshal")
	}
	return nil
}

// sortedNodes returns the nodes by ID.
func (g *Graph) sortedNodes() []Node {
	out := slices.Clone(g.Nodes)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// sortedEdges returns the edges by ID.
func (g *Graph) sortedEdges() []Edge {
	out := slices.Clone(g.Edges)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// worstSeverity returns the highest severity of the diagnostics of each node
// they name, or of the ends of the edge they name.
func (g *Graph) worstSeverity() map[string]Severity {
	rank := map[Severity]int{SeverityInfo: 1, SeverityWarning: 2, SeverityError: 3}
	ends := map[string][2]string{}
	for _, e := range g.Edges {
		ends[e.ID] = [2]string{e.From, e.To}
	}
	out := map[string]Severity{}
	note := func(id string, s Severity) {
		if id != "" && rank[s] > rank[out[id]] {
			out[id] = s
		}
	}
	for i := range g.Diagnostics {
		d := &g.Diagnostics[i]
		note(d.Node, d.Severity)
		if d.Edge != "" {
			note(ends[d.Edge][0], d.Severity)
			note(ends[d.Edge][1], d.Severity)
		}
	}
	return out
}

// nodeLabel is the one-line text of a node in the diagrams.
func nodeLabel(n *Node) string {
	switch n.Type {
	case NodeItem:
		return string(n.Kind) + ": " + n.Path
	case NodeScope:
		return "scope: " + n.Path
	case NodeTool:
		return "tool: " + n.Path
	default:
		return n.Path
	}
}

// edgeLabel is the text of an edge in the diagrams: its kind, and the status of
// an import that did not resolve.
func edgeLabel(e *Edge) string {
	if e.Kind == EdgeImports && e.Status != "" && e.Status != "resolved" {
		return string(e.Kind) + " (" + e.Status + ")"
	}
	return string(e.Kind)
}

// weak reports whether an edge is drawn dashed: it is a relation between items,
// not a structural one.
func weak(k EdgeKind) bool {
	return k == EdgeOverrides || k == EdgeAppliesTo || k == EdgeExcludedFor
}

func writeLines(out *bytes.Buffer, lines ...string) {
	out.WriteString(strings.Join(lines, "\n"))
	out.WriteByte('\n')
}
