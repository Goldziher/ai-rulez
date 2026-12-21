package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetInAndUnsetInPruneEmptyTables(t *testing.T) {
	doc := map[string]any{}
	require.NoError(t, setIn(doc, []string{"a", "b", "c"}, 1))
	require.NoError(t, setIn(doc, []string{"a", "d"}, 2))
	assert.Equal(t, map[string]any{"a": map[string]any{"b": map[string]any{"c": 1}, "d": 2}}, doc)

	unsetIn(doc, []string{"a", "b", "c"})
	assert.Equal(t, map[string]any{"a": map[string]any{"d": 2}}, doc, "the emptied table b is pruned, a keeps d")

	unsetIn(doc, []string{"a", "d"})
	assert.Empty(t, doc, "every table left empty is pruned")

	unsetIn(doc, []string{"missing", "key"})
	assert.Empty(t, doc)
}

func TestSetInRefusesToDescendThroughAScalar(t *testing.T) {
	doc := map[string]any{"a": "scalar"}
	err := setIn(doc, []string{"a", "b"}, 1)
	require.Error(t, err)
	assert.Equal(t, map[string]any{"a": "scalar"}, doc)
}
