package schema

import (
	"embed"
	"sort"
	"strings"

	"github.com/samber/oops"
)

//go:embed *.schema.json
var schemaFiles embed.FS

// schemaSuffix ends the file name of every schema.
const schemaSuffix = ".schema.json"

// outputAliases name a schema by the output it describes, not by its file: the
// lint report is the document of `validate --format json`.
var outputAliases = map[string]string{
	"lint-report": "validate-report",
}

// OutputNames lists the names `ai-rulez schema <name>` accepts, sorted: the
// stem of every schema file and the output aliases.
//
// Experimental.
func OutputNames() []string {
	entries, err := schemaFiles.ReadDir(".")
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries)+len(outputAliases))
	for _, e := range entries {
		names = append(names, strings.TrimSuffix(e.Name(), schemaSuffix))
	}
	for alias := range outputAliases {
		names = append(names, alias)
	}
	sort.Strings(names)
	return names
}

// Output returns the JSON Schema embedded in the binary for the named output,
// for example "content-scan", "graph" or "lint-report".
//
// Experimental.
func Output(name string) ([]byte, error) {
	if target, ok := outputAliases[name]; ok {
		name = target
	}
	data, err := schemaFiles.ReadFile(name + schemaSuffix)
	if err != nil {
		return nil, oops.With("schema", name).Wrapf(err, "unknown schema %q", name)
	}
	return data, nil
}
