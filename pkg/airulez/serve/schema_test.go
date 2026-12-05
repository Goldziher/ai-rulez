package serve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kaptinlin/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// definition compiles one definition of the protocol schema.
func definition(t *testing.T, name string) *jsonschema.Schema {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "schema", "serve.v1.schema.json"))
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	doc["oneOf"] = nil
	delete(doc, "oneOf")
	doc["$ref"] = "#/definitions/" + name
	patched, err := json.Marshal(doc)
	require.NoError(t, err)
	compiled, err := jsonschema.NewCompiler().Compile(patched)
	require.NoError(t, err)
	return compiled
}

func requireValid(t *testing.T, name string, body []byte) {
	t.Helper()
	res := definition(t, name).Validate(body)
	require.True(t, res.IsValid(), "%s: %v\n%s", name, res.Errors, body)
}

func TestTheSchemaDescribesWhatTheServiceSpeaks(t *testing.T) {
	root := shortTempDir(t)
	proj := filepath.Join(root, "proj")
	writeTree(t, proj, map[string]string{".ai-rulez/config.toml": "version = \"5.0\"\nname = \"svc\"\npresets = [\"claude\"]\n"})
	_, sock := startServer(t, Config{Roots: []string{root}})
	c := dial(t, sock)
	scan := inline(agentsFiles)
	resolve := inline(agentsFiles)
	resolve["path"] = "services/api/handler.go"
	batch := inline(agentsFiles)
	batch["paths"] = []string{"AGENTS.md"}
	doc := map[string]any{"document": map[string]any{"kind": "rule", "path": "r.md", "content": "---\ndescription: x\n---\nx\n"}}

	calls := []struct {
		method, result string
		params         any
	}{
		{MethodScan, "scanResult", scan},
		{MethodResolve, "resolveResult", resolve},
		{MethodResolveBatch, "resolveBatchResult", batch},
		{MethodGraph, "graphResult", scan},
		{MethodLint, "lintResult", doc},
		{MethodLint, "lintResult", dirWS(proj)},
		{MethodSARIF, "sarifResult", doc},
		{MethodHealth, "healthResult", nil},
		{MethodVersion, "versionResult", nil},
	}
	for _, tt := range calls {
		t.Run(tt.method, func(t *testing.T) {
			req := map[string]any{"jsonrpc": "2.0", "id": 1, "method": tt.method}
			if tt.params != nil {
				req["params"] = tt.params
			}
			requireValid(t, "request", mustJSON(t, req))
			resp := c.call(tt.method, tt.params)
			require.Nil(t, resp.Error)
			requireValid(t, "response", mustJSON(t, resp))
			requireValid(t, tt.result, resp.Result)
		})
	}

	t.Run("error", func(t *testing.T) {
		resp := c.call(MethodScan, dirWS("/"))
		require.NotNil(t, resp.Error)
		requireValid(t, "response", mustJSON(t, resp))
	})
	t.Run("cancel", func(t *testing.T) {
		requireValid(t, "request", mustJSON(t, map[string]any{"jsonrpc": "2.0", "id": 2, "method": MethodCancel, "params": map[string]any{"id": 1}}))
		resp := c.call(MethodCancel, map[string]any{"id": 99})
		requireValid(t, "cancelResult", resp.Result)
	})
}

func TestTheSchemaRejectsBadRequests(t *testing.T) {
	for name, body := range map[string]string{
		"no method":          `{"jsonrpc":"2.0","id":1}`,
		"wrong version":      `{"jsonrpc":"1.0","id":1,"method":"scan"}`,
		"unknown method":     `{"jsonrpc":"2.0","id":1,"method":"nope"}`,
		"two workspaces":     `{"jsonrpc":"2.0","id":1,"method":"scan","params":{"workspace":{"dir":"/a","files":{}}}}`,
		"unknown scan field": `{"jsonrpc":"2.0","id":1,"method":"scan","params":{"workspace":{"dir":"/a"},"x":1}}`,
		"cancel without id":  `{"jsonrpc":"2.0","id":1,"method":"cancel","params":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			assert.False(t, definition(t, "request").Validate([]byte(body)).IsValid())
		})
	}
}
