<p align="center">
  <img src="https://raw.githubusercontent.com/Goldziher/ai-rulez/main/docs/assets/ai-rulez-banner.png" alt="AI-Rulez" width="820" />
</p>

# ai-rulez

[![npm version](https://img.shields.io/npm/v/ai-rulez?color=blue)](https://www.npmjs.com/package/ai-rulez)
[![License](https://img.shields.io/github/license/Goldziher/ai-rulez?color=blue)](https://github.com/Goldziher/ai-rulez/blob/main/LICENSE)

One source for the rules, skills and settings of every AI coding assistant. ai-rulez keeps them in a single `.ai-rulez/` directory and generates the native files of 52 tools (`AGENTS.md`, `CLAUDE.md`, `.cursor/rules/`, skills, MCP and settings files), then validates, locks, signs and publishes them.

Documentation: [goldziher.github.io/ai-rulez](https://goldziher.github.io/ai-rulez/)

## Install

Requires Node.js 22 or newer.

```bash
npm install -g ai-rulez
```

Or run it without installing:

```bash
npx ai-rulez@latest init acme
```

The package is a thin launcher for the `ai-rulez` Go binary. The binary for your platform (Linux on amd64 and arm64,
macOS on arm64, Windows on amd64) arrives from the npm registry as an optional `@ai-rulez/<os>-<cpu>` dependency, so
installing needs no access beyond the registry. If that dependency is missing, for example after `--omit=optional`, the
launcher downloads the binary from the matching GitHub release on the first run and verifies its SHA-256 checksum.
Linux binaries need glibc; Alpine (musl) is not supported.

## Quickstart

```bash
ai-rulez init acme
ai-rulez add rule testing --content '# Testing

- Every bug fix ships with a regression test.'
ai-rulez generate
```

Set the tools you use in `.ai-rulez/config.toml` with `presets = ["claude", "cursor", "codex"]`. Run
`ai-rulez generate --check` in CI to catch drift. The
[Quick start](https://goldziher.github.io/ai-rulez/quick-start/) covers the rest.

## Private registries and offline installs

To avoid the GitHub download, publish the package with binaries in `bin/` named `ai-rulez-linux-amd64`,
`ai-rulez-linux-arm64`, `ai-rulez-darwin-arm64` or `ai-rulez-windows-amd64.exe`. The launcher
uses a packaged binary first. Intel macOS (x86_64) is not supported. If the Windows binary needs `liter_llm_ffi.dll`, add it as `bin/liter_llm_ffi.dll`.

## Other channels

Homebrew (`brew install goldziher/tap/ai-rulez`), PyPI (`pipx install ai-rulez` or `uv tool install ai-rulez`) and Go
(`go install github.com/Goldziher/ai-rulez/v5/cmd/ai-rulez@latest`). See
[Installation](https://goldziher.github.io/ai-rulez/installation/).

## Links

[Documentation](https://goldziher.github.io/ai-rulez/) · [Source](https://github.com/Goldziher/ai-rulez) ·
[Issues](https://github.com/Goldziher/ai-rulez/issues) · [MIT license](https://github.com/Goldziher/ai-rulez/blob/main/LICENSE)
