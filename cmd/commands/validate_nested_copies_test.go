package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNestedRootDirs(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		want  []string
	}{
		{name: "no nested root", files: []string{".ai-rulez/config.toml"}},
		{name: "nested root", files: []string{".ai-rulez/config.toml", "plugin/.ai-rulez/config.toml"}, want: []string{"plugin"}},
		{name: "config directory without a config", files: []string{".ai-rulez/config.toml", "plugin/.ai-rulez/rules/a.md"}},
		{name: "pruned directory", files: []string{".ai-rulez/config.toml", "node_modules/x/.ai-rulez/config.toml"}},
		{name: "roots at every depth", files: []string{"a/.ai-rulez/config.toml", "a/b/.ai-rulez/config.toml"}, want: []string{"a", "a/b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			for _, f := range tt.files {
				path := filepath.Join(base, filepath.FromSlash(f))
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte("version = \"5.0\"\n"), 0o600))
			}
			want := []string{}
			for _, w := range tt.want {
				want = append(want, filepath.Join(base, w))
			}
			assert.Equal(t, want, nestedRootDirs(base))
		})
	}
}
