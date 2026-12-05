package content_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

func TestScanImports(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		files  map[string]string
		limits content.Limits
		// want lists status per import, depth first, as "ref:status".
		want []string
	}{
		{
			name:  "relative import resolves from the importing file",
			files: map[string]string{"pkg/AGENTS.md": "see @./a.md\n", "pkg/a.md": "a\n"},
			want:  []string{"./a.md:resolved"},
		},
		{
			name:  "import is relative to the file, not the scope",
			files: map[string]string{"pkg/AGENTS.md": "@../shared/s.md\n", "shared/s.md": "s\n"},
			want:  []string{"../shared/s.md:resolved"},
		},
		{
			name:  "a missing target is reported",
			files: map[string]string{"AGENTS.md": "@nope.md\n"},
			want:  []string{"nope.md:missing"},
		},
		{
			name:  "a path that leaves the root is refused",
			files: map[string]string{"pkg/AGENTS.md": "@../../etc/x.md\n"},
			want:  []string{"../../etc/x.md:outside_root"},
		},
		{
			name:  "absolute and home paths are refused",
			files: map[string]string{"AGENTS.md": "@/etc/passwd.md and @~/notes.md\n"},
			want:  []string{"/etc/passwd.md:outside_root", "~/notes.md:outside_root"},
		},
		{
			name:  "a cycle is detected",
			files: map[string]string{"AGENTS.md": "@a.md\n", "a.md": "@b.md\n", "b.md": "@a.md\n"},
			want:  []string{"a.md:resolved", "b.md:resolved", "a.md:cycle"},
		},
		{
			name:  "a file importing itself is a cycle",
			files: map[string]string{"AGENTS.md": "@AGENTS.md\n"},
			want:  []string{"AGENTS.md:cycle"},
		},
		{
			name:   "depth is bounded",
			files:  map[string]string{"AGENTS.md": "@a.md\n", "a.md": "@b.md\n", "b.md": "@c.md\n", "c.md": "end\n"},
			limits: content.Limits{MaxImportDepth: 2},
			want:   []string{"a.md:resolved", "b.md:resolved", "c.md:too_deep"},
		},
		{
			name:   "the number of imports is bounded",
			files:  map[string]string{"AGENTS.md": "@a.md @b.md @c.md\n", "a.md": "a", "b.md": "b", "c.md": "c"},
			limits: content.Limits{MaxImports: 2},
			want:   []string{"a.md:resolved", "b.md:resolved", "c.md:limit"},
		},
		{
			name: "code is not scanned for imports",
			files: map[string]string{
				"AGENTS.md": "```\n@fenced.md\n```\n~~~\n@tilde.md\n~~~\nuse `@span.md` and @real.md\n",
				"real.md":   "r",
			},
			want: []string{"real.md:resolved"},
		},
		{
			name:  "mentions and URLs are not imports",
			files: map[string]string{"AGENTS.md": "ping @someone, mail a@b.md, see https://x.io/@y.md, @pkg/name\n"},
			want:  nil,
		},
		{
			name:  "a directory target is unreadable",
			files: map[string]string{"AGENTS.md": "@./docs.md\n", "docs.md/inner.txt": "x"},
			want:  []string{"./docs.md:unreadable"},
		},
		{
			name:  "rules import too",
			files: map[string]string{".claude/rules/r.md": "@../../a.md\n", "a.md": "a"},
			want:  []string{"../../a.md:resolved"},
		},
		{
			name:  "a skill body is not scanned for imports",
			files: map[string]string{".claude/skills/s/SKILL.md": "---\nname: s\n---\n@a.md\n", "a.md": "a"},
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := scanFiles(t, tt.files, content.Options{Limits: tt.limits})
			var got []string
			for _, it := range res.Items {
				flat(it.Load.Imports, &got)
				if len(it.Load.Imports) > 0 && it.Path != "AGENTS.md" && it.Path != "pkg/AGENTS.md" && it.Path != ".claude/rules/r.md" {
					t.Errorf("unexpected imports on %s", it.Path)
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("imports = %v, want %v", got, tt.want)
			}
		})
	}
}

func flat(imports []content.Import, out *[]string) {
	for _, im := range imports {
		*out = append(*out, im.Ref+":"+string(im.Status))
		flat(im.Imports, out)
	}
}

func TestScanImportLinesAndProblems(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"AGENTS.md": "---\ndescription: d\n---\n# t\n\n@missing.md\n",
	}
	res := scanFiles(t, files, content.Options{})
	it := itemAt(t, res, "AGENTS.md")
	if len(it.Load.Imports) != 1 || it.Load.Imports[0].Line != 6 {
		t.Fatalf("the import is on line 6 of the file: %+v", it.Load.Imports)
	}
	if got := problemCodes(it); !reflect.DeepEqual(got, []content.ProblemCode{content.ProblemUnresolvedImport}) {
		t.Errorf("problems = %v", got)
	}
}

func TestScanSymlinkEscapes(t *testing.T) {
	t.Parallel()
	ws := airulez.NewMemWorkspace()
	ws.Set("AGENTS.md", "@docs/x.md @link.md @inner.md\n", 0o644)
	ws.Set("inner-target.md", "inside\n", 0o644)
	ws.Symlink("inner.md", "inner-target.md")
	ws.Symlink("docs", "../elsewhere")         // a directory link out of the root
	ws.Symlink("link.md", "../secret.md")      // a file link out of the root
	ws.Symlink("CLAUDE.md", "../secret.md")    // an item that is a link out of the root
	ws.Symlink("GEMINI.md", "inner-target.md") // an item that is a link inside the root
	res, err := content.Scan(t.Context(), ws, content.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var statuses []string
	flat(itemAt(t, res, "AGENTS.md").Load.Imports, &statuses)
	want := []string{"docs/x.md:outside_root", "link.md:outside_root", "inner.md:resolved"}
	if !reflect.DeepEqual(statuses, want) {
		t.Errorf("imports = %v, want %v", statuses, want)
	}
	if got := itemAt(t, res, "CLAUDE.md"); !reflect.DeepEqual(problemCodes(got), []content.ProblemCode{content.ProblemSymlinkOutside}) || got.Body != "" {
		t.Errorf("an item linking out of the root: %v body %q", got.Problems, got.Body)
	}
	if got := itemAt(t, res, "GEMINI.md"); got.Body != "inside\n" || len(got.Problems) != 0 {
		t.Errorf("an item linking inside the root: %q %v", got.Body, got.Problems)
	}
}

func TestScanImportBaseIsTheLinkLocation(t *testing.T) {
	t.Parallel()
	ws := airulez.NewMemWorkspace()
	ws.Set("shared/source.md", "@./x.md\n", 0o644)
	ws.Set("shared/x.md", "shared\n", 0o644)
	ws.Set("pkg/x.md", "pkg\n", 0o644)
	ws.Set("AGENTS.md", "@pkg/AGENTS.md\n", 0o644)
	ws.Symlink("pkg/AGENTS.md", "../shared/source.md")
	res, err := content.Scan(t.Context(), ws, content.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var asItem, asImport []string
	flat(itemAt(t, res, "pkg/AGENTS.md").Load.Imports, &asItem)
	flat(itemAt(t, res, "AGENTS.md").Load.Imports, &asImport)
	if got := itemAt(t, res, "pkg/AGENTS.md").Load.Imports[0].Path; got != "pkg/x.md" {
		t.Errorf("as an item resolved %s, want pkg/x.md", got)
	}
	if got := itemAt(t, res, "AGENTS.md").Load.Imports[0].Imports[0].Path; got != "pkg/x.md" {
		t.Errorf("as an import resolved %s, want pkg/x.md", got)
	}
	if want := []string{"./x.md:resolved"}; !reflect.DeepEqual(asItem, want) {
		t.Errorf("as an item = %v, want %v", asItem, want)
	}
	if want := []string{"pkg/AGENTS.md:resolved", "./x.md:resolved"}; !reflect.DeepEqual(asImport, want) {
		t.Errorf("as an import = %v, want %v", asImport, want)
	}
}

func TestScanImportLimitsAndTruncationAreReported(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		files  map[string]string
		limits content.Limits
		want   content.LimitHit
	}{
		{
			name:   "too many imports",
			files:  map[string]string{"AGENTS.md": "@a.md @b.md @c.md\n", "a.md": "a", "b.md": "b", "c.md": "c"},
			limits: content.Limits{MaxImports: 2},
			want:   content.LimitHit{Limit: content.LimitImports, Max: 2, Skipped: 1},
		},
		{
			name:   "imports too deep",
			files:  map[string]string{"AGENTS.md": "@a.md\n", "a.md": "@b.md\n", "b.md": "b"},
			limits: content.Limits{MaxImportDepth: 1},
			want:   content.LimitHit{Limit: content.LimitImportDepth, Max: 1, Skipped: 1},
		},
		{
			name:   "truncated import",
			files:  map[string]string{"AGENTS.md": "@big.md\n", "big.md": strings.Repeat("x", 100)},
			limits: content.Limits{MaxFileBytes: 50},
			want:   content.LimitHit{Limit: content.LimitFileBytes, Max: 50, Skipped: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := scanFiles(t, tt.files, content.Options{Limits: tt.limits})
			if !res.Truncated || !reflect.DeepEqual(res.Limits, []content.LimitHit{tt.want}) {
				t.Errorf("truncated = %v, limits = %+v, want %+v", res.Truncated, res.Limits, tt.want)
			}
		})
	}
	res := scanFiles(t, tests[2].files, content.Options{Limits: tests[2].limits})
	im := itemAt(t, res, "AGENTS.md").Load.Imports[0]
	if !im.Truncated || im.Size != 100 || !slices.Contains(problemCodes(itemAt(t, res, "AGENTS.md")), content.ProblemTruncated) {
		t.Errorf("a truncated import reads as complete: %+v", im)
	}
}

// swapWorkspace opens another file than the one asked for, as a parent
// directory swapped for a link between the check and the open would.
type swapWorkspace struct {
	airulez.Workspace
	from, to string
}

func (w swapWorkspace) Open(name string) (fs.File, error) {
	if name == w.from {
		name = w.to
	}
	return w.Workspace.Open(name)
}

func TestScanRefusesAFileSwappedBetweenCheckAndOpen(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, text := range map[string]string{"AGENTS.md": "# safe\n", "other.md": "# secret\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := airulez.DirWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	res, err := content.Scan(t.Context(), swapWorkspace{Workspace: ws, from: "AGENTS.md", to: "other.md"}, content.Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := itemAt(t, res, "AGENTS.md")
	if got.Body != "" || !slices.Contains(problemCodes(got), content.ProblemUnreadable) {
		t.Errorf("a swapped file was read: body %q, problems %v", got.Body, got.Problems)
	}
}

// foreignInfo is file info from a workspace outside this module: it carries
// system data that os.SameFile cannot compare.
type foreignInfo struct{ fs.FileInfo }

func (foreignInfo) Sys() any { return struct{}{} }

// foreignFile reports foreignInfo from Stat.
type foreignFile struct{ fs.File }

func (f foreignFile) Stat() (fs.FileInfo, error) {
	info, err := f.File.Stat()
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return foreignInfo{info}, nil
}

// foreignWorkspace wraps every file info in foreignInfo, as a Workspace
// implemented outside this repository would.
type foreignWorkspace struct {
	airulez.Workspace
	from, to string
}

func (w foreignWorkspace) Lstat(name string) (fs.FileInfo, error) {
	info, err := w.Workspace.Lstat(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return foreignInfo{info}, nil
}

func (w foreignWorkspace) Open(name string) (fs.File, error) {
	if name == w.from {
		name = w.to
	}
	f, err := w.Workspace.Open(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return foreignFile{f}, nil
}

func TestScanForeignWorkspaceFileInfo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, text := range map[string]string{"AGENTS.md": "# safe\n", "other.md": "# secret\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := airulez.DirWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		to       string
		wantBody string
		wantBad  bool
	}{
		{name: "an unchanged file is read", to: "AGENTS.md", wantBody: "# safe\n"},
		{name: "a swap to a file of another size is refused", to: "other.md", wantBad: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := content.Scan(t.Context(), foreignWorkspace{Workspace: ws, from: "AGENTS.md", to: tt.to}, content.Options{})
			if err != nil {
				t.Fatal(err)
			}
			got := itemAt(t, res, "AGENTS.md")
			bad := slices.Contains(problemCodes(got), content.ProblemUnreadable)
			if got.Body != tt.wantBody || bad != tt.wantBad {
				t.Errorf("body %q, problems %v; want body %q, unreadable %v", got.Body, got.Problems, tt.wantBody, tt.wantBad)
			}
		})
	}
}
