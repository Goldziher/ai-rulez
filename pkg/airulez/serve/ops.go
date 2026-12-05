package serve

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/graph"
)

// ScanResult is the result of scan.
type ScanResult struct {
	// Fingerprint identifies the content that was scanned.
	Fingerprint string `json:"fingerprint"`
	// Cached is true when the result came from the cache.
	Cached bool            `json:"cached"`
	Scan   *content.Result `json:"scan"`
}

// ResolveResult is the result of resolve.
type ResolveResult struct {
	Fingerprint string           `json:"fingerprint"`
	Cached      bool             `json:"cached"`
	Context     *content.Context `json:"context"`
}

// ResolveBatchResult is the result of resolve_batch: one context per path, in order.
type ResolveBatchResult struct {
	Fingerprint string             `json:"fingerprint"`
	Cached      bool               `json:"cached"`
	Contexts    []*content.Context `json:"contexts"`
}

// GraphResult is the result of graph.
type GraphResult struct {
	Fingerprint string       `json:"fingerprint"`
	Cached      bool         `json:"cached"`
	Graph       *graph.Graph `json:"graph"`
}

// LintResult is the result of lint: the report as `validate --format json` writes it.
type LintResult struct {
	Cached bool            `json:"cached"`
	Report json.RawMessage `json:"report"`
}

// SARIFResult is the result of sarif: a SARIF 2.1.0 log of the lint report.
type SARIFResult struct {
	Cached bool            `json:"cached"`
	SARIF  json.RawMessage `json:"sarif"`
}

// HealthResult is the result of health.
type HealthResult struct {
	Status        string     `json:"status"`
	UptimeSeconds int64      `json:"uptime_seconds"`
	Connections   int64      `json:"connections"`
	Active        int64      `json:"active_requests"`
	Cache         CacheStats `json:"cache"`
	Limits        LimitsInfo `json:"limits"`
}

// LimitsInfo is the bounds a service runs with.
type LimitsInfo struct {
	MaxRequestBytes int            `json:"max_request_bytes"`
	MaxResultBytes  int            `json:"max_result_bytes"`
	MaxConcurrent   int            `json:"max_concurrent"`
	MaxInlineFiles  int            `json:"max_inline_files"`
	MaxBatchPaths   int            `json:"max_batch_paths"`
	TimeoutMS       int64          `json:"default_timeout_ms"`
	MaxTimeoutMS    int64          `json:"max_timeout_ms"`
	Scan            content.Limits `json:"scan"`
}

// VersionResult is the result of version.
type VersionResult struct {
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
}

func (s *Server) opHealth(context.Context, json.RawMessage) (any, *Error) {
	return HealthResult{
		Status:        "ok",
		UptimeSeconds: int64(s.cfg.Clock.Now().Sub(s.started).Seconds()),
		Connections:   s.conns.Load(),
		Active:        s.active.Load(),
		Cache:         s.cache.stats(),
		Limits: LimitsInfo{
			MaxRequestBytes: s.cfg.MaxRequestBytes, MaxResultBytes: s.cfg.MaxResultBytes, MaxConcurrent: s.cfg.MaxConcurrent,
			MaxInlineFiles: s.cfg.MaxInlineFiles, MaxBatchPaths: s.cfg.MaxBatchPaths,
			TimeoutMS: s.cfg.DefaultTimeout.Milliseconds(), MaxTimeoutMS: s.cfg.MaxTimeout.Milliseconds(), Scan: s.cfg.Limits,
		},
	}, nil
}

func (s *Server) opVersion(context.Context, json.RawMessage) (any, *Error) {
	return VersionResult{Version: s.cfg.Version, Protocol: ProtocolVersion}, nil
}

func (s *Server) opScan(ctx context.Context, params json.RawMessage) (any, *Error) {
	var p ScanParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	res, fp, cached, err := s.scan(ctx, p)
	if err != nil {
		return nil, err
	}
	return ScanResult{Fingerprint: fp, Cached: cached, Scan: res}, nil
}

func (s *Server) opResolve(ctx context.Context, params json.RawMessage) (any, *Error) {
	var p ResolveParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	res, fp, cached, err := s.scan(ctx, p.ScanParams)
	if err != nil {
		return nil, err
	}
	ctxs, err := resolve(res, []string{p.Path}, p.ResolveOptionsParams)
	if err != nil {
		return nil, err
	}
	return ResolveResult{Fingerprint: fp, Cached: cached, Context: ctxs[0]}, nil
}

func (s *Server) opResolveBatch(ctx context.Context, params json.RawMessage) (any, *Error) {
	var p ResolveBatchParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if len(p.Paths) > s.cfg.MaxBatchPaths {
		return nil, limitError(KindLimitExceeded, "max_batch_paths", int64(s.cfg.MaxBatchPaths), "the batch holds %d paths", len(p.Paths))
	}
	res, fp, cached, err := s.scan(ctx, p.ScanParams)
	if err != nil {
		return nil, err
	}
	ctxs, err := resolve(res, p.Paths, p.ResolveOptionsParams)
	if err != nil {
		return nil, err
	}
	return ResolveBatchResult{Fingerprint: fp, Cached: cached, Contexts: ctxs}, nil
}

// resolve resolves paths against a scan; a path or option the engine refuses is
// invalid params.
func resolve(res *content.Result, paths []string, o ResolveOptionsParams) ([]*content.Context, *Error) {
	kinds := make([]content.Kind, len(o.Kinds))
	for i, k := range o.Kinds {
		kinds[i] = content.Kind(k)
	}
	out, err := content.ResolveAll(res, paths, content.ResolveOptions{Agent: o.Agent, MaxEntries: o.MaxEntries, MaxBytes: o.MaxBytes, Kinds: kinds})
	if err != nil {
		return nil, newError(KindInvalidParams, "%v", err)
	}
	return out, nil
}

func (s *Server) opGraph(ctx context.Context, params json.RawMessage) (any, *Error) {
	var p ScanParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	ws, werr := s.resolveWorkspace(ctx, p.Workspace)
	if werr != nil {
		return nil, werr
	}
	g, cached, err := memoAs(s, "graph", ws.fingerprint, s.scanOptions(p), func() (*graph.Graph, *Error) {
		res, _, _, err := s.scanOf(ctx, ws, p)
		if err != nil {
			return nil, err
		}
		built, gerr := graph.Build(res, graph.Options{})
		if gerr != nil {
			return nil, newError(KindFailed, "build the graph: %v", gerr)
		}
		return built, nil
	})
	if err != nil {
		return nil, err
	}
	return GraphResult{Fingerprint: ws.fingerprint, Cached: cached, Graph: g}, nil
}

func (s *Server) opLint(ctx context.Context, params json.RawMessage) (any, *Error) {
	report, cached, err := s.lintReport(ctx, params)
	if err != nil {
		return nil, err
	}
	body, jerr := report.JSON()
	if jerr != nil {
		return nil, newError(KindFailed, "render the report: %v", jerr)
	}
	return LintResult{Cached: cached, Report: body}, nil
}

func (s *Server) opSARIF(ctx context.Context, params json.RawMessage) (any, *Error) {
	report, cached, err := s.lintReport(ctx, params)
	if err != nil {
		return nil, err
	}
	body, serr := report.SARIF()
	if serr != nil {
		return nil, newError(KindFailed, "render the SARIF log: %v", serr)
	}
	return SARIFResult{Cached: cached, SARIF: body}, nil
}

// lintReport lints a directory workspace, or one document, with the options of
// the request, through the cache.
func (s *Server) lintReport(ctx context.Context, params json.RawMessage) (*airulez.LintReport, bool, *Error) {
	var p LintParams
	if err := decodeParams(params, &p); err != nil {
		return nil, false, err
	}
	if p.Document != nil {
		return s.lintDocument(ctx, p)
	}
	if p.Workspace.Dir == "" {
		return nil, false, newError(KindUnsupported, "lint reads a directory workspace (workspace.dir) or one document (document); a git or inline workspace has no tree to lint")
	}
	ws, werr := s.resolveWorkspace(ctx, p.Workspace)
	if werr != nil {
		return nil, false, werr
	}
	report, cached, err := memoAs(s, "lint", ws.fingerprint, p.Options, func() (*airulez.LintReport, *Error) {
		w, oerr := ws.open(ctx)
		if oerr != nil {
			return nil, newError(KindWorkspaceInvalid, "open the workspace: %v", oerr)
		}
		project, lerr := airulez.Load(ctx, airulez.Options{Workspace: w, Runner: airulez.DenyAll()})
		if lerr != nil {
			return nil, lintError(ctx, lerr)
		}
		linted, lerr := project.Lint(ctx, airulez.LintOptions{
			Only: p.Options.Only, Skip: p.Options.Skip, Severity: p.Options.Severity, Analyzers: p.Options.Analyzers,
			SecurityOnly: p.Options.SecurityOnly, Profile: p.Options.Profile, BlockOn: p.Options.BlockOn, FailOn: p.Options.FailOn,
		})
		if lerr != nil {
			return nil, lintError(ctx, lerr)
		}
		return linted, nil
	})
	if err != nil {
		return nil, false, err
	}
	return report, cached, nil
}

func (s *Server) lintDocument(ctx context.Context, p LintParams) (*airulez.LintReport, bool, *Error) {
	if p.Workspace.Dir != "" || p.Workspace.Git != nil || p.Workspace.Files != nil {
		return nil, false, newError(KindInvalidParams, "lint takes a workspace or a document, not both")
	}
	if len(p.Document.Content) > s.cfg.MaxRequestBytes {
		return nil, false, limitError(KindLimitExceeded, "max_request_bytes", int64(s.cfg.MaxRequestBytes), "the document is too large")
	}
	report, cached, err := memoAs(s, "lint-document", "", p, func() (*airulez.LintReport, *Error) {
		o := p.Options
		checked, lerr := airulez.CheckDocument(
			airulez.Document{Kind: p.Document.Kind, Name: p.Document.Name, Path: p.Document.Path, Content: p.Document.Content},
			airulez.DocumentOptions{Only: o.Only, Skip: o.Skip, Severity: o.Severity, Profile: o.Profile, BlockOn: o.BlockOn},
		)
		if lerr != nil {
			return nil, lintError(ctx, lerr)
		}
		return checked, nil
	})
	if err != nil {
		return nil, false, err
	}
	return report, cached, nil
}

// lintError maps a failure of the lint API: options the engine refuses are
// invalid params, a canceled request is canceled, anything else (a project that
// does not parse) is a failed request.
func lintError(ctx context.Context, err error) *Error {
	var apiErr *airulez.Error
	switch {
	case ctx.Err() != nil:
		return contextError(ctx.Err())
	case errors.As(err, &apiErr) && apiErr.Code == airulez.CodeLintOptions:
		return newError(KindInvalidParams, "%v", err)
	default:
		return newError(KindFailed, "%v", err)
	}
}

// scanOptions is the part of ScanParams that changes a scan's result.
func (s *Server) scanOptions(p ScanParams) content.Options {
	return content.Options{Limits: s.limits(p.Limits), Presets: p.Presets, Exclude: p.Exclude}
}

// scan returns the scan of the request's workspace, from the cache when the same
// content was scanned with the same options.
func (s *Server) scan(ctx context.Context, p ScanParams) (res *content.Result, fingerprint string, cached bool, err *Error) {
	ws, werr := s.resolveWorkspace(ctx, p.Workspace)
	if werr != nil {
		return nil, "", false, werr
	}
	return s.scanOf(ctx, ws, p)
}

func (s *Server) scanOf(ctx context.Context, ws *workspace, p ScanParams) (res *content.Result, fingerprint string, cached bool, err *Error) {
	opts := s.scanOptions(p)
	key, kerr := cacheKey(s.cfg.Version, "scan", ws.fingerprint, opts)
	if kerr != nil {
		return nil, "", false, newError(KindInternal, "derive the cache key: %v", kerr)
	}
	if v, ok := s.cache.get(key); ok {
		if hit, isScan := typed[*content.Result](v); isScan {
			return hit, ws.fingerprint, true, nil
		}
	}
	w, oerr := ws.open(ctx)
	if oerr != nil {
		return nil, "", false, gitOrCtxError(ctx, oerr)
	}
	var rec *recorder
	var replayKey string
	if ws.repo != "" {
		if replayKey, kerr = s.replayKey(ws.repo, opts); kerr != nil {
			return nil, "", false, newError(KindInternal, "derive the cache key: %v", kerr)
		}
		if replayed := s.replayLookup(replayKey, w); replayed != nil {
			s.cache.put(key, replayed)
			return replayed, ws.fingerprint, true, nil
		}
		rec = newRecorder(w)
		w = rec
	}
	res, serr := content.Scan(ctx, w, opts)
	if serr != nil {
		if ctx.Err() != nil {
			return nil, "", false, contextError(ctx.Err())
		}
		return nil, "", false, newError(KindInvalidParams, "%v", serr)
	}
	s.cache.put(key, res)
	if rec != nil {
		s.replayRemember(replayKey, rec.finish(), res)
	}
	return res, ws.fingerprint, false, nil
}

func gitOrCtxError(ctx context.Context, err error) *Error {
	if ctx.Err() != nil {
		return contextError(ctx.Err())
	}
	return newError(KindWorkspaceInvalid, "open the workspace: %v", err)
}

// memoAs is memo for a computation that yields a T. A cached value of another
// type cannot be stored under the key and is reported as an internal error.
func memoAs[T any](s *Server, op, fingerprint string, options any, compute func() (T, *Error)) (value T, cached bool, err *Error) {
	var zero T
	v, hit, merr := s.memo(op, fingerprint, options, func() (any, *Error) {
		out, cerr := compute()
		if cerr != nil {
			return nil, cerr
		}
		return out, nil
	})
	if merr != nil {
		return zero, false, merr
	}
	out, ok := typed[T](v)
	if !ok {
		return zero, false, newError(KindInternal, "the cached %s result has an unexpected type", op)
	}
	return out, hit, nil
}

// memo returns the cached value of (op, fingerprint, options) or computes it with
// compute and caches it. A failure is never cached.
func (s *Server) memo(op, fingerprint string, options any, compute func() (any, *Error)) (value any, cached bool, err *Error) {
	key, kerr := cacheKey(s.cfg.Version, op, fingerprint, options)
	if kerr != nil {
		return nil, false, newError(KindInternal, "derive the cache key: %v", kerr)
	}
	if v, ok := s.cache.get(key); ok {
		return v, true, nil
	}
	v, cerr := compute()
	if cerr != nil {
		return nil, false, cerr
	}
	s.cache.put(key, v)
	return v, false, nil
}
