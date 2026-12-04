package content_test

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

func TestScanLimits(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"AGENTS.md":                 "# root\n",
		"a/AGENTS.md":               "# a\n",
		"a/b/AGENTS.md":             "# b\n",
		"a/b/c/AGENTS.md":           "# c\n",
		"a/b/c/d/e/f/g/AGENTS.md":   "# deep\n",
		"z/CLAUDE.md":               "# z\n",
		"big/AGENTS.md":             "# big\n" + strings.Repeat("x", 100),
		".claude/rules/one.md":      "one\n",
		".claude/rules/two.md":      "two\n",
		".claude/rules/three.md":    "three\n",
		".claude/rules/nested/x.md": "x\n",
	}
	tests := []struct {
		name      string
		limits    content.Limits
		wantHits  []content.LimitHit
		wantPaths func(t *testing.T, got []string)
	}{
		{
			name:   "max items keeps the shallowest scopes",
			limits: content.Limits{MaxItems: 3},
			wantHits: []content.LimitHit{
				{Limit: content.LimitItems, Max: 3, Skipped: 8},
			},
			wantPaths: func(t *testing.T, got []string) {
				t.Helper()
				if len(got) != 3 {
					t.Errorf("got %d items: %v", len(got), got)
				}
				for _, p := range got {
					if strings.Count(p, "/") > 2 && !strings.HasPrefix(p, ".claude") {
						t.Errorf("a deep item survived the cut: %s", p)
					}
				}
			},
		},
		{
			name:   "max depth leaves deeper directories out",
			limits: content.Limits{MaxDepth: 3},
			wantHits: []content.LimitHit{
				{Limit: content.LimitDepth, Max: 3, Skipped: 1},
			},
			wantPaths: func(t *testing.T, got []string) {
				t.Helper()
				for _, p := range got {
					if strings.Contains(p, "/d/") {
						t.Errorf("an item below the depth limit was read: %s", p)
					}
				}
			},
		},
		{
			name:   "max entries stops the walk",
			limits: content.Limits{MaxEntries: 4},
			wantHits: []content.LimitHit{
				{Limit: content.LimitEntries, Max: 4},
			},
			wantPaths: func(t *testing.T, got []string) {
				t.Helper()
				if len(got) >= len(files) {
					t.Errorf("the walk was not cut: %d items", len(got))
				}
			},
		},
		{
			name:   "max file bytes truncates one file",
			limits: content.Limits{MaxFileBytes: 20},
			wantHits: []content.LimitHit{
				{Limit: content.LimitFileBytes, Max: 20, Skipped: 1},
			},
			wantPaths: func(t *testing.T, got []string) {
				t.Helper()
				if len(got) != len(files) {
					t.Errorf("a truncated file must stay an item: %d items, want %d", len(got), len(files))
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := scanFiles(t, files, content.Options{Limits: tt.limits})
			if !res.Truncated {
				t.Error("Truncated is false although a limit was hit")
			}
			if !reflect.DeepEqual(res.Limits, tt.wantHits) {
				t.Errorf("limits = %+v, want %+v", res.Limits, tt.wantHits)
			}
			tt.wantPaths(t, paths(res.Items))
		})
	}
}

func TestScanTruncatedFileKeepsWhatWasRead(t *testing.T) {
	t.Parallel()
	body := "# big\n" + strings.Repeat("x", 100)
	res := scanFiles(t, map[string]string{"AGENTS.md": body}, content.Options{Limits: content.Limits{MaxFileBytes: 20}})
	it := itemAt(t, res, "AGENTS.md")
	if it.Size != int64(len(body)) || len(it.Body) != 20 || it.Body != body[:20] {
		t.Errorf("size %d, body %q: want the whole size and the first 20 bytes", it.Size, it.Body)
	}
	if got := problemCodes(it); !reflect.DeepEqual(got, []content.ProblemCode{content.ProblemTruncated}) {
		t.Errorf("problems = %v, want truncated", got)
	}
	if it.Hash == "" {
		t.Error("a truncated item has no hash of what was read")
	}
}

func TestScanWithinLimitsIsNotTruncated(t *testing.T) {
	t.Parallel()
	res := scanFiles(t, map[string]string{"AGENTS.md": "# a\n"}, content.Options{Limits: content.Limits{MaxItems: 1, MaxFileBytes: 4, MaxEntries: 1, MaxDepth: 1}})
	if res.Truncated || len(res.Limits) != 0 {
		t.Errorf("exactly at every limit must not truncate: %+v", res.Limits)
	}
}

func TestScanRejectsNegativeLimits(t *testing.T) {
	t.Parallel()
	for _, l := range []content.Limits{{MaxItems: -1}, {MaxFileBytes: -1}, {MaxDepth: -1}, {MaxEntries: -1}, {MaxImportDepth: -1}, {MaxImports: -1}} {
		if _, err := content.Scan(t.Context(), airulez.NewMemWorkspace(), content.Options{Limits: l}); err == nil {
			t.Errorf("limits %+v were accepted", l)
		}
	}
}

func TestScanCanceledContext(t *testing.T) {
	t.Parallel()
	canceled, stop := context.WithCancel(t.Context())
	stop()
	if _, err := content.Scan(canceled, memOf(fixtureFiles(t)), content.Options{}); err == nil {
		t.Error("a canceled context did not stop the scan")
	}
}

// failingWorkspace fails to open the files named in fail.
type failingWorkspace struct {
	airulez.Workspace
	fail map[string]bool
}

func (w failingWorkspace) Open(name string) (fs.File, error) {
	if w.fail[name] {
		return nil, fmt.Errorf("open %s: %w", name, io.ErrClosedPipe)
	}
	return w.Workspace.Open(name) //nolint:wrapcheck // a test double
}

func TestScanUnreadableFileKeepsItem(t *testing.T) {
	t.Parallel()
	ws := failingWorkspace{Workspace: memOf(map[string]string{"AGENTS.md": "# a\n", "CLAUDE.md": "# c\n"}), fail: map[string]bool{"AGENTS.md": true}}
	res, err := content.Scan(t.Context(), ws, content.Options{})
	if err != nil {
		t.Fatal(err)
	}
	bad := itemAt(t, res, "AGENTS.md")
	if got := problemCodes(bad); !reflect.DeepEqual(got, []content.ProblemCode{content.ProblemUnreadable}) || bad.Hash != "" || bad.Body != "" {
		t.Errorf("unreadable item: problems %v hash %q body %q", got, bad.Hash, bad.Body)
	}
	if good := itemAt(t, res, "CLAUDE.md"); len(good.Problems) != 0 {
		t.Errorf("a readable neighbor has problems: %v", good.Problems)
	}
}
