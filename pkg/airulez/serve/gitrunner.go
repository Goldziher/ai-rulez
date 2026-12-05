package serve

import (
	"context"
	"os"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/internal/ambient"
	"github.com/Goldziher/ai-rulez/v5/internal/runner"
	"github.com/Goldziher/ai-rulez/v5/pkg/airulez"
)

// allowedGitSubcommand reports whether sub is one of the only git subcommands
// the service starts: they read objects and refs and run no hook, filter or
// configured program.
func allowedGitSubcommand(sub string) bool {
	switch sub {
	case "rev-parse", "ls-tree", "cat-file":
		return true
	default:
		return false
	}
}

// gitOnly is the Runner of every git request. It starts git for the read-only
// subcommands above and refuses anything else, and it gives git a fixed
// environment: no user or system configuration, no prompt, and none of the
// service's own environment.
type gitOnly struct {
	// next runs the command; nil starts the real process.
	next airulez.Runner
	// env supplies PATH; nil is the process environment.
	env ambient.Env
}

func (g gitOnly) Run(ctx context.Context, spec airulez.Spec) airulez.Result {
	if err := checkGitArgv(spec.Argv); err != nil {
		return airulez.Result{Status: airulez.StatusUnavailable, ExitCode: -1, Err: err}
	}
	spec.Env, spec.InheritEnv = gitEnv(g.env), false
	if g.next != nil {
		return g.next.Run(ctx, spec)
	}
	res := runner.Run(ctx, runner.Spec{Argv: spec.Argv, Dir: spec.Dir, Env: spec.Env, Stdin: spec.Stdin,
		Timeout: spec.Timeout, MaxOutput: spec.MaxOutput, ShortLived: true})
	return airulez.Result{Status: airulez.Status(res.Status), ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr,
		StdoutTruncated: res.StdoutTruncated, StderrTruncated: res.StderrTruncated, Timeout: res.Timeout, Duration: res.Duration, Err: res.Err}
}

// checkGitArgv accepts `git [-C dir] <subcommand> ...` for an allowed subcommand.
func checkGitArgv(argv []string) error {
	if len(argv) == 0 || argv[0] != "git" {
		return &runner.DeniedError{Argv: argv}
	}
	rest := argv[1:]
	if len(rest) >= 2 && rest[0] == "-C" {
		rest = rest[2:]
	}
	if len(rest) == 0 || !allowedGitSubcommand(rest[0]) {
		return &runner.DeniedError{Argv: argv}
	}
	return nil
}

// gitEnv is the whole environment git runs with.
func gitEnv(e ambient.Env) []string {
	env := []string{
		"HOME=" + os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"LC_ALL=C",
	}
	if p := ambient.Getenv(e, "PATH"); p != "" && !strings.ContainsRune(p, 0) {
		env = append(env, "PATH="+p)
	}
	return env
}
