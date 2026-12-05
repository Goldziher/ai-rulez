package graph_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/graph"
)

func TestBuildRefusesBadInput(t *testing.T) {
	t.Parallel()
	res := &content.Result{}
	tests := []struct {
		name string
		res  *content.Result
		opts graph.Options
	}{
		{"nil result", nil, graph.Options{}},
		{"negative nodes", res, graph.Options{MaxNodes: -1}},
		{"negative edges", res, graph.Options{MaxEdges: -1}},
		{"negative diagnostics", res, graph.Options{MaxDiagnostics: -1}},
		{"absolute file", res, graph.Options{Files: []string{"/etc/passwd"}}},
		{"file above the root", res, graph.Options{Files: []string{"../x.go"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := graph.Build(tt.res, tt.opts); err == nil {
				t.Error("Build did not fail")
			}
		})
	}
}

func TestTruncation(t *testing.T) {
	t.Parallel()
	files := fixtureTree(t)
	full := build(t, files, graph.Options{Files: repoFiles})
	tests := []struct {
		name  string
		opts  graph.Options
		limit graph.Limit
		check func(t *testing.T, g *graph.Graph)
	}{
		{"nodes", graph.Options{Files: repoFiles, MaxNodes: 20}, graph.LimitNodes, func(t *testing.T, g *graph.Graph) {
			if len(g.Nodes) != 20 {
				t.Errorf("%d nodes, want 20", len(g.Nodes))
			}
		}},
		{"edges", graph.Options{Files: repoFiles, MaxEdges: 30}, graph.LimitEdges, func(t *testing.T, g *graph.Graph) {
			if len(g.Edges) != 30 {
				t.Errorf("%d edges, want 30", len(g.Edges))
			}
		}},
		{"diagnostics", graph.Options{Files: repoFiles, MaxDiagnostics: 5}, graph.LimitDiagnostics, func(t *testing.T, g *graph.Graph) {
			if len(g.Diagnostics) != 5 {
				t.Errorf("%d diagnostics, want 5", len(g.Diagnostics))
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := build(t, files, tt.opts)
			hit := slices.IndexFunc(g.Limits, func(l graph.LimitHit) bool { return l.Limit == tt.limit })
			if !g.Truncated || hit < 0 || g.Limits[hit].Skipped == 0 || g.Limits[hit].Max == 0 {
				t.Fatalf("truncated = %v, limits = %+v", g.Truncated, g.Limits)
			}
			tt.check(t, g)
			for _, e := range g.Edges {
				if _, ok := g.Node(e.From); !ok {
					t.Errorf("edge %s starts at a node that was cut", e.ID)
				}
				if _, ok := g.Node(e.To); !ok {
					t.Errorf("edge %s ends at a node that was cut", e.ID)
				}
			}
		})
	}
	if full.Truncated || len(full.Limits) != 0 {
		t.Errorf("the default limits cut the fixture: %+v", full.Limits)
	}
}

func TestTruncationIsDeterministic(t *testing.T) {
	t.Parallel()
	files := fixtureTree(t)
	opts := graph.Options{Files: repoFiles, MaxNodes: 25, MaxEdges: 40, MaxDiagnostics: 8}
	want := fmt.Sprintf("%+v", build(t, files, opts))
	for range 5 {
		if got := fmt.Sprintf("%+v", build(t, files, opts)); got != want {
			t.Fatal("a truncated graph differs between builds")
		}
	}
}

// TestDeterministicAcrossProcesses builds the graph in separate processes: a
// property of one process (map order, hash seeds) cannot hide there.
func TestDeterministicAcrossProcesses(t *testing.T) {
	if out := os.Getenv("GRAPH_CHILD_OUT"); out != "" {
		g := fixtureGraph(t)
		data, err := json.MarshalIndent(g, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var outputs []string
	for i := range 6 {
		out := filepath.Join(t.TempDir(), "graph.json")
		cmd := exec.Command(exe, "-test.run=^TestDeterministicAcrossProcesses$") //nolint:gosec // the test binary re-running itself
		cmd.Env = append(os.Environ(), "GRAPH_CHILD_OUT="+out)
		if msg, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child %d: %v\n%s", i, err, msg)
		}
		data, err := os.ReadFile(out)
		if err != nil || len(data) < 1000 {
			t.Fatalf("child %d wrote %d bytes, err %v", i, len(data), err)
		}
		outputs = append(outputs, string(data))
	}
	for i := 1; i < len(outputs); i++ {
		if outputs[i] != outputs[0] {
			t.Fatalf("process %d built a different graph from process 0", i)
		}
	}
}
