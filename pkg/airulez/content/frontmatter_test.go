package content_test

import (
	"reflect"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

func TestScanKeepsFrontmatterParseStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		text       string
		status     content.ParseStatus
		fields     map[string]any
		body       string
		problem    bool
		activation content.Activation
	}{
		{"absent", "just text\n", content.ParseAbsent, nil, "just text\n", false, content.ActivationAlways},
		{"ok", "---\ndescription: d\n---\nbody\n", content.ParseOK, map[string]any{"description": "d"}, "body\n", false, content.ActivationAlways},
		{"empty block", "---\n---\nbody\n", content.ParseOK, map[string]any{}, "body\n", false, content.ActivationAlways},
		{"byte order mark and CRLF", "\xef\xbb\xbf---\r\ndescription: d\r\n---\r\nbody\r\n", content.ParseOK, map[string]any{"description": "d"}, "body\r\n", false, content.ActivationAlways},
		{"unclosed", "---\npaths: a/**\nbody\n", content.ParseUnclosed, nil, "---\npaths: a/**\nbody\n", true, content.ActivationManual},
		{"invalid YAML names a scope key", "---\npaths: [a\n---\nbody\n", content.ParseInvalid, nil, "body\n", true, content.ActivationManual},
		{"invalid YAML without a scope key", "---\ntitle: [a\n---\nbody\n", content.ParseInvalid, nil, "body\n", true, content.ActivationAlways},
		{"not a mapping", "---\n- a\n- b\n---\nbody\n", content.ParseInvalid, nil, "body\n", true, content.ActivationAlways},
		{"unquoted glob is read leniently", "---\nglobs: **/*.go\n---\nbody\n", content.ParseLenient, map[string]any{"globs": "**/*.go"}, "body\n", true, content.ActivationGlob},
		{"scope of the wrong type", "---\npaths: 5\n---\nbody\n", content.ParseOK, map[string]any{"paths": 5}, "body\n", false, content.ActivationManual},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := scanFiles(t, map[string]string{".claude/rules/r.md": tt.text}, content.Options{})
			it := itemAt(t, res, ".claude/rules/r.md")
			if it.Frontmatter.Status != tt.status {
				t.Errorf("status = %q, want %q (error %q)", it.Frontmatter.Status, tt.status, it.Frontmatter.Error)
			}
			if !reflect.DeepEqual(it.Frontmatter.Fields, tt.fields) {
				t.Errorf("fields = %#v, want %#v", it.Frontmatter.Fields, tt.fields)
			}
			if it.Body != tt.body {
				t.Errorf("body = %q, want %q", it.Body, tt.body)
			}
			if got := hasProblem(it, content.ProblemFrontmatter); got != tt.problem {
				t.Errorf("frontmatter problem = %t, want %t: %v", got, tt.problem, it.Problems)
			}
			if tt.status != content.ParseAbsent && tt.status != content.ParseOK && it.Frontmatter.Error == "" {
				t.Error("a failed parse keeps no error")
			}
			if it.Load.Activation != tt.activation {
				t.Errorf("activation = %q, want %q", it.Load.Activation, tt.activation)
			}
		})
	}
}

func hasProblem(it content.Item, code content.ProblemCode) bool {
	for _, p := range it.Problems {
		if p.Code == code {
			return true
		}
	}
	return false
}
