package importer

import (
	"bytes"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/internal/frontmatter"
	"github.com/Goldziher/ai-rulez/v5/internal/generator"
	"github.com/Goldziher/ai-rulez/v5/internal/lint"
	"github.com/Goldziher/ai-rulez/v5/internal/utils"
	"gopkg.in/yaml.v3"
)

const nativeName = "native"

var pointerOnly = regexp.MustCompile(`^@\S+$`)

type nativeImporter struct{}

func (nativeImporter) Name() string { return nativeName }

func (nativeImporter) Description() string {
	return "native tool files: CLAUDE.md, AGENTS.md, GEMINI.md, .cursor/rules, .github/instructions, .kiro/steering, .windsurf, .roo, .clinerules, skills, agents, commands and MCP files"
}

func (nativeImporter) Detect(fsys fs.FS) []string {
	r := newReader(fsys)
	var found []string
	for _, s := range nativeSources() {
		if _, ok := r.exists(s.Path); ok {
			found = append(found, s.Path)
		}
	}
	nested, _ := ConvertWalker().Find(fsys)
	for _, f := range nested {
		found = append(found, f.Path())
	}
	for _, m := range mcpFiles {
		if _, ok := r.exists(m.Path); ok {
			found = append(found, m.Path)
		}
	}
	for _, f := range nativeSettingsFiles {
		if _, ok := r.exists(f); ok {
			found = append(found, f)
		}
	}
	sort.Strings(found)
	return dedupeStrings(found)
}

func (n nativeImporter) Plan(fsys fs.FS, opt Options) (*Plan, error) {
	p := &Plan{}
	r := newReader(fsys)
	r.loadGeneratedManifests()
	sources := nativeSources()
	nested := nestedSourcePaths(sources)
	presetsSeen := map[string]bool{}

	onSkip := func(name, reason string) {
		p.add(newFinding(StatusDropped, name, "", "", reason))
	}
	for _, s := range sources {
		isDir, ok := r.exists(s.Path)
		if !ok {
			continue
		}
		if preset := s.impliedPreset(); preset != "" {
			presetsSeen[preset] = true
		}
		switch {
		case !isDir:
			n.importRootFile(p, r, s.Path, opt)
		case s.Kind == KindRule:
			n.importRules(p, r, s.Path, nested, onSkip)
		case s.Kind == KindSkill:
			n.importSkills(p, r, s.Path, opt, onSkip)
		case s.Kind == KindAgent, s.Kind == KindCommand:
			n.importFlat(p, r, s, onSkip)
		case s.Kind == KindContext:
			p.add(newFinding(StatusDropped, s.Path, "", "", "expected a file, found a directory"))
		}
	}
	n.importNested(p, r)
	importMCP(p, r)
	importClaudeSettings(p, r)
	importCursorPermissions(p, r)
	reportUnmappedPermissions(p, r)
	importNativeHooks(p, r)
	r.flushProblems(p)

	n.addLinkPresets(p, r, sources, presetsSeen)
	for preset := range presetsSeen {
		p.Presets = append(p.Presets, preset)
	}
	return p, nil
}

// linkTargetPresets names the preset that generates a root file several presets
// share, so a link onto it has a generated target.
var linkTargetPresets = map[string]string{"AGENTS.md": litCodex}

// addLinkPresets handles a root file that is a symlink onto another imported root
// file (CLAUDE.md -> AGENTS.md). The link itself is not imported, but generate
// refuses a link whose target is not a generated path, so the preset that writes
// the target is added (and the one the link name implies): the first generate then
// keeps the link, which points at generated content.
func (nativeImporter) addLinkPresets(p *Plan, r *reader, sources []nativeSource, seen map[string]bool) {
	rootFiles := map[string]nativeSource{}
	for _, s := range sources {
		if s.Kind == KindContext {
			rootFiles[s.Path] = s
		}
	}
	for _, s := range rootFiles {
		info, err := fs.Lstat(r.fsys, s.Path)
		if err != nil || info.Mode()&fs.ModeSymlink == 0 {
			continue
		}
		target, err := fs.ReadLink(r.fsys, s.Path)
		if err != nil {
			continue
		}
		target = path.Clean(target)
		preset, ok := linkTargetPresets[target]
		if _, isRoot := rootFiles[target]; !ok || !isRoot || strings.HasPrefix(target, "../") {
			continue
		}
		if _, regular := r.exists(target); !regular {
			continue
		}
		seen[preset] = true
		if own := s.impliedPreset(); own != "" {
			seen[own] = true
		}
		p.add(newFinding(StatusMapped, s.Path, "", "presets."+preset,
			"symlink to "+target+" (not imported); added the "+preset+" preset so generate writes "+target+" and keeps the link"))
	}
}

// nestedSourcePaths lists source directories that sit inside another source
// directory (.clinerules/workflows inside .clinerules), so the outer walk skips them.
func nestedSourcePaths(sources []nativeSource) map[string]bool {
	out := map[string]bool{}
	for _, s := range sources {
		out[s.Path] = true
	}
	return out
}

// isGenerated reports whether a file is ai-rulez output: its header (the first
// comment, after any frontmatter) is the generator's banner, or its frontmatter
// carries the freshness lines of generated files. A marker deeper in the file
// (documentation that quotes the header) does not count.
func isGenerated(file string, data []byte) bool {
	return generator.HasGeneratedBanner(file, data) || hasFreshnessLines(data)
}

// hasFreshnessLines reports whether the leading frontmatter holds a
// Content-Hash or Source-Hash comment line, as generated frontmatter does.
func hasFreshnessLines(data []byte) bool {
	if len(data) > freshnessScanLimit {
		data = data[:freshnessScanLimit]
	}
	block := frontmatter.Split(data)
	if !block.Present {
		return false
	}
	for _, line := range strings.Split(block.Raw, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if strings.HasPrefix(line, "# Content-Hash: ") || strings.HasPrefix(line, "# Source-Hash: ") {
			return true
		}
	}
	return false
}

// freshnessScanLimit bounds how much of a file the freshness check reads.
const freshnessScanLimit = 16 * 1024

// isGeneratedFile also consults the manifest of the last generate run.
func (r *reader) isGeneratedFile(file string, data []byte) bool {
	return r.generated[file] || isGenerated(file, data)
}

func (nativeImporter) readOrReport(p *Plan, r *reader, file string) ([]byte, bool) {
	data, err := r.read(file)
	if err != nil {
		reason := skipReason(err)
		if reason == "" {
			reason = "could not be read: " + err.Error()
		}
		p.add(newFinding(StatusDropped, file, "", "", reason))
		return nil, false
	}
	if r.isGeneratedFile(file, data) {
		p.add(newFinding(StatusDropped, file, "", "", "generated by ai-rulez; not imported as source"))
		return nil, false
	}
	return data, true
}

// unnamedLabel is what utils.SanitizeName returns when nothing usable is left,
// which is every name without an ASCII letter or digit (日本語, 規則).
const unnamedLabel = "unnamed"

// safeName sanitizes raw into an ai-rulez name. A name with nothing usable left
// gets a stable label derived from the original, so two such names stay
// distinct instead of colliding on "unnamed"; synthesized reports that.
func safeName(raw string) (name string, synthesized bool) {
	name = utils.SanitizeName(raw)
	if name == unnamedLabel && strings.ToLower(strings.TrimSpace(raw)) != unnamedLabel {
		return unnamedLabel + "-" + shortHash(raw), true
	}
	return name, false
}

func contextName(file string) string {
	name, _ := safeName(strings.TrimLeft(baseNoExt(file), "."))
	return name
}

func (n nativeImporter) importRootFile(p *Plan, r *reader, file string, opt Options) {
	data, ok := n.readOrReport(p, r, file)
	if !ok {
		return
	}
	text := normalizeText(string(data))
	if pointerOnly.MatchString(strings.TrimSpace(text)) {
		p.add(newFinding(StatusDropped, file, "", "", "only points at another file ("+strings.TrimSpace(text)+")"))
		p.Pointers = append(p.Pointers, file)
		return
	}
	if strings.TrimSpace(text) == "" {
		p.add(newFinding(StatusDropped, file, "", "", "file is empty"))
		return
	}
	text = n.nestRootKeys(p, file, text)
	name := contextName(file)
	if !opt.SplitHeadings {
		p.Items = append(p.Items, Item{Kind: KindContext, Name: name, Sources: []string{file}, Main: ensureNewline(text)})
		return
	}
	for _, sec := range splitH2(text) {
		secName := name
		if sec.headed {
			hdr, _ := safeName(sec.header)
			secName = name + "-" + hdr
		}
		body := sec.body
		if sec.headed {
			body = strings.TrimRight("## "+sec.header, " ") + "\n\n" + sec.body
		}
		p.Items = append(p.Items, Item{Kind: KindContext, Name: secName, Sources: []string{file}, Main: ensureNewline(body)})
	}
}

// importNested imports the instruction files of subdirectories (docs/AGENTS.md,
// services/api/CLAUDE.md) as context scoped to their directory (`<dir>/**`), unless
// their own frontmatter already scopes them. The walk is the one the agents source
// uses; a directory that is a project of its own is left to that project.
func (n nativeImporter) importNested(p *Plan, r *reader) {
	found, complete := ConvertWalker().Find(r.fsys)
	if !complete {
		p.add(newFinding(StatusUnsupported, "(project)", "", "",
			"stopped looking for nested instruction files: the project has more than a bounded number of entries"))
	}
	names := NestedNames(found)
	for _, f := range found {
		file := f.Path()
		data, ok := n.readOrReport(p, r, file)
		if !ok {
			continue
		}
		text := normalizeText(string(data))
		switch {
		case pointerOnly.MatchString(strings.TrimSpace(text)):
			p.add(newFinding(StatusDropped, file, "", "", "only points at another file ("+strings.TrimSpace(text)+")"))
			p.Pointers = append(p.Pointers, file)
		case strings.TrimSpace(text) == "":
			p.add(newFinding(StatusDropped, file, "", "", "file is empty"))
		default:
			text = scopeToDir(n.nestRootKeys(p, file, text), f.Dir)
			p.Items = append(p.Items, Item{Kind: KindContext, Name: names[f], Sources: []string{file}, Main: ensureNewline(text)})
		}
	}
}

// scopeToDir adds the glob `<dir>/**` to the frontmatter of text, creating the
// frontmatter when there is none. A file whose frontmatter already scopes it
// (globs or paths) keeps its own scope.
func scopeToDir(text, dir string) string {
	scope := "globs:\n  - " + "'" + strings.ReplaceAll(ScopeGlob(dir), "'", "''") + "'" + "\n"
	fm, body, has := splitFrontmatter(text)
	if !has {
		return "---\n" + scope + "---\n\n" + text
	}
	parsed, _ := parseFrontmatter(fm)
	if len(globList(parsed[litGlobs])) > 0 || len(globList(parsed[litPaths])) > 0 {
		return text
	}
	if rest := strings.Trim(dropEmptyScopeKeys(fm, parsed), "\n"); rest != "" {
		scope += rest + "\n"
	}
	return "---\n" + scope + "---\n" + body
}

// dropEmptyScopeKeys removes an empty `globs` or `paths` key from a frontmatter
// block, so the directory scope added in its place is not a duplicate key. A
// block that is not a plain YAML mapping, or has no such key, is returned as is.
func dropEmptyScopeKeys(fm string, parsed map[string]any) string {
	_, hasGlobs := parsed[litGlobs]
	_, hasPaths := parsed[litPaths]
	if !hasGlobs && !hasPaths {
		return fm
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(fm), &doc); err != nil || doc.Kind != yaml.DocumentNode ||
		len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return fm
	}
	root := doc.Content[0]
	var keep []*yaml.Node
	removed := map[*yaml.Node]bool{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if k := root.Content[i].Value; k == litGlobs || k == litPaths {
			markNodes(removed, root.Content[i], root.Content[i+1])
			continue
		}
		keep = append(keep, root.Content[i], root.Content[i+1])
	}
	for _, n := range keep {
		inlineAliases(n, removed)
	}
	root.Content = keep
	if len(keep) == 0 {
		return ""
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return fm
	}
	if err := enc.Close(); err != nil {
		return fm
	}
	return buf.String()
}

// markNodes adds every node of the given trees to set.
func markNodes(set map[*yaml.Node]bool, nodes ...*yaml.Node) {
	for _, n := range nodes {
		set[n] = true
		markNodes(set, n.Content...)
	}
}

// inlineAliases replaces each alias below n that refers to a removed node with
// a copy of the value it refers to, so the alias does not outlive its anchor.
func inlineAliases(n *yaml.Node, removed map[*yaml.Node]bool) {
	if n.Kind == yaml.AliasNode && removed[n.Alias] {
		*n = *detached(n.Alias, removed)
		return
	}
	for _, c := range n.Content {
		inlineAliases(c, removed)
	}
}

// detached deep-copies n without its anchor, inlining aliases to removed nodes.
func detached(n *yaml.Node, removed map[*yaml.Node]bool) *yaml.Node {
	if n.Kind == yaml.AliasNode && removed[n.Alias] {
		return detached(n.Alias, removed)
	}
	c := *n
	c.Anchor = ""
	c.Content = make([]*yaml.Node, len(n.Content))
	for i, child := range n.Content {
		c.Content[i] = detached(child, removed)
	}
	return &c
}

// nestRootKeys keeps a root file's frontmatter keys that no tool reads (title,
// applies_to, updated) under `metadata:` rather than at the top level, where the
// strict validator would report each one (AR303), and says so.
func (nativeImporter) nestRootKeys(p *Plan, file, text string) string {
	out, moved := nestUnknownKeys(text, lint.KnownContextKeys())
	if len(moved) > 0 {
		p.add(newFinding(StatusApproximated, file, "frontmatter", "",
			"frontmatter keys no tool reads were kept under metadata: "+strings.Join(moved, ", ")))
	}
	return out
}

type h2Section struct {
	header, body string
	headed       bool
}

func splitH2(text string) []h2Section {
	var out []h2Section
	lines := strings.Split(text, "\n")
	for _, section := range locateH2Sections(text) {
		body := strings.TrimSpace(strings.Join(lines[section.bodyStart:section.End], "\n"))
		out = append(out, h2Section{section.Header, body, section.bodyStart > section.Start})
	}
	return out
}

func normalizeText(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

func ensureNewline(s string) []byte {
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return []byte(s)
}

var itemSuffixes = []string{".instructions.md", ".prompt.md", ".agent.md", ".chatmode.md", ".context.md", ".memory.md", ".mdc", ".md", ".markdown"}

func isMarkdown(name string) bool {
	for _, s := range []string{".md", ".mdc", ".markdown"} {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

// itemName turns a path below a source directory into an item name:
// suffixes stripped, nested directories joined with a hyphen.
func itemName(rel string) (name string, synthesized bool) {
	dir, file := path.Split(rel)
	stem := baseNoExt(file, itemSuffixes...)
	full := strings.Trim(dir, "/")
	if full != "" {
		full += "-"
	}
	return safeName(strings.ReplaceAll(full+stem, "/", "-"))
}

func nameFinding(p *Plan, file string, kind Kind, name string, synthesized bool) {
	if synthesized {
		p.add(newFinding(StatusApproximated, file, litName, string(kind)+"s/"+name,
			"the name has no ASCII letters or digits; a stable name was derived from it"))
	}
}

func (n nativeImporter) importRules(p *Plan, r *reader, dir string, nested map[string]bool, onSkip func(string, string)) {
	cursor := strings.HasPrefix(dir, ".cursor")
	for _, rel := range r.walkFiles(dir, onSkip) {
		file := path.Join(dir, rel)
		if underNested(file, dir, nested) {
			continue
		}
		if !isMarkdown(rel) {
			p.add(newFinding(StatusUnsupported, file, "", "", "not a Markdown rule file"))
			continue
		}
		name, synth := itemName(rel)
		n.importRuleFile(p, r, file, name, synth, cursor)
	}
}

// importRuleFile imports one Markdown rule file under name; synth marks a name
// derived from a path with no usable ASCII (reported), and cursor is set for a
// .cursor rule whose frontmatter has .mdc semantics.
func (n nativeImporter) importRuleFile(p *Plan, r *reader, file, name string, synth, cursor bool) {
	data, ok := n.readOrReport(p, r, file)
	if !ok {
		return
	}
	nameFinding(p, file, KindRule, name, synth)
	fm, body, has := splitFrontmatter(string(data))
	var meta ruleFM
	if has {
		var found []Finding
		parsed, lenient := parseFrontmatter(fm)
		if lenient {
			p.add(newFinding(StatusApproximated, file, "frontmatter", "",
				"frontmatter is not valid YAML as written; it was read leniently, review the result"))
		}
		meta, found = translateRule(file, parsed, cursor)
		p.Findings = append(p.Findings, found...)
	} else if cursor {
		var found []Finding
		meta, found = translateRule(file, map[string]any{}, true)
		p.Findings = append(p.Findings, found...)
	}
	if strings.TrimSpace(body) == "" {
		p.add(newFinding(StatusDropped, file, "", "", "rule body is empty"))
		return
	}
	out, err := renderRule(meta, body)
	if err != nil {
		p.add(newFinding(StatusDropped, file, "", "", "frontmatter could not be written: "+err.Error()))
		return
	}
	p.Items = append(p.Items, Item{Kind: KindRule, Name: name, Sources: []string{file}, Main: out})
}

// underNested reports whether file lies below a source directory nested in dir.
func underNested(file, dir string, nested map[string]bool) bool {
	for np := range nested {
		if np != dir && strings.HasPrefix(np, dir+"/") && strings.HasPrefix(file, np+"/") {
			return true
		}
	}
	return false
}

func (n nativeImporter) importSkills(p *Plan, r *reader, dir string, opt Options, onSkip func(string, string)) {
	for _, e := range r.dirEntries(dir, onSkip) {
		if !e.IsDir() {
			continue
		}
		n.importSkillDir(p, r, path.Join(dir, e.Name()), e.Name(), opt, onSkip, nil)
	}
}

// importSkillDir imports one skill directory; rawName is the source name (the
// directory name, or a manifest key) the skill is named after. skipTop names
// top-level entries to leave out, which a tile uses when its SKILL.md sits at the
// tile root next to its own manifest and directories.
func (n nativeImporter) importSkillDir(p *Plan, r *reader, skillDir, rawName string, opt Options, onSkip func(string, string), skipTop map[string]bool) {
	skillFile := path.Join(skillDir, litSkillMD)
	if _, ok := r.exists(skillFile); !ok {
		return
	}
	if opt.SkipSkills[rawName] {
		p.add(newFinding(StatusDropped, skillDir, "", "", "tracked in skills-lock.json; imported as an installed skill"))
		return
	}
	data, ok := n.readOrReport(p, r, skillFile)
	if !ok {
		return
	}
	name, _ := safeName(rawName)
	if name != rawName {
		p.add(newFinding(StatusApproximated, skillDir, litName, "skills/"+name, "skill directory renamed to a valid name"))
	}
	text := reviewAuxFrontmatter(p, skillFile, normalizeText(string(data)))
	text = setFrontmatterName(text, name)
	it := Item{Kind: KindSkill, Name: name, Sources: []string{skillDir}, Main: ensureNewline(text)}
	for _, rel := range r.walkFiles(skillDir, onSkip) {
		if rel == litSkillMD || skipTop[topSegment(rel)] {
			continue
		}
		file := path.Join(skillDir, rel)
		res, err := r.read(file)
		if err != nil {
			p.add(newFinding(StatusDropped, file, "", "", skipReasonOr(err)))
			continue
		}
		if r.isGeneratedFile(file, res) {
			p.add(newFinding(StatusDropped, file, "", "", "generated by ai-rulez; not imported as source"))
			continue
		}
		it.Resources = append(it.Resources, File{Path: rel, Data: res, Exec: r.executable(file)})
	}
	p.Items = append(p.Items, it)
}

// topSegment is the first path segment of a slash-separated relative path.
func topSegment(rel string) string {
	if i := strings.IndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return rel
}

func skipReasonOr(err error) string {
	if reason := skipReason(err); reason != "" {
		return reason
	}
	return "could not be read: " + err.Error()
}

func (n nativeImporter) importFlat(p *Plan, r *reader, s nativeSource, onSkip func(string, string)) {
	for _, rel := range r.walkFiles(s.Path, onSkip) {
		file := path.Join(s.Path, rel)
		if !isMarkdown(rel) {
			p.add(newFinding(StatusUnsupported, file, "", "", "only Markdown "+string(s.Kind)+" files are imported"))
			continue
		}
		data, ok := n.readOrReport(p, r, file)
		if !ok {
			continue
		}
		name, synth := itemName(rel)
		nameFinding(p, file, s.Kind, name, synth)
		text := reviewAuxFrontmatter(p, file, normalizeText(string(data)))
		p.Items = append(p.Items, Item{Kind: s.Kind, Name: name, Sources: []string{file}, Main: ensureNewline(text)})
	}
}
