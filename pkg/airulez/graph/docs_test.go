package graph_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/graph"
)

const (
	docPage    = "../../../website/src/content/docs/graph.md"
	docSidebar = "../../../website/astro.config.mjs"
)

// TestDocumentationCoversTheGraph keeps the page and the code in step: every node
// type, edge kind and diagnostic code is named on the page, and the page is in the
// sidebar.
func TestDocumentationCoversTheGraph(t *testing.T) {
	t.Parallel()
	page, err := os.ReadFile(docPage)
	if err != nil {
		t.Fatalf("read the page: %v", err)
	}
	text := string(page)
	var words []string
	for _, n := range []graph.NodeType{graph.NodeScope, graph.NodeItem, graph.NodeFile, graph.NodeTool} {
		words = append(words, string(n))
	}
	for _, e := range []graph.EdgeKind{
		graph.EdgeParentScope, graph.EdgeContains, graph.EdgeImports, graph.EdgeUsesSkill, graph.EdgeAppliesTo, graph.EdgeOverrides, graph.EdgeExcludedFor,
	} {
		words = append(words, string(e))
	}
	for _, c := range []graph.Code{
		graph.CodeUnresolvedImport, graph.CodeImportCycle, graph.CodeAmbiguousSkill, graph.CodeMissingSkill, graph.CodeShadowedItem,
		graph.CodeSameNameItems, graph.CodeConflictingFrontmatter, graph.CodeGlobMatchesNoFile, graph.CodeUnreachableItem,
		graph.CodeScanProblem, graph.CodeScanTruncated,
	} {
		words = append(words, string(c))
	}
	words = append(words, "schema_version", "Subgraph", "Unreachable", "Without", "MaxNodes", "MaxEdges", "MaxDiagnostics")
	for _, w := range words {
		if !strings.Contains(text, w) {
			t.Errorf("the page does not mention %q", w)
		}
	}
	sidebar, err := os.ReadFile(docSidebar)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sidebar), `slug: "graph"`) {
		t.Error("the page is not in the sidebar")
	}
}
