package repoindex

import (
	"math"
)

// Unit is a file that marks an item, recognized from its path alone.
type Unit struct {
	Kind Kind
	// Source names the convention the unit belongs to (claude, agents, cursor,
	// copilot, ...).
	Source string
	// Scope is the directory that holds the convention file or directory.
	Scope string
	// File is the marker file: SKILL.md for a skill, the item file otherwise.
	File string
	// Path is the skill directory for a skill and File otherwise.
	Path string
	// Rel is the path below the kind's directory without its extension, with the
	// separators turned into dots (rules, agents and commands only).
	Rel string
}

// Discover recognizes the units in a file listing without reading any file, the
// way Build does: the same conventions, presets, skips and excludes, the
// outermost skill winning over a skill nested in it. Units are ordered by scope
// depth, scope and path. The item cap does not apply: a caller applies its own.
func Discover(files []string, opts Options) ([]Unit, error) {
	exclude, err := NewExcluder(opts.Exclude)
	if err != nil {
		return nil, err
	}
	b := &builder{opts: opts, limit: math.MaxInt, exclude: exclude, markers: map[string]map[string]bool{}}
	b.collect(files)
	units := make([]Unit, 0, len(b.cands))
	for i := range b.cands {
		c := &b.cands[i]
		units = append(units, Unit{Kind: c.kind, Source: c.source, Scope: c.scope, File: c.file, Path: c.unit, Rel: c.rel})
	}
	return units, nil
}
