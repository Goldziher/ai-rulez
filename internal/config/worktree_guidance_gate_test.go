package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWorktreeGuidanceToolGate(t *testing.T) {
	on := true
	off := false
	tests := []struct {
		name       string
		mcp        *MCPConfig
		preset     bool
		namesTools bool
	}{
		{"default server exposes it", nil, true, true},
		{"no mcp preset, CLI wording", nil, false, false},
		{"read-only server does not", &MCPConfig{ReadOnly: &on}, true, false},
		{"allowlist without the tool does not", &MCPConfig{Tools: []string{"read_rule"}}, true, false},
		{"allowlist with the tool does", &MCPConfig{Tools: []string{"read_rule", "worktree_setup"}}, true, true},
		{"explicitly writable", &MCPConfig{ReadOnly: &off}, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{Version: "5.0", Name: "t", MCP: tt.mcp}
			if tt.preset {
				cfg.Presets = []Preset{{BuiltIn: "claude"}}
			}
			text, show := cfg.WorktreeGuidance()
			assert.True(t, show, "the guidance itself always renders; the gate decides the wording")
			assert.Equal(t, tt.namesTools, strings.Contains(text, "worktree_setup"))
		})
	}
}

func TestWorktreeGuidanceSetting(t *testing.T) {
	on, off := true, false
	tests := []struct {
		name     string
		worktree *WorktreeConfig
		show     bool
	}{
		{"no table keeps it", nil, true},
		{"empty table keeps it", &WorktreeConfig{}, true},
		{"guidance true keeps it", &WorktreeConfig{Guidance: &on}, true},
		{"guidance false turns it off", &WorktreeConfig{Guidance: &off}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{Version: "5.0", Name: "t", Presets: []Preset{{BuiltIn: "claude"}}, Worktree: tt.worktree}
			_, shown := cfg.WorktreeGuidance()
			assert.Equal(t, tt.show, shown, "root guidance")
			_, shown = cfg.WorktreeGuidanceFor("claude")
			assert.Equal(t, tt.show, shown, "dedicated root file")
			_, shown = cfg.WorktreeGuidanceFor("")
			assert.Equal(t, tt.show, shown, "shared root file")
			_, shown = cfg.WorktreeBriefing()
			assert.Equal(t, tt.show, shown, "session-start briefing")
		})
	}
}
