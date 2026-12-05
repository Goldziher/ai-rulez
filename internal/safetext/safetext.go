// Package safetext makes text taken from a repository safe to print on one line
// of a terminal or in a generated document.
package safetext

import (
	"fmt"
	"strings"
	"unicode"
)

// Visible returns s with every control and format character, every space but the plain one, spelled out, so a
// name cannot start a new line, move the cursor, change the terminal's colors or
// reorder the text around it. A backslash stays as it is; \n, \r and \t stand for
// the three whitespace controls, and any other character is written \uXXXX or
// \UXXXXXXXX.
func Visible(s string) string {
	if !strings.ContainsFunc(s, hidden) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case !hidden(r):
			b.WriteRune(r)
		case r > 0xFFFF:
			fmt.Fprintf(&b, `\U%08X`, r)
		default:
			fmt.Fprintf(&b, `\u%04X`, r)
		}
	}
	return b.String()
}

func hidden(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) ||
		(unicode.Is(unicode.Zs, r) && r != ' ') || r == unicode.ReplacementChar
}
