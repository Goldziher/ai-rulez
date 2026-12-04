package lint

import (
	"io"
	"sort"
	"strings"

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
const propTags = "tags"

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

func sarifRuleFor(code string, def Severity) sarifout.Rule {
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
	props := map[string]any{propTags: ruleTags(code), "analyzer": analyzer.Name, "scope": analyzer.Scope}
	if isSecurityCode(code) {
		props["security-severity"] = securitySeverity(info.Default)
	}
	return sarifout.Rule{
		ID: info.Code, Name: info.Name,
		ShortDescription:     &sarifout.Text{Text: info.Name},
		FullDescription:      &sarifout.Text{Text: info.Describe},
		Help:                 &sarifout.Text{Text: help, Markdown: md},
		HelpURI:              e.DocsURL,
		DefaultConfiguration: &sarifout.Configuration{Level: sarifLevel(info.Default)},
		Relationships: []sarifout.Relationship{{
			Target: sarifout.Reference{ID: analyzer.Name, ToolComponent: sarifout.ComponentName{Name: analyzerTaxonomy}},
			Kinds:  []string{"relevant"},
		}},
		Properties: props,
	}
}

// scanProblemRules describes the rules of the scan problems.
var scanProblemRules = map[string]sarifout.Rule{
	ruleScanUnreadable: scanProblemRule(ruleScanUnreadable, "scan-unreadable", "a content file could not be read, so it was not linted", sarifout.LevelWarn),
	ruleScanNotLinted:  scanProblemRule(ruleScanNotLinted, "scan-not-linted", "a file the run was asked to lint was not linted", sarifout.LevelNote),
	ruleScanTruncated:  scanProblemRule(ruleScanTruncated, "scan-truncated", "the changed-files scope was cut short by its file cap, so findings in the files left out are not reported", sarifout.LevelWarn),
}

func scanProblemRule(id, name, desc, level string) sarifout.Rule {
	return sarifout.Rule{
		ID: id, Name: name, ShortDescription: &sarifout.Text{Text: name}, FullDescription: &sarifout.Text{Text: desc},
		HelpURI: docsBase, DefaultConfiguration: &sarifout.Configuration{Level: level},
		Properties: map[string]any{propTags: []string{"scan", "ai-instructions"}},
	}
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
	rules     sarifout.RuleSet
	results   []sarifout.Result
	analyzers map[string]bool
	baselined bool
}

// ruleIndex registers the rule of code (or the scan problem rule of that id)
// and returns its index.
func (b *sarifBuilder) ruleIndex(code string, def Severity) int {
	if rule, ok := scanProblemRules[code]; ok {
		return b.rules.Add(rule)
	}
	rule := sarifRuleFor(code, def)
	b.analyzers[AnalyzerFor(code).Name] = true
	return b.rules.Add(rule)
}

// BuildSARIF converts a combined report to a SARIF 2.1.0 log: one run holding a
// result per finding (accepted ones suppressed, not dropped), per scan problem
// and, when a baseline was applied, per baseline entry that no longer matches.
func BuildSARIF(c Combined, o SARIFOptions) sarifout.Log {
	b := &sarifBuilder{analyzers: map[string]bool{}, baselined: c.Baseline != nil}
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
		f := &c.Findings[i]
		b.results = append(b.results, b.resultFor(f))
	}
	b.addAbsent(c)
	notes := b.addProblems(c.Problems)
	run := sarifout.Run{
		Tool: sarifout.Tool{Driver: sarifout.Driver{
			Name: toolName, Version: o.Version, InformationURI: toolInfoURI, Rules: b.rules.Rules(),
		}},
		Results:            nonNilResults(b.results),
		Invocations:        []sarifout.Invocation{invocationFor(o, notes)},
		OriginalURIBaseIDs: baseIDs(o),
		Taxonomies:         b.taxonomies(),
	}
	if props := runProperties(c); len(props) > 0 {
		run.Properties = props
	}
	return sarifout.NewLog(run)
}

func nonNilResults(r []sarifout.Result) []sarifout.Result {
	if r == nil {
		return []sarifout.Result{}
	}
	return r
}

// baseIDs says what %SRCROOT% stands for: the repository root, by URI when the
// caller disclosed one.
func baseIDs(o SARIFOptions) map[string]sarifout.Artifact {
	root := sarifout.Artifact{Description: &sarifout.Text{Text: "the repository root"}}
	if o.RootURI != "" {
		root.URI = strings.TrimSuffix(o.RootURI, "/") + "/"
	}
	return map[string]sarifout.Artifact{strings.Trim(sarifout.SrcRoot, "%"): root}
}

// invocationFor records the run as successful (a failing finding is a result, not
// a failed run) with the scan problems as notifications.
func invocationFor(o SARIFOptions, notes []sarifout.Notification) sarifout.Invocation {
	inv := sarifout.Invocation{ExecutionSuccessful: true, Notifications: notes}
	if o.RootURI != "" {
		inv.WorkingDirectory = &sarifout.Artifact{URI: o.RootURI}
	}
	return inv
}

// taxonomies lists the analyzers that own a reported rule.
func (b *sarifBuilder) taxonomies() []sarifout.Taxonomy {
	names := make([]string, 0, len(b.analyzers))
	for n := range b.analyzers {
		names = append(names, n)
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	taxa := make([]sarifout.Rule, 0, len(names))
	for _, n := range names {
		taxa = append(taxa, sarifout.Rule{ID: n, Name: n, ShortDescription: &sarifout.Text{Text: n + " checks"}})
	}
	return []sarifout.Taxonomy{{
		Name: analyzerTaxonomy, ShortDescription: &sarifout.Text{Text: "the check families of ai-rulez"}, Taxa: taxa,
	}}
}

func (b *sarifBuilder) resultFor(f *Finding) sarifout.Result {
	res := sarifout.Result{
		RuleID: f.Code, RuleIndex: sarifout.Index(b.ruleIndex(f.Code, f.Severity)), Level: sarifLevel(f.Severity),
		Message: sarifout.Text{Text: f.Message},
	}
	if path := f.RepoPath(); path != "" { // a finding about the project as a whole has no location
		res.Locations = []sarifout.Location{locationOf(f, path)}
	}
	if fp := f.Fingerprint(); fp != "" {
		res.PartialFingerprints = map[string]string{sarifFingerprint: fp}
	}
	res.Fixes = sarifFixesOf(f)
	switch {
	case f.IsAccepted():
		res.BaselineState = baselineUnchanged
		res.Suppressions = []sarifout.Suppression{{Kind: "external", Status: "accepted", Justification: f.Meta.AcceptReason}}
	case b.baselined:
		res.BaselineState = baselineNew
	}
	props := resultProperties(f)
	if isSecurityCode(f.Code) {
		props["security-severity"] = securitySeverity(f.Severity)
	}
	if len(props) > 0 {
		res.Properties = props
	}
	return res
}

// locationOf is the physical location of a finding: its line, the span of the
// line it flags when known, and the item it is about as a logical location.
func locationOf(f *Finding, path string) sarifout.Location {
	region := sarifout.Region{StartLine: max(f.Line, 1)}
	if f.Meta != nil && f.Meta.Col > 0 {
		region.StartColumn, region.EndColumn = f.Meta.Col, f.Meta.EndCol
	}
	loc := sarifout.Loc(path, region)
	if f.Meta != nil && f.Meta.Item != nil {
		loc.LogicalLocations = logicalLocations(f.Meta.Item)
	}
	return loc
}

// logicalLocations names an item and, when it has one, its scope.
func logicalLocations(it *ItemRef) []sarifout.Logical {
	fqn := it.Kind + "/" + it.Name
	if it.Scope != "" {
		fqn = it.Scope + "/" + fqn
	}
	return []sarifout.Logical{{Name: it.Name, FullyQualifiedName: fqn, Kind: it.Kind}}
}

// sarifFixesOf renders the safe text edits of a finding as SARIF fixes. A fix that
// is not safe, or that only changes a file mode, is not offered: a tool that
// applies SARIF fixes would apply it unattended.
func sarifFixesOf(f *Finding) []sarifout.Fix {
	if f.Meta == nil || f.Meta.Fix == nil || f.Meta.Fix.Confidence != FixSafe {
		return nil
	}
	fix := f.Meta.Fix
	var changes []sarifout.ArtifactChange
	for _, e := range fix.Edits {
		if e.Path == "" || e.Line < 1 || e.Old == e.New && e.After == "" {
			continue
		}
		uri, base := sarifout.ArtifactURI(e.Path)
		inserted := e.New
		if e.After != "" {
			inserted += "\n" + e.After
		}
		changes = append(changes, sarifout.ArtifactChange{
			ArtifactLocation: sarifout.Artifact{URI: uri, URIBaseID: base},
			Replacements: []sarifout.Replacement{{
				DeletedRegion:   sarifout.Region{StartLine: e.Line, StartColumn: 1, EndLine: e.Line, EndColumn: len([]rune(e.Old)) + 1},
				InsertedContent: &sarifout.Content{Text: inserted},
			}},
		})
	}
	if len(changes) == 0 {
		return nil
	}
	return []sarifout.Fix{{Description: sarifout.Text{Text: fix.Description}, ArtifactChanges: changes}}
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
		res := sarifout.Result{
			RuleID: e.Code, RuleIndex: sarifout.Index(b.ruleIndex(e.Code, SeverityInfo)), Level: sarifout.LevelNote,
			Message: sarifout.Text{Text: msg}, BaselineState: baselineAbsent,
			PartialFingerprints: map[string]string{sarifFingerprint: e.Fingerprint},
		}
		if e.File != "" {
			res.Locations = []sarifout.Location{sarifout.Loc(e.File, sarifout.Region{})}
		}
		b.results = append(b.results, res)
	}
}

// addProblems adds a result per scan problem and returns them as notifications
// of the invocation.
func (b *sarifBuilder) addProblems(problems []ScanProblem) []sarifout.Notification {
	var notes []sarifout.Notification
	for _, p := range problems {
		id := problemRuleID(p.Kind)
		rule := scanProblemRules[id]
		level := rule.DefaultConfiguration.Level
		res := sarifout.Result{
			RuleID: id, RuleIndex: sarifout.Index(b.ruleIndex(id, SeverityInfo)), Level: level, Message: sarifout.Text{Text: p.Message},
			Properties: map[string]any{"problem": p.Kind},
		}
		note := sarifout.Notification{Level: level, Message: sarifout.Text{Text: p.Message}}
		if p.File != "" {
			loc := sarifout.Loc(p.File, sarifout.Region{})
			res.Locations = []sarifout.Location{loc}
			note.Locations = []sarifout.Location{loc}
			note.Message.Text = p.File + ": " + p.Message
		}
		b.results = append(b.results, res)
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
