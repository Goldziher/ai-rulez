package lint

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Kinds of ScanProblem.
const (
	// ProblemUnreadable is a content file the run could not read.
	ProblemUnreadable = "unreadable"
	// ProblemNotLinted is a file a --path or --glob pick named that was not linted.
	ProblemNotLinted = "not-linted"
	// ProblemTruncated is a changed-files scope cut short by its file cap.
	ProblemTruncated = "truncated"
)

// ScanProblem is something that kept the run from covering all it was asked
// to: a result absent from the findings that a reader must not mistake for a
// clean scan.
type ScanProblem struct {
	// Kind is ProblemUnreadable, ProblemNotLinted or ProblemTruncated.
	Kind string `json:"kind"`
	// File is the display path of the file; empty for a problem of the whole run.
	File string `json:"file,omitempty"`
	// Message says what happened.
	Message string `json:"message"`
}

// noteUnreadable records a content file that could not be read.
func (r *runner) noteUnreadable(abs string) {
	r.problems = append(r.problems, ScanProblem{
		Kind: ProblemUnreadable, File: r.display(abs), Message: "the file could not be read, so it was not linted",
	})
}

// assignItems records on each finding the item its file belongs to.
func (r *runner) assignItems() {
	byFile := map[string]ItemRef{}
	for i := range r.items {
		it := &r.items[i]
		byFile[filepath.Clean(it.abs)] = itemRefOf(it)
	}
	for i := range r.findings {
		f := &r.findings[i]
		if f.File == "" {
			continue
		}
		// File has forward slashes, also when it is absolute (a project on another Windows drive).
		abs := filepath.Clean(filepath.FromSlash(f.File))
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(r.cwd, abs)
		}
		if ref, ok := byFile[abs]; ok {
			f.meta().Item = &ref
		}
	}
}

// itemRefOf names an item; a resource document of a skill is named after its skill.
func itemRefOf(it *item) ItemRef {
	name := itemID(it.kind, it.cf)
	if it.isDoc && it.itemDir != "" {
		name = filepath.Base(it.itemDir)
	}
	return ItemRef{Kind: it.kind, Name: name, Scope: it.domain}
}

// problemsOf lists the problems of the reports in a stable order: the run's own
// (unreadable files), the picked files that were not linted, and a truncated scope.
func problemsOf(reports []*Report, scope *ChangedScope, notices []string) []ScanProblem {
	var out []ScanProblem
	for _, r := range reports {
		out = append(out, r.Problems...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].File < out[j].File })
	for _, n := range notices {
		out = append(out, noticeProblem(n))
	}
	if scope != nil && scope.Truncated > 0 {
		out = append(out, ScanProblem{
			Kind:    ProblemTruncated,
			Message: truncatedMessage(scope.Truncated),
		})
	}
	return out
}

// noticeSeparator splits a "<file>: not linted (<reason>)" notice.
const noticeSeparator = ": not linted ("

// noticeProblem turns a Notices line into a problem.
func noticeProblem(notice string) ScanProblem {
	if file, rest, ok := strings.Cut(notice, noticeSeparator); ok {
		return ScanProblem{Kind: ProblemNotLinted, File: file, Message: "not linted (" + rest}
	}
	return ScanProblem{Kind: ProblemNotLinted, Message: notice}
}

// truncatedMessage says how many files a changed-files scope left out.
func truncatedMessage(n int) string {
	return fmt.Sprintf("%d file(s) farthest from the changed files were left out by the file cap, so findings in them are not reported", n)
}
