---
title: "ai-rulez resolve"
description: "Print every file that loads for a path, in load order with the reason for each, and every item that was considered and left out with the reason."
---

`ai-rulez resolve <path>...` answers "what does an agent load when it works on this file". It scans the repository,
resolves each path with the generic load model of [`content.Resolve`](/ai-rulez/content-resolve/) and prints:

- every file that loads, in order, each with the reason it applies: the instruction of a directory above the path
  (`ancestor`), a rule whose glob matches (`glob`), an item that always applies (`always`), a file pulled in by an
  `@path` import (`import-of`), a skill an applied item names (`referenced-by`), or an item offered by name and
  description (`index`);
- every exclusion with its reason: `out-of-scope`, `overridden-by`, `excluded-for`, `manual`, `unresolved-import`,
  `cyclic-import`, `unresolved-reference` or `limit-reached`.

It reads files and nothing else: it never runs a script, hook or command found in the repository.

```sh
ai-rulez resolve services/api/handlers/user.go
ai-rulez resolve main.go packages/web/app.tsx --format json
ai-rulez resolve services/api/main.go --agent claude
```

```text
path services/api/handlers/user.go
loads (21 entries, 525 bytes)
   1. services/api/AGENTS.override.md  instruction  ancestor  15 bytes
   2. services/api/.claude/rules/http.md  rule  glob handlers/**  name=http  16 bytes
  ...
  17. docs/style.md  instruction  import-of AGENTS.md  40 bytes
excluded (8)
  - .claude/commands/ship.md  manual  (activation is manual)
  - services/api/AGENTS.md  overridden-by services/api/AGENTS.override.md
```

## Options

| Flag               | Meaning                                                                                       |
| ------------------ | --------------------------------------------------------------------------------------------- |
| `--format`         | `tree` (default) or `json`: an array with one context per path, in the order given.          |
| `--agent <name>`   | Resolve for this agent; items that exclude it are listed as `excluded-for`.                  |
| `--root <dir>`     | The repository root to scan (default: the working directory). Paths are relative to it; an absolute path must lie inside it. |
| `--color`          | Color the tree. Off by default; a set `NO_COLOR` turns it off.                               |

The load list keeps the load order; the exclusions are sorted by reason, path and cause. The output does not depend on
the run, so two revisions can be compared with a text diff.

## Exit codes

| Code | Meaning                                                                  |
| ---- | ------------------------------------------------------------------------ |
| 0    | The contexts were written.                                               |
| 1    | The command could not run: an unreadable root, a path outside the root.  |

For the whole graph see [ai-rulez graph](/ai-rulez/graph-command/).
