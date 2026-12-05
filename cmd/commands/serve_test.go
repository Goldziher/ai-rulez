package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServeNeedsAListener(t *testing.T) {
	cmd := newServeCmd()
	cmd.SetContext(t.Context())

	err := cmd.RunE(cmd, nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "--socket or --listen")
}

func TestOpenServeListeners(t *testing.T) {
	t.Run("refuses a non-loopback address and leaves no socket behind", func(t *testing.T) {
		dir, err := os.MkdirTemp("", "arsv")
		require.NoError(t, err)
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		sock := filepath.Join(dir, "s.sock")

		listeners, err := openServeListeners(sock, "0.0.0.0:0", false)

		require.Error(t, err)
		assert.Nil(t, listeners)
		assert.Contains(t, err.Error(), "loopback")
		_, statErr := os.Lstat(sock)
		assert.True(t, os.IsNotExist(statErr), "the socket bound before the failure is closed and removed")
	})
	t.Run("binds the socket and a loopback port", func(t *testing.T) {
		dir, err := os.MkdirTemp("", "arsv")
		require.NoError(t, err)
		t.Cleanup(func() { _ = os.RemoveAll(dir) })

		listeners, err := openServeListeners(filepath.Join(dir, "s.sock"), "127.0.0.1:0", false)

		require.NoError(t, err)
		require.Len(t, listeners, 2)
		for _, l := range listeners {
			require.NoError(t, l.Close())
		}
	})
}
