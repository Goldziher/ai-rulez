package lint

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/internal/config"
)

const (
	goodSkill = "---\nname: deploy\ndescription: Deploy the billing service to staging. Use when releasing billing changes to the staging cluster.\n---\n# Deploy\n\nRun the deploy script.\n"
	awsKey    = "AKIAIOSFODNN7EXAMPLE"
)

func codesOf(fs []Finding) []string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		out = append(out, f.Code)
	}
	return out
}

func TestCheckDocument(t *testing.T) {
	tests := []struct {
		name     string
		doc      Document
		wantCode string
		wantLine int
		wantNone bool
	}{
		{
			name: "a clean skill has no finding", wantNone: true,
			doc: Document{Kind: "skill", Path: "skills/deploy/SKILL.md", Content: goodSkill},
		},
		{
			name: "a credential is a security finding on its line", wantCode: CodeSecretDetected, wantLine: 9,
			doc: Document{Kind: "skill", Path: "skills/deploy/SKILL.md", Content: goodSkill + "\nexport AWS_KEY=" + awsKey + "\n"},
		},
		{
			name: "an inline ignore does not silence a finding of the document itself", wantCode: CodeSecretDetected, wantLine: 10,
			doc: Document{Kind: "skill", Path: "skills/deploy/SKILL.md", Content: goodSkill + "\n<!-- ai-rulez-lint-ignore: AR001 -->\nexport AWS_KEY=" + awsKey + "\n"},
		},
		{
			name: "a skill without a description", wantCode: CodeDescriptionMissing, wantLine: 1,
			doc: Document{Kind: "skill", Path: "skills/deploy/SKILL.md", Content: "---\nname: deploy\n---\n# Deploy\n\nbody text here\n"},
		},
		{
			name: "a link to a file that does not exist is not checked without a tree", wantNone: true,
			doc: Document{Kind: "skill", Path: "skills/deploy/SKILL.md", Content: goodSkill + "\nSee [guide](references/nowhere.md) and `src/gone.go`.\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir()) // nothing of the document, nor of a project, exists on disk

			fs, err := CheckDocument(tt.doc, nil)

			require.NoError(t, err)
			if tt.wantNone {
				assert.Empty(t, fs, dump(fs))
				return
			}
			var hit *Finding
			for i := range fs {
				if fs[i].Code == tt.wantCode {
					hit = &fs[i]
				}
			}
			require.NotNil(t, hit, "want %s in %v", tt.wantCode, codesOf(fs))
			assert.Equal(t, tt.wantLine, hit.Line)
			assert.Equal(t, tt.doc.Path, hit.File, "findings carry the document's own path")
			assert.Equal(t, tt.doc.Path, hit.RepoPath())
			assert.NotEmpty(t, hit.Fingerprint())
			require.NotNil(t, hit.Meta.Item)
			assert.Equal(t, ItemRef{Kind: "skill", Name: "deploy"}, *hit.Meta.Item)
			assert.Empty(t, hit.Root)
		})
	}
}

func TestCheckDocumentReportsAColumnRange(t *testing.T) {
	fs, err := CheckDocument(Document{Kind: "rule", Path: "rules/a.md", Content: "---\ndescription: a rule\n---\n  key: " + awsKey + "  \n"}, nil)

	require.NoError(t, err)
	require.Contains(t, codesOf(fs), CodeSecretDetected)
	for _, f := range fs {
		if f.Code == CodeSecretDetected {
			assert.Equal(t, 3, f.Meta.Col, "the span starts after the indentation")
			assert.Equal(t, 3+len("key: "+awsKey), f.Meta.EndCol, "and ends before the trailing blanks")
		}
	}
}

func TestCheckDocumentHonorsLintSettings(t *testing.T) {
	doc := Document{Kind: "skill", Path: "skills/deploy/SKILL.md", Content: goodSkill + "\nexport AWS_KEY=" + awsKey + "\n"}
	tests := []struct {
		name     string
		lc       *config.LintConfig
		wantSev  Severity
		wantNone bool
	}{
		{"default severity", nil, SeverityError, false},
		{"overridden to warning", &config.LintConfig{Severity: map[string]string{"AR001": "warning"}}, SeverityWarning, false},
		{"overridden by name", &config.LintConfig{Severity: map[string]string{"secret-detected": "info"}}, SeverityInfo, false},
		{"switched off", &config.LintConfig{Severity: map[string]string{"AR001": "off"}}, "", true},
		{"ignored", &config.LintConfig{Ignore: []string{"AR001"}}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs, err := CheckDocument(doc, tt.lc)

			require.NoError(t, err)
			var got []Severity
			for _, f := range fs {
				if f.Code == CodeSecretDetected {
					got = append(got, f.Severity)
				}
			}
			if tt.wantNone {
				assert.Empty(t, got)
				return
			}
			assert.Equal(t, []Severity{tt.wantSev}, got)
		})
	}
}

func TestCheckDocumentRejectsBadInput(t *testing.T) {
	tests := []struct {
		name string
		doc  Document
	}{
		{"unknown kind", Document{Kind: "widget", Path: "a.md"}},
		{"empty path", Document{Kind: "rule", Path: ""}},
		{"absolute path", Document{Kind: "rule", Path: "/etc/a.md"}},
		{"parent path", Document{Kind: "rule", Path: "../a.md"}},
		{"parent path below", Document{Kind: "rule", Path: "a/../../b.md"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs, err := CheckDocument(tt.doc, nil)

			require.Error(t, err)
			assert.Nil(t, fs)
		})
	}
}

func TestDocumentName(t *testing.T) {
	tests := []struct{ path, want string }{
		{"skills/deploy/SKILL.md", "deploy"},
		{"commands/ship/COMMAND.md", "ship"},
		{"rules/style.md", "style"},
		{"SKILL.md", "SKILL"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			assert.Equal(t, tt.want, documentName(tt.path))
		})
	}
}

func TestEveryDocumentCheckIsRegistered(t *testing.T) {
	registered := map[string]bool{}
	for _, c := range ruleTables().itemChecks {
		registered[c.unit.name] = true
	}
	for name := range documentChecks() {
		assert.True(t, registered[name], "documentChecks names %s, which no longer exists", name)
	}
}

func TestCheckDocumentHonorsTheConfiguredAnalyzers(t *testing.T) {
	doc := Document{Kind: "skill", Path: "skills/deploy/SKILL.md", Content: goodSkill + "\nexport AWS_KEY=" + awsKey + "\n"}
	tests := []struct {
		name      string
		analyzers []string
		wantFound bool
	}{
		{"all analyzers", nil, true},
		{"the security analyzer", []string{AnalyzerSecurity}, true},
		{"another analyzer only", []string{"budgets"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs, err := CheckDocument(doc, &config.LintConfig{Analyzers: tt.analyzers})

			require.NoError(t, err)
			assert.Equal(t, tt.wantFound, slices.Contains(codesOf(fs), CodeSecretDetected))
		})
	}
}

// A document is checked on its own text: a lock file on the disk beside the
// path it is placed at must not suppress AR054.
func TestCheckDocumentIgnoresLockFilesOnDisk(t *testing.T) {
	tests := []struct {
		name string
		doc  Document
		lock string
	}{
		{name: "package.json", doc: Document{Kind: kindRule, Path: "package.json", Content: `{"dependencies":{"left-pad":"latest"}}`}, lock: "package-lock.json"},
		{name: "pyproject.toml", doc: Document{Kind: kindRule, Path: "pyproject.toml", Content: "[project]\nname = \"x\"\ndependencies = [\"requests\"]\n"}, lock: "uv.lock"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			bare, locked := t.TempDir(), t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(locked, tt.lock), []byte("{}\n"), 0o600))

			// Act
			want, err := checkDocumentIn(bare, tt.doc, nil)
			require.NoError(t, err)
			got, err := checkDocumentIn(locked, tt.doc, nil)
			require.NoError(t, err)

			// Assert
			assert.Contains(t, codesOf(want), CodeUnpinnedManifest)
			assert.Equal(t, codesOf(want), codesOf(got))
		})
	}
}
