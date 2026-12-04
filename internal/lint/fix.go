package lint

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/Goldziher/ai-rulez/v5/internal/gitutil"
	"github.com/Goldziher/ai-rulez/v5/internal/safefs"
	"github.com/samber/oops"
)

// Fixes are mechanical corrections a finding can carry. They exist only for
// cases that are deterministic and local: a frontmatter key spelled with the
// wrong separator, a skill name that is not lowercase-hyphen, a script or hook
// without the executable bit. Applying them is idempotent (an edit states the
// line it replaces and is skipped when the line changed), touches authored
// sources only (never a generated output), and never applies to security
// findings.

// FixConfidence says how safe it is to apply a fix unattended.
type FixConfidence string

// Fix confidences. A safe fix cannot change what an item means; an unsafe one
// can (renaming a skill changes the name it is invoked by).
const (
	FixSafe   FixConfidence = "safe"
	FixUnsafe FixConfidence = "unsafe"
)

// Edit replaces one whole line. Old is the line as the lint run saw it (without
// its line ending); the edit is skipped when the file no longer has it there.
// After inserts lines (joined by "\n") below the edited line unless they are
// already there, and FinalNewline makes the file end with a newline; an edit
// that only inserts has Old == New.
type Edit struct {
	File string // absolute
	// Path is File relative to the repository root, slash separated; set by the
	// run, empty when File lies outside the repository.
	Path         string
	Line         int // 1-based
	Old          string
	New          string
	After        string
	FinalNewline bool
}

// Chmod adds the executable bit (where the read bit is set) to a file.
type Chmod struct {
	File string // absolute
}

// Fix is the correction attached to a finding.
type Fix struct {
	Description string
	Confidence  FixConfidence
	Edits       []Edit
	Chmods      []Chmod
	// Outside lets the edits reach a hand-written harness file outside the
	// authored source root (harness trap fixes). A generated output is still
	// refused.
	Outside bool
}

// addFix records a finding like add and attaches fix to it when it was recorded
// (not disabled or suppressed).
func (r *runner) addFix(fix *Fix, code, abs string, line int, format string, args ...any) {
	before := len(r.findings)
	r.add(code, abs, line, format, args...)
	if len(r.findings) > before {
		r.findings[len(r.findings)-1].meta().Fix = fix
	}
}

// Fixable reports whether the finding carries a fix.
func (f *Finding) Fixable() bool { return f.Meta != nil && f.Meta.Fix != nil }

// FixOptions controls ApplyFixes.
type FixOptions struct {
	// Unsafe also applies FixUnsafe fixes.
	Unsafe bool
	// DryRun computes the result and diff without touching any file.
	DryRun bool
	// EditRoot, when set, limits text edits to files below it (the authored
	// source directory); a chmod is not limited.
	EditRoot string
	// ProjectRoot, when set, bounds the fixes that edit outside EditRoot
	// (Fix.Outside): the file must be a regular file, not a symlink, with no
	// symlink on its path, below this directory.
	ProjectRoot string
	// DiffRoot is the directory the paths in the unified diff are relative to
	// (the repository root, so `git apply` works from it). When empty the
	// absolute path is used without its leading slash.
	DiffRoot string
	// Refuse returns a reason when the file must not be modified (a generated
	// output, a file outside the authored sources), or "".
	Refuse func(abs string) string
}

// FixApplied describes one fix that was (or, in a dry run, would be) applied.
type FixApplied struct {
	Fingerprint string
	Code        string
	File        string
	Line        int
	Description string
	Confidence  FixConfidence
	// Targets are the absolute paths the fix edits or changes the mode of.
	Targets []string
}

// FixSkipped describes a finding whose fix was not applied, and why.
type FixSkipped struct {
	Code   string
	File   string
	Line   int
	Reason string
}

// FixResult is the outcome of ApplyFixes.
type FixResult struct {
	Applied []FixApplied
	Skipped []FixSkipped
	// Files lists the files that were (or would be) changed, sorted.
	Files []string
	// Diff is a unified diff of the text edits plus a `chmod` line per mode change.
	Diff string
}

// ApplyFixes applies the fixes carried by findings. Accepted findings are left
// alone, security findings are never fixed, and unsafe fixes need o.Unsafe.
func ApplyFixes(findings []Finding, o FixOptions) (FixResult, error) {
	var res FixResult
	plan := planFixes(findings, o, &res)

	files := make([]string, 0, len(plan.edits))
	for f := range plan.edits {
		files = append(files, f)
	}
	sort.Strings(files)
	changed := map[string]bool{}
	failed := map[string]string{} // file -> reason, for every fix that touches it
	var diff strings.Builder
	for _, file := range files {
		diffText, err := applyEdits(file, diffName(o.DiffRoot, file), plan.edits[file], o.DryRun)
		if err != nil {
			failed[file] = err.Error()
			continue
		}
		if diffText != "" {
			changed[file] = true
			diff.WriteString(diffText)
		}
	}
	chmods := make([]string, 0, len(plan.chmods))
	for f := range plan.chmods {
		chmods = append(chmods, f)
	}
	sort.Strings(chmods)
	for _, file := range chmods {
		line, did, err := applyChmod(file, o.DryRun)
		if err != nil {
			failed[file] = err.Error()
			continue
		}
		if did {
			changed[file] = true
			diff.WriteString(line)
		}
	}

	for i := range plan.candidates {
		p := &plan.candidates[i]
		if reason := failedReason(p, failed); reason != "" {
			res.Skipped = append(res.Skipped, FixSkipped{Code: p.code, File: p.file, Line: p.line, Reason: reason})
			continue
		}
		if anyChanged(p.targets, changed) {
			res.Applied = append(res.Applied, p.applied)
		}
	}
	for f := range changed {
		res.Files = append(res.Files, f)
	}
	sort.Strings(res.Files)
	res.Diff = diff.String()
	return res, nil
}

type plannedFix struct {
	applied FixApplied
	code    string
	file    string
	line    int
	targets []string
}

type fixPlan struct {
	edits      map[string][]Edit
	chmods     map[string]bool
	candidates []plannedFix
}

func planFixes(findings []Finding, o FixOptions, res *FixResult) fixPlan {
	plan := fixPlan{edits: map[string][]Edit{}, chmods: map[string]bool{}}
	taken := map[string]Edit{} // "file:line" -> the edit already planned there
	for i := range findings {
		f := &findings[i]
		if !f.Fixable() || f.IsAccepted() {
			continue
		}
		skip := func(reason string) {
			res.Skipped = append(res.Skipped, FixSkipped{Code: f.Code, File: f.RepoPath(), Line: f.Line, Reason: reason})
		}
		fix := f.Meta.Fix
		switch {
		case isSecurityCode(f.Code):
			skip("security findings are never fixed automatically")
			continue
		case fix.Confidence == FixUnsafe && !o.Unsafe:
			skip("unsafe fix; use --fix-unsafe")
			continue
		}
		if reason := refuseFix(fix, o); reason != "" {
			skip(reason)
			continue
		}
		p := plannedFix{code: f.Code, file: f.RepoPath(), line: f.Line, applied: FixApplied{
			Fingerprint: f.Fingerprint(), Code: f.Code, File: f.RepoPath(), Line: f.Line,
			Description: fix.Description, Confidence: fix.Confidence,
		}}
		conflict := ""
		for _, e := range fix.Edits {
			key := fmt.Sprintf("%s:%d", e.File, e.Line)
			if prev, dup := taken[key]; dup && prev != e {
				conflict = fmt.Sprintf("another fix already rewrites line %d", e.Line)
				break
			}
		}
		if conflict != "" {
			skip(conflict)
			continue
		}
		for _, e := range fix.Edits {
			key := fmt.Sprintf("%s:%d", e.File, e.Line)
			if _, dup := taken[key]; !dup {
				taken[key] = e
				plan.edits[e.File] = append(plan.edits[e.File], e)
			}
			p.targets = append(p.targets, e.File)
		}
		for _, c := range fix.Chmods {
			plan.chmods[c.File] = true
			p.targets = append(p.targets, c.File)
		}
		p.applied.Targets = p.targets
		plan.candidates = append(plan.candidates, p)
	}
	return plan
}

func refuseFix(fix *Fix, o FixOptions) string {
	for _, e := range fix.Edits {
		if reason := refuseEdit(e.File, fix.Outside, o); reason != "" {
			return reason
		}
	}
	for _, c := range fix.Chmods {
		// chmod follows symlinks, so the file must be a regular file inside the project.
		if reason := chmodRefusal(c.File, o.ProjectRoot); reason != "" {
			return reason
		}
		if o.Refuse != nil {
			if r := o.Refuse(c.File); r != "" {
				return r
			}
		}
	}
	return ""
}

// refuseEdit says why one text edit of file may not be applied: it is outside
// the authored sources (unless the fix is an outside fix, which the project
// root bounds instead), or the caller refuses the file.
func refuseEdit(file string, outside bool, o FixOptions) string {
	if o.EditRoot != "" && !outside && !safefs.Within(o.EditRoot, gitutil.Resolve(file)) {
		return "the file is not an authored source under " + filepath.ToSlash(o.EditRoot)
	}
	if outside {
		if o.ProjectRoot == "" && o.EditRoot != "" {
			// An outside fix skips the EditRoot bound; without a project root it
			// would be bound by nothing.
			return "the project root is unknown, so a file outside the authored sources is not edited"
		}
		if o.ProjectRoot != "" {
			if reason := outsideFixRefusal(file, o.ProjectRoot); reason != "" {
				return reason
			}
		}
	}
	if o.Refuse != nil {
		return o.Refuse(file)
	}
	return ""
}

// outsideFixRefusal says why a fix outside the authored sources may not edit
// file: it must be a regular file (not a symlink) whose resolved path, through
// every directory on the way, lies inside root. A link out of the project would turn a
// hand-written-file fix into a write anywhere the user can write.
func outsideFixRefusal(file, root string) string {
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return "the file is not a regular file (a symlink is never edited)"
	}
	resolved, err := filepath.EvalSymlinks(file)
	if err != nil || !safefs.Within(gitutil.Resolve(root), resolved) {
		return "the file is not inside the project (a symlink on its path leaves it)"
	}
	return ""
}

// chmodRefusal says why file may not get the executable bit: it must be a
// regular file (os.Chmod would follow a symlink out of the project) and, when
// root is known, resolve to a path inside it.
func chmodRefusal(file, root string) string {
	if root != "" {
		return outsideFixRefusal(file, root)
	}
	if info, err := os.Lstat(file); err != nil || !info.Mode().IsRegular() {
		return "the file is not a regular file (a symlink is never made executable)"
	}
	return ""
}

func anyChanged(targets []string, changed map[string]bool) bool {
	for _, t := range targets {
		if changed[t] {
			return true
		}
	}
	return false
}

func failedReason(p *plannedFix, failed map[string]string) string {
	for _, t := range p.targets {
		if reason, bad := failed[t]; bad {
			return reason
		}
	}
	return ""
}

var errStale = errors.New("the file changed since the lint run; nothing was rewritten")

// diffRow is one line of the before and after of an edited file.
type diffRow struct {
	old, new       string
	hasOld, hasNew bool
	// noNL marks the last line of a file that had no final newline and gets
	// one; eolRow is the empty element after the last newline, written but
	// not shown in the diff.
	noNL, eolRow bool
}

// diffName is the path shown in a diff header: file relative to root, slash
// separated, never starting with a slash.
func diffName(root, file string) string {
	if root != "" {
		if rel, err := filepath.Rel(gitutil.Resolve(root), gitutil.Resolve(file)); err == nil && !safefs.RelEscapes(rel) {
			return filepath.ToSlash(rel)
		}
	}
	return strings.TrimLeft(filepath.ToSlash(file), "/")
}

// applyEdits rewrites the lines of one file. It returns the unified diff of the
// change, or "" when no edit applied (already fixed). Line endings are kept:
// an edited line keeps its CR, and a line inserted into a CRLF file gets one.
func applyEdits(file, name string, edits []Edit, dry bool) (string, error) {
	data, err := os.ReadFile(file) //nolint:gosec // a source file the lint run read
	if err != nil {
		return "", oops.Wrapf(err, "read %s", file)
	}
	info, err := os.Stat(file)
	if err != nil {
		return "", oops.Wrapf(err, "stat %s", file)
	}
	rows, applied, err := editRows(string(data), edits)
	if err != nil {
		return "", err
	}
	if applied == 0 {
		return "", nil
	}
	newLines := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.hasNew || row.eolRow {
			newLines = append(newLines, row.new)
		}
	}
	if !dry {
		if err := gitutil.WriteFileAtomic(file, []byte(strings.Join(newLines, "\n")), info.Mode().Perm()); err != nil {
			return "", oops.Wrapf(err, "write %s", file)
		}
	}
	return unifiedRowDiff(name, rows), nil
}

// editRows applies edits to the text of a file and returns the before and after
// of every line, with the number of changes made (0 when already fixed).
func editRows(text string, edits []Edit) (rows []diffRow, applied int, err error) {
	oldLines := strings.Split(text, "\n")
	newAt := append([]string(nil), oldLines...)
	after := make([][]string, len(oldLines))
	sort.Slice(edits, func(i, j int) bool { return edits[i].Line < edits[j].Line })
	wantEOL := false
	for _, e := range edits {
		if e.Line < 1 || e.Line > len(newAt) {
			return nil, 0, errStale
		}
		changed, stale := applyEdit(e, newAt, oldLines, after)
		if stale {
			return nil, 0, errStale
		}
		applied += changed
		wantEOL = wantEOL || e.FinalNewline
	}
	eol := ""
	if strings.Contains(text, "\r\n") {
		eol = "\r"
	}
	rows, lastOriginal := layoutRows(oldLines, newAt, after, eol)
	if wantEOL && rows[len(rows)-1].new != "" {
		rows[lastOriginal].noNL = true // the file ends without a newline and gets one
		rows = append(rows, diffRow{eolRow: true})
		applied++
	}
	if eol != "" {
		for i := range rows[:len(rows)-1] {
			if rows[i].hasNew && !strings.HasSuffix(rows[i].new, "\r") {
				rows[i].new += eol
			}
		}
	}
	return rows, applied, nil
}

// layoutRows pairs every original line with its replacement and the lines
// inserted after it (given eol), and returns the index of the row of the last
// original line.
func layoutRows(oldLines, newAt []string, after [][]string, eol string) (rows []diffRow, lastOriginal int) {
	for i, old := range oldLines {
		lastOriginal = len(rows)
		if i > 0 && i == len(oldLines)-1 && old == "" && len(after[i]) == 0 {
			// The empty element after the final newline is not a line of the file:
			// it is written back but takes no part in the diff.
			rows = append(rows, diffRow{new: newAt[i], eolRow: true})
			continue
		}
		rows = append(rows, diffRow{old: old, new: newAt[i], hasOld: true, hasNew: true})
		for _, l := range after[i] {
			rows = append(rows, diffRow{new: l + eol, hasNew: true})
		}
	}
	return rows, lastOriginal
}

// applyEdit applies one edit to newAt (the replaced lines) and after (inserted
// lines). It returns how many changes it made and whether the file no longer
// has the line the edit expects.
func applyEdit(e Edit, newAt, oldLines []string, after [][]string) (changed int, stale bool) {
	idx := e.Line - 1
	cur, cr := strings.TrimSuffix(newAt[idx], "\r"), ""
	if strings.HasSuffix(newAt[idx], "\r") {
		cr = "\r"
	}
	switch {
	case cur == e.Old:
		if e.New != e.Old {
			newAt[idx] = e.New + cr
			changed++
		}
	case cur != e.New:
		return 0, true
	}
	if e.After != "" {
		if lines := strings.Split(e.After, "\n"); !followedBy(oldLines, idx, lines) {
			after[idx] = lines
			changed++
		}
	}
	return changed, false
}

// followedBy reports whether the lines right after index idx are lines (CRs ignored).
func followedBy(file []string, idx int, lines []string) bool {
	if idx+len(lines) >= len(file) {
		return false
	}
	for i, l := range lines {
		if strings.TrimSuffix(file[idx+1+i], "\r") != l {
			return false
		}
	}
	return true
}

// applyChmod adds the executable bit. did is false when it was already set.
func applyChmod(file string, dry bool) (line string, did bool, err error) {
	info, err := os.Stat(file)
	if err != nil {
		return "", false, oops.Wrapf(err, "stat %s", file)
	}
	mode := info.Mode().Perm()
	want := mode | ((mode & 0o444) >> 2)
	var sb strings.Builder
	if want != mode {
		if !dry {
			if err := os.Chmod(file, want); err != nil {
				return "", false, oops.Wrapf(err, "chmod %s", file)
			}
		}
		fmt.Fprintf(&sb, "chmod %04o -> %04o %s\n", mode, want, filepath.ToSlash(file))
		did = true
	}
	// The mode lint reads for a tracked file is the index's, so stage the bit.
	if !dry {
		staged, serr := gitutil.StageExecutable(file)
		if serr != nil {
			return "", false, oops.Wrapf(serr, "stage %s", file)
		}
		if staged && !did {
			fmt.Fprintf(&sb, "git update-index --chmod=+x %s\n", filepath.ToSlash(file))
			did = true
		}
	}
	return sb.String(), did, nil
}

// unifiedDiff renders a diff of two equally long line slices (a fix that
// rewrites lines in place) with three lines of context.
func unifiedDiff(name string, oldLines, newLines []string) string {
	rows := make([]diffRow, len(oldLines))
	for i := range oldLines {
		rows[i] = diffRow{old: oldLines[i], new: newLines[i], hasOld: true, hasNew: true}
	}
	return unifiedRowDiff(name, rows)
}

// unifiedRowDiff renders rows as a unified diff with three lines of context. A
// row with only a new side is an inserted line.
func unifiedRowDiff(name string, rows []diffRow) string {
	const context = 3
	var changed []int
	for i, r := range rows {
		if r.eolRow {
			continue
		}
		if !r.hasOld || !r.hasNew || r.old != r.new || r.noNL {
			changed = append(changed, i)
		}
	}
	if len(changed) == 0 {
		return ""
	}
	// oldBefore[i] and newBefore[i] count the lines of each side before row i.
	oldBefore, newBefore := make([]int, len(rows)+1), make([]int, len(rows)+1)
	for i, r := range rows {
		oldBefore[i+1], newBefore[i+1] = oldBefore[i], newBefore[i]
		if r.hasOld {
			oldBefore[i+1]++
		}
		if r.hasNew {
			newBefore[i+1]++
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- a/%s\n+++ b/%s\n", filepath.ToSlash(name), filepath.ToSlash(name))
	for i := 0; i < len(changed); {
		start := max(changed[i]-context, 0)
		end := min(changed[i]+context, len(rows)-1)
		j := i + 1
		for j < len(changed) && changed[j]-context <= end+1 {
			end = min(changed[j]+context, len(rows)-1)
			j++
		}
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", oldBefore[start]+1, oldBefore[end+1]-oldBefore[start], newBefore[start]+1, newBefore[end+1]-newBefore[start])
		for l := start; l <= end; l++ {
			writeDiffRow(&sb, rows[l])
		}
		i = j
	}
	return sb.String()
}

// writeDiffRow renders one row: context, or a removed and an added line.
func writeDiffRow(sb *strings.Builder, r diffRow) {
	switch {
	case r.eolRow:
	case r.hasOld && r.hasNew && r.old == r.new && !r.noNL:
		fmt.Fprintf(sb, " %s\n", r.old)
	default:
		if r.hasOld {
			fmt.Fprintf(sb, "-%s\n", r.old)
			if r.noNL {
				sb.WriteString("\\ No newline at end of file\n")
			}
		}
		if r.hasNew {
			fmt.Fprintf(sb, "+%s\n", r.new)
		}
	}
}

// FixedFingerprints returns the fingerprints of the applied fixes.
func (r FixResult) FixedFingerprints() map[string]bool {
	out := map[string]bool{}
	for _, a := range r.Applied {
		out[a.Fingerprint] = true
	}
	return out
}

// DropFixed removes from rep the findings whose fix was applied. A dry run
// changes nothing, so nothing is dropped.
func (r FixResult) DropFixed(rep *Report, dry bool) {
	if dry {
		return
	}
	fixed := r.FixedFingerprints()
	kept := rep.Findings[:0:0]
	for i := range rep.Findings {
		if !fixed[rep.Findings[i].Fingerprint()] {
			kept = append(kept, rep.Findings[i])
		}
	}
	rep.Findings = kept
}

var fmKeyLineRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^(\s*)(["']?)([^:"'\s]+)(["']?)(\s*:.*)$`) })

// renameKeyLine returns line with its frontmatter key replaced, or false when
// the line does not start with that key.
func renameKeyLine(line, from, to string) (string, bool) {
	m := fmKeyLineRe().FindStringSubmatch(line)
	if len(m) == 0 || m[3] != from {
		return "", false
	}
	return m[1] + m[2] + to + m[4] + m[5], true
}

var fmNameLineRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^(\s*name\s*:\s*)(["']?)([^"'#]*?)(["']?)(\s*(?:#.*)?)$`)
})

// renameNameLine returns a frontmatter `name:` line with the value replaced.
func renameNameLine(line, to string) (string, bool) {
	m := fmNameLineRe().FindStringSubmatch(line)
	if len(m) == 0 || m[2] != m[4] {
		return "", false
	}
	return m[1] + m[2] + to + m[4] + m[5], true
}

var nonNameRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`[^a-z0-9]+`) })

// normalizeSkillName converts a name to lowercase letters, digits and single
// hyphens, at most 64 characters; "" when nothing usable remains.
func normalizeSkillName(name string) string {
	n := strings.Trim(nonNameRe().ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(n) > maxSkillNameLen {
		n = strings.Trim(n[:maxSkillNameLen], "-")
	}
	return n
}

// chmodFix is the safe fix for a missing executable bit.
func chmodFix(abs string) *Fix {
	return &Fix{Description: "make the file executable (chmod +x)", Confidence: FixSafe, Chmods: []Chmod{{File: abs}}}
}

// renameSkillFix is the unsafe fix for AR804: rewrite the frontmatter name. It
// is unsafe because the name is how the skill is invoked and referenced.
func (r *runner) renameSkillFix(it *item, d doc, line int, to, from string) *Fix {
	if to == "" || to == from || !skillNameRe().MatchString(to) || line < 1 || line > len(d.lines) {
		return nil
	}
	newLine, ok := renameNameLine(d.lines[line-1], to)
	if !ok || !strings.Contains(d.lines[line-1], from) {
		return nil
	}
	return &Fix{
		Description: fmt.Sprintf("rename skill %q to %q", from, to),
		Confidence:  FixUnsafe,
		Edits:       []Edit{{File: it.abs, Line: line, Old: d.lines[line-1], New: newLine}},
	}
}
