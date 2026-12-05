package lint

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Goldziher/ai-rulez/v5/internal/logger"
	"github.com/Goldziher/ai-rulez/v5/internal/safefs"

	"github.com/Goldziher/ai-rulez/v5/internal/ambient"
	"github.com/Goldziher/ai-rulez/v5/internal/ard"
	"github.com/Goldziher/ai-rulez/v5/internal/config"
	"github.com/Goldziher/ai-rulez/v5/internal/gitutil"
	"github.com/Goldziher/ai-rulez/v5/internal/tokens"
)

// Default description bounds. 1024 is the Agent Skills specification limit.
const (
	defaultDescMin   = 20
	defaultDescMax   = 1024
	defaultNearDup   = 0.85
	maxSkillNameLen  = 64
	minNearDupTokens = 5
)

// Content kinds.
const (
	kindRule    = "rule"
	kindContext = "context"
	kindSkill   = "skill"
	kindAgent   = "agent"
	kindCommand = "command"
	kindCheck   = "check"
)

var defaultBudgets = map[string]config.LintBudget{
	kindRule:    {MaxLines: 200, MaxTokens: 2500},
	kindContext: {MaxLines: 300, MaxTokens: 3000},
	kindSkill:   {MaxLines: 500, MaxTokens: 5000},
	kindAgent:   {MaxLines: 300, MaxTokens: 3000},
	kindCommand: {MaxLines: 300, MaxTokens: 3000},
}

// Names Claude Code provides itself, so a reference to them is never "unknown".
var builtinSlash = []string{
	"add-dir", "terminal-setup", "release-notes", "security-review", "pr-comments",
	"output-style", "install-github-app", "permissions", "init", "review", "compact", "clear",
}

// builtinSkills are skills the Claude Code harness or Anthropic's bundled plugins provide, so a
// reference to one is not a dangling pointer. Project-specific externals belong in lint.known_names.
func builtinSkills() []string {
	return []string{
		"simplify", "loop", "security-review", "update-config", "keybindings-help", "fewer-permission-prompts",
		"claude-api", "dataviz", "run", "init", "review", "batch", "debug",
	}
}

var builtinAgents = []string{"general-purpose", "explore", "plan", "statusline-setup", "output-style-setup"}

// Report is the result of linting one root.
type Report struct {
	Root     string    `json:"root"`
	Findings []Finding `json:"findings"`
	// Baseline is set when a baseline was applied to the report.
	Baseline *BaselineResult `json:"-"`
	// Deps maps a file to the files it refers to (repository-relative slash
	// paths), the input of changed-only reporting.
	Deps map[string][]string `json:"-"`
	// Scope is set when the report was narrowed to changed files.
	Scope *ChangedScope `json:"-"`
	// Profile is the non-default lint profile the run used.
	Profile string `json:"-"`
	// Risk is the advisory risk score, set by the caller after the baseline.
	Risk *RiskReport `json:"-"`
	// Analyzers is the analyzer selection the run used (--analyzer or
	// [lint] analyzers); nil when every analyzer ran. Baseline entries of the
	// analyzers that did not run are neither stale nor rewritten.
	Analyzers []string `json:"-"`
	// Notices are the lines about picked files that were not linted (--path,
	// --glob, [lint] paths): "<file>: not linted (<reason>)".
	Notices []string `json:"-"`
	// Problems are the files the run could not lint, besides those a --path or
	// --glob pick left out (Notices).
	Problems []ScanProblem `json:"-"`
	// External records that the run executed the [[lint.external]] scanners; a
	// baseline entry for a scanner finding says nothing about a run without them.
	External bool `json:"-"`
	// Protected holds the codes the organization policy protects from
	// suppression (required or floored codes and AR740-AR745): a baseline never
	// accepts them and [lint.ratchet] never tolerates them.
	Protected map[string]bool `json:"-"`
	// ConfigFile is the display path of the configuration file, where the
	// policy reports a suppression attempt.
	ConfigFile string `json:"-"`
	// PolicyWarn is --policy-mode warn: the policy's own findings are warnings.
	PolicyWarn bool `json:"-"`
	// Units counts the units (checks and scans) the run executed, by name: the
	// proof that an analyzer that was not selected did not run.
	Units map[string]int `json:"-"`
	// unitRuns keeps the analyzers each unit declared, for tests.
	unitRuns map[string]unitRun
	// leakage is what Leakage reads.
	leakage *leakageResult
}

// Counts returns findings per severity.
func (r *Report) Counts() map[Severity]int {
	out := map[Severity]int{}
	for _, f := range r.Findings {
		out[f.Severity]++
	}
	return out
}

// Failed reports whether any finding fails the run: one at least as severe as failOn, or for
// FailOnThreat, a threat.
func Failed(findings []Finding, failOn string) bool {
	if failOn == "none" {
		return false
	}
	fails := failsGate(failOn)
	for i := range findings {
		if findings[i].IsAccepted() {
			continue
		}
		if fails(&findings[i]) {
			return true
		}
	}
	return false
}

// failsGate returns the test for one finding. An unknown or off threshold means error.
func failsGate(failOn string) func(*Finding) bool {
	if failOn == FailOnThreat {
		return (*Finding).IsThreat
	}
	threshold, ok := ParseSeverity(failOn)
	if !ok || threshold == SeverityOff {
		threshold = SeverityError
	}
	return func(f *Finding) bool { return f.failsAt(threshold) }
}

type item struct {
	kind    string
	abs     string
	domain  string
	cf      config.ContentFile
	owned   bool
	isDoc   bool // a markdown resource of a skill or command: body checks only
	itemDir string
	// targetOnly distinguishes unmanaged files from configured content, which
	// contributes to generated load budgets even when its lint findings are ignored.
	targetOnly bool
}

type runner struct {
	// indexless is set when the repository index listed no file: the picked targets then are the
	// only files the tree knows, so a check of "matches a tracked file" has nothing to compare with.
	indexless    bool
	projDirs     sync.Map // directory -> []string of the project directories at or above it (see projectDirs)
	cfg          *config.Config
	mcpOnce      sync.Once
	fakeTagOnce  sync.Once
	injOnce      sync.Once
	relaxedOnce  sync.Once
	secOnce      sync.Once
	fallbackOnce sync.Once
	fallbackMemo []config.ContentFile // the scoped-fallback skills, built once per run, see scopedFallbackSkills
	secRes       []secretPattern
	relMemo      sync.Map        // absolute path -> tree-relative path, see rel
	ctx          context.Context // bounds the git probes, see WithContext
	missingMu    sync.Mutex      // guards missing
	missing      []missingPath   // AR401 findings, see dropIgnoredMissing
	problems     []ScanProblem   // files the run could not lint, see noteUnreadable
	skillFiles   sync.Map        // skill directory -> every file below it, see stageSkillFiles
	skillTrees   sync.Map        // skill directory -> []*dirFile, see skillTree
	copyIdx      copyIndex       // the plugin renderings of WithGeneratedCopies, see aliasSource
	runMu        sync.Mutex      // guards addRun and the AR9E7 flag: scanner batches may report concurrently
	injRes       []gatedRe
	relaxedRes   []gatedRe
	fakeTagRe    *regexp.Regexp
	mcpEffective []config.MCPServer
	lc           config.LintConfig
	tree         *Tree
	baseRel      string
	cwd          string
	host         ambient.Host
	planned      PlannedFiles           // what a run would write, for the traps (WithPlanned)
	renderCopies func() []GeneratedCopy // the plugin renderings of the definitions (WithGeneratedCopies)
	reach        HarnessReach           // the harnesses that load each output (WithHarnessReach)
	exposure     ExposureSource         // the session exposure of the project (WithExposure)
	namesOnce    sync.Once
	namesMu      sync.Mutex
	harnessNames nameTables
	targets      *Targets     // files linted besides the content tree (WithTargets)
	outputs      []OutputFile // generated files linted besides the authored content (WithOutputs)
	cwdResolved  string       // cwd with its symlinks resolved, see display
	cwdOnce      sync.Once
	sev          map[string]Severity
	ignore       map[string]bool
	ignorePaths  []globMatcher
	ignoreRules  []ruleIgnore
	allow        []globMatcher
	skills       map[string]bool
	commands     map[string]bool
	agents       map[string]bool
	rules        map[string]bool
	contexts     map[string]bool
	items        []item
	docs         map[string]doc
	counter      tokens.Counter
	findings     []Finding
	// protected holds the codes the organization policy protects from every
	// suppression route; attempts records the routes a repository tried on them.
	protected map[string]bool
	// noInline holds the codes whose inline ignore comments the policy refuses.
	noInline map[string]bool
	attempts map[string]map[string]bool
	// forceSev replaces the severity of every finding while imported content is
	// scanned (lint.security.scan_imports).
	forceSev Severity
	// noInlineIgnore refuses `ai-rulez-lint-ignore` comments (served content).
	noInlineIgnore bool
	// inMemory marks a run over a Document: nothing beside its path is read, so
	// a manifest counts as unlocked whatever the host holds there.
	inMemory     bool
	opts         Options
	drift        []PluginDrift
	agentPlugins []AgentPluginFinding
	ard          []ard.Finding
	delivery     []DeliveryFinding
	verifiers    []VerifierFinding
	lockDrift    []LockDrift
	approvals    []ApprovalFinding
	sbom         []SBOMFinding
	okfBundles   []okfBundle
	llmsTxtFiles []LLMsTxtFile
	// deps records which file refers to which (both absolute): links, name
	// references, skill resources and hook scripts. --since uses it to report
	// files that refer to a changed file.
	deps  map[string]map[string]struct{}
	names map[string][]string
	// staleAccepts are the [[lint.accept]] entries reported as AR9I0.
	staleAccepts []staleAccept
	// leakage is what the leakage rules reported (see ar_exposure_leakage.go).
	leakage leakageRun
	// exampleGlobs are the lint.example_paths; exampleCache memoizes the
	// example-fence lines per file.
	exampleGlobs []globMatcher
	exampleCache map[string]map[int]bool
	// sel is the analyzer selection (nil: all); units counts what ran; cur is
	// the unit being executed.
	sel   map[string]bool
	units map[string]unitRun
	cur   *unitSpec
	// fmMCP caches the inline mcpServers of agent and skill frontmatter.
	fmMCP     []*mcpServer
	fmMCPDone bool
	// scanTexts memoizes the split text of each file (see scanTextOf).
	scanTexts map[string]cachedScanText
	// fileCache memoizes the raw text of each file read once per run (see
	// fileContent), so the item loop, the imported scan and the parallel scan
	// pre-pass read the same file once instead of once per caller.
	fileCache map[string]cachedFile
	// scanResults holds the per-file security scan precomputed by the parallel
	// pre-pass (see prefetchScans); securityScan replays it instead of scanning
	// the text again. Nil outside a run that prefetched.
	scanResults map[scanKey]*scanOutcome
}

// Options selects what a run does beyond the default strict checks.
type Options struct {
	// SecurityOnly keeps only the security family (AR0xx).
	SecurityOnly bool
	// SecretsOnly narrows a SecurityOnly run to the credential rule (AR001):
	// only the units that scan text for credentials run, and each text is
	// checked against the credential patterns alone. The AR001 findings are
	// those of the full security run; the others are not produced. It is for a
	// caller that reads nothing else from the report (the `generate` gate).
	SecretsOnly bool
	// External also runs the scanners configured in lint.external.
	External bool
	// AllowEgress names the [[lint.external]] scanners with egress = true that
	// may run in this invocation (--allow-egress).
	AllowEgress []string
	// Scanner holds the scanner baseline and suppression settings of --external.
	Scanner ScannerOptions
	// Analyzers runs only these analyzers (--analyzer). Empty uses the
	// [lint] analyzers setting, and then every analyzer.
	Analyzers []string
	// Cwd is the directory finding paths are shown relative to (the caller's
	// working directory); empty shows them as given.
	Cwd string
	// NeedDeps keeps the checks that build the reference graph running although
	// their analyzer is not selected: changed-only reporting (--since) needs it.
	NeedDeps bool
	// noScanPrefetch disables the parallel per-file scan pre-pass. It is
	// unexported and set only by tests, which compare the parallel and
	// sequential scan paths.
	noScanPrefetch bool
}

// PluginDrift describes a generated plugin whose content changed against the
// baseline while its declared version stayed the same.
type PluginDrift struct {
	// Plugin is the plugin name.
	Plugin string
	// File is the absolute path of the manifest that carries the version.
	File string
	// Version is the unchanged version.
	Version string
	// Changed lists some of the bundle files whose content changed.
	Changed []string
}

// Option adds inputs the runner cannot compute from the repository tree alone.
type Option func(*runner)

// WithHost injects the environment, clock and process runner the run may use
// (nil fields keep the real ones).
func WithHost(h ambient.Host) Option { return func(r *runner) { r.host = h } }

// WithTargets lints the files of t besides the content tree of the configuration:
// each is classified by name, place and content (see ResolveTargets) and checked
// like the files of the tree. The tree the run resolves references against gains
// the files, so an untracked target is found as well.
func WithTargets(t *Targets) Option { return func(r *runner) { r.targets = t } }

// WithContext bounds the git probes of the run (such as the ignore check of AR401) by ctx;
// without it they are unbounded.
func WithContext(ctx context.Context) Option { return func(r *runner) { r.ctx = ctx } }

// WithCwd sets the directory finding paths are shown relative to; without it
// they are shown as given.
func WithCwd(dir string) Option { return func(r *runner) { r.cwd = dir } }

// clock is the run's time: the injected clock, else the package clock.
// log is where the run reports: the host's, else the loaded config's (the CLI's
// logger when neither names one).
func (r *runner) log() logger.Logger {
	if r.host.Log != nil {
		return r.host.Log
	}
	return r.cfg.Log()
}

func (r *runner) clock() time.Time {
	if r.host.Clock != nil {
		return r.host.Clock.Now()
	}
	return now()
}

// WithPluginDrift supplies the plugin version drift to report as AR961.
func WithPluginDrift(drift []PluginDrift) Option {
	return func(r *runner) { r.drift = drift }
}

// newRunner builds the run state and its token counter.
func newRunner(cfg *config.Config, tree *Tree, so Options) (*runner, error) {
	counter, err := tokens.New("")
	if err != nil {
		return nil, fmt.Errorf("token counter: %w", err)
	}
	return &runner{ctx: scanContext(), cfg: cfg, tree: tree, docs: map[string]doc{}, counter: counter, opts: so, cwd: so.Cwd,
		deps: map[string]map[string]struct{}{}, names: map[string][]string{}}, nil
}

// selectAnalyzers chooses the analyzers to run: the caller's selection, the
// config's, or the security analyzer alone for --security-only.
func (r *runner) selectAnalyzers(so Options) {
	r.sel = parseSelection(so.Analyzers)
	if r.sel == nil {
		r.sel = parseSelection(r.lc.Analyzers)
	}
	if so.SecurityOnly && r.sel == nil {
		r.sel = map[string]bool{AnalyzerSecurity: true} // AR0xx is a subset of the security analyzer
	}
}

// Run lints one loaded configuration against the repository tree.
func Run(cfg *config.Config, tree *Tree, opts ...Option) (*Report, error) {
	return RunWith(cfg, tree, Options{}, opts...)
}

// RunWith is Run with the security and external-scanner options.
func RunWith(cfg *config.Config, tree *Tree, so Options, opts ...Option) (*Report, error) {
	ruleTables() // the registry (and what its families set up) exists before any check runs
	r, err := newRunner(cfg, tree, so)
	if err != nil {
		return nil, err
	}
	for _, opt := range opts {
		opt(r)
	}
	if cfg.Lint != nil {
		r.lc = *cfg.Lint
	}
	baseAbs, _ := filepath.Abs(cfg.BaseDir) //nolint:errcheck // falls back to the given dir
	r.baseRel = tree.Rel(baseAbs)
	if r.baseRel == "." {
		r.baseRel = ""
	}
	r.indexless = len(tree.files) == 0
	if r.targets != nil && len(r.targets.Files) > 0 {
		r.tree = tree.WithFiles(r.targets.Rels())
		tree = r.tree
	}
	r.resolveSettings()
	r.selectAnalyzers(so)
	r.collect()
	r.prefetchScans()
	for i := range r.items {
		if r.items[i].owned {
			r.checkItem(&r.items[i])
		}
	}
	r.checkOutputs()
	r.unit(unitOf("plain-targets", AnalyzerSecurity), r.scanPlainTargets)
	r.unit(depUnitOf("duplicates", AnalyzerDuplicates), r.checkDuplicates)
	r.unit(unitOf("mcp-command", AnalyzerMCP), r.checkMCP)
	r.unit(depUnitOf("settings-hooks", AnalyzerHooks), func() { r.checkHooks(baseAbs) })
	r.unit(depUnitOf("collapsed", AnalyzerDuplicates), r.checkCollapsed)
	r.unit(unitOf("unpinned", AnalyzerSecurity), r.checkUnpinned)
	r.unit(unitOf("delivery", AnalyzerDelivery, AnalyzerSecurity, AnalyzerLock), r.checkDelivery)
	r.unit(unitOf("imported", AnalyzerSecurity), r.scanImported)
	r.unit(unitOf("plugin-drift", AnalyzerPlugin), r.checkPluginDrift)
	r.unit(unitOf("agent-plugins", AnalyzerPlugin), r.checkAgentPlugins)
	r.unit(unitOf("ard", AnalyzerPlugin), r.checkARD)
	r.unit(unitOf("eval-runner", AnalyzerEvals), r.checkEvalRunner)
	r.unit(unitOf("roles", AnalyzerRoles), r.checkRoles)
	r.unit(unitOf("lock-drift", AnalyzerLock), r.checkLockDrift)
	r.unit(unitOf("okf", AnalyzerOKF), r.checkOKF)
	r.unit(unitOf("llmstxt", AnalyzerLLMsTxt), r.checkLLMsTxt)
	r.unit(unitOf("telemetry", AnalyzerConfig, AnalyzerSecurity), r.checkTelemetry)
	r.unit(unitOf("external-config", AnalyzerSecurity), r.checkExternalConfig)
	r.unit(unitOf("traps", AnalyzerTraps), r.checkTraps)
	r.unit(unitOf("verifiers", AnalyzerVerifiers), r.checkVerifiers)
	if so.External {
		r.unit(unitOf("external", AnalyzerSecurity), r.runExternal)
	}
	r.runRunChecks()
	r.unit(unitOf("settings-config", AnalyzerHooks, AnalyzerSecurity), r.checkSettingsConfig)
	r.unit(unitOf("llm-config", AnalyzerConfig, AnalyzerSecurity), r.checkLLMConfig)
	r.unit(unitOf("improve-config", AnalyzerEvals), r.checkImproveConfig)
	r.unit(unitOf("search-index", AnalyzerSearch, AnalyzerConfig), r.checkSearchIndex)
	r.dropIgnoredMissing()
	r.applyAccepts()
	r.reportSuppressionAttempts()
	r.checkMaxFindings()
	r.keepSelected()

	sort.SliceStable(r.findings, func(i, j int) bool {
		a, b := r.findings[i], r.findings[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Code < b.Code
	})
	assignIdentity(r.findings, tree, r.cwd)
	r.assignItems()
	rep := &Report{Root: r.display(baseAbs), Notices: r.targets.Notices(), Findings: r.findings, Protected: r.protected, ConfigFile: r.display(r.configFilePath()), PolicyWarn: r.policyWarn(), Deps: r.exportDeps(), Analyzers: SelectedAnalyzers(keys(r.sel)),
		Units: map[string]int{}, unitRuns: r.units, External: so.External, leakage: r.leakageView(), Problems: r.problems}
	for name, u := range r.units {
		rep.Units[name] = u.count
	}
	if p, ok := LookupProfile(r.lc.Profile); ok && p.Name != ProfileDefault {
		rep.Profile = p.Name
	}
	return rep, nil
}

func keys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	return out
}

// keepSelected drops the findings of analyzers outside the selection: a unit
// may report rules of an analyzer that was not asked for.
func (r *runner) keepSelected() {
	if r.sel == nil {
		return
	}
	kept := r.findings[:0:0]
	for i := range r.findings {
		if r.sel[AnalyzerFor(r.findings[i].Code).Name] {
			kept = append(kept, r.findings[i])
		}
	}
	r.findings = kept
}

func (r *runner) resolveSettings() {
	r.sev = map[string]Severity{}
	for _, rule := range ruleTables().rules {
		r.sev[rule.Code] = rule.Default
	}
	r.applyProfile()
	if r.lc.Description != nil && r.lc.Description.RequireUseWhen {
		r.sev[CodeDescriptionStyle] = SeverityWarning
	}
	if r.lc.Evals != nil && r.lc.Evals.Require {
		r.sev[CodeEvalsMissing] = SeverityWarning
	}
	if r.lc.AgentsMDOnly {
		r.sev[CodeClaudeMDShadow] = SeverityWarning
	}
	r.evalSettings()
	r.exposureCollisionSeverity()
	r.exposureStartBudgetSeverity()
	if r.cfg.LockEnforced() {
		// An unpinned remote or MCP package is a hole in an enforced lock, not a hint.
		r.sev[CodeUnpinnedRemote] = SeverityError
		r.sev[CodeMCPUnpinned] = SeverityError
	}
	for key, val := range r.lc.Severity {
		rule, ok := lookupRule(key)
		s, sok := ParseSeverity(val)
		if ok && sok {
			r.sev[rule.Code] = s
		}
	}
	r.ignore = map[string]bool{}
	for _, key := range r.lc.Ignore {
		if rule, ok := lookupRule(key); ok {
			r.ignore[rule.Code] = true
		}
	}
	r.applyPolicy()
	r.ignorePaths = compileGlobs(r.lc.IgnorePaths)
	r.ignoreRules = compileRuleIgnores(r.lc.IgnoreRules)
	r.exampleGlobs = compileGlobs(r.lc.ExamplePaths)
	r.allow = compileGlobs(r.lc.AllowPaths)
}

// compileGlobs compiles the valid patterns of a config list.
func compileGlobs(patterns []string) []globMatcher {
	var out []globMatcher
	for _, g := range patterns {
		if m, ok := newGlob(g); ok {
			out = append(out, m)
		}
	}
	return out
}

// ValidateSettings reports lint settings that name no known rule or severity,
// so a typo in config.toml does not silently disable a check.
func ValidateSettings(lc *config.LintConfig) []string {
	if lc == nil {
		return nil
	}
	var problems []string
	for _, a := range ValidateAnalyzerNames(lc.Analyzers) {
		problems = append(problems, fmt.Sprintf("lint.analyzers: unknown analyzer %q (use %s)", a, strings.Join(AnalyzerNames(), ", ")))
	}
	for _, key := range lc.Ignore {
		if _, ok := lookupRule(key); !ok {
			problems = append(problems, fmt.Sprintf("lint.ignore: unknown rule %q", key))
		}
	}
	for key, val := range lc.Severity {
		if _, ok := lookupRule(key); !ok {
			problems = append(problems, fmt.Sprintf("lint.severity: unknown rule %q", key))
		}
		if _, ok := ParseSeverity(val); !ok {
			problems = append(problems, fmt.Sprintf("lint.severity.%s: unknown severity %q", key, val))
		}
	}
	problems = append(problems, validateIgnoreRules(lc.IgnoreRules)...)
	problems = append(problems, validateAccepts(lc.Accept)...)
	for kind := range lc.Budgets {
		if _, ok := defaultBudgets[kind]; !ok {
			problems = append(problems, fmt.Sprintf("lint.budgets: unknown content kind %q", kind))
		}
	}
	for kind := range lc.RequireMetadata {
		if _, ok := defaultBudgets[kind]; !ok {
			problems = append(problems, fmt.Sprintf("lint.require_metadata: unknown content kind %q", kind))
		}
	}
	problems = append(problems, validateBudgetAndRisk(lc)...)
	problems = append(problems, validateNewSettings(lc)...)
	problems = append(problems, validateEvalSettings(lc)...)
	problems = append(problems, validateTraps(lc.Traps)...)
	problems = append(problems, validateBuiltinNames(lc.BuiltinNames)...)
	sort.Strings(problems)
	return problems
}

func (r *runner) display(abs string) string {
	if rel, err := filepath.Rel(r.cwd, abs); err == nil && !safefs.RelEscapes(rel) {
		return filepath.ToSlash(rel)
	}
	// A path built from the tree top has its symlinks resolved; the working
	// directory may be spelled through one (a temporary directory on macOS).
	r.cwdOnce.Do(func() { r.cwdResolved = gitutil.Resolve(r.cwd) })
	if r.cwdResolved != r.cwd {
		if rel, err := filepath.Rel(r.cwdResolved, abs); err == nil && !safefs.RelEscapes(rel) {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(abs)
}

// add records a finding unless it is disabled, ignored in config, or ignored
// by an inline `ai-rulez-lint-ignore` comment on the line or the one above.
func (r *runner) add(code, abs string, line int, format string, args ...any) {
	r.addWithSeverity(code, "", abs, line, format, args...)
}

// addWithSeverity is add with a caller-chosen severity in place of the rule's
// configured one; "" keeps it. A rule switched off stays off.
func (r *runner) addWithSeverity(code string, override Severity, abs string, line int, format string, args ...any) {
	r.audit(code)
	sev := r.sev[code]
	if override != "" && sev != SeverityOff {
		sev = override
	}
	if sev == SeverityOff || r.ignore[code] {
		return
	}
	if r.suppressed(code, abs, line) {
		return
	}
	if exampleAware[code] && r.inExample(abs, line) {
		return
	}
	if r.forceSev != "" {
		sev = r.forceSev
	}
	rule, _ := lookupRule(code) //nolint:errcheck // every emitted code is registered
	r.findings = append(r.findings, Finding{
		Code: code, Name: rule.Name, Severity: sev,
		File: r.display(abs), Line: max(line, 1),
		Message: fmt.Sprintf(format, args...),
		Root:    r.display(r.rootAbs()),
	})
}

// addMetric is add for a finding about a measurement n (see FindingMeta.Metric).
func (r *runner) addMetric(code, abs string, line, n int, format string, args ...any) {
	before := len(r.findings)
	r.add(code, abs, line, format, args...)
	if len(r.findings) > before {
		r.findings[before].meta().Metric = n
	}
}

func (r *runner) rootAbs() string {
	abs, _ := filepath.Abs(r.cfg.BaseDir) //nolint:errcheck // display only
	return abs
}

// configRel returns abs as a slash path relative to the configuration
// directory, or "" when it lies elsewhere.
func (r *runner) configRel(abs string) string {
	cd, err := filepath.Abs(r.cfg.ConfigDir)
	if err != nil {
		return ""
	}
	rel, rerr := filepath.Rel(gitutil.Resolve(cd), gitutil.Resolve(abs))
	if rerr != nil {
		return ""
	}
	return filepath.ToSlash(rel)
}

func (r *runner) pathIgnored(abs string) bool {
	return r.pathMatches(abs, r.ignorePaths)
}

// pathMatches reports whether abs matches one of globs, taken relative to the
// repository root or to the configuration directory.
func (r *runner) pathMatches(abs string, globs []globMatcher) bool {
	if len(globs) == 0 {
		return false
	}
	cands := []string{r.rel(abs)}
	if rel := r.configRel(abs); rel != "" {
		cands = append(cands, rel)
	}
	for _, c := range cands {
		for _, g := range globs {
			if c != "" && g.match(c) {
				return true
			}
		}
	}
	return false
}

func (r *runner) inlineIgnored(abs string, line int, code string) bool {
	if r.forceSev != "" || r.noInlineIgnore {
		return false // imported text cannot silence its own findings
	}
	d, ok := r.docs[abs]
	if !ok {
		return false
	}
	for _, idx := range []int{line - 1, line - 2} {
		if idx < 0 || idx >= len(d.lines) {
			continue
		}
		codes, found := ignoreDirective(d.lines[idx])
		if !found {
			continue
		}
		if len(codes) == 0 {
			return true
		}
		for _, c := range codes {
			if rule, known := lookupRule(c); known && rule.Code == code {
				return true
			}
		}
	}
	return false
}

func itemID(kind string, cf config.ContentFile) string {
	if kind == kindSkill {
		return config.SkillID(cf)
	}
	base := cf.Name
	if strings.EqualFold(base, "COMMAND") || strings.EqualFold(base, "SKILL") {
		base = filepath.Base(filepath.Dir(cf.Path))
	}
	if kind == kindCommand {
		base = strings.ToLower(strings.NewReplacer(" ", "-", "_", "-").Replace(base))
	}
	return base
}

func (r *runner) collect() {
	r.skills, r.commands, r.agents, r.rules = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	r.contexts = map[string]bool{}
	for _, n := range r.lc.KnownNames {
		n = strings.ToLower(n)
		r.skills[n], r.commands[n], r.agents[n], r.rules[n], r.contexts[n] = true, true, true, true, true
	}
	for _, n := range builtinSlash {
		r.commands[n] = true
	}
	for _, n := range builtinAgents {
		r.agents[n] = true
	}
	for _, n := range builtinSkills() {
		r.skills[n] = true
	}
	r.addInheritedNames()
	defer r.addTargetItems()
	c := r.cfg.Content
	if c == nil {
		return
	}
	configDir, _ := filepath.Abs(r.cfg.AuthoredRoot()) //nolint:errcheck // falls back to empty
	r.addTree(configDir, "", c.Rules, c.Context, c.Skills, c.Agents, c.Commands, c.Checks)
	names := make([]string, 0, len(c.Domains))
	for n := range c.Domains {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if d := c.Domains[n]; d != nil {
			r.addTree(configDir, n, d.Rules, d.Context, d.Skills, d.Agents, d.Commands, d.Checks)
		}
	}
}

func (r *runner) addTree(configDir, domain string, rules, contexts, skills, agents, commands, checks []config.ContentFile) {
	r.addItems(configDir, kindRule, domain, rules)
	r.addItems(configDir, kindContext, domain, contexts)
	r.addItems(configDir, kindSkill, domain, skills)
	r.addItems(configDir, kindAgent, domain, agents)
	r.addItems(configDir, kindCommand, domain, commands)
	r.addItems(configDir, kindCheck, domain, checks)
}

// contentNames lists the lower-case names an item answers to.
func contentNames(kind string, cf config.ContentFile) []string {
	names := []string{strings.ToLower(itemID(kind, cf))}
	if cf.Metadata == nil {
		return names
	}
	if n := strings.TrimSpace(cf.Metadata.Extra["name"]); n != "" {
		names = append(names, strings.ToLower(n))
	}
	for _, a := range cf.Metadata.Aliases {
		names = append(names, strings.ToLower(a))
	}
	return names
}

func (r *runner) addItems(configDir, kind, domain string, files []config.ContentFile) {
	set := map[string]map[string]bool{kindSkill: r.skills, kindCommand: r.commands, kindAgent: r.agents, kindRule: r.rules, kindContext: r.contexts}[kind]
	for i := range files {
		cf := files[i]
		abs, _ := filepath.Abs(cf.Path) //nolint:errcheck // keeps the raw path
		rel, err := filepath.Rel(configDir, abs)
		owned := err == nil && !safefs.RelEscapes(rel) && !strings.Contains(cf.Path, "://")
		for _, n := range contentNames(kind, cf) {
			if set != nil {
				set[n] = true
			}
			if r.names == nil {
				r.names = map[string][]string{}
			}
			r.names[n] = append(r.names[n], abs)
		}
		it := item{kind: kind, abs: abs, domain: domain, cf: cf, owned: owned}
		if base := strings.ToUpper(filepath.Base(abs)); owned && (base == "SKILL.MD" || base == "COMMAND.MD") {
			it.itemDir = filepath.Dir(abs)
		}
		r.items = append(r.items, it)
		if it.itemDir == "" {
			continue
		}
		for _, res := range cf.Resources {
			if strings.HasSuffix(strings.ToLower(res.RelPath), ".md") {
				r.items = append(r.items, item{
					kind: kind, abs: filepath.Join(it.itemDir, filepath.FromSlash(res.RelPath)), domain: domain,
					cf: config.ContentFile{Name: res.RelPath, Content: string(res.Content)}, owned: true, isDoc: true, itemDir: it.itemDir,
				})
			}
		}
	}
}
