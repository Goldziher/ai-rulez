package sarifout

import (
	"encoding/json"
	"io"
	"reflect"

	"github.com/owenrumney/go-sarif/v3/pkg/report/v210/sarif"
	"github.com/samber/oops"
)

// Every producer (lint, verifiers, review, judge) builds its document from the
// go-sarif v3 SARIF 2.1.0 model and writes it with Encode. The helpers below
// hold what the producers share: how a path becomes a location, how a rule is
// registered and indexed, and how the document is written.

// NewReport returns a SARIF 2.1.0 report of runs, tagged with the schema URL
// ai-rulez publishes.
func NewReport(runs ...*sarif.Run) *sarif.Report {
	r := sarif.NewReport()
	r.Schema = Schema
	r.Runs = append(r.Runs, runs...)
	return r
}

// NewRun returns a run of the tool name. An empty version is omitted. The run's
// results array is always present, as the schema requires for a run that
// completed.
func NewRun(name, version string) *sarif.Run {
	run := sarif.NewRunWithInformationURI(name, InformURI)
	if version != "" {
		run.Tool.Driver.Version = Ptr(version)
	}
	return run
}

// Encode writes r as indented JSON followed by a newline.
func Encode(w io.Writer, r *sarif.Report) error {
	if err := r.PrettyWrite(w); err != nil {
		return oops.Wrapf(err, "write SARIF")
	}
	if _, err := io.WriteString(w, "\n"); err != nil {
		return oops.Wrapf(err, "write SARIF")
	}
	return nil
}

// Validate reports whether doc, a SARIF JSON document, conforms to the SARIF
// 2.1.0 schema. The library validates its model, not the text, so a property it
// does not carry would vanish and a missing required one would turn into null
// before the schema saw them: the document must also come back from the model
// unchanged.
func Validate(doc []byte) error {
	r, err := sarif.FromBytes(doc, sarif.WithStrictValidation())
	if err != nil {
		return oops.Wrapf(err, "read SARIF")
	}
	if err := sameAsModel(doc, r); err != nil {
		return err
	}
	return oops.Wrapf(r.Validate(), "validate SARIF")
}

// sameAsModel reports an error when doc differs from r as the model writes it.
func sameAsModel(doc []byte, r *sarif.Report) error {
	written, err := json.Marshal(r)
	if err != nil {
		return oops.Wrapf(err, "write SARIF model")
	}
	var want, got any
	if err := json.Unmarshal(doc, &want); err != nil {
		return oops.Wrapf(err, "read SARIF")
	}
	if err := json.Unmarshal(written, &got); err != nil {
		return oops.Wrapf(err, "read SARIF model")
	}
	if !reflect.DeepEqual(want, got) {
		return oops.Errorf("SARIF document has a missing required property or one the SARIF model does not define")
	}
	return nil
}

// Ptr returns a pointer to v.
func Ptr[T any](v T) *T { return &v }

// Msg is a plain-text message.
func Msg(text string) *sarif.Message {
	m := sarif.NewMessage()
	m.Text = &text
	return m
}

// Multi is a message with an optional markdown form.
func Multi(text, markdown string) *sarif.MultiformatMessageString {
	m := sarif.NewMultiformatMessageString()
	m.Text = &text
	if markdown != "" {
		m.Markdown = &markdown
	}
	return m
}

// Props returns a property bag of kv and tags, or nil when both are empty so the
// bag is left out of the document.
func Props(kv map[string]any, tags ...string) *sarif.PropertyBag {
	if len(kv) == 0 && len(tags) == 0 {
		return nil
	}
	bag := sarif.NewPropertyBag()
	for k, v := range kv {
		bag.Add(k, v)
	}
	bag.Tags = tags
	return bag
}

// NewRule returns a rule of id and name with the short description set to name.
func NewRule(id, name string) *sarif.ReportingDescriptor {
	r := sarif.NewReportingDescriptor()
	r.ID = &id
	r.Name = &name
	r.ShortDescription = Multi(name, "")
	return r
}

// WithLevel sets the default level of a rule.
func WithLevel(r *sarif.ReportingDescriptor, level string) *sarif.ReportingDescriptor {
	cfg := sarif.NewReportingConfiguration()
	cfg.Level = level
	r.DefaultConfiguration = cfg
	return r
}

// AddRule registers rule on the run's driver unless a rule of the same id is
// there, and returns the rule's index. Rules keep the order they are added in.
func AddRule(run *sarif.Run, rule *sarif.ReportingDescriptor) int {
	if i := RuleIndex(run, *rule.ID); i >= 0 {
		return i
	}
	run.Tool.Driver.Rules = append(run.Tool.Driver.Rules, rule)
	return len(run.Tool.Driver.Rules) - 1
}

// RuleIndex returns the index of the driver rule of id, or -1. Unlike the
// library's lookup it also finds the empty id, which a baseline entry without a
// rule code reports under.
func RuleIndex(run *sarif.Run, id string) int {
	for i, r := range run.Tool.Driver.Rules {
		if r.ID != nil && *r.ID == id {
			return i
		}
	}
	return -1
}

// NewResult returns a failing result of the rule at ruleIndex.
func NewResult(ruleID string, ruleIndex int, level, message string) *sarif.Result {
	res := sarif.NewRuleResult(ruleID).WithRuleIndex(ruleIndex)
	res.Level = level
	res.Message = Msg(message)
	return res
}

// Region returns the region of lines and columns; a zero field is left unset.
func Region(startLine, startColumn, endLine, endColumn int) *sarif.Region {
	r := sarif.NewRegion()
	if startLine > 0 {
		r.StartLine = &startLine
	}
	if startColumn > 0 {
		r.StartColumn = &startColumn
	}
	if endLine > 0 {
		r.EndLine = &endLine
	}
	if endColumn > 0 {
		r.EndColumn = &endColumn
	}
	return r
}

// Artifact locates path as an artifact location.
func Artifact(path string) *sarif.ArtifactLocation {
	uri, base := ArtifactURI(path)
	a := sarif.NewArtifactLocation()
	a.URI = &uri
	if base != "" {
		a.URIBaseID = &base
	}
	return a
}

// Loc returns the physical location of path with an optional region; a nil
// region or one without a start line is left out.
func Loc(path string, region *sarif.Region) *sarif.Location {
	phys := sarif.NewPhysicalLocation()
	phys.ArtifactLocation = Artifact(path)
	if region != nil && region.StartLine != nil {
		phys.Region = region
	}
	loc := sarif.NewLocation()
	loc.PhysicalLocation = phys
	return loc
}

// Notification returns a tool notification of level and message.
func Notification(level, message string, locs ...*sarif.Location) *sarif.Notification {
	n := sarif.NewNotification()
	n.Level = level
	n.Message = Msg(message)
	n.Locations = append(n.Locations, locs...)
	return n
}

// Invocation returns the run's invocation; successful says whether the tool ran
// to completion.
func Invocation(successful bool, notes []*sarif.Notification) *sarif.Invocation {
	inv := sarif.NewInvocation()
	inv.ExecutionSuccessful = &successful
	inv.ToolExecutionNotifications = append(inv.ToolExecutionNotifications, notes...)
	return inv
}

// Content is inserted or quoted text.
func Content(text string) *sarif.ArtifactContent {
	c := sarif.NewArtifactContent()
	c.Text = &text
	return c
}
