package lint

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/internal/config"
	"github.com/Goldziher/ai-rulez/v5/internal/sarifout"
)

// The types below read back the parts of the SARIF document the tests assert on,
// so the assertions hold the wire format and not the producer's own model.
type (
	wireText struct {
		Text string `json:"text"`
	}
	wireArtifact struct {
		URI         string    `json:"uri"`
		URIBaseID   string    `json:"uriBaseId"`
		Description *wireText `json:"description"`
	}
	wireRegion struct {
		StartLine   int `json:"startLine"`
		StartColumn int `json:"startColumn"`
		EndColumn   int `json:"endColumn"`
	}
	wireLogical struct {
		Name               string `json:"name"`
		FullyQualifiedName string `json:"fullyQualifiedName"`
		Kind               string `json:"kind"`
	}
	wireLocation struct {
		PhysicalLocation struct {
			ArtifactLocation wireArtifact `json:"artifactLocation"`
			Region           *wireRegion  `json:"region"`
		} `json:"physicalLocation"`
		LogicalLocations []wireLogical `json:"logicalLocations"`
	}
	wireReplacement struct {
		DeletedRegion   wireRegion `json:"deletedRegion"`
		InsertedContent wireText   `json:"insertedContent"`
	}
	wireFix struct {
		ArtifactChanges []struct {
			ArtifactLocation wireArtifact      `json:"artifactLocation"`
			Replacements     []wireReplacement `json:"replacements"`
		} `json:"artifactChanges"`
	}
	wireSuppression struct {
		Kind          string `json:"kind"`
		Justification string `json:"justification"`
	}
	wireResult struct {
		RuleID              string            `json:"ruleId"`
		RuleIndex           int               `json:"ruleIndex"`
		Level               string            `json:"level"`
		Message             wireText          `json:"message"`
		Locations           []wireLocation    `json:"locations"`
		PartialFingerprints map[string]string `json:"partialFingerprints"`
		Fixes               []wireFix         `json:"fixes"`
		Suppressions        []wireSuppression `json:"suppressions"`
		BaselineState       string            `json:"baselineState"`
	}
	wireRun struct {
		Tool struct {
			Driver struct {
				Version string `json:"version"`
				Rules   []struct {
					ID            string `json:"id"`
					Relationships []struct {
						Target struct {
							ToolComponent struct {
								Name string `json:"name"`
							} `json:"toolComponent"`
						} `json:"target"`
					} `json:"relationships"`
				} `json:"rules"`
			} `json:"driver"`
		} `json:"tool"`
		Results            []wireResult            `json:"results"`
		OriginalURIBaseIDs map[string]wireArtifact `json:"originalUriBaseIds"`
		Taxonomies         []struct {
			Name string `json:"name"`
		} `json:"taxonomies"`
		Invocations []struct {
			ExecutionSuccessful bool          `json:"executionSuccessful"`
			WorkingDirectory    *wireArtifact `json:"workingDirectory"`
			Notifications       []struct {
				Level string `json:"level"`
			} `json:"toolExecutionNotifications"`
		} `json:"invocations"`
	}
	wireLog struct {
		Runs []wireRun `json:"runs"`
	}
)

// sarifOf renders c as SARIF and checks it against the official schema.
func sarifOf(t *testing.T, c Combined, o SARIFOptions) wireLog {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, WriteSARIFWith(&buf, c, o))
	require.NoError(t, sarifout.Validate(buf.Bytes()), buf.String())
	var log wireLog
	require.NoError(t, json.Unmarshal(buf.Bytes(), &log))
	require.Len(t, log.Runs, 1)
	return log
}

// fingerprintsByRule maps "<rule>@<file>" to the partial fingerprints of that
// result, so two runs over a moved file compare without their line numbers.
func fingerprintsByRule(log wireLog) map[string]string {
	out := map[string]string{}
	for _, r := range log.Runs[0].Results {
		if len(r.Locations) == 0 {
			continue
		}
		key := r.RuleID + "@" + r.Locations[0].PhysicalLocation.ArtifactLocation.URI + " " + r.Message.Text
		out[key] = r.PartialFingerprints[sarifFingerprint]
	}
	return out
}

func startLines(log wireLog) map[string]int {
	out := map[string]int{}
	for _, r := range log.Runs[0].Results {
		if len(r.Locations) == 0 || r.Locations[0].PhysicalLocation.Region == nil {
			continue
		}
		out[r.RuleID+"@"+r.Locations[0].PhysicalLocation.ArtifactLocation.URI+" "+r.Message.Text] = r.Locations[0].PhysicalLocation.Region.StartLine
	}
	return out
}

func combinedOf(t *testing.T, root string) Combined {
	t.Helper()
	return Combine([]*Report{lintReport(t, root)})
}

func TestSARIFFingerprintsSurviveLineShifts(t *testing.T) {
	tests := []struct {
		name         string
		insert       string
		wantSameLine bool
	}{
		{name: "blank lines above the finding", insert: "\n\n\n"},
		{name: "prose above the finding", insert: "Some new prose.\nAnd another line.\n"},
		{name: "nothing inserted", insert: "", wantSameLine: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := changedProject(t)
			before := sarifOf(t, combinedOf(t, root), SARIFOptions{})
			links := filepath.Join(root, ".ai-rulez/rules/links.md")
			body, err := os.ReadFile(links)
			require.NoError(t, err)
			// The new lines go below the frontmatter, above the findings.
			text := strings.Replace(string(body), "---\nSee", "---\n"+tt.insert+"See", 1)
			require.NoError(t, os.WriteFile(links, []byte(text), 0o644))

			after := sarifOf(t, combinedOf(t, root), SARIFOptions{})

			fpBefore, fpAfter := fingerprintsByRule(before), fingerprintsByRule(after)
			require.NotEmpty(t, fpBefore)
			assert.Equal(t, fpBefore, fpAfter, "fingerprints must not depend on the line number")
			for _, fp := range fpAfter {
				assert.NotEmpty(t, fp)
			}
			linesBefore, linesAfter := startLines(before), startLines(after)
			moved := 0
			for k, line := range linesBefore {
				if linesAfter[k] != line {
					moved++
				}
			}
			if tt.wantSameLine {
				assert.Zero(t, moved)
			} else {
				assert.Positive(t, moved, "the test must really shift a finding, or it proves nothing")
			}
		})
	}
}

func TestSARIFFingerprintChangesWhenTheFlaggedLineChanges(t *testing.T) {
	root := changedProject(t)
	before := fingerprintsByRule(sarifOf(t, combinedOf(t, root), SARIFOptions{}))
	links := filepath.Join(root, ".ai-rulez/rules/links.md")
	body, err := os.ReadFile(links)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(links, []byte(strings.Replace(string(body), "[gone](missing.md)", "[gone](vanished.md)", 1)), 0o644))

	after := fingerprintsByRule(sarifOf(t, combinedOf(t, root), SARIFOptions{}))

	assert.NotEqual(t, before, after, "an edit of the flagged line is a different finding")
}

func TestSARIFRealRunCarriesRegionAndLogicalLocations(t *testing.T) {
	log := sarifOf(t, combinedOf(t, changedProject(t)), SARIFOptions{})

	var link *wireResult
	for i := range log.Runs[0].Results {
		r := &log.Runs[0].Results[i]
		if r.RuleID == CodeLinkUnresolved && r.Locations[0].PhysicalLocation.ArtifactLocation.URI == ".ai-rulez/rules/links.md" {
			link = r
		}
	}
	require.NotNil(t, link)
	loc := link.Locations[0]
	assert.Equal(t, ".ai-rulez/rules/links.md", loc.PhysicalLocation.ArtifactLocation.URI)
	assert.Equal(t, "%SRCROOT%", loc.PhysicalLocation.ArtifactLocation.URIBaseID)
	region := loc.PhysicalLocation.Region
	assert.Equal(t, 4, region.StartLine)
	assert.Equal(t, 1, region.StartColumn)
	assert.Greater(t, region.EndColumn, region.StartColumn)
	require.Len(t, loc.LogicalLocations, 1)
	assert.Equal(t, wireLogical{Name: "links", FullyQualifiedName: "rule/links", Kind: "rule"}, loc.LogicalLocations[0])
}

func TestSARIFRunMetadata(t *testing.T) {
	tests := []struct {
		name     string
		rootURI  string
		wantBase wireArtifact
		wantWD   *wireArtifact
	}{
		{
			name:     "no root disclosed",
			wantBase: wireArtifact{Description: &wireText{Text: "the repository root"}},
		},
		{
			name:    "root disclosed",
			rootURI: "file:///work/repo",
			wantBase: wireArtifact{
				URI: "file:///work/repo/", Description: &wireText{Text: "the repository root"},
			},
			wantWD: &wireArtifact{URI: "file:///work/repo"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := sarifOf(t, sampleCombined(), SARIFOptions{Version: "9.9.9", RootURI: tt.rootURI}).Runs[0]

			assert.Equal(t, "9.9.9", run.Tool.Driver.Version)
			assert.Equal(t, tt.wantBase, run.OriginalURIBaseIDs["%SRCROOT%"])
			require.Len(t, run.Invocations, 1)
			assert.True(t, run.Invocations[0].ExecutionSuccessful)
			assert.Equal(t, tt.wantWD, run.Invocations[0].WorkingDirectory)
			require.Len(t, run.Taxonomies, 1)
			assert.Equal(t, analyzerTaxonomy, run.Taxonomies[0].Name)
			for _, rule := range run.Tool.Driver.Rules {
				require.Len(t, rule.Relationships, 1, rule.ID)
				assert.Equal(t, analyzerTaxonomy, rule.Relationships[0].Target.ToolComponent.Name)
			}
		})
	}
}

func TestSARIFSafeFixIsExported(t *testing.T) {
	root := fixProject(t)
	log := sarifOf(t, combinedOf(t, root), SARIFOptions{})

	byRule := map[string]wireResult{}
	for _, r := range log.Runs[0].Results {
		byRule[r.RuleID] = r
	}
	key := byRule[CodeFrontmatterKey]
	require.Len(t, key.Fixes, 1, "a safe single-line edit is exported")
	change := key.Fixes[0].ArtifactChanges[0]
	assert.Equal(t, ".ai-rulez/skills/deploy-helper/SKILL.md", change.ArtifactLocation.URI)
	repl := change.Replacements[0]
	assert.Equal(t, "allowed-tools: Read", repl.InsertedContent.Text)
	assert.Equal(t, 4, repl.DeletedRegion.StartLine)
	assert.Equal(t, 1, repl.DeletedRegion.StartColumn)
	assert.Equal(t, len("allowed_tools: Read")+1, repl.DeletedRegion.EndColumn)

	assert.Empty(t, byRule[CodeSkillNameInvalid].Fixes, "an unsafe fix is never offered to a tool that applies fixes")
	assert.Empty(t, byRule[CodeScriptNotExecutable].Fixes, "a mode change has no SARIF replacement")
}

func TestSARIFBaselineStates(t *testing.T) {
	c := sampleCombined()
	r := &Report{Root: ".", Findings: c.Findings}
	res := ApplyBaseline(r, &Baseline{Version: 1, Entries: []BaselineEntry{
		{Fingerprint: "ar1:aaaaaaaaaaaaaaaaaaaaaaaa", Reason: "test fixture"},
		{Fingerprint: "ar1:gone", Code: CodeLinkUnresolved, File: "docs/old.md", Message: "link gone.md does not exist"},
	}}, "lint-baseline.json", "2026-10-05")
	r.Baseline = &res

	run := sarifOf(t, Combine([]*Report{r}), SARIFOptions{}).Runs[0]

	states := map[string]string{}
	for _, res := range run.Results {
		states[res.PartialFingerprints[sarifFingerprint]] = res.BaselineState
	}
	assert.Equal(t, map[string]string{
		"ar1:aaaaaaaaaaaaaaaaaaaaaaaa": "unchanged",
		"ar1:bbbbbbbbbbbbbbbbbbbbbbbb": "new",
		"ar1:cccccccccccccccccccccccc": "new",
		"ar1:gone":                     "absent",
	}, states)
	for _, res := range run.Results {
		if res.BaselineState == "unchanged" {
			require.Len(t, res.Suppressions, 1, "an accepted finding is suppressed, not dropped")
			assert.Equal(t, "external", res.Suppressions[0].Kind)
			assert.Equal(t, "test fixture", res.Suppressions[0].Justification)
		} else {
			assert.Empty(t, res.Suppressions)
		}
	}
}

func TestSARIFWithoutABaselineHasNoBaselineState(t *testing.T) {
	run := sarifOf(t, sampleCombined(), SARIFOptions{}).Runs[0]

	for _, res := range run.Results {
		assert.Empty(t, res.BaselineState)
	}
}

func TestSARIFScanProblemsAreResultsAndNotifications(t *testing.T) {
	c := Combine([]*Report{{
		Root:     ".",
		Notices:  []string{"docs/x.bin: not linted (not a content file)"},
		Problems: []ScanProblem{{Kind: ProblemUnreadable, File: ".ai-rulez/rules/locked.md", Message: "the file could not be read, so it was not linted"}},
		Scope:    &ChangedScope{Since: "main", Depth: 1, Truncated: 3},
	}})

	run := sarifOf(t, c, SARIFOptions{}).Runs[0]

	got := map[string]wireResult{}
	for _, r := range run.Results {
		got[r.RuleID] = r
	}
	require.Len(t, got, 3)
	assert.Equal(t, "warning", got[ruleScanUnreadable].Level)
	assert.Equal(t, ".ai-rulez/rules/locked.md", got[ruleScanUnreadable].Locations[0].PhysicalLocation.ArtifactLocation.URI)
	assert.Equal(t, "note", got[ruleScanNotLinted].Level)
	assert.Equal(t, "docs/x.bin", got[ruleScanNotLinted].Locations[0].PhysicalLocation.ArtifactLocation.URI)
	assert.Equal(t, "warning", got[ruleScanTruncated].Level)
	assert.Empty(t, got[ruleScanTruncated].Locations, "a truncated scope names no file")
	assert.Len(t, run.Invocations[0].Notifications, 3)
	for _, r := range run.Results {
		assert.Equal(t, r.RuleID, run.Tool.Driver.Rules[r.RuleIndex].ID)
	}
}

func TestUnreadableContentFileBecomesAScanProblem(t *testing.T) {
	root := changedProject(t)
	cfg, err := config.LoadConfig(context.Background(), root)
	require.NoError(t, err)
	tree, err := LoadTree(root)
	require.NoError(t, err)
	// The file was loaded, then went away before the lint read it.
	require.NoError(t, os.Remove(filepath.Join(root, ".ai-rulez/rules/unrelated.md")))

	rep, err := Run(cfg, tree)

	require.NoError(t, err)
	require.Len(t, rep.Problems, 1)
	assert.Equal(t, ProblemUnreadable, rep.Problems[0].Kind)
	assert.True(t, strings.HasSuffix(rep.Problems[0].File, ".ai-rulez/rules/unrelated.md"), rep.Problems[0].File)
	run := sarifOf(t, Combine([]*Report{rep}), SARIFOptions{}).Runs[0]
	var ids []string
	for _, r := range run.Results {
		ids = append(ids, r.RuleID)
	}
	assert.Contains(t, ids, ruleScanUnreadable)
}

func TestLineSpan(t *testing.T) {
	tests := []struct {
		name         string
		text         string
		wantCol, end int
	}{
		{"plain", "hello", 1, 6},
		{"indented", "    hello  ", 5, 10},
		{"tab indent", "\thello", 2, 7},
		{"multibyte counts code points", "é x", 1, 4},
		{"blank", "   ", 0, 0},
		{"empty", "", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			col, end := lineSpan(tt.text)

			assert.Equal(t, tt.wantCol, col)
			assert.Equal(t, tt.end, end)
		})
	}
}

// sarifEmitEnv names the file a child process writes its SARIF document to.
const sarifEmitEnv = "AI_RULEZ_SARIF_EMIT"

func TestSARIFIsByteDeterministicAcrossProcesses(t *testing.T) {
	if out := os.Getenv(sarifEmitEnv); out != "" {
		var buf bytes.Buffer
		require.NoError(t, WriteSARIFWith(&buf, sampleCombined(), SARIFOptions{Version: "1.2.3"}))
		require.NoError(t, os.WriteFile(out, buf.Bytes(), 0o600))
		return
	}
	exe, err := os.Executable()
	require.NoError(t, err)
	var first []byte
	for i := range 12 { // Go seeds map iteration per process, so one process proves nothing
		file := filepath.Join(t.TempDir(), "out.sarif")
		cmd := exec.Command(exe, "-test.run=^TestSARIFIsByteDeterministicAcrossProcesses$")
		cmd.Env = append(os.Environ(), sarifEmitEnv+"="+file)
		require.NoError(t, cmd.Run())
		got, err := os.ReadFile(file)
		require.NoError(t, err)
		if i == 0 {
			first = got
			require.NotEmpty(t, first)
			continue
		}
		require.Equal(t, string(first), string(got), "process %d differs from the first", i)
	}
}

func TestSARIFEmptyCollectionsHaveOneStableShape(t *testing.T) {
	tests := []struct {
		name  string
		combo Combined
	}{
		{"a finding without a fix or suppression", sampleCombined()},
		{"no findings at all", Combined{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			require.NoError(t, WriteSARIFWith(&buf, tt.combo, SARIFOptions{}))
			require.NoError(t, sarifout.Validate(buf.Bytes()), buf.String())
			var doc struct {
				Runs []struct {
					Results []map[string]json.RawMessage `json:"results"`
				} `json:"runs"`
			}
			require.NoError(t, json.Unmarshal(buf.Bytes(), &doc))

			require.NotNil(t, doc.Runs[0].Results, "run.results is always emitted, even with no findings")
			for _, res := range doc.Runs[0].Results {
				assert.JSONEq(t, "[]", string(res["fixes"]), "an absent fix is an empty array, never null")
				assert.NotContains(t, res, "suppressions", "an unsuppressed result carries no suppressions")
				assert.NotContains(t, string(res["locations"]), "null")
			}
			assert.NotContains(t, buf.String(), "null")
		})
	}
}

func TestSARIFDeclaresTheColumnUnit(t *testing.T) {
	run := BuildSARIF(Combined{}, SARIFOptions{}).Runs[0]

	require.NotNil(t, run.ColumnKind)
	assert.Equal(t, "unicodeCodePoints", *run.ColumnKind)
}
