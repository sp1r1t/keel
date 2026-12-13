package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// seedAgentHome fills in Claude Code's first-run answers in a sandbox's agent home, so a new sandbox
// starts at the prompt instead of four welcome screens: onboarding done, the project folder trusted,
// bypass mode accepted (the sandbox is the boundary), and the user's own colour theme. Only these keys
// are set; everything else in the files is kept.
func seedAgentHome(agentHome, project string) error {
	if err := mergeJSONFile(filepath.Join(agentHome, ".claude.json"), func(m map[string]any) {
		m["hasCompletedOnboarding"] = true
		projects, _ := m["projects"].(map[string]any)
		if projects == nil {
			projects = map[string]any{}
		}
		p, _ := projects[project].(map[string]any)
		if p == nil {
			p = map[string]any{}
		}
		p["hasTrustDialogAccepted"] = true
		projects[project] = p
		m["projects"] = projects
	}); err != nil {
		return err
	}
	return mergeJSONFile(filepath.Join(agentHome, "settings.json"), func(m map[string]any) {
		m["skipDangerousModePermissionPrompt"] = true
		if _, ok := m["theme"]; !ok {
			m["theme"] = hostTheme()
		}
	})
}

// hostTheme is the colour theme of the user's own Claude Code, or dark.
func hostTheme() string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		dir = filepath.Join(home(), ".claude")
	}
	for _, f := range []string{filepath.Join(dir, "settings.json"), filepath.Join(home(), ".claude.json")} {
		var m map[string]any
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &m) == nil {
			if t, ok := m["theme"].(string); ok && t != "" {
				return t
			}
		}
	}
	return "dark"
}

// mergeJSONFile reads a JSON object (none or unreadable: empty), lets set change it, and writes it
// back only when it changed.
func mergeJSONFile(path string, set func(map[string]any)) error {
	m := map[string]any{}
	old, err := os.ReadFile(path)
	if err == nil {
		if json.Unmarshal(old, &m) != nil || m == nil {
			m = map[string]any{}
		}
	}
	set(m)
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if string(b) == string(old) {
		return nil
	}
	return os.WriteFile(path, b, 0o600)
}
