---
title: "Content scan and load model"
description: "Scan the rules, skills, instructions, agents, commands and checks a repository carries, in any tool's layout and at any depth, and read them through one generic load model: scope, activation, precedence, imports and exclusions."
---

A repository usually carries agent configuration written for several tools: `AGENTS.md` and `CLAUDE.md` files at
several depths, `.cursor/rules`, `.github/instructions`, `.claude/skills`, `.agents/skills`, `.kiro/steering` and more.
The package `github.com/Goldziher/ai-rulez/v5/pkg/airulez/content` reads all of it into typed items and normalizes every
item into one load model. The model is ai-rulez's own contract. It does not reproduce how any tool loads files; where a
format's native behavior differs, the difference is recorded on the item as a note and never changes resolution.

The package is Experimental, like [`pkg/airulez`](/ai-rulez/embedding/).

## Scanning

```go
ws, err := airulez.DirWorkspace("/work/repo") // or airulez.GitSnapshot(ctx, dir, "HEAD", nil)
if err != nil {
	return err
}
res, err := content.Scan(ctx, ws, content.Options{})
if err != nil {
	return err
}
for _, it := range res.Items {
	fmt.Println(it.Kind, it.Path, it.Load.Scope.Kind, it.Load.Activation)
}
```

`Scan` reads any `airulez.Workspace`: a directory, a tree in memory, or a git commit read without a checkout. It never
executes anything, never reads a remote and never follows a symlink out of the workspace root. Two scans of equal trees
return equal results, in this order: scope depth, scope, kind, source path.

Each `Item` holds:

| Field         | Meaning                                                                                                              |
| ------------- | -------------------------------------------------------------------------------------------------------------------- |
| `kind`        | `instruction`, `rule`, `skill`, `agent`, `command` or `check`.                                                        |
| `path`        | The source file, relative to the root (`SKILL.md` for a skill).                                                       |
| `dir`         | The owning scope: the directory that holds the item's convention file or directory.                                  |
| `format`      | The convention the item was found in (`claude`, `agents`, `cursor`, `copilot`, `gemini`, `kiro`, ...).                |
| `override`    | The item is an override file (`AGENTS.override.md`).                                                                  |
| `frontmatter` | The parsed block with its parse status, and the keys that could be read even when the block did not parse cleanly.   |
| `body`        | The text after the frontmatter.                                                                                       |
| `hash`, `size`| `sha256:` of the bytes read, and the size of the file.                                                                |
| `problems`    | `unreadable`, `truncated`, `unresolved_import`, `symlink_outside_root` and `frontmatter`.                             |
| `load`        | The generic load model of the item (below).                                                                           |

The parse status is `absent`, `ok`, `lenient` (not valid YAML as written, read after quoting values such as an unquoted
`globs: **/*.ts`), `partial` (some keys decoded), `invalid` or `unclosed`. A broken block is kept with its error instead of
reading as an absent one, and a scope key that cannot be read makes the item `manual` rather than silently global.

### What is found

Every layout the importer knows, at any depth: the instruction files of the presets (`AGENTS.md`, `CLAUDE.md`,
`GEMINI.md`, `.github/copilot-instructions.md`, `.cursorrules`, `.junie/guidelines.md`, ...), the rule, skill, agent and
command directories of every preset, `AGENTS.override.md`, and review checks (`.agents/checks/*.md` and the aggregate
review files `.cursor/BUGBOT.md`, `REVIEW.md`, `.qwen/review-rules.md` and `.rovodev/.review-agent.md`, each one item).
Directories named `.git`, `node_modules` and `.ai-rulez` are never entered. The scan lists the workspace as it is and does
not read `.gitignore`, so a directory scan sees ignored files that a snapshot of the same commit does not hold.

### Limits

| Limit            | Default | What it bounds                                                             |
| ---------------- | ------- | -------------------------------------------------------------------------- |
| `MaxItems`       | 20000   | Items returned; the shallowest scopes are kept.                            |
| `MaxFileBytes`   | 1 MiB   | Bytes read of one file; a longer file is kept truncated, with a problem.   |
| `MaxDepth`       | 32      | Directory depth of the walk.                                               |
| `MaxEntries`     | 200000  | Directory entries the walk visits.                                         |
| `MaxImportDepth` | 5       | Hops of an import chain.                                                   |
| `MaxImports`     | 64      | Imports resolved for one item.                                             |

A limit that cuts the result sets `Result.Truncated` and adds a `LimitHit` naming the limit, its value and how many items,
directories or files were left out. A scan never cuts silently.

## The load model

Every item is normalized into a `Load`:

- **Kind**: instruction, rule, skill, agent, command or check.
- **Scope** where the item applies: `root` (the repository), `subtree` (a directory and everything below it) or `globs`
  (the files below a directory that match a glob list, relative to that directory). `Scope.Contains(path)` tests a path.
- **Activation** when it applies within its scope:
  - `always`: applies wherever its scope applies.
  - `glob`: applies to the files matching its scope's globs.
  - `selected`: offered by name and description; the body is loaded on demand.
  - `manual`: never loaded automatically.
- **Exclusions**: the agents the item must not apply to.
- **Imports**: the files the body imports.
- **Unmapped** and **Notes**: see below.

Defaults by kind: an instruction and a check are `always`, a skill and an agent `selected`, a command `manual`. A rule is
whatever its keys say (below), `always` when it has none.

### Precedence inside a scope

`content.Compare` and `content.Precedence` order the items that apply at one path with one rule for every format:

1. The nearest scope first: the deeper owning directory.
2. An override file before its siblings.
3. Lexical order of the source path.

### Imports

An import is `@path` in the body of an instruction or a rule, outside fenced code and code spans. A path starts with `./`
or `../`, or ends in a text extension (`.md`, `.mdc`, `.txt`, `.json`, `.yaml`, `.toml`, ...); `@name` and `@user@host` are
not imports. The model has one resolution rule:

- The path is relative to the file that holds the reference.
- Chains are bounded by `MaxImportDepth`; a target already on the chain is a `cycle`.
- A path that leaves the root, an absolute or home path, and a symlink out of the root are `outside_root` and are not read.
- A missing or unreadable target is reported. Every import that does not resolve is also a `unresolved_import` problem on
  the item.

### Exclusions

An item names the agents it must not apply to with `excludeAgent`, a string or a list. The model carries them as
`Exclusions` and does not interpret them.

### Unmapped keys and notes

A frontmatter key with no generic field (a skill's `allowed-tools`, an agent's `model` and `tools`, a command's
`argument-hint`, a rule's `priority`) is listed in `Load.Unmapped` and stays in `Item.Frontmatter`. It is never dropped.

Where a format's native behavior differs from the model, `Load.Notes` records it. A note has a stable `code`
(`approximated`, `invalid_value`, `scope_unreadable`, `lenient_frontmatter`), the native key it concerns and a message. It
is information for a reader; it never changes scope, activation or precedence.

## Format keys and the generic fields

Rules take their keys from the importer's translation, so `content` and `init --from` read a native rule alike.

| Native key (formats)                                        | Generic field                                                              |
| ----------------------------------------------------------- | -------------------------------------------------------------------------- |
| `paths` (Claude Code, Cline)                                | Scope `globs`; a rule becomes `glob`, a skill stays `selected`.            |
| `globs` (Cursor, Windsurf)                        | Scope `globs`, activation `glob`.                                          |
| `applyTo` (Copilot)                                         | Scope `globs`, activation `glob`; `**` and `**/*` mean `always`.           |
| `fileMatchPattern` (Kiro)                                   | Scope `globs`.                                                             |
| `alwaysApply: true` (Cursor)                                | Activation `always`; globs are dropped and a note says so.                 |
| `inclusion` (Kiro): `always`, `fileMatch`, `auto`, `manual` | Activation `always`, `glob`, `selected`, `manual`.                         |
| `trigger` (Windsurf, Devin): `always_on`, `glob`, `model_decision`, `manual` | Activation `always`, `glob`, `selected`, `manual`.        |
| `activation` (ai-rulez): `always`, `glob`, `auto`, `manual` | Activation `always`, `glob`, `selected`, `manual`.                         |
| `description`, no other key (Cursor rule)                   | Activation `selected`, with a note. Any other format: `always`.            |
| no keys (Cursor rule)                                       | Activation `manual`, with a note.                                          |
| `description`                                               | `Load.Description`.                                                        |
| `name` (skill, agent, command, check)                       | `Load.Name`; otherwise derived from the file or directory name.            |
| `disable-model-invocation: true` (skill)                    | Activation `manual`.                                                       |
| `excludeAgent` (Copilot)                                    | `Load.Exclusions`.                                                         |
| any other key                                               | `Load.Unmapped`.                                                           |

A scope key that is present but cannot be read (`paths: 5`, a block that does not parse) makes the item `manual` with a
`scope_unreadable` note: where it applies is unknown, so it is not loaded automatically.

Per kind, the file names that mark an item come from the preset layouts: `.claude/rules`, `.cursor/rules`,
`.github/instructions`, `.kiro/steering`, `.windsurf/rules`, `.roo/rules`, `.agents/skills`, `.claude/skills`,
`.github/agents`, `.claude/commands`, `.github/prompts` and the other directories the presets write. The importer's
table is the source of truth.

## Relation to session exposure

[Session exposure](/ai-rulez/exposure/) measures what one tool loads at the start of a session and follows that tool as
measured. The load model here is independent of any tool and describes what an item is and where it applies.
