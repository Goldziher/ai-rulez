package graph

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

const overrideMarker = ".override"

type shadowKey struct {
	kind content.Kind
	name string
}

// shadowName is the name an item shadows or is shadowed under: its name, without
// the ".override" an override file carries before its extension.
func shadowName(it *content.Item) string {
	name := it.Load.Name
	if !it.Override {
		return name
	}
	ext := path.Ext(name)
	return strings.TrimSuffix(strings.TrimSuffix(name, ext), overrideMarker) + ext
}

// shadowing adds the overrides edges and reports same-name items. Items of one
// kind and name shadow each other when one lies in a nearer scope below the
// other's, or is an override file beside it. Items of that name in one scope that
// no override orders are reported as same-name items.
func (b *builder) shadowing() {
	groups := map[shadowKey][]*content.Item{}
	for i := range b.items {
		it := &b.items[i]
		k := shadowKey{kind: it.Kind, name: shadowName(it)}
		groups[k] = append(groups[k], it)
	}
	keys := make([]shadowKey, 0, len(groups))
	for k, g := range groups {
		if len(g) > 1 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].kind != keys[j].kind {
			return keys[i].kind < keys[j].kind
		}
		return keys[i].name < keys[j].name
	})
	for _, k := range keys {
		g := groups[k]
		b.sameName(g)
		for _, near := range g {
			for _, far := range g {
				if b.full() {
					return
				}
				if shadows(near, far) {
					b.shadow(near, far)
				}
			}
		}
	}
}

// shadows reports whether near shadows far: it lies in a scope below far's, or
// in the same scope as an override file against a file that is not one.
func shadows(near, far *content.Item) bool {
	if near.Dir == far.Dir {
		return near.Override && !far.Override
	}
	return isAncestor(far.Dir, near.Dir)
}

func (b *builder) shadow(near, far *content.Item) {
	eid := b.addEdge(Edge{Kind: EdgeOverrides, From: itemID(near.Path), To: itemID(far.Path)})
	b.addDiag(Diagnostic{
		Code: CodeShadowedItem, Severity: SeverityInfo, Node: itemID(far.Path), Edge: eid, Related: []string{itemID(near.Path)},
		Message: fmt.Sprintf("%s is shadowed by %s", far.Path, near.Path),
	})
}

// sameName reports items of one name and kind that share a scope and an override
// status: nothing orders them, so each tool sees its own file under one name.
func (b *builder) sameName(group []*content.Item) {
	type scope struct {
		dir      string
		override bool
	}
	byScope := map[scope][]*content.Item{}
	for _, it := range group {
		s := scope{it.Dir, it.Override}
		byScope[s] = append(byScope[s], it)
	}
	scopes := make([]scope, 0, len(byScope))
	for s, items := range byScope {
		if len(items) > 1 {
			scopes = append(scopes, s)
		}
	}
	sort.Slice(scopes, func(i, j int) bool {
		if scopes[i].dir != scopes[j].dir {
			return scopes[i].dir < scopes[j].dir
		}
		return !scopes[i].override && scopes[j].override
	})
	for _, s := range scopes {
		items := byScope[s]
		paths := make([]string, 0, len(items))
		for _, it := range items {
			paths = append(paths, it.Path)
		}
		sort.Strings(paths)
		related := make([]string, 0, len(paths)-1)
		for _, p := range paths[1:] {
			related = append(related, itemID(p))
		}
		b.addDiag(Diagnostic{
			Code: CodeSameNameItems, Severity: SeverityInfo, Node: itemID(paths[0]), Related: related,
			Message: fmt.Sprintf("%d %s items named %q share the scope %s: %s", len(paths), items[0].Kind, shadowName(items[0]), s.dir, strings.Join(paths, ", ")),
		})
	}
}
