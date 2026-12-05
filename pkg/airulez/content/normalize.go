package content

import (
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/Goldziher/ai-rulez/v5/internal/config"
	"github.com/Goldziher/ai-rulez/v5/internal/frontmatter"
	"github.com/Goldziher/ai-rulez/v5/internal/importer"
)

// Notes and keys of the mapping from native frontmatter to the load model. The
// table of keys is documented in website/src/content/docs/content-model.md and
// checked against ruleKeys, scopeKeys and the maps below by a test.
const (
	noteApproximated   = "approximated"
	noteInvalidValue   = "invalid_value"
	noteScopeUnreadble = "scope_unreadable"
	noteLenient        = "lenient_frontmatter"

	keyDescription = "description"
	keyName        = "name"
	keyPaths       = "paths"
	keyGlobs       = "globs"
	keyDisableAuto = "disable-model-invocation"
	keyAlways      = "alwaysApply"
	keyApplyTo     = "applyTo"
	keyExclude     = "excludeAgent"
	keyFileMatch   = "fileMatchPattern"
)

// scopeKeys are the native keys that bound where an item applies.
func scopeKeys() []string {
	return []string{keyPaths, keyGlobs, keyApplyTo, keyFileMatch}
}

// ruleKeys are the native keys the importer's rule translation reads; priority
// is read but has no field in the load model.
var ruleKeys = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		keyDescription: true, keyGlobs: true, keyPaths: true, keyFileMatch: true, keyApplyTo: true, keyAlways: true,
		"trigger": true, "inclusion": true, "activation": true, "priority": true, keyName: true,
	}
})

// consumed are the keys each kind maps onto a field of the model.
var consumed = sync.OnceValue(func() map[Kind]map[string]bool {
	return map[Kind]map[string]bool{
		KindRule: {
			keyDescription: true, keyGlobs: true, keyPaths: true, keyFileMatch: true, keyApplyTo: true, keyAlways: true,
			"trigger": true, "inclusion": true, "activation": true, keyExclude: true,
		},
		KindSkill:       {keyName: true, keyDescription: true, keyPaths: true, keyDisableAuto: true, keyExclude: true},
		KindAgent:       {keyName: true, keyDescription: true, keyExclude: true},
		KindCommand:     {keyName: true, keyDescription: true, keyExclude: true},
		KindCheck:       {keyName: true, keyDescription: true, keyExclude: true},
		KindInstruction: {keyDescription: true, keyExclude: true},
	}
})

// importerActivations maps the activation the importer's rule translation
// writes onto the model.
var importerActivations = sync.OnceValue(func() map[string]Activation {
	return map[string]Activation{
		"": ActivationAlways, "glob": ActivationGlob, "auto": ActivationSelected, "manual": ActivationManual,
	}
})

// defaultActivations are the activations of the kinds whose frontmatter does not
// decide it.
var defaultActivations = sync.OnceValue(func() map[Kind]Activation {
	return map[Kind]Activation{
		KindInstruction: ActivationAlways, KindCheck: ActivationAlways,
		KindSkill: ActivationSelected, KindAgent: ActivationSelected, KindCommand: ActivationManual,
	}
})

// nameSuffixes are the compound suffixes a format adds to a file name before its
// extension; they are not part of the item's name.
func nameSuffixes() []string {
	return []string{".instructions", ".agent", ".prompt"}
}

// buildLoad normalizes an item into the generic load model. raw is the text of
// its frontmatter block, used only to see that a scope key was named in a block
// that did not decode.
func buildLoad(it *Item, u unit, raw string) Load {
	fm := it.Frontmatter.Fields
	l := Load{Description: stringOf(fm[keyDescription]), Activation: defaultActivations()[it.Kind]}
	var globs []string
	switch it.Kind {
	case KindRule:
		globs = mapRule(it, &l)
	case KindSkill:
		globs = mapSkill(it, &l)
	}
	l.Name = nameOf(it, u)
	if it.Frontmatter.Status == ParseLenient {
		l.Notes = append(l.Notes, Note{Code: noteLenient, Message: "the frontmatter is not valid YAML as written and was read leniently: " + it.Frontmatter.Error})
	}
	if (it.Kind == KindRule || it.Kind == KindSkill) && scopeLost(fm, it.Frontmatter.Status, raw, globs, it.Kind == KindRule && explicitAlways(fm)) {
		l.Activation = ActivationManual
		l.Notes = append(l.Notes, Note{Code: noteScopeUnreadble, Message: "a scope key is present but yields no globs, so where the item applies is unknown and it is not loaded automatically"})
	}
	l.Scope = NewScope(it.Dir, globs)
	l.Exclusions = exclusions(fm)
	l.Unmapped = unmapped(fm, consumed()[it.Kind])
	sortNotes(l.Notes)
	return l
}

// mapRule applies the importer's rule key table and returns the scope globs.
func mapRule(it *Item, l *Load) []string {
	m := importer.MapRuleFrontmatter(it.Path, it.Frontmatter.Fields, it.Format == "cursor")
	if m.Description != "" {
		l.Description = m.Description
	}
	l.Activation = importerActivations()[m.Activation]
	for _, f := range m.Findings {
		switch f.Status {
		case importer.StatusApproximated:
			l.Notes = append(l.Notes, Note{Code: noteApproximated, Field: f.Field, Message: f.Reason})
		case importer.StatusDropped:
			if ruleKeys()[f.Field] && consumed()[KindRule][f.Field] {
				l.Notes = append(l.Notes, Note{Code: noteInvalidValue, Field: f.Field, Message: f.Reason})
			}
		}
	}
	return m.Globs
}

// mapSkill maps a skill's keys: paths narrow its scope, disable-model-invocation
// withdraws it from selection.
func mapSkill(it *Item, l *Load) []string {
	fm := it.Frontmatter.Fields
	if disabled, _ := fm[keyDisableAuto].(bool); disabled { //nolint:errcheck // absent or not a bool means not disabled
		l.Activation = ActivationManual
	}
	list, ok := frontmatter.StringList(fm[keyPaths])
	if !ok {
		return nil
	}
	return config.NormalizeGlobs(list)
}

// scopeLost reports whether a scope key is named but yields no globs, so where
// the item applies cannot be known. An always-applied rule is exempt: it has no
// scope to lose.
func scopeLost(fm map[string]any, status ParseStatus, raw string, globs []string, exempt bool) bool {
	if len(globs) > 0 || exempt {
		return false
	}
	for _, k := range scopeKeys() {
		if _, ok := fm[k]; ok {
			return true
		}
	}
	switch status {
	case ParseInvalid, ParseUnclosed, ParsePartial:
		return frontmatter.NamesKey(raw, scopeKeys()...)
	}
	return false
}

// explicitAlways reports a rule that says it applies everywhere: alwaysApply
// true, or an applyTo that matches every file.
func explicitAlways(fm map[string]any) bool {
	if on, _ := fm[keyAlways].(bool); on { //nolint:errcheck // absent or not a bool is not always
		return true
	}
	list, ok := frontmatter.StringList(fm[keyApplyTo])
	if !ok || len(list) != 1 {
		return false
	}
	glob := strings.TrimSpace(list[0])
	return glob == "**" || glob == "**/*"
}

// exclusions reads the agents an item must not apply to.
func exclusions(fm map[string]any) []string {
	list, ok := frontmatter.StringList(fm[keyExclude])
	if !ok {
		return nil
	}
	return config.NormalizeGlobs(list)
}

// unmapped lists the frontmatter keys no field of the model reads, sorted.
func unmapped(fm map[string]any, mapped map[string]bool) []string {
	var out []string
	for k := range fm {
		if !mapped[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func sortNotes(notes []Note) {
	sort.SliceStable(notes, func(i, j int) bool {
		if notes[i].Code != notes[j].Code {
			return notes[i].Code < notes[j].Code
		}
		return notes[i].Field < notes[j].Field
	})
}

// nameOf is the name of an item: its frontmatter name for a skill, agent,
// command or check, else derived from its file.
func nameOf(it *Item, u unit) string {
	if it.Kind != KindRule && it.Kind != KindInstruction {
		if n := stringOf(it.Frontmatter.Fields[keyName]); n != "" {
			return n
		}
	}
	switch it.Kind {
	case KindInstruction:
		return path.Base(it.Path)
	case KindSkill:
		return path.Base(u.skillDir)
	}
	name := u.rel
	if name == "" {
		name = strings.TrimSuffix(path.Base(it.Path), path.Ext(it.Path))
	}
	for _, suffix := range nameSuffixes() {
		name = strings.TrimSuffix(name, suffix)
	}
	return name
}

func stringOf(v any) string {
	s, _ := v.(string) //nolint:errcheck // a value that is not a string is no text
	return strings.TrimSpace(s)
}
