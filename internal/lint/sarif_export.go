package lint

import (
	"io"
	"sort"
	"strings"

	"github.com/owenrumney/go-sarif/v3/pkg/report/v210/sarif"

	"github.com/Goldziher/ai-rulez/v5/internal/sarifout"
)

// SARIF 2.1.0 output of the unified report. Rule ids are the AR codes, artifact
// locations are relative to the repository root (uriBaseId %SRCROOT%), and every
// result carries a partialFingerprint that does not depend on the line number, so
// code scanning keeps tracking an alert after the file is edited above it.

const (
	sarifFingerprint = "aiRulezFingerprint/v1"
	toolName         = "ai-rulez"
	toolInfoURI      = sarifout.InformURI
	// analyzerTaxonomy names the taxonomy of the check families.
	analyzerTaxonomy = "ai-rulez-analyzers"
	// Rule ids of the scan problems, which are not AR codes.
	ruleScanUnreadable = "ai-rulez/scan-unreadable"
	ruleScanNotLinted  = "ai-rulez/scan-not-linted"
	ruleScanTruncated  = "ai-rulez/scan-truncated"
	// Baseline states of a result.
	baselineNew       = "new"
	baselineUnchanged = "unchanged"
	baselineAbsent    = "absent"
)

// SARIFOptions tunes the SARIF document of a report.
type SARIFOptions struct {
	// Version is the ai-rulez release; it may be empty.
	Version string
	// RootURI is the file URI of the repository root. When set it becomes the
	// value of %SRCROOT% and the invocation's working directory; when empty the
	// document names no machine-specific path and stays byte-identical across
	// checkouts.
	RootURI string
}

// sarifLevel maps a severity to a SARIF result level.
func sarifLevel(s Severity) string { return sarifout.Level(string(s)) }

// securitySeverity is the CVSS-like score GitHub code scanning reads from the
// security-severity property to rank an alert (>=7 high, 4-6.9 medium, <4 low).
func securitySeverity(s Severity) string {
	switch s {
	case SeverityError:
		return "8.0"
	case SeverityWarning:
		return "5.0"
	default:
		return "2.0"
	}
}

// isSecurityCode reports whether code belongs to the AR0xx security family.
func isSecurityCode(code string) bool {
	return len(code) == 5 && strings.HasPrefix(code, "AR0")
}

func sarifRuleFor(code string, def Severity) *sarif.ReportingDescriptor {
	info, known := lookupRule(code)
	e, _ := Explain(code) //nolint:errcheck // unknown codes (external) fall through below
	if !known {
		info = RuleInfo{Code: code, Name: strings.ToLower(code), Default: def, Describe: code}
		e = Explanation{Summary: code, Anchor: "", DocsURL: docsBase}
	}
	help := e.Why
	md := ""
	if known {
		help = e.Summary + ".\n" + e.Why + "\nBad: " + e.Bad + "\nGood: " + e.Good
		md = "**" + e.Summary + "**\n\n" + e.Why + "\n\n- Bad: " + e.Bad + "\n- Good: " + e.Good + "\n\n[Documentation](" + e.DocsURL + ")"
	}
	if help == "" {
		help = info.Describe
	}
	analyzer := AnalyzerFor(code)
	props := map[string]any{"analyzer": analyzer.Name, "scope": analyzer.Scope}
	if isSecurityCode(code) {
		props["security-severity"] = securitySeverity(info.Default)
	}
	rule := sarifout.WithLevel(sarifout.NewRule(info.Code, info.Name), sarifLevel(info.Default))
	rule.FullDescription = sarifout.Multi(info.Describe, "")
	rule.Help = sarifout.Multi(help, md)
	rule.HelpURI = &e.DocsURL
	rule.Relationships = []*sarif.ReportingDescriptorRelationship{analyzerRelationship(analyzer.Name)}
	rule.Properties = sarifout.Props(props, ruleTags(code)...)
	return rule
}

// analyzerRelationship relates a rule to its check family in the analyzer taxonomy.
func analyzerRelationship(analyzer string) *sarif.ReportingDescriptorRelationship {
	target := sarif.NewReportingDescriptorReference()
	target.ID = &analyzer
	target.ToolComponent = sarif.NewToolComponentReference()
	target.ToolComponent.Name = sarifout.Ptr(analyzerTaxonomy)
	rel := sarif.NewReportingDescriptorRelationship() // kind "relevant"
	rel.Target = target
	return rel
}

// scanProblemRules describes the rules of the scan problems.
func scanProblemRules() map[string]*sarif.ReportingDescriptor {
	return map[string]*sarif.ReportingDescriptor{
		ruleScanUnreadable: scanProblemRule(ruleScanUnreadable, "scan-unreadable", "a content file could not be read, so it was not linted", sarifout.LevelWarn),
		ruleScanNotLinted:  scanProblemRule(ruleScanNotLinted, "scan-not-linted", "a file the run was asked to lint was not linted", sarifout.LevelNote),
		ruleScanTruncated:  scanProblemRule(ruleScanTruncated, "scan-truncated", "the changed-files scope was cut short by its file cap, so findings in the files left out are not reported", sarifout.LevelWarn),
	}
}

func scanProblemRule(id, name, desc, level string) *sarif.ReportingDescriptor {
	rule := sarifout.WithLevel(sarifout.NewRule(id, name), level)
	rule.FullDescription = sarifout.Multi(desc, "")
	rule.HelpURI = sarifout.Ptr(docsBase)
	rule.Properties = sarifout.Props(nil, "scan", "ai-instructions")
	return rule
}

// problemRuleID is the rule a scan problem reports under.
func problemRuleID(kind string) string {
	switch kind {
	case ProblemUnreadable:
		return ruleScanUnreadable
	case ProblemTruncated:
		return ruleScanTruncated
	default:
		return ruleScanNotLinted
	}
}

// ruleTags labels a rule for code scanning filters.
func ruleTags(code string) []string {
	family := "quality"
	if isSecurityCode(code) {
		family = AnalyzerSecurity
	}
	tags := []string{family, "ai-instructions"}
	if name := AnalyzerFor(code).Name; name != family { // SARIF requires unique tags
		tags = append(tags, name)
	}
	return tags
}

// sarifBuilder accumulates the rules, results and taxa of one run.
type sarifBuilder struct {
	run       *sarif.Run
	analyzers map[string]bool
	baselined bool
}

// ruleIndex registers the rule of code (or the scan problem rule of that id)
// and returns its index.
func (b *sarifBuilder) ruleIndex(code string, def Severity) int {
	if rule, ok := scanProblemRules()[code]; ok {
		return sarifout.AddRule(b.run, rule)
	}
	b.analyzers[AnalyzerFor(code).Name] = true
	return sarifout.AddRule(b.run, sarifRuleFor(code, def))
}

// BuildSARIF converts a combined report to a SARIF 2.1.0 log: one run holding a
// result per finding (accepted ones suppressed, not dropped), per scan problem
// and, when a baseline was applied, per baseline entry that no longer matches.
func BuildSARIF(c Combined, o SARIFOptions) *sarif.Report {
	b := &sarifBuilder{run: sarifout.NewRun(toolName, o.Version), analyzers: map[string]bool{}, baselined: c.Baseline != nil}
	codes := map[string]Severity{}
	for _, f := range c.Findings {
		if _, ok := codes[f.Code]; !ok {
			codes[f.Code] = f.Severity
		}
	}
	if c.Baseline != nil {
		for i := range c.Baseline.Stale {
			e := &c.Baseline.Stale[i]
			if _, ok := codes[e.Code]; !ok {
				codes[e.Code] = SeverityInfo
			}
		}
	}
	ordered := make([]string, 0, len(codes))
	for code := range codes {
		ordered = append(ordered, code)
	}
	sort.Strings(ordered)
	for _, code := range ordered { // rule order is by code, whatever order the findings arrive in
		b.ruleIndex(code, codes[code])
	}
	for i := range c.Findings {
		b.run.AddResult(b.resultFor(&c.Findings[i]))
	}
	b.addAbsent(c)
	notes := b.addProblems(c.Problems)
	b.run.Invocations = []*sarif.Invocation{invocationFor(o, notes)}
	b.run.WithColumnKind(sarifColumnKind)
	b.run.OriginalUriBaseIds = baseIDs(o)
	b.run.Taxonomies = b.taxonomies()
	if props := runProperties(c); len(props) > 0 {
		b.run.Properties = sarifout.Props(props)
	}
	return sarifout.NewReport(b.run)
}

// sarifColumnKind says columns count Unicode code points, as lineSpan and the fix
// replacements count them.
const sarifColumnKind = "unicodeCodePoints"

// baseIDs says what %SRCROOT% stands for: the repository root, by URI when the
// caller disclosed one.
func baseIDs(o SARIFOptions) map[string]sarif.ArtifactLocation {
	root := sarif.NewArtifactLocation()
	root.Description = sarifout.Msg("the repository root")
	if o.RootURI != "" {
		root.URI = sarifout.Ptr(strings.TrimSuffix(o.RootURI, "/") + "/")
	}
	return map[string]sarif.ArtifactLocation{sarifout.SrcRoot: *root}
}

// invocationFor records the run as successful (a failing finding is a result, not
// a failed run) with the scan problems as notifications.
func invocationFor(o SARIFOptions, notes []*sarif.Notification) *sarif.Invocation {
	inv := sarifout.Invocation(true, notes)
	if o.RootURI != "" {
		inv.WorkingDirectory = sarif.NewSimpleArtifactLocation(o.RootURI)
	}
	return inv
}

// taxonomies lists the analyzers that own a reported rule.
func (b *sarifBuilder) taxonomies() []*sarif.ToolComponent {
	names := make([]string, 0, len(b.analyzers))
	for n := range b.analyzers {
		names = append(names, n)
	}
	if len(names) == 0 {
		return b.run.Taxonomies
	}
	sort.Strings(names)
	tax := sarif.NewToolComponent()
	tax.Name = sarifout.Ptr(analyzerTaxonomy)
	tax.ShortDescription = sarifout.Multi("the check families of ai-rulez", "")
	for _, n := range names {
		taxon := sarif.NewReportingDescriptor()
		taxon.ID, taxon.Name = sarifout.Ptr(n), sarifout.Ptr(n)
		taxon.ShortDescription = sarifout.Multi(n+" checks", "")
		tax.Taxa = append(tax.Taxa, taxon)
	}
	return []*sarif.ToolComponent{tax}
}

func (b *sarifBuilder) resultFor(f *Finding) *sarif.Result {
	res := sarifout.NewResult(f.Code, b.ruleIndex(f.Code, f.Severity), sarifLevel(f.Severity), f.Message)
	if path := f.RepoPath(); path != "" { // a finding about the project as a whole has no location
		res.Locations = []*sarif.Location{locationOf(f, path)}
	}
	if fp := f.Fingerprint(); fp != "" {
		res.PartialFingerprints = map[string]string{sarifFingerprint: fp}
	}
	if fixes := sarifFixesOf(f); len(fixes) > 0 { // a nil slice would serialize as null
		res.Fixes = fixes
	}
	switch {
	case f.IsAccepted():
		res.BaselineState = sarifout.Ptr(baselineUnchanged)
		res.Suppressions = []*sarif.Suppression{{Kind: sarifout.Ptr("external"), Status: sarifout.Ptr("accepted"), Justification: justification(f.Meta.AcceptReason)}}
	case b.baselined:
		res.BaselineState = sarifout.Ptr(baselineNew)
	}
	props := resultProperties(f)
	if isSecurityCode(f.Code) {
		props["security-severity"] = securitySeverity(f.Severity)
	}
	res.Properties = sarifout.Props(props)
	return res
}

// justification is the suppression's reason, left out when there is none.
func justification(reason string) *string {
	if reason == "" {
		return nil
	}
	return &reason
}

// locationOf is the physical location of a finding: its line, the span of the
// line it flags when known, and the item it is about as a logical location.
func locationOf(f *Finding, path string) *sarif.Location {
	startCol, endCol := 0, 0
	if f.Meta != nil && f.Meta.Col > 0 {
		startCol, endCol = f.Meta.Col, f.Meta.EndCol
	}
	loc := sarifout.Loc(path, sarifout.Region(max(f.Line, 1), startCol, 0, endCol))
	if f.Meta != nil && f.Meta.Item != nil {
		loc.LogicalLocations = logicalLocations(f.Meta.Item)
	}
	return loc
}

// logicalLocations names an item and, when it has one, its scope.
func logicalLocations(it *ItemRef) []*sarif.LogicalLocation {
	fqn := it.Kind + "/" + it.Name
	if it.Scope != "" {
		fqn = it.Scope + "/" + fqn
	}
	l := sarif.NewLogicalLocation()
	l.Name, l.FullyQualifiedName, l.Kind = &it.Name, &fqn, &it.Kind
	return []*sarif.LogicalLocation{l}
}

// sarifFixesOf renders the safe text edits of a finding as SARIF fixes. A fix that
// is not safe, or that only changes a file mode, is not offered: a tool that
// applies SARIF fixes would apply it unattended.
func sarifFixesOf(f *Finding) []*sarif.Fix {
	if f.Meta == nil || f.Meta.Fix == nil || f.Meta.Fix.Confidence != FixSafe {
		return nil
	}
	fix := f.Meta.Fix
	var changes []*sarif.ArtifactChange
	for _, e := range fix.Edits {
		if e.Path == "" || e.Line < 1 || e.Old == e.New && e.After == "" {
			continue
		}
		inserted := e.New
		if e.After != "" {
			inserted += "\n" + e.After
		}
		repl := sarif.NewReplacement()
		repl.DeletedRegion = sarifout.Region(e.Line, 1, e.Line, len([]rune(e.Old))+1)
		repl.InsertedContent = sarifout.Content(inserted)
		change := sarif.NewArtifactChange()
		change.ArtifactLocation = sarifout.Artifact(e.Path)
		change.Replacements = []*sarif.Replacement{repl}
		changes = append(changes, change)
	}
	if len(changes) == 0 {
		return nil
	}
	out := sarif.NewFix()
	out.Description = sarifout.Msg(fix.Description)
	out.ArtifactChanges = changes
	return []*sarif.Fix{out}
}

// addAbsent adds a result of state absent for each baseline entry that matches
// no finding any more: the finding it accepted is fixed or gone.
func (b *sarifBuilder) addAbsent(c Combined) {
	if c.Baseline == nil {
		return
	}
	for i := range c.Baseline.Stale {
		e := &c.Baseline.Stale[i]
		msg := "the accepted finding is fixed or removed"
		if e.Message != "" {
			msg += ": " + e.Message
		}
		res := sarifout.NewResult(e.Code, b.ruleIndex(e.Code, SeverityInfo), sarifout.LevelNote, msg)
		res.BaselineState = sarifout.Ptr(baselineAbsent)
		res.PartialFingerprints = map[string]string{sarifFingerprint: e.Fingerprint}
		if e.File != "" {
			res.Locations = []*sarif.Location{sarifout.Loc(e.File, nil)}
		}
		b.run.AddResult(res)
	}
}

// addProblems adds a result per scan problem and returns them as notifications
// of the invocation.
func (b *sarifBuilder) addProblems(problems []ScanProblem) []*sarif.Notification {
	var notes []*sarif.Notification
	for _, p := range problems {
		id := problemRuleID(p.Kind)
		level := scanProblemRules()[id].DefaultConfiguration.Level
		res := sarifout.NewResult(id, b.ruleIndex(id, SeverityInfo), level, p.Message)
		res.Properties = sarifout.Props(map[string]any{"problem": p.Kind})
		note := sarifout.Notification(level, p.Message)
		if p.File != "" {
			res.Locations = []*sarif.Location{sarifout.Loc(p.File, nil)}
			note = sarifout.Notification(level, p.File+": "+p.Message, sarifout.Loc(p.File, nil))
		}
		b.run.AddResult(res)
		notes = append(notes, note)
	}
	return notes
}

// WriteSARIF prints the combined report as SARIF 2.1.0.
func WriteSARIF(w io.Writer, c Combined, version string) error {
	return WriteSARIFWith(w, c, SARIFOptions{Version: version})
}

// WriteSARIFWith prints the combined report as SARIF 2.1.0 with o.
func WriteSARIFWith(w io.Writer, c Combined, o SARIFOptions) error {
	return sarifout.Encode(w, BuildSARIF(c, o))
}
