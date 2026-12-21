//go:build !windows

package serve

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestListenUnixNeverExposesTheSocketBeforeItIsReady proves the socket is created in an owner-only directory, that the
// requested path does not exist while it is being bound, and that the path accepts connections as soon as it exists.
func TestListenUnixNeverExposesTheSocketBeforeItIsReady(t *testing.T) {
	previous := syscall.Umask(0)
	t.Cleanup(func() { syscall.Umask(previous) })

	dir := shortTempDir(t)
	sock := filepath.Join(dir, "s.sock")

	var parentMode os.FileMode
	l, err := listenUnix(sock, func(network, address string) (net.Listener, error) {
		assert.NotEqual(t, sock, address, "the socket is not bound at its final path")
		_, statErr := os.Lstat(sock)
		assert.True(t, os.IsNotExist(statErr), "the final path does not exist while the socket is being bound")
		info, infoErr := os.Stat(filepath.Dir(address))
		require.NoError(t, infoErr)
		parentMode = info.Mode().Perm()
		return net.Listen(network, address)
	})
	require.NoError(t, err)

	assert.Equal(t, os.FileMode(0o700), parentMode, "the socket is created in an owner-only directory")
	info, err := os.Stat(sock)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "even under umask 000")

	conn, err := net.Dial("unix", sock)
	require.NoError(t, err, "the path is connectable the moment it exists")
	require.NoError(t, conn.Close())

	require.NoError(t, l.Close())
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, entry := range entries {
		assert.False(t, strings.HasPrefix(entry.Name(), privateDirPattern) || entry.Name() == "s.sock", "left behind: %s", entry.Name())
	}
}
