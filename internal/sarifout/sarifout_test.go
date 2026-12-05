package sarifout

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/owenrumney/go-sarif/v3/pkg/report/v210/sarif"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestAddRuleKeepsFirstOccurrenceAndIndexes(t *testing.T) {
	run := NewRun("t", "")

	a := AddRule(run, NewRule("B", "b"))
	b := AddRule(run, NewRule("A", "a"))
	again := AddRule(run, NewRule("B", "second"))

	assert.Equal(t, []int{0, 1, 0}, []int{a, b, again})
	require.Len(t, run.Tool.Driver.Rules, 2)
	assert.Equal(t, "b", *run.Tool.Driver.Rules[0].Name, "the first registration wins")
}

func TestLoc(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		region     *sarif.Region
		wantURI    string
		wantBase   string
		wantRegion bool
	}{
		{"line only", "a b.md", Region(3, 0, 0, 0), "a%20b.md", SrcRoot, true},
		{"no region", "a.md", nil, "a.md", SrcRoot, false},
		{"region without a line is left out", "a.md", Region(0, 4, 0, 9), "a.md", SrcRoot, false},
		{"columns", "a.md", Region(2, 4, 0, 9), "a.md", SrcRoot, true},
		{"absolute", "/etc/x", Region(1, 0, 0, 0), "file:///etc/x", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loc := Loc(tt.path, tt.region)

			assert.Equal(t, tt.wantURI, *loc.PhysicalLocation.ArtifactLocation.URI)
			if tt.wantBase == "" {
				assert.Nil(t, loc.PhysicalLocation.ArtifactLocation.URIBaseID)
			} else {
				assert.Equal(t, tt.wantBase, *loc.PhysicalLocation.ArtifactLocation.URIBaseID)
			}
			assert.Equal(t, tt.wantRegion, loc.PhysicalLocation.Region != nil)
		})
	}
}

func TestRegionLeavesZeroFieldsUnset(t *testing.T) {
	r := Region(2, 0, 0, 9)

	assert.Equal(t, 2, *r.StartLine)
	assert.Nil(t, r.StartColumn)
	assert.Nil(t, r.EndLine)
	assert.Equal(t, 9, *r.EndColumn)
}

func sampleReport() *sarif.Report {
	run := NewRun("t", "1.0")
	for _, id := range []string{"B", "A"} {
		idx := AddRule(run, WithLevel(NewRule(id, id), LevelWarn))
		res := NewResult(id, idx, LevelWarn, "m "+id)
		res.Locations = []*sarif.Location{Loc("d/"+id+".md", Region(1, 0, 0, 0))}
		res.PartialFingerprints = map[string]string{"z": "1", "a": "2", "m": "3"}
		res.Properties = Props(map[string]any{"z": 1, "a": 2, "m": 3})
		run.AddResult(res)
	}
	run.Invocations = []*sarif.Invocation{Invocation(true, nil)}
	return NewReport(run)
}

func TestEncodeWritesAValidDocumentWithAlwaysPresentResults(t *testing.T) {
	var buf bytes.Buffer

	require.NoError(t, Encode(&buf, NewReport(NewRun("t", ""))))

	require.NoError(t, Validate(buf.Bytes()), buf.String())
	out := buf.String()
	assert.Contains(t, out, `"$schema": "`+Schema+`"`)
	assert.Contains(t, out, `"results": []`, "a run with no findings still has a results array")
	assert.True(t, strings.HasSuffix(out, "}\n"))
}

func TestEncodeIsByteDeterministicAcrossProcesses(t *testing.T) {
	if os.Getenv("SARIFOUT_EMIT") != "" {
		require.NoError(t, Encode(os.Stdout, sampleReport()))
		return
	}
	exe, err := os.Executable()
	require.NoError(t, err)
	var first []byte
	for i := range 12 {
		cmd := exec.Command(exe, "-test.run=^TestEncodeIsByteDeterministicAcrossProcesses$")
		cmd.Env = append(os.Environ(), "SARIFOUT_EMIT=1")
		raw, err := cmd.Output()
		require.NoError(t, err)
		out := raw[:bytes.LastIndex(raw, []byte("}\n"))+2] // the test binary prints PASS after the document
		if i == 0 {
			first = out
			require.NoError(t, Validate(out), string(out))
			continue
		}
		require.Equal(t, string(first), string(out), "run %d differs", i)
	}
}

func TestValidateRejectsAnInvalidDocument(t *testing.T) {
	require.Error(t, Validate([]byte(`{"version":"2.0.0","runs":[{"tool":{}}]}`)))
	require.Error(t, Validate([]byte(`not json`)))
}

func TestEncodeReportsAWriterFailure(t *testing.T) {
	err := Encode(failingWriter{}, NewReport())

	require.Error(t, err)
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestValidateRejectsWhatTheModelWouldHide(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, Encode(&buf, NewReport(NewRun("x", "1"))))
	require.NoError(t, Validate(buf.Bytes()))
	tests := []struct {
		name string
		doc  string
	}{
		{"no runs", `{"version":"2.1.0"}`},
		{"an unknown property", `{"version":"2.1.0","bogus":1,"runs":[{"tool":{"driver":{"name":"x"}},"results":[]}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Error(t, Validate([]byte(tt.doc)))
		})
	}
}
