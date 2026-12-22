package plugin

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func brandedDoc(t *testing.T, logo, icon, path string) map[string]any {
	t.Helper()
	cfg := testConfig()
	cfg.Plugin.Runtimes = []string{"claude", "cursor"}
	cfg.Plugin.Logo = logo
	cfg.Plugin.Icon = icon
	m, err := BuildManifest(cfg, nil)
	require.NoError(t, err)
	outputs, err := Generate(m, cfg.BaseDir)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(outputByPath(t, outputs, path).RawContent, &doc))
	return doc
}

func TestBrandImages_ClaudeIconAndCursorLogo(t *testing.T) {
	cases := []struct {
		name       string
		logo, icon string
		claudeIcon any
		cursorLogo any
	}{
		{name: "logo wins over icon", logo: "assets/logo.png", icon: "assets/icon.svg", claudeIcon: "./assets/logo.png", cursorLogo: "assets/logo.png"},
		{name: "icon is the fallback", icon: "assets/icon.svg", claudeIcon: "./assets/icon.svg", cursorLogo: "assets/icon.svg"},
		{name: "a ./ prefix is not doubled or kept for Cursor", logo: "./assets/logo.png", claudeIcon: "./assets/logo.png", cursorLogo: "assets/logo.png"},
		{name: "none set emits neither key", claudeIcon: nil, cursorLogo: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claude := brandedDoc(t, tc.logo, tc.icon, ".claude-plugin/plugin.json")
			cursor := brandedDoc(t, tc.logo, tc.icon, ".cursor-plugin/plugin.json")
			assert.Equal(t, tc.claudeIcon, claude["icon"])
			assert.Equal(t, tc.cursorLogo, cursor["logo"])
			assert.Equal(t, "Basemind", claude["displayName"])
		})
	}
}

func TestBrandImages_MarketplaceEntryCarriesDisplayNameButNoIcon(t *testing.T) {
	cfg := testConfig()
	cfg.Plugin.Logo = "assets/logo.png"
	m, err := BuildManifest(cfg, nil)
	require.NoError(t, err)
	outputs, err := Generate(m, cfg.BaseDir)
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, json.Unmarshal(outputByPath(t, outputs, ".claude-plugin/marketplace.json").RawContent, &doc))
	entry := doc["plugins"].([]any)[0].(map[string]any)
	assert.Equal(t, "Basemind", entry["displayName"])
	assert.NotContains(t, entry, "icon", "Claude Code flags icon on a marketplace entry as an unknown field")
}
