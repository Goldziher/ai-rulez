package repoindex

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiscover(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		opts  Options
		want  []Unit
	}{
		{
			name:  "nested conventions are recognized by path alone",
			files: []string{"svc/AGENTS.md", ".claude/rules/go.md", "svc/.cursor/rules/db.mdc", "README.md"},
			want: []Unit{
				{Kind: KindRule, Source: "claude", Scope: ".", File: ".claude/rules/go.md", Path: ".claude/rules/go.md", Rel: "go"},
				{Kind: KindRule, Source: "cursor", Scope: "svc", File: "svc/.cursor/rules/db.mdc", Path: "svc/.cursor/rules/db.mdc", Rel: "db"},
				{Kind: KindInstruction, Source: "agents", Scope: "svc", File: "svc/AGENTS.md", Path: "svc/AGENTS.md"},
			},
		},
		{
			name:  "a skill is its directory",
			files: []string{".claude/skills/review/SKILL.md", ".claude/skills/review/examples/SKILL.md"},
			want:  []Unit{{Kind: KindSkill, Source: "claude", Scope: ".", File: ".claude/skills/review/SKILL.md", Path: ".claude/skills/review"}},
		},
		{
			name:  "the item cap does not apply",
			files: []string{"AGENTS.md", "a/AGENTS.md", "b/AGENTS.md"},
			opts:  Options{MaxItems: 1},
			want: []Unit{
				{Kind: KindInstruction, Source: "agents", Scope: ".", File: "AGENTS.md", Path: "AGENTS.md"},
				{Kind: KindInstruction, Source: "agents", Scope: "a", File: "a/AGENTS.md", Path: "a/AGENTS.md"},
				{Kind: KindInstruction, Source: "agents", Scope: "b", File: "b/AGENTS.md", Path: "b/AGENTS.md"},
			},
		},
		{
			name:  "exclude globs apply",
			files: []string{"AGENTS.md", "vendor/AGENTS.md"},
			opts:  Options{Exclude: []string{"vendor/"}},
			want:  []Unit{{Kind: KindInstruction, Source: "agents", Scope: ".", File: "AGENTS.md", Path: "AGENTS.md"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Discover(tt.files, tt.opts)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
