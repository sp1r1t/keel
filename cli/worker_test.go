package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// A trimmed copy of what `claude -p --output-format json --json-schema` printed (Claude Code 2.1.339).
const sampleResult = `{"duration_api_ms":6066,"stop_reason":"tool_use","session_id":"899a5a6f-0ec8-4955-8116-4a97744a5b4d",
"total_cost_usd":0.00575014,"usage":{"input_tokens":6,"cache_creation_input_tokens":24710,"cache_read_input_tokens":24344,"output_tokens":598},
"permission_denials":[{"tool_name":"Bash","tool_input":{"command":"npx   jest\n --ci"}}],"terminal_reason":"completed","is_error":false,"num_turns":3,"subtype":"success",
"result":"{\"status\":\"done\",\"summary\":\"ok\"}","structured_output":{"step":"1.1","status":"done","summary":"ok","filesWritten":["a.go"]},
"type":"result","duration_ms":4200}`

func TestParseClaudeResult(t *testing.T) {
	r, err := parseClaudeResult([]byte(sampleResult))
	if err != nil {
		t.Fatal(err)
	}
	if r.SessionID != "899a5a6f-0ec8-4955-8116-4a97744a5b4d" || r.Usage.CacheRead != 24344 || r.Usage.Output != 598 || r.Turns != 3 || r.Denials != 1 || r.DurationMS != 4200 ||
		len(r.Refused) != 1 || r.Refused[0] != "Bash: npx jest --ci" {
		t.Fatalf("%+v", r)
	}
	a, err := ParseWorkerAnswer(r.Answer)
	if err != nil || a.Step != "1.1" || a.Status != "done" || len(a.FilesWritten) != 1 {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestParseClaudeResultFallsBackToResultText(t *testing.T) {
	raw := `{"is_error":false,"subtype":"success","result":"{\"step\":\"2\",\"status\":\"notDone\",\"summary\":\"s\"}","session_id":"x"}`
	r, err := parseClaudeResult([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	a, err := ParseWorkerAnswer(r.Answer)
	if err != nil || a.Status != "notDone" || a.FilesWritten == nil {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestParseClaudeResultErrors(t *testing.T) {
	cases := map[string]string{
		"not json":      `oops`,
		"error result":  `{"is_error":true,"subtype":"error_max_budget_usd","result":"budget","terminal_reason":"x"}`,
		"no object":     `{"is_error":false,"subtype":"success","result":"just words"}`,
		"error subtype": `{"is_error":false,"subtype":"error_during_execution","result":""}`,
	}
	for name, raw := range cases {
		if _, err := parseClaudeResult([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// the usage of a failed run is still reported
	r, _ := parseClaudeResult([]byte(`{"is_error":true,"subtype":"error_max_turns","usage":{"output_tokens":7},"total_cost_usd":0.5}`))
	if r == nil || r.Usage.Output != 7 || r.CostUSD != 0.5 {
		t.Fatalf("%+v", r)
	}
}

func TestParseWorkerAnswerRefusals(t *testing.T) {
	for _, bad := range []string{`{"step":"1","status":"great","summary":"s"}`, `{"step":"","status":"done","summary":"s"}`, `{"step":"1","status":"done"}`, `[]`} {
		if _, err := ParseWorkerAnswer(json.RawMessage(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestSchemaIsJSON(t *testing.T) {
	var v map[string]any
	if err := json.Unmarshal([]byte(workerAnswerSchema), &v); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(compactJSON(workerAnswerSchema), "\n") {
		t.Fatal("not compact")
	}
}

func TestClaudeArgv(t *testing.T) {
	argv := claudeArgv(WorkerSpec{Role: "worker", Prompt: "do it", Model: "sonnet", Effort: "high", MaxUSD: 2.5}, "sid")
	joined := strings.Join(argv, "\x00")
	for _, want := range []string{"claude\x00-p", "--output-format\x00json", "--json-schema", "--session-id\x00sid", "--permission-mode\x00bypassPermissions",
		"--tools=Bash,Read,Edit,Write,Grep,Glob", "--model\x00sonnet", "--effort\x00high", "--max-budget-usd\x002.5"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %q", want, argv)
		}
	}
	if i := indexOf(argv, "--system-prompt"); i < 0 || !strings.HasPrefix(argv[i+1], "You are an agent on Keel's factory floor") || !strings.Contains(argv[i+1], "You carry out ONE step") {
		t.Errorf("system prompt: base frame, then the role: %q", argv)
	}
	if c := strings.Join(claudeArgv(WorkerSpec{Role: "check", Prompt: "p"}, "s"), " "); !strings.Contains(c, "--tools=Bash,Read,Grep,Glob ") {
		t.Errorf("a check agent gets only reading tools: %s", c)
	}
	if argv[2] != "do it" {
		t.Error("the prompt must come right after -p")
	}
	if d := strings.Join(claudeArgv(WorkerSpec{Prompt: "p", DisallowedTools: []string{"Edit", "Write"}}, "s"), " "); !strings.Contains(d, "--disallowed-tools=Edit,Write") {
		t.Error(d)
	}
	plain := claudeArgv(WorkerSpec{Role: "", Prompt: "p", Schema: `{"type":"object"}`}, "s")
	if strings.Contains(strings.Join(plain, " "), "--tools=") || !strings.Contains(strings.Join(plain, " "), `{"type":"object"}`) {
		t.Errorf("%q", plain)
	}
}

func TestAgentEnv(t *testing.T) {
	env := strings.Join(agentEnv(WorkerSpec{Role: "worker", AllowedFiles: []string{"a.go", "b/*.go"}}, "/w"), " ")
	for _, want := range []string{"KEEL_BOUNDARY_ROOT=/w", "KEEL_ROLE=worker", "KEEL_ALLOWED_FILES=a.go,b/*.go", "FORCE_PROMPT_CACHING_5M=1"} {
		if !strings.Contains(env, want) {
			t.Errorf("missing %s in %s", want, env)
		}
	}
	if strings.Contains(strings.Join(agentEnv(WorkerSpec{}, "/w"), " "), "KEEL_ROLE") {
		t.Error("no role, no KEEL_ROLE")
	}
}

func TestNewUUID(t *testing.T) {
	u := newUUID()
	if len(u) != 36 || u[14] != '4' || u == newUUID() {
		t.Fatal(u)
	}
}

func TestAsAccount(t *testing.T) {
	got := asAccount("my-acct", []string{"claude", "-p", "x y"})
	want := []string{"sh", "-c", `CLAUDE_CODE_OAUTH_TOKEN="$KEEL_CLAUDE_TOKEN_MY_ACCT" exec "$@"`, "sh", "claude", "-p", "x y"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("%q", got)
	}
	if workerTokenVar("7bit") != "KEEL_CLAUDE_TOKEN_7BIT" || workerProviderName("Work") != "keel-w-work" || workerProfileID("a.b") != "keel-claude-w-a-b" {
		t.Fatal("names")
	}
	if !strings.Contains(workerProfile("work"), "env_vars: [KEEL_CLAUDE_TOKEN_WORK]") || !strings.Contains(workerProfile("work"), "id: keel-claude-w-work") {
		t.Fatal(workerProfile("work"))
	}
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

func TestClaudeArgvResume(t *testing.T) {
	argv := strings.Join(claudeArgv(WorkerSpec{Role: "worker", Prompt: "next", Resume: "abc"}, "new"), "\x00")
	if !strings.Contains(argv, "--resume\x00abc") || strings.Contains(argv, "--session-id") {
		t.Fatalf("a resumed agent continues its session and gets no new id: %q", argv)
	}
}
