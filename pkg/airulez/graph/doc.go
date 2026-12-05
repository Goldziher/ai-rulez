// Package graph builds a graph of the relationships between the items of a
// content scan: scope inheritance, imports, skill references, glob scoping,
// shadowing and exclusions, with diagnostics that state only what can be proved
// from the scan.
//
// Stability: everything in this package is Experimental, like package airulez.
//
// # Building
//
// Build takes the Result of content.Scan and returns a Graph of Nodes (scopes,
// items, imported files and excluded tools), Edges between them and Diagnostics
// attached to nodes and edges. The graph is deterministic: nodes, edges and
// diagnostics are sorted, and two builds of equal scans are equal. It is bounded
// by Options: a limit that cuts the graph sets Graph.Truncated and names the
// limit in Graph.Limits instead of cutting silently.
//
// # Conflicts
//
// The diagnostics report what the scan proves: a name that resolves to no item
// or to several, an import that does not resolve, a chain of imports that loops,
// a rule that shadows another of the same name, two rules in one scope that set
// the same frontmatter key to different values, a glob that matches none of the
// files given. They never compare prose: whether two instructions contradict each
// other in words is not decided here.
//
// # Queries
//
// Graph.Subgraph answers what loads for a path, reusing the scope and precedence
// functions of package content. Graph.Unreachable lists the items nothing ever
// applies. Graph.Without answers what changes when an item is removed.
package graph
