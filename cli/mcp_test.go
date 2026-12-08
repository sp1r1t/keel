package main

import (
	"encoding/json"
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
		req.Header.Set("Authorization", "Bearer "+token)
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
