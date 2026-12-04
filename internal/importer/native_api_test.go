package importer

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestContextFiles(t *testing.T) {
	files := ContextFiles()
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	assert.IsIncreasing(t, paths)
	for _, want := range []string{"AGENTS.md", "CLAUDE.md", ".cursorrules", ".junie/guidelines.md"} {
		assert.Contains(t, paths, want)
	}
}

func TestMapRuleFrontmatter(t *testing.T) {
	tests := []struct {
		name       string
		fm         map[string]any
		cursor     bool
		activation string
		globs      []string
		statuses   []Status
	}{
		{name: "paths", fm: map[string]any{"paths": []any{"a/**"}}, activation: "glob", globs: []string{"a/**"}},
		{name: "applyTo catch-all is always", fm: map[string]any{"applyTo": "**"}},
		{name: "cursor description only is auto", fm: map[string]any{"description": "d"}, cursor: true, activation: "auto", statuses: []Status{StatusApproximated}},
		{name: "unknown key is dropped", fm: map[string]any{"title": "x"}, statuses: []Status{StatusDropped}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MapRuleFrontmatter("r.md", tt.fm, tt.cursor)
			assert.Equal(t, tt.activation, got.Activation)
			assert.Equal(t, tt.globs, got.Globs)
			var statuses []Status
			for _, f := range got.Findings {
				statuses = append(statuses, f.Status)
			}
			assert.Equal(t, tt.statuses, statuses)
		})
	}
}

func TestParseFrontmatterQuoted(t *testing.T) {
	got, ok := ParseFrontmatterQuoted("globs: **/*.go\n")
	require.True(t, ok)
	assert.Equal(t, map[string]any{"globs": "**/*.go"}, got)

	_, ok = ParseFrontmatterQuoted("paths: [a\n")
	assert.False(t, ok)

	_, ok = ParseFrontmatterQuoted("- a\n- b\n")
	assert.False(t, ok)
}
