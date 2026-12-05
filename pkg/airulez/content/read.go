package content

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/internal/frontmatter"
	"github.com/Goldziher/ai-rulez/v5/internal/importer"
	"github.com/Goldziher/ai-rulez/v5/internal/repoindex"
	"github.com/Goldziher/ai-rulez/v5/internal/workspace"
)

// fileRead is the outcome of reading one file through the workspace, with
// symlinks resolved inside the root only.
type fileRead struct {
	// final is the name after resolving symlinks, "" when resolution failed.
	final string
	data  []byte
	// size is the size of the file, which exceeds len(data) when truncated.
	size      int64
	truncated bool
	// outside is set for a symlink that leaves the root, notFound for a missing
	// file, isDir for a directory and err for any other failure.
	outside, notFound, isDir bool
	err                      error
}

func (r *fileRead) readable() bool { return r.err == nil && !r.outside && !r.notFound && !r.isDir }

// readFile reads name once; the result is cached for the scan. It never leaves
// the root: a symlink that does is reported as outside and not read.
func (s *scanner) readFile(name string) *fileRead {
	if r, ok := s.cache[name]; ok {
		return r
	}
	r := s.load(name)
	s.cache[name] = r
	return r
}

func (s *scanner) load(name string) *fileRead {
	final, err := workspace.Resolve(s.ws, name)
	if err != nil {
		return failed(err)
	}
	info, err := s.ws.Lstat(final)
	if err != nil {
		return failed(err)
	}
	if info.IsDir() {
		return &fileRead{final: final, isDir: true}
	}
	if !info.Mode().IsRegular() {
		return &fileRead{final: final, err: errors.New("not a regular file")}
	}
	r := &fileRead{final: final, size: info.Size()}
	f, err := workspace.OpenConfined(s.ws, final)
	if err != nil {
		r.err = err
		return r
	}
	defer f.Close() //nolint:errcheck // read-only
	// The open is confined to the root, so a parent swapped for a link cannot lead
	// out of it; the handle must also be the file Lstat saw.
	if opened, statErr := f.Stat(); statErr != nil || !sameFile(info, opened) {
		r.err = errors.New("the file changed while it was read")
		return r
	}
	data, err := io.ReadAll(io.LimitReader(f, s.limits.MaxFileBytes+1))
	if err != nil {
		r.err = err
		return r
	}
	if int64(len(data)) > s.limits.MaxFileBytes {
		data, r.truncated = data[:s.limits.MaxFileBytes], true
	}
	r.data = data
	return r
}

// sameFile reports whether two infos may describe one file; it rejects only a
// mismatch it can establish. Infos from the os package are compared by file
// identity. Any other pair (an in-memory, snapshot or caller-supplied
// workspace) is compared by size, mode and modification time.
func sameFile(a, b fs.FileInfo) bool {
	if osInfo(a) && osInfo(b) {
		return os.SameFile(a, b)
	}
	return a.Size() == b.Size() && a.Mode() == b.Mode() && a.ModTime().Equal(b.ModTime())
}

// osInfo reports whether os.SameFile can compare info: it reports false for any
// info the os package did not create, even when compared with itself.
func osInfo(info fs.FileInfo) bool {
	return info.Sys() != nil && os.SameFile(info, info)
}

func failed(err error) *fileRead {
	switch {
	case errors.Is(err, workspace.ErrOutside):
		return &fileRead{outside: true, err: err}
	case errors.Is(err, fs.ErrNotExist):
		return &fileRead{notFound: true, err: err}
	}
	return &fileRead{err: err}
}

// readItem reads the file of a unit and builds its item. ok is false for a
// symlink that resolves to a directory, which marks no item.
func (s *scanner) readItem(u unit) (Item, bool) {
	r := s.readFile(u.file)
	if r.isDir {
		return Item{}, false
	}
	it := Item{
		Kind: u.kind, Path: u.file, Dir: u.dir, Format: u.format, Size: r.size,
		Override: u.override || strings.Contains(path.Base(u.file), overrideInfix),
	}
	switch {
	case r.outside:
		it.Problems = []Problem{{Code: ProblemSymlinkOutside, Path: u.file, Detail: "the link leaves the repository root and was not followed"}}
	case !r.readable():
		it.Problems = []Problem{{Code: ProblemUnreadable, Path: u.file, Detail: r.err.Error()}}
	}
	var raw string
	if r.readable() {
		it.Hash = repoindex.Hash(r.data)
		var offset int
		it.Frontmatter, it.Body, raw, offset = parseFrontmatter(r.data)
		s.bodyLine[u.file] = offset
		if r.truncated {
			it.Problems = append(it.Problems, Problem{Code: ProblemTruncated, Path: u.file, Detail: "only the first bytes up to the limit were read"})
		}
		if bad := frontmatterProblem(it.Frontmatter); bad != nil {
			it.Problems = append(it.Problems, Problem{Code: ProblemFrontmatter, Path: u.file, Detail: *bad})
		}
	}
	it.Load = buildLoad(&it, u, raw)
	return it, true
}

// frontmatterProblem is the detail of a block that did not parse cleanly, nil
// otherwise.
func frontmatterProblem(fm Frontmatter) *string {
	switch fm.Status {
	case ParseAbsent, ParseOK:
		return nil
	}
	detail := string(fm.Status) + ": " + fm.Error
	return &detail
}

// parseFrontmatter splits and decodes the leading block, keeping the parse
// status. raw is the YAML text of the block; bodyLine is the 0-based line offset
// of the body within the file.
func parseFrontmatter(data []byte) (fm Frontmatter, body, raw string, bodyLine int) {
	block := frontmatter.Split(data)
	body, raw = block.Body, block.Raw
	if block.Closed {
		bodyLine = block.BodyLine - 1
	}
	fields, err := frontmatter.Decode(block)
	switch {
	case !block.Present:
		fm.Status = ParseAbsent
	case err == nil:
		fm.Status, fm.Fields = ParseOK, fields
	case errors.Is(err, frontmatter.ErrUnclosed):
		fm.Status, fm.Error = ParseUnclosed, err.Error()
	case len(fields) > 0:
		fm.Status, fm.Error, fm.Fields = ParsePartial, err.Error(), fields
	default:
		fm.Status, fm.Error = ParseInvalid, err.Error()
		if lenient, ok := importer.ParseFrontmatterQuoted(block.Raw); ok && len(lenient) > 0 {
			fm.Status, fm.Fields = ParseLenient, lenient
		}
	}
	return fm, body, raw, bodyLine
}
