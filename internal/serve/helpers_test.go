package serve

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
)

const testTimeout = 10 * time.Second

// shortTempDir is a temp directory with a path short enough for a Unix socket.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "arsrv")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	resolved, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	return resolved
}

// startServer runs a Server on a temp socket until the test ends.
func startServer(t *testing.T, cfg Config) (*Server, string) {
	t.Helper()
	srv, err := New(cfg)
	require.NoError(t, err)
	sock := filepath.Join(shortTempDir(t), "s.sock")
	l, err := ListenUnix(sock)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ctx, l)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return srv, sock
}

// client is a line-oriented JSON-RPC client over one connection.
type client struct {
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
	next atomic.Int64
}

func dial(t *testing.T, sock string) *client {
	t.Helper()
	conn, err := net.Dial("unix", sock)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return &client{t: t, conn: conn, r: bufio.NewReader(conn)}
}

// send writes one request and returns its id.
func (c *client) send(method string, params any) int64 {
	c.t.Helper()
	id := c.next.Add(1)
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	require.NoError(c.t, err)
	c.raw(body)
	return id
}

func (c *client) raw(line []byte) {
	c.t.Helper()
	_, err := c.conn.Write(append(line, '\n'))
	require.NoError(c.t, err)
}

// recv reads one response.
func (c *client) recv() Response {
	c.t.Helper()
	require.NoError(c.t, c.conn.SetReadDeadline(time.Now().Add(testTimeout)))
	line, err := c.r.ReadBytes('\n')
	require.NoError(c.t, err)
	var resp Response
	require.NoError(c.t, json.Unmarshal(line, &resp), string(line))
	return resp
}

// call sends a request and returns its response.
func (c *client) call(method string, params any) Response {
	c.t.Helper()
	id := c.send(method, params)
	resp := c.recv()
	require.JSONEq(c.t, `{"id":`+string(mustJSON(c.t, id))+`}`, `{"id":`+string(resp.ID)+`}`)
	return resp
}

// ok calls and decodes a successful result into dst.
func (c *client) ok(method string, params, dst any) {
	c.t.Helper()
	resp := c.call(method, params)
	require.Nil(c.t, resp.Error, "%v", resp.Error)
	require.NoError(c.t, json.Unmarshal(resp.Result, dst))
}

// fail calls and returns the structured error, which must be set.
func (c *client) fail(method string, params any) *Error {
	c.t.Helper()
	resp := c.call(method, params)
	require.NotNil(c.t, resp.Error, "expected an error, got %s", resp.Result)
	return resp.Error
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

// requireServing proves the server still answers.
func requireServing(t *testing.T, c *client) {
	t.Helper()
	var h HealthResult
	c.ok(MethodHealth, nil, &h)
	require.Equal(t, "ok", h.Status)
}

// gitRepo is a temp git repository.
type gitRepo struct {
	t   *testing.T
	dir string
}

func newGitRepo(t *testing.T, parent string) *gitRepo {
	t.Helper()
	dir := filepath.Join(parent, "repo")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	r := &gitRepo{t: t, dir: dir}
	r.git("init", "-q")
	return r
}

func (r *gitRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	require.NoError(r.t, err, string(out))
	return string(out)
}

// commit writes files and commits them, returning the commit id.
func (r *gitRepo) commit(files map[string]string) string {
	r.t.Helper()
	for name, text := range files {
		p := filepath.Join(r.dir, filepath.FromSlash(name))
		require.NoError(r.t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(r.t, os.WriteFile(p, []byte(text), 0o644))
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "c")
	return trimNL(r.git("rev-parse", "HEAD"))
}

func trimNL(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

// blockingRunner is a git Runner that never finishes until its context ends.
type blockingRunner struct {
	started chan struct{}
	ended   chan error
}

func newBlockingRunner() *blockingRunner {
	return &blockingRunner{started: make(chan struct{}, 8), ended: make(chan error, 8)}
}

func (b *blockingRunner) Run(ctx context.Context, _ airulez.Spec) airulez.Result {
	b.started <- struct{}{}
	<-ctx.Done()
	b.ended <- ctx.Err()
	return airulez.Result{Status: airulez.StatusError, ExitCode: -1, Err: ctx.Err()}
}

func (b *blockingRunner) waitStarted(t *testing.T) {
	t.Helper()
	select {
	case <-b.started:
	case <-time.After(testTimeout):
		t.Fatal("the request never reached git")
	}
}

func (b *blockingRunner) waitEnded(t *testing.T) error {
	t.Helper()
	select {
	case err := <-b.ended:
		return err
	case <-time.After(testTimeout):
		t.Fatal("the work did not stop")
		return nil
	}
}

func inline(files map[string]string) map[string]any {
	return map[string]any{"workspace": map[string]any{"files": files}}
}

func gitWS(repo, rev string) map[string]any {
	return map[string]any{"workspace": map[string]any{"git": map[string]any{"repo": repo, "rev": rev}}}
}

func dirWS(dir string) map[string]any {
	return map[string]any{"workspace": map[string]any{"dir": dir}}
}

func newReader(conn net.Conn) *bufio.Reader { return bufio.NewReader(conn) }
