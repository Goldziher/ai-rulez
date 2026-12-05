package workspace_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/internal/testutil"
	"github.com/Goldziher/ai-rulez/v5/internal/workspace"
)

func TestOpenConfinedStaysInsideTheRoot(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	for dir, text := range map[string]string{filepath.Join(root, "real"): "inside", outside: "secret"} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "f.md"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A parent directory swapped for a link out of the root.
	testutil.SymlinkOrSkip(t, outside, filepath.Join(root, "swapped"))
	ws, err := workspace.OS(root)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		file    string
		wantErr bool
	}{
		{name: "a file below the root", file: "real/f.md"},
		{name: "a file below a parent that leads out", file: "swapped/f.md", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, err := workspace.OpenConfined(ws, tt.file)
			if err == nil {
				_ = f.Close()
			}
			if (err != nil) != tt.wantErr {
				t.Errorf("OpenConfined(%q) error = %v, wantErr %v", tt.file, err, tt.wantErr)
			}
		})
	}
	plain, err := ws.Open("swapped/f.md")
	if err != nil {
		t.Fatalf("the plain open is expected to follow the link, which is what the confined open prevents: %v", err)
	}
	_ = plain.Close()
}
