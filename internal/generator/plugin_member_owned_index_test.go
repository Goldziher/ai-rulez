package generator

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Goldziher/ai-rulez/v5/internal/config"
)

// A member that also generates standalone writes its own marketplace indexes.
// The root that lists it as a member must treat those files as the member's own:
// neither obsolete nor stale, while both verifications pass.
func TestVerifyPlugin_MemberOwnedMarketplaceIndexes(t *testing.T) {
	// Arrange
	root := t.TempDir()
	member := filepath.Join(root, "plugin")
	writeDomainsFile(t, filepath.Join(root, ".ai-rulez", "config.toml"), `version = "5.0"
name = "producer"
gitignore = false
[marketplace]
name = "catalog"
members = ["plugin"]
[marketplace.owner]
name = "Owner"
`)
	writeDomainsFile(t, filepath.Join(member, ".ai-rulez", "config.toml"), `version = "5.0"
name = "child"
gitignore = false
[plugin]
name = "child"
version = "1.0.0"
runtimes = ["claude", "cursor", "copilot"]
[plugin.cursor]
marketplace = true
`)
	writeDomainsFile(t, filepath.Join(member, ".ai-rulez", "skills", "shared", "SKILL.md"),
		"---\nname: shared\ndescription: shared\n---\nBody.\n")
	load := func(dir string) *Generator {
		cfg, err := config.LoadConfig(context.Background(), dir, config.WithoutLocal())
		require.NoError(t, err)
		return NewGenerator(cfg)
	}
	indexes := []string{
		filepath.Join(member, ".claude-plugin", "marketplace.json"),
		filepath.Join(member, ".cursor-plugin", "marketplace.json"),
		filepath.Join(member, ".github", "plugin", "marketplace.json"),
	}

	// Act: the root generates, so it writes no member index.
	require.NoError(t, load(root).GeneratePlugin(""))
	for _, index := range indexes {
		assert.NoFileExists(t, index)
	}
	require.NoError(t, load(root).VerifyPlugin(""))

	// Act: the member generates standalone, which writes its indexes.
	require.NoError(t, load(member).GeneratePlugin(""))
	for _, index := range indexes {
		assert.FileExists(t, index)
	}

	// Assert
	require.NoError(t, load(root).VerifyPlugin(""), "the root verifies with the member's own indexes present")
	require.NoError(t, load(member).VerifyPlugin(""), "the member verifies its own indexes")

	// Act: the member is generated as a member bundle, as a root that lists it does.
	_, err := load(member).GenerateMemberFiles("")
	require.NoError(t, err)

	// Assert: the member bundle's sidecar still records its indexes.
	require.NoError(t, load(root).VerifyPlugin(""), "the member bundle keeps the root's expected sidecar")

	// Act: the root generates again.
	require.NoError(t, load(root).GeneratePlugin(""))

	// Assert: the member's indexes survive and both verifications still pass.
	for _, index := range indexes {
		assert.FileExists(t, index)
	}
	require.NoError(t, load(root).VerifyPlugin(""))
	require.NoError(t, load(member).VerifyPlugin(""))
}
