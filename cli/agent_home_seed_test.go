package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSeedAgentHome(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	os.WriteFile(filepath.Join(h, ".claude.json"), []byte(`{"userID":"u","projects":{"/other":{"x":1}}}`), 0o600)
	os.WriteFile(filepath.Join(h, "settings.json"), []byte(`{"theme":"light"}`), 0o600)
	if err := seedAgentHome(h, "/home/u/app"); err != nil {
		t.Fatal(err)
	}
	var c struct {
		UserID   string                    `json:"userID"`
		Done     bool                      `json:"hasCompletedOnboarding"`
		Projects map[string]map[string]any `json:"projects"`
	}
	b, _ := os.ReadFile(filepath.Join(h, ".claude.json"))
	json.Unmarshal(b, &c)
	if c.UserID != "u" || !c.Done || c.Projects["/home/u/app"]["hasTrustDialogAccepted"] != true || c.Projects["/other"]["x"] != 1.0 {
		t.Errorf(".claude.json = %s", b)
	}
	var s map[string]any
	b, _ = os.ReadFile(filepath.Join(h, "settings.json"))
	json.Unmarshal(b, &s)
	if s["theme"] != "light" || s["skipDangerousModePermissionPrompt"] != true {
		t.Errorf("settings.json = %s", b)
	}
	// A new home takes the user's theme, else dark.
	h2 := t.TempDir()
	seedAgentHome(h2, "/p")
	b, _ = os.ReadFile(filepath.Join(h2, "settings.json"))
	json.Unmarshal(b, &s)
	if s["theme"] != "dark" {
		t.Errorf("new home theme = %v", s["theme"])
	}
}
