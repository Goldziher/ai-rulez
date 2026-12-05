package commands

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/schema"
)

func runSchemaCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newSchemaCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestSchemaCmdPrintsTheEmbeddedSchema(t *testing.T) {
	want, err := schema.Output("content-scan")
	require.NoError(t, err)

	got, err := runSchemaCmd(t, "content-scan")

	require.NoError(t, err)
	assert.Equal(t, string(want), got)
}

func TestSchemaCmdListsNamesWithoutAnArgument(t *testing.T) {
	got, err := runSchemaCmd(t)

	require.NoError(t, err)
	assert.Contains(t, got, "content-resolve\n")
	assert.Contains(t, got, "lint-report\n")
}

func TestSchemaCmdFailsOnAnUnknownName(t *testing.T) {
	_, err := runSchemaCmd(t, "nope")

	require.Error(t, err)
}
