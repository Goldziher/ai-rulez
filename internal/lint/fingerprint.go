package lint

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Fingerprints identify a finding across edits that move it: they are derived
// from the rule code, the repository-relative path and the normalized text of
// the line the finding points at, never from the line number. Baselines and
// SARIF partialFingerprints use them.

const fingerprintVersion = "ar1"

// normalizeText trims a line and collapses runs of whitespace, so re-indenting
// or re-wrapping trailing spaces does not change a fingerprint.
func normalizeText(line string) string {
	return strings.Join(strings.Fields(line), " ")
}

// fingerprintOf hashes one finding's identity. occurrence separates findings
// that share the same code, path and text (the second broken link on identical
// lines).
func fingerprintOf(code, path, text string, occurrence int) string {
	h := sha256.New()
	for _, part := range []string{fingerprintVersion, code, path, normalizeText(text)} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	h.Write([]byte(strconv.Itoa(occurrence)))
	return fingerprintVersion + ":" + hex.EncodeToString(h.Sum(nil))[:24]
}

// metricBucket groups a measurement into steps of 25% growth (1, 2, 3, 4, 5,
// 7, 9, 11, ...), so a size finding keeps its fingerprint while the file
// wobbles by a few lines and gets a new one once it has clearly grown.
func metricBucket(n int) int {
	bucket := 0
	for v := 1.0; v*1.25 <= float64(n); v *= 1.25 {
		bucket++
	}
	return bucket
}

// assignIdentity fills Path and Fingerprint on findings sorted by file, line
// and code. abs resolves a display path to a file on disk.
func assignIdentity(findings []Finding, tree *Tree, cwd string) {
	assignIdentityReading(findings, tree, cwd, readLines)
}

// readLines is the text of the file abs split into lines, nil when it cannot be read.
func readLines(abs string) []string {
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil
	}
	return splitLines(string(data))
}

// splitLines splits text at line feeds, with a carriage return dropped.
func splitLines(text string) []string {
	return strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
}

// assignIdentityReading is assignIdentity with the lines of each file supplied
// by read, so a document that exists only in memory gets the same identity as
// one on disk.
func assignIdentityReading(findings []Finding, tree *Tree, cwd string, read func(abs string) []string) {
	lines := map[string][]string{}
	seen := map[string]int{}
	for i := range findings {
		f := &findings[i]
		if f.File == "" {
			// A finding about the project as a whole (a scanner result without a
			// location) has no path: it must not pick up the working directory.
			assignFilelessIdentity(f, seen)
			continue
		}
		abs := f.File
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, filepath.FromSlash(abs))
		}
		path := filepath.ToSlash(f.File)
		if tree != nil {
			if rel := tree.Rel(abs); rel != "" {
				path = rel
			}
		}
		if label, ok := includeCacheLabel(path); ok {
			path = label // the cache sits under the home directory, which differs per machine
		}
		f.meta().Path = path
		annotateAnalyzer(f)
		ls, ok := lines[abs]
		if !ok {
			ls = read(abs)
			lines[abs] = ls
		}
		text := f.Message // unreadable file (a synthetic location): the message is the identity
		if f.Line >= 1 && f.Line <= len(ls) {
			text = ls[f.Line-1]
			m := f.meta()
			m.Col, m.EndCol = lineSpan(text)
		}
		assignEditPaths(f, tree)
		if f.Meta.Metric > 0 {
			// The flagged line is a generic anchor (the frontmatter opener);
			// the size bucket is what distinguishes one measurement from another.
			text += "\x00size-bucket:" + strconv.Itoa(metricBucket(f.Meta.Metric))
		}
		key := f.Code + "\x00" + path + "\x00" + normalizeText(text)
		if f.meta().Fingerprint == "" { // an external scanner's finding arrives with its own
			f.meta().Fingerprint = fingerprintOf(f.Code, path, text, seen[key])
		}
		seen[key]++
	}
}

// assignFilelessIdentity gives a finding without a file an empty Path and an
// identity of its code and message alone, the same from every directory.
func assignFilelessIdentity(f *Finding, seen map[string]int) {
	f.meta().Path = ""
	annotateAnalyzer(f)
	text := f.Message
	if f.Meta.Metric > 0 {
		text += "\x00size-bucket:" + strconv.Itoa(metricBucket(f.Meta.Metric))
	}
	key := f.Code + "\x00\x00" + normalizeText(text)
	if f.Meta.Fingerprint == "" {
		f.Meta.Fingerprint = fingerprintOf(f.Code, "", text, seen[key])
	}
	seen[key]++
}

// lineSpan returns the 1-based columns, in Unicode code points, of the part of
// text between its indentation and its trailing blanks: the start and the end
// (exclusive) of the span a finding about the line covers. A blank line has none.
func lineSpan(text string) (col, endCol int) {
	body := strings.TrimRightFunc(text, unicode.IsSpace)
	trimmed := strings.TrimLeftFunc(body, unicode.IsSpace)
	if trimmed == "" {
		return 0, 0
	}
	col = utf8.RuneCountInString(body[:len(body)-len(trimmed)]) + 1
	return col, utf8.RuneCountInString(body) + 1
}

// assignEditPaths records the repository-relative path of each edit of the fix.
func assignEditPaths(f *Finding, tree *Tree) {
	if f.Meta.Fix == nil || tree == nil {
		return
	}
	for i := range f.Meta.Fix.Edits {
		e := &f.Meta.Fix.Edits[i]
		e.Path = tree.Rel(e.File)
	}
}
