package graph

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

// imports adds the imports edges of every item and reports the imports that do
// not resolve and the chains that loop. Items are walked in path order, so a
// nested finding that several items reach is reported on the first.
func (b *builder) imports() {
	for i := range b.items {
		it := &b.items[i]
		b.walkImports(itemID(it.Path), it.Load.Imports, []string{it.Path})
	}
}

// walkImports follows the imports found in the file at the end of chain.
func (b *builder) walkImports(root string, imports []content.Import, chain []string) {
	for i := range imports {
		im := &imports[i]
		from := b.pathNode(im.From)
		if im.Path == "" {
			b.unresolved(from, "", im, chain)
			continue
		}
		to := b.pathNode(im.Path)
		eid := b.addEdge(Edge{Kind: EdgeImports, From: from, To: to, Status: string(im.Status), Ref: im.Ref, Line: im.Line})
		switch im.Status {
		case content.ImportResolved:
			b.walkImports(root, im.Imports, append(slices.Clone(chain), im.Path))
		case content.ImportCycle:
			b.cycle(root, eid, im, chain)
		default:
			b.unresolved(from, eid, im, chain)
		}
	}
}

func (b *builder) unresolved(from, edge string, im *content.Import, chain []string) {
	key := fmt.Sprintf("import|%s|%d|%s", im.From, im.Line, im.Ref)
	b.once(key, func() {
		severity := SeverityError
		if im.Status == content.ImportTooDeep || im.Status == content.ImportLimit {
			severity = SeverityWarning
		}
		target := im.Path
		if target == "" {
			target = im.Ref
		}
		b.addDiag(Diagnostic{
			Code: CodeUnresolvedImport, Severity: severity, Node: from, Edge: edge,
			Message: fmt.Sprintf("%s:%d: @%s is %s: %s", im.From, im.Line, im.Ref, im.Status, im.Detail),
			Chain:   append(slices.Clone(chain), target),
		})
	})
}

// cycle reports a loop once, whichever file it is entered from. The loop is the
// part of the chain from the first visit of the target; it is keyed by its files
// rotated to start at the smallest, so the same loop reached from two items is
// one finding.
func (b *builder) cycle(root, edge string, im *content.Import, chain []string) {
	start := slices.Index(chain, im.Path)
	if start < 0 {
		return
	}
	loop := slices.Clone(chain[start:])
	smallest := slices.Index(loop, slices.Min(loop))
	rotated := append(slices.Clone(loop[smallest:]), loop[:smallest]...)
	b.once("cycle|"+strings.Join(rotated, "\x00"), func() {
		full := append(slices.Clone(chain), im.Path)
		b.addDiag(Diagnostic{
			Code: CodeImportCycle, Severity: SeverityError, Node: root, Edge: edge, Chain: full,
			Message: "import cycle: " + strings.Join(append(slices.Clone(loop), im.Path), " -> "),
		})
	})
}
