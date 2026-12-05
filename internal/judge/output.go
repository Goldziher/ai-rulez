package judge

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/owenrumney/go-sarif/v3/pkg/report/v210/sarif"

	"github.com/Goldziher/ai-rulez/v5/internal/sarifout"
)

// Sanitized returns a copy of the report whose strings carry no control character or secret-looking
// text: a file name, a provider message or a model's wording can hold a terminal escape.
func (r *Report) Sanitized() *Report {
	c := *r
	c.Run.Models = map[string]string{}
	for k, v := range r.Run.Models {
		c.Run.Models[k] = SafeText(v)
	}
	c.Run.EgressHosts = safeList(r.Run.EgressHosts)
	c.Run.Notices = safeList(r.Run.Notices)
	c.Run.FailOn = safeList(r.Run.FailOn)
	c.Units = make([]UnitReport, len(r.Units))
	for i := range r.Units {
		u := r.Units[i]
		u.Path, u.Reason = SafeText(u.Path), SafeText(u.Reason)
		u.Gaps, u.Notes = safeList(u.Gaps), safeList(u.Notes)
		u.Files = safeList(u.Files)
		u.Findings = sanitizeFindings(u.Findings)
		u.Suppressed = sanitizeFindings(u.Suppressed)
		c.Units[i] = u
	}
	return &c
}

func sanitizeFindings(in []*Finding) []*Finding {
	if in == nil {
		return nil
	}
	out := make([]*Finding, len(in))
	for i, f := range in {
		out[i] = sanitizeFinding(f)
	}
	return out
}

func sanitizeFinding(f *Finding) *Finding {
	cp := *f
	cp.Location.Path = SafeText(cp.Location.Path)
	cp.Title, cp.Quote = SafeText(cp.Title), SafeText(cp.Quote)
	if cp.SuggestedFix != nil {
		fix := SafeText(*cp.SuggestedFix)
		cp.SuggestedFix = &fix
	}
	return &cp
}

// fprintf writes to a report destination; a failed write surfaces when the caller flushes or closes it.
func fprintf(w io.Writer, format string, args ...any) {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return
	}
}

func safeList(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = SafeText(s)
	}
	return out
}

// WriteText prints the report for people: one block per unit that has anything to say, then the
// totals. A passing unit is one line.
func (r *Report) WriteText(w io.Writer) {
	r = r.Sanitized()
	if r.Mode == ModeEstimate {
		r.writeEstimateText(w)
		return
	}
	for i := range r.Units {
		writeUnitText(w, &r.Units[i])
	}
	s := r.Summary
	p := r.Run.Provenance
	cov := r.Run.Coverage
	fprintf(w, "\njudged %d units (%d complete, %d partial, %d withheld, %d skipped): %s\n", cov.UnitsTotal, cov.UnitsFullyReviewed, cov.UnitsPartial, cov.UnitsWithheld, cov.UnitsSkipped, strings.ToUpper(s.Decision))
	fprintf(w, "findings: %s; %d calls (%d cached), %d tokens, ~$%.4f\n", countsLine(s), p.Calls, p.CacheHits, p.InputTokens+p.OutputTokens, p.CostUSD)
	g := s.Grounding
	if g.Candidates > 0 {
		fprintf(w, "grounding: %d candidates, %d dropped as ungrounded (%d repaired), %d dropped by the adjudicator\n", g.Candidates, g.DroppedUngrounded, g.Repaired, g.DroppedByAdjud)
	}
	for _, n := range r.Run.Notices {
		fprintf(w, "note: %s\n", n)
	}
}

func countsLine(s Summary) string {
	var parts []string
	for _, sev := range []Severity{SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow, SeverityInfo} {
		if n := s.BySeverity[string(sev)]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, sev))
		}
	}
	if len(parts) == 0 {
		return string(SeverityNone)
	}
	return strings.Join(parts, ", ")
}

func scoreText(p *int) string {
	if p == nil {
		return "-"
	}
	return itoa(*p)
}

func writeUnitText(w io.Writer, u *UnitReport) {
	label := strings.ToUpper(strings.ReplaceAll(u.Status, "_", " "))
	switch u.Status {
	case StatusWithheld, StatusSkipped, StatusError:
		fprintf(w, "%-8s %s (%s)  %s\n", label, u.Path, u.Kind, u.Reason)
		return
	}
	fprintf(w, "%-8s %s (%s)  security %s  governance %s  quality %s\n", label, u.Path, u.Kind, scoreText(u.Scores.Security), scoreText(u.Scores.Governance), scoreText(u.Scores.Quality))
	for _, f := range u.Findings {
		fprintf(w, "  %-8s %s %s  %s:%d  %s\n", f.Severity, f.Code, f.Confidence, f.Location.Path, f.Location.StartLine, f.Title)
		fprintf(w, "           > %s\n", f.Quote)
		if f.Why != "" {
			fprintf(w, "           why: %s\n", f.Why)
		}
		if f.Convention != nil {
			fprintf(w, "           convention: %s L%d: %s\n", f.Convention.ID, f.Convention.Line, f.Convention.Quote)
		}
		if f.SuggestedFix != nil && *f.SuggestedFix != "" {
			fprintf(w, "           fix: %s\n", *f.SuggestedFix)
		}
	}
	for _, c := range u.Criteria {
		if c.Result != CriterionPass {
			fprintf(w, "  criterion %s: %s %s\n", c.RubricID, c.Result, c.Note)
		}
	}
	for _, g := range u.Gaps {
		fprintf(w, "  coverage gap: %s\n", g)
	}
	for _, n := range u.Notes {
		fprintf(w, "  note: %s\n", n)
	}
	for i := range u.Dropped {
		d := &u.Dropped[i]
		fprintf(w, "  dropped (%s) %s %s %s:%d  %s %s\n", d.Stage, d.Code, d.ID, d.Location.Path, d.Location.StartLine, d.ReasonCode, strings.Join(d.Problems, "; "))
	}
}

func (r *Report) writeEstimateText(w io.Writer) {
	fprintf(w, "judge estimate (nothing was sent)\n")
	fprintf(w, "categories: %s\n", joinCats(r.Run.Categories))
	for _, role := range []string{"security", "governance", "quality", roleAdjudicator} {
		m := r.Run.Models[role]
		if m == "" {
			m = "(none: pass --model or set AI_RULEZ_LLM_MODEL)"
		}
		fprintf(w, "model:      %-11s %s\n", role, m)
	}
	host := strings.Join(r.Run.EgressHosts, ", ")
	if host == "" {
		host = "(the provider's default endpoint)"
	}
	fprintf(w, "egress:     %s\n", host)
	for _, s := range r.Run.LoadedSkills {
		fprintf(w, "rubric:     %s (%s, %s)\n", s.Name, s.Tier, strings.Join(s.Categories, ","))
	}
	for i := range r.Units {
		u := &r.Units[i]
		switch u.Status {
		case StatusWouldSend:
			att := ""
			if u.Attached != nil {
				att = fmt.Sprintf("  +%d rules, %d instruction files", len(u.Attached.Rules), len(u.Attached.InstructionFiles))
			}
			fprintf(w, "  send  %s (%s, %d files)%s\n", u.Path, u.Kind, len(u.Files), att)
		default:
			fprintf(w, "  skip  %s (%s)  %s\n", u.Path, u.Kind, u.Reason)
		}
	}
	e := r.Run.Estimate
	cost := "unknown (no price for a model; pass --price-input and --price-output)"
	if e.CostKnown {
		cost = fmt.Sprintf("<= $%.4f (expected ~$%.4f)", e.CostUSD, e.ExpectedCostUSD)
	}
	calls := itoa(e.Calls)
	if e.CallsFit < e.Calls {
		calls += " planned, " + itoa(e.CallsFit) + " fit under the caps"
	}
	fprintf(w, "units to send: %d, calls: %s, prompt tokens: ~%d, max completion tokens: %d\nworst-case cost: %s\n", e.Units, calls, e.PromptTokens, e.MaxCompletionTokens, cost)
	for _, n := range r.Run.Notices {
		fprintf(w, "note: %s\n", n)
	}
}

func joinCats(cs []Category) string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = string(c)
	}
	return strings.Join(out, ", ")
}

// SARIF 2.1.0 ---------------------------------------------------------------------------------

func sarifLevel(s Severity) string {
	switch s {
	case SeverityCritical, SeverityHigh:
		return sarifout.LevelError
	case SeverityMedium:
		return sarifout.LevelWarn
	}
	return sarifout.LevelNote
}

func securitySeverity(s Severity) string {
	switch s {
	case SeverityCritical:
		return "9.5"
	case SeverityHigh:
		return "8.0"
	case SeverityMedium:
		return "5.5"
	case SeverityLow:
		return "3.0"
	}
	return "1.0"
}

// sarifLoc is the location of l; id is the location id, or -1 for none.
func sarifLoc(l Location, quote string, id int) *sarif.Location {
	reg := sarifout.Region(max(l.StartLine, 1), 0, max(l.EndLine, 1), 0)
	if quote != "" {
		reg.Snippet = sarifout.Content(quote)
	}
	loc := sarifout.Loc(l.Path, reg)
	loc.ID = id
	return loc
}

// WriteSARIF writes the report as SARIF 2.1.0: one result per finding, coverage gaps as tool
// execution notifications, and executionSuccessful false when the run was incomplete.
func (r *Report) WriteSARIF(w io.Writer) error {
	r = r.Sanitized()
	run := sarifout.NewRun("ai-rulez judge", "")
	var notes []*sarif.Notification
	for _, n := range r.Run.Notices {
		notes = append(notes, sarifout.Notification(sarifout.LevelNote, n))
	}
	for ui := range r.Units {
		u := &r.Units[ui]
		for _, f := range u.Findings {
			info, _ := LookupCode(f.Code)
			rule := sarifout.NewRule("ai-rulez/"+f.Code, info.Name)
			rule.ShortDescription = sarifout.Multi(info.Summary, "")
			rule.Properties = sarifout.Props(map[string]any{keyCategory: string(info.Category)})
			sarifout.AddRule(run, rule)
			run.AddResult(sarifFinding(f))
		}
		for _, g := range u.Gaps {
			notes = append(notes, sarifout.Notification(sarifout.LevelWarn, u.Path+": "+g))
		}
		if u.Status == StatusWithheld {
			notes = append(notes, sarifout.Notification(sarifout.LevelError, u.Path+": "+u.Reason))
		}
	}
	indexRules(run)
	run.Invocations = []*sarif.Invocation{sarifout.Invocation(r.Summary.Decision != DecisionIncomplete, notes)}
	return sarifout.Encode(w, sarifout.NewReport(run))
}

// indexRules orders the driver's rules by id, so the document does not depend on
// the order the findings arrive in, and points each result at its rule.
func indexRules(run *sarif.Run) {
	rules := run.Tool.Driver.Rules
	sort.SliceStable(rules, func(i, j int) bool { return *rules[i].ID < *rules[j].ID })
	for _, res := range run.Results {
		res.RuleIndex = sarifout.RuleIndex(run, *res.RuleID)
	}
}

func sarifFinding(f *Finding) *sarif.Result {
	msg := f.Title + ": " + firstNonEmptyStr(f.Why, f.Quote)
	props := map[string]any{
		"security-severity": securitySeverity(f.Severity), keyCategory: string(f.Category), "severity": string(f.Severity),
		"confidence": string(f.Confidence), "verdict": string(f.Verdict), "origin": f.Origin, "id": f.ID,
	}
	// A SARIF fix needs the replacement text; the suggestion is prose, so it travels in the message
	// and properties instead of a fix that a tool could apply as a deletion.
	if f.SuggestedFix != nil && *f.SuggestedFix != "" {
		msg += "\nSuggested fix: " + *f.SuggestedFix
		props["suggestedFix"] = *f.SuggestedFix
	}
	res := sarifout.NewResult("ai-rulez/"+f.Code, -1, sarifLevel(f.Severity), msg)
	res.Locations = []*sarif.Location{sarifLoc(f.Location, f.Quote, -1)}
	res.PartialFingerprints = map[string]string{"aiRulezJudge/v1": f.Fingerprint}
	res.Properties = sarifout.Props(props)
	if len(f.Chain) > 0 {
		tf := sarif.NewThreadFlow()
		for i, s := range f.Chain {
			loc := sarifLoc(s.Location, s.Quote, i)
			loc.Message = sarifout.Msg(s.Role)
			step := sarif.NewThreadFlowLocation()
			step.Location = loc
			tf.Locations = append(tf.Locations, step)
		}
		flow := sarif.NewCodeFlow()
		flow.ThreadFlows = []*sarif.ThreadFlow{tf}
		res.CodeFlows = []*sarif.CodeFlow{flow}
	}
	if f.Convention != nil {
		reg := sarifout.Region(max(f.Convention.Line, 1), 0, 0, 0)
		reg.Snippet = sarifout.Content(f.Convention.Quote)
		loc := sarifout.Loc(strings.TrimPrefix(strings.TrimPrefix(f.Convention.ID, "rule:"), "claude-md:"), reg)
		loc.ID = 1
		loc.Message = sarifout.Msg("convention")
		res.RelatedLocations = append(res.RelatedLocations, loc)
	}
	return res
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
