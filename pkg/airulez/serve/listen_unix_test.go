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
		assert.False(t, strings.HasPrefix(entry.Name(), stagingDirPrefix) || entry.Name() == "s.sock", "left behind: %s", entry.Name())
	}
}

// TestListenUnixReportsThePublishedAddress proves the listener advertises the path clients can dial.
func TestListenUnixReportsThePublishedAddress(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "s.sock")
	l, err := ListenUnix(sock)
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	assert.Equal(t, sock, l.Addr().String())
}

// TestListenUnixRefusesToReplaceALiveService proves a second start fails and leaves the first service reachable.
func TestListenUnixRefusesToReplaceALiveService(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "s.sock")
	first, err := ListenUnix(sock)
	require.NoError(t, err)
	t.Cleanup(func() { _ = first.Close() })

	_, err = ListenUnix(sock)
	require.Error(t, err)

	conn, err := net.Dial("unix", sock)
	require.NoError(t, err)
	require.NoError(t, conn.Close())
}

// TestListenUnixPublishNeverReplacesAnEntry proves that an entry appearing at the path after the stale check is kept.
func TestListenUnixPublishNeverReplacesAnEntry(t *testing.T) {
	dir := shortTempDir(t)
	sock := filepath.Join(dir, "s.sock")

	_, err := listenUnix(sock, func(network, address string) (net.Listener, error) {
		require.NoError(t, os.WriteFile(sock, []byte("other"), 0o600))
		return net.Listen(network, address)
	})
	require.Error(t, err)

	data, readErr := os.ReadFile(sock)
	require.NoError(t, readErr)
	assert.Equal(t, "other", string(data))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "the staging directory is removed after a failed publish")
}

// TestListenUnixCloseTwiceKeepsAReplacement proves a second Close cannot remove a socket published by a successor.
func TestListenUnixCloseTwiceKeepsAReplacement(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "s.sock")
	first, err := ListenUnix(sock)
	require.NoError(t, err)
	require.NoError(t, first.Close())

	second, err := ListenUnix(sock)
	require.NoError(t, err)
	t.Cleanup(func() { _ = second.Close() })

	_ = first.Close()

	conn, err := net.Dial("unix", sock)
	require.NoError(t, err, "the successor stays reachable")
	require.NoError(t, conn.Close())
}

// TestListenUnixRejectsAPathLongerThanTheSocketLimit proves an unreachable endpoint is refused up front.
func TestListenUnixRejectsAPathLongerThanTheSocketLimit(t *testing.T) {
	dir := shortTempDir(t)
	_, err := ListenUnix(filepath.Join(dir, strings.Repeat("x", maxSocketPath())))
	require.Error(t, err)
}
