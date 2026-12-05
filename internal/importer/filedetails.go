package importer

import (
	"unicode/utf8"
)

// fileDetails are the fields of a FileAction that describe the planned file.
type fileDetails struct {
	origin  string
	kind    Kind
	globs   []string
	content *string
}

// action is the report entry of the file at rel with the given action.
func (d fileDetails) action(rel, action string) FileAction {
	return FileAction{Path: rel, Action: action, Origin: d.origin, Kind: string(d.kind), Globs: d.globs, Content: d.content}
}

// describeFiles collects, for every planned file (path below the config
// directory, domain included), its origin, content kind and globs, and with
// withContent its full text. A file no item or bundle owns (config.toml) has
// OriginProject.
func describeFiles(plan *Plan, domain string, files map[string][]byte, withContent bool) map[string]fileDetails {
	from := origins(plan, domain)
	out := make(map[string]fileDetails, len(files))
	for planned, data := range files {
		d := fileDetails{origin: OriginProject}
		if srcs := from[planned]; len(srcs) > 0 {
			d.origin = srcs[0]
		}
		if withContent && utf8.Valid(data) {
			content := string(data)
			d.content = &content
		}
		out[planned] = d
	}
	for i := range plan.Items {
		it := &plan.Items[i]
		for j, f := range it.Files() {
			d, ok := out[placed(domain, f.Path)]
			if !ok {
				continue
			}
			d.kind = it.Kind
			if j == 0 {
				d.globs = itemGlobs(it.Main)
			}
			out[placed(domain, f.Path)] = d
		}
	}
	return out
}

// itemGlobs returns the globs an item's frontmatter scopes it to (`globs` or
// `paths`).
func itemGlobs(main []byte) []string {
	fm, _, has := splitFrontmatter(string(main))
	if !has {
		return nil
	}
	parsed, _ := parseFrontmatter(fm)
	for _, key := range []string{litGlobs, litPaths} {
		if globs := globList(parsed[key]); len(globs) > 0 {
			return globs
		}
	}
	return nil
}

// globList reads a frontmatter glob value: a list is taken as written (a glob may
// hold an escaped comma), a string is a comma-separated list.
func globList(v any) []string {
	list, ok := v.([]any)
	if !ok {
		return globsFrom(v)
	}
	var out []string
	for _, e := range list {
		if s, ok := e.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}
