//go:build !windows

package serve

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestListenUnixCreatesTheSocketOwnerOnly proves the socket is never wider than 0600, whatever the process umask:
// the umask in force while the listener is created is restrictive, and it is restored afterwards.
func TestListenUnixCreatesTheSocketOwnerOnly(t *testing.T) {
	before := currentUmask()
	dir := shortTempDir(t)
	sock := filepath.Join(dir, "s.sock")
	probe := filepath.Join(dir, "probe")

	var created os.FileMode
	l, err := listenUnix(sock, func(network, address string) (net.Listener, error) {
		file, openErr := os.OpenFile(probe, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o777)
		require.NoError(t, openErr)
		require.NoError(t, file.Close())
		info, statErr := os.Stat(probe)
		require.NoError(t, statErr)
		created = info.Mode().Perm()
		return net.Listen(network, address)
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	assert.Equal(t, os.FileMode(0o600), created, "a file created while the socket is bound is owner-only")

	info, err := os.Stat(sock)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	assert.Equal(t, before, currentUmask(), "the process umask is restored after the listener is created")
}

func currentUmask() int {
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	return mask
}
