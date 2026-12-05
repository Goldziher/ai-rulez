package airulez

import (
	"bytes"
	"context"
	"path/filepath"
	"time"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/internal/ambient"
	"github.com/Goldziher/ai-rulez/v5/internal/config"
	"github.com/Goldziher/ai-rulez/v5/internal/generator"
	"github.com/Goldziher/ai-rulez/v5/internal/lint"
)

// Codes of the errors Lint and CheckDocument return besides CodeValidate.
const (
	// CodeLintOptions is a LintOptions or Document the engine refuses: an unknown
	// rule, severity or analyzer, a malformed baseline, a bad document path.
	CodeLintOptions = "lint-options"
)

// DepthAll follows references without limit when ChangedFiles.Depth is set to it.
//
// Experimental.
const DepthAll = lint.DepthAll

// Severities of a LintFinding.
//
// Experimental.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
	SeverityInfo    = "info"
)

// ChangedFiles narrows a lint to what a change touched, as `validate --since`
// does: only findings in the changed files, and in the files that refer to
// them, are reported.
//
// Experimental.
type ChangedFiles struct {
	// Files are the changed files, slash-separated and relative to the
	// repository root. The caller computes them (a diff, an event payload): the
	// engine runs no git command for it.
	Files []string
	// Since names the base the change is measured against; it is only recorded
	// in the report.
	Since string
	// Depth is how many reference hops to follow from the changed files; zero
	// means one (the files that refer to a changed file), DepthAll the closure.
	Depth int
	// MaxFiles caps the files reported besides the changed ones; zero is no cap.
	MaxFiles int
}

// LintOptions selects what Lint checks and how it reports. The zero value runs
// every check the CLI's `validate --strict` runs from the tree alone, with the
// project's own [lint] settings, no baseline and no external scanner.
//
// Experimental.
type LintOptions struct {
	// Only keeps the findings of these rules (codes such as AR001, or names such
	// as secret-detected). Empty keeps every rule.
	Only []string
	// Skip drops the findings of these rules, as [lint] ignore does.
	Skip []string
	// Severity overrides the severity of a rule (code or name) to error,
	// warning, info or off, as [lint.severity] does. It wins over the project's
	// own settings, except where an organization policy protects the rule.
	Severity map[string]string
	// Analyzers runs only these check families (security, references, ...), as
	// `validate --analyzer` does; empty runs the project's [lint] analyzers and
	// then every analyzer. SecurityOnly is the same as Analyzers = ["security"].
	Analyzers    []string
	SecurityOnly bool
	// Profile selects a lint preset (default, strict, permissive), as
	// `validate --lint-profile` does.
	Profile string

	// Baseline is the JSON of a lint-baseline.json: the findings it accepts stay
	// in the report, marked accepted, and do not block. ProjectBaseline reads the
	// project's own <config dir>/lint-baseline.json instead, when it exists, as
	// the CLI does by default. Both set: Baseline wins.
	Baseline        []byte
	ProjectBaseline bool
	// Now is the time baseline entries expire against; zero reads the clock.
	Now time.Time
	// StrictBaseline also fails the report (LintReport.Failed) when the baseline
	// holds stale or expired entries, as `validate --strict-baseline` does.
	StrictBaseline bool

	// Changed narrows the report to a change; nil reports the whole tree.
	Changed *ChangedFiles

	// External also runs the scanners the project configures in
	// [[lint.external]]. They are off by default: a scanner is a process the
	// project's configuration chooses, so the caller opts in, and the process
	// starts through the Runner the project was loaded with (DenyAll() by
	// default, which refuses it and reports the scanner as failed).
	External bool
	// AllowEgress names the scanners declared egress = true that may run.
	AllowEgress []string

	// BlockOn is the lowest severity of an unaccepted security finding that
	// makes Security.Blocked true: error (the default), warning or info.
	BlockOn string
	// FailOn is the threshold of LintReport.Failed (the CLI's --fail-on): a
	// severity, "threat" or "none". Empty uses the project's [lint] fail_on,
	// then the profile's, then error.
	FailOn string
}

// Position is a place in a file; Column counts Unicode code points from 1.
//
// Experimental.
type Position struct {
	Line   int
	Column int
}

// ItemRef names the rule, context, skill, agent or command a finding is about.
//
// Experimental.
type ItemRef struct {
	// Kind is rule, context, skill, agent or command.
	Kind string
	Name string
	// Scope is the domain the item belongs to; empty for the root.
	Scope string
}

// TextEdit replaces one line of a file.
//
// Experimental.
type TextEdit struct {
	// File is the path of the file, slash-separated and relative to the root.
	File string
	// Line is the 1-based line; Old is its text as the lint saw it and New what
	// it becomes. After is inserted below the line when it is not there yet.
	Line int
	Old  string
	New  string
	// After is text inserted on the lines below the edited one.
	After string
}

// FixSuggestion is the mechanical correction of a finding.
//
// Experimental.
type FixSuggestion struct {
	Description string
	// Safe reports that the fix cannot change what the item means, so it may be
	// applied unattended.
	Safe  bool
	Edits []TextEdit
	// ChangesMode is true when the fix also makes a file executable, which a
	// text edit cannot express.
	ChangesMode bool
}

// LintFinding is one result of a lint.
//
// Experimental.
type LintFinding struct {
	// Rule is the stable rule id (AR001, ...); Name is the rule's name.
	Rule string
	Name string
	// Severity is error, warning or info.
	Severity string
	Message  string
	// Item is the item the finding is about; nil for a finding about a file
	// that is no item, or about the project as a whole.
	Item *ItemRef
	// File is the path as the CLI prints it (relative to the project root); Path
	// is the same path relative to the repository root, the one SARIF and the
	// baseline use. Both are empty for a finding without a file.
	File string
	Path string
	// Start and End bound the flagged span. End is exclusive; both are zero
	// when the finding has no position. Column is zero when the line text was
	// not available.
	Start Position
	End   Position
	// Fingerprint identifies the finding across edits that only move it.
	Fingerprint string
	// Fix is the suggested correction, nil when there is none.
	Fix *FixSuggestion
	// DocURL is the page that documents the rule.
	DocURL string
	// Analyzer is the check family and Scope what unit the rule is about (file,
	// item or bundle). Security reports Analyzer == "security".
	Analyzer string
	Scope    string
	Security bool
	// Accepted is true for a finding the baseline or an [[lint.accept]] entry
	// accepts: it is reported but does not block or fail.
	Accepted     bool
	AcceptReason string
}

// SecuritySummary is the verdict of the security checks, kept apart from the
// style findings so a caller can refuse to load content that carries a
// high-severity finding without reading the rest.
//
// Experimental.
type SecuritySummary struct {
	// Blocked is true when an unaccepted security finding is at least as severe
	// as BlockOn.
	Blocked bool
	// BlockOn is the threshold that applied.
	BlockOn string
	// Reasons say why it is blocked, one line per blocking finding: rule, place
	// and message. Empty when not blocked.
	Reasons []string
	// BlockedFiles are the files (Path) of the blocking findings, sorted.
	BlockedFiles []string
	// Findings are all the security findings, accepted ones included.
	Findings []LintFinding
	// Errors, Warnings and Infos count the unaccepted ones; Accepted the accepted.
	Errors   int
	Warnings int
	Infos    int
	Accepted int
}

// LintSummary counts the unaccepted findings.
//
// Experimental.
type LintSummary struct {
	Total    int
	Errors   int
	Warnings int
	Infos    int
	// Accepted counts the findings a baseline or [[lint.accept]] accepted; they
	// are in Findings but not in the other counts.
	Accepted int
	// ByRule counts the unaccepted findings per rule.
	ByRule map[string]int
}

// ScanProblem is something that kept the lint from covering what it was asked
// to, which a reader must not mistake for a clean result.
//
// Experimental.
type ScanProblem struct {
	// Kind is unreadable, not-linted or truncated.
	Kind    string
	File    string
	Message string
}

// BaselineInfo is what applying a baseline found.
//
// Experimental.
type BaselineInfo struct {
	// Accepted counts the findings the baseline accepted.
	Accepted int
	// Stale counts entries that match no finding any more (fixed or removed);
	// Expired counts entries past their date, whose findings count again.
	Stale   int
	Expired int
}

// LintScope is the outcome of narrowing the report to a change.
//
// Experimental.
type LintScope struct {
	Since      string
	Depth      int
	Changed    int
	Dependents int
	Transitive int
	// Truncated counts the files left out by MaxFiles; Dropped the findings in
	// files outside the scope.
	Truncated int
	Dropped   int
}

// LintReport is the typed result of a lint.
//
// Experimental.
type LintReport struct {
	// Findings are every finding, in the order of the CLI's JSON report.
	Findings []LintFinding
	// Security is the verdict of the security checks.
	Security SecuritySummary
	Summary  LintSummary
	// Failed is true when the findings would fail `validate --strict` (exit 2):
	// a finding at or above the FailOn threshold, over a ratchet, or a baseline
	// that refused a protected rule.
	Failed bool
	// Baseline is set when a baseline was applied.
	Baseline *BaselineInfo
	// Scope is set when the report was narrowed to a change.
	Scope *LintScope
	// Notices and Problems list what the lint did not cover.
	Notices  []string
	Problems []ScanProblem

	combined lint.Combined
}

// Style returns the findings that are not security findings.
func (r *LintReport) Style() []LintFinding {
	var out []LintFinding
	for i := range r.Findings {
		if !r.Findings[i].Security {
			out = append(out, r.Findings[i])
		}
	}
	return out
}

// JSON renders the report as the CLI's `validate --format json` document.
func (r *LintReport) JSON() ([]byte, error) {
	return renderLint(lint.FormatJSON, lint.WriteOptions{}, r.combined)
}

// SARIFOptions tunes LintReport.SARIFWith.
//
// Experimental.
type SARIFOptions struct {
	// Version is recorded as the tool version.
	Version string
	// RootURI is the file URI of the repository root. It becomes %SRCROOT% and
	// the invocation's working directory. Empty (the default) leaves the
	// document free of any machine-specific path.
	RootURI string
}

// SARIF renders the report as a SARIF 2.1.0 log, the document `validate
// --format sarif` prints. See SARIFWith to record a version and a root.
func (r *LintReport) SARIF() ([]byte, error) { return r.SARIFWith(SARIFOptions{}) }

// SARIFWith is SARIF with options.
func (r *LintReport) SARIFWith(o SARIFOptions) ([]byte, error) {
	return renderLint(lint.FormatSARIF, lint.WriteOptions{Version: o.Version, RootURI: o.RootURI}, r.combined)
}

// renderLint writes c in a CLI format.
func renderLint(format string, o lint.WriteOptions, c lint.Combined) ([]byte, error) {
	var buf bytes.Buffer
	if err := lint.Write(&buf, format, c, o); err != nil {
		return nil, oops.Wrapf(err, "render the %s report", format)
	}
	return buf.Bytes(), nil
}

// Lint runs the content and security checks over the project's tree and returns
// a typed report. It needs a directory workspace (the checks read the files and
// index them through git, or a walk when the Runner denies git). A canceled ctx
// stops it with a CodeValidate error wrapping ctx.Err().
//
// The harness-trap checks run on the files a generate run would write, which the
// engine renders in memory. The inputs the CLI wires from other project services
// (plugin version drift, delivery, lock drift, approvals, signing, SBOM, OKF
// bundles, session exposure, verifiers) are not part of this API, so a project
// that configures them gets those findings from the CLI only. Use Validate for the
// configuration itself and CheckDocument for content held in memory.
//
// Experimental.
func (p *Project) Lint(ctx context.Context, o LintOptions) (*LintReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, &Error{Code: CodeValidate, Err: err}
	}
	if !p.disk {
		return nil, &Error{Code: CodeDiskRequired, Err: oops.Wrapf(ErrDiskRequired, "lint reads the repository tree")}
	}
	cfg, err := p.lintConfig(o)
	if err != nil {
		return nil, &Error{Code: CodeLintOptions, Err: err}
	}
	baseline, err := p.lintBaseline(cfg, o)
	if err != nil {
		return nil, &Error{Code: CodeLintOptions, Err: err}
	}
	tree, err := lint.LoadTreeContext(ctx, p.git, cfg.BaseDir, "")
	if err != nil {
		return nil, &Error{Code: CodeValidate, Err: oops.Wrapf(err, "index repository files")}
	}
	opts := append(lintInputs(cfg, o), lint.WithContext(ctx), lint.WithHost(ambient.Host{Runner: p.run}))
	analyzers := o.Analyzers
	if o.SecurityOnly && len(analyzers) == 0 {
		analyzers = []string{lint.AnalyzerSecurity}
	}
	rep, err := lint.RunWith(cfg, tree, lint.Options{
		SecurityOnly: o.SecurityOnly, External: o.External, AllowEgress: o.AllowEgress,
		Analyzers: analyzers, NeedDeps: o.Changed != nil, Cwd: cfg.BaseDir,
	}, opts...)
	if err != nil {
		return nil, &Error{Code: CodeValidate, Err: oops.Wrapf(err, "run the checks")}
	}
	if err := ctx.Err(); err != nil {
		return nil, &Error{Code: CodeValidate, Err: err}
	}
	return finishLint(cfg, rep, baseline, o), nil
}

// lintInputs are the findings the checks take from outside the content tree that
// the library can compute from the configuration alone: the harness traps judge
// the files a generate run would write, whether or not it has run.
func lintInputs(cfg *config.Config, o LintOptions) []lint.Option {
	if !lint.AnalyzerSelected(analyzerSelection(cfg, o), lint.AnalyzerTraps) {
		return nil
	}
	planned := generator.NewPlannedFiles(cfg)
	return []lint.Option{lint.WithPlanned(planned), lint.WithHarnessReach(generator.NewHarnessReach(cfg, planned))}
}

// analyzerSelection is the analyzer allow-list of a run: the option, else the
// configuration's [lint] analyzers, else the security analyzer alone; nil runs
// every analyzer.
func analyzerSelection(cfg *config.Config, o LintOptions) []string {
	switch {
	case len(o.Analyzers) > 0:
		return o.Analyzers
	case cfg.Lint != nil && len(cfg.Lint.Analyzers) > 0:
		return cfg.Lint.Analyzers
	case o.SecurityOnly:
		return []string{lint.AnalyzerSecurity}
	}
	return nil
}

// lintConfig is the project's configuration with the call's lint settings laid
// over it; the loaded configuration is left as it was.
func (p *Project) lintConfig(o LintOptions) (*config.Config, error) {
	cfg := *p.cfg
	lc := config.LintConfig{}
	if cfg.Lint != nil {
		lc = *cfg.Lint
	}
	lc = withLintOverrides(lc, o)
	if o.Profile != "" {
		if _, ok := lint.LookupProfile(o.Profile); !ok {
			return nil, oops.Errorf("unknown lint profile %q", o.Profile)
		}
	}
	if bad := lint.ValidateAnalyzerNames(o.Analyzers); len(bad) > 0 {
		return nil, oops.Errorf("unknown analyzer %v", bad)
	}
	if problems := lint.ValidateSettings(&lc); len(problems) > 0 {
		return nil, oops.Errorf("invalid lint settings: %v", problems)
	}
	if err := validateRuleNames(o.Only); err != nil {
		return nil, err
	}
	if err := validateBlockOn(o.BlockOn); err != nil {
		return nil, err
	}
	cfg.Lint = &lc
	return &cfg, nil
}

// withLintOverrides lays the options over lc without sharing its maps and slices.
func withLintOverrides(lc config.LintConfig, o LintOptions) config.LintConfig {
	if o.Profile != "" {
		lc.Profile = o.Profile
	}
	lc.Ignore = append(append([]string(nil), lc.Ignore...), o.Skip...)
	sev := make(map[string]string, len(lc.Severity)+len(o.Severity))
	for _, layer := range []map[string]string{lc.Severity, o.Severity} { // options last, so they win
		for k, v := range layer {
			if code, ok := lint.ResolveCode(k); ok {
				k = code
			}
			sev[k] = v
		}
	}
	lc.Severity = sev
	return lc
}

// validateBlockOn refuses a BlockOn that is no severity; empty keeps the default.
func validateBlockOn(blockOn string) error {
	if blockOn == "" {
		return nil
	}
	if sev, ok := lint.ParseSeverity(blockOn); !ok || sev == lint.SeverityOff {
		return oops.Errorf("unknown block-on severity %q (want error, warning or info)", blockOn)
	}
	return nil
}

// validateRuleNames refuses a name that is no rule, so a typo cannot silently
// keep nothing.
func validateRuleNames(names []string) error {
	for _, n := range names {
		if _, ok := lint.Explain(n); !ok {
			return oops.Errorf("unknown rule %q", n)
		}
	}
	return nil
}

// lintBaseline resolves the baseline the call asks for; nil is none.
func (p *Project) lintBaseline(cfg *config.Config, o LintOptions) (*lint.Baseline, error) {
	if len(o.Baseline) > 0 {
		b, err := lint.ParseBaseline(o.Baseline, "LintOptions.Baseline")
		return b, oops.Wrap(err)
	}
	if !o.ProjectBaseline || cfg.ConfigDir == "" {
		return nil, nil //nolint:nilnil // no baseline asked for
	}
	b, err := lint.LoadBaseline(filepath.Join(cfg.ConfigDir, lint.BaselineFile))
	return b, oops.Wrap(err)
}
