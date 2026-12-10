// Package boundary decides whether an agent may edit a file. An orchestrated worker is told which
// files its step owns; this turns that list into a PreToolUse hook answer for Claude Code's file
// tools. It is guidance for the agent, not a security boundary: a shell command can still write a
// file, and the sandbox's mounts are the hard limit. Standard library plus keel/checks only.
package boundary

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"keel/checks"
)

// Tools are the file-editing tools the boundary applies to.
var Tools = map[string]bool{"Edit": true, "MultiEdit": true, "Write": true}

// Parse splits an allowed-files setting (newline or comma separated) into entries.
func Parse(s string) []string {
	var out []string
	for _, e := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == ',' }) {
		if e = strings.TrimSpace(e); e != "" {
			out = append(out, filepath.ToSlash(filepath.Clean(e)))
		}
	}
	return out
}

// Allowed reports whether rel (slash-separated, relative to the root) is in the list. An entry
// without a wildcard is one exact path; an entry with * or ? is a glob as in keel/checks.
func Allowed(allowed []string, rel string) bool {
	rel = filepath.ToSlash(filepath.Clean(rel))
	for _, a := range allowed {
		if strings.ContainsAny(a, "*?[") {
			if checks.Match(a, rel) {
				return true
			}
		} else if a == rel {
			return true
		}
	}
	return false
}

// Decide answers a Claude Code hook payload. It returns "" when the call is none of its business or
// is allowed, and a PreToolUse deny (JSON and newline) when the file is outside the list. root is
// the folder the allowed paths are relative to; empty means the payload's cwd. An empty list means
// no boundary.
func Decide(data []byte, allowed []string, root string) string {
	if len(allowed) == 0 {
		return ""
	}
	var in struct {
		Event string `json:"hook_event_name"`
		Tool  string `json:"tool_name"`
		Cwd   string `json:"cwd"`
		Input struct {
			FilePath string `json:"file_path"`
		} `json:"tool_input"`
	}
	if json.Unmarshal(data, &in) != nil || in.Event != "PreToolUse" || !Tools[in.Tool] || in.Input.FilePath == "" {
		return ""
	}
	if root == "" {
		root = in.Cwd
	}
	file := in.Input.FilePath
	if !filepath.IsAbs(file) {
		file = filepath.Join(root, file)
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(file))
	if err == nil && !strings.HasPrefix(rel, "..") && Allowed(allowed, rel) {
		return ""
	}
	shown := file
	if err == nil && !strings.HasPrefix(rel, "..") {
		shown = filepath.ToSlash(rel)
	}
	reason := "This file is outside your task's file boundary: " + shown + ". You may write only: " + strings.Join(allowed, ", ") +
		". Do not work around it. If the task cannot be done inside those files, or another file has a defect, say so in your answer " +
		"(blocker or carryForwardDefect) and carry on with your own files."
	out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "deny",
		"permissionDecisionReason": reason,
	}})
	return string(out) + "\n"
}
