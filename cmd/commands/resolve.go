package commands

import (
	"path/filepath"
	"strings"

	"github.com/samber/oops"
	"github.com/spf13/cobra"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

type resolveFlags struct {
	root   string
	format string
	agent  string
	color  bool
}

func newResolveCmd() *cobra.Command {
	var f resolveFlags
	cmd := &cobra.Command{
		Use:   "resolve <path>...",
		Short: "Show every file that loads for a path, in order, and every one that does not",
		Long: `Print the effective context of one or more files: each file that loads for the path
(instructions of the directories above it, rules whose glob matches it, the files they import,
the skills they name), in load order with the reason for each, and each one that was considered
and left out with the reason: out of scope, overridden, excluded for the agent, manual,
or an import that does not resolve.

Paths are relative to the root; an absolute path must lie inside it. The command reads files and
nothing else: it never runs a script, hook or command found in the repository. --format tree is
plain text, --format json is an array with one context per path, in the order given.

Exit codes: 0 on success, 1 when the command cannot run (an unreadable root, a path outside it).`,
		Example: `  ai-rulez resolve services/api/handlers/user.go
  ai-rulez resolve main.go packages/web/app.tsx --format json
  ai-rulez resolve services/api/main.go --agent claude`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return fail(runResolve(cmd, &f, args)) },
	}
	fl := cmd.Flags()
	addFormatFlag(fl, &f.format, string(content.ContextTree), string(content.ContextTree), string(content.ContextTree), string(content.ContextJSON))
	addContentFlags(fl, &f.root, &f.color)
	fl.StringVar(&f.agent, "agent", "", "Resolve for this agent: items that exclude it are listed as excluded")
	return cmd
}

func runResolve(cmd *cobra.Command, f *resolveFlags, args []string) error {
	if err := checkFormat(f.format, []string{string(content.ContextTree), string(content.ContextJSON)}); err != nil {
		return err //nolint:wrapcheck // already contextual
	}
	res, root, err := scanContentRoot(cmd.Context(), f.root)
	if err != nil {
		return err
	}
	paths := make([]string, len(args))
	for i, a := range args {
		if paths[i], err = scanRelative(root, a); err != nil {
			return err
		}
	}
	ctxs, err := content.ResolveAll(res, paths, content.ResolveOptions{Agent: f.agent})
	if err != nil {
		return err //nolint:wrapcheck // already contextual
	}
	return content.WriteContexts(cmd.OutOrStdout(), ctxs, content.ContextFormat(f.format), //nolint:wrapcheck // already contextual
		content.ContextRenderOptions{Indent: true, Color: colorWanted(f.color)})
}

// scanRelative returns arg as a slash-separated path below root.
func scanRelative(root, arg string) (string, error) {
	p := arg
	if filepath.IsAbs(p) {
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", oops.With("path", arg).Errorf("the path is outside the root %s", root)
		}
		p = rel
	}
	return filepath.ToSlash(p), nil
}
