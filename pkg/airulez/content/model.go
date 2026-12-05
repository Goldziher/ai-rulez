package content

import (
	"path"
	"sort"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/internal/pathglob"
	"github.com/Goldziher/ai-rulez/v5/internal/repoindex"
)

// Kind is what an item is.
//
// Experimental.
type Kind string

// The item kinds.
const (
	// KindInstruction is a file of instructions for a directory: AGENTS.md,
	// CLAUDE.md, GEMINI.md, .github/copilot-instructions.md and the like.
	KindInstruction Kind = "instruction"
	// KindRule is one rule file, scoped by globs or applied always.
	KindRule Kind = "rule"
	// KindSkill is a skill directory, marked by its SKILL.md.
	KindSkill Kind = "skill"
	// KindAgent is a named sub-agent definition.
	KindAgent Kind = "agent"
	// KindCommand is a command or prompt invoked by name.
	KindCommand Kind = "command"
	// KindCheck is a code-review check, or a review instruction file.
	KindCheck Kind = "check"
)

// ScopeKind says how an item's scope is bounded.
//
// Experimental.
type ScopeKind string

// The scope kinds.
const (
	// ScopeRoot is the whole repository.
	ScopeRoot ScopeKind = "root"
	// ScopeSubtree is a directory and everything below it.
	ScopeSubtree ScopeKind = "subtree"
	// ScopeGlobs is the files below a directory that match a glob list.
	ScopeGlobs ScopeKind = "globs"
)

// Scope is where an item applies.
//
// Experimental.
type Scope struct {
	Kind ScopeKind `json:"kind"`
	// Dir is the owning directory, "." for the repository root.
	Dir string `json:"dir"`
	// Globs are relative to Dir; set for ScopeGlobs only.
	Globs []string `json:"globs,omitempty"`
}

// RootDir is the directory of the repository root.
const RootDir = repoindex.RootScope

// NewScope returns the scope of an item owned by dir and restricted to globs: a
// glob list when there are globs, else the root for ".", else the subtree.
//
// Experimental.
func NewScope(dir string, globs []string) Scope {
	switch {
	case len(globs) > 0:
		return Scope{Kind: ScopeGlobs, Dir: dir, Globs: append([]string(nil), globs...)}
	case dir == RootDir:
		return Scope{Kind: ScopeRoot, Dir: RootDir}
	default:
		return Scope{Kind: ScopeSubtree, Dir: dir}
	}
}

// Contains reports whether the slash-separated, root-relative file path rel lies
// in the scope: below Dir, and for a glob list matching one of its globs
// (relative to Dir). A glob that cannot be compiled matches nothing.
//
// Experimental.
func (s Scope) Contains(rel string) bool {
	below := rel
	if s.Dir != RootDir {
		var ok bool
		if below, ok = strings.CutPrefix(rel, s.Dir+"/"); !ok {
			return false
		}
	}
	if s.Kind != ScopeGlobs {
		return true
	}
	for _, g := range s.Globs {
		if m, ok := pathglob.New(g); ok && m.Match(below) {
			return true
		}
	}
	return false
}

// Activation says when an item applies within its scope.
//
// Experimental.
type Activation string

// The activations.
const (
	// ActivationAlways applies wherever its scope applies.
	ActivationAlways Activation = "always"
	// ActivationGlob applies to the files matching its scope's globs.
	ActivationGlob Activation = "glob"
	// ActivationSelected is offered by name and description; its body is loaded
	// on demand.
	ActivationSelected Activation = "selected"
	// ActivationManual is never loaded automatically.
	ActivationManual Activation = "manual"
)

// Note is information about how a format's native behavior relates to the
// model. A note never changes resolution.
//
// Experimental.
type Note struct {
	// Code is a stable identifier of the kind of note.
	Code string `json:"code"`
	// Field is the native key the note concerns, if any.
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

// Load is the generic load model of one item.
//
// Experimental.
type Load struct {
	// Name is the item's name: the frontmatter name of a skill or agent, else
	// derived from its file name.
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	Scope       Scope      `json:"scope"`
	Activation  Activation `json:"activation"`
	// Exclusions name the agents the item must not apply to.
	Exclusions []string `json:"exclusions,omitempty"`
	// Imports are the files the item's body imports, resolved.
	Imports []Import `json:"imports,omitempty"`
	// Unmapped lists the frontmatter keys that have no field in the model, sorted.
	// They stay in Item.Frontmatter.
	Unmapped []string `json:"unmapped,omitempty"`
	Notes    []Note   `json:"notes,omitempty"`
}

// ImportStatus is the outcome of resolving one import.
//
// Experimental.
type ImportStatus string

// The import outcomes.
const (
	// ImportResolved is a target that was read.
	ImportResolved ImportStatus = "resolved"
	// ImportMissing is a target that does not exist.
	ImportMissing ImportStatus = "missing"
	// ImportUnreadable is a target that exists but cannot be read as a file.
	ImportUnreadable ImportStatus = "unreadable"
	// ImportOutside is an absolute or home path, a path that leaves the root, or a
	// symlink that does.
	ImportOutside ImportStatus = "outside_root"
	// ImportCycle is a target already on the chain of imports that led to it.
	ImportCycle ImportStatus = "cycle"
	// ImportTooDeep is a target beyond Limits.MaxImportDepth.
	ImportTooDeep ImportStatus = "too_deep"
	// ImportLimit is a target beyond Limits.MaxImports for the item.
	ImportLimit ImportStatus = "limit"
)

// Import is one `@path` reference in an item's body.
//
// Experimental.
type Import struct {
	// Ref is the path as written.
	Ref string `json:"ref"`
	// Line is the 1-based line of the reference within the file that holds it.
	Line int `json:"line"`
	// From is the file that holds the reference.
	From string `json:"from"`
	// Path is the resolved root-relative path; empty when it does not resolve.
	Path   string       `json:"path,omitempty"`
	Status ImportStatus `json:"status"`
	// Detail says why a target did not resolve.
	Detail string `json:"detail,omitempty"`
	// Hash is the digest of the bytes read; Size is the size of the whole file.
	// They differ in extent when Truncated is set.
	Hash string `json:"hash,omitempty"`
	Size int64  `json:"size,omitempty"`
	// Truncated is set when the file is longer than Limits.MaxFileBytes and Hash
	// covers only the bytes read.
	Truncated bool `json:"truncated,omitempty"`
	// Imports are the imports of the imported file.
	Imports []Import `json:"imports,omitempty"`
}

// Compare orders two items that apply at the same path: the nearer scope (the
// deeper directory) first, then an override file before its siblings, then by
// source path. It returns a negative number when a comes first.
//
// Experimental.
func Compare(a, b Item) int {
	if da, db := dirDepth(a.Load.Scope.Dir), dirDepth(b.Load.Scope.Dir); da != db {
		return db - da
	}
	if a.Override != b.Override {
		if a.Override {
			return -1
		}
		return 1
	}
	return strings.Compare(a.Path, b.Path)
}

// Precedence returns a copy of items in precedence order (see Compare). Items
// with the same scope depth keep a total order by Dir then Path, so the result
// does not depend on the order of the input.
//
// Experimental.
func Precedence(items []Item) []Item {
	out := append([]Item(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		if c := Compare(out[i], out[j]); c != 0 {
			return c < 0
		}
		return out[i].Load.Scope.Dir < out[j].Load.Scope.Dir
	})
	return out
}

func dirDepth(dir string) int {
	if dir == RootDir || dir == "" {
		return 0
	}
	return strings.Count(path.Clean(dir), "/") + 1
}
