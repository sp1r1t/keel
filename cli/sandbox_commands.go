package main

import (
	"embed"
	"os"
	"path/filepath"
)

// The slash commands for planning, shipped to sandboxed agents through the shared agent home. Claude
// Code reads managed commands from /etc/claude-code/.claude/commands, which is the shared home.
//
//go:embed commands/*.md
var sandboxCommands embed.FS

// installSandboxCommands writes Keel's commands into dir and reports "created", "updated" or "up to
// date". The files are Keel's and are rewritten whenever they differ; other files in the folder stay.
func installSandboxCommands(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	entries, err := sandboxCommands.ReadDir("commands")
	if err != nil {
		return "", err
	}
	status := "up to date"
	for _, e := range entries {
		want, err := sandboxCommands.ReadFile("commands/" + e.Name())
		if err != nil {
			return "", err
		}
		path := filepath.Join(dir, e.Name())
		have, err := os.ReadFile(path)
		switch {
		case err != nil:
			status = "created"
		case string(have) != string(want):
			if status != "created" {
				status = "updated"
			}
		default:
			continue
		}
		if err := writeFileAtomic(path, want, 0o644); err != nil {
			return "", err
		}
	}
	return status, nil
}
