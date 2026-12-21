package commands

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Goldziher/ai-rulez/v5/internal/config"
	"github.com/Goldziher/ai-rulez/v5/internal/lint"
	"github.com/Goldziher/ai-rulez/v5/internal/logger"
	"github.com/Goldziher/ai-rulez/v5/internal/walkutil"
)

// allGeneratedCopies is the renderings the duplicate rules recognize a generated
// copy by: the plugin bundles of cfg itself and of every nested root below it
// (#617). The files of a nested root's bundle sit in the tree cfg lints, but
// only the nested root's own configuration can render them.
func allGeneratedCopies(ctx context.Context, cfg *config.Config) []lint.GeneratedCopy {
	copies := generatedCopies(ctx, cfg)
	for _, nested := range nestedPluginRoots(ctx, cfg) {
		copies = append(copies, generatedCopies(ctx, nested)...)
	}
	return copies
}

// nestedPluginRoots loads each configuration root below cfg's directory that
// owns a [plugin] or [marketplace]. A root that fails to load is left out: its
// own validation reports why, and its copies are then judged as definitions.
func nestedPluginRoots(ctx context.Context, cfg *config.Config) []*config.Config {
	var out []*config.Config
	for _, dir := range nestedRootDirs(cfg.BaseDir) {
		nested, err := config.LoadConfig(ctx, dir,
			config.WithoutLocal(),
			config.WithResolvers(cfg.Resolve),
			config.WithHost(cfg.Host),
			config.WithRegistry(cfg.Registry),
			config.WithLockPolicy(cfg.LockPolicy),
		)
		if err != nil {
			logger.Debug("Skipped a nested root for the duplicate rules", "root", dir, "error", err.Error())
			continue
		}
		if nested.Plugin != nil || nested.Marketplace != nil {
			out = append(out, nested)
		}
	}
	return out
}

// nestedRootDirs lists the project directories below base that hold their own
// config directory (base itself is the root being validated). It prunes the
// directories no content lives in; roots nested at any depth are listed.
func nestedRootDirs(base string) []string {
	var dirs []string
	walk := func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || path == base {
			return nil //nolint:nilerr // an unreadable entry is skipped, never fatal
		}
		if d.Name() == defaultConfigDirName {
			if findConfigInDir(path) != "" {
				dirs = append(dirs, filepath.Dir(path))
			}
			return filepath.SkipDir
		}
		rel, relErr := filepath.Rel(base, path)
		if walkutil.ShouldSkipDir(d.Name()) || (relErr == nil && config.ExcludedFromRecursion(filepath.ToSlash(rel), recursiveExclude)) {
			return filepath.SkipDir
		}
		return nil
	}
	if info, err := os.Stat(base); err != nil || !info.IsDir() {
		return nil
	}
	if err := filepath.WalkDir(base, walk); err != nil {
		logger.Debug("Stopped looking for nested roots", "base", base, "error", err.Error())
	}
	return filterNestedRoots(base, dirs)
}

// filterNestedRoots drops the root the walk started in.
func filterNestedRoots(base string, dirs []string) []string {
	out := dirs[:0]
	for _, dir := range dirs {
		if filepath.Clean(dir) != filepath.Clean(base) {
			out = append(out, dir)
		}
	}
	return out
}
