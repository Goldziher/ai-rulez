package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kaptinlin/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/internal/testutil"
)

func fileByPath(t *testing.T, r *Report, rel string) FileAction {
	t.Helper()
	for _, f := range r.Files {
		if f.Path == rel {
			return f
		}
	}
	require.Failf(t, "file not in the report", "%s in %+v", rel, r.Files)
	return FileAction{}
}

func TestNativePlan_NestedInstructionFiles(t *testing.T) {
	tests := []struct {
		name      string
		files     map[string]string
		wantItems []string
		wantGlobs map[string]string // item path -> scope glob
	}{
		{
			name:      "AGENTS.md in a subdirectory is context scoped to it",
			files:     map[string]string{"AGENTS.md": "Root.\n", "docs/AGENTS.md": "Docs rules.\n"},
			wantItems: []string{"context/agents-docs.md", "context/agents.md"},
			wantGlobs: map[string]string{"context/agents-docs.md": "docs/**"},
		},
		{
			name: "every instruction file name is carried",
			files: map[string]string{
				"services/api/CLAUDE.md": "Api.\n", "web/GEMINI.md": "Web.\n", "web/BUGBOT.md": "Bugs.\n",
			},
			wantItems: []string{"context/bugbot-web.md", "context/claude-services-api.md", "context/gemini-web.md"},
			wantGlobs: map[string]string{
				"context/claude-services-api.md": "services/api/**", "context/gemini-web.md": "web/**", "context/bugbot-web.md": "web/**",
			},
		},
		{
			name:      "own frontmatter scope wins",
			files:     map[string]string{"docs/AGENTS.md": "---\nglobs:\n  - '**/*.md'\n---\nDocs.\n"},
			wantItems: []string{"context/agents-docs.md"},
			wantGlobs: map[string]string{"context/agents-docs.md": "**/*.md"},
		},
		{
			name:      "other frontmatter keys are kept next to the scope",
			files:     map[string]string{"docs/AGENTS.md": "---\ndescription: Docs\n---\nDocs.\n"},
			wantItems: []string{"context/agents-docs.md"},
			wantGlobs: map[string]string{"context/agents-docs.md": "docs/**"},
		},
		{
			name:      "a directory with its own configuration is a project of its own",
			files:     map[string]string{"AGENTS.md": "Root.\n", "pkg/AGENTS.md": "Pkg.\n", "pkg/.ai-rulez/config.toml": "version = 5\n"},
			wantItems: []string{"context/agents.md"},
		},
		{
			name:      "hidden and dependency directories are skipped",
			files:     map[string]string{"AGENTS.md": "Root.\n", ".hidden/AGENTS.md": "H.\n", "node_modules/x/AGENTS.md": "N.\n"},
			wantItems: []string{"context/agents.md"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			p := planOf(t, nativeImporter{}, mapFS(tt.files), Options{})

			// Assert
			assert.Equal(t, tt.wantItems, itemRels(p))
			for i := range p.Items {
				it := &p.Items[i]
				want, scoped := tt.wantGlobs[it.Rel()]
				if !scoped {
					continue
				}
				assert.Equal(t, []string{want}, itemGlobs(it.Main), it.Rel())
			}
		})
	}
}

func TestConvert_NestedInstructionFilesReachTheReport(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{"AGENTS.md": "Root.\n", "docs/CLAUDE.md": "Docs only.\n"})

	// Act
	report, err := Convert(context.Background(), ConvertOptions{Source: dir})

	// Assert
	require.NoError(t, err)
	assert.Zero(t, report.Validation.Errors, "%v", report.Validation.Messages)
	f := fileByPath(t, report, "context/claude-docs.md")
	assert.Equal(t, "docs/CLAUDE.md", f.Origin)
	assert.Equal(t, []string{"docs/**"}, f.Globs)
	assert.NotNil(t, findingFor(&Plan{Findings: report.Findings}, StatusMapped, "docs/CLAUDE.md", "context"))
}

func TestNativePlan_CopilotExcludeAgentIsCarried(t *testing.T) {
	tests := []struct {
		name        string
		value       string
		wantStatus  Status
		wantInRule  string
		wantMissing string
	}{
		{"code-review is mapped", "code-review", StatusMapped, "excludeAgent: code-review", ""},
		{"cloud-agent is mapped", "cloud-agent", StatusMapped, "excludeAgent: cloud-agent", ""},
		{"a list is not a Copilot value and is dropped", "[a, b]", StatusDropped, "", "excludeAgent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			file := ".github/instructions/a.instructions.md"
			fsys := mapFS(map[string]string{file: "---\napplyTo: \"src/**\"\nexcludeAgent: " + tt.value + "\n---\nBody\n"})

			// Act
			p := planOf(t, nativeImporter{}, fsys, Options{})

			// Assert
			require.Len(t, p.Items, 1)
			f := findingFor(p, tt.wantStatus, file, "excludeAgent")
			require.NotNil(t, f, "%v", p.Findings)
			if tt.wantStatus == StatusMapped {
				assert.Nil(t, findingFor(p, StatusDropped, file, "excludeAgent"), "mapped, not dropped: %v", p.Findings)
				assert.Empty(t, f.Code, "a mapped finding has no code")
				assert.Contains(t, string(p.Items[0].Main), "metadata:\n  "+tt.wantInRule)
				return
			}
			assert.Equal(t, CodeDropped, f.Code)
			assert.NotContains(t, string(p.Items[0].Main), tt.wantMissing)
		})
	}
}

func TestConvert_ExcludeAgentPassesValidation(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		".github/instructions/a.instructions.md": "---\napplyTo: \"src/**\"\nexcludeAgent: code-review\n---\nBody\n",
	})

	// Act
	report, err := Convert(context.Background(), ConvertOptions{Source: dir, Write: true})

	// Assert
	require.NoError(t, err)
	assert.Zero(t, report.Validation.Errors, "%v", report.Validation.Messages)
	assert.Zero(t, report.Validation.Warnings, "%v", report.Validation.Messages)
	assert.Zero(t, report.Counts.Dropped)
	data, rerr := os.ReadFile(filepath.Join(dir, ".ai-rulez", "rules", "a.md"))
	require.NoError(t, rerr)
	assert.Contains(t, string(data), "excludeAgent: code-review")
}

func TestReport_EveryItemHasAnOrigin(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	testutil.WriteTree(t, dir, sampleProject)
	testutil.WriteTree(t, dir, map[string]string{"GEMINI.md": "@AGENTS.md\n", "docs/AGENTS.md": "Docs.\n"})

	// Act
	report, err := Convert(context.Background(), ConvertOptions{Source: dir})
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, report.WriteJSON(&buf))

	// Assert
	var decoded struct {
		Findings []map[string]any `json:"findings"`
		Files    []map[string]any `json:"files"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &decoded))
	require.NotEmpty(t, decoded.Findings)
	require.NotEmpty(t, decoded.Files)
	for _, f := range decoded.Findings {
		assert.NotEmpty(t, f["origin"], "%v", f)
		assert.Equal(t, f["source"], f["origin"], "%v", f)
	}
	for _, f := range decoded.Files {
		assert.NotEmpty(t, f["origin"], "%v", f)
	}
	assert.Equal(t, OriginProject, fileByPath(t, report, "config.toml").Origin)
	assert.Equal(t, "docs/AGENTS.md", fileByPath(t, report, "context/agents-docs.md").Origin)
}

func TestConvert_DryRunReturnsContentAndGlobs(t *testing.T) {
	tests := []struct {
		name        string
		write       bool
		wantContent bool
	}{
		{"a dry run carries the planned content", false, true},
		{"a write leaves the content out", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			testutil.WriteTree(t, dir, map[string]string{
				".cursor/rules/ts.mdc": "---\nglobs: src/**/*.ts\n---\nUse strict mode.\n",
				"docs/AGENTS.md":       "Docs.\n",
			})

			// Act
			report, err := Convert(context.Background(), ConvertOptions{Source: dir, Write: tt.write})

			// Assert
			require.NoError(t, err)
			rule := fileByPath(t, report, "rules/ts.md")
			nested := fileByPath(t, report, "context/agents-docs.md")
			assert.Equal(t, []string{"src/**/*.ts"}, rule.Globs)
			assert.Equal(t, []string{"docs/**"}, nested.Globs)
			assert.Equal(t, "rule", rule.Kind)
			if !tt.wantContent {
				assert.Nil(t, rule.Content)
				assert.Nil(t, nested.Content)
				return
			}
			require.NotNil(t, rule.Content)
			assert.Contains(t, *rule.Content, "Use strict mode.")
			require.NotNil(t, nested.Content)
			assert.Contains(t, *nested.Content, "Docs.")
			cfg := fileByPath(t, report, "config.toml").Content
			require.NotNil(t, cfg)
			assert.Contains(t, *cfg, "version")
			assert.False(t, report.Written)
			_, serr := os.Stat(filepath.Join(dir, ".ai-rulez"))
			assert.True(t, os.IsNotExist(serr), "a dry run writes nothing")
		})
	}
}

func TestReport_DryRunWithNestedFilesConformsToSchema(t *testing.T) {
	// Arrange
	schemaBytes, err := os.ReadFile(filepath.Join("..", "..", "schema", "convert-report.schema.json"))
	require.NoError(t, err)
	schema, err := jsonschema.NewCompiler().Compile(schemaBytes)
	require.NoError(t, err)
	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		"AGENTS.md":                              "Root.\n",
		"docs/AGENTS.md":                         "Docs.\n",
		".github/instructions/a.instructions.md": "---\napplyTo: \"src/**\"\nexcludeAgent: code-review\n---\nBody\n",
	})

	// Act
	report, err := Convert(context.Background(), ConvertOptions{Source: dir})
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, report.WriteJSON(&buf))

	// Assert
	result := schema.Validate(buf.Bytes())
	assert.True(t, result.IsValid(), "%v", result.Errors)
}

func TestNativeDetect_ReportsNestedInstructionFiles(t *testing.T) {
	// Arrange
	fsys := mapFS(map[string]string{"docs/CLAUDE.md": "Docs.\n"})

	// Act
	got := nativeImporter{}.Detect(fsys)

	// Assert
	assert.Equal(t, []string{"docs/CLAUDE.md"}, got)
}

func TestConvert_AutoImportsProjectWithOnlyANestedFile(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{"docs/CLAUDE.md": "Docs.\n"})

	// Act
	report, err := Convert(context.Background(), ConvertOptions{Source: dir})

	// Assert
	require.NoError(t, err)
	nested := fileByPath(t, report, "context/claude-docs.md")
	assert.Equal(t, "docs/CLAUDE.md", nested.Origin)
	assert.Equal(t, []string{"docs/**"}, nested.Globs)
}

func TestDescribeFiles_EmptyTextContent(t *testing.T) {
	tests := []struct {
		name        string
		data        []byte
		withContent bool
		wantJSON    string
	}{
		{"an empty file in a dry run keeps an empty content", []byte{}, true, `"content":""`},
		{"a write leaves the content out", []byte("x"), false, ""},
		{"a binary file leaves the content out", []byte{0xff, 0xfe}, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			d := describeFiles(&Plan{}, "", map[string][]byte{"f.txt": tt.data}, tt.withContent)["f.txt"]
			raw, err := json.Marshal(d.action("f.txt", ActionCreate))

			// Assert
			require.NoError(t, err)
			if tt.wantJSON == "" {
				assert.NotContains(t, string(raw), `"content"`)
				return
			}
			assert.Contains(t, string(raw), tt.wantJSON)
		})
	}
}

func TestScopeToDir(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"no frontmatter", "Body\n", "---\nglobs:\n  - 'docs/**'\n---\n\nBody\n"},
		{"populated globs are kept", "---\nglobs: src/**\n---\nBody\n", "---\nglobs: src/**\n---\nBody\n"},
		{"populated paths are kept", "---\npaths:\n  - src/**\n---\nBody\n", "---\npaths:\n  - src/**\n---\nBody\n"},
		{"empty globs list is replaced", "---\nglobs: []\n---\nBody\n", "---\nglobs:\n  - 'docs/**'\n---\nBody\n"},
		{"empty paths is replaced, other keys kept", "---\npaths:\ndescription: x\n---\nBody\n", "---\nglobs:\n  - 'docs/**'\ndescription: x\n---\nBody\n"},
		{"an alias of the removed scope keeps its value", "---\nglobs: &empty []\nmetadata:\n  saved: *empty\n---\nBody\n", "---\nglobs:\n  - 'docs/**'\nmetadata:\n  saved: []\n---\nBody\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, scopeToDir(tt.text, "docs"))
		})
	}
}
