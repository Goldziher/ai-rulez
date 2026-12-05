package content_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/internal/schematest"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

func TestScanResultConformsToItsSchema(t *testing.T) {
	// Arrange
	res := scanFiles(t, fixtureFiles(t), content.Options{})

	// Act and assert
	schematest.ValidateValue(t, "content-scan", res)
	assert.Equal(t, content.SchemaVersion, res.SchemaVersion)
}

func TestResolveContextConformsToItsSchema(t *testing.T) {
	// Arrange
	res := scanFiles(t, fixtureFiles(t), content.Options{})

	// Act
	ctx, err := content.Resolve(res, "services/api/handlers/user.go", content.ResolveOptions{})
	require.NoError(t, err)

	// Assert
	require.NotEmpty(t, ctx.Entries)
	schematest.ValidateValue(t, "content-resolve", ctx)
	assert.Equal(t, content.SchemaVersion, ctx.SchemaVersion)
}

func TestSchemasRejectAnotherMajorVersion(t *testing.T) {
	// Arrange
	res := scanFiles(t, fixtureFiles(t), content.Options{})
	ctx, err := content.Resolve(res, "main.go", content.ResolveOptions{})
	require.NoError(t, err)
	res.SchemaVersion++
	ctx.SchemaVersion++

	// Act and assert
	for name, doc := range map[string]any{"content-scan": res, "content-resolve": ctx} {
		out, err := json.Marshal(doc)
		require.NoError(t, err)
		schematest.AssertRejects(t, name, out)
	}
}

func TestSchemaFieldsMatchTheGoTypes(t *testing.T) {
	schematest.AssertFieldsMatch(t, "content-scan", reflect.TypeFor[content.Result]())
	schematest.AssertFieldsMatch(t, "content-resolve", reflect.TypeFor[content.Context]())
}
