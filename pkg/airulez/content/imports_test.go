package content_test

import (
	"reflect"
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
