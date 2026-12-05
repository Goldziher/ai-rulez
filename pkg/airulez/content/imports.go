package content

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/Goldziher/ai-rulez/v5/internal/frontmatter"
	"github.com/Goldziher/ai-rulez/v5/internal/repoindex"
)

var (
	importRe   = regexp.MustCompile(`(?:^|[\s(\[])@([^\s)\]>"'` + "`" + `]+)`)
	codeSpanRe = regexp.MustCompile("`[^`\n]*`")
)

// importExtensions are the text files an import may name without a ./ prefix.
var importExtensions = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		".md": true, ".mdc": true, ".mdx": true, ".markdown": true, ".txt": true,
		".json": true, ".yaml": true, ".yml": true, ".toml": true, ".rst": true,
	}
})

// importRef is one `@path` reference found in a text.
type importRef struct {
	line int
	ref  string
}

// importRefs lists the `@path` references of a markdown text, outside fenced code
// and inline code spans. A reference is a path: it starts with ./ or ../, or ends
// in a text extension; "@name" and "@user@host" are not imports. line is 1-based
// within the text.
func importRefs(text string) []importRef {
	var out []importRef
	fence := ""
	for i, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if mark := fenceMark(trimmed); mark != "" {
			switch {
			case fence == "":
				fence = mark
			case mark[0] == fence[0] && len(mark) >= len(fence) && strings.Trim(trimmed, mark[:1]) == "":
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		plain := codeSpanRe.ReplaceAllStringFunc(line, func(s string) string { return strings.Repeat(" ", len(s)) })
		for _, m := range importRe.FindAllStringSubmatch(plain, -1) {
			ref := strings.TrimRight(m[1], ".,;:!?")
			if isImportPath(ref) {
				out = append(out, importRef{line: i + 1, ref: ref})
			}
		}
	}
	return out
}

// fenceMark is the opening run of a fenced code line, "" for any other line.
func fenceMark(line string) string {
	for _, c := range []byte{'`', '~'} {
		if n := len(line) - len(strings.TrimLeft(line, string(c))); n >= 3 {
			return line[:n]
		}
	}
	return ""
}

func isImportPath(ref string) bool {
	if ref == "" || strings.Contains(ref, "@") || strings.Contains(ref, "://") || strings.Contains(ref, "{{") || strings.Contains(ref, "${") {
		return false
	}
	return strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "../") || importExtensions()[strings.ToLower(path.Ext(ref))]
}

// importRun resolves the imports of one item.
type importRun struct {
	s      *scanner
	budget int
}

// resolveImports resolves the imports of every instruction and rule: their
// bodies are the text that composes into a context. The imports are the
// item's own, so two items importing one file each report it.
func (s *scanner) resolveImports() {
	for i := range s.res.Items {
		it := &s.res.Items[i]
		if it.Hash == "" || (it.Kind != KindInstruction && it.Kind != KindRule) {
			continue
		}
		self := s.readFile(it.Path)
		run := &importRun{s: s, budget: s.limits.MaxImports}
		it.Load.Imports = run.resolve(it.Path, it.Body, s.bodyLine[it.Path], []string{self.final}, 1)
		it.Problems = append(it.Problems, importProblems(it.Load.Imports)...)
	}
}

// resolve resolves the references of the text of file from. A relative reference
// is taken from the directory of the path the file was named by, not from where a
// symlink leads, so one file reads the same targets as an item and as an import.
// chain holds the files that led here, so a reference back onto one is a cycle.
func (r *importRun) resolve(from, body string, offset int, chain []string, depth int) []Import {
	refs := importRefs(body)
	if len(refs) == 0 {
		return nil
	}
	out := make([]Import, 0, len(refs))
	for _, ref := range refs {
		im := Import{Ref: ref.ref, Line: ref.line + offset, From: from}
		r.target(&im, chain, depth)
		out = append(out, im)
	}
	return out
}

// target resolves one import in place.
func (r *importRun) target(im *Import, chain []string, depth int) {
	rel, reason := importPath(im.From, im.Ref)
	if reason != "" {
		im.Status, im.Detail = ImportOutside, reason
		return
	}
	if r.budget <= 0 {
		im.Status, im.Path, im.Detail = ImportLimit, rel, "more imports than the per-item limit"
		r.s.refusedImports++
		return
	}
	r.budget--
	if depth > r.s.limits.MaxImportDepth {
		im.Status, im.Path, im.Detail = ImportTooDeep, rel, fmt.Sprintf("deeper than %d hops", r.s.limits.MaxImportDepth)
		r.s.refusedDeep++
		return
	}
	fr := r.s.readFile(rel)
	switch {
	case fr.outside:
		im.Status, im.Detail = ImportOutside, "a symlink on the path leaves the repository root"
		return
	case fr.notFound:
		im.Status, im.Path, im.Detail = ImportMissing, rel, "the file does not exist"
		return
	case !fr.readable():
		im.Status, im.Path, im.Detail = ImportUnreadable, rel, "the target is not a readable file"
		return
	}
	im.Path = fr.final
	if slices.Contains(chain, fr.final) {
		im.Status, im.Detail = ImportCycle, "the file is already on the import chain"
		return
	}
	im.Status, im.Hash, im.Size, im.Truncated = ImportResolved, repoindex.Hash(fr.data), fr.size, fr.truncated
	if fr.truncated {
		r.s.truncated[fr.final] = true
	}
	block := frontmatter.Split(fr.data)
	offset := 0
	if block.Closed {
		offset = block.BodyLine - 1
	}
	im.Imports = r.resolve(rel, block.Body, offset, append(slices.Clone(chain), fr.final), depth+1)
}

// importPath turns a reference into a root-relative path, lexically. reason is
// set for an absolute or home path and for one that leaves the root.
func importPath(from, ref string) (rel, reason string) {
	if strings.HasPrefix(ref, "~") || strings.HasPrefix(ref, "/") {
		return "", "an absolute or home path is outside the repository root"
	}
	clean := path.Clean(path.Join(path.Dir(from), ref))
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", "the path leaves the repository root"
	}
	return clean, ""
}

// importProblems flattens the imports that did not resolve into problems.
func importProblems(imports []Import) []Problem {
	var out []Problem
	for i := range imports {
		im := &imports[i]
		if im.Truncated {
			out = append(out, Problem{
				Code: ProblemTruncated, Path: im.Path,
				Detail: fmt.Sprintf("line %d: @%s: only the first bytes up to the limit were read", im.Line, im.Ref),
			})
		}
		if im.Status != ImportResolved {
			out = append(out, Problem{
				Code: ProblemUnresolvedImport, Path: im.From,
				Detail: fmt.Sprintf("line %d: @%s: %s: %s", im.Line, im.Ref, im.Status, im.Detail),
			})
		}
		out = append(out, importProblems(im.Imports)...)
	}
	return out
}
