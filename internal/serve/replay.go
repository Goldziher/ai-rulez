package serve

import (
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"sync"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

// Two revisions of a repository share most of their files, but their trees differ
// as soon as one file does, so the tree id alone would miss on every commit. A
// scan is a pure function of what it reads from the workspace, so the service
// records every read of a git scan (directory listings, stats, file prefixes) as a
// digest and, for a later revision, replays the same reads against the new tree:
// when every digest matches, the earlier result is the new result and nothing is
// parsed again.

// maxReplayEntries bounds the earlier scans remembered per repository and options.
const maxReplayEntries = 8

type access struct {
	op     string
	name   string
	n      int64
	digest [sha256.Size]byte
}

// recorder is a Workspace that logs what is read through it.
type recorder struct {
	airulez.Workspace
	mu    sync.Mutex
	log   []access
	files []*recordedFile
}

func newRecorder(ws airulez.Workspace) *recorder { return &recorder{Workspace: ws} }

func (r *recorder) record(a access) {
	r.mu.Lock()
	r.log = append(r.log, a)
	r.mu.Unlock()
}

func (r *recorder) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := r.Workspace.ReadDir(name)
	r.record(access{op: "readdir", name: name, digest: digestDir(entries, err)})
	return entries, err //nolint:wrapcheck // a transparent wrapper
}

func (r *recorder) Lstat(name string) (fs.FileInfo, error) {
	info, err := r.Workspace.Lstat(name)
	r.record(access{op: "lstat", name: name, digest: digestInfo(info, err)})
	return info, err //nolint:wrapcheck // a transparent wrapper
}

func (r *recorder) Stat(name string) (fs.FileInfo, error) {
	info, err := r.Workspace.Stat(name)
	r.record(access{op: "stat", name: name, digest: digestInfo(info, err)})
	return info, err //nolint:wrapcheck // a transparent wrapper
}

func (r *recorder) ReadLink(name string) (string, error) {
	target, err := r.Workspace.ReadLink(name)
	r.record(access{op: "readlink", name: name, digest: digestBytes([]byte(target), err)})
	return target, err //nolint:wrapcheck // a transparent wrapper
}

func (r *recorder) ReadFile(name string) ([]byte, error) {
	data, err := r.Workspace.ReadFile(name)
	r.record(access{op: "readfile", name: name, n: int64(len(data)), digest: digestBytes(data, err)})
	return data, err //nolint:wrapcheck // a transparent wrapper
}

func (r *recorder) Open(name string) (fs.File, error) {
	f, err := r.Workspace.Open(name)
	if err != nil {
		r.record(access{op: "open", name: name, digest: digestBytes(nil, err)})
		return nil, err //nolint:wrapcheck // a transparent wrapper
	}
	rf := &recordedFile{File: f, rec: r, name: name, h: sha256.New()}
	r.mu.Lock()
	r.files = append(r.files, rf)
	r.mu.Unlock()
	return rf, nil
}

// finish returns the log, with the files that were opened and never closed.
func (r *recorder) finish() []access {
	r.mu.Lock()
	files := r.files
	r.mu.Unlock()
	for _, f := range files {
		f.finalize()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]access(nil), r.log...)
}

// recordedFile hashes the bytes the scan reads of one file.
type recordedFile struct {
	fs.File
	rec  *recorder
	name string
	mu   sync.Mutex
	h    interface {
		io.Writer
		Sum([]byte) []byte
	}
	n    int64
	done bool
}

func (f *recordedFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	f.mu.Lock()
	f.h.Write(p[:n]) //nolint:errcheck,gosec // hash writes never fail
	f.n += int64(n)
	f.mu.Unlock()
	return n, err //nolint:wrapcheck // a transparent wrapper
}

func (f *recordedFile) Close() error {
	f.finalize()
	return f.File.Close() //nolint:wrapcheck // a transparent wrapper
}

func (f *recordedFile) finalize() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.done {
		return
	}
	f.done = true
	var d [sha256.Size]byte
	copy(d[:], f.h.Sum(nil))
	f.rec.record(access{op: "open", name: f.name, n: f.n, digest: d})
}

func digestDir(entries []fs.DirEntry, err error) [sha256.Size]byte {
	h := sha256.New()
	hashErr(h, err)
	for _, e := range entries {
		hashEntry(h, "entry", e.Name(), []byte{byte(e.Type() >> 24), byte(e.Type() >> 16), byte(e.Type() >> 8), byte(e.Type())})
	}
	return sum(h.Sum(nil))
}

func digestInfo(info fs.FileInfo, err error) [sha256.Size]byte {
	h := sha256.New()
	hashErr(h, err)
	if info != nil {
		hashEntry(h, "info", info.Name(), []byte{byte(info.Mode() >> 24), byte(info.Mode() >> 16), byte(info.Mode() >> 8), byte(info.Mode())})
		hashEntry(h, "size", "", []byte{byte(info.Size() >> 24), byte(info.Size() >> 16), byte(info.Size() >> 8), byte(info.Size())})
	}
	return sum(h.Sum(nil))
}

func digestBytes(data []byte, err error) [sha256.Size]byte {
	h := sha256.New()
	hashErr(h, err)
	hashEntry(h, "data", "", data)
	return sum(h.Sum(nil))
}

// hashErr feeds the class of err to h: success, absence, or another failure.
func hashErr(h io.Writer, err error) {
	switch {
	case err == nil:
		hashEntry(h, "err", "", nil)
	case errors.Is(err, fs.ErrNotExist):
		hashEntry(h, "err", "", []byte("not-exist"))
	default:
		hashEntry(h, "err", "", []byte(err.Error()))
	}
}

func sum(b []byte) (d [sha256.Size]byte) {
	copy(d[:], b)
	return d
}

// replayMatches reports whether replaying log against ws reads exactly what it
// read when it was recorded.
func replayMatches(ws airulez.Workspace, log []access) bool {
	for _, a := range log {
		if replayOne(ws, a) != a.digest {
			return false
		}
	}
	return true
}

func replayOne(ws airulez.Workspace, a access) [sha256.Size]byte {
	switch a.op {
	case "readdir":
		entries, err := ws.ReadDir(a.name)
		return digestDir(entries, err)
	case "lstat":
		info, err := ws.Lstat(a.name)
		return digestInfo(info, err)
	case "stat":
		info, err := ws.Stat(a.name)
		return digestInfo(info, err)
	case "readlink":
		target, err := ws.ReadLink(a.name)
		return digestBytes([]byte(target), err)
	case "readfile":
		data, err := ws.ReadFile(a.name)
		return digestBytes(data, err)
	default:
		return replayOpen(ws, a)
	}
}

// replayOpen reads the first a.n bytes of the file, as the scan did.
func replayOpen(ws airulez.Workspace, a access) [sha256.Size]byte {
	f, err := ws.Open(a.name)
	if err != nil {
		return digestBytes(nil, err)
	}
	defer f.Close() //nolint:errcheck // read-only
	h := sha256.New()
	n, _ := io.Copy(h, io.LimitReader(f, a.n)) //nolint:errcheck // a short read changes the digest
	if n != a.n {
		return [sha256.Size]byte{}
	}
	return sum(h.Sum(nil))
}

// replayEntry is an earlier scan with the reads that produced it.
type replayEntry struct {
	log    []access
	result *content.Result
}

// replaySet is the earlier scans of one repository and option set, newest first.
type replaySet struct{ entries []replayEntry }

func (s *Server) replayKey(repo string, opts content.Options) (string, error) {
	return cacheKey(s.cfg.Version, "scan-replay", repo, opts)
}

// replayLookup returns the result of an earlier scan of the repository whose
// reads all match ws.
func (s *Server) replayLookup(key string, ws airulez.Workspace) *content.Result {
	v, ok := s.cache.peek(key)
	if !ok {
		return nil
	}
	for _, e := range v.(*replaySet).entries { //nolint:forcetypeassert // the key only holds *replaySet
		if replayMatches(ws, e.log) {
			return e.result
		}
	}
	return nil
}

func (s *Server) replayRemember(key string, log []access, res *content.Result) {
	var entries []replayEntry
	if v, ok := s.cache.peek(key); ok {
		entries = v.(*replaySet).entries //nolint:forcetypeassert // the key only holds *replaySet
	}
	entries = append([]replayEntry{{log: log, result: res}}, entries...)
	if len(entries) > maxReplayEntries {
		entries = entries[:maxReplayEntries]
	}
	s.cache.put(key, &replaySet{entries: entries})
}
