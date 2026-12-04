// Package content reads the agent configuration a repository already carries
// (instruction files, rules, skills, agents, commands and review checks, in any
// supported tool's layout, at any depth of a monorepo) and normalizes every item
// into one generic load model that belongs to ai-rulez, not to any tool.
//
// Stability: everything in this package is Experimental, like package airulez.
//
// # Scanning
//
// Scan reads an airulez.Workspace, which may be a directory, a tree in memory or
// a git commit (airulez.GitSnapshot reads no checkout), and returns typed Items
// in a deterministic order. A scan never executes anything, never follows a
// symlink out of the workspace root and never reads a remote. It is bounded by
// Limits; a limit that cuts the result sets Result.Truncated and names the limit
// in Result.Limits instead of cutting silently. Every Item keeps the parse
// status of its frontmatter next to the fields that could be read, so a broken
// block is visible instead of reading as an absent one.
//
// The scan lists the workspace as it is: it does not read .gitignore, so a
// directory scan sees ignored files that a snapshot of the same commit does not
// hold. Directories named .git, node_modules and .ai-rulez are never entered.
//
// # The load model
//
// Every item carries a Load: a Scope (where it applies: the repository root, a
// directory subtree, or a glob list below a directory), an Activation (always,
// glob, selected or manual), Exclusions (agents it must not apply to) and its
// Imports, resolved by one model: a relative path from the importing file,
// bounded depth, cycle detection and no escape from the root.
//
// Each format's native keys (paths, globs, applyTo, alwaysApply, inclusion,
// trigger, fileMatchPattern, description-only rules, disable-model-invocation,
// excludeAgent) map onto those fields. A key with no generic field is listed in
// Load.Unmapped and stays in Item.Frontmatter; it is never dropped. Where a
// format's native behavior differs from the model, Load.Notes records it. A note
// is information for a reader and never changes resolution.
//
// Items that apply at one path are ordered by Compare: the nearest scope first,
// then an override file before its siblings, then lexical order of the source
// path. The model is ai-rulez's contract. It does not reproduce how any tool
// loads files.
package content
