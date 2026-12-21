package hooks

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// runsPluginVerify reports whether args invoke `verify --plugin`.
func runsPluginVerify(args []string) bool {
	return slices.Contains(args, "verify") && slices.Contains(args, "--plugin")
}

// verifiesNestedConfigs reports whether a `verify --plugin` invocation walks
// nested configs: without --recursive it checks only the root configuration, so
// a nested plugin config's own outputs look foreign to it.
func verifiesNestedConfigs(args []string) bool {
	return slices.Contains(args, "--recursive")
}

func TestPluginVerifyArgsClassification(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		wantVerify    bool
		wantRecursive bool
	}{
		{"recursive", []string{"verify", "--recursive", "--plugin", "--if-configured"}, true, true},
		{"non-recursive", []string{"verify", "--plugin", "--if-configured"}, true, false},
		{"other command", []string{"generate", "--check"}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.wantVerify, runsPluginVerify(tt.args))
			assert.Equal(t, tt.wantRecursive, verifiesNestedConfigs(tt.args))
		})
	}
}

// Every shipped hook that runs `verify --plugin` must run it recursively, so a
// nested plugin config's marketplace outputs are not reported as obsolete.
func TestShippedPluginVerifyHooksAreRecursive(t *testing.T) {
	var polyCatalog struct {
		Hooks []struct {
			ID   string   `toml:"id"`
			Args []string `toml:"args"`
		} `toml:"hooks"`
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "poly-hooks.toml"))
	require.NoError(t, err)
	require.NoError(t, toml.Unmarshal(data, &polyCatalog))

	var preCommit []struct {
		ID   string   `yaml:"id"`
		Args []string `yaml:"args"`
	}
	data, err = os.ReadFile(filepath.Join("..", "..", ".pre-commit-hooks.yaml"))
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(data, &preCommit))

	checked := map[string]int{}
	for _, hook := range polyCatalog.Hooks {
		if runsPluginVerify(hook.Args) {
			checked["poly-hooks.toml:"+hook.ID]++
			assert.True(t, verifiesNestedConfigs(hook.Args), "poly-hooks.toml hook %s must pass --recursive", hook.ID)
		}
	}
	for _, hook := range preCommit {
		if runsPluginVerify(hook.Args) {
			checked[".pre-commit-hooks.yaml:"+hook.ID]++
			assert.True(t, verifiesNestedConfigs(hook.Args), ".pre-commit-hooks.yaml hook %s must pass --recursive", hook.ID)
		}
	}
	assert.Equal(t, 1, checked["poly-hooks.toml:ai-rulez-plugin-verify"])
	assert.Equal(t, 1, checked[".pre-commit-hooks.yaml:ai-rulez-plugin-verify"])
}
