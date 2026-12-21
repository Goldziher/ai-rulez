//go:build !windows

package serve

import (
	"sync"
	"syscall"
)

// umaskMu serializes the process-wide umask change: two listeners opened at once must not restore each other's mask.
var umaskMu sync.Mutex

// withRestrictiveUmask runs fn with the process umask set to 0o177, so a file the call creates is owner-only from the
// moment it exists. The mask is restored before the function returns.
func withRestrictiveUmask(fn func()) {
	umaskMu.Lock()
	defer umaskMu.Unlock()
	previous := syscall.Umask(0o177)
	defer syscall.Umask(previous)
	fn()
}
