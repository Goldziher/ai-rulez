package serve

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/internal/testutil"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

var agentsFiles = map[string]string{
	"AGENTS.md":                    "# Agents\nUse the repo conventions.\n",
	".claude/rules/go.md":          "---\ndescription: go rules\npaths:\n  - \"**/*.go\"\n---\nFormat with gofmt.\n",
	"services/api/AGENTS.md":       "# API\nKeep handlers thin.\n",
	"services/api/handler.go":      "package api\n",
	".claude/skills/ship/SKILL.md": "---\nname: ship\ndescription: Ship a release. Use when cutting a release of the service.\n---\n# Ship\n",
}

func TestVersionAndHealth(t *testing.T) {
	_, sock := startServer(t, Config{Version: "9.9.9"})
	c := dial(t, sock)

	var v VersionResult
	c.ok(MethodVersion, nil, &v)
	assert.Equal(t, VersionResult{Version: "9.9.9", Protocol: ProtocolVersion}, v)

	var h HealthResult
	c.ok(MethodHealth, nil, &h)
	assert.Equal(t, "ok", h.Status)
	assert.Equal(t, DefaultMaxConcurrent, h.Limits.MaxConcurrent)
	assert.Equal(t, DefaultCacheEntries, h.Cache.Max)
}

func TestScanInlineIsCachedByContent(t *testing.T) {
	_, sock := startServer(t, Config{Version: "1"})
	c := dial(t, sock)

	var first, second, changed ScanResult
	c.ok(MethodScan, inline(agentsFiles), &first)
	c.ok(MethodScan, inline(agentsFiles), &second)
	edited := map[string]string{}
	for k, v := range agentsFiles {
		edited[k] = v
	}
	edited["AGENTS.md"] += "More.\n"
	c.ok(MethodScan, inline(edited), &changed)

	assert.False(t, first.Cached)
	assert.NotEmpty(t, first.Scan.Items)
	assert.True(t, second.Cached, "the same content is served from the cache")
	assert.Equal(t, first.Fingerprint, second.Fingerprint)
	assert.False(t, changed.Cached, "changed content is scanned again")
	assert.NotEqual(t, first.Fingerprint, changed.Fingerprint)
}

func TestScanCacheKeyHoldsTheOptions(t *testing.T) {
	_, sock := startServer(t, Config{})
	c := dial(t, sock)
	params := inline(agentsFiles)
	var a, b ScanResult
	c.ok(MethodScan, params, &a)
	params["limits"] = map[string]any{"max_items": 1}
	c.ok(MethodScan, params, &b)

	assert.False(t, b.Cached, "different limits are a different result")
	assert.True(t, b.Scan.Truncated)
	assert.Len(t, b.Scan.Items, 1)
}

func TestScanTwoGitRevisionsHitsTheCacheForUnchangedContent(t *testing.T) {
	root := shortTempDir(t)
	repo := newGitRepo(t, root)
	rev1 := repo.commit(agentsFiles)
	rev2 := repo.commit(map[string]string{"services/api/handler.go": "package api\n\nfunc H() {}\n"})
	rev3 := repo.commit(map[string]string{"AGENTS.md": "# Agents\nChanged conventions.\n"})
	_, sock := startServer(t, Config{Roots: []string{root}})
	c := dial(t, sock)

	var r1, r2, r3, again ScanResult
	c.ok(MethodScan, gitWS(repo.dir, rev1), &r1)
	c.ok(MethodScan, gitWS(repo.dir, rev2), &r2)
	c.ok(MethodScan, gitWS(repo.dir, rev3), &r3)
	c.ok(MethodScan, gitWS(repo.dir, rev1), &again)

	assert.False(t, r1.Cached)
	assert.NotEmpty(t, r1.Scan.Items)
	assert.NotEqual(t, r1.Fingerprint, r2.Fingerprint, "the trees differ")
	assert.True(t, r2.Cached, "only a source file changed: the second revision comes from the cache")
	assert.Equal(t, r1.Scan, r2.Scan)
	assert.False(t, r3.Cached, "an instruction file changed")
	assert.NotEqual(t, r1.Scan, r3.Scan)
	assert.True(t, again.Cached)

	var h HealthResult
	c.ok(MethodHealth, nil, &h)
	assert.Positive(t, h.Cache.Hits)
}

func TestGitRevisionBySymbolicNameAndOptionInjection(t *testing.T) {
	root := shortTempDir(t)
	repo := newGitRepo(t, root)
	repo.commit(agentsFiles)
	_, sock := startServer(t, Config{Roots: []string{root}})
	c := dial(t, sock)

	var res ScanResult
	c.ok(MethodScan, gitWS(repo.dir, "HEAD"), &res)
	assert.NotEmpty(t, res.Scan.Items)

	assert.Equal(t, KindInvalidParams, c.fail(MethodScan, gitWS(repo.dir, "--output=/tmp/x")).Data.Kind)
	assert.Equal(t, KindWorkspaceInvalid, c.fail(MethodScan, gitWS(repo.dir, "no-such-ref")).Data.Kind)
	requireServing(t, c)
}

func TestResolveBatchAndGraph(t *testing.T) {
	_, sock := startServer(t, Config{})
	c := dial(t, sock)

	single := inline(agentsFiles)
	single["path"] = "services/api/handler.go"
	var one ResolveResult
	c.ok(MethodResolve, single, &one)
	require.NotNil(t, one.Context)
	assert.NotEmpty(t, one.Context.Entries)

	batch := inline(agentsFiles)
	batch["paths"] = []string{"services/api/handler.go", "README.md"}
	var many ResolveBatchResult
	c.ok(MethodResolveBatch, batch, &many)
	require.Len(t, many.Contexts, 2)
	assert.True(t, many.Cached, "the scan of the first call is reused")
	assert.Equal(t, one.Context.Entries, many.Contexts[0].Entries)

	var g GraphResult
	c.ok(MethodGraph, inline(agentsFiles), &g)
	assert.NotEmpty(t, g.Graph.Nodes)

	bad := inline(agentsFiles)
	bad["path"] = "../escape"
	assert.Equal(t, KindInvalidParams, c.fail(MethodResolve, bad).Data.Kind)
}

func TestLintDocumentAndSARIF(t *testing.T) {
	_, sock := startServer(t, Config{})
	c := dial(t, sock)
	params := map[string]any{"document": map[string]any{
		"kind": "rule", "path": ".ai-rulez/rules/x.md", "content": "---\ndescription: x\n---\nexport KEY=AKIAIOSFODNN7EXAMPLE\n",
	}}

	var lint, again LintResult
	c.ok(MethodLint, params, &lint)
	c.ok(MethodLint, params, &again)
	var report struct {
		Findings []struct {
			Rule string `json:"rule"`
		} `json:"findings"`
	}
	require.NoError(t, json.Unmarshal(lint.Report, &report), string(lint.Report))
	assert.NotEmpty(t, report.Findings)
	assert.False(t, lint.Cached)
	assert.True(t, again.Cached)

	var sarif SARIFResult
	c.ok(MethodSARIF, params, &sarif)
	var log struct {
		Version string `json:"version"`
	}
	require.NoError(t, json.Unmarshal(sarif.SARIF, &log))
	assert.Equal(t, "2.1.0", log.Version)
	assert.True(t, sarif.Cached, "sarif shares the cached report")

	assert.Equal(t, KindInvalidParams, c.fail(MethodLint, map[string]any{"document": map[string]any{"kind": "rule", "path": "x.md", "content": "x"}, "options": map[string]any{"profile": "nope"}}).Data.Kind)
}

func TestLintDirectory(t *testing.T) {
	root := shortTempDir(t)
	proj := filepath.Join(root, "proj")
	writeTree(t, proj, map[string]string{
		".ai-rulez/config.toml":   "version = \"5.0\"\nname = \"svc\"\npresets = [\"claude\"]\n",
		".ai-rulez/rules/leak.md": "---\ndescription: leak\n---\nexport KEY=AKIAIOSFODNN7EXAMPLE\n",
	})
	_, sock := startServer(t, Config{Roots: []string{root}})
	c := dial(t, sock)

	var lint LintResult
	c.ok(MethodLint, dirWS(proj), &lint)
	assert.Contains(t, string(lint.Report), "AR001")

	assert.Equal(t, KindUnsupported, c.fail(MethodLint, inline(agentsFiles)).Data.Kind)
}

func TestDirectoryWorkspaceIsRestrictedToRoots(t *testing.T) {
	root := shortTempDir(t)
	outside := shortTempDir(t)
	writeTree(t, filepath.Join(root, "ok"), agentsFiles)
	writeTree(t, outside, map[string]string{"AGENTS.md": "secret\n"})
	testutil.SymlinkOrSkip(t, outside, filepath.Join(root, "link"))
	_, sock := startServer(t, Config{Roots: []string{root}})
	c := dial(t, sock)

	var res ScanResult
	c.ok(MethodScan, dirWS(filepath.Join(root, "ok")), &res)
	assert.NotEmpty(t, res.Scan.Items)

	for name, dir := range map[string]string{
		"outside":        outside,
		"dotdot":         filepath.Join(root, "ok", "..", "..", filepath.Base(outside)),
		"symlink escape": filepath.Join(root, "link"),
		"filesystem top": filepath.VolumeName(root) + string(filepath.Separator),
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, KindWorkspaceDenied, c.fail(MethodScan, dirWS(dir)).Data.Kind)
		})
	}
	assert.Equal(t, KindInvalidParams, c.fail(MethodScan, dirWS("relative/dir")).Data.Kind)
	assert.Equal(t, KindWorkspaceInvalid, c.fail(MethodScan, dirWS(filepath.Join(root, "missing"))).Data.Kind)
	requireServing(t, c)
}

func TestNoRootsMeansInlineOnly(t *testing.T) {
	_, sock := startServer(t, Config{})
	c := dial(t, sock)
	assert.Equal(t, KindWorkspaceDenied, c.fail(MethodScan, dirWS(os.TempDir())).Data.Kind)
	assert.Equal(t, KindWorkspaceDenied, c.fail(MethodScan, gitWS(os.TempDir(), "HEAD")).Data.Kind)
}

func TestWorkspaceMustNameExactlyOneSource(t *testing.T) {
	_, sock := startServer(t, Config{})
	c := dial(t, sock)
	assert.Equal(t, KindInvalidParams, c.fail(MethodScan, map[string]any{}).Data.Kind)
	both := map[string]any{"workspace": map[string]any{"dir": "/x", "files": map[string]string{"a.md": "x"}}}
	assert.Equal(t, KindInvalidParams, c.fail(MethodScan, both).Data.Kind)
}

func TestHostileTreesYieldBoundedErrorsAndTheServerKeepsServing(t *testing.T) {
	root := shortTempDir(t)
	outside := shortTempDir(t)
	writeTree(t, outside, map[string]string{"secret.md": "TOP SECRET\n"})

	big := filepath.Join(root, "big")
	writeTree(t, big, map[string]string{"AGENTS.md": "# Agents\n" + strings.Repeat("x", 3<<20)})

	deep := filepath.Join(root, "deep")
	deepPath := deep
	for range 80 {
		deepPath = filepath.Join(deepPath, "d")
	}
	writeTree(t, deepPath, map[string]string{"AGENTS.md": "deep\n"})

	cycle := filepath.Join(root, "cycle")
	writeTree(t, cycle, map[string]string{"AGENTS.md": "@a.md\n", "a.md": "@b.md\n", "b.md": "@a.md\n"})

	escape := filepath.Join(root, "escape")
	writeTree(t, escape, map[string]string{"AGENTS.md": "@../../outside.md\n"})
	testutil.SymlinkOrSkip(t, filepath.Join(outside, "secret.md"), filepath.Join(escape, "CLAUDE.md"))

	wide := filepath.Join(root, "wide")
	for i := range 50 {
		writeTree(t, wide, map[string]string{filepath.Join("pkg", string(rune('a'+i%26)), strings.Repeat("n", i+1), "AGENTS.md"): "x\n"})
	}

	_, sock := startServer(t, Config{Roots: []string{root}, Limits: content.Limits{MaxEntries: 40}})
	c := dial(t, sock)

	t.Run("oversized file is truncated and reported", func(t *testing.T) {
		var res ScanResult
		c.ok(MethodScan, dirWS(big), &res)
		assert.True(t, res.Scan.Truncated)
		require.NotEmpty(t, res.Scan.Limits)
		assert.Equal(t, content.LimitFileBytes, res.Scan.Limits[0].Limit)
		for _, it := range res.Scan.Items {
			assert.LessOrEqual(t, len(it.Body), content.DefaultMaxFileBytes)
		}
	})
	t.Run("deep tree is refused with the limit that was hit", func(t *testing.T) {
		e := c.fail(MethodScan, dirWS(deep))
		assert.Equal(t, KindLimitExceeded, e.Data.Kind)
		assert.Equal(t, "max_depth", e.Data.Limit)
	})
	t.Run("import cycle terminates and is reported", func(t *testing.T) {
		var res ScanResult
		c.ok(MethodScan, dirWS(cycle), &res)
		assert.Contains(t, string(mustJSON(t, res.Scan.Items)), "cycle")
	})
	t.Run("symlink out of the root is not read", func(t *testing.T) {
		var res ScanResult
		c.ok(MethodScan, dirWS(escape), &res)
		assert.NotContains(t, string(mustJSON(t, res.Scan)), "TOP SECRET")
		assert.Contains(t, string(mustJSON(t, res.Scan)), string(content.ProblemSymlinkOutside))
	})
	t.Run("too many entries is a limit error", func(t *testing.T) {
		e := c.fail(MethodScan, dirWS(wide))
		assert.Equal(t, KindLimitExceeded, e.Data.Kind)
		assert.Equal(t, "max_entries", e.Data.Limit)
	})
	requireServing(t, c)
}

func TestRequestLimitsAndMalformedInput(t *testing.T) {
	_, sock := startServer(t, Config{MaxRequestBytes: 2048, MaxInlineFiles: 3})
	c := dial(t, sock)

	t.Run("malformed JSON", func(t *testing.T) {
		c.raw([]byte(`{"jsonrpc":"2.0","id":1,"method":`))
		resp := c.recv()
		require.NotNil(t, resp.Error)
		assert.Equal(t, KindParse, resp.Error.Data.Kind)
		assert.JSONEq(t, "null", string(resp.ID))
	})
	t.Run("not a request", func(t *testing.T) {
		c.raw([]byte(`{"id":7,"method":"scan"}`))
		resp := c.recv()
		require.NotNil(t, resp.Error)
		assert.Equal(t, KindInvalidRequest, resp.Error.Data.Kind)
		assert.JSONEq(t, "7", string(resp.ID))
	})
	t.Run("a huge request is refused and the stream recovers", func(t *testing.T) {
		huge := inline(map[string]string{"AGENTS.md": strings.Repeat("a", 3<<20)})
		id := c.send(MethodScan, huge)
		resp := c.recv()
		require.NotNil(t, resp.Error)
		assert.Equal(t, KindRequestTooLarge, resp.Error.Data.Kind)
		assert.Equal(t, "max_request_bytes", resp.Error.Data.Limit)
		assert.EqualValues(t, 2048, resp.Error.Data.Max)
		assert.NotZero(t, id)
		requireServing(t, c)
	})
	t.Run("unknown method and unknown member", func(t *testing.T) {
		assert.Equal(t, KindMethodNotFound, c.fail("nope", nil).Data.Kind)
		assert.Equal(t, KindInvalidParams, c.fail(MethodScan, map[string]any{"workspace": map[string]any{"files": map[string]string{}}, "bogus": 1}).Data.Kind)
	})
	t.Run("too many inline files", func(t *testing.T) {
		files := map[string]string{"a.md": "a", "b.md": "b", "c.md": "c", "d.md": "d"}
		e := c.fail(MethodScan, inline(files))
		assert.Equal(t, KindLimitExceeded, e.Data.Kind)
		assert.Equal(t, "max_inline_files", e.Data.Limit)
	})
	t.Run("unclean inline path", func(t *testing.T) {
		assert.Equal(t, KindInvalidParams, c.fail(MethodScan, inline(map[string]string{"../x.md": "a"})).Data.Kind)
		assert.Equal(t, KindInvalidParams, c.fail(MethodScan, inline(map[string]string{"/abs.md": "a"})).Data.Kind)
	})
	requireServing(t, c)
}

func TestAResultOverTheCapIsAnErrorResult(t *testing.T) {
	_, sock := startServer(t, Config{MaxResultBytes: 700})
	c := dial(t, sock)

	e := c.fail(MethodScan, inline(agentsFiles))

	assert.Equal(t, KindResultTooLarge, e.Data.Kind)
	assert.Equal(t, "max_result_bytes", e.Data.Limit)
	assert.EqualValues(t, 700, e.Data.Max)
	requireServing(t, c)
}

func TestCancelStopsTheWork(t *testing.T) {
	root := shortTempDir(t)
	runner := newBlockingRunner()
	_, sock := startServer(t, Config{Roots: []string{root}, Runner: runner})
	repo := newGitRepo(t, root)
	repo.commit(agentsFiles)
	c := dial(t, sock)

	id := c.send(MethodScan, gitWS(repo.dir, "HEAD"))
	runner.waitStarted(t)
	c.send(MethodCancel, map[string]any{"id": id})

	first, second := c.recv(), c.recv()
	var canceled, ack Response
	if first.Error != nil {
		canceled, ack = first, second
	} else {
		canceled, ack = second, first
	}
	require.NotNil(t, canceled.Error)
	assert.Equal(t, KindCanceled, canceled.Error.Data.Kind)
	assert.JSONEq(t, `{"canceled":true}`, string(ack.Result))
	assert.ErrorIs(t, runner.waitEnded(t), context.Canceled)
	requireServing(t, c)
}

func TestDisconnectStopsTheWork(t *testing.T) {
	root := shortTempDir(t)
	runner := newBlockingRunner()
	_, sock := startServer(t, Config{Roots: []string{root}, Runner: runner})
	repo := newGitRepo(t, root)
	repo.commit(agentsFiles)
	c := dial(t, sock)

	c.send(MethodScan, gitWS(repo.dir, "HEAD"))
	runner.waitStarted(t)
	require.NoError(t, c.conn.Close())

	assert.ErrorIs(t, runner.waitEnded(t), context.Canceled)
}

func TestDeadlineEndsARequest(t *testing.T) {
	root := shortTempDir(t)
	runner := newBlockingRunner()
	_, sock := startServer(t, Config{Roots: []string{root}, Runner: runner, MaxTimeout: 5 * time.Second})
	repo := newGitRepo(t, root)
	repo.commit(agentsFiles)
	c := dial(t, sock)

	params := gitWS(repo.dir, "HEAD")
	params["timeout_ms"] = 100
	e := c.fail(MethodScan, params)

	assert.Equal(t, KindTimeout, e.Data.Kind)
	assert.ErrorIs(t, runner.waitEnded(t), context.DeadlineExceeded)
}

func TestConcurrencyLimitRefusesTheExtraRequest(t *testing.T) {
	root := shortTempDir(t)
	runner := newBlockingRunner()
	srv, sock := startServer(t, Config{Roots: []string{root}, Runner: runner, MaxConcurrent: 1})
	repo := newGitRepo(t, root)
	repo.commit(agentsFiles)
	c := dial(t, sock)

	blocked := c.send(MethodScan, gitWS(repo.dir, "HEAD"))
	runner.waitStarted(t)

	e := c.fail(MethodVersion, nil)
	assert.Equal(t, KindBusy, e.Data.Kind)
	assert.Equal(t, "max_concurrent", e.Data.Limit)

	c.send(MethodCancel, map[string]any{"id": blocked})
	c.recv()
	c.recv()
	// The slot is freed after the response is written, so the client can read it first.
	require.Eventually(t, func() bool { return len(srv.sem) == 0 }, testTimeout, time.Millisecond)
	requireServing(t, c)
}

func TestARequestIDCannotBeReusedWhileRunning(t *testing.T) {
	root := shortTempDir(t)
	runner := newBlockingRunner()
	_, sock := startServer(t, Config{Roots: []string{root}, Runner: runner})
	repo := newGitRepo(t, root)
	repo.commit(agentsFiles)
	c := dial(t, sock)

	id := c.send(MethodScan, gitWS(repo.dir, "HEAD"))
	runner.waitStarted(t)
	body := mustJSON(t, map[string]any{"jsonrpc": "2.0", "id": id, "method": MethodVersion})
	c.raw(body)
	resp := c.recv()
	require.NotNil(t, resp.Error)
	assert.Equal(t, KindInvalidRequest, resp.Error.Data.Kind)
}

func TestAPanicIsAnErrorResultForThatRequestOnly(t *testing.T) {
	srv, sock := startServer(t, Config{})
	srv.ops["boom"] = func(context.Context, json.RawMessage) (any, *Error) { panic("kaboom") }
	c := dial(t, sock)

	e := c.fail("boom", nil)

	assert.Equal(t, KindInternal, e.Data.Kind)
	assert.NotContains(t, e.Message, "kaboom", "the panic text stays in the log")
	requireServing(t, c)
}

func TestRequestsRunConcurrentlyOnOneConnection(t *testing.T) {
	_, sock := startServer(t, Config{})
	c := dial(t, sock)
	ids := map[int64]bool{}
	for range 5 {
		ids[c.send(MethodScan, inline(agentsFiles))] = true
	}
	for range 5 {
		resp := c.recv()
		require.Nil(t, resp.Error)
		var id int64
		require.NoError(t, json.Unmarshal(resp.ID, &id))
		assert.True(t, ids[id])
		delete(ids, id)
	}
	assert.Empty(t, ids)
}

func TestShutdownRemovesTheSocket(t *testing.T) {
	srv, err := New(Config{})
	require.NoError(t, err)
	sock := filepath.Join(shortTempDir(t), "s.sock")
	l, err := ListenUnix(sock)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, l) }()
	c := dial(t, sock)
	requireServing(t, c)
	info, err := os.Stat(sock)
	require.NoError(t, err)
	if runtime.GOOS != "windows" { // Windows reports no owner-only mode bits
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}

	cancel()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(testTimeout):
		t.Fatal("the server did not stop")
	}
	_, err = os.Lstat(sock)
	assert.True(t, os.IsNotExist(err), "the socket file is removed")
}

func TestListenUnixReplacesAStaleSocketAndRefusesOthers(t *testing.T) {
	dir := shortTempDir(t)
	sock := filepath.Join(dir, "s.sock")

	stale, err := net.Listen("unix", sock)
	require.NoError(t, err)
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	require.NoError(t, stale.Close())
	_, err = os.Lstat(sock)
	require.NoError(t, err, "the dead socket file is left behind")

	l, err := ListenUnix(sock)
	require.NoError(t, err)

	_, err = ListenUnix(sock)
	require.Error(t, err, "a live socket is refused")
	assert.Contains(t, err.Error(), "another service")
	require.NoError(t, l.Close())

	file := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))
	_, err = ListenUnix(file)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a socket")
	content, readErr := os.ReadFile(file)
	require.NoError(t, readErr)
	assert.Equal(t, "x", string(content), "the file is untouched")
}

func TestListenTCPIsLoopbackOnlyUnlessAllowed(t *testing.T) {
	for _, addr := range []string{":0", "0.0.0.0:0", "[::]:0", "192.0.2.1:0", "example.com:80"} {
		_, err := ListenTCP(addr, false)
		require.Error(t, err, addr)
		assert.Contains(t, err.Error(), "loopback", addr)
	}
	for _, addr := range []string{"127.0.0.1:0", "localhost:0", "[::1]:0"} {
		l, err := ListenTCP(addr, false)
		if err != nil && strings.Contains(addr, "::1") {
			continue // no IPv6 loopback on this host
		}
		require.NoError(t, err, addr)
		require.NoError(t, l.Close())
	}
	l, err := ListenTCP("0.0.0.0:0", true)
	require.NoError(t, err)
	require.NoError(t, l.Close())
}

func TestScanOverTCP(t *testing.T) {
	srv, err := New(Config{})
	require.NoError(t, err)
	l, err := ListenTCP("127.0.0.1:0", false)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Serve(ctx, l) }()
	t.Cleanup(func() { cancel(); <-done })
	conn, err := net.Dial("tcp", l.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	c := &client{t: t, conn: conn}
	c.r = newReader(conn)
	var res ScanResult
	c.ok(MethodScan, inline(agentsFiles), &res)
	assert.NotEmpty(t, res.Scan.Items)
}

func TestGitRunnerAllowsOnlyReadOnlySubcommands(t *testing.T) {
	tests := []struct {
		argv []string
		ok   bool
	}{
		{[]string{"git", "rev-parse", "HEAD"}, true},
		{[]string{"git", "-C", "/r", "ls-tree", "-r", "HEAD"}, true},
		{[]string{"git", "-C", "/r", "cat-file", "--batch"}, true},
		{[]string{"git", "-C", "/r", "config", "core.fsmonitor", "x"}, false},
		{[]string{"git", "-C", "/r", "fetch"}, false},
		{[]string{"git", "-c", "core.pager=sh", "rev-parse", "HEAD"}, false},
		{[]string{"git"}, false},
		{[]string{"sh", "-c", "id"}, false},
		{[]string{"/usr/bin/git", "rev-parse"}, false},
		{nil, false},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.ok, checkGitArgv(tt.argv) == nil, "%v", tt.argv)
	}
}

func TestCacheEvictsTheLeastRecentlyUsed(t *testing.T) {
	c := newCache(2)
	c.put("a", 1)
	c.put("b", 2)
	_, _ = c.get("a")
	c.put("c", 3)

	_, hasB := c.get("b")
	_, hasA := c.get("a")
	_, hasC := c.get("c")
	assert.False(t, hasB)
	assert.True(t, hasA)
	assert.True(t, hasC)
	assert.Equal(t, 2, c.stats().Entries)

	off := newCache(0)
	off.put("x", 1)
	_, ok := off.get("x")
	assert.False(t, ok, "a zero bound disables the cache")
}

func TestCacheBoundHoldsUnderServerLoad(t *testing.T) {
	srv, sock := startServer(t, Config{CacheEntries: 3})
	c := dial(t, sock)
	for i := range 10 {
		var res ScanResult
		c.ok(MethodScan, inline(map[string]string{"AGENTS.md": strings.Repeat("v", i+1)}), &res)
	}
	assert.Equal(t, 3, srv.cache.stats().Entries)
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(text), 0o644))
	}
}
