package serve

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/samber/oops"
)

// socketMode is the permission of the Unix socket: its owner only.
const socketMode = 0o600

// The socket is bound inside an owner-only staging directory before it is published; the names are short because a
// Unix socket path is limited to about 104 bytes and the staged path counts toward that limit.
const (
	stagingDirPrefix  = ".s"
	stagingSocketName = "s"
	stagingDirMode    = 0o700
	stagingSuffixLen  = 2
	stagingAttempts   = 8
)

// maxSocketPath is the longest Unix socket path the platform accepts.
func maxSocketPath() int { return len(syscall.RawSockaddrUnix{}.Path) - 1 }

// probeTimeout bounds the check that a socket path is held by a live service.
const probeTimeout = 500 * time.Millisecond

// ListenUnix binds the Unix socket path with owner-only permissions. A stale socket left by a service that died is
// replaced; a live one, or any other kind of file, is refused. Closing the listener removes the socket.
//
// The socket is created inside a private directory, restricted with a chmod and only then linked to path, so it is
// never reachable by another user, the path appears only once the socket is listening, and a competing start cannot
// replace an endpoint another service published first.
func ListenUnix(path string) (net.Listener, error) {
	return listenUnix(path, net.Listen)
}

// listenUnix is ListenUnix with the listen call injected, so a test can observe where the socket is first created.
func listenUnix(path string, listen func(network, address string) (net.Listener, error)) (net.Listener, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, oops.With("path", path).Wrapf(err, "resolve the socket path")
	}
	if len(abs) > maxSocketPath() {
		return nil, oops.With("path", abs).Errorf("the socket path is %d bytes; the limit is %d", len(abs), maxSocketPath())
	}
	if err := clearStaleSocket(abs); err != nil {
		return nil, err
	}
	dir, err := makeStagingDir(filepath.Dir(abs))
	if err != nil {
		return nil, oops.With("path", abs).Wrapf(err, "create a private directory for the socket")
	}
	l, err := bindPrivately(dir, abs, listen)
	if err != nil {
		_ = os.RemoveAll(dir) //nolint:errcheck // the bind error is what matters
		return nil, err
	}
	return &socketListener{Listener: l, path: abs, dir: dir}, nil
}

// makeStagingDir creates a new owner-only directory with a short random name inside parent.
func makeStagingDir(parent string) (string, error) {
	var lastErr error
	for range stagingAttempts {
		suffix := make([]byte, stagingSuffixLen)
		if _, err := rand.Read(suffix); err != nil {
			return "", err
		}
		dir := filepath.Join(parent, stagingDirPrefix+hex.EncodeToString(suffix))
		lastErr = os.Mkdir(dir, stagingDirMode)
		if lastErr == nil {
			return dir, nil
		}
		if !os.IsExist(lastErr) {
			break
		}
	}
	return "", lastErr
}

// bindPrivately listens inside dir, restricts the socket and links it to abs without replacing an existing entry.
func bindPrivately(dir, abs string, listen func(network, address string) (net.Listener, error)) (net.Listener, error) {
	private := filepath.Join(dir, stagingSocketName)
	if len(private) > maxSocketPath() {
		return nil, oops.With("path", abs).Errorf("the socket path is too long to stage a private socket beside it (%d bytes; the limit is %d)", len(private), maxSocketPath())
	}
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
	if err := publish(private, abs); err != nil {
		_ = l.Close() //nolint:errcheck // the publish error is what matters
		return nil, oops.With("path", abs).Wrapf(err, "publish the socket")
	}
	return l, nil
}

// publish makes the socket at private reachable at abs without replacing an existing entry. A hard link does this
// atomically; a filesystem that cannot link a socket (Windows) gets a rename after an existence check instead.
func publish(private, abs string) error {
	err := os.Link(private, abs)
	if err == nil {
		_ = os.Remove(private) //nolint:errcheck // the published link keeps the socket reachable
		return nil
	}
	if os.IsExist(err) {
		return err
	}
	if _, statErr := os.Lstat(abs); statErr == nil {
		return os.ErrExist
	}
	return os.Rename(private, abs)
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

// socketListener removes the socket and its staging directory when the listener closes.
type socketListener struct {
	net.Listener
	path string
	dir  string
	once sync.Once
}

// Addr returns the published socket address, not the staging path the socket was bound at.
func (s *socketListener) Addr() net.Addr {
	return &net.UnixAddr{Name: s.path, Net: "unix"}
}

// Close removes the socket file, stops listening and removes the staging directory. The path is unlinked before the
// listener closes so a service started in between cannot have its new socket removed, and only the first call touches
// the filesystem so a late second call cannot remove a socket a replacement service published at the same path.
func (s *socketListener) Close() error {
	s.once.Do(func() {
		_ = os.Remove(s.path) //nolint:errcheck // already gone when another process replaced it
	})
	err := s.Listener.Close()
	_ = os.RemoveAll(s.dir) //nolint:errcheck // best-effort removal of the directory this listener created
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
