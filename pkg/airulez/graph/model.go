package graph

import "github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"

// SchemaVersion is the version of the JSON form of a Graph.
//
// Experimental.
const SchemaVersion = 1

// NodeType says what a Node is.
//
// Experimental.
type NodeType string

// The node types.
const (
	// NodeScope is a directory that holds items.
	NodeScope NodeType = "scope"
	// NodeItem is one scanned item.
	NodeItem NodeType = "item"
	// NodeFile is a file an item imports or a glob matches that is not an item.
	NodeFile NodeType = "file"
	// NodeTool is an agent or tool an item excludes itself from.
	NodeTool NodeType = "tool"
)

// Node is a scope, an item, a file or a tool.
//
// Experimental.
type Node struct {
	// ID is stable: "scope:<dir>", "item:<path>", "file:<path>" or "tool:<name>".
	ID   string   `json:"id"`
	Type NodeType `json:"type"`
	// Path is the directory of a scope and the file of an item or file node; the
	// name of a tool.
	Path string `json:"path"`
	// Name, Kind, Format, Activation, ScopeKind and Globs are set for an item.
	Name       string             `json:"name,omitempty"`
	Kind       content.Kind       `json:"kind,omitempty"`
	Format     string             `json:"format,omitempty"`
	Activation content.Activation `json:"activation,omitempty"`
	ScopeKind  content.ScopeKind  `json:"scope_kind,omitempty"`
	// Globs are the globs of a glob-scoped item, relative to its directory.
	Globs []string `json:"globs,omitempty"`
}

// EdgeKind says what an Edge means.
//
// Experimental.
type EdgeKind string

// The edge kinds.
const (
	// EdgeParentScope runs from a scope to its nearest ancestor scope.
	EdgeParentScope EdgeKind = "parent-scope"
	// EdgeContains runs from a scope to an item it owns.
	EdgeContains EdgeKind = "contains"
	// EdgeImports runs from an item or file to a file it imports.
	EdgeImports EdgeKind = "imports"
	// EdgeUsesSkill runs from an item to the skill its `skills` frontmatter names.
	EdgeUsesSkill EdgeKind = "uses-skill"
	// EdgeAppliesTo runs from a glob-scoped item to a file its globs match; it
	// exists only when Options.Files is given.
	EdgeAppliesTo EdgeKind = "applies-to"
	// EdgeOverrides runs from an item to the item of the same name and kind it
	// shadows: from a nearer scope to a farther one, or from an override file to
	// its sibling.
	EdgeOverrides EdgeKind = "overrides"
	// EdgeExcludedFor runs from an item to a tool it must not apply to.
	EdgeExcludedFor EdgeKind = "excluded-for"
)

// Edge is a directed relationship between two nodes.
//
// Experimental.
type Edge struct {
	// ID is "<kind>:<from>-><to>".
	ID   string   `json:"id"`
	Kind EdgeKind `json:"kind"`
	From string   `json:"from"`
	To   string   `json:"to"`
	// Status is the content.ImportStatus of an imports edge.
	Status string `json:"status,omitempty"`
	// Ref is the reference as written: the import path or the skill name.
	Ref string `json:"ref,omitempty"`
	// Line is the 1-based line of an import within the file that holds it.
	Line int `json:"line,omitempty"`
}

// Severity ranks a Diagnostic.
//
// Experimental.
type Severity string

// The severities.
const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
	SeverityInfo    Severity = "info"
)

// Code is the stable identifier of a kind of diagnostic.
//
// Experimental.
type Code string

// The diagnostic codes.
const (
	// CodeUnresolvedImport is an import whose target is missing, unreadable,
	// outside the root, too deep or beyond the per-item limit. Error, except
	// too_deep and limit, which are warnings.
	CodeUnresolvedImport Code = "unresolved_import"
	// CodeImportCycle is a chain of imports that returns to a file on it. Error.
	CodeImportCycle Code = "import_cycle"
	// CodeAmbiguousSkill is a skill name that several skills answer to at the
	// first scope that has any. Warning; no edge is drawn.
	CodeAmbiguousSkill Code = "ambiguous_skill"
	// CodeMissingSkill is a skill name no skill answers to. Warning.
	CodeMissingSkill Code = "missing_skill"
	// CodeShadowedItem is an item shadowed by a nearer one or by an override file;
	// it is on the overrides edge. Info.
	CodeShadowedItem Code = "shadowed_item"
	// CodeSameNameItems is items of one name and kind in one scope, in different
	// formats, with no override between them. Info.
	CodeSameNameItems Code = "same_name_items"
	// CodeConflictingFrontmatter is two rules with one scope that set a
	// frontmatter key to different values. Warning.
	CodeConflictingFrontmatter Code = "conflicting_frontmatter"
	// CodeGlobMatchesNoFile is a glob-scoped item that matches none of
	// Options.Files. Warning; reported only when Files is given.
	CodeGlobMatchesNoFile Code = "glob_matches_no_file"
	// CodeUnreachableItem is a manual item nothing imports or names. Info.
	CodeUnreachableItem Code = "unreachable_item"
	// CodeScanProblem is a problem of the scan, passed through. Warning.
	CodeScanProblem Code = "scan_problem"
	// CodeScanTruncated is a limit that cut the scan, passed through. Warning.
	CodeScanTruncated Code = "scan_truncated"
)

// Diagnostic is a finding attached to a node, an edge or the graph.
//
// Experimental.
type Diagnostic struct {
	Code     Code     `json:"code"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	// Node is the node the finding is about; empty for a graph-wide finding.
	Node string `json:"node,omitempty"`
	// Edge is the edge the finding is about, if any.
	Edge string `json:"edge,omitempty"`
	// Chain is the files an import followed to the finding, in order.
	Chain []string `json:"chain,omitempty"`
	// Related are the other nodes or paths involved, sorted.
	Related []string `json:"related,omitempty"`
}

// Limit names a bound a build can hit.
//
// Experimental.
type Limit string

// The limits a build reports.
const (
	LimitNodes       Limit = "max_nodes"
	LimitEdges       Limit = "max_edges"
	LimitDiagnostics Limit = "max_diagnostics"
)

// LimitHit reports one bound that cut the graph.
//
// Experimental.
type LimitHit struct {
	Limit Limit `json:"limit"`
	Max   int   `json:"max"`
	// Skipped counts the nodes, edges or diagnostics left out.
	Skipped int `json:"skipped"`
}

// Graph is the relationships between the items of a scan.
//
// Experimental.
type Graph struct {
	SchemaVersion int          `json:"schema_version"`
	Nodes         []Node       `json:"nodes"`
	Edges         []Edge       `json:"edges"`
	Diagnostics   []Diagnostic `json:"diagnostics"`
	// Truncated is true when a limit of Options cut the graph; Limits says which.
	Truncated bool       `json:"truncated"`
	Limits    []LimitHit `json:"limits,omitempty"`
	// ScanTruncated is true when the scan the graph was built from was truncated:
	// the graph describes only the items that were kept.
	ScanTruncated bool `json:"scan_truncated"`
	// FilesGiven is true when Options.Files was given, so applies-to edges and
	// glob_matches_no_file diagnostics are complete.
	FilesGiven bool `json:"files_given"`

	items map[string]content.Item
}
