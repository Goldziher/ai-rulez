package sarifout

import (
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/internal/sarifout/sarifcheck"
)

func TestArtifactURI(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		wantURI  string
		wantBase string
	}{
		{"relative", "docs/a.md", "docs/a.md", SrcRoot},
		{"windows separators", `docs\a.md`, "docs/a.md", SrcRoot},
		{"spaces and hashes are escaped", "my docs/a#b.md", "my%20docs/a%23b.md", SrcRoot},
		{"absolute is a file uri", "/etc/x y", "file:///etc/x%20y", ""},
		{"a colon in a top-level file name is not a scheme", "notes:v1.md", "notes%3Av1.md", SrcRoot},
		{"a colon in a nested name is not a scheme", "docs/a:b.md", "docs/a%3Ab.md", SrcRoot},
		{"a scheme is kept as a file uri path", "C:/x", "file:///C:/x", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uri, base := ArtifactURI(tt.in)

			assert.Equal(t, tt.wantURI, uri)
			assert.Equal(t, tt.wantBase, base)
		})
	}
}

func TestLevel(t *testing.T) {
	assert.Equal(t, "error", Level("error"))
	assert.Equal(t, "warning", Level("warning"))
	assert.Equal(t, "note", Level("info"))
	assert.Equal(t, "note", Level(""))
}

func TestRuleSetKeepsFirstOccurrenceAndIndexes(t *testing.T) {
	var s RuleSet
	assert.Equal(t, []Rule{}, s.Rules(), "an empty set still serializes as an array")

	a := s.Add(Rule{ID: "B"})
	b := s.Add(Rule{ID: "A"})
	again := s.Add(Rule{ID: "B", Name: "second"})

	assert.Equal(t, []int{0, 1, 0}, []int{a, b, again})
	assert.Equal(t, []Rule{{ID: "B"}, {ID: "A"}}, s.Rules())
	assert.Equal(t, []Rule{{ID: "A"}, {ID: "B"}}, s.SortedRules())
	assert.Equal(t, "B", s.Rules()[0].ID, "sorting a copy leaves the indexes valid")
}

func TestLoc(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		region Region
		want   Location
	}{
		{"line only", "a b.md", Region{StartLine: 3}, Location{PhysicalLocation: &Physical{
			ArtifactLocation: Artifact{URI: "a%20b.md", URIBaseID: SrcRoot}, Region: &Region{StartLine: 3}}}},
		{"no region", "a.md", Region{}, Location{PhysicalLocation: &Physical{ArtifactLocation: Artifact{URI: "a.md", URIBaseID: SrcRoot}}}},
		{"columns", "a.md", Region{StartLine: 2, StartColumn: 4, EndColumn: 9}, Location{PhysicalLocation: &Physical{
			ArtifactLocation: Artifact{URI: "a.md", URIBaseID: SrcRoot}, Region: &Region{StartLine: 2, StartColumn: 4, EndColumn: 9}}}},
		{"absolute", "/etc/x", Region{StartLine: 1}, Location{PhysicalLocation: &Physical{
			ArtifactLocation: Artifact{URI: "file:///etc/x"}, Region: &Region{StartLine: 1}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Loc(tt.path, tt.region))
		})
	}
}

func TestEncodeOmitsUnsetFieldsAndKeepsRequiredOnes(t *testing.T) {
	var buf bytes.Buffer
	log := NewLog(Run{
		Tool:    Tool{Driver: Driver{Name: "t", InformationURI: InformURI, Rules: []Rule{}}},
		Results: []Result{{RuleID: "X", Level: LevelNote, Message: Text{Text: "m"}}},
	})

	require.NoError(t, Encode(&buf, log))

	require.NoError(t, sarifcheck.Validate(buf.Bytes()), buf.String())
	out := buf.String()
	assert.Contains(t, out, `"$schema": "`+Schema+`"`)
	assert.Contains(t, out, `"rules": []`)
	for _, absent := range []string{"ruleIndex", "locations", "baselineState", "invocations", "taxonomies", "originalUriBaseIds"} {
		assert.NotContains(t, out, absent)
	}
}

func TestEncodeReportsAWriterFailure(t *testing.T) {
	err := Encode(failingWriter{}, NewLog())

	require.Error(t, err)
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }
