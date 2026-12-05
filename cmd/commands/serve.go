package commands

import (
	"errors"
	"fmt"
	"net"
	"os/signal"
	"syscall"
	"time"

	"github.com/samber/oops"
	"github.com/spf13/cobra"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/serve"
)

// Flags of `serve`.
const (
	flagServeSocket         = "socket"
	flagServeListen         = "listen"
	flagServeAllowRoot      = "root"
	flagServeNonLoopback    = "allow-non-loopback"
	flagServeMaxRequest     = "max-request-bytes"
	flagServeMaxResult      = "max-result-bytes"
	flagServeMaxConcurrent  = "max-concurrent"
	flagServeCacheEntries   = "cache-entries"
	flagServeRequestTimeout = "request-timeout"
	flagServeMaxTimeout     = "max-request-timeout"
)

// newServeCmd builds the command that runs the content service: scan, resolve, graph and lint over a socket.
func newServeCmd() *cobra.Command {
	var (
		socket, listen             string
		roots                      []string
		nonLoopback                bool
		maxRequest, maxResult      int
		maxConcurrent, cacheSize   int
		requestTimeout, maxTimeout time.Duration
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Serve the content scan, resolve, graph and lint API over a socket",
		Long: `Keep the engine warm for a consumer that is not written in Go. The service answers newline-delimited
JSON-RPC 2.0 on a Unix socket (--socket) and, optionally, on a TCP loopback address (--listen). The operations
are scan, resolve, resolve_batch, graph, lint, sarif, health and version. A request names its workspace: a
directory or a git repository and revision below a --root, or files held in the request. Results are cached by
content hash, so a repeated scan of unchanged content returns from the cache.

The service is built for untrusted content: it reads only below the roots you give, starts only read-only git
commands, runs no scanner and no other program, and bounds every request in size, time, concurrency and result
size. A limit or a parse failure is an error result, never a crash. TCP has no authentication: it accepts a
loopback address unless --allow-non-loopback is set, and the Unix socket (mode 0600) is the safer transport.`,
		Example: `  ai-rulez serve --socket /run/user/1000/ai-rulez.sock --root ~/code
  ai-rulez serve --socket /tmp/ai-rulez.sock
  ai-rulez serve --listen 127.0.0.1:7878 --root /srv/repos`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if socket == "" && listen == "" {
				return fail(oops.Errorf("serve needs --%s or --%s", flagServeSocket, flagServeListen))
			}
			srv, err := serve.New(serve.Config{
				Roots: roots, Version: Version, MaxRequestBytes: maxRequest, MaxResultBytes: maxResult,
				MaxConcurrent: maxConcurrent, CacheEntries: cacheSize, DefaultTimeout: requestTimeout, MaxTimeout: maxTimeout,
			})
			if err != nil {
				return fail(err)
			}
			listeners, err := openServeListeners(socket, listen, nonLoopback)
			if err != nil {
				return fail(err)
			}
			for _, l := range listeners {
				if _, werr := fmt.Fprintf(cmd.ErrOrStderr(), "ai-rulez serve: listening on %s %s\n", l.Addr().Network(), l.Addr()); werr != nil {
					return fail(errors.Join(oops.Wrapf(werr, "report the listeners"), closeServeListeners(listeners)))
				}
			}
			ctx, stop := signal.NotifyContext(watchParentContext(cmd), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			return fail(srv.Serve(ctx, listeners...))
		},
	}
	f := cmd.Flags()
	f.StringVar(&socket, flagServeSocket, "", "Unix socket to listen on (mode 0600; a stale socket is replaced, a live one is refused)")
	f.StringVar(&listen, flagServeListen, "", "TCP address to listen on, loopback only unless --"+flagServeNonLoopback+" (for example 127.0.0.1:7878)")
	f.StringArrayVar(&roots, flagServeAllowRoot, nil, "Directory requests may read, repeatable; a directory or repository workspace must lie below one (none: inline files only)")
	f.BoolVar(&nonLoopback, flagServeNonLoopback, false, "Allow --"+flagServeListen+" to bind a non-loopback address; the protocol has no authentication")
	f.IntVar(&maxRequest, flagServeMaxRequest, 0, "Largest request in bytes; 0 is the default (4 MiB)")
	f.IntVar(&maxResult, flagServeMaxResult, 0, "Largest encoded result in bytes; 0 is the default (32 MiB)")
	f.IntVar(&maxConcurrent, flagServeMaxConcurrent, 0, "Requests in flight at once; one more is refused with kind busy; 0 is the default (8)")
	f.IntVar(&cacheSize, flagServeCacheEntries, 0, "Results the LRU cache holds; 0 is the default (64), a negative value disables it")
	f.DurationVar(&requestTimeout, flagServeRequestTimeout, 0, "Deadline of a request that names none; 0 is the default (30s)")
	f.DurationVar(&maxTimeout, flagServeMaxTimeout, 0, "Longest deadline a request may ask for; 0 is the default (5m)")
	return cmd
}

// closeServeListeners closes every listener and joins the close errors.
func closeServeListeners(listeners []net.Listener) error {
	var errs []error
	for _, l := range listeners {
		if err := l.Close(); err != nil {
			errs = append(errs, oops.Wrapf(err, "close the listener on %s", l.Addr()))
		}
	}
	return errors.Join(errs...)
}

// openServeListeners binds the requested listeners; on a failure the ones
// already bound are closed.
func openServeListeners(socket, listen string, nonLoopback bool) (listeners []net.Listener, err error) {
	defer func() {
		if err != nil {
			for _, l := range listeners {
				_ = l.Close() //nolint:errcheck // already failing
			}
			listeners = nil
		}
	}()
	if socket != "" {
		l, lerr := serve.ListenUnix(socket)
		if lerr != nil {
			return listeners, lerr //nolint:wrapcheck // already contextual
		}
		listeners = append(listeners, l)
	}
	if listen != "" {
		l, lerr := serve.ListenTCP(listen, nonLoopback)
		if lerr != nil {
			return listeners, lerr //nolint:wrapcheck // already contextual
		}
		listeners = append(listeners, l)
	}
	if len(listeners) == 0 {
		return nil, errors.New("no listener")
	}
	return listeners, nil
}
