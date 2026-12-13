package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentArgs(t *testing.T) {
	mcp := `{"mcpServers":{"happier":{"command":"/h/happier-js-runtime","args":["bridge.mjs","--url","http://127.0.0.1:33915/"],"env":{"X":"y"}},"other":{"command":"/usr/bin/thing"}}}`
	var routed string
	out, notes, err := agentArgs([]string{"--output-format", "stream-json", "--debug-file", "/h/log", "--mcp-config", mcp, "--debug-file=/x", "--model", "m"},
		func(target string) (string, error) { routed = target; return "http://broker/v1/mcp/r1", nil })
	if err != nil {
		t.Fatal(err)
	}
	if routed != "http://127.0.0.1:33915/" {
		t.Errorf("routed %q", routed)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "other") {
		t.Errorf("notes %q", notes)
	}
	want := []string{"--output-format", "stream-json", "--mcp-config", "", "--model", "m"}
	if len(out) != len(want) {
		t.Fatalf("out %q", out)
	}
	for i := range want {
		if i != 3 && out[i] != want[i] {
			t.Errorf("out[%d] = %q, want %q", i, out[i], want[i])
		}
	}
	var cfg map[string]map[string]map[string]any
	json.Unmarshal([]byte(out[3]), &cfg)
	h := cfg["mcpServers"]["happier"]
	if h["type"] != "http" || h["url"] != "http://broker/v1/mcp/r1" || len(cfg["mcpServers"]) != 1 {
		t.Errorf("mcp config %s", out[3])
	}
	// Only other servers: the flag is dropped entirely.
	out, _, _ = agentArgs([]string{"--mcp-config", `{"mcpServers":{"x":{"command":"c"}}}`, "-p"}, nil)
	if strings.Join(out, " ") != "-p" {
		t.Errorf("out %q", out)
	}
	// A happier server that does not point at a local port is not routed.
	_, notes, _ = agentArgs([]string{"--mcp-config", `{"mcpServers":{"happier":{"type":"http","url":"http://10.0.0.5:80/"}}}`}, nil)
	if len(notes) != 1 {
		t.Errorf("remote happier url should be left out: %q", notes)
	}
}

func TestMCPTarget(t *testing.T) {
	for target, ok := range map[string]bool{
		"http://127.0.0.1:33915/": true, "http://[::1]:5/": true,
		"http://10.37.0.100:3005/": false, "https://127.0.0.1:1/": false, "http://u:p@127.0.0.1:1/": false, "file:///etc/passwd": false,
	} {
		if err := checkMCPTarget(target); (err == nil) != ok {
			t.Errorf("checkMCPTarget(%q) = %v", target, err)
		}
	}
}

// TestMCPProxy sends a whole exchange through the broker handler to a fake Happier server.
func TestMCPProxy(t *testing.T) {
	tools := `{"result":{"tools":[{"name":"change_title"},{"name":"action_execute"},{"name":"session_goal_get"}]},"jsonrpc":"2.0","id":2}`
	var calls []string
	happier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m rpcMessage
		json.Unmarshal(b, &m)
		calls = append(calls, m.Method+" "+m.Params.Name)
		if r.Header.Get("Authorization") != "" {
			t.Error("the sandbox token reached Happier")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Mcp-Session-Id", "s1")
		switch m.Method {
		case "initialize":
			io.WriteString(w, "event: message\ndata: {\"result\":{\"capabilities\":{\"resources\":{},\"tools\":{}}},\"jsonrpc\":\"2.0\",\"id\":1}\n\n")
		case "tools/list":
			io.WriteString(w, "event: message\ndata: "+tools+"\n\n")
		default:
			io.WriteString(w, "event: message\ndata: {\"result\":{\"content\":[]},\"jsonrpc\":\"2.0\",\"id\":3}\n\n")
		}
	}))
	defer happier.Close()

	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("KEEL_BROKER_CONFIG", filepath.Join(dir, "broker.json"))
	t.Setenv("KEEL_BROKER_REGISTRY", filepath.Join(dir, "reg.json"))
	os.WriteFile(filepath.Join(dir, "broker.json"), []byte(`{"listen":"127.0.0.1:7777"}`), 0o600)
	reg, _ := json.Marshal(Registry{Sandboxes: map[string]*Sandbox{
		"sb1": {TokenSHA256: tokenHash("tok1")}, "sb2": {TokenSHA256: tokenHash("tok2")}}})
	os.WriteFile(filepath.Join(dir, "reg.json"), reg, 0o600)
	route, err := addMCPRoute("sb1", happier.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/mcp/{route}", handleMCP)
	broker := httptest.NewServer(mux)
	defer broker.Close()

	send := func(token, body string) (int, string) {
		req, _ := http.NewRequest("POST", broker.URL+"/v1/mcp/"+route, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, _ := send("tok2", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); code != http.StatusNotFound {
		t.Errorf("another sandbox's token: status %d, want 404", code)
	}
	if code, _ := send("nope", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); code != http.StatusForbidden {
		t.Errorf("unknown token: status %d, want 403", code)
	}
	// Without a token (Cursor), the route alone identifies the sandbox; the filter still applies.
	if _, body := send("", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"action_execute"}}`); !strings.Contains(body, "not available in a sandbox") {
		t.Errorf("tokenless action_execute not refused: %s", body)
	}
	req, _ := http.NewRequest("POST", broker.URL+"/v1/mcp/0123456789abcdef0123456789abcdef", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown route without token: %v %v", resp, err)
	}
	if _, body := send("tok1", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); strings.Contains(body, "resources") || !strings.Contains(body, `"tools"`) {
		t.Errorf("initialize: %s", body)
	}
	_, body := send("tok1", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if !strings.Contains(body, "change_title") || !strings.Contains(body, "session_goal_get") || strings.Contains(body, "action_execute") {
		t.Errorf("tools/list not filtered: %s", body)
	}
	if _, body := send("tok1", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"action_execute"}}`); !strings.Contains(body, "not available in a sandbox") {
		t.Errorf("action_execute not refused: %s", body)
	}
	if _, body := send("tok1", `{"jsonrpc":"2.0","id":4,"method":"resources/list"}`); !strings.Contains(body, "not available") {
		t.Errorf("resources/list not refused: %s", body)
	}
	if _, body := send("tok1", `[{"jsonrpc":"2.0","id":5,"method":"tools/list"}]`); !strings.Contains(body, "batches") {
		t.Errorf("batch not refused: %s", body)
	}
	if _, body := send("tok1", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"change_title"}}`); !strings.Contains(body, `"content"`) {
		t.Errorf("change_title not passed: %s", body)
	}
	if got := strings.Join(calls, ","); got != "initialize ,tools/list ,tools/call change_title" {
		t.Errorf("Happier saw %q", got)
	}
	// A route whose Happier session has ended is removed.
	happier.Close()
	if code, _ := send("tok1", `{"jsonrpc":"2.0","id":6,"method":"ping"}`); code != http.StatusBadGateway {
		t.Errorf("ended session: status %d", code)
	}
	if _, err := loadMCPRoute(route); err == nil {
		t.Error("route of an ended session was kept")
	}
}

func TestMirrorTranscripts(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	proj := filepath.Join(src, "-home-u-p")
	os.MkdirAll(filepath.Join(proj, "s1", "subagents"), 0o755)
	os.WriteFile(filepath.Join(proj, "s1.jsonl"), []byte("{\"uuid\":\"a\"}\n"), 0o644)
	os.WriteFile(filepath.Join(proj, "s1", "subagents", "a1.jsonl"), []byte("x\n"), 0o644)
	secret := filepath.Join(t.TempDir(), "id_key")
	os.WriteFile(secret, []byte("SECRET"), 0o600)
	os.Symlink(secret, filepath.Join(proj, "evil.jsonl"))
	os.MkdirAll(filepath.Join(dst, "-home-u-p"), 0o755)
	os.WriteFile(filepath.Join(dst, "-home-u-p", "s2.jsonl"), []byte("host"), 0o644)
	os.WriteFile(filepath.Join(proj, "s2.jsonl"), []byte("sandbox"), 0o644)

	mirrorTranscripts(src, dst)

	f, _ := os.OpenFile(filepath.Join(proj, "s1.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("{\"uuid\":\"b\"}\n")
	f.Close()
	if b, _ := os.ReadFile(filepath.Join(dst, "-home-u-p", "s1.jsonl")); string(b) != "{\"uuid\":\"a\"}\n{\"uuid\":\"b\"}\n" {
		t.Errorf("mirrored transcript = %q, want both lines", b)
	}
	if _, err := os.Stat(filepath.Join(dst, "-home-u-p", "s1", "subagents", "a1.jsonl")); err != nil {
		t.Errorf("subagent transcript not mirrored: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "-home-u-p", "evil.jsonl")); err == nil {
		t.Error("a symbolic link was mirrored")
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "-home-u-p", "s2.jsonl")); string(b) != "host" {
		t.Errorf("host file was replaced: %q", b)
	}
	// The agent swaps its transcript for a link to a host file: the mirror keeps the old contents.
	os.Remove(filepath.Join(proj, "s1.jsonl"))
	os.Symlink(secret, filepath.Join(proj, "s1.jsonl"))
	mirrorTranscripts(src, dst)
	if b, _ := os.ReadFile(filepath.Join(dst, "-home-u-p", "s1.jsonl")); strings.Contains(string(b), "SECRET") {
		t.Error("the mirror followed a swapped-in link")
	}
}

func TestRewriteACP(t *testing.T) {
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}
{"jsonrpc":"2.0","id":12345678901234,"method":"session/new","params":{"cwd":"/p","mcpServers":[{"name":"happier","command":"/h/node","args":["bridge.mjs","--url","http://127.0.0.1:41000/"],"env":[]},{"name":"other","command":"/usr/bin/x","args":[],"env":[]}]}}
{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"prompt":[{"type":"text","text":"mention \"mcpServers\" here"}]}}
`
	in += `{"jsonrpc":"2.0","id":2,"method":"authenticate","params":{"methodId":"cursor_login"}}
`
	var routed []string
	var out, replies bytes.Buffer
	err := rewriteACP(strings.NewReader(in), &out, &lineWriter{w: &replies}, func(target string) (string, error) {
		routed = append(routed, target)
		return "http://broker/v1/mcp/r1", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines: %q", out.String())
	}
	if lines[0] != strings.Split(in, "\n")[0] || lines[2] != strings.Split(in, "\n")[2] {
		t.Errorf("other messages changed:\n%s", out.String())
	}
	var m struct {
		ID     json.Number `json:"id"`
		Params struct {
			Cwd        string           `json:"cwd"`
			MCPServers []map[string]any `json:"mcpServers"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &m); err != nil {
		t.Fatal(err)
	}
	if m.ID != "12345678901234" || m.Params.Cwd != "/p" {
		t.Errorf("session/new changed: %s", lines[1])
	}
	if len(m.Params.MCPServers) != 1 || m.Params.MCPServers[0]["type"] != "http" || m.Params.MCPServers[0]["url"] != "http://broker/v1/mcp/r1" {
		t.Errorf("mcpServers: %s", lines[1])
	}
	if replies.String() != `{"id":2,"jsonrpc":"2.0","result":{}}`+"\n" {
		t.Errorf("authenticate answered %q", replies.String())
	}
	if strings.Join(routed, ",") != "http://127.0.0.1:41000/" {
		t.Errorf("routed %q", routed)
	}
}

func TestCursorConfig(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "cli-config.json"), []byte(`{"version":1,"network":{"other":2}}`), 0o600)
	if err := cursorConfig(dir); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "cli-config.json"))
	var cfg map[string]any
	json.Unmarshal(b, &cfg)
	n, _ := cfg["network"].(map[string]any)
	if n["useHttp1ForAgent"] != true || n["other"] != 2.0 || cfg["version"] != 1.0 {
		t.Errorf("config %s", b)
	}
}

func TestACPErrorAgent(t *testing.T) {
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}
{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/p","mcpServers":[]}}
{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"sessionId":"keel-error","prompt":[]}}
`)
	var out bytes.Buffer
	acpErrorAgent(in, &out, errors.New("sandbox too old"))
	got := out.String()
	for _, want := range []string{`"id":1,"jsonrpc":"2.0","result":{"agentCapabilities"`, `"sessionId":"keel-error"`, `agent_message_chunk`, `sandbox too old`, `"stopReason":"end_turn"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}

func TestAgentArgsSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "session-hook-1.overlay.json")
	os.WriteFile(p, []byte(`{"permissions":{"allow":["mcp__happier__change_title"]},"skipDangerousModePermissionPrompt":true,"hooks":{"SessionStart":[]}}`), 0o600)
	out, notes, err := agentArgs([]string{"--settings", p, "--settings=" + `{"a":1}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 4 || out[0] != "--settings" || strings.Contains(out[1], "hooks") || !strings.Contains(out[1], "mcp__happier__change_title") || !strings.Contains(out[1], "skipDangerousModePermissionPrompt") || out[3] != `{"a":1}` {
		t.Errorf("args %q", out)
	}
	if len(notes) != 1 {
		t.Errorf("notes %q", notes)
	}
	if _, _, err := agentArgs([]string{"--settings", "/no/such/file"}, nil); err == nil {
		t.Error("a missing settings file passed")
	}
}
