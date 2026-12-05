package airulez_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/internal/sarifout"
	"github.com/Goldziher/ai-rulez/v5/internal/schematest"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
)

const (
	lintConfig   = "version = \"5.0\"\nname = \"svc\"\npresets = [\"claude\"]\n"
	deploySkill  = "---\nname: deploy\ndescription: Deploy the billing service to staging. Use when releasing billing changes to the staging cluster.\n---\n# Deploy\n\nexport AWS_KEY=AKIAIOSFODNN7EXAMPLE\n"
	fixableSkill = "---\nname: fixme\ndescription: Fix the thing in the cluster. Use when the thing in the cluster needs fixing again.\nallowed_tools: Read\n---\n# Fix\n\nDone.\n"
)

func lintFiles() map[string]string {
	return map[string]string{
		".ai-rulez/config.toml":            lintConfig,
		".ai-rulez/rules/links.md":         "---\ndescription: links to the guide\n---\nSee [guide](../context/guide.md) and [gone](missing.md).\n",
		".ai-rulez/rules/unrelated.md":     "---\ndescription: untouched\n---\nSee [nothing](nowhere.md).\n",
		".ai-rulez/context/guide.md":       "---\ndescription: the guide\n---\n# Guide\n",
		".ai-rulez/skills/deploy/SKILL.md": deploySkill,
		".ai-rulez/skills/fixme/SKILL.md":  fixableSkill,
	}
}

// lintProject writes files into a fresh directory and loads it.
func lintProject(t *testing.T, files map[string]string, runner airulez.Runner) (*airulez.Project, string) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	ws, err := airulez.DirWorkspace(dir)
	require.NoError(t, err)
	project, err := airulez.Load(t.Context(), airulez.Options{Workspace: ws, Runner: runner})
	require.NoError(t, err)
	return project, dir
}

func findingsOf(report *airulez.LintReport, rule string) []airulez.LintFinding {
	var out []airulez.LintFinding
	for _, f := range report.Findings {
		if f.Rule == rule {
			out = append(out, f)
		}
	}
	return out
}

func TestLintReturnsTypedFindings(t *testing.T) {
	project, _ := lintProject(t, lintFiles(), nil)

	report, err := project.Lint(t.Context(), airulez.LintOptions{})

	require.NoError(t, err)
	secrets := findingsOf(report, "AR001")
	require.Len(t, secrets, 1)
	secret := secrets[0]
	assert.Equal(t, "secret-detected", secret.Name)
	assert.Equal(t, airulez.SeverityError, secret.Severity)
	assert.Equal(t, ".ai-rulez/skills/deploy/SKILL.md", secret.File)
	assert.Equal(t, secret.File, secret.Path)
	assert.Equal(t, airulez.Position{Line: 7, Column: 1}, secret.Start)
	assert.Equal(t, airulez.Position{Line: 7, Column: 1 + len("export AWS_KEY=AKIAIOSFODNN7EXAMPLE")}, secret.End)
	assert.Equal(t, &airulez.ItemRef{Kind: "skill", Name: "deploy"}, secret.Item)
	assert.True(t, secret.Security)
	assert.Equal(t, "security", secret.Analyzer)
	assert.Regexp(t, `^ar1:[0-9a-f]{24}$`, secret.Fingerprint)
	assert.Contains(t, secret.DocURL, "#ar001-secret-detected")
	assert.Nil(t, secret.Fix)
	assert.False(t, secret.Accepted)

	links := findingsOf(report, "AR201")
	require.NotEmpty(t, links, "a broken link is a style finding")
	assert.False(t, links[0].Security)
	assert.Equal(t, &airulez.ItemRef{Kind: "rule", Name: "links"}, links[0].Item)

	assert.Equal(t, len(report.Findings), report.Summary.Total+report.Summary.Accepted)
	assert.True(t, report.Failed, "an error finding fails the report as it fails `validate --strict`")
}

func TestLintFindingsCarryFixSuggestions(t *testing.T) {
	project, _ := lintProject(t, lintFiles(), nil)

	report, err := project.Lint(t.Context(), airulez.LintOptions{})

	require.NoError(t, err)
	keys := findingsOf(report, "AR303")
	require.Len(t, keys, 1)
	require.NotNil(t, keys[0].Fix)
	assert.True(t, keys[0].Fix.Safe)
	assert.Equal(t, []airulez.TextEdit{{
		File: ".ai-rulez/skills/fixme/SKILL.md", Line: 4, Old: "allowed_tools: Read", New: "allowed-tools: Read",
	}}, keys[0].Fix.Edits)
}

func TestLintSecurityVerdictIsSeparateFromStyle(t *testing.T) {
	tests := []struct {
		name        string
		opts        airulez.LintOptions
		wantBlocked bool
		wantFiles   []string
	}{
		{"blocked by an error", airulez.LintOptions{}, true, []string{".ai-rulez/skills/deploy/SKILL.md"}},
		{"a downgraded rule no longer blocks", airulez.LintOptions{Severity: map[string]string{"AR001": "warning"}}, false, nil},
		{"unless the threshold is lowered", airulez.LintOptions{Severity: map[string]string{"AR001": "warning"}, BlockOn: "warning"}, true, []string{".ai-rulez/skills/deploy/SKILL.md"}},
		{"a skipped rule does not block", airulez.LintOptions{Skip: []string{"secret-detected"}}, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project, _ := lintProject(t, lintFiles(), nil)

			report, err := project.Lint(t.Context(), tt.opts)

			require.NoError(t, err)
			assert.Equal(t, tt.wantBlocked, report.Security.Blocked)
			assert.Equal(t, tt.wantFiles, report.Security.BlockedFiles)
			if tt.wantBlocked {
				require.NotEmpty(t, report.Security.Reasons)
				assert.Contains(t, report.Security.Reasons[0], "AR001 secret-detected at .ai-rulez/skills/deploy/SKILL.md:7")
			} else {
				assert.Empty(t, report.Security.Reasons)
			}
			for _, f := range report.Security.Findings {
				assert.True(t, f.Security)
			}
			for _, f := range report.Style() {
				assert.False(t, f.Security)
			}
			assert.Equal(t, len(report.Findings), len(report.Security.Findings)+len(report.Style()))
		})
	}
}

func TestLintOptionsSelectRulesAndSeverities(t *testing.T) {
	tests := []struct {
		name  string
		opts  airulez.LintOptions
		check func(t *testing.T, r *airulez.LintReport)
	}{
		{"only a code", airulez.LintOptions{Only: []string{"AR001"}}, func(t *testing.T, r *airulez.LintReport) {
			require.NotEmpty(t, r.Findings)
			for _, f := range r.Findings {
				assert.Equal(t, "AR001", f.Rule)
			}
		}},
		{"only a name", airulez.LintOptions{Only: []string{"secret-detected"}}, func(t *testing.T, r *airulez.LintReport) {
			require.Len(t, r.Findings, 1)
			assert.Equal(t, "AR001", r.Findings[0].Rule)
		}},
		{"skip a rule", airulez.LintOptions{Skip: []string{"AR001"}}, func(t *testing.T, r *airulez.LintReport) {
			assert.Empty(t, findingsOf(r, "AR001"))
			assert.NotEmpty(t, findingsOf(r, "AR201"))
		}},
		{"override a severity by code", airulez.LintOptions{Severity: map[string]string{"AR201": "info"}}, func(t *testing.T, r *airulez.LintReport) {
			for _, f := range findingsOf(r, "AR201") {
				assert.Equal(t, airulez.SeverityInfo, f.Severity)
			}
		}},
		{"switch a rule off", airulez.LintOptions{Severity: map[string]string{"AR201": "off"}}, func(t *testing.T, r *airulez.LintReport) {
			assert.Empty(t, findingsOf(r, "AR201"))
		}},
		{"security analyzer only", airulez.LintOptions{SecurityOnly: true}, func(t *testing.T, r *airulez.LintReport) {
			require.NotEmpty(t, r.Findings)
			assert.Empty(t, r.Style())
		}},
		{"an analyzer list", airulez.LintOptions{Analyzers: []string{"references"}}, func(t *testing.T, r *airulez.LintReport) {
			assert.Empty(t, findingsOf(r, "AR001"))
			assert.NotEmpty(t, findingsOf(r, "AR201"))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project, _ := lintProject(t, lintFiles(), nil)

			report, err := project.Lint(t.Context(), tt.opts)

			require.NoError(t, err)
			tt.check(t, report)
		})
	}
}

func TestLintRejectsBadOptions(t *testing.T) {
	tests := []struct {
		name string
		opts airulez.LintOptions
	}{
		{"unknown rule to keep", airulez.LintOptions{Only: []string{"AR999999"}}},
		{"unknown severity", airulez.LintOptions{Severity: map[string]string{"AR001": "loud"}}},
		{"unknown rule in the overrides", airulez.LintOptions{Severity: map[string]string{"no-such-rule": "error"}}},
		{"unknown analyzer", airulez.LintOptions{Analyzers: []string{"astrology"}}},
		{"unknown profile", airulez.LintOptions{Profile: "lenient"}},
		{"unknown block-on severity", airulez.LintOptions{BlockOn: "warnng"}},
		{"block-on off", airulez.LintOptions{BlockOn: "off"}},
		{"malformed baseline", airulez.LintOptions{Baseline: []byte("{not json")}},
		{"baseline of another version", airulez.LintOptions{Baseline: []byte(`{"version":7,"entries":[]}`)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project, _ := lintProject(t, lintFiles(), nil)

			report, err := project.Lint(t.Context(), tt.opts)

			require.Error(t, err)
			assert.Nil(t, report)
			var apiErr *airulez.Error
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, airulez.CodeLintOptions, apiErr.Code)
		})
	}
}

func TestLintDoesNotChangeTheLoadedProject(t *testing.T) {
	project, _ := lintProject(t, lintFiles(), nil)
	before, err := project.Lint(t.Context(), airulez.LintOptions{})
	require.NoError(t, err)

	_, err = project.Lint(t.Context(), airulez.LintOptions{Skip: []string{"AR001"}, Severity: map[string]string{"AR201": "off"}})
	require.NoError(t, err)
	after, err := project.Lint(t.Context(), airulez.LintOptions{})

	require.NoError(t, err)
	assert.Equal(t, before.Findings, after.Findings, "a call's overrides are not kept for the next one")
}

func TestLintBaselineAcceptsFindingsAsTheCLIFlagDoes(t *testing.T) {
	project, dir := lintProject(t, lintFiles(), nil)
	first, err := project.Lint(t.Context(), airulez.LintOptions{})
	require.NoError(t, err)
	require.True(t, first.Failed)
	secret := findingsOf(first, "AR001")[0]
	entries := []map[string]string{
		{"fingerprint": secret.Fingerprint, "code": "AR001", "file": secret.Path, "reason": "test key"},
		{"fingerprint": "ar1:000000000000000000000000", "code": "AR201", "file": "gone.md", "message": "fixed"},
	}
	baseline, err := json.Marshal(map[string]any{"version": 1, "entries": entries})
	require.NoError(t, err)

	tests := []struct {
		name string
		opts airulez.LintOptions
		prep func(t *testing.T)
	}{
		{"given as bytes", airulez.LintOptions{Baseline: baseline}, nil},
		{"read from the project", airulez.LintOptions{ProjectBaseline: true}, func(t *testing.T) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, ".ai-rulez", "lint-baseline.json"), baseline, 0o644))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.prep != nil {
				tt.prep(t)
			}

			report, err := project.Lint(t.Context(), tt.opts)

			require.NoError(t, err)
			got := findingsOf(report, "AR001")[0]
			assert.True(t, got.Accepted)
			assert.Equal(t, "test key", got.AcceptReason)
			assert.False(t, report.Security.Blocked, "an accepted security finding does not block")
			assert.Equal(t, 1, report.Security.Accepted)
			assert.Equal(t, 1, report.Summary.Accepted)
			assert.Equal(t, &airulez.BaselineInfo{Accepted: 1, Stale: 1}, report.Baseline)
			assert.True(t, report.Failed, "the style errors the baseline does not accept still fail it")
		})
	}
}

func TestLintBaselineExpiryFollowsNow(t *testing.T) {
	project, _ := lintProject(t, lintFiles(), nil)
	first, err := project.Lint(t.Context(), airulez.LintOptions{})
	require.NoError(t, err)
	secret := findingsOf(first, "AR001")[0]
	baseline, err := json.Marshal(map[string]any{"version": 1, "entries": []map[string]string{
		{"fingerprint": secret.Fingerprint, "code": "AR001", "file": secret.Path, "reason": "until the end of the year", "expires": "2026-12-31"},
	}})
	require.NoError(t, err)
	tests := []struct {
		name         string
		now          time.Time
		wantAccepted bool
		wantExpired  int
		wantStrict   bool
	}{
		{"before the date", time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC), true, 0, false},
		{"after the date", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), false, 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report, err := project.Lint(t.Context(), airulez.LintOptions{Baseline: baseline, Now: tt.now, StrictBaseline: true, Only: []string{"AR001"}})

			require.NoError(t, err)
			assert.Equal(t, tt.wantAccepted, findingsOf(report, "AR001")[0].Accepted)
			assert.Equal(t, tt.wantExpired, report.Baseline.Expired)
			assert.Equal(t, tt.wantStrict, report.Failed, "--strict-baseline fails on an expired entry")
		})
	}
}

func TestLintChangedFilesScopeLikeSince(t *testing.T) {
	project, _ := lintProject(t, lintFiles(), nil)

	report, err := project.Lint(t.Context(), airulez.LintOptions{
		Changed: &airulez.ChangedFiles{Files: []string{".ai-rulez/context/guide.md"}, Since: "main"},
	})

	require.NoError(t, err)
	var files []string
	for _, f := range report.Findings {
		files = append(files, f.Path)
	}
	assert.Contains(t, files, ".ai-rulez/rules/links.md", "links.md refers to the changed guide")
	assert.NotContains(t, files, ".ai-rulez/rules/unrelated.md")
	assert.NotContains(t, files, ".ai-rulez/skills/deploy/SKILL.md")
	require.NotNil(t, report.Scope)
	assert.Equal(t, "main", report.Scope.Since)
	assert.Equal(t, 1, report.Scope.Changed)
	assert.Equal(t, 1, report.Scope.Dependents)
	assert.Positive(t, report.Scope.Dropped)
}

// recordingRunner counts and answers the commands the engine asks to start.
type recordingRunner struct {
	mu    sync.Mutex
	calls [][]string
	out   string
}

func (r *recordingRunner) Run(_ context.Context, spec airulez.Spec) airulez.Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, spec.Argv)
	return airulez.Result{Status: airulez.StatusOK, Stdout: []byte(r.out)}
}

func (r *recordingRunner) scannerCalls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, argv := range r.calls {
		if strings.HasSuffix(argv[0], "scan.sh") {
			n++
		}
	}
	return n
}

func TestLintExternalScannersAreOffByDefaultAndRunThroughTheRunner(t *testing.T) {
	const scanned = `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"fake"}},"results":[{"ruleId":"FAKE1","level":"warning","message":{"text":"found by the fake scanner"},` +
		`"locations":[{"physicalLocation":{"artifactLocation":{"uri":".ai-rulez/rules/links.md"},"region":{"startLine":4}}}]}]}]}`
	build := func(t *testing.T, runner airulez.Runner) *airulez.Project {
		dir := t.TempDir()
		files := lintFiles()
		script := filepath.Join(dir, "scan.sh")
		files[".ai-rulez/config.toml"] = lintConfig + "\n[[lint.external]]\nname = \"fake\"\negress = false\ncommand = [\"" + filepath.ToSlash(script) + "\"]\n"
		for name, content := range files {
			path := filepath.Join(dir, filepath.FromSlash(name))
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
			require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
		}
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o755)) // never started: the Runner answers
		ws, err := airulez.DirWorkspace(dir)
		require.NoError(t, err)
		project, err := airulez.Load(t.Context(), airulez.Options{Workspace: ws, Runner: runner})
		require.NoError(t, err)
		return project
	}
	scannerFindings := func(r *airulez.LintReport) int {
		n := 0
		for _, f := range r.Findings {
			if strings.Contains(f.Message, "fake scanner") {
				n++
			}
		}
		return n
	}

	t.Run("not asked for: nothing starts", func(t *testing.T) {
		rr := &recordingRunner{out: scanned}

		report, err := build(t, rr).Lint(t.Context(), airulez.LintOptions{})

		require.NoError(t, err)
		assert.Zero(t, rr.scannerCalls())
		assert.Zero(t, scannerFindings(report))
	})
	t.Run("asked for: the scanner starts through the Runner and its findings merge", func(t *testing.T) {
		rr := &recordingRunner{out: scanned}

		report, err := build(t, rr).Lint(t.Context(), airulez.LintOptions{External: true})

		require.NoError(t, err)
		assert.Positive(t, rr.scannerCalls())
		assert.Equal(t, 1, scannerFindings(report))
	})
	t.Run("asked for with the default Runner: refused, never started, reported", func(t *testing.T) {
		report, err := build(t, nil).Lint(t.Context(), airulez.LintOptions{External: true})

		require.NoError(t, err)
		assert.Zero(t, scannerFindings(report))
		assert.NotEmpty(t, findingsOf(report, "AR9E2"), "a scanner the Runner refused is a finding, not a clean scan")
	})
}

func TestLintNeedsADirectoryWorkspace(t *testing.T) {
	ws := memWith(map[string]string{".ai-rulez/config.toml": lintConfig})
	project, err := airulez.Load(t.Context(), airulez.Options{Workspace: ws})
	require.NoError(t, err)

	report, err := project.Lint(t.Context(), airulez.LintOptions{})

	require.ErrorIs(t, err, airulez.ErrDiskRequired)
	assert.Nil(t, report)
}

func TestLintStopsOnACanceledContext(t *testing.T) {
	project, _ := lintProject(t, lintFiles(), nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := project.Lint(ctx, airulez.LintOptions{})

	require.ErrorIs(t, err, context.Canceled)
}

func TestLintReportRendersJSONAndSARIF(t *testing.T) {
	project, _ := lintProject(t, lintFiles(), nil)
	report, err := project.Lint(t.Context(), airulez.LintOptions{})
	require.NoError(t, err)

	t.Run("json is the CLI document", func(t *testing.T) {
		data, err := report.JSON()

		require.NoError(t, err)
		schematest.Validate(t, "lint-report", data)
		var doc struct {
			Findings []struct {
				Code        string `json:"code"`
				File        string `json:"file"`
				Line        int    `json:"line"`
				Fingerprint string `json:"fingerprint"`
			} `json:"findings"`
		}
		require.NoError(t, json.Unmarshal(data, &doc))
		require.Len(t, doc.Findings, len(report.Findings))
		for i, f := range doc.Findings {
			assert.Equal(t, report.Findings[i].Rule, f.Code)
			assert.Equal(t, report.Findings[i].File, f.File)
			assert.Equal(t, report.Findings[i].Start.Line, f.Line)
			assert.Equal(t, report.Findings[i].Fingerprint, f.Fingerprint)
		}
	})
	t.Run("sarif validates and carries the same fingerprints", func(t *testing.T) {
		data, err := report.SARIF()

		require.NoError(t, err)
		require.NoError(t, sarifout.Validate(data), string(data))
		var doc struct {
			Runs []struct {
				Results []struct {
					RuleID              string            `json:"ruleId"`
					PartialFingerprints map[string]string `json:"partialFingerprints"`
				} `json:"results"`
			} `json:"runs"`
		}
		require.NoError(t, json.Unmarshal(data, &doc))
		require.Len(t, doc.Runs[0].Results, len(report.Findings))
		for i, res := range doc.Runs[0].Results {
			assert.Equal(t, report.Findings[i].Rule, res.RuleID)
			assert.Equal(t, report.Findings[i].Fingerprint, res.PartialFingerprints["aiRulezFingerprint/v1"])
		}
	})
	t.Run("a version and a root are recorded when given", func(t *testing.T) {
		data, err := report.SARIFWith(airulez.SARIFOptions{Version: "1.2.3", RootURI: "file:///work/svc"})

		require.NoError(t, err)
		require.NoError(t, sarifout.Validate(data))
		assert.Contains(t, string(data), `"version": "1.2.3"`)
		assert.Contains(t, string(data), `"uri": "file:///work/svc/"`)
	})
}

func TestCheckDocumentNeedsNoFileSystem(t *testing.T) {
	t.Chdir(t.TempDir())
	doc := airulez.Document{Kind: "skill", Path: "skills/deploy/SKILL.md", Content: deploySkill}

	report, err := airulez.CheckDocument(doc, airulez.DocumentOptions{})

	require.NoError(t, err)
	secrets := findingsOf(report, "AR001")
	require.Len(t, secrets, 1)
	assert.Equal(t, "skills/deploy/SKILL.md", secrets[0].File)
	assert.Equal(t, 7, secrets[0].Start.Line)
	assert.True(t, report.Security.Blocked)
	assert.Equal(t, []string{"skills/deploy/SKILL.md"}, report.Security.BlockedFiles)
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing is written")
}

func TestCheckDocumentFindsWhatLintFindsForTheSameFile(t *testing.T) {
	project, _ := lintProject(t, lintFiles(), nil)
	full, err := project.Lint(t.Context(), airulez.LintOptions{})
	require.NoError(t, err)

	for _, tt := range []struct{ kind, path, content string }{
		{"skill", ".ai-rulez/skills/deploy/SKILL.md", deploySkill},
		{"skill", ".ai-rulez/skills/fixme/SKILL.md", fixableSkill},
	} {
		t.Run(tt.path, func(t *testing.T) {
			single, err := airulez.CheckDocument(airulez.Document{Kind: tt.kind, Path: tt.path, Content: tt.content}, airulez.DocumentOptions{})

			require.NoError(t, err)
			var want []airulez.LintFinding
			for _, f := range full.Findings {
				if f.Path == tt.path {
					want = append(want, f)
				}
			}
			require.Equal(t, len(want), len(single.Findings), "document: %+v", single.Findings)
			for i := range want {
				assert.Equal(t, want[i], single.Findings[i])
			}
		})
	}
}

func TestCheckDocumentOptionsAndErrors(t *testing.T) {
	doc := airulez.Document{Kind: "skill", Path: "skills/deploy/SKILL.md", Content: deploySkill}

	t.Run("severity override unblocks", func(t *testing.T) {
		report, err := airulez.CheckDocument(doc, airulez.DocumentOptions{Severity: map[string]string{"AR001": "warning"}})

		require.NoError(t, err)
		assert.False(t, report.Security.Blocked)
		assert.Equal(t, airulez.SeverityWarning, findingsOf(report, "AR001")[0].Severity)
	})
	t.Run("an unknown block-on severity", func(t *testing.T) {
		report, err := airulez.CheckDocument(doc, airulez.DocumentOptions{BlockOn: "warnng"})

		var apiErr *airulez.Error
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, airulez.CodeLintOptions, apiErr.Code)
		assert.Nil(t, report)
	})
	t.Run("only", func(t *testing.T) {
		report, err := airulez.CheckDocument(doc, airulez.DocumentOptions{Only: []string{"AR999999"}})

		require.Error(t, err)
		assert.Nil(t, report)
	})
	t.Run("a bad path", func(t *testing.T) {
		_, err := airulez.CheckDocument(airulez.Document{Kind: "skill", Path: "../x/SKILL.md"}, airulez.DocumentOptions{})

		var apiErr *airulez.Error
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, airulez.CodeLintOptions, apiErr.Code)
	})
	t.Run("sarif of a document validates", func(t *testing.T) {
		report, err := airulez.CheckDocument(doc, airulez.DocumentOptions{})
		require.NoError(t, err)

		data, err := report.SARIF()

		require.NoError(t, err)
		require.NoError(t, sarifout.Validate(data))
	})
}

func TestLintSecurityOnlyReplacesTheConfiguredAnalyzers(t *testing.T) {
	files := lintFiles()
	files[".ai-rulez/config.toml"] = lintConfig + "\n[lint]\nanalyzers = [\"references\"]\n"
	project, _ := lintProject(t, files, nil)

	report, err := project.Lint(t.Context(), airulez.LintOptions{SecurityOnly: true})

	require.NoError(t, err)
	assert.NotEmpty(t, findingsOf(report, "AR001"))
	assert.Empty(t, findingsOf(report, "AR201"))
}

func TestLintOptionSeverityByNameOverridesTheProjectsByCode(t *testing.T) {
	files := lintFiles()
	files[".ai-rulez/config.toml"] = lintConfig + "\n[lint.severity]\nAR001 = \"error\"\n"
	for range 20 { // map order is random: a conflict would show within a few runs
		project, _ := lintProject(t, files, nil)

		report, err := project.Lint(t.Context(), airulez.LintOptions{Severity: map[string]string{"secret-detected": "warning"}})

		require.NoError(t, err)
		for _, f := range findingsOf(report, "AR001") {
			assert.Equal(t, airulez.SeverityWarning, f.Severity)
		}
	}
}
