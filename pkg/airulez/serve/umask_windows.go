//go:build windows

package serve

// withRestrictiveUmask runs fn as is: Windows has no umask, and Unix sockets there are not created with a Unix mode.
func withRestrictiveUmask(fn func()) {
	fn()
}
