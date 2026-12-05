package content

import (
	"path"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/internal/repoindex"
)

// Directories a scan never enters: version control, dependencies and ai-rulez's
// own source tree (its content is the input of generate, not native content).
func skippedDir(name string) bool {
	switch name {
	case ".git", "node_modules", ".ai-rulez":
		return true
	}
	return false
}

// walk lists the files of the workspace in name order, bounded by the entry and
// depth limits. A symlink is listed as a file and never entered as a directory.
func (s *scanner) walk() error {
	exclude, err := repoindex.NewExcluder(s.opts.Exclude)
	if err != nil {
		return oops.Wrapf(err, "scan content")
	}
	w := &walker{s: s, exclude: exclude}
	if _, err := w.dir(repoindex.RootScope, 0); err != nil {
		return err
	}
	if w.deep > 0 {
		s.hit(LimitDepth, int64(s.limits.MaxDepth), w.deep)
	}
	if w.full {
		s.hit(LimitEntries, int64(s.limits.MaxEntries), 0)
	}
	return nil
}

type walker struct {
	s       *scanner
	exclude *repoindex.Excluder
	// deep counts directories left out for their depth; full is set when the
	// entry limit stopped the walk.
	deep int
	full bool
}

// dir lists one directory and recurses; stop is true once the entry limit is hit.
func (w *walker) dir(name string, depth int) (stop bool, err error) {
	if err := w.s.ctx.Err(); err != nil {
		return true, oops.Wrapf(err, "scan content")
	}
	entries, err := w.s.ws.ReadDir(name)
	if err != nil {
		w.s.log.Debug("content scan: directory not read", "dir", name, "error", err)
		w.s.res.Problems = append(w.s.res.Problems, Problem{Code: ProblemUnreadable, Path: name, Detail: err.Error()})
		return false, nil
	}
	for _, e := range entries {
		rel := e.Name()
		if name != repoindex.RootScope {
			rel = path.Join(name, e.Name())
		}
		if e.IsDir() && (skippedDir(e.Name()) || w.exclude.ExcludedDir(rel)) {
			continue
		}
		if w.s.res.Stats.Entries >= w.s.limits.MaxEntries {
			w.full = true
			return true, nil
		}
		w.s.res.Stats.Entries++
		if e.IsDir() {
			stop, err = w.enter(rel, depth+1)
		} else {
			w.file(rel)
		}
		if stop || err != nil {
			return stop, err
		}
	}
	return false, nil
}

func (w *walker) enter(rel string, depth int) (bool, error) {
	if depth > w.s.limits.MaxDepth {
		w.deep++
		return false, nil
	}
	return w.dir(rel, depth)
}

func (w *walker) file(rel string) {
	if w.exclude.Excluded(rel) {
		return
	}
	w.s.res.Stats.Files++
	w.s.files = append(w.s.files, rel)
}
