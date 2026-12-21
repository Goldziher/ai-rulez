package config

import (
	"github.com/Goldziher/ai-rulez/v5/internal/llm"
	"github.com/Goldziher/ai-rulez/v5/internal/skillsearch"
	toml "github.com/pelletier/go-toml/v2"
	"github.com/samber/oops"
)

// tomlHeader is prepended to every marshaled config document. TOML parsing does
// not preserve comments, so a hand-written config.toml loses its comments when a
// CRUD mutation rewrites it; at minimum the file keeps a pointer back to the docs.
const tomlHeader = "# AI-Rulez Configuration\n" +
	"# Documentation: https://github.com/Goldziher/ai-rulez\n\n"

// tomlPresetDoc is the on-disk shape of a custom preset inside a TOML config.
// Built-in presets are emitted as bare strings; custom/provider presets as
// inline tables. TOML 1.0 permits mixing both element types in one array.
type tomlPresetDoc struct {
	Name     string     `toml:"name,omitempty"`
	Type     PresetType `toml:"type,omitempty"`
	Path     string     `toml:"path,omitempty"`
	Template string     `toml:"template,omitempty"`
	Provider string     `toml:"provider,omitempty"`
}

// tomlOutput is the serializable projection of Config for the TOML format. It
// exists because Config carries runtime-only fields (BaseDir, Content, ...) and
// because Presets must be flattened into strings/inline-tables rather than the
// struct's custom (YAML/JSON-only) marshalers.
type tomlOutput struct {
	Schema                string                       `toml:"schema,omitempty"`
	Source                string                       `toml:"source,omitempty"`
	AgentsMDSplit         bool                         `toml:"agents_md_split,omitempty"`
	Version               string                       `toml:"version"`
	Name                  string                       `toml:"name"`
	Description           string                       `toml:"description,omitempty"`
	Gitignore             *bool                        `toml:"gitignore,omitempty"`
	GitignoreExclude      []string                     `toml:"gitignore_exclude,omitempty"`
	SkipOutputs           []string                     `toml:"skip_outputs,omitempty"`
	Compact               *bool                        `toml:"compact,omitempty"`
	AgentsMD              *bool                        `toml:"agents_md,omitempty"`
	BundleExclude         []string                     `toml:"bundle_exclude,omitempty"`
	CodexSkillsDir        string                       `toml:"codex_skills_dir,omitempty"`
	Default               string                       `toml:"default,omitempty"`
	Presets               []any                        `toml:"presets,omitempty"`
	Header                *HeaderConfig                `toml:"header,omitempty"`
	RecursiveExclude      []string                     `toml:"recursive_exclude,omitempty"`
	DefaultLayers         []string                     `toml:"default_layers,omitempty"`
	Profiles              map[string][]string          `toml:"profiles,omitempty"`
	Builtins              interface{}                  `toml:"builtins,omitempty"`
	Includes              []IncludeConfig              `toml:"includes,omitempty"`
	InstalledSkills       []InstalledSkillConfig       `toml:"installed_skills,omitempty"`       //nolint:tagliatelle
	InstalledMarketplaces []InstalledMarketplaceConfig `toml:"installed_marketplaces,omitempty"` //nolint:tagliatelle
	InstalledPlugins      []InstalledPluginConfig      `toml:"installed_plugins,omitempty"`      //nolint:tagliatelle
	EnabledPlugins        []EnabledPlugin              `toml:"enabled_plugins,omitempty"`        //nolint:tagliatelle
	Defaults              *DefaultsConfig              `toml:"defaults,omitempty"`
	Rules                 *RulesConfig                 `toml:"rules,omitempty"`
	Lint                  *LintConfig                  `toml:"lint,omitempty"`
	OKF                   *OKFConfig                   `toml:"okf,omitempty"`
	LLMsTxt               *LLMsTxtConfig               `toml:"llms_txt,omitempty"`
	Verifiers             []VerifierConfig             `toml:"verifiers,omitempty"`
	VerifiersSet          *VerifiersSettings           `toml:"verifiers_settings,omitempty"`
	Usage                 *UsageConfig                 `toml:"usage,omitempty"`
	Skills                *SkillsConfig                `toml:"skills,omitempty"`
	DomainSettings        DomainConfigs                `toml:"domains,omitempty"`
	Delivery              *DeliveryConfig              `toml:"delivery,omitempty"`
	SkillSources          []SkillSourceConfig          `toml:"skill_sources,omitempty"`
	Roles                 []RoleConfig                 `toml:"roles,omitempty"`
	RoleManifest          *RoleManifestConfig          `toml:"role_manifest,omitempty"`
	Lock                  *LockConfig                  `toml:"lock,omitempty"`
	Governance            *GovernanceConfig            `toml:"governance,omitempty"`
	Catalog               *CatalogConfig               `toml:"catalog,omitempty"`
	Signing               *SigningConfig               `toml:"signing,omitempty"`
	Publish               *PublishConfig               `toml:"publish,omitempty"`
	ARD                   *ARDConfig                   `toml:"ard,omitempty"`
	LLM                   *llm.Config                  `toml:"llm,omitempty"`
	Telemetry             *TelemetryConfig             `toml:"telemetry,omitempty"`
	Review                *ReviewConfig                `toml:"review,omitempty"`
	Judge                 *JudgeConfig                 `toml:"judge,omitempty"`
	Improve               *ImproveConfig               `toml:"improve,omitempty"`
	Exposure              *ExposureConfig              `toml:"exposure,omitempty"`
	Search                *skillsearch.Config          `toml:"search,omitempty"`
	Scopes                []ScopeConfig                `toml:"scopes,omitempty"`
	Plugins               []PluginConfig               `toml:"plugins,omitempty"`
	Marketplaces          []MarketplaceConfig          `toml:"marketplaces,omitempty"`
	MCPServers            []MCPServer                  `toml:"mcp_servers,omitempty"`
	MCP                   *MCPConfig                   `toml:"mcp,omitempty"`
	Plugin                *PluginAuthoring             `toml:"plugin,omitempty"`
	Marketplace           *MarketplaceAuthoring        `toml:"marketplace,omitempty"`
	PluginsAuthoring      []MarketplacePlugin          `toml:"plugins_authoring,omitempty"`
	MarketplacesAuthoring []MarketplaceDefinition      `toml:"marketplaces_authoring,omitempty"`
	Placement             *PlacementConfig             `toml:"placement,omitempty"`
	Worktree              *WorktreeConfig              `toml:"worktree,omitempty"`
	Claude                *ClaudeConfig                `toml:"claude,omitempty"`
	Codex                 *CodexConfig                 `toml:"codex,omitempty"`
	Hooks                 []HookGroup                  `toml:"hooks,omitempty"`
	Guard                 *GuardConfig                 `toml:"guard,omitempty"`
	SessionStart          *SessionStartConfig          `toml:"session_start,omitempty"`
	Permissions           *Permissions                 `toml:"permissions,omitempty"`
}

// MarshalTOML serializes a Config to a TOML document with a leading docs header.
// SaveConfig and the importer write config.toml through it.
func MarshalTOML(cfg *Config) ([]byte, error) {
	if cfg == nil {
		return nil, oops.Hint("Provide a valid Config struct").Errorf("config is nil")
	}

	if cfg.LocalOverlay != nil || len(cfg.ActiveLayers) > 0 {
		return nil, errMergedConfigWrite()
	}

	data, err := toml.Marshal(toTOMLOutput(cfg))
	if err != nil {
		return nil, oops.Wrapf(err, "marshal config to TOML")
	}
	return append([]byte(tomlHeader), data...), nil
}

func toTOMLOutput(cfg *Config) tomlOutput {
	presets := make([]any, 0, len(cfg.Presets))
	for i := range cfg.Presets {
		p := &cfg.Presets[i]
		if p.IsBuiltIn() {
			presets = append(presets, p.BuiltIn)
			continue
		}
		presets = append(presets, tomlPresetDoc{
			Name:     p.Name,
			Type:     p.Type,
			Path:     p.Path,
			Template: p.Template,
			Provider: p.Provider,
		})
	}

	var builtinsVal interface{}
	if cfg.Builtins != nil {
		if cfg.Builtins.All != nil {
			builtinsVal = *cfg.Builtins.All
		} else if len(cfg.Builtins.Names) > 0 {
			builtinsVal = cfg.Builtins.Names
		}
	}

	// The as-written servers (author order) followed by programmatically added ones, sorted.
	mcpServers := cfg.EffectiveMCPServers()

	return tomlOutput{
		Schema:                cfg.Schema,
		Source:                cfg.Source,
		AgentsMDSplit:         cfg.AgentsMDSplit,
		Version:               cfg.Version,
		Name:                  cfg.Name,
		Description:           cfg.Description,
		Gitignore:             cfg.Gitignore,
		GitignoreExclude:      cfg.GitignoreExclude,
		SkipOutputs:           cfg.SkipOutputs,
		Compact:               cfg.Compact,
		AgentsMD:              agentsMDForWrite(cfg),
		BundleExclude:         cfg.BundleExclude,
		CodexSkillsDir:        cfg.CodexSkillsDir,
		Default:               cfg.Default,
		Presets:               presets,
		Header:                cfg.Header,
		RecursiveExclude:      cfg.RecursiveExclude,
		DefaultLayers:         cfg.DefaultLayers,
		Profiles:              cfg.Profiles,
		Builtins:              builtinsVal,
		Includes:              cfg.Includes,
		InstalledSkills:       cfg.InstalledSkills,
		InstalledMarketplaces: cfg.InstalledMarketplaces,
		InstalledPlugins:      cfg.InstalledPlugins,
		EnabledPlugins:        cfg.EnabledPlugins,
		Defaults:              cfg.Defaults,
		Rules:                 cfg.Rules,
		Lint:                  cfg.Lint,
		OKF:                   cfg.OKF,
		LLMsTxt:               cfg.LLMsTxt,
		Verifiers:             cfg.Verifiers,
		VerifiersSet:          cfg.VerifiersSettings,
		Usage:                 cfg.Usage,
		Skills:                cfg.Skills,
		DomainSettings:        cfg.DomainSettings,
		Delivery:              cfg.Delivery,
		SkillSources:          cfg.SkillSources,
		Roles:                 cfg.Roles,
		RoleManifest:          cfg.RoleManifest,
		Lock:                  cfg.Lock,
		Governance:            cfg.Governance,
		Catalog:               cfg.Catalog,
		Signing:               cfg.Signing,
		Publish:               cfg.Publish,
		ARD:                   cfg.ARD,
		LLM:                   cfg.LLM,
		Telemetry:             cfg.Telemetry,
		Review:                cfg.Review,
		Judge:                 cfg.Judge,
		Improve:               cfg.Improve,
		Exposure:              cfg.Exposure,
		Search:                cfg.Search,
		Scopes:                cfg.Scopes,
		Plugins:               cfg.Plugins,
		Marketplaces:          cfg.Marketplaces,
		MCPServers:            mcpServers,
		MCP:                   cfg.MCP,
		Plugin:                cfg.Plugin,
		Marketplace:           cfg.Marketplace,
		PluginsAuthoring:      cfg.PluginsAuthoring,
		MarketplacesAuthoring: cfg.MarketplacesAuthoring,
		Placement:             cfg.Placement,
		Worktree:              cfg.Worktree,
		Claude:                cfg.Claude,
		Codex:                 cfg.Codex,
		Hooks:                 cfg.UserHooks(),
		Guard:                 cfg.Guard,
		SessionStart:          cfg.SessionStart,
		Permissions:           cfg.Permissions,
	}
}

// agentsMDForWrite returns the agents_md value to write: only an explicit
// false, because an absent key means true.
func agentsMDForWrite(cfg *Config) *bool {
	if cfg.AgentsMD {
		return nil
	}
	off := false
	return &off
}
