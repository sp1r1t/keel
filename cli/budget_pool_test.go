package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// poolEnv is a temporary home with one calibrated account and a transcript whose replies cost
// whole dollars (model "m-test" costs $1 per input token).
type poolEnv struct {
	t          *testing.T
	acct       string // the account's Claude config folder
	transcript string
	session    string
	n          int
}

func newPoolEnv(t *testing.T, config string) *poolEnv {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("KEEL_KIND", "")
	t.Setenv("KEEL_BUDGET_PCT", "")
	acct := filepath.Join(dir, ".claude-x")
	cfg := filepath.Join(dir, "budget.json")
	config = strings.ReplaceAll(config, "ACCT", acct)
	if err := os.WriteFile(cfg, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KEEL_BUDGET_CONFIG", cfg)
	os.WriteFile(filepath.Join(dir, "accounts.json"), []byte(`{"default":"x","accounts":{"x":{"provider":"anthropic","config_dir":"`+acct+`"}}}`), 0o600)
	e := &poolEnv{t: t, acct: acct, session: "s1"}
	e.transcript = filepath.Join(acct, "projects", "p", e.session+".jsonl")
	os.MkdirAll(filepath.Dir(e.transcript), 0o700)
	os.WriteFile(e.transcript, nil, 0o600)
	return e
}

const poolConfig = `{"pro_usd_per_pct": 1, "extension_ceiling": 3, "subagent_pro_pct": 1,
	"kinds": {"main": {"base_pro_pct": 1, "max_agents": 4}, "control": {"control": true, "max_agents": 2}},
	"accounts": {"ACCT": {"usd_per_pct": 1, "reserve_pct": 5}},
	"prices": {"m-test": {"input": 1000000}}}`

// spend appends one reply of usd dollars to a transcript.
func (e *poolEnv) spend(path string, usd float64) {
	e.n++
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		e.t.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintf(f, `{"type":"assistant","timestamp":%q,"requestId":"r%d","message":{"id":"m%d","model":"m-test","usage":{"input_tokens":%g}}}`+"\n",
		time.Now().UTC().Format(time.RFC3339Nano), e.n, e.n, usd)
}

// call runs the hook for a tool call and returns its output.
func (e *poolEnv) call(kind, agent string) string {
	in := map[string]any{"session_id": e.session, "transcript_path": e.transcript, "hook_event_name": "PreToolUse",
		"tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}, "agent_id": agent}
	data, _ := json.Marshal(in)
	var out strings.Builder
	if err := runHook(data, &out, kind, ""); err != nil {
		e.t.Fatal(err)
	}
	return out.String()
}

func TestExtensionsUpToCeiling(t *testing.T) {
	e := newPoolEnv(t, poolConfig)
	e.spend(e.transcript, 1.5) // over the base limit of $1
	if out := e.call("main", ""); out != "" {
		t.Fatalf("first extension refused: %s", out)
	}
	st, unlock, _ := lockState(e.session)
	if st.Extensions != 1 || st.LimitPct != 2 {
		t.Errorf("extensions %d limit %v", st.Extensions, st.LimitPct)
	}
	unlock(nil)
	e.spend(e.transcript, 2) // $3.5: the ceiling is 3 base limits
	if out := e.call("main", ""); !strings.Contains(out, "ceiling of extensions") {
		t.Errorf("over the ceiling: %q", out)
	}
	list, err := registrySessions(time.Hour, time.Now())
	if err != nil || len(list) != 1 || list[0].State != "waiting" || list[0].Extensions != 2 || list[0].Kind != "main" {
		t.Fatalf("registry %+v err %v", list, err)
	}
	var n int
	db, _ := openRegistry()
	db.QueryRow(`SELECT COUNT(*) FROM events WHERE session = ? AND type = 'extended'`, e.session).Scan(&n)
	if n != 2 {
		t.Errorf("%d extension events", n)
	}
}

func TestReserveRefusesAgentsNotControl(t *testing.T) {
	e := newPoolEnv(t, poolConfig)
	recordReading("x", "anthropic", Reading{Taken: time.Now().Unix(), Source: "probe",
		Windows: []MeasuredWindow{{Name: "5h", UsedPct: 96, ResetsAt: time.Now().Add(time.Hour).Unix()}}})
	if out := e.call("main", ""); !strings.Contains(out, "Account reserve reached") {
		t.Errorf("main session in the reserve: %q", out)
	}
	if out := e.call("control", ""); strings.Contains(out, "deny") {
		t.Errorf("control session refused: %q", out)
	}
}

func TestReserveIgnoresResetWindow(t *testing.T) {
	e := newPoolEnv(t, poolConfig)
	recordReading("x", "anthropic", Reading{Taken: time.Now().Unix(), Source: "probe",
		Windows: []MeasuredWindow{{Name: "5h", UsedPct: 99, ResetsAt: time.Now().Add(-time.Minute).Unix()}}})
	if out := e.call("main", ""); out != "" {
		t.Errorf("a window that has reset still counted: %q", out)
	}
}

func TestControlWarnsOncePerThreshold(t *testing.T) {
	e := newPoolEnv(t, poolConfig)
	e.spend(e.transcript, 30) // 30% of the account's window, far over any limit
	out := e.call("control", "")
	if !strings.Contains(out, "systemMessage") || !strings.Contains(out, "30%") || strings.Contains(out, "deny") {
		t.Fatalf("first call: %q", out)
	}
	if out := e.call("control", ""); out != "" {
		t.Errorf("warned twice for 25%%: %q", out)
	}
	e.spend(e.transcript, 25)
	if out := e.call("control", ""); !strings.Contains(out, "55%") {
		t.Errorf("no warning at 50%%: %q", out)
	}
}

func TestSubagentOwnLimit(t *testing.T) {
	e := newPoolEnv(t, strings.Replace(poolConfig, `"base_pro_pct": 1,`, `"base_pro_pct": 100,`, 1))
	sub := filepath.Join(filepath.Dir(e.transcript), e.session, "subagents", "agent-a1.jsonl")
	os.MkdirAll(filepath.Dir(sub), 0o700)
	e.spend(sub, 2.5) // the subagent's base is $1, its ceiling 3
	if out := e.call("main", "a1"); out != "" {
		t.Fatalf("subagent within its extensions refused: %q", out)
	}
	e.spend(sub, 1)
	if out := e.call("main", "a1"); !strings.Contains(out, "Subagent budget used up") {
		t.Errorf("subagent over its ceiling: %q", out)
	}
	if out := e.call("main", ""); out != "" {
		t.Errorf("the session itself refused: %q", out)
	}
	if out := e.call("control", "a1"); !strings.Contains(out, "Subagent budget used up") {
		t.Errorf("a control session's subagent is not limited: %q", out)
	}
}

func TestKindDefaults(t *testing.T) {
	c := &Config{Kinds: map[string]Kind{"main": {SessionPct: 25, MaxAgents: 4}}}
	c.applyDefaults()
	if c.Kinds["main"].BaseProPct != 25 || c.Kinds["worker"].BaseProPct != 6.25 || !c.Kinds["control"].Control ||
		c.Kinds["control"].BaseProPct != 0 || c.Kinds["control"].MaxAgents != 2 || c.ProUSDPerPct != defaultProUSDPerPct {
		t.Errorf("kinds %+v pro %v", c.Kinds, c.ProUSDPerPct)
	}
	if reservePct(Account{USDPerPct: 0.742}) != 5 || reservePct(Account{USDPerPct: 0.158}) != 10 || reservePct(Account{ReservePct: 3}) != 3 {
		t.Error("reserve defaults")
	}
}

func TestTranscriptAgent(t *testing.T) {
	if transcriptAgent("/a/s1/subagents/agent-abc.jsonl") != "abc" || transcriptAgent("/a/p/s1.jsonl") != "" {
		t.Error("transcriptAgent")
	}
}
