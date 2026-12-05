package graph

import (
	"fmt"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

// appliesTo adds the applies-to edges of glob-scoped items when the files of the
// repository are known, and reports the globs that match none. The scope test is
// content.Scope.Contains, the one the load model uses.
func (b *builder) appliesTo() {
	if !b.given {
		return
	}
	for i := range b.items {
		it := &b.items[i]
		if it.Load.Scope.Kind != content.ScopeGlobs {
			continue
		}
		matched := 0
		for _, f := range b.files {
			if !it.Load.Scope.Contains(f) {
				continue
			}
			matched++
			if b.full() {
				return
			}
			b.addEdge(Edge{Kind: EdgeAppliesTo, From: itemID(it.Path), To: b.pathNode(f)})
		}
		if matched == 0 {
			b.addDiag(Diagnostic{
				Code: CodeGlobMatchesNoFile, Severity: SeverityWarning, Node: itemID(it.Path),
				Message: fmt.Sprintf("%s: no file matches %v below %s", it.Path, it.Load.Scope.Globs, it.Load.Scope.Dir),
			})
		}
	}
}

// unreachable reports manual items nothing imports or names: they load only when
// someone invokes them, and no other item points at them.
func (b *builder) unreachable() {
	referenced := map[string]bool{}
	for _, e := range b.edges {
		if (e.Kind == EdgeImports || e.Kind == EdgeUsesSkill) && e.From != e.To {
			referenced[e.To] = true
		}
	}
	for i := range b.items {
		it := &b.items[i]
		if it.Load.Activation != content.ActivationManual || referenced[itemID(it.Path)] {
			continue
		}
		b.addDiag(Diagnostic{
			Code: CodeUnreachableItem, Severity: SeverityInfo, Node: itemID(it.Path),
			Message: fmt.Sprintf("%s is manual and no item imports or names it: no rule applies it", it.Path),
		})
	}
}
