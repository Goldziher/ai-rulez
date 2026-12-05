package graph_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/graph"
)

func TestSubgraph(t *testing.T) {
	t.Parallel()
	g := fixtureGraph(t)
	tests := []struct {
		path     string
		scopes   []string
		loaded   []string // a prefix of the precedence order
		absent   []string
		offered  []string
		imported []string
	}{
		{
			path:     "services/api/handlers/user.go",
			scopes:   []string{"scope:.", "scope:services/api"},
			loaded:   []string{"item:services/api/AGENTS.override.md", "item:services/api/.claude/rules/http.md"},
			absent:   []string{"item:packages/web/.cursorrules", "item:.claude/skills/review/SKILL.md", "item:.cursor/rules/bare.mdc", "item:packages/web/.kiro/steering/design.md"},
			offered:  []string{"item:.agents/skills/lint/SKILL.md", "item:services/api/.claude/agents/helper.md"},
			imported: []string{"file:docs/style.md"},
		},
		{
			path:   "packages/web/app.tsx",
			scopes: []string{"scope:.", "scope:packages/web"},
			loaded: []string{"item:packages/web/.cursor/BUGBOT.md"},
			absent: []string{"item:services/api/AGENTS.md", "item:.claude/rules/go-style.md"},
		},
		{
			path:   "README.md",
			scopes: []string{"scope:."},
			absent: []string{"item:services/api/AGENTS.md", "item:.claude/rules/go-style.md", "item:packages/web/.cursorrules"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			t.Parallel()
			sg, err := g.Subgraph(tt.path)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(sg.Scopes, tt.scopes) {
				t.Errorf("scopes = %q, want %q", sg.Scopes, tt.scopes)
			}
			if len(sg.Loaded) < len(tt.loaded) || !slices.Equal(sg.Loaded[:len(tt.loaded)], tt.loaded) {
				t.Errorf("loaded = %q, want prefix %q", sg.Loaded, tt.loaded)
			}
			for _, id := range tt.absent {
				if slices.Contains(sg.Loaded, id) || slices.Contains(sg.Offered, id) {
					t.Errorf("%s loads for %s", id, tt.path)
				}
			}
			for _, id := range tt.offered {
				if !slices.Contains(sg.Offered, id) || slices.Contains(sg.Loaded, id) {
					t.Errorf("%s is not offered for %s", id, tt.path)
				}
			}
			for _, id := range tt.imported {
				if !slices.Contains(sg.Imported, id) {
					t.Errorf("%s is not imported for %s: %q", id, tt.path, sg.Imported)
				}
			}
		})
	}
	for _, bad := range []string{"", ".", "../x", "/abs/x"} {
		if _, err := g.Subgraph(bad); err == nil {
			t.Errorf("Subgraph(%q) did not fail", bad)
		}
	}
}

func TestUnreachable(t *testing.T) {
	t.Parallel()
	want := []string{
		"item:.claude/commands/ship.md", "item:.cursor/rules/bare.mdc",
		"item:broken/.claude/rules/bad.md", "item:broken/.claude/rules/mistyped.md", "item:broken/.claude/rules/unclosed.md",
	}
	if got := fixtureGraph(t).Unreachable(); !slices.Equal(got, want) {
		t.Errorf("Unreachable() = %q, want %q", got, want)
	}
}

func TestWithout(t *testing.T) {
	t.Parallel()
	g := fixtureGraph(t)
	tests := []struct {
		id         string
		dependents []string
		unshadowed []string
	}{
		{"item:AGENTS.md", []string{"item:CLAUDE.md"}, nil},
		{"item:.claude/skills/review/SKILL.md", []string{"item:.claude/agents/planner.md", "item:services/api/.claude/agents/helper.md"}, nil},
		{"item:services/api/AGENTS.override.md", nil, []string{"item:AGENTS.md", "item:services/api/AGENTS.md"}},
		{"item:GEMINI.md", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			t.Parallel()
			imp, err := g.Without(tt.id)
			if err != nil {
				t.Fatal(err)
			}
			var deps []string
			for _, d := range imp.Dependents {
				deps = append(deps, d.ID)
			}
			if !slices.Equal(deps, tt.dependents) || !slices.Equal(imp.Unshadowed, tt.unshadowed) {
				t.Errorf("dependents = %q, unshadowed = %q", deps, imp.Unshadowed)
			}
		})
	}
	for _, bad := range []string{"item:nope.md", "scope:.", "file:docs/style.md"} {
		if _, err := g.Without(bad); err == nil {
			t.Errorf("Without(%q) did not fail", bad)
		}
	}
}

func TestWithoutFollowsImportsTransitively(t *testing.T) {
	t.Parallel()
	g := build(t, map[string]string{"AGENTS.md": "@a.md\n", "CLAUDE.md": "@AGENTS.md\n", "GEMINI.md": "@CLAUDE.md\n", "a.md": "x\n"}, graph.Options{})
	imp, err := g.Without("item:AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	got := []graph.Dependent{{ID: "item:CLAUDE.md", Via: graph.EdgeImports, Distance: 1}, {ID: "item:GEMINI.md", Via: graph.EdgeImports, Distance: 2}}
	if !slices.Equal(imp.Dependents, got) {
		t.Errorf("dependents = %+v, want %+v", imp.Dependents, got)
	}
	if b, _ := json.Marshal(imp); len(b) == 0 {
		t.Error("an impact does not marshal")
	}
}
