package graph

import (
	"path"
	"sort"
	"strings"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

// Node returns the node with the given ID.
//
// Experimental.
func (g *Graph) Node(id string) (Node, bool) {
	i := sort.Search(len(g.Nodes), func(i int) bool { return g.Nodes[i].ID >= id })
	if i < len(g.Nodes) && g.Nodes[i].ID == id {
		return g.Nodes[i], true
	}
	return Node{}, false
}

// Subgraph is what loads for one file.
//
// Experimental.
type Subgraph struct {
	Path string `json:"path"`
	// Scopes are the scopes that contain the path, the root first.
	Scopes []string `json:"scopes"`
	// Loaded are the items that apply to the path without being asked for, those
	// with always or glob activation whose scope contains it, nearest first (see
	// content.Compare).
	Loaded []string `json:"loaded"`
	// Offered are the items of selected activation whose scope contains the path:
	// available by name and description, loaded on demand.
	Offered []string `json:"offered"`
	// Imported are the files that loaded items import, directly or not, sorted.
	Imported []string `json:"imported"`
}

// Subgraph returns what loads for the root-relative, slash-separated file path.
// An item with manual activation is never part of it.
//
// Experimental.
func (g *Graph) Subgraph(file string) (*Subgraph, error) {
	clean := path.Clean(strings.ReplaceAll(file, "\\", "/"))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return nil, oops.With("path", file).Errorf("subgraph: the path is not a root-relative file")
	}
	sg := &Subgraph{Path: clean, Scopes: []string{}, Loaded: []string{}, Offered: []string{}, Imported: []string{}}
	for i := range g.Nodes {
		if n := &g.Nodes[i]; n.Type == NodeScope && content.NewScope(n.Path, nil).Contains(clean) {
			sg.Scopes = append(sg.Scopes, n.ID)
		}
	}
	sort.Slice(sg.Scopes, func(i, j int) bool { return scopeOrder(sg.Scopes[i], sg.Scopes[j]) })
	var loaded, offered []content.Item
	for id := range g.items {
		it := g.items[id]
		if !it.Load.Scope.Contains(clean) {
			continue
		}
		switch it.Load.Activation {
		case content.ActivationAlways, content.ActivationGlob:
			loaded = append(loaded, it)
		case content.ActivationSelected:
			offered = append(offered, it)
		case content.ActivationManual:
		}
	}
	sg.Loaded = itemIDs(content.Precedence(loaded))
	sg.Offered = itemIDs(content.Precedence(offered))
	sg.Imported = g.imported(sg.Loaded)
	return sg, nil
}

func scopeOrder(a, b string) bool {
	da, db := depth(strings.TrimPrefix(a, "scope:")), depth(strings.TrimPrefix(b, "scope:"))
	if da != db {
		return da < db
	}
	return a < b
}

func itemIDs(items []content.Item) []string {
	out := make([]string, 0, len(items))
	for i := range items {
		out = append(out, itemID(items[i].Path))
	}
	return out
}

// imported returns the nodes reached from the roots over imports edges that
// resolved, excluding the roots, sorted.
func (g *Graph) imported(roots []string) []string {
	next := map[string][]string{}
	for _, e := range g.Edges {
		if e.Kind == EdgeImports && e.Status == string(content.ImportResolved) {
			next[e.From] = append(next[e.From], e.To)
		}
	}
	isRoot := map[string]bool{}
	seen := map[string]bool{}
	queue := append([]string(nil), roots...)
	for _, r := range roots {
		isRoot[r] = true
		seen[r] = true
	}
	out := []string{}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, to := range next[cur] {
			if seen[to] {
				continue
			}
			seen[to] = true
			queue = append(queue, to)
			out = append(out, to)
		}
	}
	sort.Strings(out)
	return out
}

// Unreachable returns the IDs of the items no rule ever applies, sorted: those
// with an unreachable_item diagnostic.
//
// Experimental.
func (g *Graph) Unreachable() []string {
	out := []string{}
	for i := range g.Diagnostics {
		if d := &g.Diagnostics[i]; d.Code == CodeUnreachableItem {
			out = append(out, d.Node)
		}
	}
	sort.Strings(out)
	return out
}

// Dependent is an item that depends on a removed item.
//
// Experimental.
type Dependent struct {
	ID string `json:"id"`
	// Via is the kind of the edge that first reaches the removed item's chain:
	// imports or uses-skill.
	Via EdgeKind `json:"via"`
	// Distance is the number of edges between the dependent and the removed item.
	Distance int `json:"distance"`
}

// Impact is what changes when an item is removed.
//
// Experimental.
type Impact struct {
	Item string `json:"item"`
	// Dependents are the items that import the removed item or name it as a skill,
	// directly or through other imports, nearest first.
	Dependents []Dependent `json:"dependents"`
	// Unshadowed are the items the removed item shadowed: they apply again.
	Unshadowed []string `json:"unshadowed"`
}

// Without returns what changes if the item with the given ID is removed.
//
// Experimental.
func (g *Graph) Without(id string) (*Impact, error) {
	if n, ok := g.Node(id); !ok || n.Type != NodeItem {
		return nil, oops.With("id", id).Errorf("without: no item has this ID")
	}
	imp := &Impact{Item: id, Dependents: []Dependent{}, Unshadowed: []string{}}
	type reverse struct {
		from string
		kind EdgeKind
	}
	back := map[string][]reverse{}
	for _, e := range g.Edges {
		switch e.Kind {
		case EdgeImports, EdgeUsesSkill:
			back[e.To] = append(back[e.To], reverse{e.From, e.Kind})
		case EdgeOverrides:
			if e.From == id {
				imp.Unshadowed = append(imp.Unshadowed, e.To)
			}
		}
	}
	sort.Strings(imp.Unshadowed)
	seen := map[string]bool{id: true}
	level := []string{id}
	for dist := 1; len(level) > 0; dist++ {
		var next []string
		for _, cur := range level {
			for _, r := range back[cur] {
				if seen[r.from] {
					continue
				}
				seen[r.from] = true
				next = append(next, r.from)
				if n, ok := g.Node(r.from); ok && n.Type == NodeItem {
					imp.Dependents = append(imp.Dependents, Dependent{ID: r.from, Via: r.kind, Distance: dist})
				}
			}
		}
		level = next
	}
	sort.Slice(imp.Dependents, func(i, j int) bool {
		a, b := imp.Dependents[i], imp.Dependents[j]
		if a.Distance != b.Distance {
			return a.Distance < b.Distance
		}
		return a.ID < b.ID
	})
	return imp, nil
}
