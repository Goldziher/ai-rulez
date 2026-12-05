package graph

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

// isProseKey reports frontmatter keys that hold text for a reader: differing values
// are not a conflict, and the graph never compares them.
func isProseKey(k string) bool { return k == "name" || k == "description" }

// frontmatterConflicts reports rules with one scope that set the same
// frontmatter key to different values. It is exact: it compares the parsed
// values of keys both rules carry, in rules whose frontmatter parsed cleanly, and
// it says nothing about what the bodies ask for.
func (b *builder) frontmatterConflicts() {
	groups := map[string][]*content.Item{}
	for i := range b.items {
		it := &b.items[i]
		if it.Kind != content.KindRule || !cleanFrontmatter(it.Frontmatter.Status) {
			continue
		}
		s := it.Load.Scope
		key := fmt.Sprintf("%s|%s|%s", s.Kind, s.Dir, strings.Join(s.Globs, "\x00"))
		groups[key] = append(groups[key], it)
	}
	keys := make([]string, 0, len(groups))
	for k, g := range groups {
		if len(g) > 1 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		g := groups[k]
		for i := range g {
			for j := i + 1; j < len(g); j++ {
				if b.full() {
					return
				}
				if differing := differingKeys(g[i], g[j]); len(differing) > 0 {
					b.addDiag(Diagnostic{
						Code: CodeConflictingFrontmatter, Severity: SeverityWarning, Node: itemID(g[i].Path), Related: []string{itemID(g[j].Path)},
						Message: fmt.Sprintf("%s and %s share a scope and set %s differently", g[i].Path, g[j].Path, strings.Join(differing, ", ")),
					})
				}
			}
		}
	}
}

func cleanFrontmatter(s content.ParseStatus) bool {
	return s == content.ParseOK || s == content.ParseLenient
}

// differingKeys lists, sorted, the non-prose keys both items set to different
// values.
func differingKeys(a, b *content.Item) []string {
	var out []string
	for k, av := range a.Frontmatter.Fields {
		if isProseKey(k) {
			continue
		}
		if bv, ok := b.Frontmatter.Fields[k]; ok && !reflect.DeepEqual(av, bv) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
