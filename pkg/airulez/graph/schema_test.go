package graph_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/internal/schematest"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/graph"
)

func TestGraphConformsToItsSchema(t *testing.T) {
	// Arrange
	g := fixtureGraph(t)

	// Act and assert
	require.NotEmpty(t, g.Diagnostics)
	schematest.ValidateValue(t, "graph", g)
	assert.Equal(t, graph.SchemaVersion, g.SchemaVersion)
}

func TestGraphSchemaRejectsAnotherMajorVersion(t *testing.T) {
	// Arrange
	g := fixtureGraph(t)
	g.SchemaVersion++
	out, err := json.Marshal(g)
	require.NoError(t, err)

	// Act and assert
	schematest.AssertRejects(t, "graph", out)
}

func TestGraphSchemaFieldsMatchTheGoType(t *testing.T) {
	schematest.AssertFieldsMatch(t, "graph", reflect.TypeFor[graph.Graph]())
}
