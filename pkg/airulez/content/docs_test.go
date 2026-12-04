package content_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

const (
	docPage     = "../../../website/src/content/docs/content-model.md"
	docSidebar  = "../../../website/astro.config.mjs"
	docSlugLine = `slug: "content-model"`
)

// TestDocumentationCoversTheModel keeps the website page and the code in step: every
// native key the mapping tests exercise, every kind, scope kind, activation,
// problem code, parse status and import status is named on the page, and the page is
// in the sidebar.
func TestDocumentationCoversTheModel(t *testing.T) {
	t.Parallel()
	page, err := os.ReadFile(docPage)
	if err != nil {
		t.Fatalf("read the documentation page: %v", err)
	}
	text := string(page)
	words := []string{
		// native keys
		"paths", "globs", "applyTo", "fileMatchPattern", "alwaysApply", "inclusion", "trigger", "activation",
		"description", "name", "disable-model-invocation", "excludeAgent",
		// kinds
		string(content.KindInstruction), string(content.KindRule), string(content.KindSkill), string(content.KindAgent),
		string(content.KindCommand), string(content.KindCheck),
		// scopes and activations
		string(content.ScopeRoot), string(content.ScopeSubtree), string(content.ScopeGlobs),
		string(content.ActivationAlways), string(content.ActivationGlob), string(content.ActivationSelected), string(content.ActivationManual),
		// problems, parse statuses, imports
		string(content.ProblemUnreadable), string(content.ProblemTruncated), string(content.ProblemUnresolvedImport),
		string(content.ProblemSymlinkOutside), string(content.ProblemFrontmatter),
		string(content.ParseAbsent), string(content.ParseOK), string(content.ParseLenient), string(content.ParsePartial),
		string(content.ParseInvalid), string(content.ParseUnclosed),
		string(content.ImportCycle), string(content.ImportOutside),
		// limits
		"MaxItems", "MaxFileBytes", "MaxDepth", "MaxEntries", "MaxImportDepth", "MaxImports",
		"approximated", "invalid_value", "scope_unreadable", "lenient_frontmatter",
	}
	for _, w := range words {
		if !strings.Contains(text, w) {
			t.Errorf("the documentation does not name %q", w)
		}
	}
	sidebar, err := os.ReadFile(docSidebar)
	if err != nil {
		t.Fatalf("read the sidebar: %v", err)
	}
	if !strings.Contains(string(sidebar), docSlugLine) {
		t.Error("the page is not in the sidebar")
	}
}
