package plugin

import (
	"path/filepath"
	"strings"

	"github.com/Goldziher/ai-rulez/v5/internal/config"
)

// cursorHooksVersion is the schema version Cursor requires at the top of a hooks file.
const cursorHooksVersion = 1

// cursorEvent maps a Claude Code lifecycle event a plugin declares to the camelCase
// event Cursor documents. It reports false for an event with no Cursor
// counterpart, which is not rendered.
func cursorEvent(claude string) (string, bool) {
	switch claude {
	case "SessionStart":
		return "sessionStart", true
	case "SessionEnd":
		return "sessionEnd", true
	case "UserPromptSubmit":
		return "beforeSubmitPrompt", true
	case "PreToolUse":
		return "preToolUse", true
	case "PostToolUse":
		return "postToolUse", true
	case "PostToolUseFailure":
		return "postToolUseFailure", true
	case "SubagentStart":
		return "subagentStart", true
	case "SubagentStop":
		return "subagentStop", true
	case "PreCompact":
		return "preCompact", true
	case "Stop":
		return "stop", true
	}
	return "", false
}

// cursorEventHasMatcher reports whether Cursor documents a matcher for the event. A
// matcher declared on any other event is dropped: Cursor would either ignore it or
// fire the hook on a subject the author did not intend.
func cursorEventHasMatcher(event string) bool {
	switch event {
	case "preToolUse", "postToolUse", "postToolUseFailure", "subagentStart", "subagentStop", "beforeSubmitPrompt", "stop":
		return true
	}
	return false
}

// cursorHooksPath is the manifest reference to the generated hooks file, relative
// to the .cursor-plugin directory like the skills reference.
const cursorHooksPath = "./hooks/hooks.json"

// cursorHookDoc is one flat Cursor hook entry.
type cursorHookDoc struct {
	Command string `json:"command"`
	Matcher string `json:"matcher,omitempty"`
	Timeout int    `json:"timeout,omitempty"`
}

// cursorHooksFileDoc is Cursor's hooks file: a version and entries keyed by event.
type cursorHooksFileDoc struct {
	Version int                        `json:"version"`
	Hooks   map[string][]cursorHookDoc `json:"hooks"`
}

// cursorHooksBlock converts the plugin's hook groups to Cursor's flat entries.
// It returns the entries and the bundled-script manifest view holding only the
// hooks that were rendered. Groups on an event Cursor lacks and actions that are
// not shell commands are skipped with a warning.
func cursorHooksBlock(m *Manifest) (map[string][]cursorHookDoc, *Manifest) {
	block := make(map[string][]cursorHookDoc)
	kept := *m
	kept.Hooks = nil
	for _, group := range m.Hooks {
		event, ok := cursorEvent(group.Event)
		if !ok {
			m.log().Warn("the cursor runtime has no counterpart for this hook event; skipping it", "event", group.Event)
			continue
		}
		matcher := group.Matcher
		if matcher != "" && !cursorEventHasMatcher(event) {
			m.log().Warn("Cursor documents no matcher for this hook event; the matcher is dropped",
				"event", group.Event, "matcher", matcher)
			matcher = ""
		}
		keptGroup := group
		keptGroup.Hooks = nil
		for i := range group.Hooks {
			action := &group.Hooks[i]
			if action.Type != "" && action.Type != config.HookTypeCommand {
				m.log().Warn("the cursor runtime renders command hooks only; skipping this hook",
					"event", group.Event, "type", action.Type)
				continue
			}
			if action.If != "" {
				m.log().Warn("Cursor has no per-hook condition; the hook runs without its if rule",
					"event", group.Event, "if", action.If)
			}
			block[event] = append(block[event], cursorHookDoc{
				Command: cursorHookCommand(action, m.Cursor),
				Matcher: matcher,
				Timeout: action.Timeout,
			})
			keptGroup.Hooks = append(keptGroup.Hooks, *action)
		}
		if len(keptGroup.Hooks) > 0 {
			kept.Hooks = append(kept.Hooks, keptGroup)
		}
	}
	return block, &kept
}

// cursorHookCommand renders an action as the single shell string Cursor runs:
// the command followed by its quoted arguments. Cursor always runs a shell, so a
// bundled script path is double-quoted even with arguments (hookCommand leaves it
// bare in exec form), which keeps a plugin root containing spaces in one word.
func cursorHookCommand(action *config.HookAction, cursor *config.CursorExtras) string {
	shellForm := *action
	shellForm.Args = nil
	command := hookCommand(&shellForm, config.PluginRuntimeCursor, cursor)
	for _, arg := range action.Args {
		command += " " + shellQuote(arg)
	}
	return command
}

// shellQuote single-quotes s for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// renderCursorHooks emits Cursor's hooks file at filePath plus the bundled hook
// scripts, or nothing when no declared hook maps to Cursor.
func renderCursorHooks(m *Manifest, filePath string) ([]config.OutputFile, error) {
	block, kept := cursorHooksBlock(m)
	if len(block) == 0 {
		return nil, nil
	}
	outputs, err := bundleHookScripts(kept, filepath.Dir(filePath))
	if err != nil {
		return nil, err
	}
	out, err := jsonOutput(filePath, cursorHooksFileDoc{Version: cursorHooksVersion, Hooks: block})
	if err != nil {
		return nil, err
	}
	return append(outputs, out), nil
}
