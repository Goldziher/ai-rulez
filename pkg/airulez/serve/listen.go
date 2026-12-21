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

// privateDirPattern names the owner-only directory a socket is created in before it is moved into place, and
// privateSocketName the socket inside it; both are short because a Unix socket path is limited to about 104 bytes.
const (
	privateDirPattern = ".ars-"
	privateSocketName = "s"
)

// probeTimeout bounds the check that a socket path is held by a live service.
const probeTimeout = 500 * time.Millisecond

// ListenUnix binds the Unix socket path with owner-only permissions. A stale socket left by a service that died is
// replaced; a live one, or any other kind of file, is refused. Closing the listener removes the socket.
//
// The socket is created inside a private directory, restricted with a chmod and only then renamed to path, so it is
// never reachable by another user and the path appears only once the socket is listening.
func ListenUnix(path string) (net.Listener, error) {
	return listenUnix(path, net.Listen)
}

// listenUnix is ListenUnix with the listen call injected, so a test can observe where the socket is first created.
func listenUnix(path string, listen func(network, address string) (net.Listener, error)) (net.Listener, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, oops.With("path", path).Wrapf(err, "resolve the socket path")
	}
	if err := clearStaleSocket(abs); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(filepath.Dir(abs), privateDirPattern)
	if err != nil {
		return nil, oops.With("path", abs).Wrapf(err, "create a private directory for the socket")
	}
	l, err := bindPrivately(dir, abs, listen)
	if err != nil {
		_ = os.Remove(dir) //nolint:errcheck // the bind error is what matters
		return nil, err
	}
	return &socketListener{Listener: l, path: abs, dir: dir}, nil
}

// bindPrivately listens inside dir (owner-only by MkdirTemp), restricts the socket and moves it to abs.
func bindPrivately(dir, abs string, listen func(network, address string) (net.Listener, error)) (net.Listener, error) {
	private := filepath.Join(dir, privateSocketName)
	l, err := listen("unix", private)
	if err != nil {
		return nil, oops.With("path", abs).Wrapf(err, "listen on the socket")
	}
	if unix, ok := l.(*net.UnixListener); ok {
		unix.SetUnlinkOnClose(false)
	}
	if err := os.Chmod(private, socketMode); err != nil {
		_ = l.Close() //nolint:errcheck // the chmod error is what matters
		return nil, oops.With("path", abs).Wrapf(err, "restrict the socket to its owner")
	}
	if err := os.Rename(private, abs); err != nil {
		_ = l.Close() //nolint:errcheck // the rename error is what matters
		return nil, oops.With("path", abs).Wrapf(err, "move the socket into place")
	}
	return l, nil
}

// clearStaleSocket refuses a path held by a live service or by a file that is not a socket, and removes a stale socket.
func clearStaleSocket(abs string) error {
	info, err := os.Lstat(abs)
	switch {
	case err == nil && info.Mode()&os.ModeSocket == 0:
		return oops.With("path", abs).Errorf("%s exists and is not a socket", abs)
	case err == nil:
		if conn, dialErr := net.DialTimeout("unix", abs, probeTimeout); dialErr == nil {
			_ = conn.Close() //nolint:errcheck // a probe connection
			return oops.With("path", abs).Errorf("another service is listening on %s", abs)
		}
		if err := os.Remove(abs); err != nil {
			return oops.With("path", abs).Wrapf(err, "remove the stale socket")
		}
	case !os.IsNotExist(err):
		return oops.With("path", abs).Wrapf(err, "inspect the socket path")
	}
	return nil
}

// socketListener removes the socket and its private directory when the listener closes.
type socketListener struct {
	net.Listener
	path string
	dir  string
}

// Close stops listening and removes the socket file and the private directory it was created in.
func (s *socketListener) Close() error {
	err := s.Listener.Close()
	_ = os.Remove(s.path) //nolint:errcheck // already gone when another process replaced it
	_ = os.Remove(s.dir)  //nolint:errcheck // already gone when closed twice
	return err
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
