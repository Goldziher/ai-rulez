package content_test

import (
	"reflect"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

// loadOf scans one file and returns the load of its only item.
func loadOf(t *testing.T, path, text string) content.Load {
	t.Helper()
	res := scanFiles(t, map[string]string{path: text}, content.Options{})
	return itemAt(t, res, path).Load
}

// TestFormatKeyMapping is one fixture per format key: the native key and the
// generic fields it becomes. It is the table of the documentation.
func TestFormatKeyMapping(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		path       string
		front      string
		activation content.Activation
		scope      content.ScopeKind
		globs      []string
		exclusions []string
		unmapped   []string
		noteCodes  []string
	}{
		{name: "claude rule paths list", path: ".claude/rules/r.md", front: "paths:\n  - src/**\n  - '*.go'", activation: content.ActivationGlob, scope: content.ScopeGlobs, globs: []string{"src/**", "*.go"}},
		{name: "claude rule paths string with commas", path: ".claude/rules/r.md", front: "paths: src/**, lib/**", activation: content.ActivationGlob, scope: content.ScopeGlobs, globs: []string{"src/**", "lib/**"}},
		{name: "claude rule without keys", path: ".claude/rules/r.md", front: "", activation: content.ActivationAlways, scope: content.ScopeRoot},
		{name: "cursor globs", path: ".cursor/rules/r.mdc", front: "globs: '*.ts'", activation: content.ActivationGlob, scope: content.ScopeGlobs, globs: []string{"*.ts"}},
		{name: "cursor alwaysApply", path: ".cursor/rules/r.mdc", front: "alwaysApply: true", activation: content.ActivationAlways, scope: content.ScopeRoot},
		{name: "cursor alwaysApply drops globs with a note", path: ".cursor/rules/r.mdc", front: "alwaysApply: true\nglobs: '*.ts'", activation: content.ActivationAlways, scope: content.ScopeRoot, noteCodes: []string{"approximated"}},
		{name: "cursor description only is selected", path: ".cursor/rules/r.mdc", front: "description: Use for APIs", activation: content.ActivationSelected, scope: content.ScopeRoot, noteCodes: []string{"approximated"}},
		{name: "cursor no keys is manual", path: ".cursor/rules/r.mdc", front: "title: x", activation: content.ActivationManual, scope: content.ScopeRoot, unmapped: []string{"title"}, noteCodes: []string{"approximated"}},
		{name: "copilot applyTo", path: ".github/instructions/r.instructions.md", front: "applyTo: '**/*.py'", activation: content.ActivationGlob, scope: content.ScopeGlobs, globs: []string{"**/*.py"}},
		{name: "copilot applyTo everything", path: ".github/instructions/r.instructions.md", front: "applyTo: '**'", activation: content.ActivationAlways, scope: content.ScopeRoot},
		{name: "copilot applyTo everything with whitespace", path: ".github/instructions/r.instructions.md", front: "applyTo: ' ** '", activation: content.ActivationAlways, scope: content.ScopeRoot},
		{name: "copilot excludeAgent", path: ".github/instructions/r.instructions.md", front: "applyTo: '**'\nexcludeAgent: code-review", activation: content.ActivationAlways, scope: content.ScopeRoot, exclusions: []string{"code-review"}},
		{name: "kiro fileMatch", path: ".kiro/steering/r.md", front: "inclusion: fileMatch\nfileMatchPattern: '*.tsx'", activation: content.ActivationGlob, scope: content.ScopeGlobs, globs: []string{"*.tsx"}},
		{name: "kiro manual", path: ".kiro/steering/r.md", front: "inclusion: manual", activation: content.ActivationManual, scope: content.ScopeRoot},
		{name: "kiro always", path: ".kiro/steering/r.md", front: "inclusion: always", activation: content.ActivationAlways, scope: content.ScopeRoot},
		{name: "kiro auto is selected", path: ".kiro/steering/r.md", front: "inclusion: auto\ndescription: d", activation: content.ActivationSelected, scope: content.ScopeRoot},
		{name: "windsurf model_decision", path: ".windsurf/rules/r.md", front: "trigger: model_decision\ndescription: d", activation: content.ActivationSelected, scope: content.ScopeRoot},
		{name: "windsurf glob trigger", path: ".windsurf/rules/r.md", front: "trigger: glob\nglobs: '*.rs'", activation: content.ActivationGlob, scope: content.ScopeGlobs, globs: []string{"*.rs"}},
		{name: "windsurf always_on", path: ".windsurf/rules/r.md", front: "trigger: always_on", activation: content.ActivationAlways, scope: content.ScopeRoot},
		{name: "windsurf manual", path: ".windsurf/rules/r.md", front: "trigger: manual", activation: content.ActivationManual, scope: content.ScopeRoot},
		{name: "unknown trigger value is noted", path: ".windsurf/rules/r.md", front: "trigger: whenever", activation: content.ActivationAlways, scope: content.ScopeRoot, noteCodes: []string{"invalid_value"}},
		{name: "rule priority has no field", path: ".claude/rules/r.md", front: "priority: high", activation: content.ActivationAlways, scope: content.ScopeRoot, unmapped: []string{"priority"}},
		{name: "skill default is selected", path: ".claude/skills/s/SKILL.md", front: "name: s\ndescription: d", activation: content.ActivationSelected, scope: content.ScopeRoot},
		{name: "skill disable-model-invocation is manual", path: ".claude/skills/s/SKILL.md", front: "disable-model-invocation: true", activation: content.ActivationManual, scope: content.ScopeRoot},
		{name: "skill paths scope it", path: ".agents/skills/s/SKILL.md", front: "paths: ['docs/**']", activation: content.ActivationSelected, scope: content.ScopeGlobs, globs: []string{"docs/**"}},
		{name: "skill tool keys are unmapped", path: ".claude/skills/s/SKILL.md", front: "allowed-tools: Read\nlicense: MIT", activation: content.ActivationSelected, scope: content.ScopeRoot, unmapped: []string{"allowed-tools", "license"}},
		{name: "agent is selected", path: ".claude/agents/a.md", front: "name: a\ndescription: d\nmodel: opus\ntools: Read", activation: content.ActivationSelected, scope: content.ScopeRoot, unmapped: []string{"model", "tools"}},
		{name: "command is manual", path: ".claude/commands/c.md", front: "description: d\nargument-hint: x", activation: content.ActivationManual, scope: content.ScopeRoot, unmapped: []string{"argument-hint"}},
		{name: "check is always", path: ".agents/checks/c.md", front: "description: d\nseverity-default: high", activation: content.ActivationAlways, scope: content.ScopeRoot, unmapped: []string{"severity-default"}},
		{name: "scope key of the wrong type fails closed", path: ".claude/rules/r.md", front: "paths: 5", activation: content.ActivationManual, scope: content.ScopeRoot, noteCodes: []string{"scope_unreadable"}},
		{name: "nested rule is owned by its directory", path: "svc/.claude/rules/r.md", front: "paths: 'x/**'", activation: content.ActivationGlob, scope: content.ScopeGlobs, globs: []string{"x/**"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			text := "body\n"
			if tt.front != "" {
				text = "---\n" + tt.front + "\n---\nbody\n"
			}
			l := loadOf(t, tt.path, text)
			if l.Activation != tt.activation || l.Scope.Kind != tt.scope {
				t.Errorf("activation %q scope %q, want %q %q", l.Activation, l.Scope.Kind, tt.activation, tt.scope)
			}
			if !reflect.DeepEqual(l.Scope.Globs, tt.globs) {
				t.Errorf("globs = %v, want %v", l.Scope.Globs, tt.globs)
			}
			if !reflect.DeepEqual(l.Exclusions, tt.exclusions) {
				t.Errorf("exclusions = %v, want %v", l.Exclusions, tt.exclusions)
			}
			if !reflect.DeepEqual(l.Unmapped, tt.unmapped) {
				t.Errorf("unmapped = %v, want %v", l.Unmapped, tt.unmapped)
			}
			var codes []string
			for _, n := range l.Notes {
				codes = append(codes, n.Code)
			}
			if !reflect.DeepEqual(codes, tt.noteCodes) {
				t.Errorf("note codes = %v, want %v", codes, tt.noteCodes)
			}
		})
	}
}

// TestUnmappedKeysStayInFrontmatter proves a key with no generic field is
// reported and still present, never dropped.
func TestUnmappedKeysStayInFrontmatter(t *testing.T) {
	t.Parallel()
	res := scanFiles(t, map[string]string{".claude/agents/a.md": "---\nname: a\nmodel: opus\ncolor: red\n---\nx\n"}, content.Options{})
	it := itemAt(t, res, ".claude/agents/a.md")
	for _, key := range it.Load.Unmapped {
		if _, ok := it.Frontmatter.Fields[key]; !ok {
			t.Errorf("unmapped key %q is not in the frontmatter", key)
		}
	}
	if !reflect.DeepEqual(it.Load.Unmapped, []string{"color", "model"}) {
		t.Errorf("unmapped = %v", it.Load.Unmapped)
	}
}

// TestSameRuleInTwoFormatsNormalizesEqually writes one logical rule in each
// rule format; the items differ in their origin only.
func TestSameRuleInTwoFormatsNormalizesEqually(t *testing.T) {
	t.Parallel()
	forms := map[string]string{
		".claude/rules/style.md":                     "---\ndescription: Style\npaths: ['src/**/*.go']\n---\nUse gofmt.\n",
		".cursor/rules/style.mdc":                    "---\ndescription: Style\nglobs: 'src/**/*.go'\n---\nUse gofmt.\n",
		".github/instructions/style.instructions.md": "---\ndescription: Style\napplyTo: 'src/**/*.go'\n---\nUse gofmt.\n",
		".kiro/steering/style.md":                    "---\ndescription: Style\ninclusion: fileMatch\nfileMatchPattern: 'src/**/*.go'\n---\nUse gofmt.\n",
		".windsurf/rules/style.md":                   "---\ndescription: Style\ntrigger: glob\nglobs: 'src/**/*.go'\n---\nUse gofmt.\n",
	}
	var first content.Load
	var firstPath string
	for path, text := range forms {
		l := loadOf(t, path, text)
		if firstPath == "" {
			first, firstPath = l, path
			continue
		}
		if !reflect.DeepEqual(l, first) {
			t.Errorf("%s normalizes to %+v, %s to %+v", path, l, firstPath, first)
		}
	}
	if first.Name != "style" || first.Activation != content.ActivationGlob || !reflect.DeepEqual(first.Scope.Globs, []string{"src/**/*.go"}) {
		t.Errorf("the shared load is not the expected one: %+v", first)
	}
}

func TestScopeContains(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		scope content.Scope
		path  string
		want  bool
	}{
		{"root contains everything", content.NewScope(".", nil), "a/b/c.go", true},
		{"subtree contains its files", content.NewScope("svc/api", nil), "svc/api/main.go", true},
		{"subtree contains deep files", content.NewScope("svc/api", nil), "svc/api/x/y/z.go", true},
		{"subtree excludes a sibling with the same prefix", content.NewScope("svc/api", nil), "svc/api2/main.go", false},
		{"subtree excludes the parent", content.NewScope("svc/api", nil), "svc/main.go", false},
		{"globs under the root", content.NewScope(".", []string{"**/*.go"}), "a/b.go", true},
		{"globs miss", content.NewScope(".", []string{"**/*.go"}), "a/b.py", false},
		{"globs are relative to the directory", content.NewScope("svc", []string{"handlers/**"}), "svc/handlers/x.go", true},
		{"globs relative to the directory do not match above it", content.NewScope("svc", []string{"handlers/**"}), "handlers/x.go", false},
		{"globs outside the directory", content.NewScope("svc", []string{"**/*.go"}), "other/x.go", false},
		{"an uncompilable glob matches nothing", content.NewScope(".", []string{"["}), "a.go", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.scope.Contains(tt.path); got != tt.want {
				t.Errorf("Contains(%q) = %t, want %t", tt.path, got, tt.want)
			}
		})
	}
}

func TestNewScope(t *testing.T) {
	t.Parallel()
	tests := []struct {
		dir   string
		globs []string
		want  content.ScopeKind
	}{
		{".", nil, content.ScopeRoot},
		{"a", nil, content.ScopeSubtree},
		{".", []string{"*.go"}, content.ScopeGlobs},
		{"a", []string{"*.go"}, content.ScopeGlobs},
	}
	for _, tt := range tests {
		if got := content.NewScope(tt.dir, tt.globs).Kind; got != tt.want {
			t.Errorf("NewScope(%q, %v).Kind = %q, want %q", tt.dir, tt.globs, got, tt.want)
		}
	}
}

func item(path, dir string, override bool) content.Item {
	return content.Item{Path: path, Dir: dir, Override: override, Load: content.Load{Scope: content.NewScope(dir, nil)}}
}

func TestPrecedence(t *testing.T) {
	t.Parallel()
	in := []content.Item{
		item("AGENTS.md", ".", false),
		item("svc/api/b.md", "svc/api", false),
		item("svc/api/a.md", "svc/api", false),
		item("svc/api/AGENTS.override.md", "svc/api", true),
		item("svc/CLAUDE.md", "svc", false),
		item("svc/api/internal/AGENTS.md", "svc/api/internal", false),
		item("CLAUDE.md", ".", false),
	}
	want := []string{
		"svc/api/internal/AGENTS.md", // the nearest scope first
		"svc/api/AGENTS.override.md", // then an override over its siblings
		"svc/api/a.md",               // then lexical order
		"svc/api/b.md",
		"svc/CLAUDE.md",
		"AGENTS.md",
		"CLAUDE.md",
	}
	for _, perm := range [][]int{{0, 1, 2, 3, 4, 5, 6}, {6, 5, 4, 3, 2, 1, 0}, {3, 0, 6, 1, 5, 2, 4}} {
		shuffled := make([]content.Item, 0, len(in))
		for _, i := range perm {
			shuffled = append(shuffled, in[i])
		}
		if got := paths(content.Precedence(shuffled)); !reflect.DeepEqual(got, want) {
			t.Errorf("order %v: got %v, want %v", perm, got, want)
		}
	}
	if content.Compare(in[0], in[0]) != 0 {
		t.Error("an item does not compare equal to itself")
	}
	if got := paths(in); got[0] != "AGENTS.md" || got[1] != "svc/api/b.md" {
		t.Error("Precedence reordered its argument")
	}
}
