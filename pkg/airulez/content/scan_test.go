package content_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

func TestScanMonorepoFixture(t *testing.T) {
	t.Parallel()
	res := scanFiles(t, fixtureFiles(t), content.Options{})
	if res.Truncated || len(res.Limits) != 0 {
		t.Fatalf("a small fixture is truncated: %+v", res.Limits)
	}

	tests := []struct {
		path       string
		kind       content.Kind
		dir        string
		format     string
		scope      content.ScopeKind
		activation content.Activation
	}{
		{"AGENTS.md", content.KindInstruction, ".", "agents", content.ScopeRoot, content.ActivationAlways},
		{"CLAUDE.md", content.KindInstruction, ".", "claude", content.ScopeRoot, content.ActivationAlways},
		{"GEMINI.md", content.KindInstruction, ".", "gemini", content.ScopeRoot, content.ActivationAlways},
		{".github/copilot-instructions.md", content.KindInstruction, ".", "copilot", content.ScopeRoot, content.ActivationAlways},
		{"services/api/AGENTS.md", content.KindInstruction, "services/api", "agents", content.ScopeSubtree, content.ActivationAlways},
		{"services/api/AGENTS.override.md", content.KindInstruction, "services/api", "agents", content.ScopeSubtree, content.ActivationAlways},
		{"services/api/internal/store/CLAUDE.md", content.KindInstruction, "services/api/internal/store", "claude", content.ScopeSubtree, content.ActivationAlways},
		{"services/api/.junie/guidelines.md", content.KindInstruction, "services/api", "junie", content.ScopeSubtree, content.ActivationAlways},
		{"packages/web/.github/copilot-instructions.md", content.KindInstruction, "packages/web", "copilot", content.ScopeSubtree, content.ActivationAlways},
		{"packages/web/.cursorrules", content.KindInstruction, "packages/web", "cursor", content.ScopeSubtree, content.ActivationAlways},
		{".claude/rules/go-style.md", content.KindRule, ".", "claude", content.ScopeGlobs, content.ActivationGlob},
		{".claude/rules/always.md", content.KindRule, ".", "claude", content.ScopeRoot, content.ActivationAlways},
		{".cursor/rules/go-style.mdc", content.KindRule, ".", "cursor", content.ScopeGlobs, content.ActivationGlob},
		{".cursor/rules/everywhere.mdc", content.KindRule, ".", "cursor", content.ScopeRoot, content.ActivationAlways},
		{".cursor/rules/model-picks.mdc", content.KindRule, ".", "cursor", content.ScopeRoot, content.ActivationSelected},
		{".cursor/rules/bare.mdc", content.KindRule, ".", "cursor", content.ScopeRoot, content.ActivationManual},
		{".github/instructions/go-style.instructions.md", content.KindRule, ".", "copilot", content.ScopeGlobs, content.ActivationGlob},
		{"services/api/.claude/rules/http.md", content.KindRule, "services/api", "claude", content.ScopeGlobs, content.ActivationGlob},
		{"services/api/.cursor/rules/db.mdc", content.KindRule, "services/api", "cursor", content.ScopeSubtree, content.ActivationAlways},
		{"packages/web/.kiro/steering/design.md", content.KindRule, "packages/web", "kiro", content.ScopeGlobs, content.ActivationGlob},
		{".claude/skills/review/SKILL.md", content.KindSkill, ".", "claude", content.ScopeRoot, content.ActivationManual},
		{".agents/skills/lint/SKILL.md", content.KindSkill, ".", "agents", content.ScopeGlobs, content.ActivationSelected},
		{"packages/web/.agents/skills/ui/SKILL.md", content.KindSkill, "packages/web", "agents", content.ScopeSubtree, content.ActivationSelected},
		{".claude/agents/planner.md", content.KindAgent, ".", "claude", content.ScopeRoot, content.ActivationSelected},
		{".github/agents/triage.agent.md", content.KindAgent, ".", "copilot", content.ScopeRoot, content.ActivationSelected},
		{".claude/commands/ship.md", content.KindCommand, ".", "claude", content.ScopeRoot, content.ActivationManual},
		{".agents/checks/security.md", content.KindCheck, ".", "agents", content.ScopeRoot, content.ActivationAlways},
		{"packages/web/.cursor/BUGBOT.md", content.KindCheck, "packages/web", "cursor", content.ScopeSubtree, content.ActivationAlways},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			t.Parallel()
			it := itemAt(t, res, tt.path)
			got := [...]any{it.Kind, it.Dir, it.Format, it.Load.Scope.Kind, it.Load.Activation, it.Load.Scope.Dir}
			want := [...]any{tt.kind, tt.dir, tt.format, tt.scope, tt.activation, tt.dir}
			if got != want {
				t.Errorf("kind/dir/format/scope/activation/scopedir = %v, want %v", got, want)
			}
			if it.Hash == "" || it.Size == 0 || it.Body == "" {
				t.Errorf("hash, size and body must be set: %q %d %d bytes", it.Hash, it.Size, len(it.Body))
			}
		})
	}

	broken := 0
	for _, it := range res.Items {
		if strings.HasPrefix(it.Path, "broken/") {
			broken++
		}
	}
	if want := len(tests) + broken; len(res.Items) != want {
		t.Errorf("the scan holds %d items, the table and the broken directory account for %d: %v", len(res.Items), want, paths(res.Items))
	}
	if broken != 4 {
		t.Errorf("broken/ holds %d items, want 4", broken)
	}
}

func TestScanSkipsNonContentDirectories(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"AGENTS.md":                      "# root\n",
		"node_modules/pkg/AGENTS.md":     "# dep\n",
		".git/hooks/AGENTS.md":           "# git\n",
		".ai-rulez/rules/own.md":         "# source\n",
		"vendor/.claude/rules/vendor.md": "# kept\n",
	}
	res := scanFiles(t, files, content.Options{})
	got := paths(res.Items)
	want := []string{"AGENTS.md", "vendor/.claude/rules/vendor.md"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("items = %v, want %v", got, want)
	}

	res = scanFiles(t, files, content.Options{Exclude: []string{"vendor/"}})
	if got := paths(res.Items); !reflect.DeepEqual(got, []string{"AGENTS.md"}) {
		t.Errorf("with vendor/ excluded items = %v", got)
	}
}

func TestScanScopeSummaries(t *testing.T) {
	t.Parallel()
	res := scanFiles(t, fixtureFiles(t), content.Options{})
	var dirs []string
	for _, s := range res.Scopes {
		dirs = append(dirs, s.Dir)
	}
	want := []string{".", "broken", "packages/web", "services/api", "services/api/internal/store"}
	if !reflect.DeepEqual(dirs, want) {
		t.Fatalf("scope dirs = %v, want %v", dirs, want)
	}
	api := res.Scopes[3]
	if !reflect.DeepEqual(api.Formats, []string{"agents", "claude", "cursor", "junie"}) || api.Counts[content.KindInstruction] != 3 || api.Counts[content.KindRule] != 2 {
		t.Errorf("services/api summary = %+v", api)
	}
}

func TestScanItemOrder(t *testing.T) {
	t.Parallel()
	res := scanFiles(t, fixtureFiles(t), content.Options{})
	depth := func(dir string) int {
		if dir == "." {
			return 0
		}
		return strings.Count(dir, "/") + 1
	}
	for i := 1; i < len(res.Items); i++ {
		a, b := res.Items[i-1], res.Items[i]
		if da, db := depth(a.Dir), depth(b.Dir); da > db || da == db && a.Dir > b.Dir {
			t.Fatalf("items %q and %q are not ordered by scope depth then scope", a.Path, b.Path)
		}
	}
}

func TestScanIsDeterministic(t *testing.T) {
	t.Parallel()
	files := fixtureFiles(t)
	first, err := json.Marshal(scanFiles(t, files, content.Options{}))
	if err != nil {
		t.Fatal(err)
	}
	// Go randomizes map iteration per range, and the in-memory workspace is a map:
	// insertion order and iteration order differ on every run.
	for i := range 25 {
		got, err := json.Marshal(scanFiles(t, files, content.Options{}))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(first) {
			t.Fatalf("scan %d differs from the first scan", i)
		}
	}
}

// TestScanDeterministicAcrossProcesses runs the scan in separate processes: a
// property of one process (hash seeds, allocation order) cannot hide there.
func TestScanDeterministicAcrossProcesses(t *testing.T) {
	if os.Getenv("CONTENT_SCAN_CHILD") != "" {
		ws, err := airulez.DirWorkspace(fixtureDir)
		if err != nil {
			t.Fatal(err)
		}
		res, err := content.Scan(context.Background(), ws, content.Options{})
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(os.Getenv("CONTENT_SCAN_OUT"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var outputs []string
	for i := range 4 {
		out := filepath.Join(t.TempDir(), "scan.json")
		cmd := exec.Command(exe, "-test.run=^TestScanDeterministicAcrossProcesses$") //nolint:gosec // the test binary re-running itself
		cmd.Env = append(os.Environ(), "CONTENT_SCAN_CHILD=1", "CONTENT_SCAN_OUT="+out)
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
			t.Fatalf("process %d scanned differently from process 0", i)
		}
	}
}

// gitCommit copies files into a new repository, adds links and commits it.
func gitCommit(t *testing.T, files map[string]string, links map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range links {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Skipf("symlinks are not available: %v", err)
		}
	}
	ident := []string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "-A"},
		append(slices.Clone(ident), "commit", "-q", "-m", "fixture"),
	} {
		cmd := exec.Command("git", args...) //nolint:gosec // fixed arguments
		cmd.Dir = dir
		if msg, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, msg)
		}
	}
	return dir
}

func TestScanSnapshotEqualsDirectory(t *testing.T) {
	t.Parallel()
	links := map[string]string{
		"services/api/CLAUDE.md": "AGENTS.md",           // an in-root link, read through
		"packages/web/AGENTS.md": "../../../outside.md", // a link out of the root
		"linked-dir/AGENTS.md":   "../docs",             // a link onto a directory marks no item
		"linked-rules/.claude":   "../services/api/.claude",
		"loop/AGENTS.md":         "AGENTS.md", // a link onto itself
	}
	dir := gitCommit(t, fixtureFiles(t), links)
	dirWS, err := airulez.DirWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := airulez.GitSnapshot(t.Context(), dir, "HEAD", nil)
	if err != nil {
		t.Fatalf("GitSnapshot: %v", err)
	}
	fromDir, err := content.Scan(t.Context(), dirWS, content.Options{})
	if err != nil {
		t.Fatal(err)
	}
	fromSnap, err := content.Scan(t.Context(), snap, content.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromDir, fromSnap) {
		a, _ := json.Marshal(fromDir)
		b, _ := json.Marshal(fromSnap)
		t.Fatalf("a directory scan and a snapshot scan differ:\n%s\n%s", a, b)
	}
	if got := itemAt(t, fromSnap, "services/api/CLAUDE.md"); got.Body != "# API service\n" || got.Hash == "" {
		t.Errorf("the in-root link was not read through: %q", got.Body)
	}
	if got := itemAt(t, fromSnap, "loop/AGENTS.md"); !slices.Contains(problemCodes(got), content.ProblemUnreadable) {
		t.Errorf("a link onto itself is not reported unreadable: %+v", got.Problems)
	}
	outside := itemAt(t, fromSnap, "packages/web/AGENTS.md")
	if !slices.Contains(problemCodes(outside), content.ProblemSymlinkOutside) || outside.Hash != "" || outside.Body != "" {
		t.Errorf("the escaping link is not reported unread: %+v", outside.Problems)
	}
	for _, it := range fromSnap.Items {
		if strings.HasPrefix(it.Path, "linked-dir/") || strings.HasPrefix(it.Path, "linked-rules/") {
			t.Errorf("an item was found through a linked directory: %s", it.Path)
		}
	}
}
