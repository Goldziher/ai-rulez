package lint

import (
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/internal/config"
)

// Document is one item held in memory: nothing about it is read from the disk.
type Document struct {
	// Kind is rule, context, skill, agent or command.
	Kind string
	// Name is the item's name; it defaults to the file name of Path without
	// its extension (the directory name for a SKILL.md or COMMAND.md).
	Name string
	// Path is the slash-separated path findings are reported under. It is a
	// label: no file need exist there.
	Path string
	// Content is the whole file, frontmatter included.
	Content string
}

// documentRoot is the virtual directory a document is checked in; findings are
// reported relative to it.
const documentRoot = "/ai-rulez-document"

// documentChecks are the item checks that read nothing but the item. The other
// registered checks resolve links, paths, names and hook scripts against the
// repository tree, or compare items with each other, and need a loaded project.
func documentChecks() map[string]bool {
	return map[string]bool{
		"checkFrontmatterMalformed": true,
		"checkFrontmatterValues":    true,
		"checkToolNames":            true,
		"checkAutoInvocation":       true,
		"checkBodyEmpty":            true,
		"checkDescriptionNearLimit": true,
		"checkReservedName":         true,
	}
}

// documentKinds lists the item kinds a Document may name.
func documentKinds() []string {
	return []string{kindRule, kindContext, kindSkill, kindAgent, kindCommand}
}

// CheckDocument runs the checks that need only one item on doc: the security
// family (AR0xx, every text scan), the shape of the markdown and its
// frontmatter, the description, the size budget, required metadata, the skill
// name and the frontmatter-level checks. It reads no file and starts no process.
// Checks that resolve references against the repository (links, paths, globs,
// named skills, hook scripts), compare items with each other, or need the
// project's configuration (delivery, lock, plugins, MCP) are not run: they need
// a loaded project and its tree.
//
// An inline ai-rulez-lint-ignore comment in the document is not honored: the
// author of the text must not be able to silence the check on their own content.
// lc supplies the [lint] settings (severities, budgets, allowed hosts, custom
// patterns); nil uses the defaults.
func CheckDocument(d Document, lc *config.LintConfig, opts ...Option) ([]Finding, error) {
	return checkDocumentIn(documentRoot, d, lc, opts...)
}

// checkDocumentIn is CheckDocument with the document placed under root, which
// must not change the findings.
func checkDocumentIn(root string, d Document, lc *config.LintConfig, opts ...Option) ([]Finding, error) {
	if err := validateDocument(&d); err != nil {
		return nil, err
	}
	abs := filepath.Join(root, filepath.FromSlash(d.Path))
	cfg := &config.Config{}
	if lc != nil {
		cfg.Lint = lc
	}
	r, err := newRunner(cfg, &Tree{}, Options{Cwd: root})
	if err != nil {
		return nil, err
	}
	r.noInlineIgnore = true
	r.inMemory = true
	for _, opt := range opts {
		opt(r)
	}
	if lc != nil {
		r.lc = *lc
	}
	r.resolveSettings()
	r.selectAnalyzers(Options{})
	it := documentItem(&d, abs)
	r.checkDocumentItem(&it, d.Content)
	sort.SliceStable(r.findings, func(i, j int) bool {
		a, b := r.findings[i], r.findings[j]
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Code < b.Code
	})
	assignIdentityReading(r.findings, nil, root, func(string) []string { return splitLines(d.Content) })
	for i := range r.findings {
		r.findings[i].Root = ""
		r.findings[i].meta().Item = &ItemRef{Kind: d.Kind, Name: it.nameOrID()}
		if fix := r.findings[i].Meta.Fix; fix != nil {
			for j := range fix.Edits {
				fix.Edits[j].Path = d.Path
			}
		}
	}
	return r.findings, nil
}

// validateDocument checks the kind and path and fills the defaults.
func validateDocument(d *Document) error {
	if !slices.Contains(documentKinds(), d.Kind) {
		return oops.Errorf("unknown document kind %q (want one of %s)", d.Kind, strings.Join(documentKinds(), ", "))
	}
	p := path.Clean(strings.ReplaceAll(d.Path, `\`, "/"))
	if d.Path == "" || p == "." || path.IsAbs(p) || p == ".." || strings.HasPrefix(p, "../") {
		return oops.Errorf("document path %q must be a non-empty relative slash path inside the project", d.Path)
	}
	d.Path = p
	if d.Name == "" {
		d.Name = documentName(p)
	}
	return nil
}

// documentName derives an item name from its path: the directory of a SKILL.md
// or COMMAND.md, else the file name without its extension.
func documentName(p string) string {
	base := path.Base(p)
	stem := strings.TrimSuffix(base, path.Ext(base))
	if strings.EqualFold(stem, "SKILL") || strings.EqualFold(stem, "COMMAND") {
		if dir := path.Base(path.Dir(p)); dir != "." {
			return dir
		}
	}
	return stem
}

// documentItem is the item a document stands for.
func documentItem(d *Document, abs string) item {
	meta, body, malformed := config.ParseFrontmatterChecked(d.Content)
	return item{kind: d.Kind, abs: abs, owned: true, cf: config.ContentFile{
		Name: d.Name, Path: abs, Content: body, Metadata: meta, MalformedFrontmatter: malformed,
	}}
}

// nameOrID is the item's name.
func (it *item) nameOrID() string { return itemID(it.kind, it.cf) }

// checkDocumentItem runs the item-local units on one item whose text is raw.
func (r *runner) checkDocumentItem(it *item, raw string) {
	d := parseDoc(raw)
	r.docs[it.abs] = d
	fm := parseFrontmatterDoc(d)
	r.unit(unitOf("security-scan", AnalyzerSecurity), func() { r.securityScan(it.abs, raw) })
	r.unit(unitOf("markdown-shape", AnalyzerDescriptions), func() { r.checkMarkdownShape(it, d, raw) })
	r.unit(unitOf("frontmatter-keys", AnalyzerReferences), func() { r.checkFrontmatterKeys(it, fm) })
	r.unit(unitOf("typed-metadata", AnalyzerMetadata), func() { r.checkTypedMetadata(it, fm) })
	r.unit(unitOf("superseded", AnalyzerMetadata), func() { r.checkSuperseded(it, fm) })
	r.unit(unitOf("tool-breadth", AnalyzerSecurity), func() { r.checkToolBreadth(it, fm) })
	r.unit(unitOf("description", AnalyzerDescriptions), func() { r.checkDescription(it, d) })
	r.unit(unitOf("budget", AnalyzerBudgets), func() { r.checkBudget(it, raw) })
	r.unit(unitOf("required-metadata", AnalyzerMetadata), func() { r.checkRequiredMetadata(it, d, fm) })
	r.unit(unitOf("skill-name", AnalyzerDescriptions), func() { r.checkSkillName(it, d) })
	docChecks := documentChecks()
	for _, c := range ruleTables().itemChecks {
		if docChecks[c.unit.name] {
			r.unit(c.unit, func() { c.fn(r, it, d, fm) })
		}
	}
}
