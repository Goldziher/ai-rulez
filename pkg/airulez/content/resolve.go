package content

import (
	"slices"
	"sort"
	"strings"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/internal/pathglob"
)

// EntryReason says why an entry of a Context applies to the path.
//
// Experimental.
type EntryReason string

// The reasons an entry applies.
const (
	// ReasonAncestor is an instruction file whose scope holds the path: the
	// repository root, or a directory above the path.
	ReasonAncestor EntryReason = "ancestor"
	// ReasonGlob is a glob-scoped rule or check whose glob matches the path; the
	// glob is in Entry.Glob.
	ReasonGlob EntryReason = "glob"
	// ReasonAlways is an item of activation always, in scope, that is not an
	// instruction file.
	ReasonAlways EntryReason = "always"
	// ReasonIndex is an item offered by name and description (activation selected)
	// whose scope holds the path: its body is loaded on demand.
	ReasonIndex EntryReason = "index"
	// ReasonImport is a file pulled in by the `@path` import of a loaded item or of
	// another imported file; Entry.Of names the file that holds the import.
	ReasonImport EntryReason = "import-of"
	// ReasonReferenced is a skill named by the `skills` list of an applied item;
	// Entry.Of names that item.
	ReasonReferenced EntryReason = "referenced-by"
)

// ExclusionReason says why an item or import that was considered is not part of
// a Context.
//
// Experimental.
type ExclusionReason string

// The reasons an item is excluded.
const (
	// ExcludedOverridden is an instruction replaced by an override file of the same
	// format in the same directory; Exclusion.By names the override.
	ExcludedOverridden ExclusionReason = "overridden-by"
	// ExcludedAgent is an item that must not apply to the agent of the request;
	// Exclusion.By names the agent.
	ExcludedAgent ExclusionReason = "excluded-for"
	// ExcludedManual is an item of activation manual: never loaded automatically.
	ExcludedManual ExclusionReason = "manual"
	// ExcludedOutOfScope is an item in a directory above the path whose glob list
	// does not match the path.
	ExcludedOutOfScope ExclusionReason = "out-of-scope"
	// ExcludedUnresolvedImport is an import that did not resolve: missing,
	// unreadable, outside the root, too deep or beyond the per-item limit.
	ExcludedUnresolvedImport ExclusionReason = "unresolved-import"
	// ExcludedCyclicImport is an import of a file already on its own import chain.
	ExcludedCyclicImport ExclusionReason = "cyclic-import"
	// ExcludedUnresolvedReference is a skill name that no skill in scope carries.
	ExcludedUnresolvedReference ExclusionReason = "unresolved-reference"
	// ExcludedLimit is an entry cut by ResolveOptions.MaxEntries or MaxBytes.
	ExcludedLimit ExclusionReason = "limit-reached"
)

// Entry is one thing that applies to the path.
//
// Experimental.
type Entry struct {
	Reason EntryReason `json:"reason"`
	// Kind is the kind of the item; for an imported file, the kind of the item
	// that imports it.
	Kind Kind `json:"kind"`
	// Path is the source file: the item's, or the imported file's.
	Path string `json:"path"`
	// Name and Description are those of the item; empty for an imported file.
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	// Glob is the glob of the item's scope that matched the path, for ReasonGlob.
	Glob string `json:"glob,omitempty"`
	// Of is the file that holds the import (ReasonImport) or the item that names
	// the skill (ReasonReferenced).
	Of string `json:"of,omitempty"`
	// Bytes is what the entry costs against ResolveOptions.MaxBytes: the size of
	// the body or imported file, or of the name and description for an index
	// entry.
	Bytes int `json:"bytes"`
	// Item is the item behind the entry: for an imported file, the item at the root
	// of the import chain. It points into the Result the Context was resolved
	// from and must not be modified.
	Item *Item `json:"-"`
	// Import is the import that pulled the file in, for ReasonImport.
	Import *Import `json:"import,omitempty"`
	// Notes are the item's format notes, copied for information; they never change
	// the resolution.
	Notes []Note `json:"notes,omitempty"`
}

// Exclusion is something that was considered and is not part of the Context.
//
// Experimental.
type Exclusion struct {
	Reason ExclusionReason `json:"reason"`
	// Path is the source file of the item or import, or the name of an unresolved
	// skill reference.
	Path string `json:"path"`
	// By names what caused the exclusion: the overriding file, the agent, or the
	// file that holds the import or the skill reference.
	By     string `json:"by,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Item is the item concerned: for an import, the item at the root of the chain;
	// nil for an unresolved skill reference.
	Item *Item `json:"-"`
	// Import is the import that did not load, for the import reasons.
	Import *Import `json:"import,omitempty"`
}

// Context is the effective context of one repository-relative path.
//
// Experimental.
type Context struct {
	// SchemaVersion is SchemaVersion: the major version of schema/content-resolve.schema.json.
	SchemaVersion int    `json:"schema_version"`
	Path          string `json:"path"`
	// Agent is the agent the Context was resolved for, if any.
	Agent string `json:"agent,omitempty"`
	// Entries are what applies, in load order: by the precedence of Compare, each
	// item followed by the files it imports, then the referenced skills.
	Entries []Entry `json:"entries"`
	// Exclusions are what was considered and not loaded, in the order met.
	Exclusions []Exclusion `json:"exclusions,omitempty"`
	// Truncated is set when MaxEntries or MaxBytes cut the entries; every cut
	// entry is in Exclusions with ExcludedLimit.
	Truncated bool `json:"truncated,omitempty"`
	// Bytes is the sum of the cost of Entries.
	Bytes int `json:"bytes"`
}

// ResolveOptions configure Resolve and ResolveAll.
//
// Experimental.
type ResolveOptions struct {
	// Agent names the agent the context is for. An item that excludes it is
	// listed as excluded; with no agent no exclusion applies.
	Agent string
	// MaxEntries caps the entries; 0 means no cap.
	MaxEntries int
	// MaxBytes caps the sum of Entry.Bytes; 0 means no cap.
	MaxBytes int
	// Kinds limits the context to items of these kinds; empty means every kind.
	// Imports follow the kind of the item that imports them. The filter narrows the
	// question: an item of another kind is not considered, so it is not an
	// exclusion.
	Kinds []Kind
}

// Resolve returns the effective context of the repository-relative, slash
// separated path in res: the items that apply, in the load order of Compare,
// each with the reason it applies, and the items considered and left out, each
// with the reason. It is pure: the same Result and path give the same Context,
// and res is not modified.
//
// Experimental.
func Resolve(res *Result, path string, opts ResolveOptions) (*Context, error) {
	ctxs, err := ResolveAll(res, []string{path}, opts)
	if err != nil {
		return nil, err
	}
	return ctxs[0], nil
}

// ResolveAll resolves every path against one index of res's scopes and returns the
// contexts in the order of paths; each equals the result of Resolve for its path.
// A path that is not valid fails the whole call.
//
// Experimental.
func ResolveAll(res *Result, paths []string, opts ResolveOptions) ([]*Context, error) {
	if res == nil {
		return nil, oops.Errorf("resolve content: nil result")
	}
	if opts.MaxEntries < 0 || opts.MaxBytes < 0 {
		return nil, oops.Errorf("resolve content: caps must not be negative")
	}
	for _, p := range paths {
		if err := validatePath(p); err != nil {
			return nil, err
		}
	}
	ix := newScopeIndex(res)
	done := make(map[string]*Context, len(paths))
	out := make([]*Context, len(paths))
	for i, p := range paths {
		if _, ok := done[p]; !ok {
			done[p] = ix.resolve(p, opts)
		}
		out[i] = done[p]
	}
	return out, nil
}

// validatePath refuses anything but a clean, relative, slash-separated file path.
func validatePath(p string) error {
	switch {
	case p == "":
		return oops.Errorf("resolve content: empty path")
	case strings.HasPrefix(p, "/") || (len(p) > 1 && p[1] == ':'):
		return oops.Errorf("resolve content: %q is absolute; use a repository-relative path", p)
	case strings.ContainsAny(p, "\\\x00"):
		return oops.Errorf("resolve content: %q has a backslash or NUL; use slash separators", p)
	}
	for seg := range strings.SplitSeq(p, "/") {
		switch seg {
		case "..":
			return oops.Errorf("resolve content: %q leaves the repository root", p)
		case "", ".":
			return oops.Errorf("resolve content: %q is not clean: empty or . segment", p)
		}
	}
	return nil
}

// scopeIndex holds the items of a Result by owning directory and the skills by
// name, each list in precedence order, so a path is resolved by walking its
// ancestor directories.
type scopeIndex struct {
	res    *Result
	byDir  map[string][]int
	skills map[string][]int
}

func newScopeIndex(res *Result) *scopeIndex {
	ix := &scopeIndex{res: res, byDir: map[string][]int{}, skills: map[string][]int{}}
	for i := range res.Items {
		it := &res.Items[i]
		dir := it.Load.Scope.Dir
		ix.byDir[dir] = append(ix.byDir[dir], i)
		if it.Kind == KindSkill {
			ix.skills[it.Load.Name] = append(ix.skills[it.Load.Name], i)
		}
	}
	for _, list := range ix.byDir {
		ix.sortList(list)
	}
	for _, list := range ix.skills {
		ix.sortList(list)
	}
	return ix
}

func (ix *scopeIndex) sortList(list []int) {
	sort.SliceStable(list, func(a, b int) bool {
		x, y := &ix.res.Items[list[a]], &ix.res.Items[list[b]]
		if c := Compare(*x, *y); c != 0 {
			return c < 0
		}
		return list[a] < list[b]
	})
}

// candidates lists the items whose owning directory is an ancestor of rel (or the
// root), nearest directory first.
func (ix *scopeIndex) candidates(rel string) []int {
	var dirs []string
	for dir := rel; ; {
		i := strings.LastIndexByte(dir, '/')
		if i < 0 {
			break
		}
		dir = dir[:i]
		dirs = append(dirs, dir)
	}
	dirs = append(dirs, RootDir)
	var out []int
	for _, d := range dirs {
		out = append(out, ix.byDir[d]...)
	}
	return out
}

// resolution is the state of resolving one path.
type resolution struct {
	ix    *scopeIndex
	rel   string
	opts  ResolveOptions
	ctx   *Context
	items []*Item
}

func (ix *scopeIndex) resolve(rel string, opts ResolveOptions) *Context {
	r := &resolution{ix: ix, rel: rel, opts: opts, ctx: &Context{SchemaVersion: SchemaVersion, Path: rel, Agent: opts.Agent}}
	r.ctx.Entries = []Entry{}
	cands := ix.candidates(rel)
	overrides := overrideSet(ix.res.Items, cands)
	for _, i := range cands {
		it := &ix.res.Items[i]
		if len(opts.Kinds) > 0 && !slices.Contains(opts.Kinds, it.Kind) {
			continue
		}
		r.consider(it, overrides)
	}
	r.referenced()
	r.applyLimits()
	return r.ctx
}

// consider applies the rules to one candidate item, in order: scope, agent,
// override, activation.
func (r *resolution) consider(it *Item, overrides map[overrideKey]string) {
	switch {
	case !it.Load.Scope.Contains(r.rel):
		r.exclude(Exclusion{Reason: ExcludedOutOfScope, Path: it.Path, Item: it,
			Detail: "no glob of the scope matches the path"})
	case r.excludedFor(it):
		r.exclude(Exclusion{Reason: ExcludedAgent, Path: it.Path, By: r.opts.Agent, Item: it})
	case overridden(it, overrides) != "":
		r.exclude(Exclusion{Reason: ExcludedOverridden, Path: it.Path, By: overridden(it, overrides), Item: it})
	case it.Load.Activation == ActivationManual:
		r.exclude(Exclusion{Reason: ExcludedManual, Path: it.Path, Item: it,
			Detail: "activation is manual"})
	default:
		r.load(it)
	}
}

func (r *resolution) excludedFor(it *Item) bool {
	return r.opts.Agent != "" && slices.ContainsFunc(it.Load.Exclusions, func(a string) bool {
		return strings.EqualFold(a, r.opts.Agent)
	})
}

// load adds the item and, for an applied one, the files it imports.
func (r *resolution) load(it *Item) {
	e := Entry{Kind: it.Kind, Path: it.Path, Name: it.Load.Name, Description: it.Load.Description,
		Item: it, Notes: slices.Clone(it.Load.Notes)}
	switch {
	case it.Load.Activation == ActivationSelected:
		e.Reason = ReasonIndex
		e.Bytes = len(it.Load.Name) + len(it.Load.Description)
	case it.Load.Scope.Kind == ScopeGlobs:
		e.Reason, e.Bytes, e.Glob = ReasonGlob, len(it.Body), matchedGlob(it.Load.Scope, r.rel)
	case it.Kind == KindInstruction:
		e.Reason, e.Bytes = ReasonAncestor, len(it.Body)
	default:
		e.Reason, e.Bytes = ReasonAlways, len(it.Body)
	}
	r.ctx.Entries = append(r.ctx.Entries, e)
	r.items = append(r.items, it)
	if e.Reason != ReasonIndex {
		r.imports(it, it.Load.Imports)
	}
}

// imports lists the imports of an applied item depth first, each resolved file as
// an entry and each one that did not resolve as an exclusion.
func (r *resolution) imports(root *Item, imports []Import) {
	for i := range imports {
		im := &imports[i]
		switch im.Status {
		case ImportResolved:
			r.ctx.Entries = append(r.ctx.Entries, Entry{Reason: ReasonImport, Kind: root.Kind, Path: im.Path,
				Of: im.From, Bytes: int(im.Size), Item: root, Import: im, Notes: slices.Clone(root.Load.Notes)})
			r.imports(root, im.Imports)
		case ImportCycle:
			r.exclude(Exclusion{Reason: ExcludedCyclicImport, Path: im.Ref, By: im.From, Item: root, Import: im, Detail: im.Detail})
		default:
			r.exclude(Exclusion{Reason: ExcludedUnresolvedImport, Path: im.Ref, By: im.From, Item: root, Import: im,
				Detail: string(im.Status) + ": " + im.Detail})
		}
	}
}

// referenced adds the skills named by the `skills` list of the items applied so
// far. A named skill loads when a skill of that name is in scope for the path and
// not excluded for the agent, even when its activation is manual; one level only,
// since a skill's own references are not followed.
func (r *resolution) referenced() {
	seen := map[string]bool{}
	for _, from := range r.items {
		for _, name := range referencedSkills(from) {
			if seen[name] {
				continue
			}
			seen[name] = true
			r.reference(from, name)
		}
	}
}

func (r *resolution) reference(from *Item, name string) {
	for _, j := range r.ix.skills[name] {
		sk := &r.ix.res.Items[j]
		if !sk.Load.Scope.Contains(r.rel) || r.excludedFor(sk) {
			continue
		}
		r.ctx.Entries = append(r.ctx.Entries, Entry{Reason: ReasonReferenced, Kind: sk.Kind, Path: sk.Path,
			Name: sk.Load.Name, Description: sk.Load.Description, Of: from.Path, Bytes: len(sk.Body),
			Item: sk, Notes: slices.Clone(sk.Load.Notes)})
		return
	}
	r.exclude(Exclusion{Reason: ExcludedUnresolvedReference, Path: name, By: from.Path,
		Detail: "no skill of that name is in scope for the path"})
}

func (r *resolution) exclude(x Exclusion) { r.ctx.Exclusions = append(r.ctx.Exclusions, x) }

// applyLimits keeps the longest prefix of entries within the caps and lists the
// rest as excluded.
func (r *resolution) applyLimits() {
	keep, bytes := 0, 0
	for i := range r.ctx.Entries {
		e := &r.ctx.Entries[i]
		if (r.opts.MaxEntries > 0 && keep >= r.opts.MaxEntries) || (r.opts.MaxBytes > 0 && bytes+e.Bytes > r.opts.MaxBytes) {
			break
		}
		keep++
		bytes += e.Bytes
	}
	r.ctx.Bytes = bytes
	if keep == len(r.ctx.Entries) {
		return
	}
	r.ctx.Truncated = true
	for i := keep; i < len(r.ctx.Entries); i++ {
		e := &r.ctx.Entries[i]
		r.exclude(Exclusion{Reason: ExcludedLimit, Path: e.Path, By: e.Of, Item: e.Item, Import: e.Import,
			Detail: "cut by MaxEntries or MaxBytes after " + string(e.Reason)})
	}
	r.ctx.Entries = r.ctx.Entries[:keep]
}

// overrideKey identifies the instructions an override file replaces: those of
// its directory and format.
type overrideKey struct {
	dir, format string
}

func overrideSet(items []Item, cands []int) map[overrideKey]string {
	out := map[overrideKey]string{}
	for _, i := range cands {
		it := &items[i]
		if it.Override && it.Kind == KindInstruction {
			k := overrideKey{it.Load.Scope.Dir, it.Format}
			if _, ok := out[k]; !ok {
				out[k] = it.Path
			}
		}
	}
	return out
}

// overridden returns the path of the override that replaces it, "" when none.
func overridden(it *Item, overrides map[overrideKey]string) string {
	if it.Override || it.Kind != KindInstruction {
		return ""
	}
	return overrides[overrideKey{it.Load.Scope.Dir, it.Format}]
}

// matchedGlob returns the first glob of the scope that matches rel.
func matchedGlob(s Scope, rel string) string {
	below := rel
	if s.Dir != RootDir {
		below = strings.TrimPrefix(rel, s.Dir+"/")
	}
	for _, g := range s.Globs {
		if m, ok := pathglob.New(g); ok && m.Match(below) {
			return g
		}
	}
	return ""
}

// referencedSkills lists the skill names in the `skills` frontmatter key of an
// item: a list, or a comma separated string.
func referencedSkills(it *Item) []string {
	switch v := it.Frontmatter.Fields["skills"].(type) {
	case string:
		var out []string
		for name := range strings.SplitSeq(v, ",") {
			if name = strings.TrimSpace(name); name != "" {
				out = append(out, name)
			}
		}
		return out
	case []any:
		var out []string
		for _, e := range v {
			if name, ok := e.(string); ok && strings.TrimSpace(name) != "" {
				out = append(out, strings.TrimSpace(name))
			}
		}
		return out
	}
	return nil
}
