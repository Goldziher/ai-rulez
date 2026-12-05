package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"path"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/internal/config"
	"github.com/Goldziher/ai-rulez/v5/internal/utils"
	"github.com/Goldziher/ai-rulez/v5/internal/walkutil"
)

const (
	// nestedMaxDepth is how many directories below the project a nested
	// instruction file is looked for.
	nestedMaxDepth = 8
	// NestedMaxEntries bounds the walk: a tree larger than this is read no further.
	NestedMaxEntries = 100000
	// nestedUnnamed is the slug utils.SanitizeName gives a name with nothing left.
	nestedUnnamed = "unnamed"
	// nestedHashBytes is how many bytes of the path hash are kept in a name (8 hex digits).
	nestedHashBytes = 4
)

// nestedInstructionFiles returns the instruction files a tool reads from a
// subdirectory for the files below it.
func nestedInstructionFiles() []string {
	return []string{config.AgentsMDFilename, "CLAUDE.md", "GEMINI.md", "BUGBOT.md"}
}

// NestedFile is a nested instruction file found by a NestedWalker.
type NestedFile struct {
	// Dir is the directory holding the file, slash-separated, relative to the project.
	Dir string
	// Name is the file name (AGENTS.md, CLAUDE.md).
	Name string
}

// Path is the file's path relative to the project.
func (f NestedFile) Path() string { return path.Join(f.Dir, f.Name) }

// NestedWalker finds the instruction files in the subdirectories of a project.
// It does not follow symlinks, skips the directories every recursive walk skips
// (hidden ones, dependency and build trees), stops at a directory that is a
// project of its own (it owns its instruction files), and is bounded in depth
// and size. The walk is shared by convert and the agents source.
type NestedWalker struct {
	// MaxEntries bounds the number of directory entries the walk visits.
	MaxEntries int
	// Names are the file names looked for.
	Names []string
}

// ConvertWalker is the walker convert uses: every instruction file name a tool
// reads from a subdirectory.
func ConvertWalker() NestedWalker {
	return NestedWalker{MaxEntries: NestedMaxEntries, Names: nestedInstructionFiles()}
}

// Find walks fsys for the nested files in walk order. The second result is false
// when the size bound cut the walk short.
func (w NestedWalker) Find(fsys fs.FS) (found []NestedFile, complete bool) {
	names := make(map[string]bool, len(w.Names))
	for _, n := range w.Names {
		names[n] = true
	}
	entries := 0
	complete = true
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error { //nolint:errcheck // best effort, read-only
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil //nolint:nilerr // an unreadable entry is skipped
		}
		entries++
		if entries > w.MaxEntries {
			complete = false
			return fs.SkipAll
		}
		if d.IsDir() {
			if p == "." {
				return nil
			}
			if walkutil.ShouldSkipDir(d.Name()) || strings.Count(p, "/") >= nestedMaxDepth || ownsConfig(fsys, p) {
				return fs.SkipDir
			}
			return nil
		}
		if names[d.Name()] && d.Type().IsRegular() && path.Dir(p) != "." {
			found = append(found, NestedFile{Dir: path.Dir(p), Name: d.Name()})
		}
		return nil
	})
	return found, complete
}

// ownsConfig reports whether the directory dir holds its own ai-rulez
// configuration, which makes it a project and not a scope of this one.
func ownsConfig(fsys fs.FS, dir string) bool {
	for _, rel := range []string{
		config.AgentsDirName + "/" + config.AgentsConfigFilename,
		".ai-rulez/config.toml",
		".config/ai-rulez/config.toml",
	} {
		if info, err := fs.Lstat(fsys, path.Join(dir, rel)); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// NestedNames names every nested file found: <file stem>-<dir slug> (agents-docs
// for docs/AGENTS.md), plus a short hash of the slash path when another directory
// sanitizes to the same slug or the slug is empty (a/b, a-b and "a b" all slug to
// a-b). The name depends on the files found and not on which of them are used, so
// it does not change with an ignore state or with unrelated directories.
func NestedNames(found []NestedFile) map[NestedFile]string {
	slugOf := make(map[string]string, len(found))
	dirsOf := map[string]map[string]bool{}
	for _, f := range found {
		slug := utils.SanitizeName(strings.ReplaceAll(f.Dir, "/", "-"))
		slugOf[f.Dir] = slug
		if dirsOf[slug] == nil {
			dirsOf[slug] = map[string]bool{}
		}
		dirsOf[slug][f.Dir] = true
	}
	out := make(map[NestedFile]string, len(found))
	for _, f := range found {
		slug := slugOf[f.Dir]
		if len(dirsOf[slug]) > 1 || slug == nestedUnnamed {
			sum := sha256.Sum256([]byte(f.Dir))
			slug += "-" + hex.EncodeToString(sum[:nestedHashBytes])
		}
		stem := utils.SanitizeName(strings.TrimSuffix(f.Name, path.Ext(f.Name)))
		out[f] = stem + "-" + slug
	}
	return out
}

// ScopeGlob is the glob `<dir>/**` that scopes an item to a directory. The glob
// metacharacters (and the comma that splits a glob list) in dir are
// backslash-escaped, so the glob matches that directory and no other.
func ScopeGlob(dir string) string {
	var b strings.Builder
	for i := 0; i < len(dir); i++ {
		if strings.IndexByte(`[]{}*?!\,`, dir[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(dir[i])
	}
	return b.String() + "/**"
}
