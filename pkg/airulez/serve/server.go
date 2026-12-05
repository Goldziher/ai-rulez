package serve

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/internal/ambient"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

// Defaults of the service bounds; each is a Config field.
const (
	DefaultMaxRequestBytes     = 4 << 20
	DefaultMaxResultBytes      = 32 << 20
	DefaultMaxConcurrent       = 8
	DefaultCacheEntries        = 64
	DefaultTimeout             = 30 * time.Second
	DefaultMaxTimeout          = 5 * time.Minute
	DefaultMaxInlineFiles      = 2000
	DefaultMaxBatchPaths       = 1000
	DefaultMaxFingerprintBytes = 256 << 20

	readBufferBytes = 64 << 10
	writeTimeout    = 30 * time.Second
)

// Config configures a Server. A zero field selects its default.
type Config struct {
	// Roots are the directories requests may name: a directory or repository
	// workspace must lie below one of them, after symlinks are resolved. With no
	// root only inline workspaces are accepted.
	Roots []string
	// Version is the ai-rulez version; it is part of every cache key.
	Version string
	// MaxRequestBytes bounds one request line.
	MaxRequestBytes int
	// MaxResultBytes bounds one encoded result.
	MaxResultBytes int
	// MaxConcurrent bounds the requests in flight across all connections; one
	// beyond it fails at once with kind busy rather than queueing.
	MaxConcurrent int
	// CacheEntries bounds the result cache; a negative value disables it.
	CacheEntries int
	// DefaultTimeout applies to a request that names none; MaxTimeout caps one that does.
	DefaultTimeout time.Duration
	MaxTimeout     time.Duration
	// MaxInlineFiles bounds the files of an inline workspace; MaxBatchPaths the
	// paths of one resolve_batch.
	MaxInlineFiles int
	MaxBatchPaths  int
	// MaxFingerprintBytes bounds the bytes read to fingerprint a directory.
	MaxFingerprintBytes int64
	// Limits are the scan bounds, as defaults and as ceilings a request can only lower.
	Limits content.Limits
	// Runner runs the git commands of git workspaces, after they were checked to
	// be one of the read-only subcommands the service uses; nil starts git.
	Runner airulez.Runner
	// Clock is the time source for uptime and write deadlines; nil is the wall clock.
	Clock ambient.Clock
	// Env is the environment git is given PATH from; nil is the process environment.
	Env ambient.Env
	// Logger receives operational messages; nil discards them.
	Logger *slog.Logger
}

// Server is the service: it answers requests on the connections it is given.
type Server struct {
	cfg     Config
	cache   *cache
	started time.Time
	sem     chan struct{}
	ops     map[string]operation
	log     *slog.Logger
	active  atomic.Int64
	conns   atomic.Int64
}

// operation answers one method: it returns the result to encode or an error.
type operation func(ctx context.Context, params json.RawMessage) (any, *Error)

// New checks cfg, applies the defaults and returns a Server.
func New(cfg Config) (*Server, error) {
	cfg = cfg.withDefaults()
	roots := make([]string, 0, len(cfg.Roots))
	for _, r := range cfg.Roots {
		abs, err := filepath.Abs(r)
		if err != nil {
			return nil, oops.With("root", r).Wrapf(err, "resolve the root")
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return nil, oops.With("root", r).Wrapf(err, "resolve the root")
		}
		roots = append(roots, resolved)
	}
	cfg.Roots = roots
	s := &Server{cfg: cfg, cache: newCache(cfg.CacheEntries), started: cfg.Clock.Now(), sem: make(chan struct{}, cfg.MaxConcurrent), log: cfg.Logger}
	s.ops = map[string]operation{
		MethodScan:         s.opScan,
		MethodResolve:      s.opResolve,
		MethodResolveBatch: s.opResolveBatch,
		MethodGraph:        s.opGraph,
		MethodLint:         s.opLint,
		MethodSARIF:        s.opSARIF,
		MethodHealth:       s.opHealth,
		MethodVersion:      s.opVersion,
	}
	return s, nil
}

func (c Config) withDefaults() Config {
	c.MaxRequestBytes = orDefault(c.MaxRequestBytes, DefaultMaxRequestBytes)
	c.MaxResultBytes = orDefault(c.MaxResultBytes, DefaultMaxResultBytes)
	c.MaxConcurrent = orDefault(c.MaxConcurrent, DefaultMaxConcurrent)
	c.CacheEntries = orDefault(c.CacheEntries, DefaultCacheEntries)
	c.MaxInlineFiles = orDefault(c.MaxInlineFiles, DefaultMaxInlineFiles)
	c.MaxBatchPaths = orDefault(c.MaxBatchPaths, DefaultMaxBatchPaths)
	c.MaxFingerprintBytes = orDefault(c.MaxFingerprintBytes, DefaultMaxFingerprintBytes)
	c.DefaultTimeout = orDefault(c.DefaultTimeout, DefaultTimeout)
	c.MaxTimeout = orDefault(c.MaxTimeout, DefaultMaxTimeout)
	c.DefaultTimeout = min(c.DefaultTimeout, c.MaxTimeout)
	c.Limits.MaxItems = orDefault(c.Limits.MaxItems, content.DefaultMaxItems)
	c.Limits.MaxFileBytes = orDefault(c.Limits.MaxFileBytes, content.DefaultMaxFileBytes)
	c.Limits.MaxDepth = orDefault(c.Limits.MaxDepth, content.DefaultMaxDepth)
	c.Limits.MaxEntries = orDefault(c.Limits.MaxEntries, content.DefaultMaxEntries)
	c.Limits.MaxImportDepth = orDefault(c.Limits.MaxImportDepth, content.DefaultMaxImportDepth)
	c.Limits.MaxImports = orDefault(c.Limits.MaxImports, content.DefaultMaxImports)
	if c.Logger == nil {
		c.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return c
}

func orDefault[T int | int64 | time.Duration](v, def T) T {
	if v == 0 {
		return def
	}
	return v
}

// limits is the scan bounds of a request: the service's, lowered by the
// request's own non-zero fields.
func (s *Server) limits(p LimitsParams) content.Limits {
	l := s.cfg.Limits
	lower := func(dst *int, v int) {
		if v > 0 {
			*dst = min(*dst, v)
		}
	}
	lower(&l.MaxItems, p.MaxItems)
	lower(&l.MaxDepth, p.MaxDepth)
	lower(&l.MaxEntries, p.MaxEntries)
	lower(&l.MaxImportDepth, p.MaxImportDepth)
	lower(&l.MaxImports, p.MaxImports)
	if p.MaxFileBytes > 0 {
		l.MaxFileBytes = min(l.MaxFileBytes, p.MaxFileBytes)
	}
	return l
}

// Serve accepts connections on the listeners until ctx ends, then closes them,
// cancels the requests in flight, waits for them and returns. A listener closed
// by Serve removes its socket file.
func (s *Server) Serve(ctx context.Context, listeners ...net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	for _, l := range listeners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.accept(ctx, l, &wg)
		}()
	}
	<-ctx.Done()
	for _, l := range listeners {
		_ = l.Close() //nolint:errcheck // shutting down
	}
	wg.Wait()
	return nil
}

func (s *Server) accept(ctx context.Context, l net.Listener, wg *sync.WaitGroup) {
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
				s.log.Error("accept failed", "error", err)
			}
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.serveConn(ctx, conn)
		}()
	}
}

// connection is one client: its writer and the requests it has in flight.
type connection struct {
	conn     net.Conn
	clock    ambient.Clock
	writeMu  sync.Mutex
	mu       sync.Mutex
	inflight map[string]context.CancelFunc
}

func (c *connection) write(resp *Response) error {
	data, err := json.Marshal(resp)
	if err != nil {
		return err //nolint:wrapcheck // the response is built by the service
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(c.clock.Now().Add(writeTimeout)) //nolint:errcheck // a failed deadline surfaces as the write error
	_, err = c.conn.Write(append(data, '\n'))
	return err //nolint:wrapcheck // the caller closes the connection
}

// serveConn reads the requests of one client until it disconnects or ctx ends.
// Every request runs on its own goroutine under a context that ends when the
// client goes away, so a disconnect cancels its work.
func (s *Server) serveConn(ctx context.Context, conn net.Conn) {
	s.conns.Add(1)
	defer s.conns.Add(-1)
	ctx, cancel := context.WithCancel(ctx)
	c := &connection{conn: conn, clock: s.cfg.Clock, inflight: map[string]context.CancelFunc{}}
	var wg sync.WaitGroup
	defer func() {
		cancel()
		_ = conn.Close() //nolint:errcheck // the client may be gone
		wg.Wait()
	}()
	go func() { // a service shutdown unblocks the read
		<-ctx.Done()
		_ = conn.Close() //nolint:errcheck // unblocks the reader
	}()
	r := bufio.NewReaderSize(conn, readBufferBytes)
	for {
		line, tooLong, err := readLine(r, s.cfg.MaxRequestBytes)
		if tooLong {
			if werr := c.write(errorResponse(nil, limitError(KindRequestTooLarge, "max_request_bytes", int64(s.cfg.MaxRequestBytes), "the request exceeds %d bytes", s.cfg.MaxRequestBytes))); werr != nil {
				return
			}
		} else if len(line) > 0 {
			s.handleLine(ctx, c, line, &wg)
		}
		if err != nil {
			return
		}
	}
}

// readLine reads one newline-terminated line of at most max bytes. A longer line
// is consumed to its end and reported as tooLong, so the next request can be read.
func readLine(r *bufio.Reader, maxBytes int) (line []byte, tooLong bool, err error) {
	for {
		chunk, rerr := r.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > maxBytes+1 {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if errors.Is(rerr, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimSpace(line), tooLong, rerr //nolint:wrapcheck // io.EOF is the end of the stream
	}
}

// handleLine parses one request and either answers it at once or starts it.
func (s *Server) handleLine(ctx context.Context, c *connection, line []byte, wg *sync.WaitGroup) {
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		_ = c.write(errorResponse(nil, newError(KindParse, "the request is not valid JSON: %v", err))) //nolint:errcheck // a dead client is noticed by the reader
		return
	}
	notification := len(req.ID) == 0
	id := req.ID
	if notification {
		id = nil
	}
	if req.JSONRPC != jsonRPCVersion || req.Method == "" {
		if !notification {
			_ = c.write(errorResponse(id, newError(KindInvalidRequest, `a request needs "jsonrpc": "2.0" and a method`))) //nolint:errcheck // see above
		}
		return
	}
	if req.Method == MethodCancel {
		s.cancel(c, req, notification)
		return
	}
	if !s.tryAcquire() {
		if !notification {
			_ = c.write(errorResponse(id, limitError(KindBusy, "max_concurrent", int64(s.cfg.MaxConcurrent), "%d requests are already running", s.cfg.MaxConcurrent))) //nolint:errcheck // see above
		}
		return
	}
	reqCtx, cancelReq := context.WithCancel(ctx)
	key := string(id)
	if !notification && !c.register(key, cancelReq) {
		cancelReq()
		s.release()
		_ = c.write(errorResponse(id, newError(KindInvalidRequest, "a request with id %s is already running", key))) //nolint:errcheck // see above
		return
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer s.release()
		defer cancelReq()
		if !notification {
			defer c.unregister(key)
		}
		resp := s.execute(reqCtx, req)
		if !notification {
			_ = c.write(resp) //nolint:errcheck // a dead client is noticed by the reader
		}
	}()
}

func (c *connection) register(key string, cancel context.CancelFunc) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, dup := c.inflight[key]; dup {
		return false
	}
	c.inflight[key] = cancel
	return true
}

func (c *connection) unregister(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.inflight, key)
}

// cancel cancels the in-flight request of this connection the message names.
func (s *Server) cancel(c *connection, req Request, notification bool) {
	var p CancelParams
	err := decodeParams(req.Params, &p)
	c.mu.Lock()
	cancel, found := c.inflight[string(p.ID)]
	c.mu.Unlock()
	if err == nil && found {
		cancel()
	}
	if notification {
		return
	}
	if err != nil {
		_ = c.write(errorResponse(req.ID, err)) //nolint:errcheck // a dead client is noticed by the reader
		return
	}
	body, _ := json.Marshal(map[string]bool{"canceled": found})               //nolint:errcheck // a map of a bool
	_ = c.write(&Response{JSONRPC: jsonRPCVersion, ID: req.ID, Result: body}) //nolint:errcheck // see above
}

func (s *Server) tryAcquire() bool {
	select {
	case s.sem <- struct{}{}:
		s.active.Add(1)
		return true
	default:
		return false
	}
}

func (s *Server) release() {
	s.active.Add(-1)
	<-s.sem
}

// execute runs one request under its deadline and turns every outcome, a panic
// included, into a response.
func (s *Server) execute(ctx context.Context, req Request) (resp *Response) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("request panicked", "method", req.Method, "panic", r, "stack", string(debug.Stack()))
			resp = errorResponse(req.ID, newError(KindInternal, "the request failed inside the service"))
		}
	}()
	op, ok := s.ops[req.Method]
	if !ok {
		return errorResponse(req.ID, newError(KindMethodNotFound, "unknown method %q", req.Method))
	}
	var timeout struct {
		TimeoutMS int64 `json:"timeout_ms"`
	}
	_ = json.Unmarshal(req.Params, &timeout) //nolint:errcheck // the operation reports malformed params
	ctx, cancel := context.WithTimeout(ctx, s.timeout(timeout.TimeoutMS))
	defer cancel()
	result, oerr := op(ctx, req.Params)
	if oerr == nil && ctx.Err() != nil {
		oerr = contextError(ctx.Err())
	}
	if oerr != nil {
		return errorResponse(req.ID, oerr)
	}
	body, err := json.Marshal(result)
	if err != nil {
		s.log.Error("encode a result", "method", req.Method, "error", err)
		return errorResponse(req.ID, newError(KindInternal, "the result could not be encoded"))
	}
	if len(body) > s.cfg.MaxResultBytes {
		return errorResponse(req.ID, limitError(KindResultTooLarge, "max_result_bytes", int64(s.cfg.MaxResultBytes), "the result is %d bytes; narrow the request", len(body)))
	}
	return &Response{JSONRPC: jsonRPCVersion, ID: req.ID, Result: body}
}

// timeout is the deadline of a request that asked for ms milliseconds.
func (s *Server) timeout(ms int64) time.Duration {
	if ms <= 0 {
		return s.cfg.DefaultTimeout
	}
	return min(time.Duration(ms)*time.Millisecond, s.cfg.MaxTimeout)
}

func errorResponse(id json.RawMessage, e *Error) *Response {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &Response{JSONRPC: jsonRPCVersion, ID: id, Error: e}
}

// contextError is the error of a request whose context ended.
func contextError(err error) *Error {
	if errors.Is(err, context.DeadlineExceeded) {
		return newError(KindTimeout, "the request exceeded its deadline")
	}
	return newError(KindCanceled, "the request was canceled")
}

// decodeParams decodes params strictly into dst: an unknown member is an error.
func decodeParams(params json.RawMessage, dst any) *Error {
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return newError(KindInvalidParams, "invalid params: %v", err)
	}
	return nil
}
