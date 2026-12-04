package verifiers

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strconv"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/internal/sarifout"
)

const (
	// fingerprintKey names the partial fingerprint; bump the suffix when the
	// recipe changes.
	fingerprintKey = "aiRulezVerifier/v1"
)

// WriteSARIF writes failures and invalid declarations as SARIF 2.1.0. Each
// result carries the verifier id and the declaring rule or skill (as a related
// location and in properties); the fingerprint is stable across line shifts.
func WriteSARIF(w io.Writer, r *Report, version string) error {
	var (
		rules   sarifout.RuleSet
		results = []sarifout.Result{}
		notes   []sarifout.Notification
	)
	for i := range r.Results {
		res := &r.Results[i]
		if res.Status == StatusError && res.Code == "" {
			notes = append(notes, sarifout.Notification{Level: severityError, Message: sarifout.Text{Text: res.Name + ": " + res.Message}})
			continue
		}
		if res.Status == StatusSkipped {
			notes = append(notes, sarifout.Notification{Level: "note", Message: sarifout.Text{Text: res.Code + " " + res.Name + ": " + res.Message}})
			continue
		}
		if res.Status != StatusFail && res.Status != StatusError {
			continue
		}
		ruleID := res.Name
		if res.Code != "" {
			ruleID = res.Code + "/" + res.Name
		}
		results = append(results, sarifResultsFor(res, ruleID, rules.Add(sarifRuleFor(ruleID, res)))...)
	}
	if r.Err != nil {
		notes = append(notes, sarifout.Notification{Level: severityError, Message: sarifout.Text{Text: "run failed: " + sanitize(r.Err.Error())}})
	}
	return sarifout.Encode(w, sarifout.NewLog(sarifout.Run{
		Tool:        sarifout.Tool{Driver: sarifout.Driver{Name: "ai-rulez verifiers", Version: version, InformationURI: sarifout.InformURI, Rules: rules.Rules()}},
		Invocations: []sarifout.Invocation{{ExecutionSuccessful: !hasErrorNote(notes) && r.Err == nil, Notifications: notes}},
		Results:     results,
	}))
}

func sarifRuleFor(ruleID string, res *Result) sarifout.Rule {
	desc := res.Description
	if desc == "" && res.Target != nil {
		desc = res.Message
	}
	if desc == "" {
		desc = "verifier " + res.Name + " (" + res.Type + ")"
	}
	rule := sarifout.Rule{ID: ruleID, Name: res.Name, ShortDescription: &sarifout.Text{Text: sanitize(desc)}, Properties: map[string]any{}}
	if res.Target != nil {
		setIf(rule.Properties, "rule", res.Target.ID)
		setIf(rule.Properties, "kind", res.Target.Kind)
	}
	if res.Fix != "" {
		rule.Help = &sarifout.Text{Text: sanitize(res.Fix)}
	}
	return rule
}

// setIf stores a non-empty value under key.
func setIf(props map[string]any, key, value string) {
	if value != "" {
		props[key] = value
	}
}

func sarifResultsFor(res *Result, ruleID string, idx int) []sarifout.Result {
	level := sarifout.Level(res.Severity)
	if res.Status == StatusError {
		level = sarifout.LevelError
	}
	findings := res.Findings
	if len(findings) == 0 {
		findings = []Finding{{Message: res.Message}}
	}
	out := make([]sarifout.Result, 0, len(findings))
	seen := map[string]int{}
	for _, f := range findings {
		msg := f.Message
		if res.Target != nil && res.Message != "" && res.Message != summarize(res.Findings) && len(res.Findings) > 0 {
			msg = res.Message + " (" + f.Message + ")"
		}
		props := map[string]any{"verifier": res.Name, "code": res.Code}
		setIf(props, "fix", sanitize(res.Fix))
		sr := sarifout.Result{
			RuleID: ruleID, RuleIndex: sarifout.Index(idx), Level: level, Message: sarifout.Text{Text: sanitize(msg)},
			PartialFingerprints: map[string]string{fingerprintKey: occurrenceFingerprint(seen, res.Name, f)},
			Properties:          props,
		}
		if res.Target != nil {
			setIf(props, "rule", res.Target.ID)
			setIf(props, "kind", res.Target.Kind)
			if res.Target.Path != "" {
				rel := physical(res.Target.Path, res.Target.Line)
				rel.ID = 1
				rel.Message = &sarifout.Text{Text: "declared by " + res.Target.Kind + " " + sanitize(res.Target.ID)}
				sr.RelatedLocations = []sarifout.Location{rel}
			}
		}
		switch {
		case f.File != "":
			sr.Locations = []sarifout.Location{physical(f.File, f.Line)}
		case res.Target != nil && res.Target.Path != "":
			sr.Locations = []sarifout.Location{physical(res.Target.Path, res.Target.Line)}
		case res.Source != "":
			sr.Locations = []sarifout.Location{physical(res.Source, 0)}
		}
		out = append(out, sr)
	}
	return out
}

func physical(p string, line int) sarifout.Location {
	return sarifout.Loc(sanitize(p), sarifout.Region{StartLine: line})
}

// occurrenceFingerprint is fingerprint with a counter for findings that hash the
// same (two matches of one pattern in a file), so each result stays distinct and
// the numbering does not depend on line numbers.
func occurrenceFingerprint(seen map[string]int, verifier string, f Finding) string {
	fp := fingerprint(verifier, f)
	seen[fp]++
	if n := seen[fp]; n > 1 {
		return fingerprint(verifier+"#"+strconv.Itoa(n), f)
	}
	return fp
}

// fingerprint hashes the verifier id, the subject path and the normalized
// matched text, so moving a violation to another line keeps its identity.
func fingerprint(verifier string, f Finding) string {
	text := f.Match
	if text == "" {
		text = f.Message
	}
	sum := sha256.Sum256([]byte(verifier + "\x00" + f.File + "\x00" + strings.Join(strings.Fields(text), " ")))
	return hex.EncodeToString(sum[:])
}

// hasErrorNote reports whether a notification is an error; a skipped verifier's
// "note" does not make the invocation unsuccessful.
func hasErrorNote(notes []sarifout.Notification) bool {
	for _, n := range notes {
		if n.Level == "error" {
			return true
		}
	}
	return false
}
