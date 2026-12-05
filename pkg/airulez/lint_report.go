package airulez

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/internal/ambient"
	"github.com/Goldziher/ai-rulez/v5/internal/config"
	"github.com/Goldziher/ai-rulez/v5/internal/lint"
)

// baselineLabel names the baseline in the report of the lint.
const baselineLabel = lint.BaselineFile

// finishLint applies the steps that follow a lint run, in the order the CLI
// applies them: the baseline against every finding, the ratchets, the narrowing
// to a change, the risk score and the rule selection.
func finishLint(cfg *config.Config, rep *lint.Report, baseline *lint.Baseline, o LintOptions) *LintReport {
	if baseline != nil {
		res := lint.ApplyBaseline(rep, baseline, baselineLabel, today(o.Now))
		rep.Baseline = &res
	}
	ratchet := ratchetOf(cfg)
	if cfg.Lint != nil {
		_, dropped := lint.ResolveRatchet(cfg.Lint.Ratchet).Without(lint.ProtectedCodes(cfg.PolicyOutcome))
		rep.RefuseRatchet(dropped)
	}
	excess := ratchet.Excess(rep.Findings)
	if o.Changed != nil {
		scope := lint.NarrowToChangedWith(rep, o.Changed.Files, o.Changed.Since, lint.NarrowOptions{Depth: o.Changed.Depth, MaxFiles: o.Changed.MaxFiles})
		rep.Scope = &scope
	}
	var rc *config.LintRisk
	if cfg.Lint != nil {
		rc = cfg.Lint.Risk
	}
	risk := lint.ComputeRisk(rep.Findings, lint.RiskWeightsFrom(rc))
	rep.Risk = &risk
	rep.Findings = onlyRules(rep.Findings, o.Only)

	combined := lint.Combine([]*lint.Report{rep})
	combined.Ratchet = append(combined.Ratchet, excess...)
	failed := lint.FailedWithExcess(rep.Findings, failOnOf(cfg, o), ratchet, excess)
	if o.StrictBaseline && rep.Baseline != nil && (len(rep.Baseline.Stale) > 0 || len(rep.Baseline.Expired) > 0) {
		failed = true
	}
	return buildLintReport(combined, failed, blockOnOf(o))
}

// today is the YYYY-MM-DD date baseline entries expire against.
func today(now time.Time) string {
	if now.IsZero() {
		now = ambient.Clock(nil).Now()
	}
	return now.UTC().Format("2006-01-02")
}

// ratchetOf resolves the [lint.ratchet] of cfg.
func ratchetOf(cfg *config.Config) lint.Ratchet {
	if cfg == nil || cfg.Lint == nil {
		return nil
	}
	budgets, _ := lint.ResolveRatchet(cfg.Lint.Ratchet).Without(lint.ProtectedCodes(cfg.PolicyOutcome))
	return budgets
}

// failOnOf resolves the threshold of Failed: the option, else the profile
// asked for, else [lint] fail_on, else the project's profile, else error.
func failOnOf(cfg *config.Config, o LintOptions) string {
	if o.FailOn != "" {
		return o.FailOn
	}
	if o.Profile != "" {
		if f := lint.ProfileFailOn(o.Profile); f != "" {
			return f
		}
		return SeverityError
	}
	if cfg != nil && cfg.Lint != nil {
		if cfg.Lint.FailOn != "" {
			return cfg.Lint.FailOn
		}
		if f := lint.ProfileFailOn(cfg.Lint.Profile); f != "" {
			return f
		}
	}
	return SeverityError
}

// blockOnOf is the severity at which a security finding blocks.
func blockOnOf(o LintOptions) string {
	if o.BlockOn == "" {
		return SeverityError
	}
	return o.BlockOn
}

// onlyRules keeps the findings of the named rules; no names keeps all.
func onlyRules(findings []lint.Finding, names []string) []lint.Finding {
	if len(names) == 0 {
		return findings
	}
	codes := map[string]bool{}
	for _, n := range names {
		if e, ok := lint.Explain(n); ok {
			codes[e.Code] = true
		}
	}
	kept := findings[:0:0]
	for i := range findings {
		if codes[findings[i].Code] {
			kept = append(kept, findings[i])
		}
	}
	return kept
}

// buildLintReport converts the engine's combined report into the typed one.
func buildLintReport(c lint.Combined, failed bool, blockOn string) *LintReport {
	r := &LintReport{
		Findings: make([]LintFinding, 0, len(c.Findings)), Failed: failed, Notices: c.Notices, combined: c,
		Summary: LintSummary{
			Total: c.Summary.Total, Errors: c.Summary.Errors, Warnings: c.Summary.Warnings, Infos: c.Summary.Infos,
			Accepted: c.Summary.Accepted, ByRule: c.Summary.ByCode,
		},
	}
	for i := range c.Findings {
		r.Findings = append(r.Findings, lintFindingOf(&c.Findings[i]))
	}
	for _, p := range c.Problems {
		r.Problems = append(r.Problems, ScanProblem{Kind: p.Kind, File: p.File, Message: p.Message})
	}
	if b := c.Baseline; b != nil {
		r.Baseline = &BaselineInfo{Accepted: b.Accepted, Stale: len(b.Stale), Expired: len(b.Expired)}
	}
	if s := c.ChangedOnly; s != nil {
		r.Scope = &LintScope{Since: s.Since, Depth: s.Depth, Changed: s.Changed, Dependents: s.Dependents,
			Transitive: s.Transitive, Truncated: s.Truncated, Dropped: s.Dropped}
	}
	r.Security = securityOf(r.Findings, blockOn)
	return r
}

// lintFindingOf converts one finding.
func lintFindingOf(f *lint.Finding) LintFinding {
	out := LintFinding{
		Rule: f.Code, Name: f.Name, Severity: string(f.Severity), Message: f.Message,
		File: f.File, Path: f.RepoPath(), Fingerprint: f.Fingerprint(), Accepted: f.IsAccepted(),
		Start: Position{Line: f.Line}, End: Position{Line: f.Line},
	}
	if e, ok := lint.Explain(f.Code); ok {
		out.DocURL = e.DocsURL
	}
	if f.File == "" {
		out.Start, out.End = Position{}, Position{}
	}
	m := f.Meta
	if m == nil {
		return out
	}
	out.Analyzer, out.Scope, out.AcceptReason = m.Analyzer, m.Scope, m.AcceptReason
	out.Security = m.Analyzer == lint.AnalyzerSecurity
	if m.Col > 0 {
		out.Start.Column, out.End.Column = m.Col, m.EndCol
	}
	if m.Item != nil {
		out.Item = &ItemRef{Kind: m.Item.Kind, Name: m.Item.Name, Scope: m.Item.Scope}
	}
	out.Fix = fixOf(m.Fix)
	return out
}

// fixOf converts a fix; edits outside the repository (no path) are left out.
func fixOf(fix *lint.Fix) *FixSuggestion {
	if fix == nil {
		return nil
	}
	out := &FixSuggestion{Description: fix.Description, Safe: fix.Confidence == lint.FixSafe, ChangesMode: len(fix.Chmods) > 0}
	for _, e := range fix.Edits {
		if e.Path == "" {
			continue
		}
		out.Edits = append(out.Edits, TextEdit{File: e.Path, Line: e.Line, Old: e.Old, New: e.New, After: e.After})
	}
	return out
}

// securityOf summarizes the security findings; one blocks when it is unaccepted
// and at least as severe as blockOn.
func securityOf(findings []LintFinding, blockOn string) SecuritySummary {
	s := SecuritySummary{BlockOn: blockOn}
	threshold, _ := lint.ParseSeverity(blockOn) // validated before the run; the zero value never blocks less than error
	files := map[string]bool{}
	for i := range findings {
		f := findings[i]
		if !f.Security {
			continue
		}
		s.Findings = append(s.Findings, f)
		if f.Accepted {
			s.Accepted++
			continue
		}
		switch f.Severity {
		case SeverityError:
			s.Errors++
		case SeverityWarning:
			s.Warnings++
		case SeverityInfo:
			s.Infos++
		}
		if lint.Severity(f.Severity).AtLeast(threshold) {
			s.Blocked = true
			s.Reasons = append(s.Reasons, blockReason(&f))
			if f.Path != "" {
				files[f.Path] = true
			}
		}
	}
	for file := range files {
		s.BlockedFiles = append(s.BlockedFiles, file)
	}
	sort.Strings(s.BlockedFiles)
	return s
}

// blockReason is the one line that says why a finding blocks.
func blockReason(f *LintFinding) string {
	where := "(project)"
	if f.File != "" {
		where = fmt.Sprintf("%s:%d", f.File, f.Start.Line)
	}
	return fmt.Sprintf("%s %s at %s: %s", f.Rule, f.Name, where, strings.TrimSpace(f.Message))
}

// Document is one item held in memory.
//
// Experimental.
type Document struct {
	// Kind is rule, context, skill, agent or command.
	Kind string
	// Name is the item's name; empty derives it from Path.
	Name string
	// Path is the slash-separated, relative path findings are reported under.
	// It is a label only: no file need exist there.
	Path string
	// Content is the whole file, frontmatter included.
	Content string
}

// DocumentOptions selects how CheckDocument reports. It carries the subset of
// LintOptions that applies to one document.
//
// Experimental.
type DocumentOptions struct {
	// Only, Skip, Severity and Profile act as in LintOptions.
	Only     []string
	Skip     []string
	Severity map[string]string
	Profile  string
	// BlockOn is the threshold of Security.Blocked (default error).
	BlockOn string
}

// CheckDocument runs on one document, with no project, no workspace and no
// file system access, the checks that need nothing but the document: the
// security family (secrets, hidden characters, injection phrases, dangerous
// commands, taint, malware rules), the shape of the markdown and its
// frontmatter, the description, the size budget, the skill name and the
// frontmatter-level checks. The result is the same one Lint gives for that
// file in a project with default settings.
//
// A check that needs the tree is not run, so its rule cannot appear: link,
// anchor and path references (AR2xx, AR3xx, AR4xx), globs that match no file,
// names that refer to other items, hook scripts, duplicates across items, MCP,
// delivery, lock, plugin and harness-trap rules. Lint reports them for a
// project. An inline ai-rulez-lint-ignore comment in the document is not
// honored, so the author of content cannot silence the check on it.
//
// Experimental.
func CheckDocument(d Document, o DocumentOptions) (*LintReport, error) {
	lc := withLintOverrides(config.LintConfig{}, LintOptions{Skip: o.Skip, Severity: o.Severity, Profile: o.Profile})
	if o.Profile != "" {
		if _, ok := lint.LookupProfile(o.Profile); !ok {
			return nil, &Error{Code: CodeLintOptions, Err: oops.Errorf("unknown lint profile %q", o.Profile)}
		}
	}
	if problems := lint.ValidateSettings(&lc); len(problems) > 0 {
		return nil, &Error{Code: CodeLintOptions, Err: oops.Errorf("invalid lint settings: %v", problems)}
	}
	if err := validateRuleNames(o.Only); err != nil {
		return nil, &Error{Code: CodeLintOptions, Err: err}
	}
	if err := validateBlockOn(o.BlockOn); err != nil {
		return nil, &Error{Code: CodeLintOptions, Err: err}
	}
	findings, err := lint.CheckDocument(lint.Document{Kind: d.Kind, Name: d.Name, Path: d.Path, Content: d.Content}, &lc)
	if err != nil {
		return nil, &Error{Code: CodeLintOptions, Err: err}
	}
	findings = onlyRules(findings, o.Only)
	rep := &lint.Report{Root: ".", Findings: findings}
	combined := lint.Combine([]*lint.Report{rep})
	failed := lint.Failed(rep.Findings, failOnOf(&config.Config{Lint: &lc}, LintOptions{Profile: o.Profile}))
	return buildLintReport(combined, failed, blockOnOf(LintOptions{BlockOn: o.BlockOn})), nil
}
