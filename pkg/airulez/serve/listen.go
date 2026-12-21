package serve

import (
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/samber/oops"
)

// socketMode is the permission of the Unix socket: its owner only.
const socketMode = 0o600

// probeTimeout bounds the check that a socket path is held by a live service.
const probeTimeout = 500 * time.Millisecond

// ListenUnix binds the Unix socket path with owner-only permissions, which hold from the moment the socket exists: it is
// created under a restrictive umask and only then confirmed with a chmod. A stale
// socket left by a service that died is replaced; a live one, or any other kind
// of file, is refused. Closing the listener removes the socket.
func ListenUnix(path string) (net.Listener, error) {
	return listenUnix(path, net.Listen)
}

// listenUnix is ListenUnix with the listen call injected, so a test can observe the umask it runs under.
func listenUnix(path string, listen func(network, address string) (net.Listener, error)) (net.Listener, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, oops.With("path", path).Wrapf(err, "resolve the socket path")
	}
	info, err := os.Lstat(abs)
	switch {
	case err == nil && info.Mode()&os.ModeSocket == 0:
		return nil, oops.With("path", abs).Errorf("%s exists and is not a socket", abs)
	case err == nil:
		if conn, dialErr := net.DialTimeout("unix", abs, probeTimeout); dialErr == nil {
			_ = conn.Close() //nolint:errcheck // a probe connection
			return nil, oops.With("path", abs).Errorf("another service is listening on %s", abs)
		}
		if err := os.Remove(abs); err != nil {
			return nil, oops.With("path", abs).Wrapf(err, "remove the stale socket")
		}
	case !os.IsNotExist(err):
		return nil, oops.With("path", abs).Wrapf(err, "inspect the socket path")
	}
	var l net.Listener
	withRestrictiveUmask(func() { l, err = listen("unix", abs) })
	if err != nil {
		return nil, oops.With("path", abs).Wrapf(err, "listen on the socket")
	}
	if err := os.Chmod(abs, socketMode); err != nil {
		_ = l.Close() //nolint:errcheck // the chmod error is what matters
		return nil, oops.With("path", abs).Wrapf(err, "restrict the socket to its owner")
	}
	return l, nil
}

// ListenTCP binds addr. Unless allowNonLoopback is set the host must be a
// loopback address or "localhost": an address with no host (":8080") would listen
// on every interface and is refused. TCP carries no authentication, so any local
// process can connect; prefer the Unix socket.
func ListenTCP(addr string, allowNonLoopback bool) (net.Listener, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, oops.With("addr", addr).Wrapf(err, "parse the listen address")
	}
	if !allowNonLoopback && !isLoopbackHost(host) {
		return nil, oops.With("addr", addr).Errorf("refusing %q: it is not a loopback address (use 127.0.0.1 or [::1], or --allow-non-loopback)", addr)
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, oops.With("addr", addr).Wrapf(err, "listen on the address")
	}
	return l, nil
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
