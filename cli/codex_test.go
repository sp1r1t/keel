package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeJWT(claims map[string]any) string {
	b, _ := json.Marshal(claims)
	return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(b) + ".sig"
}

func TestCodexAgentArgs(t *testing.T) {
	in := []string{"app-server", "--listen", "unix:///tmp/h/private/app-server.sock",
		"-c", `shell_environment_policy.set.HAPPIER_SESSION_ID="s1"`,
		"-c", `mcp_servers.happier.command="/h/node"`,
		"-c", `mcp_servers.happier.args=["/h/bridge.mjs","--url","http://127.0.0.1:41000/"]`,
		"-c", `mcp_servers.happier.env={HAPPIER_X="1"}`,
		"-c", `mcp_servers.happier.enabled=true`,
		"-c", `mcp_servers.happier.tools.change_title.approval_mode="approve"`,
		"--config=mcp_servers.other.command=\"/usr/bin/x\"",
		"-c", `model="gpt-5"`,
	}
	var routed string
	out, notes, err := codexAgentArgs(in, func(target string) (string, error) {
		routed = target
		return "http://broker/v1/mcp/r1", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(out, " ")
	for _, want := range []string{
		"app-server --listen unix:///tmp/h/private/app-server.sock",
		`-c shell_environment_policy.set.HAPPIER_SESSION_ID="s1"`,
		`-c model="gpt-5"`,
		`-c mcp_servers.happier.url="http://broker/v1/mcp/r1"`,
		`-c mcp_servers.happier.bearer_token_env_var="KEEL_HOST_TOKEN"`,
		`-c mcp_servers.happier.enabled=true`,
		`-c mcp_servers.happier.tools.change_title.approval_mode="approve"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	for _, bad := range []string{"/h/node", "bridge.mjs", "HAPPIER_X", "other"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q left in %s", bad, got)
		}
	}
	if routed != "http://127.0.0.1:41000/" || len(notes) != 1 {
		t.Errorf("routed %q notes %q", routed, notes)
	}
}

func TestCodexRefresh(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("CODEX_HOME", filepath.Join(dir, "codex"))
	os.MkdirAll(filepath.Join(dir, "codex"), 0o700)
	soon := fakeJWT(map[string]any{"client_id": "app_test", "exp": time.Now().Add(time.Hour).Unix()})
	fresh := fakeJWT(map[string]any{"client_id": "app_test", "exp": time.Now().Add(10 * 24 * time.Hour).Unix()})
	auth := fmt.Sprintf(`{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"extra":"kept","tokens":{"id_token":"i.d.t","access_token":%q,"refresh_token":"rt1","account_id":"acc"},"last_refresh":"2026-11-30T00:00:00Z"}`, soon)
	path := filepath.Join(dir, "codex", "auth.json")
	os.WriteFile(path, []byte(auth), 0o600)

	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"rt2","id_token":"i.d.new"}`, fresh)
	}))
	defer srv.Close()
	old := codexTokenURL
	codexTokenURL = srv.URL
	defer func() { codexTokenURL = old }()

	tok, err := codexLogin()
	if err != nil {
		t.Fatal(err)
	}
	if got["client_id"] != "app_test" || got["refresh_token"] != "rt1" || got["grant_type"] != "refresh_token" {
		t.Errorf("refresh request %v", got)
	}
	if tok.AccessToken != fresh || tok.AccountID != "acc" {
		t.Errorf("tokens %+v", tok)
	}
	var saved map[string]any
	b, _ := os.ReadFile(path)
	json.Unmarshal(b, &saved)
	tokens := saved["tokens"].(map[string]any)
	if tokens["refresh_token"] != "rt2" || tokens["access_token"] != fresh || tokens["id_token"] != "i.d.new" || tokens["account_id"] != "acc" || saved["extra"] != "kept" {
		t.Errorf("saved %s", b)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	// Fresh now: no second request.
	got = nil
	if _, err := codexLogin(); err != nil || got != nil {
		t.Errorf("refreshed again: %v %v", got, err)
	}
}

func TestCodexSandboxHome(t *testing.T) {
	dir := t.TempDir()
	if err := codexSandboxHome(dir, codexTokens{IDToken: "h.p.realsig", AccessToken: "SECRET", RefreshToken: "RSECRET", AccountID: "acc"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "auth.json.keel"))
	if strings.Contains(string(b), "SECRET") || strings.Contains(string(b), "realsig") || !strings.Contains(string(b), `"h.p.keel"`) {
		t.Errorf("sandbox login %s", b)
	}
	// The start script puts the placeholder in and runs the command.
	cmd := exec.Command("sh", "-c", codexStartScript, "keel-codex", "cat", filepath.Join(dir, "auth.json"))
	cmd.Env = append(os.Environ(), "CODEX_HOME="+dir, "KEEL_CODEX_TOKEN=openshell:resolve:env:v1_x")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), `"access_token": "openshell:resolve:env:v1_x"`) {
		t.Errorf("start script: %v %s", err, out)
	}
}
