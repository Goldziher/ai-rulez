package content_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/Goldziher/ai-rulez/v5/pkg/airulez/content"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var renderPaths = []string{"services/api/handlers/user.go", "packages/web/app.tsx"}

func fixtureContexts(t *testing.T, agent string) []*content.Context {
	t.Helper()
	res := scanFiles(t, fixtureFiles(t), content.Options{})
	ctxs, err := content.ResolveAll(res, renderPaths, content.ResolveOptions{Agent: agent})
	if err != nil {
		t.Fatal(err)
	}
	return ctxs
}

func writeCtxs(t *testing.T, ctxs []*content.Context, f content.ContextFormat, o content.ContextRenderOptions) string {
	t.Helper()
	var b bytes.Buffer
	if err := content.WriteContexts(&b, ctxs, f, o); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func checkGolden(t *testing.T, file, got string) {
	t.Helper()
	if *update {
		if err := os.WriteFile(file, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Fatalf("the rendering differs from %s (run with -update after checking the change):\n%s", file, got)
	}
}

func TestWriteContextsGolden(t *testing.T) {
	t.Parallel()
	ctxs := fixtureContexts(t, "")
	checkGolden(t, "testdata/resolve.tree.golden.txt", writeCtxs(t, ctxs, content.ContextTree, content.ContextRenderOptions{}))
	checkGolden(t, "testdata/resolve.json.golden.json", writeCtxs(t, ctxs, content.ContextJSON, content.ContextRenderOptions{Indent: true}))
}

func TestWriteContextsListsEveryLoadingFileInOrderAndEveryExclusion(t *testing.T) {
	t.Parallel()
	ctxs := fixtureContexts(t, "")
	text := writeCtxs(t, ctxs, content.ContextTree, content.ContextRenderOptions{})
	for _, c := range ctxs {
		for i := range c.Entries {
			if !strings.Contains(text, c.Entries[i].Path) {
				t.Errorf("entry %s is missing", c.Entries[i].Path)
			}
		}
		for i := range c.Exclusions {
			if !strings.Contains(text, string(c.Exclusions[i].Reason)) {
				t.Errorf("exclusion %s is missing", c.Exclusions[i].Reason)
			}
		}
	}
	first := strings.Index(text, "services/api/AGENTS.override.md")
	last := strings.Index(text, "GEMINI.md")
	if first < 0 || last < 0 || first > last {
		t.Fatalf("load order lost: %d %d", first, last)
	}
}

func TestWriteContextsJSONHonorsIndentAndRoundTrips(t *testing.T) {
	t.Parallel()
	ctxs := fixtureContexts(t, "")
	compact := writeCtxs(t, ctxs, content.ContextJSON, content.ContextRenderOptions{})
	if strings.Count(compact, "\n") != 1 || !strings.Contains(writeCtxs(t, ctxs, content.ContextJSON, content.ContextRenderOptions{Indent: true}), "\n  {") {
		t.Fatal("indent option not honored")
	}
	var back []content.Context
	if err := json.Unmarshal([]byte(compact), &back); err != nil || len(back) != len(ctxs) || back[0].Path != ctxs[0].Path {
		t.Fatalf("round trip: %v %d", err, len(back))
	}
}

func TestWriteContextsUnknownFormat(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	if err := content.WriteContexts(&b, nil, "xml", content.ContextRenderOptions{}); err == nil || b.Len() != 0 {
		t.Fatalf("err = %v, wrote %d bytes", err, b.Len())
	}
}

func TestWriteContextsEscapesHostileNames(t *testing.T) {
	t.Parallel()
	const hostile = "a\nb\x1b[31m\u202ec"
	ctx := &content.Context{
		Path: hostile, Agent: hostile,
		Entries:    []content.Entry{{Reason: content.ReasonImport, Kind: content.KindRule, Path: hostile, Of: hostile, Name: hostile}},
		Exclusions: []content.Exclusion{{Reason: content.ExcludedAgent, Path: hostile, By: hostile, Detail: hostile}},
	}
	text := writeCtxs(t, []*content.Context{ctx}, content.ContextTree, content.ContextRenderOptions{})
	if strings.ContainsAny(text, "\x1b\u202e") {
		t.Fatalf("raw control characters:\n%q", text)
	}
	// path, agent, loads, one entry, excluded header, one exclusion.
	if n := strings.Count(text, "\n"); n != 6 {
		t.Fatalf("%d lines, want 6:\n%s", n, text)
	}
}

func TestWriteContextsSortsExclusions(t *testing.T) {
	t.Parallel()
	ctx := &content.Context{Path: "x", Exclusions: []content.Exclusion{
		{Reason: content.ExcludedManual, Path: "b"}, {Reason: content.ExcludedAgent, Path: "z"}, {Reason: content.ExcludedManual, Path: "a"},
	}}
	text := writeCtxs(t, []*content.Context{ctx}, content.ContextTree, content.ContextRenderOptions{})
	order := regexp.MustCompile(`(?m)^  - (\S+)  (\S+)`).FindAllStringSubmatch(text, -1)
	got := []string{}
	for _, m := range order {
		got = append(got, m[1]+" "+m[2])
	}
	if strings.Join(got, ",") != "z excluded-for,a manual,b manual" {
		t.Fatalf("order = %v", got)
	}
}

func TestWriteContextsColorOffByDefault(t *testing.T) {
	t.Parallel()
	ctxs := fixtureContexts(t, "")
	if strings.Contains(writeCtxs(t, ctxs, content.ContextTree, content.ContextRenderOptions{}), "\x1b") {
		t.Fatal("default output holds an escape sequence")
	}
	colored := writeCtxs(t, ctxs, content.ContextTree, content.ContextRenderOptions{Color: true})
	if stripped := regexp.MustCompile("\x1b\\[[0-9]+m").ReplaceAllString(colored, ""); stripped != writeCtxs(t, ctxs, content.ContextTree, content.ContextRenderOptions{}) {
		t.Fatal("color changes more than the styling")
	}
}

func TestWriteContextsChild(t *testing.T) {
	format := os.Getenv("AIRULEZ_CONTEXT_CHILD")
	if format == "" {
		t.Skip("runs only as a child of TestWriteContextsIsIdenticalAcrossProcesses")
	}
	if err := content.WriteContexts(os.Stdout, fixtureContexts(t, ""), content.ContextFormat(format), content.ContextRenderOptions{Indent: true}); err != nil {
		t.Fatal(err)
	}
}

func TestWriteContextsIsIdenticalAcrossProcesses(t *testing.T) {
	t.Parallel()
	for _, f := range []content.ContextFormat{content.ContextJSON, content.ContextTree} {
		t.Run(string(f), func(t *testing.T) {
			t.Parallel()
			var first string
			for i := range 8 {
				cmd := exec.Command(os.Args[0], "-test.run=^TestWriteContextsChild$")
				cmd.Env = append(os.Environ(), "AIRULEZ_CONTEXT_CHILD="+string(f))
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("child: %v", err)
				}
				got := strings.SplitN(string(out), "PASS\n", 2)[0]
				if len(got) < 50 {
					t.Fatalf("child printed %q", got)
				}
				if i == 0 {
					first = got
				} else if got != first {
					t.Fatalf("run %d differs from run 0", i)
				}
			}
		})
	}
}
