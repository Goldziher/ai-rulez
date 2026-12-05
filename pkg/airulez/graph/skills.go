package graph

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

const keySkills = "skills"

// skills adds a uses-skill edge for every skill an item names in its `skills`
// frontmatter. A name resolves in the item's own scope, then in each ancestor
// scope, then to the one skill of that name in the repository. Where a step finds
// several skills the name is ambiguous and no edge is drawn: the graph does not
// pick one.
func (b *builder) skills() {
	byName := map[string][]*content.Item{}
	for i := range b.items {
		if b.items[i].Kind == content.KindSkill {
			byName[b.items[i].Load.Name] = append(byName[b.items[i].Load.Name], &b.items[i])
		}
	}
	for i := range b.items {
		it := &b.items[i]
		for _, name := range skillNames(it.Frontmatter.Fields[keySkills]) {
			cands := byName[name]
			if chosen, tied := pickSkill(cands, it.Dir); chosen != nil {
				b.addEdge(Edge{Kind: EdgeUsesSkill, From: itemID(it.Path), To: itemID(chosen.Path), Ref: name})
			} else if len(tied) > 1 {
				b.addDiag(Diagnostic{
					Code: CodeAmbiguousSkill, Severity: SeverityWarning, Node: itemID(it.Path), Related: skillIDs(tied),
					Message: fmt.Sprintf("the skill %q is ambiguous: %s", name, strings.Join(skillPaths(tied), ", ")),
				})
			} else {
				b.addDiag(Diagnostic{
					Code: CodeMissingSkill, Severity: SeverityWarning, Node: itemID(it.Path),
					Message: fmt.Sprintf("no skill is named %q", name),
				})
			}
		}
	}
}

// pickSkill resolves a skill name among the skills of that name. It returns the
// skill, or nil and the skills that tie at the step that found several; both are
// empty when none exists.
func pickSkill(cands []*content.Item, dir string) (chosen *content.Item, tied []*content.Item) {
	for d := dir; ; d = parentDir(d) {
		var here []*content.Item
		for _, c := range cands {
			if c.Dir == d {
				here = append(here, c)
			}
		}
		if len(here) == 1 {
			return here[0], nil
		}
		if len(here) > 1 {
			return nil, here
		}
		if d == content.RootDir {
			break
		}
	}
	if len(cands) == 1 {
		return cands[0], nil
	}
	return nil, cands
}

func skillIDs(items []*content.Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, itemID(it.Path))
	}
	sort.Strings(out)
	return out
}

func skillPaths(items []*content.Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Path)
	}
	sort.Strings(out)
	return out
}

// skillNames reads the `skills` value: a list of names or one comma separated
// string. Names are returned once each, in order.
func skillNames(v any) []string {
	var raw []string
	switch x := v.(type) {
	case string:
		raw = strings.Split(x, ",")
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok {
				raw = append(raw, s)
			}
		}
	}
	var out []string
	for _, r := range raw {
		if name := strings.TrimSpace(r); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
