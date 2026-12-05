---
title: "SARIF export"
description: "One SARIF 2.1.0 exporter for lint, verifiers, review and judge: stable rule ids, rule metadata, locations, fingerprints, fixes, baseline state, suppressions and scan problems."
---

Every command with `--format sarif` writes through one exporter, and so does `LintReport.SARIF()` in the
[Go API](/ai-rulez/lint-api/). The log is built with [go-sarif](https://github.com/owenrumney/go-sarif) (SARIF 2.1.0), and the tests validate it with the library's own schema check.

```bash
ai-rulez validate --format sarif --output ai-rulez.sarif
ai-rulez verifiers run --format sarif
ai-rulez review --format sarif
ai-rulez judge --format sarif
```

The commands differ in what they report, not in how the document is built: the field names, the location and
fingerprint rules and the omission rules are the same. Each command keeps its own rule ids, fingerprint key and
properties.

| Command | Tool name | Rule ids | Fingerprint key |
| ------- | --------- | -------- | --------------- |
| `validate`, `scan`, `LintReport.SARIF()` | `ai-rulez` | The `AR` code (`AR001`) | `aiRulezFingerprint/v1` |
| `verifiers` | `ai-rulez verifiers` | `AR9H1/<name>`, or the verifier name | `aiRulezVerifier/v1` |
| `review` | `ai-rulez` | The `AR9G` dimension code | `aiRulezReviewFingerprint/v1` |
| `judge` | `ai-rulez judge` | `ai-rulez/<code>` | `aiRulezJudge/v1` |

## What a lint run records

- **Rules.** `tool.driver.rules[]` has one entry per reported rule: `id`, `name`, short and full description, `help`
  (text and Markdown), `helpUri` to the [rule reference](/ai-rulez/strict-validation/#rule-reference),
  `defaultConfiguration.level` and `properties.tags`. The security rules also set `security-severity` (8.0, 5.0, 2.0
  by severity) so code scanning ranks them.
- **Taxonomy.** Each rule has a `relationships` entry to its check family, and `taxonomies` lists the families
  (`security`, `references`, `budgets`, ...) the run touched.
- **Levels.** `error`, `warning` and `info` become `error`, `warning` and `note`.
- **Locations.** The physical location is relative to `%SRCROOT%`, with `startLine`, and `startColumn` and `endColumn`
  (in Unicode code points) for the flagged line. A logical location names the item (`skill/deploy`, or
  `<domain>/skill/deploy` in a domain). A finding about the project as a whole has no location.
- **Fingerprints.** `partialFingerprints["aiRulezFingerprint/v1"]` is a hash of the rule code, the repository-relative
  path and the whitespace-normalized text of the flagged line, never the line number. Inserting lines above a finding
  keeps its fingerprint, so code scanning keeps tracking the alert; editing the flagged line gives a new one.
- **Invocation.** One invocation with `executionSuccessful`, and a tool execution notification for each scan problem.
  `originalUriBaseIds` says what `%SRCROOT%` is. The document names no machine-specific path unless the caller sets a
  root URI (`SARIFOptions.RootURI`), which becomes the `%SRCROOT%` URI and the working directory.
- **Fixes.** A finding whose fix is `safe` and edits text gets a SARIF `fix`: a replacement of the line, with its
  deleted region and the inserted text. An unsafe fix, or one that only changes a file mode, is not offered, because a
  tool that applies SARIF fixes would apply it unattended.
- **Baseline.** When a baseline is applied every result has a `baselineState`: `unchanged` for a finding the baseline
  accepts, `new` for the others, and `absent` for an entry whose finding is gone. Without a baseline the property is
  not set.
- **Suppressions.** An accepted finding (baseline or `[[lint.accept]]`) stays in the log with a `suppressions` entry of
  kind `external`, status `accepted` and the reason as justification. A finding hidden by an inline
  `ai-rulez-lint-ignore` comment or an ignore path is not in the report at all, so it is not in the log either.

## Scan problems

A result that is missing from a report must not read as a clean scan. The exporter turns what the run did not cover
into results and notifications:

| Rule id | Level | When |
| ------- | ----- | ---- |
| `ai-rulez/scan-unreadable` | warning | A content file could not be read, so it was not linted |
| `ai-rulez/scan-not-linted` | note | A file named by `--path` or `--glob` was not linted, with the reason |
| `ai-rulez/scan-truncated` | warning | `--since` was cut short by its file cap, so findings in the files left out are not reported |

The same text is a `toolExecutionNotifications` entry of the invocation.

## Document shape

The writer is go-sarif, so every result, location and run carries the empty collections and default values the SARIF
2.1.0 schema allows: `"fixes": []`, `"relatedLocations": []`, `"rank": -1`, `"kind": "fail"`, `"ruleIndex"`, `"index": -1`
and `-1` byte and character offsets. They mean "none" and "unset", so a reader that ignores them sees the same
findings. `run.results` is always present, even for a clean run, and `suppressions` appears only on a suppressed result.
The output is byte-identical for the same input: rules are ordered by code, results by the report's order, and
property and fingerprint keys are sorted.

## Upload to code scanning

```yaml
- run: ai-rulez validate --format sarif --output ai-rulez.sarif
  continue-on-error: true
- uses: github/codeql-action/upload-sarif@v3
  with: { sarif_file: ai-rulez.sarif }
```

See [GitHub Actions](/ai-rulez/github-actions/) for a ready-made workflow.
