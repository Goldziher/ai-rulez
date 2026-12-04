---
title: "Lint and security API (Go)"
description: "Run the lint and security checks from Go with Project.Lint and CheckDocument, and receive a typed report with a security verdict, JSON and SARIF."
---

`Project.Lint` and `CheckDocument` of `github.com/Goldziher/ai-rulez/v5/pkg/airulez` run the checks that
`ai-rulez validate --strict` runs and return typed results instead of text. Use them to refuse content that carries a
high-severity finding, to annotate a pull request, or to check a document before it is written anywhere. They are
Experimental, like the rest of the package ([Embedding](/ai-rulez/embedding/#versioning)).

## Lint a project

```go
project, err := airulez.Load(ctx, airulez.Options{Workspace: ws}) // ws from airulez.DirWorkspace(dir)
if err != nil {
	return err
}
report, err := project.Lint(ctx, airulez.LintOptions{})
if err != nil {
	return err
}
if report.Security.Blocked {
	return fmt.Errorf("refusing to load: %s", strings.Join(report.Security.Reasons, "; "))
}
for _, f := range report.Style() {
	fmt.Printf("%s:%d %s %s: %s\n", f.File, f.Start.Line, f.Severity, f.Rule, f.Message)
}
```

`Lint` needs a directory workspace, because the checks read the files and index them through git (or by walking the
directory, with the default `DenyAll()` runner). On a workspace in memory or in a commit it fails with `CodeDiskRequired`.
A canceled context stops it with a `CodeValidate` error.

### Options

The zero `LintOptions` runs every check from the tree alone, with the project's own `[lint]` settings, no baseline and
no external scanner. Each option stands for a CLI flag or a `[lint]` setting, and the same fixture gives the same JSON
through either.

| Option | Same as | Meaning |
| ------ | ------- | ------- |
| `Only` | none | Keep only the findings of these rules (codes or names). An unknown rule is an error |
| `Skip` | `[lint] ignore` | Drop these rules |
| `Severity` | `[lint.severity]` | Override a rule's severity (`error`, `warning`, `info`, `off`). Wins over the project's settings; a rule the organization policy protects stays as it is |
| `Analyzers`, `SecurityOnly` | `--analyzer`, `ai-rulez scan` | Run only these check families. Others do not run, so the call is cheaper |
| `Profile` | `--lint-profile` | A preset: `default`, `strict`, `permissive` |
| `Baseline` | `--baseline` | The JSON of a `lint-baseline.json`. Accepted findings stay in the report, marked accepted |
| `ProjectBaseline` | the default baseline | Read `<config dir>/lint-baseline.json` when it exists. `Baseline` wins when both are set |
| `Now` | `--today` | The time baseline entries expire against |
| `StrictBaseline` | `--strict-baseline` | Fail the report when the baseline holds stale or expired entries |
| `Changed` | `--since` | Narrow to the files the caller lists and the files that refer to them (`Depth`, `MaxFiles`, `DepthAll`). The engine runs no git command for it |
| `External`, `AllowEgress` | `--external`, `--allow-egress` | Also run the scanners of `[[lint.external]]`. Off by default |
| `BlockOn` | none | The severity at which a security finding blocks; `error` by default |
| `FailOn` | `--fail-on` | The threshold of `Report.Failed` |

The options of one call are not kept: the loaded project is unchanged and the next call starts clean.

External scanners are processes that the project's configuration picks, so they start only when `External` is set, and
they start through the `Runner` the project was loaded with. The default `DenyAll()` refuses them and the report carries
an `AR9E2` finding that the scanner did not run: a scan that could not run is never a clean scan. Pass a `Runner` that
allows the commands you trust to run them.

### The report

`LintReport` holds:

- `Findings`: every finding, in the order of the CLI's JSON report.
- `Security`: the verdict of the security checks, kept apart from style so a caller can refuse an item without reading
  the rest. `Blocked` is true when an unaccepted security finding is at least as severe as `BlockOn`; `Reasons` has one
  line per blocking finding, `BlockedFiles` the files they are in, and `Findings` all the security findings.
- `Summary`: counts of the unaccepted findings by severity and rule; `Accepted` counts the rest.
- `Failed`: true when `validate --strict` would exit 2, counting thresholds, `[lint.ratchet]` budgets and a refused
  baseline.
- `Baseline`, `Scope`, `Notices` and `Problems`: what the baseline did, how a change narrowed the report, and what the
  run did not cover (see [SARIF](/ai-rulez/sarif/#scan-problems)).
- `Style()`: the findings that are not security findings.
- `JSON()`: the document `validate --format json` prints.
- `SARIF()` and `SARIFWith(SARIFOptions)`: the SARIF 2.1.0 log `validate --format sarif` prints
  ([SARIF export](/ai-rulez/sarif/)).

A `LintFinding` has:

| Field | Meaning |
| ----- | ------- |
| `Rule`, `Name` | The stable rule id (`AR001`) and name (`secret-detected`); codes are never renumbered |
| `Severity`, `Message` | `error`, `warning` or `info`, and the text |
| `Item` | The rule, context, skill, agent or command the file belongs to: `Kind`, `Name`, `Scope` (the domain) |
| `File`, `Path` | The path as the CLI prints it, and relative to the repository root |
| `Start`, `End` | Line and column, counted in Unicode code points from 1; `End` is exclusive. The span is the flagged line without its indentation. The column is zero when the line text was not available |
| `Fingerprint` | Identifies the finding across edits that only move it ([Fingerprints](/ai-rulez/strict-validation/#fingerprints)) |
| `Fix` | The suggested correction when there is one: `Description`, `Safe`, `Edits` (line, old and new text) and `ChangesMode` |
| `DocURL` | The page that documents the rule |
| `Analyzer`, `Scope`, `Security` | The check family and scope of the rule; `Security` is true for the `security` family |
| `Accepted`, `AcceptReason` | A finding the baseline or an `[[lint.accept]]` entry accepts; it does not block or fail |

### What `Lint` does not run

The harness-trap checks run, on the files a generate run would write, which the engine renders in memory. The inputs
that the CLI takes from other project services do not: plugin version drift, delivery, lock drift, approvals, signing,
SBOM, OKF bundles, session exposure and verifiers. A project that configures them gets those findings from the CLI
only. `Validate` checks the configuration itself.

## Check one document

```go
report, err := airulez.CheckDocument(airulez.Document{
	Kind:    "skill",
	Path:    "skills/deploy/SKILL.md", // a label for the findings; no file need exist
	Content: content,
}, airulez.DocumentOptions{})
if err == nil && report.Security.Blocked {
	// do not write the document
}
```

`CheckDocument` reads no file, starts no process and needs no `Project`. It runs the checks that need nothing but the
document, and reports exactly what `Lint` reports for that file in a project with default settings:

- the whole security family: secrets, hidden characters, instruction-override phrases, dangerous commands, taint,
  exfiltration, malware patterns;
- the shape of the markdown and its frontmatter, the description, the size budget, the skill name, required metadata
  and the frontmatter-level checks.

The checks that need the tree do not run, so their rules never appear:

- links, anchors and path references (`AR2xx`, `AR3xx`, `AR4xx`), globs that match no tracked file, names that refer to
  other items, hook scripts and skill resources;
- duplicates across items;
- the configuration-level rules: MCP, delivery, lock, plugins and harness traps.

Run `Project.Lint` for those. An inline `ai-rulez-lint-ignore` comment inside the document is not honored: the author
of the content must not be able to silence the check on it. `DocumentOptions` takes `Only`, `Skip`, `Severity`,
`Profile` and `BlockOn`, which act as in `LintOptions`. A bad kind, an absolute or `..` path, or an unknown rule is a
`CodeLintOptions` error.

## Errors

| Code | Constant | Meaning |
| ---- | -------- | ------- |
| `lint-options` | `CodeLintOptions` | An option or document the engine refuses: an unknown rule, severity, analyzer or profile, a malformed baseline, a bad document path |
| `validate` | `CodeValidate` | The lint could not run: the tree could not be indexed, a check failed, the context was canceled |
| `disk-required` | `CodeDiskRequired` | `Lint` on a workspace that is not a directory |
