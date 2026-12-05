package graph_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/graph"
)

const fixtureDir = "../content/testdata/monorepo"

// overlay is added to the monorepo fixture of package content: it gives the
// fixture skill references, an ambiguous skill, a conflict between two rules and
// a rule nothing loads.
var overlay = map[string]string{
	".claude/agents/planner.md":             "---\nname: planner\ndescription: Plans work\nskills: [review, ui, dup, ghost]\n---\nYou plan.\n",
	"services/api/.claude/agents/helper.md": "---\nname: helper\ndescription: Helps\nskills: review\n---\nYou help.\n",
	".claude/skills/dup/SKILL.md":           "---\nname: dup\ndescription: One\n---\nOne.\n",
	".agents/skills/dup/SKILL.md":           "---\nname: dup\ndescription: Two\n---\nTwo.\n",
	".claude/rules/tone-a.md":               "---\nmodel: opus\n---\nBe brief.\n",
	".claude/rules/tone-b.md":               "---\nmodel: sonnet\n---\nBe thorough.\n",
}

// repoFiles are the files of the fixture repository the globs are matched against.
var repoFiles = []string{
	"main.go", "README.md", "packages/web/app.tsx", "services/api/handlers/user.go", "services/api/internal/store/store.go",
}

func fixtureTree(t *testing.T) map[string]string {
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
	if err != nil || len(files) == 0 {
		t.Fatalf("read the fixture %s: %v (%d files)", fixtureDir, err, len(files))
	}
	for name, text := range overlay {
		files[name] = text
	}
	return files
}

func scan(t *testing.T, files map[string]string, opts content.Options) *content.Result {
	t.Helper()
	ws := airulez.NewMemWorkspace()
	for name, text := range files {
		ws.Set(name, text, 0o644)
	}
	res, err := content.Scan(t.Context(), ws, opts)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return res
}

func build(t *testing.T, files map[string]string, opts graph.Options) *graph.Graph {
	t.Helper()
	g, err := graph.Build(scan(t, files, content.Options{}), opts)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return g
}

func fixtureGraph(t *testing.T) *graph.Graph {
	t.Helper()
	return build(t, fixtureTree(t), graph.Options{Files: repoFiles})
}
