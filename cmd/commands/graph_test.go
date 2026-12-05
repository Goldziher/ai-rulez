package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const monorepoFixture = "../../pkg/airulez/content/testdata/monorepo"

// runContentCmd runs a fresh graph or resolve command and returns what it printed
// and the exit code it ends with.
func runContentCmd(t *testing.T, cmd *cobra.Command, stdin string, args ...string) (stdout string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetContext(t.Context())
	err := cmd.Execute()
	var exit *ExitError
	switch {
	case err == nil:
		code = exitOK
	case errors.As(err, &exit):
		code = exit.Code
	default:
		code = exitCodeFor(err)
	}
	return out.String(), code
}

func TestGraphFormats(t *testing.T) {
	for _, tc := range []struct {
		format string
		want   string
	}{
		{"tree", "scope .\n"},
		{"mermaid", "flowchart LR\n"},
		{"dot", "digraph ai_rulez {\n"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			out, code := runContentCmd(t, newGraphCmd(), "", "--root", monorepoFixture, "--format", tc.format)
			assert.Equal(t, exitOK, code)
			assert.True(t, strings.HasPrefix(out, tc.want), out)
		})
	}
	t.Run("json", func(t *testing.T) {
		out, code := runContentCmd(t, newGraphCmd(), "", "--root", monorepoFixture, "--format", "json")
		require.Equal(t, exitOK, code)
		var doc struct {
			SchemaVersion int `json:"schema_version"`
			Nodes         []struct{ ID string }
		}
		require.NoError(t, json.Unmarshal([]byte(out), &doc))
		assert.Equal(t, 1, doc.SchemaVersion)
		assert.NotEmpty(t, doc.Nodes)
	})
}

func TestGraphFilters(t *testing.T) {
	t.Run("kind", func(t *testing.T) {
		out, code := runContentCmd(t, newGraphCmd(), "", "--root", monorepoFixture, "--format", "json", "--kind", "skill,agent")
		require.Equal(t, exitOK, code)
		assert.Contains(t, out, `"kind": "skill"`)
		assert.NotContains(t, out, `"kind": "rule"`)
	})
	t.Run("scope", func(t *testing.T) {
		out, _ := runContentCmd(t, newGraphCmd(), "", "--root", monorepoFixture, "--scope", "services/api")
		assert.Contains(t, out, "scope services/api")
		assert.NotContains(t, out, "scope packages/web")
	})
	t.Run("only diagnostics", func(t *testing.T) {
		out, _ := runContentCmd(t, newGraphCmd(), "", "--root", monorepoFixture, "--only-diagnostics")
		assert.Contains(t, out, "import_cycle")
		assert.NotContains(t, out, "GEMINI.md")
	})
	t.Run("path adds the load list", func(t *testing.T) {
		out, code := runContentCmd(t, newGraphCmd(), "", "--root", monorepoFixture, "--path", "packages/web/app.tsx")
		require.Equal(t, exitOK, code)
		assert.Contains(t, out, "path packages/web/app.tsx")
		assert.Contains(t, out, "excluded (")
		assert.Contains(t, out, "out-of-scope")
	})
	t.Run("files-from stdin finds globs that match", func(t *testing.T) {
		with, _ := runContentCmd(t, newGraphCmd(), "main.go\n", "--root", monorepoFixture, "--files-from", "stdin")
		without, _ := runContentCmd(t, newGraphCmd(), "", "--root", monorepoFixture)
		assert.Contains(t, with, "-> applies-to main.go")
		assert.NotContains(t, without, "applies-to")
	})
}

func TestGraphExitCodes(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		in   string
		code int
	}{
		{"findings do not fail by default", []string{"--root", monorepoFixture}, "", exitOK},
		{"an error finding fails with --fail-on error", []string{"--root", monorepoFixture, "--fail-on", "error"}, "", exitFindings},
		{"a filter that hides the findings passes", []string{"--root", monorepoFixture, "--fail-on", "error", "--scope", "packages/web"}, "", exitOK},
		{"unknown format", []string{"--root", monorepoFixture, "--format", "svg"}, "", exitFailure},
		{"unknown kind", []string{"--root", monorepoFixture, "--kind", "poem"}, "", exitFailure},
		{"unknown fail-on", []string{"--root", monorepoFixture, "--fail-on", "loud"}, "", exitFailure},
		{"unknown files-from", []string{"--root", monorepoFixture, "--files-from", "svn"}, "", exitFailure},
		{"missing root", []string{"--root", "/no/such/dir"}, "", exitFailure},
		{"path outside the root", []string{"--root", monorepoFixture, "--path", "../x"}, "", exitFailure},
		{"a file list entry outside the root", []string{"--root", monorepoFixture, "--files-from", "stdin"}, "../x\n", exitFailure},
		{"git outside a repository", []string{"--root", t.TempDir(), "--files-from", "git"}, "", exitFailure},
		{"an argument", []string{"--root", monorepoFixture, "extra"}, "", exitFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, code := runContentCmd(t, newGraphCmd(), tc.in, tc.args...)
			assert.Equal(t, tc.code, code)
		})
	}
}

func TestGraphColorHonorsNoColor(t *testing.T) {
	args := []string{"--root", monorepoFixture, "--color"}
	t.Setenv("NO_COLOR", "")
	colored, _ := runContentCmd(t, newGraphCmd(), "", args...)
	assert.Contains(t, colored, "\x1b[")
	t.Setenv("NO_COLOR", "1")
	plain, _ := runContentCmd(t, newGraphCmd(), "", args...)
	assert.NotContains(t, plain, "\x1b[")
	off, _ := runContentCmd(t, newGraphCmd(), "", "--root", monorepoFixture)
	assert.Equal(t, off, plain)
}

func TestGraphOutputIsIdenticalAcrossRuns(t *testing.T) {
	first, _ := runContentCmd(t, newGraphCmd(), "", "--root", monorepoFixture, "--format", "mermaid")
	for range 5 {
		again, _ := runContentCmd(t, newGraphCmd(), "", "--root", monorepoFixture, "--format", "mermaid")
		require.Equal(t, first, again)
	}
}

func TestResolveListsLoadsAndExclusions(t *testing.T) {
	out, code := runContentCmd(t, newResolveCmd(), "", "--root", monorepoFixture, "services/api/handlers/user.go")
	require.Equal(t, exitOK, code)
	assert.Contains(t, out, "path services/api/handlers/user.go")
	assert.Contains(t, out, "1. services/api/AGENTS.override.md")
	assert.Contains(t, out, "docs/style.md  instruction  import-of AGENTS.md")
	assert.Contains(t, out, "services/api/AGENTS.md  overridden-by services/api/AGENTS.override.md")
	assert.Contains(t, out, ".claude/commands/ship.md  manual")
}

func TestResolveJSONAndPaths(t *testing.T) {
	abs, err := filepath.Abs(filepath.Join(monorepoFixture, "main.go"))
	require.NoError(t, err)
	out, code := runContentCmd(t, newResolveCmd(), "", "--root", monorepoFixture, "--format", "json", "services/api/main.go", abs)
	require.Equal(t, exitOK, code)
	var ctxs []struct {
		Path    string
		Entries []struct{ Path string }
	}
	require.NoError(t, json.Unmarshal([]byte(out), &ctxs))
	require.Len(t, ctxs, 2)
	assert.Equal(t, "services/api/main.go", ctxs[0].Path)
	assert.Equal(t, "main.go", ctxs[1].Path)
	assert.NotEmpty(t, ctxs[1].Entries)
}

func TestResolveAgentExcludesItems(t *testing.T) {
	// .github/instructions/go-style excludes the code-review tool.
	with, _ := runContentCmd(t, newResolveCmd(), "", "--root", monorepoFixture, "--agent", "code-review", "main.go")
	without, _ := runContentCmd(t, newResolveCmd(), "", "--root", monorepoFixture, "main.go")
	assert.Contains(t, with, "agent code-review")
	assert.Contains(t, with, "excluded-for code-review")
	assert.NotContains(t, without, "excluded-for code-review")
}

func TestResolveExitCodes(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"no path", []string{"--root", monorepoFixture}},
		{"path leaves the root", []string{"--root", monorepoFixture, "../x"}},
		{"absolute path outside the root", []string{"--root", monorepoFixture, "/etc/passwd"}},
		{"unknown format", []string{"--root", monorepoFixture, "--format", "dot", "main.go"}},
		{"missing root", []string{"--root", "/no/such/dir", "main.go"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, code := runContentCmd(t, newResolveCmd(), "", tc.args...)
			assert.Equal(t, exitFailure, code)
			assert.Empty(t, out)
		})
	}
}

func TestGraphAndResolveAreRegistered(t *testing.T) {
	for _, name := range []string{"graph", "resolve"} {
		cmd, _, err := RootCmd.Find([]string{name})
		require.NoError(t, err)
		assert.Equal(t, name, cmd.Name())
	}
}
