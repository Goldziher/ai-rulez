---
title: "ai-rulez graph"
description: "Show the scopes, items and relationships of a repository's agent content as a terminal tree, JSON, a Mermaid flowchart or a Graphviz diagram, with filters and sorted output that two revisions can be compared with."
---

`ai-rulez graph` scans the repository for the rules, skills, instructions, agents, commands and checks it carries, in
every tool's layout, builds the [content graph](/ai-rulez/graph/) and writes it for a person or a document. It reads
files and nothing else: it never runs a script, hook or command found in the repository.

```sh
ai-rulez graph                                   # a tree of scopes, items, relations and findings
ai-rulez graph --format mermaid > agents.mmd     # a flowchart for a README or a pull request
ai-rulez graph --format dot | dot -Tsvg > agents.svg
ai-rulez graph --kind rule,skill --scope services/api
ai-rulez graph --only-diagnostics --fail-on error
ai-rulez graph --path services/api/handlers/user.go --files-from git
```

## Formats

| `--format` | Output                                                                                                     |
| ---------- | ---------------------------------------------------------------------------------------------------------- |
| `tree`     | The default. Plain text: each scope with its items, each item's relations (`->`) and findings (`!`).      |
| `json`     | The graph as the structs of `pkg/airulez/graph` marshal, `schema_version` 1, indented.                      |
| `mermaid`  | A `flowchart LR`. Node names derive from the node ID, so they do not move when other nodes come or go.     |
| `dot`      | A Graphviz `digraph`. Nodes carry their ID; a node with a finding is colored by its worst severity.        |

Every name from the repository is escaped for the format: quotes, brackets, newlines, control characters, bidirectional
overrides and non-breaking spaces cannot break out of a Mermaid label, a DOT string or a line of the tree. The tree
prints control characters as `\n` and `\u001B`, so a file name cannot send a terminal escape sequence.

The output is sorted and does not depend on the run: two revisions of a repository give outputs that a text diff
compares.

## Filters

| Flag                | Keeps                                                                                              |
| ------------------- | -------------------------------------------------------------------------------------------------- |
| `--kind`            | Items of these kinds: `instruction`, `rule`, `skill`, `agent`, `command`, `check`. Repeat or comma-separate. |
| `--scope <dir>`     | The scopes at or below the directory, and their items.                                              |
| `--path <file>`     | What loads for the file. With `--format tree` the ordered load list of the file follows the tree.   |
| `--only-diagnostics`| The nodes a finding is about, with the scopes above them.                                           |

Filters combine. A filter drops the edges and findings of what it dropped; findings about the graph as a whole stay.

`--files-from git` lists the repository's files with git, `--files-from stdin` reads one path per line. With a file
list the graph records the files each glob-scoped item applies to (`applies-to`) and reports globs that match none.

## Color

`--color` colors the tree. It is off by default, and a set `NO_COLOR` turns it off even with the flag.

## Exit codes

| Code | Meaning                                                                       |
| ---- | ----------------------------------------------------------------------------- |
| 0    | The graph was written. Findings do not fail the command by default.           |
| 1    | The command could not run: an unreadable root, an unknown option, a bad path. |
| 2    | A finding of the shown graph is at or above `--fail-on` (`error`, `warning`, `info`; default `none`). |

## From Go

`graph.Graph.Render` and `graph.Graph.Filter` are the library behind the command. See [Content graph](/ai-rulez/graph/);
`ai-rulez resolve` is the per-path companion: [ai-rulez resolve](/ai-rulez/resolve-command/).
