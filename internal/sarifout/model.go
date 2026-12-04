package sarifout

import (
	"encoding/json"
	"io"
	"sort"

	"github.com/samber/oops"
)

// The types below are the subset of SARIF 2.1.0 that ai-rulez writes. Every
// producer (lint, verifiers, review, judge) builds a Log from them and calls
// Encode, so the document shape, the field names and the omission rules live in
// one place. A field a producer does not set is omitted.

// Log is a SARIF 2.1.0 log.
type Log struct {
	Schema  string `json:"$schema"`
	Version string `json:"version"`
	Runs    []Run  `json:"runs"`
}

// NewLog returns a SARIF 2.1.0 log of runs.
func NewLog(runs ...Run) Log {
	return Log{Schema: Schema, Version: Version, Runs: runs}
}

// Encode writes log as indented JSON followed by a newline.
func Encode(w io.Writer, log Log) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(log); err != nil {
		return oops.Wrapf(err, "write SARIF")
	}
	return nil
}

// Run is one invocation of a tool.
type Run struct {
	Tool        Tool         `json:"tool"`
	Invocations []Invocation `json:"invocations,omitempty"`
	// OriginalURIBaseIDs says what each uriBaseId (such as %SRCROOT%) stands for.
	OriginalURIBaseIDs map[string]Artifact `json:"originalUriBaseIds,omitempty"`
	Results            []Result            `json:"results"`
	Taxonomies         []Taxonomy          `json:"taxonomies,omitempty"`
	Properties         map[string]any      `json:"properties,omitempty"`
}

// Tool describes the analysis tool.
type Tool struct {
	Driver Driver `json:"driver"`
}

// Driver is the tool component that defines the rules.
type Driver struct {
	Name           string `json:"name"`
	Version        string `json:"version,omitempty"`
	InformationURI string `json:"informationUri"`
	Rules          []Rule `json:"rules"`
}

// Taxonomy classifies rules, such as the check families (analyzers).
type Taxonomy struct {
	Name             string `json:"name"`
	ShortDescription *Text  `json:"shortDescription,omitempty"`
	Taxa             []Rule `json:"taxa"`
}

// Text is a message or description; Markdown is the optional rich form.
type Text struct {
	Text     string `json:"text"`
	Markdown string `json:"markdown,omitempty"`
}

// Rule is a reportingDescriptor: a rule of the driver or a taxon.
type Rule struct {
	ID                   string         `json:"id"`
	Name                 string         `json:"name,omitempty"`
	ShortDescription     *Text          `json:"shortDescription,omitempty"`
	FullDescription      *Text          `json:"fullDescription,omitempty"`
	Help                 *Text          `json:"help,omitempty"`
	HelpURI              string         `json:"helpUri,omitempty"`
	DefaultConfiguration *Configuration `json:"defaultConfiguration,omitempty"`
	Relationships        []Relationship `json:"relationships,omitempty"`
	Properties           map[string]any `json:"properties,omitempty"`
}

// Configuration is a rule's default configuration.
type Configuration struct {
	Level string `json:"level"`
}

// Relationship links a rule to a taxon.
type Relationship struct {
	Target Reference `json:"target"`
	Kinds  []string  `json:"kinds,omitempty"`
}

// Reference points at a descriptor of a tool component.
type Reference struct {
	ID            string        `json:"id"`
	ToolComponent ComponentName `json:"toolComponent"`
}

// ComponentName names a tool component.
type ComponentName struct {
	Name string `json:"name"`
}

// Invocation describes one run of the tool.
type Invocation struct {
	ExecutionSuccessful bool `json:"executionSuccessful"`
	// WorkingDirectory is set only when the caller chose to disclose it.
	WorkingDirectory *Artifact      `json:"workingDirectory,omitempty"`
	Notifications    []Notification `json:"toolExecutionNotifications,omitempty"`
}

// Notification is a problem of the run itself: a scan that skipped or truncated
// something, a verifier that could not run.
type Notification struct {
	Level     string     `json:"level"`
	Message   Text       `json:"message"`
	Locations []Location `json:"locations,omitempty"`
}

// Result is one finding.
type Result struct {
	RuleID              string            `json:"ruleId"`
	RuleIndex           *int              `json:"ruleIndex,omitempty"`
	Level               string            `json:"level"`
	Message             Text              `json:"message"`
	Locations           []Location        `json:"locations,omitempty"`
	RelatedLocations    []Location        `json:"relatedLocations,omitempty"`
	CodeFlows           []CodeFlow        `json:"codeFlows,omitempty"`
	PartialFingerprints map[string]string `json:"partialFingerprints,omitempty"`
	Fixes               []Fix             `json:"fixes,omitempty"`
	Suppressions        []Suppression     `json:"suppressions,omitempty"`
	// BaselineState is new, unchanged, updated or absent; empty without a baseline.
	BaselineState string         `json:"baselineState,omitempty"`
	Properties    map[string]any `json:"properties,omitempty"`
}

// Suppression records that a result was accepted or ignored; it stays in the log.
type Suppression struct {
	Kind          string `json:"kind"`
	Status        string `json:"status,omitempty"`
	Justification string `json:"justification,omitempty"`
}

// Location is a physical place, logical places, or both.
type Location struct {
	ID               int            `json:"id,omitempty"`
	PhysicalLocation *Physical      `json:"physicalLocation,omitempty"`
	LogicalLocations []Logical      `json:"logicalLocations,omitempty"`
	Message          *Text          `json:"message,omitempty"`
	Properties       map[string]any `json:"properties,omitempty"`
}

// Physical is a file and an optional region of it.
type Physical struct {
	ArtifactLocation Artifact `json:"artifactLocation"`
	Region           *Region  `json:"region,omitempty"`
}

// Artifact locates a file.
type Artifact struct {
	URI         string `json:"uri,omitempty"`
	URIBaseID   string `json:"uriBaseId,omitempty"`
	Description *Text  `json:"description,omitempty"`
}

// Region is a line and column range; unset (zero) fields are omitted.
type Region struct {
	StartLine   int   `json:"startLine"`
	StartColumn int   `json:"startColumn,omitempty"`
	EndLine     int   `json:"endLine,omitempty"`
	EndColumn   int   `json:"endColumn,omitempty"`
	Snippet     *Text `json:"snippet,omitempty"`
}

// Logical is a named place that is not a file position: an item and its scope.
type Logical struct {
	Name               string `json:"name"`
	FullyQualifiedName string `json:"fullyQualifiedName,omitempty"`
	Kind               string `json:"kind,omitempty"`
}

// CodeFlow is the chain of locations that leads to a result.
type CodeFlow struct {
	ThreadFlows []ThreadFlow `json:"threadFlows"`
}

// ThreadFlow is one chain of a CodeFlow.
type ThreadFlow struct {
	Locations []ThreadFlowLocation `json:"locations"`
}

// ThreadFlowLocation is one step of a ThreadFlow.
type ThreadFlowLocation struct {
	Location Location `json:"location"`
}

// Fix is a change that resolves a result.
type Fix struct {
	Description     Text             `json:"description"`
	ArtifactChanges []ArtifactChange `json:"artifactChanges"`
}

// ArtifactChange is the replacements of one file.
type ArtifactChange struct {
	ArtifactLocation Artifact      `json:"artifactLocation"`
	Replacements     []Replacement `json:"replacements"`
}

// Replacement deletes a region and inserts content in its place.
type Replacement struct {
	DeletedRegion   Region   `json:"deletedRegion"`
	InsertedContent *Content `json:"insertedContent,omitempty"`
}

// Content is inserted text.
type Content struct {
	Text string `json:"text"`
}

// Index returns &i, the form Result.RuleIndex takes.
func Index(i int) *int { return &i }

// Loc returns the physical location of path with an optional region. A zero
// startLine omits the region; the other region fields are omitted when zero.
func Loc(path string, region Region) Location {
	uri, base := ArtifactURI(path)
	phys := &Physical{ArtifactLocation: Artifact{URI: uri, URIBaseID: base}}
	if region.StartLine > 0 {
		phys.Region = &region
	}
	return Location{PhysicalLocation: phys}
}

// RuleSet collects the rules of a run in the order they are first added and
// gives each its ruleIndex.
type RuleSet struct {
	rules []Rule
	index map[string]int
}

// Add registers rule unless a rule of the same id exists, and returns its index.
func (s *RuleSet) Add(rule Rule) int {
	if i, ok := s.index[rule.ID]; ok {
		return i
	}
	if s.index == nil {
		s.index = map[string]int{}
	}
	s.index[rule.ID] = len(s.rules)
	s.rules = append(s.rules, rule)
	return len(s.rules) - 1
}

// Rules returns the collected rules; it is never nil, so the driver always
// serializes a rules array.
func (s *RuleSet) Rules() []Rule {
	if s.rules == nil {
		return []Rule{}
	}
	return s.rules
}

// SortedRules returns the rules ordered by id. Use it only for a log whose
// results carry no ruleIndex, which the sort would invalidate.
func (s *RuleSet) SortedRules() []Rule {
	out := append([]Rule{}, s.rules...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
