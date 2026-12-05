package graph

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/internal/safetext"
)

// mermaidEntities replaces the characters a quoted Mermaid label must not hold
// as they are. `#` goes first in the table and the replacer reads the input once,
// so an entity it writes is never escaped again.
func mermaidEntities() *strings.Replacer {
	return strings.NewReplacer(
		"#", "#35;", `"`, "#quot;", "<", "#lt;", ">", "#gt;", "&", "#amp;", "`", "#96;", "%", "#37;",
		"[", "#91;", "]", "#93;", "(", "#40;", ")", "#41;", "{", "#123;", "}", "#125;", "|", "#124;",
	)
}

func mermaidText(s string) string { return mermaidEntities().Replace(safetext.Visible(s)) }

// mermaidID is a node name Mermaid accepts, derived from the node ID so it does
// not move when other nodes come or go.
func mermaidID(id string) string {
	sum := sha256.Sum256([]byte(id))
	return "n" + hex.EncodeToString(sum[:6])
}

func (g *Graph) renderMermaid(out *bytes.Buffer) {
	worst := g.worstSeverity()
	writeLines(out, "flowchart LR")
	classes := map[string][]string{}
	nodes := g.sortedNodes()
	for i := range nodes {
		n := &nodes[i]
		id := mermaidID(n.ID)
		label := mermaidText(nodeLabel(n))
		var shape string
		switch n.Type {
		case NodeScope:
			shape = `(["` + label + `"])`
		case NodeFile:
			shape = `("` + label + `")`
		case NodeTool:
			shape = `{{"` + label + `"}}`
		default:
			shape = `["` + label + `"]`
		}
		writeLines(out, "  "+id+shape)
		classes[string(n.Type)] = append(classes[string(n.Type)], id)
		if s := worst[n.ID]; s != "" {
			classes["diag_"+string(s)] = append(classes["diag_"+string(s)], id)
		}
	}
	for _, e := range g.sortedEdges() {
		arrow := "-->"
		if weak(e.Kind) {
			arrow = "-.->"
		}
		writeLines(out, "  "+mermaidID(e.From)+" "+arrow+`|"`+mermaidText(edgeLabel(&e))+`"| `+mermaidID(e.To))
	}
	for _, c := range []struct{ name, style string }{
		{"scope", "fill:#eef,stroke:#446"}, {"item", "fill:#fff,stroke:#333"}, {"file", "fill:#f6f6f6,stroke:#999"},
		{"tool", "fill:#fef,stroke:#848"}, {"diag_error", "stroke:#d00,stroke-width:3px"},
		{"diag_warning", "stroke:#d80,stroke-width:3px"}, {"diag_info", "stroke:#08c,stroke-width:3px"},
	} {
		ids := classes[c.name]
		if len(ids) == 0 {
			continue
		}
		writeLines(out, "  classDef "+c.name+" "+c.style, "  class "+strings.Join(ids, ",")+" "+c.name)
	}
}

// dotText quotes s as a DOT string: a quote and a backslash are escaped, and
// every control character is already spelled out.
func dotText(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(safetext.Visible(s)) + `"`
}

func (g *Graph) renderDOT(out *bytes.Buffer) {
	worst := g.worstSeverity()
	color := map[Severity]string{SeverityError: "red", SeverityWarning: "orange", SeverityInfo: "blue"}
	writeLines(out, "digraph ai_rulez {", "  rankdir=LR;", `  node [fontname="monospace"];`)
	nodes := g.sortedNodes()
	for i := range nodes {
		n := &nodes[i]
		attrs := []string{"label=" + dotText(nodeLabel(n))}
		switch n.Type {
		case NodeScope:
			attrs = append(attrs, "shape=folder")
		case NodeFile:
			attrs = append(attrs, "shape=note")
		case NodeTool:
			attrs = append(attrs, "shape=hexagon")
		default:
			attrs = append(attrs, "shape=box")
		}
		if s := worst[n.ID]; s != "" {
			attrs = append(attrs, "color="+color[s], "penwidth=2")
		}
		writeLines(out, fmt.Sprintf("  %s [%s];", dotText(n.ID), strings.Join(attrs, ", ")))
	}
	for _, e := range g.sortedEdges() {
		attrs := []string{"label=" + dotText(edgeLabel(&e))}
		if weak(e.Kind) {
			attrs = append(attrs, "style=dashed")
		}
		writeLines(out, fmt.Sprintf("  %s -> %s [%s];", dotText(e.From), dotText(e.To), strings.Join(attrs, ", ")))
	}
	writeLines(out, "}")
}
