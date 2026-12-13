package main

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// The budget guard stops an agent from changing its own budget: running the grant, set or revoke
// command, or writing into Keel's config or state folders. It judges what a tool call does, not the
// words in it, so an agent may still write documentation that names those commands, and may read the
// folders (see design/smooth-sailing.md). The folder names are built from pieces, like the command
// names in budget_limits.go, so that this file itself can be edited under the guard.

var protectedDirs = []string{".config/" + "keel", ".local/state/" + "keel"}

// writingPrograms change the files they are given.
var writingPrograms = []string{"cp", "mv", "rm", "tee", "touch", "truncate", "ln", "install", "chmod", "chown", "dd",
	"sqlite3", "vi", "vim", "nvim", "nano", "emacs", "ed"}

// guardedCall reports whether a tool call changes Keel's budget: its grants, its config or its state.
func guardedCall(tool string, input json.RawMessage) bool {
	var ti struct {
		Command  string `json:"command"`
		FilePath string `json:"file_path"`
		Notebook string `json:"notebook_path"`
	}
	if json.Unmarshal(input, &ti) != nil {
		return false
	}
	switch tool {
	case "Bash":
		return guardedCommand(ti.Command)
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		return inProtectedDir(ti.FilePath) || inProtectedDir(ti.Notebook)
	}
	return false
}

func inProtectedDir(p string) bool {
	if p == "" {
		return false
	}
	p = filepath.ToSlash(p)
	for _, d := range protectedDirs {
		if strings.Contains(p, d) {
			return true
		}
	}
	return false
}

// guardedCommand reports whether a shell line runs a budget-changing command or writes into a
// protected folder. A line that cannot be read is judged by its words, so it cannot hide one.
func guardedCommand(line string) bool {
	if strings.TrimSpace(line) == "" {
		return false
	}
	cmds, err := parseCommands(line, 0)
	if err != nil {
		return strings.Contains(line, cmdGrant) || strings.Contains(line, cmdSet+" ") || strings.Contains(line, cmdRevoke) || inProtectedDir(line)
	}
	for _, c := range cmds {
		if budgetCommand(c) || (writesFiles(c) && anyProtected(c.Words[1:])) {
			return true
		}
	}
	return redirectsIntoProtected(line)
}

// budgetCommand is the grant, set or revoke command of keel budget, however keel is called.
func budgetCommand(c Cmd) bool {
	if len(c.Words) < 3 || filepath.Base(c.Words[0]) != "keel" || c.Words[1] != "budget" {
		return false
	}
	sub := "budget " + c.Words[2]
	return sub == cmdGrant || sub == cmdSet || sub == cmdRevoke
}

func writesFiles(c Cmd) bool {
	if len(c.Words) == 0 {
		return false
	}
	prog := filepath.Base(c.Words[0])
	if hasString(writingPrograms, prog) {
		return true
	}
	return (prog == "sed" || prog == "perl") && hasFlag(c, "i")
}

func anyProtected(words []string) bool {
	for _, w := range words {
		if inProtectedDir(w) {
			return true
		}
	}
	return false
}

// redirectsIntoProtected reports whether the line redirects output into a protected folder.
func redirectsIntoProtected(line string) bool {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(line), "")
	if err != nil {
		return false
	}
	found := false
	syntax.Walk(f, func(n syntax.Node) bool {
		r, ok := n.(*syntax.Redirect)
		if !ok || r.Word == nil {
			return true
		}
		switch r.Op {
		case syntax.RdrOut, syntax.AppOut, syntax.RdrAll, syntax.AppAll, syntax.ClbOut, syntax.RdrInOut:
			var sb strings.Builder
			_ = syntax.NewPrinter().Print(&sb, r.Word)
			if inProtectedDir(sb.String()) {
				found = true
			}
		}
		return !found
	})
	return found
}
