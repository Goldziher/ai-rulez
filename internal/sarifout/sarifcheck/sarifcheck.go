// Package sarifcheck validates SARIF documents against the official SARIF 2.1.0
// JSON schema. It exists for tests: importing it embeds the schema, so no
// command links it.
package sarifcheck

import (
	_ "embed" // the schema is embedded
	"encoding/json"
	"sync"

	"github.com/kaptinlin/jsonschema"
	"github.com/samber/oops"
)

// schemaJSON is the OASIS SARIF 2.1.0 errata 01 schema (see NOTICE.txt).
//
//go:embed sarif-schema-2.1.0.json
var schemaJSON []byte

var compiled = sync.OnceValues(func() (*jsonschema.Schema, error) {
	return jsonschema.NewCompiler().Compile(schemaJSON)
})

// Validate returns an error naming every place doc departs from the SARIF 2.1.0
// schema, or nil when it conforms. doc must be JSON.
func Validate(doc []byte) error {
	schema, err := compiled()
	if err != nil {
		return oops.Wrapf(err, "compile the SARIF schema")
	}
	var v any
	if err := json.Unmarshal(doc, &v); err != nil {
		return oops.Wrapf(err, "the document is not JSON")
	}
	res := schema.Validate(v)
	if res.IsValid() {
		return nil
	}
	b := oops.In("sarifcheck")
	for field, e := range res.Errors {
		b = b.With(field, e.Error())
	}
	return b.Errorf("the document does not conform to the SARIF 2.1.0 schema")
}
