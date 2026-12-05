// Package schematest checks the documents the library and the CLI produce
// against the JSON Schemas embedded in the binary. It is for tests.
package schematest

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/kaptinlin/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/schema"
)

// Validate fails t unless doc validates against the named schema.
func Validate(t *testing.T, name string, doc []byte) {
	t.Helper()
	result := validate(t, name, doc)
	assert.True(t, result.IsValid(), "the document does not validate against %s: %v", name, result.Errors)
}

// AssertRejects fails t when doc validates against the named schema.
func AssertRejects(t *testing.T, name string, doc []byte) {
	t.Helper()
	assert.False(t, validate(t, name, doc).IsValid(), "the document validates against %s", name)
}

func validate(t *testing.T, name string, doc []byte) *jsonschema.EvaluationResult {
	t.Helper()
	data, err := schema.Output(name)
	require.NoError(t, err)
	compiled, err := jsonschema.NewCompiler().Compile(data)
	require.NoError(t, err)
	return compiled.Validate(doc)
}

// ValidateValue marshals v and validates it against the named schema.
func ValidateValue(t *testing.T, name string, v any) {
	t.Helper()
	doc, err := json.Marshal(v)
	require.NoError(t, err)
	Validate(t, name, doc)
}

// AssertFieldsMatch fails t unless the JSON field names of typ, followed through
// slices, maps, pointers and structs, are exactly the property names the named
// schema declares. A field added to the Go type without the schema, or the other
// way round, fails here even when no fixture exercises it.
func AssertFieldsMatch(t *testing.T, name string, typ reflect.Type) {
	t.Helper()
	data, err := schema.Output(name)
	require.NoError(t, err)
	var doc any
	require.NoError(t, json.Unmarshal(data, &doc))
	inSchema := map[string]bool{}
	schemaProperties(doc, inSchema)
	inGo := map[string]bool{}
	goFields(typ, inGo, map[reflect.Type]bool{})
	assert.Equal(t, sorted(inGo), sorted(inSchema), "the JSON fields of %s and of schema %s differ", typ, name)
}

func schemaProperties(node any, out map[string]bool) {
	switch n := node.(type) {
	case map[string]any:
		if props, ok := n["properties"].(map[string]any); ok {
			for k := range props {
				out[k] = true
			}
		}
		for _, v := range n {
			schemaProperties(v, out)
		}
	case []any:
		for _, v := range n {
			schemaProperties(v, out)
		}
	}
}

func goFields(typ reflect.Type, out map[string]bool, seen map[reflect.Type]bool) {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array || typ.Kind() == reflect.Map {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct || seen[typ] {
		return
	}
	seen[typ] = true
	for i := range typ.NumField() {
		f := typ.Field(i)
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || tag == "-" {
			continue
		}
		if tag == "" {
			tag = f.Name
		}
		out[tag] = true
		goFields(f.Type, out, seen)
	}
}

func sorted(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
