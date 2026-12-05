package graph_test

import (
	"encoding/json"
	"flag"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/graph"
)

var update = flag.Bool("update", false, "rewrite the golden file")

const goldenFile = "testdata/fixture.golden.json"

// TestFixtureGolden compares the whole graph of the monorepo fixture with the
// golden file, which was read and checked by hand; the tests below assert the
// same facts independently so the golden cannot be rewritten to hide a change.
func TestFixtureGolden(t *testing.T) {
	g := fixtureGraph(t)
	data, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if *update {
		if err := os.WriteFile(goldenFile, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(goldenFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(data) {
		t.Fatalf("the graph differs from %s (run with -update after checking the change)", goldenFile)
	}
}

func hasEdge(g *graph.Graph, id string) bool {
	return slices.ContainsFunc(g.Edges, func(e graph.Edge) bool { return e.ID == id })
}

func TestFixtureNodesAndEdges(t *testing.T) {
	t.Parallel()
	g := fixtureGraph(t)
	if g.SchemaVersion != 1 || g.Truncated || g.ScanTruncated || !g.FilesGiven {
		t.Fatalf("header = %d truncated=%v scan=%v files=%v", g.SchemaVersion, g.Truncated, g.ScanTruncated, g.FilesGiven)
	}
	nodes := []struct {
		id         string
		typ        graph.NodeType
		kind       content.Kind
		format     string
		activation content.Activation
	}{
		{"scope:.", graph.NodeScope, "", "", ""},
		{"scope:services/api/internal/store", graph.NodeScope, "", "", ""},
		{"item:AGENTS.md", graph.NodeItem, content.KindInstruction, "agents", content.ActivationAlways},
		{"item:.cursor/rules/go-style.mdc", graph.NodeItem, content.KindRule, "cursor", content.ActivationGlob},
		{"item:.claude/skills/review/SKILL.md", graph.NodeItem, content.KindSkill, "claude", content.ActivationManual},
		{"item:packages/web/.kiro/steering/design.md", graph.NodeItem, content.KindRule, "kiro", content.ActivationGlob},
		{"file:docs/style.md", graph.NodeFile, "", "", ""},
		{"tool:code-review", graph.NodeTool, "", "", ""},
	}
	for _, tt := range nodes {
		t.Run(tt.id, func(t *testing.T) {
			t.Parallel()
			n, ok := g.Node(tt.id)
			if !ok {
				t.Fatalf("no node %s", tt.id)
			}
			if n.Type != tt.typ || n.Kind != tt.kind || n.Format != tt.format || n.Activation != tt.activation {
				t.Errorf("node = %+v", n)
			}
		})
	}
	edges := []struct {
		id   string
		want bool
	}{
		{"parent-scope:scope:services/api/internal/store->scope:services/api", true},
		{"parent-scope:scope:services/api->scope:.", true},
		{"parent-scope:scope:.->scope:.", false},
		{"contains:scope:services/api->item:services/api/AGENTS.md", true},
		{"imports:item:CLAUDE.md->item:AGENTS.md", true},
		{"imports:item:AGENTS.md->file:docs/style.md", true},
		{"imports:item:AGENTS.md->file:docs/missing.md", true},
		{"uses-skill:item:.claude/agents/planner.md->item:.claude/skills/review/SKILL.md", true},
		{"uses-skill:item:.claude/agents/planner.md->item:packages/web/.agents/skills/ui/SKILL.md", true},
		{"uses-skill:item:services/api/.claude/agents/helper.md->item:.claude/skills/review/SKILL.md", true},
		{"uses-skill:item:.claude/agents/planner.md->item:.claude/skills/dup/SKILL.md", false},
		{"uses-skill:item:.claude/agents/planner.md->item:.agents/skills/dup/SKILL.md", false},
		{"applies-to:item:.claude/rules/go-style.md->file:services/api/handlers/user.go", true},
		{"applies-to:item:.claude/rules/go-style.md->file:packages/web/app.tsx", false},
		{"applies-to:item:packages/web/.kiro/steering/design.md->file:packages/web/app.tsx", true},
		{"applies-to:item:services/api/.claude/rules/http.md->file:services/api/internal/store/store.go", false},
		{"overrides:item:services/api/AGENTS.md->item:AGENTS.md", true},
		{"overrides:item:services/api/AGENTS.override.md->item:services/api/AGENTS.md", true},
		{"overrides:item:services/api/AGENTS.md->item:services/api/AGENTS.override.md", false},
		{"overrides:item:services/api/internal/store/CLAUDE.md->item:CLAUDE.md", true},
		{"overrides:item:CLAUDE.md->item:AGENTS.md", false},
		{"excluded-for:item:.github/instructions/go-style.instructions.md->tool:code-review", true},
	}
	for _, tt := range edges {
		t.Run(tt.id, func(t *testing.T) {
			t.Parallel()
			if got := hasEdge(g, tt.id); got != tt.want {
				t.Errorf("edge present = %v, want %v", got, tt.want)
			}
		})
	}
	for _, e := range g.Edges {
		if _, ok := g.Node(e.From); !ok {
			t.Errorf("edge %s starts at no node", e.ID)
		}
		if _, ok := g.Node(e.To); !ok {
			t.Errorf("edge %s ends at no node", e.ID)
		}
	}
}

func TestFixtureDiagnostics(t *testing.T) {
	t.Parallel()
	g := fixtureGraph(t)
	tests := []struct {
		code     graph.Code
		severity graph.Severity
		node     string
		count    int
	}{
		{graph.CodeUnresolvedImport, graph.SeverityError, "item:AGENTS.md", 1},
		{graph.CodeImportCycle, graph.SeverityError, "item:AGENTS.md", 1},
		{graph.CodeAmbiguousSkill, graph.SeverityWarning, "item:.claude/agents/planner.md", 1},
		{graph.CodeMissingSkill, graph.SeverityWarning, "item:.claude/agents/planner.md", 1},
		{graph.CodeShadowedItem, graph.SeverityInfo, "item:AGENTS.md", 2},
		{graph.CodeSameNameItems, graph.SeverityInfo, "item:.claude/rules/go-style.md", 1},
		{graph.CodeConflictingFrontmatter, graph.SeverityWarning, "item:.claude/rules/tone-a.md", 1},
		{graph.CodeGlobMatchesNoFile, graph.SeverityWarning, "item:broken/.cursor/rules/lenient.mdc", 1},
		{graph.CodeUnreachableItem, graph.SeverityInfo, "item:.claude/commands/ship.md", 1},
		{graph.CodeScanProblem, graph.SeverityWarning, "item:broken/.claude/rules/bad.md", 1},
	}
	for _, tt := range tests {
		t.Run(string(tt.code)+"@"+tt.node, func(t *testing.T) {
			t.Parallel()
			n := 0
			for _, d := range g.Diagnostics {
				if d.Code == tt.code && d.Node == tt.node {
					n++
					if d.Severity != tt.severity || d.Message == "" {
						t.Errorf("diagnostic = %+v", d)
					}
				}
			}
			if n != tt.count {
				t.Errorf("%d diagnostics, want %d", n, tt.count)
			}
		})
	}
	counts := map[graph.Code]int{}
	for _, d := range g.Diagnostics {
		counts[d.Code]++
	}
	for code, want := range map[graph.Code]int{
		graph.CodeUnresolvedImport: 1, graph.CodeImportCycle: 1, graph.CodeAmbiguousSkill: 1, graph.CodeMissingSkill: 1,
		graph.CodeConflictingFrontmatter: 1, graph.CodeGlobMatchesNoFile: 1,
	} {
		if counts[code] != want {
			t.Errorf("%s reported %d times, want %d", code, counts[code], want)
		}
	}
}

func diagOf(g *graph.Graph, code graph.Code) []graph.Diagnostic {
	var out []graph.Diagnostic
	for _, d := range g.Diagnostics {
		if d.Code == code {
			out = append(out, d)
		}
	}
	return out
}

func TestCycleAndUnresolvedReportedOnceWithChain(t *testing.T) {
	t.Parallel()
	g := fixtureGraph(t)
	cycle := diagOf(g, graph.CodeImportCycle)
	if len(cycle) != 1 || !slices.Equal(cycle[0].Chain, []string{"AGENTS.md", "docs/style.md", "AGENTS.md"}) ||
		cycle[0].Edge != "imports:file:docs/style.md->item:AGENTS.md" {
		t.Fatalf("cycle = %+v", cycle)
	}
	missing := diagOf(g, graph.CodeUnresolvedImport)
	if len(missing) != 1 || !slices.Equal(missing[0].Chain, []string{"AGENTS.md", "docs/missing.md"}) {
		t.Fatalf("unresolved = %+v", missing)
	}
}

func TestImports(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		files map[string]string
		// each want is "code|node|chain joined by >"
		want []string
		// edges that must exist
		edges []string
	}{
		{
			name:  "a self import is a cycle of one file",
			files: map[string]string{"AGENTS.md": "see @AGENTS.md\n"},
			want:  []string{"import_cycle|item:AGENTS.md|AGENTS.md>AGENTS.md"},
			edges: []string{"imports:item:AGENTS.md->item:AGENTS.md"},
		},
		{
			name:  "a loop reached from two items is one finding on the first",
			files: map[string]string{"AGENTS.md": "@a.md\n", "CLAUDE.md": "@a.md\n", "a.md": "@b.md\n", "b.md": "@a.md\n"},
			want:  []string{"import_cycle|item:AGENTS.md|AGENTS.md>a.md>b.md>a.md"},
		},
		{
			name:  "a missing nested import is one finding however many items reach it",
			files: map[string]string{"AGENTS.md": "@shared.md\n", "CLAUDE.md": "@shared.md\n", "shared.md": "@gone.md\n"},
			want:  []string{"unresolved_import|file:shared.md|AGENTS.md>shared.md>gone.md"},
			edges: []string{"imports:file:shared.md->file:gone.md", "imports:item:CLAUDE.md->file:shared.md"},
		},
		{
			name:  "an import outside the root has no edge",
			files: map[string]string{"AGENTS.md": "@../secret.md\n"},
			want:  []string{"unresolved_import|item:AGENTS.md|AGENTS.md>../secret.md"},
		},
		{
			name:  "a resolved chain is clean",
			files: map[string]string{"AGENTS.md": "@a.md\n", "a.md": "@b.md\n", "b.md": "end\n"},
			edges: []string{"imports:item:AGENTS.md->file:a.md", "imports:file:a.md->file:b.md"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := build(t, tt.files, graph.Options{})
			var got []string
			for _, d := range g.Diagnostics {
				if d.Code == graph.CodeImportCycle || d.Code == graph.CodeUnresolvedImport {
					got = append(got, string(d.Code)+"|"+d.Node+"|"+strings.Join(d.Chain, ">"))
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("diagnostics = %q, want %q", got, tt.want)
			}
			for _, e := range tt.edges {
				if !hasEdge(g, e) {
					t.Errorf("missing edge %s", e)
				}
			}
		})
	}
}

func TestSkillResolution(t *testing.T) {
	t.Parallel()
	skill := func(name string) string { return "---\nname: " + name + "\ndescription: d\n---\nbody\n" }
	agent := func(skills string) string { return "---\nname: a\ndescription: d\nskills: " + skills + "\n---\nbody\n" }
	tests := []struct {
		name  string
		files map[string]string
		want  string // the uses-skill target, "" for none
		code  graph.Code
	}{
		{
			name: "the same scope wins over an ancestor",
			files: map[string]string{
				"pkg/.claude/agents/a.md": agent("s"), "pkg/.claude/skills/s/SKILL.md": skill("s"), ".claude/skills/s/SKILL.md": skill("s"),
			},
			want: "item:pkg/.claude/skills/s/SKILL.md",
		},
		{
			name: "the nearest ancestor wins over a farther one",
			files: map[string]string{
				"a/b/.claude/agents/x.md": agent("s"), "a/.claude/skills/s/SKILL.md": skill("s"), ".claude/skills/s/SKILL.md": skill("s"),
			},
			want: "item:a/.claude/skills/s/SKILL.md",
		},
		{
			name:  "a unique skill elsewhere in the repository resolves",
			files: map[string]string{".claude/agents/x.md": agent("s"), "pkg/.claude/skills/s/SKILL.md": skill("s")},
			want:  "item:pkg/.claude/skills/s/SKILL.md",
		},
		{
			name:  "a comma separated string is read",
			files: map[string]string{".claude/agents/x.md": agent("s, t"), ".claude/skills/s/SKILL.md": skill("s"), ".claude/skills/t/SKILL.md": skill("t")},
			want:  "item:.claude/skills/s/SKILL.md",
		},
		{
			name: "two skills in the first scope that has any are ambiguous",
			files: map[string]string{
				".claude/agents/x.md": agent("s"), ".claude/skills/s/SKILL.md": skill("s"), ".agents/skills/s/SKILL.md": skill("s"),
			},
			code: graph.CodeAmbiguousSkill,
		},
		{
			name: "two skills elsewhere and none on the path are ambiguous",
			files: map[string]string{
				".claude/agents/x.md": agent("s"), "a/.claude/skills/s/SKILL.md": skill("s"), "b/.claude/skills/s/SKILL.md": skill("s"),
			},
			code: graph.CodeAmbiguousSkill,
		},
		{
			name:  "no skill of the name is missing",
			files: map[string]string{".claude/agents/x.md": agent("[s]"), ".claude/skills/t/SKILL.md": skill("t")},
			code:  graph.CodeMissingSkill,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := build(t, tt.files, graph.Options{})
			var targets []string
			for _, e := range g.Edges {
				if e.Kind == graph.EdgeUsesSkill && e.Ref == "s" {
					targets = append(targets, e.To)
				}
			}
			switch {
			case tt.want != "" && !slices.Equal(targets, []string{tt.want}):
				t.Errorf("uses-skill targets = %q, want %q", targets, tt.want)
			case tt.want == "" && len(targets) != 0:
				t.Errorf("an unresolved name drew edges to %q", targets)
			}
			for _, code := range []graph.Code{graph.CodeAmbiguousSkill, graph.CodeMissingSkill} {
				n := len(diagOf(g, code))
				if want := b2i(code == tt.code); n != want {
					t.Errorf("%s reported %d times, want %d", code, n, want)
				}
			}
		})
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestWithoutFilesOnlyGlobsAreRecorded(t *testing.T) {
	t.Parallel()
	g := build(t, fixtureTree(t), graph.Options{})
	if g.FilesGiven {
		t.Error("FilesGiven is set without files")
	}
	for _, e := range g.Edges {
		if e.Kind == graph.EdgeAppliesTo {
			t.Fatalf("applies-to edge without files: %s", e.ID)
		}
	}
	if len(diagOf(g, graph.CodeGlobMatchesNoFile)) != 0 {
		t.Error("a glob was reported unmatched without files")
	}
	n, ok := g.Node("item:.claude/rules/go-style.md")
	if !ok || !slices.Equal(n.Globs, []string{"**/*.go"}) {
		t.Errorf("the glob is not recorded on the node: %+v", n)
	}
}

func TestShadowing(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"AGENTS.md": "root\n", "a/AGENTS.md": "a\n", "b/AGENTS.md": "b\n", "a/AGENTS.override.md": "ao\n",
	}
	g := build(t, files, graph.Options{})
	tests := []struct {
		edge string
		want bool
	}{
		{"overrides:item:a/AGENTS.md->item:AGENTS.md", true},
		{"overrides:item:b/AGENTS.md->item:AGENTS.md", true},
		{"overrides:item:a/AGENTS.override.md->item:a/AGENTS.md", true},
		{"overrides:item:a/AGENTS.override.md->item:AGENTS.md", true},
		{"overrides:item:a/AGENTS.md->item:b/AGENTS.md", false},
		{"overrides:item:b/AGENTS.md->item:a/AGENTS.md", false},
		{"overrides:item:AGENTS.md->item:a/AGENTS.md", false},
	}
	for _, tt := range tests {
		if got := hasEdge(g, tt.edge); got != tt.want {
			t.Errorf("%s present = %v, want %v", tt.edge, got, tt.want)
		}
	}
}

func TestFrontmatterConflictsProveOnlyWhatIsStatic(t *testing.T) {
	t.Parallel()
	rule := func(front string) string { return "---\n" + front + "\n---\nbody\n" }
	tests := []struct {
		name  string
		files map[string]string
		want  int
	}{
		{"a key set differently", map[string]string{".claude/rules/a.md": rule("model: opus"), ".claude/rules/b.md": rule("model: sonnet")}, 1},
		{"the same value is not a conflict", map[string]string{".claude/rules/a.md": rule("model: opus"), ".claude/rules/b.md": rule("model: opus")}, 0},
		{"descriptions are prose and not compared", map[string]string{".claude/rules/a.md": rule("description: one"), ".claude/rules/b.md": rule("description: two")}, 0},
		{"a key only one sets is not a conflict", map[string]string{".claude/rules/a.md": rule("model: opus"), ".claude/rules/b.md": rule("effort: low")}, 0},
		{"another scope is not compared", map[string]string{".claude/rules/a.md": rule("model: opus"), "pkg/.claude/rules/b.md": rule("model: sonnet")}, 0},
		{"another glob list is not compared", map[string]string{".claude/rules/a.md": rule("paths: ['*.go']\nmodel: opus"), ".claude/rules/b.md": rule("paths: ['*.ts']\nmodel: sonnet")}, 0},
		{"an unparsed frontmatter is not compared", map[string]string{".claude/rules/a.md": rule("model: opus"), ".claude/rules/b.md": "---\nmodel: [x\n---\nbody\n"}, 0},
		{"bodies are never compared", map[string]string{".claude/rules/a.md": "Always use tabs.\n", ".claude/rules/b.md": "Never use tabs.\n"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := build(t, tt.files, graph.Options{})
			if n := len(diagOf(g, graph.CodeConflictingFrontmatter)); n != tt.want {
				t.Errorf("%d conflicts, want %d: %+v", n, tt.want, g.Diagnostics)
			}
		})
	}
}

func TestScanPassThrough(t *testing.T) {
	t.Parallel()
	files := map[string]string{"AGENTS.md": "a\n", "a/AGENTS.md": "b\n", "b/AGENTS.md": "c\n", "big/AGENTS.md": "# big\n" + strings.Repeat("x", 200)}
	res := scan(t, files, content.Options{Limits: content.Limits{MaxItems: 2, MaxFileBytes: 100}})
	g, err := graph.Build(res, graph.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !g.ScanTruncated || g.Truncated {
		t.Errorf("scan truncated = %v, graph truncated = %v", g.ScanTruncated, g.Truncated)
	}
	if len(diagOf(g, graph.CodeScanTruncated)) == 0 {
		t.Errorf("the scan limit is not passed through: %+v", g.Diagnostics)
	}
}
