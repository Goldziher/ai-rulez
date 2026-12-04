package content_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

const fixtureDir = "testdata/monorepo"

// fixtureFiles reads every file of the fixture into a name to text map.
func fixtureFiles(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(fixtureDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, readErr := os.ReadFile(p)
		if readErr != nil {
			return readErr
		}
		rel, relErr := filepath.Rel(fixtureDir, p)
		if relErr != nil {
			return relErr
		}
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("read the fixture: %v", err)
	}
	if len(files) == 0 {
		t.Fatalf("the fixture %s is empty", fixtureDir)
	}
	return files
}

// memOf returns an in-memory workspace holding files.
func memOf(files map[string]string) *airulez.MemWorkspace {
	ws := airulez.NewMemWorkspace()
	for name, text := range files {
		ws.Set(name, text, 0o644)
	}
	return ws
}

// scanFiles scans an in-memory workspace of files with opts and fails the test on
// an error.
func scanFiles(t *testing.T, files map[string]string, opts content.Options) *content.Result {
	t.Helper()
	res, err := content.Scan(t.Context(), memOf(files), opts)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return res
}

// itemAt returns the item of a source path.
func itemAt(t *testing.T, res *content.Result, path string) content.Item {
	t.Helper()
	for _, it := range res.Items {
		if it.Path == path {
			return it
		}
	}
	t.Fatalf("no item at %q among %d items", path, len(res.Items))
	return content.Item{}
}

func paths(items []content.Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Path)
	}
	return out
}

func problemCodes(it content.Item) []content.ProblemCode {
	var out []content.ProblemCode
	for _, p := range it.Problems {
		out = append(out, p.Code)
	}
	return out
}
