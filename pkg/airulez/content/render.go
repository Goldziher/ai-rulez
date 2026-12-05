package content

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/samber/oops"

	"github.com/Goldziher/ai-rulez/v5/internal/safetext"
)

// ContextFormat is a way to write contexts.
//
// Experimental.
type ContextFormat string

// The formats WriteContexts writes.
const (
	// ContextJSON is the contexts as their structs marshal: one array, in the order
	// of the paths.
	ContextJSON ContextFormat = "json"
	// ContextTree is plain text: for each path the load list in order, each entry
	// with its reason, then the entries that were considered and left out.
	ContextTree ContextFormat = "tree"
)

// ContextRenderOptions configure WriteContexts.
//
// Experimental.
type ContextRenderOptions struct {
	// Indent writes JSON with two-space indentation.
	Indent bool
	// Color writes the tree with ANSI colors. It is off unless asked for; the
	// library never reads the environment, so a caller that honors NO_COLOR decides
	// before it sets this.
	Color bool
}

// WriteContexts writes the contexts of one or more paths in the format. The output
// depends only on the contexts. In the tree the load list keeps the load order,
// and the exclusions are sorted by reason, path and cause so two runs can be
// compared with a text diff; names from the repository cannot start a line or
// inject a control sequence.
//
// Experimental.
func WriteContexts(w io.Writer, ctxs []*Context, format ContextFormat, opts ContextRenderOptions) error {
	var out bytes.Buffer
	switch format {
	case ContextJSON:
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		if opts.Indent {
			enc.SetIndent("", "  ")
		}
		if err := enc.Encode(ctxs); err != nil {
			return oops.Wrapf(err, "render contexts: marshal")
		}
	case ContextTree:
		for i, c := range ctxs {
			if i > 0 {
				out.WriteByte('\n')
			}
			writeContextTree(&out, c, opts.Color)
		}
	default:
		return oops.With("format", string(format)).Errorf("render contexts: unknown format")
	}
	if _, err := w.Write(out.Bytes()); err != nil {
		return oops.Wrapf(err, "render contexts: write")
	}
	return nil
}

func style(on bool, code, s string) string {
	if !on {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func writeContextTree(out *bytes.Buffer, c *Context, color bool) {
	fmt.Fprintf(out, "%s %s\n", style(color, "1", "path"), safetext.Visible(c.Path))
	if c.Agent != "" {
		fmt.Fprintf(out, "agent %s\n", safetext.Visible(c.Agent))
	}
	summary := fmt.Sprintf("%d entries, %d bytes", len(c.Entries), c.Bytes)
	if c.Truncated {
		summary += ", truncated"
	}
	fmt.Fprintf(out, "%s (%s)\n", style(color, "1", "loads"), summary)
	for i := range c.Entries {
		fmt.Fprintf(out, "  %2d. %s\n", i+1, entryText(&c.Entries[i]))
	}
	excl := slices.Clone(c.Exclusions)
	slices.SortStableFunc(excl, compareExclusion)
	if len(excl) == 0 {
		fmt.Fprintf(out, "%s none\n", style(color, "1", "excluded"))
		return
	}
	fmt.Fprintf(out, "%s (%d)\n", style(color, "1", "excluded"), len(excl))
	for i := range excl {
		fmt.Fprintf(out, "  - %s\n", style(color, "33", exclusionText(&excl[i])))
	}
}

func entryText(e *Entry) string {
	reason := string(e.Reason)
	switch {
	case e.Reason == ReasonGlob && e.Glob != "":
		reason += " " + safetext.Visible(e.Glob)
	case e.Of != "" && (e.Reason == ReasonImport || e.Reason == ReasonReferenced):
		reason += " " + safetext.Visible(e.Of)
	}
	text := fmt.Sprintf("%s  %s  %s", safetext.Visible(e.Path), e.Kind, reason)
	if e.Name != "" && e.Name != path.Base(e.Path) {
		text += fmt.Sprintf("  name=%s", safetext.Visible(e.Name))
	}
	return text + fmt.Sprintf("  %d bytes", e.Bytes)
}

func exclusionText(e *Exclusion) string {
	var b strings.Builder
	b.WriteString(safetext.Visible(e.Path))
	b.WriteString("  ")
	b.WriteString(string(e.Reason))
	if e.By != "" {
		b.WriteString(" " + safetext.Visible(e.By))
	}
	if e.Detail != "" {
		b.WriteString("  (" + safetext.Visible(e.Detail) + ")")
	}
	return b.String()
}

func compareExclusion(a, b Exclusion) int {
	if c := strings.Compare(string(a.Reason), string(b.Reason)); c != 0 {
		return c
	}
	if c := strings.Compare(a.Path, b.Path); c != 0 {
		return c
	}
	if c := strings.Compare(a.By, b.By); c != 0 {
		return c
	}
	return strings.Compare(a.Detail, b.Detail)
}
