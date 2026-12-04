package lint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// cursorPluginDir is the directory the cursor runtime writes its plugin into.
const cursorPluginDir = ".cursor-plugin"

// cursorHooksVersion is the schema version Cursor requires at the top of a hooks file.
const cursorHooksVersion = 1

// hooksLabel is the quoted "hooks" key as it appears in problem locations.
const hooksLabel = `"hooks"`

// cursorHookEvents are all the camelCase events Cursor documents. The cursor
// runtime generator renders only the subset that Claude's events map onto, but
// a hand-written Cursor hooks file may use any of them.
var cursorHookEvents = []string{
	"sessionStart", "sessionEnd", "beforeSubmitPrompt", "preToolUse", "postToolUse",
	"postToolUseFailure", "subagentStart", "subagentStop", "preCompact", "stop",
	"beforeShellExecution", "afterShellExecution", "beforeMCPExecution", "afterMCPExecution",
	"beforeReadFile", "afterFileEdit", "afterAgentResponse", "afterAgentThought",
	"beforeTabFileRead", "afterTabFileEdit",
}

// isCursorHooksFile reports whether a hooks file lies under a .cursor-plugin
// directory of the project, so it is in Cursor's format rather than Claude's.
// root is the project root; directories above it do not count.
func isCursorHooksFile(root, file string) bool {
	rel, err := filepath.Rel(root, file)
	if err != nil {
		return false
	}
	return slices.Contains(strings.Split(filepath.ToSlash(rel), "/"), cursorPluginDir)
}

// cursorHookProblems checks a Cursor-native hooks file: a numeric version of 1
// and, per camelCase event, a flat list of {command, matcher?, timeout?} entries.
func cursorHookProblems(root map[string]json.RawMessage) []hookProblem {
	var out []hookProblem
	var version float64
	if raw, ok := root["version"]; !ok || json.Unmarshal(raw, &version) != nil || version != cursorHooksVersion {
		out = append(out, hookProblem{kindShape, "", hooksLabel, fmt.Sprintf("a Cursor hooks file needs \"version\": %d", cursorHooksVersion)})
	}
	var byEvent map[string]json.RawMessage
	if json.Unmarshal(root[keyHooks], &byEvent) != nil || byEvent == nil {
		return append(out, hookProblem{kindShape, "", hooksLabel, `"hooks" must be an object keyed by event name`})
	}
	events := make([]string, 0, len(byEvent))
	for e := range byEvent {
		events = append(events, e)
	}
	sort.Strings(events)
	for _, event := range events {
		out = append(out, cursorEventProblems(event, byEvent[event])...)
	}
	return out
}

func cursorEventProblems(event string, raw json.RawMessage) []hookProblem {
	var out []hookProblem
	if !slices.Contains(cursorHookEvents, event) {
		hint := ""
		if near := closest(event, cursorHookEvents, 2); near != "" {
			hint = fmt.Sprintf("; did you mean %q?", near)
		}
		out = append(out, hookProblem{"event", event, quoteNeedle(event), fmt.Sprintf("hook event %q is not a Cursor event, so the hook never fires%s", event, hint)})
	}
	var entries []map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return append(out, hookProblem{kindShape, event, quoteNeedle(event), fmt.Sprintf("%s must be a list of flat entries ({\"command\": ...})", event)})
	}
	for _, e := range entries {
		out = append(out, cursorEntryProblems(event, e)...)
	}
	return out
}

func cursorEntryProblems(event string, e map[string]json.RawMessage) []hookProblem {
	var out []hookProblem
	add := func(kind, needle, format string, args ...any) {
		out = append(out, hookProblem{kind, event, needle, fmt.Sprintf(format, args...)})
	}
	if _, nested := e[keyHooks]; nested {
		add(kindShape, hooksLabel, "a Cursor %s entry is flat: put \"command\" on the entry instead of a nested \"hooks\" list", event)
	}
	if v, has := jsonString(e, hookTypeCommand); !has || strings.TrimSpace(v) == "" {
		add("field", quoteNeedle(event), "a Cursor %s entry needs a non-empty %q", event, hookTypeCommand)
	}
	if raw, has := e["matcher"]; has {
		var s string
		if json.Unmarshal(raw, &s) != nil || string(bytes.TrimSpace(raw)) == "null" {
			add("matcher-type", `"matcher"`, "%s matcher must be a string", event)
		}
	}
	if raw, ok := e["timeout"]; ok {
		var n float64
		if json.Unmarshal(raw, &n) != nil || n <= 0 || n != float64(int64(n)) || n > maxHookTimeout {
			add("timeout", `"timeout"`, "%s entry timeout %s must be a whole number of seconds between 1 and %d", event, strings.TrimSpace(string(raw)), maxHookTimeout)
		}
	}
	return out
}
