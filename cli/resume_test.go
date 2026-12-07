package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResumeCost(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "s.jsonl")
	os.WriteFile(tr, []byte(`{"type":"user","message":{"content":"hi"}}
{"type":"assistant","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":10,"cache_creation_input_tokens":1000,"cache_read_input_tokens":149000,"output_tokens":50}}}
`), 0o644)
	cfg := filepath.Join(dir, "budget.json")
	os.WriteFile(cfg, []byte(`{"window_hours":5,"cache_write_factor":1.25,
		"accounts":{"`+dir+`":{"usd_per_pct":0.742}},
		"prices":{"opus":{"input":4,"output":20,"cache_read":0.2}}}`), 0o644)
	t.Setenv("KEEL_BUDGET_CONFIG", cfg)

	run := func(s sandboxSession, yes bool) (bool, string) {
		r, w, _ := os.Pipe()
		old := os.Stderr
		os.Stderr = w
		ok := resumeCost(s, yes) // stdin of "go test" is not a terminal: it must not ask
		w.Close()
		os.Stderr = old
		b, _ := io.ReadAll(r)
		return ok, string(b)
	}

	fresh := sandboxSession{transcript: tr, modified: time.Now().Add(-10 * time.Minute)}
	if ok, out := run(fresh, false); !ok || out != "" {
		t.Errorf("fresh session: ok=%v, output %q", ok, out)
	}
	idle := sandboxSession{transcript: tr, modified: time.Now().Add(-3 * time.Hour)}
	ok, out := run(idle, false)
	// 150k tokens at 4 $/M * 1.25 = $0.75 = 1.0% of a window at 0.742 $/%.
	for _, want := range []string{"150k tokens", "$0.75", "1.0% of the 5-hour window", "use --yes"} {
		if !strings.Contains(out, want) {
			t.Errorf("idle session output lacks %q:\n%s", want, out)
		}
	}
	if ok {
		t.Error("idle session without a terminal resumed without --yes")
	}
	if ok, _ := run(idle, true); !ok {
		t.Error("--yes did not resume")
	}
}

func TestFirstPrompt(t *testing.T) {
	tr := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(tr, []byte(`{"type":"user","isMeta":true,"message":{"content":"<meta>"}}
{"type":"user","message":{"content":"<bash-input>ls</bash-input>"}}
{"type":"user","message":{"content":[{"type":"text","text":"Fix   the\nbuild"}]}}
`), 0o644)
	if got := displayTitle(tr); got != "“Fix the build”" {
		t.Errorf("displayTitle = %q", got)
	}
}
