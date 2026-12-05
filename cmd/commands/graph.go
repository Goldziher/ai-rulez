package commands

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/samber/oops"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Goldziher/ai-rulez/v5/internal/gitutil"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/graph"
)

const (
	filesFromGit   = "git"
	filesFromStdin = "stdin"

	failOnNone = "none"
)

type graphFlags struct {
	root     string
	format   string
	path     string
	kinds    []string
	scope    string
	onlyDiag bool
	filesFr  string
	failOn   string
	color    bool
}

func newGraphCmd() *cobra.Command {
	var f graphFlags
	cmd := &cobra.Command{
		Use:   "graph",
		Short: "Show the scopes, items and relationships of the repository's agent content",
		Long: `Scan the repository for the rules, skills, instructions, agents, commands and checks it
carries, in every tool's layout, and show how they relate: which scope owns an item, what it
imports, which skills an agent names, which items shadow which, and the findings about them.

The command reads files and nothing else: it never runs a script, hook or command found in the
repository.

--format tree (the default) is plain text, --format json is the versioned graph, and mermaid and
dot are diagrams for documentation and review. The output is sorted, so two revisions can be
compared with a text diff.

--path narrows the graph to what loads for one file; with --format tree it adds the ordered load
list of that file, with the reason for each entry and the entries left out. --files-from supplies
the repository's file list so glob-scoped items are matched to the files they apply to and globs
that match none are reported: git lists the files git knows, stdin reads one path per line.

Exit codes: 0 on success, 2 when a finding at or above --fail-on exists, 1 when the command cannot run.`,
		Example: `  ai-rulez graph
  ai-rulez graph --format mermaid
  ai-rulez graph --format dot --kind rule,skill
  ai-rulez graph --only-diagnostics --fail-on warning
  ai-rulez graph --path services/api/main.go --files-from git`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return fail(runGraph(cmd, &f)) },
	}
	fl := cmd.Flags()
	addFormatFlag(fl, &f.format, string(graph.FormatTree), string(graph.FormatTree), formatNames(graph.Formats())...)
	addContentFlags(fl, &f.root, &f.color)
	fl.StringVar(&f.path, "path", "", "Only what loads for this file (root-relative)")
	fl.StringSliceVar(&f.kinds, "kind", nil, "Only items of these kinds: "+strings.Join(contentKindNames(), ", ")+" (repeatable or comma separated)")
	fl.StringVar(&f.scope, "scope", "", "Only this directory and everything below it (root-relative)")
	fl.BoolVar(&f.onlyDiag, "only-diagnostics", false, "Only the nodes a finding is about, with the scopes above them")
	fl.StringVar(&f.filesFr, "files-from", "", "Where the repository's file list comes from, to match globs to files: "+filesFromGit+" or "+filesFromStdin)
	fl.StringVar(&f.failOn, "fail-on", failOnNone, "Lowest finding severity that exits 2: error, warning, info or none")
	return cmd
}

// addContentFlags adds the flags the graph and resolve commands share.
func addContentFlags(fl *pflag.FlagSet, root *string, color *bool) {
	fl.StringVar(root, "root", "", "Repository root to scan (default: the working directory)")
	fl.BoolVar(color, "color", false, "Color the tree; NO_COLOR turns it off")
}

func formatNames(formats []graph.Format) []string {
	out := make([]string, len(formats))
	for i, f := range formats {
		out[i] = string(f)
	}
	return out
}

func contentKindNames() []string {
	return []string{
		string(content.KindInstruction), string(content.KindRule), string(content.KindSkill),
		string(content.KindAgent), string(content.KindCommand), string(content.KindCheck),
	}
}

// colorWanted reports whether --color applies: NO_COLOR, when set to anything,
// wins.
func colorWanted(flag bool) bool {
	return flag && os.Getenv("NO_COLOR") == ""
}

// scanContentRoot scans the directory root, "" meaning the working directory, and
// returns the scan with the absolute root.
func scanContentRoot(ctx context.Context, root string) (*content.Result, string, error) {
	abs, err := filepath.Abs(cmpOrDot(root))
	if err != nil {
		return nil, "", oops.Wrapf(err, "resolve the root %q", root)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return nil, "", oops.With("root", abs).Errorf("the root is not a directory")
	}
	ws, err := airulez.DirWorkspace(abs)
	if err != nil {
		return nil, "", oops.Wrapf(err, "open the root %q", abs)
	}
	res, err := content.Scan(ctx, ws, content.Options{})
	if err != nil {
		return nil, "", oops.Wrapf(err, "scan %q", abs)
	}
	return res, abs, nil
}

func cmpOrDot(s string) string {
	if s == "" {
		return "."
	}
	return s
}

func runGraph(cmd *cobra.Command, f *graphFlags) error {
	filter, err := graphFilter(f)
	if err != nil {
		return err
	}
	if err := checkFailOn(f.failOn); err != nil {
		return err
	}
	res, root, err := scanContentRoot(cmd.Context(), f.root)
	if err != nil {
		return err
	}
	files, err := repoFiles(cmd, f.filesFr, root)
	if err != nil {
		return err
	}
	g, err := graph.Build(res, graph.Options{Files: files})
	if err != nil {
		return err //nolint:wrapcheck // already contextual
	}
	shown, err := g.Filter(filter)
	if err != nil {
		return err //nolint:wrapcheck // already contextual
	}
	out := cmd.OutOrStdout()
	format := graph.Format(f.format)
	if err := shown.Render(out, format, graph.RenderOptions{Indent: true, Color: colorWanted(f.color)}); err != nil {
		return err //nolint:wrapcheck // already contextual
	}
	if f.path != "" && format == graph.FormatTree {
		if err := writeLoadList(out, res, []string{f.path}, "", colorWanted(f.color)); err != nil {
			return err
		}
	}
	if exceeds(shown.Diagnostics, f.failOn) {
		return exitStatus(exitFindings)
	}
	return nil
}

func graphFilter(f *graphFlags) (graph.Filter, error) {
	if err := checkFormat(f.format, formatNames(graph.Formats())); err != nil {
		return graph.Filter{}, err //nolint:wrapcheck // already contextual
	}
	kinds := make([]content.Kind, 0, len(f.kinds))
	for _, k := range f.kinds {
		if !slices.Contains(contentKindNames(), k) {
			return graph.Filter{}, oops.Errorf("unknown --kind %q (use %s)", k, strings.Join(contentKindNames(), ", "))
		}
		kinds = append(kinds, content.Kind(k))
	}
	if f.filesFr != "" && f.filesFr != filesFromGit && f.filesFr != filesFromStdin {
		return graph.Filter{}, oops.Errorf("unknown --files-from %q (use %s or %s)", f.filesFr, filesFromGit, filesFromStdin)
	}
	return graph.Filter{Kinds: kinds, Scope: f.scope, Path: f.path, OnlyDiagnostics: f.onlyDiag}, nil
}

func checkFailOn(v string) error {
	if v == failOnNone || v == string(graph.SeverityError) || v == string(graph.SeverityWarning) || v == string(graph.SeverityInfo) {
		return nil
	}
	return oops.Errorf("unknown --fail-on %q (use error, warning, info or none)", v)
}

// exceeds reports whether a diagnostic is at or above the severity failOn names.
func exceeds(diags []graph.Diagnostic, failOn string) bool {
	if failOn == failOnNone || failOn == "" {
		return false
	}
	rank := map[graph.Severity]int{graph.SeverityInfo: 1, graph.SeverityWarning: 2, graph.SeverityError: 3}
	limit := rank[graph.Severity(failOn)]
	return slices.ContainsFunc(diags, func(d graph.Diagnostic) bool { return rank[d.Severity] >= limit })
}

// repoFiles returns the file list --files-from names, nil when it is not given.
func repoFiles(cmd *cobra.Command, from, root string) ([]string, error) {
	switch from {
	case filesFromGit:
		files, ok, err := (gitutil.Git{}).ListFilesContext(cmd.Context(), root)
		if err != nil {
			return nil, oops.Wrapf(err, "--files-from git")
		}
		if !ok {
			return nil, oops.With("root", root).Errorf("--files-from git: the root is not in a git repository")
		}
		return files, nil
	case filesFromStdin:
		return readLines(cmd.InOrStdin())
	default:
		return nil, nil
	}
}

func readLines(r io.Reader) ([]string, error) {
	files := []string{}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			files = append(files, line)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, oops.Wrapf(err, "--files-from stdin")
	}
	return files, nil
}

// writeLoadList resolves paths against res and writes their load lists as a tree.
func writeLoadList(w io.Writer, res *content.Result, paths []string, agent string, color bool) error {
	ctxs, err := content.ResolveAll(res, paths, content.ResolveOptions{Agent: agent})
	if err != nil {
		return err //nolint:wrapcheck // already contextual
	}
	if _, err := io.WriteString(w, "\n"); err != nil {
		return oops.Wrapf(err, "write the load list")
	}
	return content.WriteContexts(w, ctxs, content.ContextTree, content.ContextRenderOptions{Color: color}) //nolint:wrapcheck // already contextual
}
