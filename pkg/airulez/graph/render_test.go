package graph_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/graph"
)

func render(t *testing.T, g *graph.Graph, f graph.Format, opts graph.RenderOptions) string {
	t.Helper()
	var b bytes.Buffer
	if err := g.Render(&b, f, opts); err != nil {
		t.Fatalf("Render(%s): %v", f, err)
	}
	return b.String()
}

func checkGolden(t *testing.T, file, got string) {
	t.Helper()
	if *update {
		if err := os.WriteFile(file, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Fatalf("the rendering differs from %s (run with -update after checking the change):\n%s", file, got)
	}
}

func TestRenderGolden(t *testing.T) {
	t.Parallel()
	g := fixtureGraph(t)
	for _, c := range []struct {
		name   string
		format graph.Format
		file   string
		opts   graph.RenderOptions
	}{
		{"json", graph.FormatJSON, "testdata/render.json.golden.json", graph.RenderOptions{Indent: true}},
		{"tree", graph.FormatTree, "testdata/render.tree.golden.txt", graph.RenderOptions{}},
		{"mermaid", graph.FormatMermaid, "testdata/render.mermaid.golden.mmd", graph.RenderOptions{}},
		{"dot", graph.FormatDOT, "testdata/render.dot.golden.gv", graph.RenderOptions{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			checkGolden(t, c.file, render(t, g, c.format, c.opts))
		})
	}
}

func TestRenderFilteredGolden(t *testing.T) {
	t.Parallel()
	g, err := fixtureGraph(t).Filter(graph.Filter{Path: "services/api/handlers/user.go", Kinds: []content.Kind{content.KindRule, content.KindInstruction}})
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "testdata/render.filtered.golden.mmd", render(t, g, graph.FormatMermaid, graph.RenderOptions{}))
}

func TestRenderJSONCompactAndIndentedAgree(t *testing.T) {
	t.Parallel()
	g := fixtureGraph(t)
	var compact, indented any
	if err := json.Unmarshal([]byte(render(t, g, graph.FormatJSON, graph.RenderOptions{})), &compact); err != nil {
		t.Fatal(err)
	}
	text := render(t, g, graph.FormatJSON, graph.RenderOptions{Indent: true})
	if err := json.Unmarshal([]byte(text), &indented); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "\n  \"nodes\"") || strings.Count(render(t, g, graph.FormatJSON, graph.RenderOptions{}), "\n") != 1 {
		t.Fatalf("indent option not honored")
	}
	a, _ := json.Marshal(compact)
	b, _ := json.Marshal(indented)
	if string(a) != string(b) {
		t.Fatal("compact and indented JSON differ")
	}
}

func TestRenderUnknownFormat(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	if err := fixtureGraph(t).Render(&b, "svg", graph.RenderOptions{}); err == nil || b.Len() != 0 {
		t.Fatalf("err = %v, wrote %d bytes", err, b.Len())
	}
}

func TestTreeColorIsOffByDefaultAndOnRequest(t *testing.T) {
	t.Parallel()
	g := fixtureGraph(t)
	if plain := render(t, g, graph.FormatTree, graph.RenderOptions{}); strings.Contains(plain, "\x1b") {
		t.Fatal("the default tree holds an escape sequence")
	}
	colored := render(t, g, graph.FormatTree, graph.RenderOptions{Color: true})
	if !strings.Contains(colored, "\x1b[31m") {
		t.Fatal("the colored tree has no red error")
	}
	if stripped := regexp.MustCompile("\x1b\\[[0-9]+m").ReplaceAllString(colored, ""); stripped != render(t, g, graph.FormatTree, graph.RenderOptions{}) {
		t.Fatal("color changes more than the styling")
	}
}

// hostile is a name that tries to break out of every format.
const hostile = "a\"b]\n[c)|`<x>&#%{}\\ \x1b[31m\u202e é世"

func hostileGraph() *graph.Graph {
	return &graph.Graph{
		SchemaVersion: 1,
		Nodes: []graph.Node{
			{ID: "file:" + hostile, Type: graph.NodeFile, Path: hostile},
			{ID: "item:" + hostile, Type: graph.NodeItem, Path: hostile, Name: hostile, Kind: content.KindRule, Activation: content.ActivationGlob, Globs: []string{hostile}},
			{ID: "scope:" + hostile, Type: graph.NodeScope, Path: hostile},
			{ID: "tool:" + hostile, Type: graph.NodeTool, Path: hostile},
		},
		Edges: []graph.Edge{
			{ID: "contains:scope:" + hostile + "->item:" + hostile, Kind: graph.EdgeContains, From: "scope:" + hostile, To: "item:" + hostile},
			{ID: "excluded-for:item:" + hostile + "->tool:" + hostile, Kind: graph.EdgeExcludedFor, From: "item:" + hostile, To: "tool:" + hostile},
			{ID: "imports:item:" + hostile + "->file:" + hostile, Kind: graph.EdgeImports, From: "item:" + hostile, To: "file:" + hostile, Status: hostile},
		},
		Diagnostics: []graph.Diagnostic{
			{Code: graph.CodeUnresolvedImport, Severity: graph.SeverityError, Message: hostile, Node: "item:" + hostile},
			{Code: graph.CodeScanProblem, Severity: graph.SeverityWarning, Message: hostile},
		},
	}
}

func TestMermaidEscapesHostileNames(t *testing.T) {
	t.Parallel()
	text := render(t, hostileGraph(), graph.FormatMermaid, graph.RenderOptions{})
	node := regexp.MustCompile(`^  n[0-9a-f]{12}(\(\[|\(|\{\{|\[)"[^"]*"(\]\)|\)|\}\}|\])$`)
	edge := regexp.MustCompile(`^  n[0-9a-f]{12} (-->|-\.->)\|"[^"]*"\| n[0-9a-f]{12}$`)
	other := regexp.MustCompile(`^(flowchart LR|  classDef [a-z_]+ \S+|  class (n[0-9a-f]{12},?)+ [a-z_]+)$`)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for _, l := range lines {
		if !node.MatchString(l) && !edge.MatchString(l) && !other.MatchString(l) {
			t.Errorf("line %q is not a well-formed Mermaid statement", l)
		}
	}
	if len(lines) < 10 {
		t.Fatalf("only %d lines:\n%s", len(lines), text)
	}
	for _, raw := range []string{"\x1b", "\u202e", " ", "<x>", "a\"b"} {
		if strings.Contains(text, raw) {
			t.Errorf("the output holds %q raw", raw)
		}
	}
	if !strings.Contains(text, "a#quot;b#93;\\n#91;c#41;#124;#96;#lt;x#gt;#amp;#35;#37;#123;#125;\\ \\u001B") {
		t.Errorf("unexpected escaping:\n%s", text)
	}
	if !strings.Contains(text, "é世") {
		t.Error("unicode letters were not kept")
	}
}

func TestDOTEscapesHostileNames(t *testing.T) {
	t.Parallel()
	text := render(t, hostileGraph(), graph.FormatDOT, graph.RenderOptions{})
	str := `"(?:[^"\\\n]|\\.)*"`
	node := regexp.MustCompile(`^  ` + str + ` \[label=` + str + `, shape=[a-z]+(, color=[a-z]+, penwidth=2)?\];$`)
	edge := regexp.MustCompile(`^  ` + str + ` -> ` + str + ` \[label=` + str + `(, style=dashed)?\];$`)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if lines[0] != "digraph ai_rulez {" || lines[len(lines)-1] != "}" {
		t.Fatalf("not a digraph:\n%s", text)
	}
	for _, l := range lines[3 : len(lines)-1] {
		if !node.MatchString(l) && !edge.MatchString(l) {
			t.Errorf("line %q is not a well-formed DOT statement", l)
		}
	}
	for _, raw := range []string{"\x1b", "\u202e", " "} {
		if strings.Contains(text, raw) {
			t.Errorf("the output holds %q raw", raw)
		}
	}
	if !strings.Contains(text, `a\"b]\\n[c)|`+"`"+`<x>&#%{}\\ \\u001B`) {
		t.Errorf("unexpected escaping:\n%s", text)
	}
}

func TestTreeEscapesHostileNames(t *testing.T) {
	t.Parallel()
	text := render(t, hostileGraph(), graph.FormatTree, graph.RenderOptions{})
	for _, raw := range []string{"\x1b", "\u202e", " "} {
		if strings.Contains(text, raw) {
			t.Errorf("the output holds %q raw", raw)
		}
	}
	// scope, item, its edges (two), its diagnostic, the general finding header and finding.
	if n := strings.Count(text, "\n"); n != 7 {
		t.Fatalf("%d lines, want 7:\n%s", n, text)
	}
}

// TestRenderChild writes one rendering for the process test below.
func TestRenderChild(t *testing.T) {
	format := os.Getenv("AIRULEZ_RENDER_CHILD")
	if format == "" {
		t.Skip("runs only as a child of TestRenderIsIdenticalAcrossProcesses")
	}
	g := fixtureGraph(t)
	if err := g.Render(os.Stdout, graph.Format(format), graph.RenderOptions{Indent: true}); err != nil {
		t.Fatal(err)
	}
}

func TestRenderIsIdenticalAcrossProcesses(t *testing.T) {
	t.Parallel()
	for _, f := range graph.Formats() {
		t.Run(string(f), func(t *testing.T) {
			t.Parallel()
			var first string
			for i := range 8 {
				cmd := exec.Command(os.Args[0], "-test.run=^TestRenderChild$")
				cmd.Env = append(os.Environ(), "AIRULEZ_RENDER_CHILD="+string(f))
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("child: %v", err)
				}
				// The test binary appends PASS lines after the rendering.
				got := strings.SplitN(string(out), "PASS\n", 2)[0]
				if len(got) < 50 {
					t.Fatalf("child printed %q", got)
				}
				if i == 0 {
					first = got
				} else if got != first {
					t.Fatalf("run %d differs from run 0", i)
				}
			}
		})
	}
}
