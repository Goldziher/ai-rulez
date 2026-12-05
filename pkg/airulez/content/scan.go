package content

import (
	"context"
	"sort"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/internal/config"
	"github.com/Goldziher/ai-rulez/v5/internal/logger"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
)

// Default limits of a scan.
const (
	DefaultMaxItems       = 20000
	DefaultMaxFileBytes   = 1 << 20
	DefaultMaxDepth       = 32
	DefaultMaxEntries     = 200000
	DefaultMaxImportDepth = 5
	DefaultMaxImports     = 64
)

// Limits bound a scan. A zero field selects its default; a negative one is
// refused.
//
// Experimental.
type Limits struct {
	// MaxItems bounds the items returned; the shallowest scopes are kept.
	MaxItems int `json:"max_items"`
	// MaxFileBytes bounds the bytes read of one file; a longer file is kept
	// truncated, with a problem.
	MaxFileBytes int64 `json:"max_file_bytes"`
	// MaxDepth bounds the directory depth of the walk.
	MaxDepth int `json:"max_depth"`
	// MaxEntries bounds the directory entries the walk visits.
	MaxEntries int `json:"max_entries"`
	// MaxImportDepth bounds how many hops an import chain may follow.
	MaxImportDepth int `json:"max_import_depth"`
	// MaxImports bounds the imports resolved for one item.
	MaxImports int `json:"max_imports"`
}

// Options configure Scan.
//
// Experimental.
type Options struct {
	Limits Limits
	// Presets name the presets whose skill directories are scanned; rules, agents
	// and commands are recognized in every known layout. Empty means every preset.
	Presets []string
	// Exclude lists globs, relative to the root, of paths the scan never enters. A
	// pattern without a slash matches at any depth; a trailing slash names a
	// directory.
	Exclude []string
	// Logger receives diagnostics; nil discards them.
	Logger airulez.Logger
}

// SchemaVersion is the major version of the JSON forms of Result
// (schema/content-scan.schema.json) and Context (schema/content-resolve.schema.json).
// An additive change keeps it; removing or retyping a field raises it.
//
// Experimental.
const SchemaVersion = 1

// Limit names a bound a scan can hit.
//
// Experimental.
type Limit string

// The limits a scan reports.
const (
	LimitItems     Limit = "max_items"
	LimitFileBytes Limit = "max_file_bytes"
	LimitDepth     Limit = "max_depth"
	LimitEntries   Limit = "max_entries"
	// LimitImports counts the imports refused for exceeding Limits.MaxImports.
	LimitImports Limit = "max_imports"
	// LimitImportDepth counts the imports refused for exceeding Limits.MaxImportDepth.
	LimitImportDepth Limit = "max_import_depth"
)

// LimitHit reports one bound that cut the result.
//
// Experimental.
type LimitHit struct {
	Limit Limit `json:"limit"`
	Max   int64 `json:"max"`
	// Skipped counts what was left out: items, directories, files or imports, by Limit.
	// For LimitEntries it is 0, since the walk stops where it is.
	Skipped int `json:"skipped"`
}

// ProblemCode classifies a Problem.
//
// Experimental.
type ProblemCode string

// The problem codes.
const (
	// ProblemUnreadable is a file or directory that could not be read.
	ProblemUnreadable ProblemCode = "unreadable"
	// ProblemTruncated is a file longer than Limits.MaxFileBytes: the item holds
	// the bytes read.
	ProblemTruncated ProblemCode = "truncated"
	// ProblemUnresolvedImport is an import that did not resolve.
	ProblemUnresolvedImport ProblemCode = "unresolved_import"
	// ProblemSymlinkOutside is a symlink whose target leaves the root; it is not
	// followed and the item is kept unread.
	ProblemSymlinkOutside ProblemCode = "symlink_outside_root"
	// ProblemFrontmatter is a frontmatter block that did not parse cleanly.
	ProblemFrontmatter ProblemCode = "frontmatter"
)

// Problem is something wrong with an item or with the scan.
//
// Experimental.
type Problem struct {
	Code ProblemCode `json:"code"`
	// Path is the file or directory the problem concerns.
	Path   string `json:"path"`
	Detail string `json:"detail,omitempty"`
}

// ParseStatus is the outcome of parsing an item's frontmatter.
//
// Experimental.
type ParseStatus string

// The parse statuses.
const (
	// ParseAbsent means the file has no frontmatter block.
	ParseAbsent ParseStatus = "absent"
	// ParseOK means the block decoded as a mapping.
	ParseOK ParseStatus = "ok"
	// ParseLenient means the block is not valid YAML as written but was read after
	// quoting the values editors leave unquoted; Error holds the strict error.
	ParseLenient ParseStatus = "lenient"
	// ParsePartial means the decode failed but returned some keys.
	ParsePartial ParseStatus = "partial"
	// ParseInvalid means the block did not decode and no key could be read.
	ParseInvalid ParseStatus = "invalid"
	// ParseUnclosed means the block opens with --- and never closes.
	ParseUnclosed ParseStatus = "unclosed"
)

// Frontmatter is the frontmatter of an item with the status of its parse.
//
// Experimental.
type Frontmatter struct {
	Status ParseStatus `json:"status"`
	// Error is why the strict parse failed; empty for ParseAbsent and ParseOK.
	Error string `json:"error,omitempty"`
	// Fields are the keys that could be read, even when Status is not ParseOK.
	Fields map[string]any `json:"fields,omitempty"`
}

// Item is one typed unit of agent configuration.
//
// Experimental.
type Item struct {
	Kind Kind `json:"kind"`
	// Path is the source file, root-relative and slash separated: SKILL.md for a
	// skill.
	Path string `json:"path"`
	// Dir is the owning scope: the directory that holds the item's convention file
	// or directory.
	Dir string `json:"dir"`
	// Format is the convention the item was found in: claude, agents, codex,
	// cursor, copilot, gemini, kiro, windsurf and so on.
	Format string `json:"format"`
	// Override marks an override file, which precedes its siblings in its scope.
	Override    bool        `json:"override,omitempty"`
	Frontmatter Frontmatter `json:"frontmatter"`
	// Body is the text after the frontmatter; for a truncated file, what was read.
	Body string `json:"body"`
	// Hash is "sha256:" and the hex digest of the bytes read, "" when unreadable.
	Hash string `json:"hash,omitempty"`
	// Size is the size of the file in bytes, which exceeds the bytes read when
	// Problems holds ProblemTruncated.
	Size     int64     `json:"size"`
	Problems []Problem `json:"problems,omitempty"`
	Load     Load      `json:"load"`
}

// ScopeSummary lists what one directory holds.
//
// Experimental.
type ScopeSummary struct {
	Dir     string       `json:"dir"`
	Formats []string     `json:"formats"`
	Counts  map[Kind]int `json:"counts"`
}

// Stats count what a scan visited.
//
// Experimental.
type Stats struct {
	Entries int `json:"entries"`
	Files   int `json:"files"`
}

// Result is the outcome of a scan.
//
// Experimental.
type Result struct {
	// SchemaVersion is SchemaVersion: the major version of schema/content-scan.schema.json.
	SchemaVersion int `json:"schema_version"`
	// Items are ordered by scope depth, scope, kind and path.
	Items  []Item         `json:"items"`
	Scopes []ScopeSummary `json:"scopes"`
	// Truncated is true when a limit cut the result; Limits says which.
	Truncated bool       `json:"truncated"`
	Limits    []LimitHit `json:"limits,omitempty"`
	// Problems are the problems of the scan itself (an unreadable directory);
	// those of an item are on the item.
	Problems []Problem `json:"problems,omitempty"`
	Stats    Stats     `json:"stats"`
}

// Scan reads the agent configuration in ws: a directory, a tree in memory or a
// git snapshot. It never executes anything and never follows a symlink out of
// the root. The result is deterministic: two scans of equal trees are equal.
// The error is for a canceled context or invalid options; a problem with a file
// is a Problem.
//
// Experimental.
func Scan(ctx context.Context, ws airulez.Workspace, opts Options) (*Result, error) {
	if ws == nil {
		return nil, oops.Errorf("scan content: no workspace")
	}
	limits, err := opts.Limits.normalized()
	if err != nil {
		return nil, err
	}
	log := opts.Logger
	if log == nil {
		log = logger.Discard()
	}
	s := &scanner{ctx: ctx, ws: ws, opts: opts, limits: limits, log: log}
	return s.run()
}

type scanner struct {
	ctx    context.Context
	ws     airulez.Workspace
	opts   Options
	limits Limits
	log    airulez.Logger
	res    Result
	files  []string
	cache  map[string]*fileRead
	// bodyLine maps a file to the 0-based line its body starts at.
	bodyLine map[string]int
	// truncated holds the files read only up to MaxFileBytes, items and imports.
	truncated map[string]bool
	// refusedImports and refusedDeep count the imports MaxImports and
	// MaxImportDepth turned away.
	refusedImports, refusedDeep int
}

func (s *scanner) run() (*Result, error) {
	s.res = Result{SchemaVersion: SchemaVersion, Items: []Item{}, Scopes: []ScopeSummary{}}
	if err := s.walk(); err != nil {
		return nil, err
	}
	units, err := s.discover()
	if err != nil {
		return nil, err
	}
	if len(units) > s.limits.MaxItems {
		s.hit(LimitItems, int64(s.limits.MaxItems), len(units)-s.limits.MaxItems)
		units = units[:s.limits.MaxItems]
	}
	s.cache = map[string]*fileRead{}
	s.bodyLine = map[string]int{}
	s.truncated = map[string]bool{}
	for i := range units {
		if err := s.ctx.Err(); err != nil {
			return nil, oops.Wrapf(err, "scan content")
		}
		it, ok := s.readItem(units[i])
		if !ok {
			continue
		}
		if hasProblem(it.Problems, ProblemTruncated) {
			s.truncated[s.readFile(it.Path).final] = true
		}
		s.res.Items = append(s.res.Items, it)
	}
	s.resolveImports()
	if len(s.truncated) > 0 {
		s.hit(LimitFileBytes, s.limits.MaxFileBytes, len(s.truncated))
	}
	if s.refusedImports > 0 {
		s.hit(LimitImports, int64(s.limits.MaxImports), s.refusedImports)
	}
	if s.refusedDeep > 0 {
		s.hit(LimitImportDepth, int64(s.limits.MaxImportDepth), s.refusedDeep)
	}
	s.res.Scopes = summarize(s.res.Items)
	s.finish()
	return &s.res, nil
}

func (s *scanner) hit(limit Limit, maxValue int64, skipped int) {
	s.res.Truncated = true
	s.res.Limits = append(s.res.Limits, LimitHit{Limit: limit, Max: maxValue, Skipped: skipped})
}

// finish orders the outputs so the result does not depend on discovery order.
func (s *scanner) finish() {
	sort.SliceStable(s.res.Limits, func(i, j int) bool { return s.res.Limits[i].Limit < s.res.Limits[j].Limit })
	sort.SliceStable(s.res.Problems, func(i, j int) bool {
		a, b := s.res.Problems[i], s.res.Problems[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Code < b.Code
	})
}

func (l Limits) normalized() (Limits, error) {
	if l.MaxItems < 0 || l.MaxFileBytes < 0 || l.MaxDepth < 0 || l.MaxEntries < 0 || l.MaxImportDepth < 0 || l.MaxImports < 0 {
		return Limits{}, oops.Errorf("scan content: a limit is negative")
	}
	def := func(v, d int) int {
		if v == 0 {
			return d
		}
		return v
	}
	l.MaxItems = def(l.MaxItems, DefaultMaxItems)
	l.MaxDepth = def(l.MaxDepth, DefaultMaxDepth)
	l.MaxEntries = def(l.MaxEntries, DefaultMaxEntries)
	l.MaxImportDepth = def(l.MaxImportDepth, DefaultMaxImportDepth)
	l.MaxImports = def(l.MaxImports, DefaultMaxImports)
	if l.MaxFileBytes == 0 {
		l.MaxFileBytes = DefaultMaxFileBytes
	}
	return l, nil
}

func (s *scanner) presets() []string {
	if len(s.opts.Presets) > 0 {
		return s.opts.Presets
	}
	return config.IndividualPresetNames()
}

func hasProblem(ps []Problem, code ProblemCode) bool {
	for i := range ps {
		if ps[i].Code == code {
			return true
		}
	}
	return false
}

func summarize(items []Item) []ScopeSummary {
	byDir := map[string]*ScopeSummary{}
	formats := map[string]map[string]bool{}
	for i := range items {
		it := &items[i]
		sum := byDir[it.Dir]
		if sum == nil {
			sum = &ScopeSummary{Dir: it.Dir, Counts: map[Kind]int{}}
			byDir[it.Dir] = sum
			formats[it.Dir] = map[string]bool{}
		}
		sum.Counts[it.Kind]++
		formats[it.Dir][it.Format] = true
	}
	out := make([]ScopeSummary, 0, len(byDir))
	for dir, sum := range byDir {
		for f := range formats[dir] {
			sum.Formats = append(sum.Formats, f)
		}
		sort.Strings(sum.Formats)
		out = append(out, *sum)
	}
	sort.Slice(out, func(i, j int) bool {
		if di, dj := dirDepth(out[i].Dir), dirDepth(out[j].Dir); di != dj {
			return di < dj
		}
		return out[i].Dir < out[j].Dir
	})
	return out
}
