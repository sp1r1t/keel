package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func codexEvent(used float64, resets int64) string {
	return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","info":{},"rate_limits":{"primary":{"used_percent":%g,"window_minutes":300,"resets_at":%d}}}}`, used, resets)
}

func TestCodexUsage(t *testing.T) {
	lines := []string{
		`{"type":"session_meta","payload":{"id":"s"}}`,
		codexEvent(10, 100), codexEvent(14, 100), `{"type":"response_item"}`, codexEvent(19, 100),
		codexEvent(2, 200), codexEvent(5, 200), // a new window
	}
	used, win, err := codexUsageFrom(strings.NewReader(strings.Join(lines, "\n")))
	if err != nil || win == nil || used != 9+5 || win.UsedPercent != 5 {
		t.Errorf("used %v win %+v err %v", used, win, err)
	}
	if _, win, _ := codexUsageFrom(strings.NewReader(lines[0])); win != nil {
		t.Error("usage without token_count events")
	}
}

func TestCodexHookDenies(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("KEEL_BUDGET_PCT", "")
	cfg := filepath.Join(dir, "budget.json")
	os.WriteFile(cfg, []byte(`{"default_kind":"main","kinds":{"main":{"session_pct":5}}}`), 0o600)
	t.Setenv("KEEL_BUDGET_CONFIG", cfg)
	transcript := filepath.Join(dir, "rollout.jsonl")
	write := func(used float64) {
		os.WriteFile(transcript, []byte(`{"type":"session_meta","payload":{}}`+"\n"+codexEvent(40, 1)+"\n"+codexEvent(used, 1)+"\n"), 0o600)
	}
	call := func() string {
		var out strings.Builder
		in := fmt.Sprintf(`{"session_id":"cx1","transcript_path":%q,"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls"}}`, transcript)
		if err := runHook([]byte(in), &out, "main", ""); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	write(43)
	if out := call(); out != "" {
		t.Errorf("3%% of 5%% denied: %s", out)
	}
	write(46)
	if out := call(); !strings.Contains(out, `"permissionDecision":"deny"`) || !strings.Contains(out, "6.0% of Codex's 5-hour") {
		t.Errorf("6%% of 5%% not denied: %s", out)
	}
}
