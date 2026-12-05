package content_test

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

const deepPath = "services/api/internal/store/db.go"

type entryRow struct {
	reason content.EntryReason
	path   string
}

func entryRows(c *content.Context) []entryRow {
	out := make([]entryRow, 0, len(c.Entries))
	for _, e := range c.Entries {
		out = append(out, entryRow{e.Reason, e.Path})
	}
	return out
}

func resolveFixture(t *testing.T, path string, opts content.ResolveOptions) *content.Context {
	t.Helper()
	c, err := content.Resolve(scanFiles(t, fixtureFiles(t), content.Options{}), path, opts)
	if err != nil {
		t.Fatalf("Resolve(%q): %v", path, err)
	}
	return c
}

func findEntry(t *testing.T, c *content.Context, path string) content.Entry {
	t.Helper()
	for _, e := range c.Entries {
		if e.Path == path {
			return e
		}
	}
	t.Fatalf("no entry for %q in %v", path, entryRows(c))
	return content.Entry{}
}

func hasExclusion(c *content.Context, reason content.ExclusionReason, path string) bool {
	for _, x := range c.Exclusions {
		if x.Reason == reason && x.Path == path {
			return true
		}
	}
	return false
}

func TestResolveNestedScopesNearestFirst(t *testing.T) {
	c := resolveFixture(t, deepPath, content.ResolveOptions{})
	want := []entryRow{
		{content.ReasonAncestor, "services/api/internal/store/CLAUDE.md"},
		{content.ReasonAncestor, "services/api/AGENTS.override.md"},
		{content.ReasonAlways, "services/api/.cursor/rules/db.mdc"},
		{content.ReasonAncestor, "services/api/.junie/guidelines.md"},
		{content.ReasonAlways, ".agents/checks/security.md"},
		{content.ReasonIndex, ".agents/skills/lint/SKILL.md"},
		{content.ReasonIndex, ".claude/agents/planner.md"},
		{content.ReasonAlways, ".claude/rules/always.md"},
		{content.ReasonGlob, ".claude/rules/go-style.md"},
		{content.ReasonAlways, ".cursor/rules/everywhere.mdc"},
		{content.ReasonGlob, ".cursor/rules/go-style.mdc"},
		{content.ReasonIndex, ".cursor/rules/model-picks.mdc"},
		{content.ReasonIndex, ".github/agents/triage.agent.md"},
		{content.ReasonAncestor, ".github/copilot-instructions.md"},
		{content.ReasonGlob, ".github/instructions/go-style.instructions.md"},
		{content.ReasonAncestor, "AGENTS.md"},
		{content.ReasonImport, "docs/style.md"},
		{content.ReasonAncestor, "CLAUDE.md"},
		{content.ReasonImport, "AGENTS.md"},
		{content.ReasonImport, "docs/style.md"},
		{content.ReasonAncestor, "GEMINI.md"},
	}
	if got := entryRows(c); !reflect.DeepEqual(got, want) {
		t.Errorf("entries:\n got %v\nwant %v", got, want)
	}
}

func TestResolveEntryDetails(t *testing.T) {
	c := resolveFixture(t, deepPath, content.ResolveOptions{})
	if e := findEntry(t, c, ".claude/rules/go-style.md"); e.Glob != "**/*.go" || e.Item == nil || e.Item.Path != e.Path {
		t.Errorf("glob entry = glob %q item %v", e.Glob, e.Item)
	}
	imp := c.Entries[16]
	if imp.Reason != content.ReasonImport || imp.Of != "AGENTS.md" || imp.Item == nil || imp.Item.Path != "AGENTS.md" || imp.Import == nil {
		t.Errorf("import entry = %+v", imp)
	}
	if e := findEntry(t, c, ".claude/agents/planner.md"); e.Name != "planner" || e.Description != "Plans work" {
		t.Errorf("index entry = %+v", e)
	}
}

func TestResolveGlobRuleOnlyForMatchingPaths(t *testing.T) {
	tests := []struct {
		path     string
		wantGlob string
		path2    string
		matches  bool
	}{
		{"services/api/handlers/user.go", "handlers/**", "services/api/.claude/rules/http.md", true},
		{deepPath, "", "services/api/.claude/rules/http.md", false},
		{"packages/web/src/app.tsx", "*.tsx", "packages/web/.kiro/steering/design.md", true},
		{"packages/web/src/app.ts", "", "packages/web/.kiro/steering/design.md", false},
		{"README.md", "", ".claude/rules/go-style.md", false},
		{"main.go", "**/*.go", ".claude/rules/go-style.md", true},
	}
	for _, tt := range tests {
		t.Run(tt.path+"|"+tt.path2, func(t *testing.T) {
			c := resolveFixture(t, tt.path, content.ResolveOptions{})
			if !tt.matches {
				for _, e := range c.Entries {
					if e.Path == tt.path2 {
						t.Fatalf("%s loaded for %s", tt.path2, tt.path)
					}
				}
				if !hasExclusion(c, content.ExcludedOutOfScope, tt.path2) {
					t.Errorf("glob miss on %s not listed as out-of-scope: %v", tt.path2, c.Exclusions)
				}
				return
			}
			e := findEntry(t, c, tt.path2)
			if e.Reason != content.ReasonGlob || e.Glob != tt.wantGlob {
				t.Errorf("entry = reason %q glob %q, want glob %q", e.Reason, e.Glob, tt.wantGlob)
			}
		})
	}
}

func TestResolveExclusionsAreListed(t *testing.T) {
	c := resolveFixture(t, deepPath, content.ResolveOptions{Agent: "Code-Review"})
	tests := []struct {
		reason content.ExclusionReason
		path   string
		by     string
	}{
		{content.ExcludedOverridden, "services/api/AGENTS.md", "services/api/AGENTS.override.md"},
		{content.ExcludedAgent, ".github/instructions/go-style.instructions.md", "Code-Review"},
		{content.ExcludedManual, ".claude/commands/ship.md", ""},
		{content.ExcludedManual, ".claude/skills/review/SKILL.md", ""},
		{content.ExcludedManual, ".cursor/rules/bare.mdc", ""},
		{content.ExcludedOutOfScope, "services/api/.claude/rules/http.md", ""},
		{content.ExcludedUnresolvedImport, "./docs/missing.md", "AGENTS.md"},
		{content.ExcludedCyclicImport, "../AGENTS.md", "docs/style.md"},
	}
	for _, tt := range tests {
		t.Run(string(tt.reason)+"|"+tt.path, func(t *testing.T) {
			for _, x := range c.Exclusions {
				if x.Reason == tt.reason && x.Path == tt.path {
					if x.By != tt.by {
						t.Errorf("By = %q, want %q", x.By, tt.by)
					}
					return
				}
			}
			t.Errorf("no %s exclusion for %s in %v", tt.reason, tt.path, c.Exclusions)
		})
	}
	for _, e := range c.Entries {
		if e.Path == ".github/instructions/go-style.instructions.md" || e.Path == "services/api/AGENTS.md" {
			t.Errorf("excluded item %s is also an entry", e.Path)
		}
	}
}

func TestResolveWithoutAgentAppliesNoAgentExclusion(t *testing.T) {
	c := resolveFixture(t, "main.go", content.ResolveOptions{})
	if e := findEntry(t, c, ".github/instructions/go-style.instructions.md"); e.Reason != content.ReasonGlob {
		t.Errorf("reason = %q", e.Reason)
	}
}

func TestResolveKindsFilter(t *testing.T) {
	c := resolveFixture(t, deepPath, content.ResolveOptions{Kinds: []content.Kind{content.KindSkill, content.KindRule}})
	for _, e := range c.Entries {
		if e.Kind != content.KindSkill && e.Kind != content.KindRule {
			t.Errorf("entry %s has kind %s", e.Path, e.Kind)
		}
	}
	if len(c.Entries) == 0 {
		t.Fatal("no entries")
	}
	c = resolveFixture(t, deepPath, content.ResolveOptions{Kinds: []content.Kind{content.KindCheck}})
	if got, want := entryRows(c), []entryRow{{content.ReasonAlways, ".agents/checks/security.md"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("entries = %v, want %v", got, want)
	}
}

func TestResolveLimits(t *testing.T) {
	full := resolveFixture(t, deepPath, content.ResolveOptions{})
	tests := []struct {
		name       string
		opts       content.ResolveOptions
		wantKept   int
		wantCutErr bool
	}{
		{"entries", content.ResolveOptions{MaxEntries: 3}, 3, true},
		{"bytes", content.ResolveOptions{MaxBytes: 8 + 15 + 18}, 3, true},
		{"bytes just short", content.ResolveOptions{MaxBytes: 8 + 15 + 17}, 2, true},
		{"roomy", content.ResolveOptions{MaxEntries: 1000, MaxBytes: 1 << 20}, len(full.Entries), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := resolveFixture(t, deepPath, tt.opts)
			if len(c.Entries) != tt.wantKept || c.Truncated != tt.wantCutErr {
				t.Fatalf("kept %d truncated %v, want %d %v", len(c.Entries), c.Truncated, tt.wantKept, tt.wantCutErr)
			}
			if !reflect.DeepEqual(c.Entries, full.Entries[:tt.wantKept]) {
				t.Error("kept entries are not a prefix of the full context")
			}
			cut := 0
			for _, x := range c.Exclusions {
				if x.Reason == content.ExcludedLimit {
					cut++
				}
			}
			if cut != len(full.Entries)-tt.wantKept {
				t.Errorf("%d limit exclusions, want %d", cut, len(full.Entries)-tt.wantKept)
			}
		})
	}
}

func TestResolveReferencedSkills(t *testing.T) {
	files := map[string]string{
		"AGENTS.md":                      "root\n",
		".claude/agents/dev.md":          "---\nname: dev\ndescription: Dev\nskills:\n  - lint\n  - ghost\n---\nbody\n",
		".claude/skills/lint/SKILL.md":   "---\nname: lint\ndescription: Lints\ndisable-model-invocation: true\n---\nlint\n",
		"a/.claude/skills/lint/SKILL.md": "---\nname: lint\ndescription: Nearer lint\ndisable-model-invocation: true\n---\nnear\n",
		"b/.claude/skills/lint/SKILL.md": "---\nname: lint\ndescription: Other\n---\nother\n",
		".claude/rules/r.md":             "---\nskills: lint\n---\nrule\n",
	}
	res := scanFiles(t, files, content.Options{})
	c, err := content.Resolve(res, "a/x.go", content.ResolveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	refs := 0
	for _, e := range c.Entries {
		if e.Reason == content.ReasonReferenced {
			refs++
			if e.Path != "a/.claude/skills/lint/SKILL.md" || e.Of != ".claude/agents/dev.md" {
				t.Errorf("referenced = %s of %s", e.Path, e.Of)
			}
		}
	}
	if refs != 1 {
		t.Errorf("%d referenced entries, want 1 (deduplicated, nearest skill)", refs)
	}
	if !hasExclusion(c, content.ExcludedUnresolvedReference, "ghost") {
		t.Errorf("unresolved reference not listed: %v", c.Exclusions)
	}
	if !hasExclusion(c, content.ExcludedManual, "a/.claude/skills/lint/SKILL.md") {
		t.Errorf("the manual skill is not listed as excluded: %v", c.Exclusions)
	}
}

func TestResolveNotesAreInformational(t *testing.T) {
	res := scanFiles(t, fixtureFiles(t), content.Options{})
	var noted *content.Item
	for i := range res.Items {
		if len(res.Items[i].Load.Notes) > 0 && res.Items[i].Load.Scope.Dir == "." {
			noted = &res.Items[i]
			break
		}
	}
	if noted == nil {
		t.Skip("fixture has no root item with notes")
	}
	want, err := content.Resolve(res, "main.go", content.ResolveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	noted.Load.Notes = nil
	got, err := content.Resolve(res, "main.go", content.ResolveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(entryRows(want), entryRows(got)) || len(want.Exclusions) != len(got.Exclusions) {
		t.Error("removing a note changed the resolution")
	}
}

func TestResolveAllEqualsResolve(t *testing.T) {
	res := scanFiles(t, fixtureFiles(t), content.Options{})
	paths := []string{deepPath, "main.go", "services/api/handlers/x.go", "packages/web/a.tsx", "README.md", "main.go"}
	for _, opts := range []content.ResolveOptions{{}, {Agent: "code-review"}, {MaxEntries: 4}} {
		all, err := content.ResolveAll(res, paths, opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != len(paths) {
			t.Fatalf("%d contexts for %d paths", len(all), len(paths))
		}
		for i, p := range paths {
			one, err := content.Resolve(res, p, opts)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(all[i], one) {
				t.Errorf("batch result for %s differs from Resolve", p)
			}
		}
	}
}

func TestResolveIsDeterministic(t *testing.T) {
	first := resolveFixture(t, deepPath, content.ResolveOptions{Agent: "x"})
	for i := range 20 {
		again := resolveFixture(t, deepPath, content.ResolveOptions{Agent: "x"})
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("run %d differs", i)
		}
	}
}

func TestResolveRejectsInvalidInput(t *testing.T) {
	res := scanFiles(t, fixtureFiles(t), content.Options{})
	bad := []string{"", "/etc/passwd", "../x.go", "a/../../x.go", "a/../b.go", "a//b.go", "./a.go", "a/./b.go", "a/", `a\b.go`, "C:/x.go", "a\x00b"}
	for _, p := range bad {
		t.Run(strconv.Quote(p), func(t *testing.T) {
			if c, err := content.Resolve(res, p, content.ResolveOptions{}); err == nil || c != nil {
				t.Errorf("Resolve(%q) = %v, %v; want an error", p, c, err)
			}
			if _, err := content.ResolveAll(res, []string{"ok.go", p}, content.ResolveOptions{}); err == nil || !strings.Contains(err.Error(), "resolve content") {
				t.Errorf("ResolveAll with %q: %v", p, err)
			}
		})
	}
	if _, err := content.Resolve(nil, "a.go", content.ResolveOptions{}); err == nil {
		t.Error("nil result accepted")
	}
	if _, err := content.Resolve(res, "a.go", content.ResolveOptions{MaxEntries: -1}); err == nil {
		t.Error("negative cap accepted")
	}
}
