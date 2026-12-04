package importer

import (
	"sort"

	"gopkg.in/yaml.v3"
)

// ContextFile is a native file that carries instructions for the directory that
// holds it (or, for a file inside a tool directory, the directory above that).
type ContextFile struct {
	// Path is the slash-separated path below the directory it governs.
	Path string
	// Preset is the preset the path implies, "" when several presets share it
	// (AGENTS.md).
	Preset string
}

// ContextFiles lists every native instruction file the importer knows, sorted by
// path: the root files of the presets and the legacy single-file formats.
func ContextFiles() []ContextFile {
	var out []ContextFile
	for _, s := range nativeSources() {
		if s.Kind == KindContext {
			out = append(out, ContextFile{Path: s.Path, Preset: s.impliedPreset()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// RuleMapping is a native rule's frontmatter translated to the activation and
// globs the importer writes.
type RuleMapping struct {
	Description string
	// Activation is "glob", "auto", "manual" or "" (always applied).
	Activation string
	Globs      []string
	// Findings report every key that was dropped or approximated.
	Findings []Finding
}

// MapRuleFrontmatter translates the frontmatter of a native rule through the
// importer's key table (description, globs, paths, fileMatchPattern, applyTo,
// alwaysApply, trigger, inclusion). cursor selects the Cursor dialect, where a
// rule with none of alwaysApply, globs or a description is applied manually.
// source names the file in the findings.
func MapRuleFrontmatter(source string, fm map[string]any, cursor bool) RuleMapping {
	meta, findings := translateRule(source, fm, cursor)
	return RuleMapping{Description: meta.Description, Activation: meta.Activation, Globs: meta.Globs, Findings: findings}
}

// ParseFrontmatterQuoted reads the YAML of a frontmatter block after quoting the
// values editors leave unquoted (an unquoted `globs: **/*.ts` starts with a YAML
// alias). ok is false when the block still does not decode as a mapping.
func ParseFrontmatterQuoted(raw string) (fm map[string]any, ok bool) {
	fm = map[string]any{}
	if err := yaml.Unmarshal([]byte(quoteIndicatorValues(raw)), &fm); err != nil || fm == nil {
		return nil, false
	}
	return fm, true
}
