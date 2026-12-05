---
title: "Content graph"
description: "Build a graph of the scopes and items a scan found: imports, skill references, glob scoping, shadowing and exclusions, with diagnostics that state only what can be proved, and queries for what loads for a path and what changes when an item is removed."
---

The relationships between the items of a repository are implicit: a scope inherits from its parent, an item imports
another with `@`, an agent names skills, a rule applies to a glob, a nearer file shadows a farther one. The package
`github.com/Goldziher/ai-rulez/v5/pkg/airulez/graph` makes them explicit as a graph over a
[content scan](/ai-rulez/content-model/). It is Experimental, like [`pkg/airulez`](/ai-rulez/embedding/).

```go
res, err := content.Scan(ctx, ws, content.Options{})
if err != nil {
	return err
}
g, err := graph.Build(res, graph.Options{Files: files}) // Files is optional
if err != nil {
	return err
}
for _, d := range g.Diagnostics {
	fmt.Println(d.Severity, d.Code, d.Node, d.Message)
}
sg, _ := g.Subgraph("services/api/handlers/user.go") // what loads for a path
imp, _ := g.Without("item:AGENTS.md")                 // what changes without an item
```

The graph is deterministic: nodes, edges and diagnostics are sorted, and equal scans give equal graphs in any process.
It marshals to JSON with `schema_version` 1.

## Nodes

A node ID is stable: it is the type and the path or name.

| Type    | ID                | What it is                                                                                   |
| ------- | ----------------- | -------------------------------------------------------------------------------------------- |
| `scope` | `scope:<dir>`     | A directory that holds items; `scope:.` is the repository root.                              |
| `item`  | `item:<path>`     | One scanned item, with its name, kind, format, activation, scope kind and globs.             |
| `file`  | `file:<path>`     | A file an item imports, or a file a glob matches, that is not an item.                       |
| `tool`  | `tool:<name>`     | An agent or tool an item excludes itself from.                                               |

## Edges

An edge ID is `<kind>:<from>-><to>`.

| Kind           | From to                | Meaning                                                                                                                                                   |
| -------------- | ---------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `parent-scope` | scope to scope         | The nearest ancestor scope that holds items.                                                                                                              |
| `contains`     | scope to item          | The scope owns the item.                                                                                                                                  |
| `imports`      | item or file to file   | An `@path` import; `status` is the import status (`resolved`, `missing`, `cycle` and so on), `ref` and `line` say where. Nested imports are edges too.    |
| `uses-skill`   | item to skill          | The item names the skill in its `skills` frontmatter. Drawn only when the name resolves.                                                                  |
| `applies-to`   | item to file           | A glob-scoped item to each file of `Options.Files` it matches. Without `Files` only the globs are recorded, on the node.                                  |
| `overrides`    | item to item           | The item shadows one of the same kind and name: it lies in a nearer scope below the other, or it is an override file beside it.                           |
| `excluded-for` | item to tool           | The item must not apply to that agent.                                                                                                                    |

A skill name resolves in the item's own scope, then in each ancestor scope from the nearest, then to the one skill of
that name in the repository. Where a step finds several skills the name is ambiguous: the graph does not pick one and
draws no edge.

An `applies-to` match uses `content.Scope.Contains`, the test of the load model, so the graph and the load model agree.

## Diagnostics

A diagnostic has a stable `code`, a `severity`, a message, and the `node` or `edge` it is about. Related nodes are
sorted; a chain lists the files an import followed.

| Code                      | Severity            | Reported when                                                                                                                              |
| ------------------------- | ------------------- | ------------------------------------------------------------------------------------------------------------------------------------------ |
| `unresolved_import`       | error, or warning   | An import is missing, unreadable or outside the root (error), or too deep or beyond the per-item limit (warning). Once per import, with the chain. |
| `import_cycle`            | error               | A chain of imports returns to a file on it. Once per loop, however many items reach it, with the chain and the closing edge.               |
| `ambiguous_skill`         | warning             | A skill name matches several skills at the first scope that has any. The candidates are listed; no edge is drawn.                          |
| `missing_skill`           | warning             | No skill has the name.                                                                                                                     |
| `shadowed_item`           | info                | An item is shadowed by a nearer one or by an override file; on the `overrides` edge.                                                       |
| `same_name_items`         | info                | Items of one kind and name share a scope in different formats and no override orders them.                                                 |
| `conflicting_frontmatter` | warning             | Two rules with the same scope set the same frontmatter key to different values.                                                            |
| `glob_matches_no_file`    | warning             | A glob-scoped item matches none of `Options.Files`. Reported only when `Files` is given.                                                   |
| `unreachable_item`        | info                | A manual item that no item imports or names as a skill: no rule applies it, though someone may still invoke it by hand.                    |
| `scan_problem`            | warning             | A problem of the scan (a broken frontmatter, an unreadable file), passed through.                                                          |
| `scan_truncated`          | warning             | A limit cut the scan; `scan_truncated` is also set on the graph, which describes the items that were kept.                                 |

## What conflict detection proves and does not

The graph reports only what the scan makes certain, and never reads prose.

- `conflicting_frontmatter` compares the parsed values of keys that two rules of the same scope (same kind, directory
  and globs) both carry, in rules whose frontmatter parsed cleanly. `name` and `description` are text for a reader and
  are not compared. It does not know what a key means to a tool: two values may be harmless, so it is a warning.
- It does not compare bodies. Whether two instructions contradict each other in words, across formats or within one,
  is out of scope and is never guessed.
- `shadowed_item` and `same_name_items` say that two items answer to one name. They do not say that a tool drops the
  shadowed one: each tool decides that, and the load model only orders them.
- `unreachable_item` follows the model's activations. A manual item with no reference is reported; an item a tool
  loads in ways the model does not know of is not seen.
- An ambiguous skill name is reported and left unresolved rather than resolved to a guess.
- `glob_matches_no_file` is only as good as the file list given; without it nothing is claimed.

## Queries

| Method               | Returns                                                                                                                                                      |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `Subgraph(path)`     | What loads for a repository file: the scopes that contain it, the items loaded (always and glob activation, nearest first, in `content.Precedence` order), the items offered (selected activation) and the files they import. Manual items are never part of it. |
| `Unreachable()`      | The items with an `unreachable_item` diagnostic, sorted.                                                                                                     |
| `Without(itemID)`    | The items that depend on the item through imports or skill references, with the distance, and the items it shadowed, which apply again.                      |
| `Node(id)`           | One node.                                                                                                                                                    |

## Bounds

`Options.MaxNodes`, `MaxEdges` and `MaxDiagnostics` default to 50000, 200000 and 20000. A limit that cuts the graph sets
`truncated` and names the limit, with the count left out, in `limits`; an edge whose node was cut is left out too. The
result is deterministic: what is kept does not depend on map order. Construction is linear in the items, imports and
files, except the pairwise comparisons of items of one name and of rules of one scope, which stop at the limits.
