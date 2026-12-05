package content

import (
	"path"
	"sort"
	"strings"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/internal/importer"
	"github.com/Goldziher/ai-rulez/v5/internal/repoindex"
)

const (
	formatAgents  = "agents"
	overrideInfix = ".override."
)

// unit is a file that marks an item, before it is read.
type unit struct {
	kind     Kind
	format   string
	dir      string
	file     string
	skillDir string
	rel      string
	override bool
}

// namedFile is a file name, or a path below the directory it governs, that marks
// an item of a kind.
type namedFile struct {
	path     string
	kind     Kind
	format   string
	override bool
}

// reviewFiles are the files that carry code-review checks: one file per check
// below a checks directory, and the aggregate review files of the review tools.
// The directory a check file belongs to is the directory above its tool directory.
func reviewFiles() []namedFile {
	return []namedFile{
		{path: ".cursor/BUGBOT.md", kind: KindCheck, format: "cursor"},
		{path: ".qwen/review-rules.md", kind: KindCheck, format: "qwen"},
		{path: ".rovodev/.review-agent.md", kind: KindCheck, format: "rovodev"},
		{path: "REVIEW.md", kind: KindCheck, format: "kilo"},
	}
}

// checkDirs hold one check per Markdown file.
func checkDirs() []namedFile {
	return []namedFile{{path: ".agents/checks", kind: KindCheck, format: formatAgents}}
}

// overrideFiles are instruction files that take precedence over the plain file
// of their directory.
func overrideFiles() []namedFile {
	return []namedFile{{path: "AGENTS.override.md", kind: KindInstruction, format: formatAgents, override: true}}
}

// discover recognizes the units of the listing: repoindex's conventions first,
// then the instruction files the importer knows and the review files above.
func (s *scanner) discover() ([]unit, error) {
	found, err := repoindex.Discover(s.files, repoindex.Options{Presets: s.presets(), Exclude: s.opts.Exclude})
	if err != nil {
		return nil, oops.Wrapf(err, "scan content")
	}
	taken := map[string]bool{}
	units := make([]unit, 0, len(found))
	for i := range found {
		f := &found[i]
		taken[f.File] = true
		units = append(units, unit{kind: Kind(f.Kind), format: f.Source, dir: f.Scope, file: f.File, skillDir: skillDirOf(f), rel: f.Rel})
	}
	extras := extraMatchers()
	for _, file := range s.files {
		if taken[file] {
			continue
		}
		if u, ok := extras.match(file); ok {
			units = append(units, u)
		}
	}
	sort.SliceStable(units, func(i, j int) bool { return unitLess(units[i], units[j]) })
	return units, nil
}

func skillDirOf(f *repoindex.Unit) string {
	if f.Kind == repoindex.KindSkill {
		return f.Path
	}
	return ""
}

func unitLess(a, b unit) bool {
	if da, db := dirDepth(a.dir), dirDepth(b.dir); da != db {
		return da < db
	}
	if a.dir != b.dir {
		return a.dir < b.dir
	}
	if a.kind != b.kind {
		return a.kind < b.kind
	}
	return a.file < b.file
}

// extras matches the files repoindex does not recognize.
type extras struct {
	files []namedFile
	dirs  []namedFile
}

func extraMatchers() extras {
	var e extras
	for _, f := range importer.ContextFiles() {
		format := f.Preset
		if format == "" {
			format = formatAgents
		}
		e.files = append(e.files, namedFile{path: f.Path, kind: KindInstruction, format: format})
	}
	e.files = append(e.files, overrideFiles()...)
	e.files = append(e.files, reviewFiles()...)
	e.dirs = checkDirs()
	return e
}

func (e extras) match(file string) (unit, bool) {
	for _, nf := range e.files {
		if dir, ok := governedDir(file, nf.path); ok {
			return unit{kind: nf.kind, format: nf.format, dir: dir, file: file, override: nf.override}, true
		}
	}
	ext := path.Ext(file)
	if ext != ".md" && ext != ".mdc" {
		return unit{}, false
	}
	for _, nd := range e.dirs {
		if dir, rel, ok := withinDir(file, nd.path); ok {
			return unit{kind: nd.kind, format: nd.format, dir: dir, file: file, rel: rel}, true
		}
	}
	return unit{}, false
}

// governedDir reports whether file is the path suffix target at some depth, and
// the directory above that suffix.
func governedDir(file, target string) (string, bool) {
	if file == target {
		return repoindex.RootScope, true
	}
	dir, ok := strings.CutSuffix(file, "/"+target)
	return dir, ok
}

// withinDir reports whether file lies below the directory suffix target at some
// depth, with the directory above target and the file's path below target
// without its extension, separators turned into dots.
func withinDir(file, target string) (dir, rel string, ok bool) {
	segs := strings.Split(file, "/")
	want := strings.Split(target, "/")
	for i := 0; i+len(want) < len(segs); i++ {
		if !equal(segs[i:i+len(want)], want) {
			continue
		}
		below := segs[i+len(want):]
		name := strings.TrimSuffix(below[len(below)-1], path.Ext(file))
		inner := append(append([]string{}, below[:len(below)-1]...), name)
		scope := repoindex.RootScope
		if i > 0 {
			scope = strings.Join(segs[:i], "/")
		}
		return scope, strings.Join(inner, "."), true
	}
	return "", "", false
}

func equal(a, b []string) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return len(a) == len(b)
}
