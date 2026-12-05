---
title: "Resolving the context of a path"
description: "Resolve the instructions, rules, skills and imports that apply to one file of a repository, in load order, with the reason each applies and the reason each considered item was left out."
---

`content.Resolve` answers "what applies to this file, and why" from a [content scan](/ai-rulez/content-model/). It uses the
generic load model, so it behaves the same for every format. The package is Experimental.

```go
res, err := content.Scan(ctx, ws, content.Options{})
if err != nil {
	return err
}
c, err := content.Resolve(res, "services/api/internal/store/db.go", content.ResolveOptions{Agent: "code-review"})
if err != nil {
	return err
}
for _, e := range c.Entries {
	fmt.Println(e.Reason, e.Path, e.Glob)
}
for _, x := range c.Exclusions {
	fmt.Println("excluded", x.Reason, x.Path, x.By)
}
```

`content.ResolveAll(res, paths, opts)` resolves many paths against one index of the scopes and returns the contexts in
the order of `paths`. Each equals what `Resolve` returns for its path. Resolution is pure: the same `Result` and path give
the same `Context`, and the `Result` is not modified. A path must be repository-relative and slash separated, with no
`..`, `.` or empty segment, and not absolute; anything else is an error.

## Rules

Items are considered in the order of `content.Compare`: the nearest scope first (the deeper owning directory), then an
override file before its siblings, then the source path. Only items owned by the repository root or a directory above the
path are candidates. For each candidate, the first rule that applies decides:

1. The scope does not contain the path (a glob list that misses): excluded `out-of-scope`.
2. The item names the requested agent in its exclusions (compared case-insensitively): excluded `excluded-for`.
3. An override instruction of the same directory and format exists: the plain file is excluded `overridden-by` it.
4. Activation `manual`: excluded `manual`.
5. Otherwise it is an entry:

| Reason          | Item                                                                                     |
| --------------- | ---------------------------------------------------------------------------------------- |
| `ancestor`      | an instruction file of the root or of a directory above the path                         |
| `glob`          | a rule or check whose scope globs match; `Entry.Glob` is the first glob that matched     |
| `always`        | any other item of activation `always` in scope                                           |
| `index`         | an item of activation `selected`: name and description only, the body loads on demand    |
| `import-of`     | a file imported by an applied item or by another imported file; `Entry.Of` names the file that holds the `@path` |
| `referenced-by` | a skill named in the `skills` key of an applied item, nearest definition in scope        |

An entry that is an imported file follows the item that imports it, depth first. Referenced skills come last, one level
deep, and load even when their own activation is `manual`. An import that did not resolve is excluded
`unresolved-import` (missing, unreadable, outside the root, too deep), an import of a file already on its chain
`cyclic-import`, and a skill name nothing in scope carries `unresolved-reference`.

Every entry carries its `Item` (for an imported file, the item at the root of the chain), and a copy of the item's
[notes](/ai-rulez/content-model/#unmapped-keys-and-notes) for information; a note never changes the result.

## Options

- `Agent` names the agent the context is for. With none, no exclusion applies.
- `Kinds` limits the context to items of those kinds. The filter narrows the question, so an item of another kind is not
  an exclusion.
- `MaxEntries` and `MaxBytes` cap the context (0 means no cap). An entry costs the size of its body or imported file, or
  the length of the name and description for an `index` entry. The first entry that does not fit and every entry after it
  are cut: `Context.Truncated` is set and each is listed as excluded `limit-reached`.

## Example

For `services/api/internal/store/db.go` in a monorepo with `AGENTS.md` at the root, `services/api/AGENTS.md` next to a
`services/api/AGENTS.override.md`, `services/api/internal/store/CLAUDE.md` and a rule `handlers/**` in `services/api`,
the entries start with

```text
ancestor  services/api/internal/store/CLAUDE.md
ancestor  services/api/AGENTS.override.md
...
ancestor  AGENTS.md
import-of docs/style.md          (of AGENTS.md)
```

and the exclusions include

```text
overridden-by  services/api/AGENTS.md            by services/api/AGENTS.override.md
out-of-scope   services/api/.claude/rules/http.md
unresolved-import ./docs/missing.md              by AGENTS.md
```

For `services/api/handlers/user.go` the rule `services/api/.claude/rules/http.md` is an entry with reason `glob` and glob
`handlers/**`.
