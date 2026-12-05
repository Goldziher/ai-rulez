package serve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/internal/gitutil"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

// fingerprintSkipped are the directories no operation reads, so a change in them
// never changes a result.
var fingerprintSkipped = map[string]bool{".git": true, "node_modules": true}

// workspace is a request's content, resolved and checked, with the fingerprint
// that keys its results. Opening the tree is deferred so that a request answered
// from the cache never lists a repository.
type workspace struct {
	// fingerprint identifies the content: equal fingerprints mean equal content.
	fingerprint string
	// dir is the checked directory of a directory workspace, empty otherwise.
	dir string
	// repo is the checked repository of a git workspace, empty otherwise.
	repo string
	open func(ctx context.Context) (airulez.Workspace, error)
}

// resolveWorkspace checks ref against the service's roots and limits and returns
// the workspace with its fingerprint.
func (s *Server) resolveWorkspace(ctx context.Context, ref WorkspaceRef) (*workspace, *Error) {
	set := 0
	if ref.Dir != "" {
		set++
	}
	if ref.Git != nil {
		set++
	}
	if ref.Files != nil {
		set++
	}
	if set != 1 {
		return nil, newError(KindInvalidParams, "workspace must set exactly one of dir, git and files")
	}
	switch {
	case ref.Dir != "":
		return s.dirWorkspace(ctx, ref.Dir)
	case ref.Git != nil:
		return s.gitWorkspace(ctx, *ref.Git)
	default:
		return s.inlineWorkspace(ref.Files)
	}
}

func (s *Server) dirWorkspace(ctx context.Context, dir string) (*workspace, *Error) {
	abs, werr := s.allowedDir(dir)
	if werr != nil {
		return nil, werr
	}
	ws, err := airulez.DirWorkspace(abs)
	if err != nil {
		return nil, newError(KindWorkspaceInvalid, "open the directory: %v", err)
	}
	fp, werr := s.fingerprintTree(ctx, ws)
	if werr != nil {
		return nil, werr
	}
	return &workspace{fingerprint: fp, dir: abs, open: func(context.Context) (airulez.Workspace, error) { return ws, nil }}, nil
}

func (s *Server) gitWorkspace(ctx context.Context, ref GitRef) (*workspace, *Error) {
	repo, werr := s.allowedDir(ref.Repo)
	if werr != nil {
		return nil, werr
	}
	rev := strings.TrimSpace(ref.Rev)
	if rev == "" {
		return nil, newError(KindInvalidParams, "git.rev is required")
	}
	if err := gitutil.CheckArg("revision", rev); err != nil {
		return nil, newError(KindInvalidParams, "%v", err)
	}
	run := gitOnly{next: s.cfg.Runner}
	tree, err := gitObject(ctx, run, repo, rev+"^{tree}")
	if err != nil {
		return nil, gitError(ctx, err, rev)
	}
	return &workspace{
		fingerprint: "git:" + tree,
		repo:        repo,
		open: func(ctx context.Context) (airulez.Workspace, error) {
			return airulez.GitSnapshot(ctx, repo, rev, run)
		},
	}, nil
}

// gitObject resolves one object name to its id.
func gitObject(ctx context.Context, run airulez.Runner, repo, name string) (string, error) {
	res := run.Run(ctx, airulez.Spec{Argv: []string{"git", "-C", repo, "rev-parse", "--verify", "--quiet", name}})
	if res.Status != airulez.StatusOK {
		if res.Err != nil {
			return "", res.Err //nolint:wrapcheck // the caller wraps it with the request
		}
		return "", errors.New("git rev-parse failed")
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

// gitError turns a failed git call into the request's error: a canceled request
// is canceled, anything else is an invalid workspace.
func gitError(ctx context.Context, err error, rev string) *Error {
	if cerr := ctx.Err(); cerr != nil {
		return contextError(cerr)
	}
	return newError(KindWorkspaceInvalid, "resolve revision %q: %v", rev, err)
}

func (s *Server) inlineWorkspace(files map[string]string) (*workspace, *Error) {
	if len(files) > s.cfg.MaxInlineFiles {
		return nil, limitError(KindLimitExceeded, "max_inline_files", int64(s.cfg.MaxInlineFiles), "the request holds %d files", len(files))
	}
	names := make([]string, 0, len(files))
	for name := range files {
		if !fs.ValidPath(name) || name == "." || strings.ContainsRune(name, '\\') {
			return nil, newError(KindInvalidParams, "file name %q is not a clean relative slash-separated path", name)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	mem := airulez.NewMemWorkspace()
	h := sha256.New()
	for _, name := range names {
		mem.Set(name, files[name], 0o644)
		hashEntry(h, "file", name, []byte(files[name]))
	}
	return &workspace{
		fingerprint: "inline:" + hex.EncodeToString(h.Sum(nil)),
		open:        func(context.Context) (airulez.Workspace, error) { return mem, nil },
	}, nil
}

// allowedDir returns the absolute, symlink-resolved directory dir, provided it
// lies below one of the roots.
func (s *Server) allowedDir(dir string) (string, *Error) {
	if len(s.cfg.Roots) == 0 {
		return "", newError(KindWorkspaceDenied, "this service was started with no --root: only inline files are accepted")
	}
	if !filepath.IsAbs(dir) {
		return "", newError(KindInvalidParams, "directory %q is not absolute", dir)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(dir))
	if err != nil {
		return "", newError(KindWorkspaceInvalid, "directory %q cannot be opened", dir)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", newError(KindWorkspaceInvalid, "%q is not a directory", dir)
	}
	for _, root := range s.cfg.Roots {
		if within(root, resolved) {
			return resolved, nil
		}
	}
	return "", newError(KindWorkspaceDenied, "directory %q is outside the roots this service may read", dir)
}

// within reports whether target is root or below it.
func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// fingerprintTree hashes the content of a directory workspace: every regular
// file (its size and first MaxFileBytes), each symlink as its target text, never
// following one. The walk is bounded by the scan limits and by
// MaxFingerprintBytes, so a hostile tree gives an error, not a long read.
func (s *Server) fingerprintTree(ctx context.Context, ws airulez.Workspace) (string, *Error) {
	f := &fingerprinter{ctx: ctx, ws: ws, h: sha256.New(), limits: s.limits(LimitsParams{}), budget: s.cfg.MaxFingerprintBytes}
	if err := f.dir(".", 0); err != nil {
		return "", fingerprintError(ctx, err)
	}
	return "tree:" + hex.EncodeToString(f.h.Sum(nil)), nil
}

func fingerprintError(ctx context.Context, err error) *Error {
	var lim *limitHit
	switch {
	case errors.As(err, &lim):
		return limitError(KindLimitExceeded, lim.limit, lim.max, "the workspace is too large to read: it exceeds %s", lim.limit)
	case ctx.Err() != nil:
		return contextError(ctx.Err())
	default:
		return newError(KindWorkspaceInvalid, "read the workspace: %v", err)
	}
}

type limitHit struct {
	limit string
	max   int64
}

func (l *limitHit) Error() string { return "limit " + l.limit }

type fingerprinter struct {
	ctx     context.Context //nolint:containedctx // the walk is one request
	ws      airulez.Workspace
	h       hash.Hash
	limits  content.Limits
	entries int
	budget  int64
}

func (f *fingerprinter) dir(name string, depth int) error {
	if depth > f.limits.MaxDepth {
		return &limitHit{limit: "max_depth", max: int64(f.limits.MaxDepth)}
	}
	entries, err := f.ws.ReadDir(name)
	if err != nil {
		return err //nolint:wrapcheck // the caller reports it with the request
	}
	for _, e := range entries {
		if err := f.ctx.Err(); err != nil {
			return err //nolint:wrapcheck // a canceled request
		}
		if f.entries++; f.entries > f.limits.MaxEntries {
			return &limitHit{limit: "max_entries", max: int64(f.limits.MaxEntries)}
		}
		rel := path.Join(name, e.Name())
		if err := f.entry(rel, e.Name(), depth); err != nil {
			return err
		}
	}
	return nil
}

func (f *fingerprinter) entry(rel, base string, depth int) error {
	info, err := f.ws.Lstat(rel)
	if err != nil {
		return err //nolint:wrapcheck // the caller reports it with the request
	}
	switch mode := info.Mode(); {
	case mode&fs.ModeSymlink != 0:
		target, err := f.ws.ReadLink(rel)
		if err != nil {
			return err //nolint:wrapcheck // the caller reports it with the request
		}
		hashEntry(f.h, "link", rel, []byte(target))
	case mode.IsDir():
		if fingerprintSkipped[base] {
			return nil
		}
		hashEntry(f.h, "dir", rel, nil)
		return f.dir(rel, depth+1)
	case mode.IsRegular():
		return f.file(rel, info)
	}
	return nil
}

func (f *fingerprinter) file(rel string, info fs.FileInfo) error {
	file, err := f.ws.Open(rel)
	if err != nil {
		return err //nolint:wrapcheck // the caller reports it with the request
	}
	defer file.Close() //nolint:errcheck // read-only
	n := min(info.Size(), f.limits.MaxFileBytes)
	if f.budget -= n; f.budget < 0 {
		return &limitHit{limit: "max_fingerprint_bytes"}
	}
	data, err := io.ReadAll(io.LimitReader(file, n))
	if err != nil {
		return err //nolint:wrapcheck // the caller reports it with the request
	}
	hashEntry(f.h, "size", rel, []byte(strconv.FormatInt(info.Size(), 10)))
	hashEntry(f.h, "file", rel, data)
	return nil
}

// hashEntry feeds one tree entry to h unambiguously: kind, name and data are
// length-prefixed.
func hashEntry(h io.Writer, kind, name string, data []byte) {
	for _, part := range [][]byte{[]byte(kind), []byte(name), data} {
		n := uint32(len(part))                                                      //nolint:gosec // a request is far below 4 GiB
		_, _ = h.Write([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}) //nolint:errcheck // hash writes never fail
		_, _ = h.Write(part)                                                        //nolint:errcheck // hash writes never fail
	}
}
