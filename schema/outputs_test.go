package schema_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/schema"
)

var publishedOutputs = []string{"convert-report", "lint-report", "content-scan", "content-resolve", "graph"}

func TestOutputReturnsTheSchemaOfEveryPublishedOutput(t *testing.T) {
	for _, name := range publishedOutputs {
		t.Run(name, func(t *testing.T) {
			// Act
			data, err := schema.Output(name)

			// Assert
			require.NoError(t, err)
			var doc struct {
				Schema string `json:"$schema"`
				Props  struct {
					Version struct {
						Const int `json:"const"`
					} `json:"schema_version"`
				} `json:"properties"`
			}
			require.NoError(t, json.Unmarshal(data, &doc))
			assert.NotEmpty(t, doc.Schema)
			assert.Equal(t, 1, doc.Props.Version.Const, "every output declares its schema_version")
			assert.Contains(t, schema.OutputNames(), name)
		})
	}
}

func TestOutputRejectsAnUnknownName(t *testing.T) {
	_, err := schema.Output("nope")

	require.Error(t, err)
}
