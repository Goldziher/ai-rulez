package safetext_test

import (
	"testing"

	"github.com/Goldziher/ai-rulez/v5/internal/safetext"
)

func TestVisible(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, in, want string }{
		{"plain text is unchanged", "docs/a b.md", "docs/a b.md"},
		{"unicode letters are kept", "é世", "é世"},
		{"a backslash is kept", `a\b`, `a\b`},
		{"newline, return and tab", "a\nb\rc\td", `a\nb\rc\td`},
		{"an escape sequence", "\x1b[31m", `\u001B[31m`},
		{"a bidirectional override", "a\u202eb", `a\u202Eb`},
		{"a non-breaking space", "a\u00a0b", `a\u00A0b`},
		{"a line separator", "a\u2028b", `a\u2028b`},
		{"a character beyond the basic plane", "a\U000E0001b", `a\U000E0001b`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := safetext.Visible(tc.in); got != tc.want {
				t.Fatalf("Visible(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
