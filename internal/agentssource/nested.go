package agentssource

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Goldziher/ai-rulez/v5/internal/config"
	"github.com/Goldziher/ai-rulez/v5/internal/gitutil"
	"github.com/Goldziher/ai-rulez/v5/internal/importer"
	"github.com/Goldziher/ai-rulez/v5/internal/runner"
)

// agentsWalker is the walk for nested AGENTS.md files, bounded to maxEntries entries.
func agentsWalker(maxEntries int) importer.NestedWalker {
	return importer.NestedWalker{MaxEntries: maxEntries, Names: []string{config.AgentsMDFilename}}
}

// findNested walks the project for AGENTS.md files in subdirectories (see
// importer.NestedWalker for the rules of the walk). The second result is false
// when the size bound cut the walk short.
func findNested(fsys fs.FS) (found []importer.NestedFile, complete bool) {
	return agentsWalker(importer.NestedMaxEntries).Find(fsys)
}

// NestedPaths lists the nested AGENTS.md files of the project at base (the ones
// the agents source reads as scoped context) as paths joined to base, in walk
// order. It is the same walk as Read's, without
// the git ignore filter: a watcher can watch a file git ignores at no cost.
func NestedPaths(base string) []string {
	found, _ := findNested(os.DirFS(base))
	out := make([]string, 0, len(found))
	for _, f := range found {
		out = append(out, filepath.Join(base, filepath.FromSlash(f.Dir), config.AgentsMDFilename))
	}
	return out
}

// readNested reads the nested AGENTS.md files as context scoped to their
// directory (`<dir>/**`, the scope the generator gives any glob-scoped context).
// Files git ignores, generated files, empty files and files that only point
// elsewhere are left out, as for the root. taken holds the names in use; it is updated.
func readNested(ctx context.Context, cfg *config.Config, fsys fs.FS, taken map[string]bool) []config.ContentFile {
	return readNestedWith(ctx, cfg, fsys, taken, agentsWalker(importer.NestedMaxEntries))
}

// readNestedWith is readNested with the walk to use.
func readNestedWith(ctx context.Context, cfg *config.Config, fsys fs.FS, taken map[string]bool, w importer.NestedWalker) []config.ContentFile {
	found, complete := w.Find(fsys)
	if !complete {
		cfg.Warn("stopped looking for nested AGENTS.md files: the project has more than a bounded number of entries",
			"source", config.SourceAgents)
	}
	if len(found) == 0 {
		return nil
	}
	names := importer.NestedNames(found)
	ignored := ignoredNested(ctx, cfg, fsys, found)
	var out []config.ContentFile
	for _, f := range found {
		file := f.Dir + "/" + config.AgentsMDFilename
		if ignored[file] {
			continue
		}
		sub, err := fs.Sub(fsys, f.Dir)
		if err != nil {
			continue
		}
		md := importer.ReadAgentsMD(sub, importer.Options{})
		for _, note := range md.Notes {
			cfg.Warn(file+" "+note.Reason, "source", config.SourceAgents)
		}
		for i := range md.Items {
			md.Items[i].Name = names[f]
			name := itemNames(md.Items[i:i+1], taken)[0]
			out = append(out, contextFile(cfg, name, &md.Items[i], file, f.Dir))
		}
	}
	return out
}

// ignoredNested asks git which of the nested files .gitignore (and the other
// ignore sources) excludes. Ignore rules are git's: outside a repository nothing
// is ignored, and a root .gitignore there is reported as not applied.
func ignoredNested(ctx context.Context, cfg *config.Config, fsys fs.FS, found []importer.NestedFile) map[string]bool {
	paths := make([]string, 0, len(found))
	for _, f := range found {
		paths = append(paths, f.Dir+"/"+config.AgentsMDFilename)
	}
	git := gitutil.New(runner.FromContext(ctx))
	if !git.IsRepoContext(ctx, cfg.BaseDir) {
		if _, err := fs.Stat(fsys, ".gitignore"); err == nil {
			cfg.Warn(".gitignore is not applied to nested AGENTS.md files: the project is not a git repository, so every one is read",
				"source", config.SourceAgents)
		}
		return nil
	}
	ignored, err := git.IgnoredAmongContext(ctx, cfg.BaseDir, paths)
	if err != nil {
		cfg.Warn("could not ask git which nested AGENTS.md files are ignored; reading all of them",
			"source", config.SourceAgents, "error", err.Error())
		return nil
	}
	return ignored
}
