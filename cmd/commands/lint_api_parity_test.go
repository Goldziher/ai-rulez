package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/internal/testutil"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
)

const parityConfig = "version = \"5.0\"\nname = \"svc\"\npresets = [\"claude\"]\n"

func parityFiles(extraConfig string) map[string]string {
	return map[string]string{
		".ai-rulez/config.toml":            parityConfig + extraConfig,
		".ai-rulez/rules/links.md":         "---\ndescription: links to the guide\n---\nSee [guide](../context/guide.md) and [gone](missing.md).\n",
		".ai-rulez/rules/unrelated.md":     "---\ndescription: untouched\n---\nSee [nothing](nowhere.md).\n",
		".ai-rulez/context/guide.md":       "---\ndescription: the guide\n---\n# Guide\n",
		".ai-rulez/skills/deploy/SKILL.md": "---\nname: deploy\ndescription: Deploy the billing service to staging. Use when releasing billing changes to the staging cluster.\n---\n# Deploy\n\nexport AWS_KEY=AKIAIOSFODNN7EXAMPLE\n",
		".ai-rulez/skills/fixme/SKILL.md":  "---\nname: fixme\ndescription: Fix the thing in the cluster. Use when the thing in the cluster needs fixing again.\nallowed_tools: Read\n---\n# Fix\n\nDone.\n",
	}
}

// parityProject writes the fixture, makes it the working directory and returns
// the API view of it.
func parityProject(t *testing.T, extraConfig string) (*airulez.Project, string) {
	t.Helper()
	testutil.ScrubCIEnv(t)
	root := t.TempDir()
	for name, content := range parityFiles(extraConfig) {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	chdir(t, root)
	ws, err := airulez.DirWorkspace(root)
	require.NoError(t, err)
	project, err := airulez.Load(t.Context(), airulez.Options{Workspace: ws})
	require.NoError(t, err)
	return project, root
}

// cliDocument runs `ai-rulez validate --format json` and parses what it prints.
func cliDocument(t *testing.T, args ...string) map[string]any {
	t.Helper()
	res := runCLI(t, append([]string{"validate", "--format", "json"}, args...)...)
	var doc map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.stdout), &doc), "stdout: %s\nstderr: %s", res.stdout, res.stderr)
	return doc
}

func apiDocument(t *testing.T, project *airulez.Project, o airulez.LintOptions) map[string]any {
	t.Helper()
	report, err := project.Lint(t.Context(), o)
	require.NoError(t, err)
	data, err := report.JSON()
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(data, &doc))
	return doc
}

// TestLintAPIMatchesTheCLIJSON is the acceptance test of the library API: on
// one fixture, the findings of Project.Lint are the findings `validate --format
// json` prints, with every option standing for the flag or setting it mirrors.
func TestLintAPIMatchesTheCLIJSON(t *testing.T) {
	tests := []struct {
		name        string
		extraConfig string
		cliArgs     []string
		opts        func(t *testing.T, project *airulez.Project) airulez.LintOptions
	}{
		{name: "defaults", opts: func(*testing.T, *airulez.Project) airulez.LintOptions { return airulez.LintOptions{} }},
		{
			name:        "severity override is [lint.severity]",
			extraConfig: "\n[lint.severity]\nAR001 = \"warning\"\nAR201 = \"off\"\n",
			opts: func(*testing.T, *airulez.Project) airulez.LintOptions {
				return airulez.LintOptions{}
			},
		},
		{
			name:    "analyzer option is --analyzer",
			cliArgs: []string{"--analyzer", "security"},
			opts: func(*testing.T, *airulez.Project) airulez.LintOptions {
				return airulez.LintOptions{Analyzers: []string{"security"}}
			},
		},
		{
			name:    "lint profile is --lint-profile",
			cliArgs: []string{"--lint-profile", "strict"},
			opts: func(*testing.T, *airulez.Project) airulez.LintOptions {
				return airulez.LintOptions{Profile: "strict"}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project, _ := parityProject(t, tt.extraConfig)
			want := cliDocument(t, tt.cliArgs...)
			require.NotEmpty(t, want["findings"], "the fixture must produce findings or the comparison is vacuous")

			got := apiDocument(t, project, tt.opts(t, project))

			assert.Equal(t, want["findings"], got["findings"])
			assert.Equal(t, want["summary"], got["summary"])
			assert.Equal(t, want["roots"], got["roots"])
			assert.Equal(t, want["profile"], got["profile"])
			assert.Equal(t, want["risk"], got["risk"])
		})
	}
}

func TestLintAPISeverityOptionMatchesTheConfigSetting(t *testing.T) {
	project, _ := parityProject(t, "")
	apiDoc := apiDocument(t, project, airulez.LintOptions{Severity: map[string]string{"AR001": "warning", "AR201": "off"}})
	parityProject(t, "\n[lint.severity]\nAR001 = \"warning\"\nAR201 = \"off\"\n") // the CLI runs in this one

	cliDoc := cliDocument(t)

	assert.Equal(t, cliDoc["findings"], apiDoc["findings"])
	severities := map[string]any{}
	for _, raw := range apiDoc["findings"].([]any) {
		f := raw.(map[string]any)
		severities[f["code"].(string)] = f["severity"]
	}
	assert.Equal(t, "warning", severities["AR001"], "the override must be visible, or the comparison is vacuous")
	assert.NotContains(t, severities, "AR201")
}

func TestLintAPIBaselineMatchesTheBaselineFlag(t *testing.T) {
	project, root := parityProject(t, "")
	first := cliDocument(t)
	var entries []map[string]string
	for _, raw := range first["findings"].([]any) {
		f := raw.(map[string]any)
		if f["code"] == "AR001" || f["code"] == "AR201" {
			entries = append(entries, map[string]string{"fingerprint": f["fingerprint"].(string), "code": f["code"].(string), "file": f["file"].(string), "reason": "accepted in the test"})
		}
	}
	require.NotEmpty(t, entries)
	baseline, err := json.Marshal(map[string]any{"version": 1, "entries": append(entries, map[string]string{
		"fingerprint": "ar1:000000000000000000000000", "code": "AR201", "file": "gone.md",
	})})
	require.NoError(t, err)
	path := filepath.Join(root, "accepted.json")
	require.NoError(t, os.WriteFile(path, baseline, 0o644))

	want := cliDocument(t, "--baseline", path)
	got := apiDocument(t, project, airulez.LintOptions{Baseline: baseline})

	assert.Equal(t, want["findings"], got["findings"])
	assert.Equal(t, want["summary"], got["summary"])
	for _, doc := range []map[string]any{want, got} {
		b := doc["baseline"].(map[string]any)
		assert.EqualValues(t, len(entries), b["accepted"])
		assert.Len(t, b["stale"], 1)
	}
}

func TestLintAPIChangedFilesMatchesSince(t *testing.T) {
	project, root := parityProject(t, "")
	changed := ".ai-rulez/context/guide.md"
	// `--since` asks git for the changed files; the API takes them from the caller,
	// so the same set is made the diff of a commit.
	publishGit(t, root, "init", "-q")
	publishGit(t, root, "add", "-A")
	publishGit(t, root, "commit", "-q", "-m", "base")
	writeFile(t, filepath.Join(root, filepath.FromSlash(changed)), "---\ndescription: the guide\n---\n# Guide\n\nMore.\n")

	want := cliDocument(t, "--since", "HEAD")
	got := apiDocument(t, project, airulez.LintOptions{Changed: &airulez.ChangedFiles{Files: []string{changed}, Since: "HEAD"}})

	require.NotNil(t, want["changed_only"])
	assert.Equal(t, want["findings"], got["findings"])
	assert.Equal(t, want["changed_only"], got["changed_only"])
}
