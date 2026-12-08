package main

// Codex in a sandbox. The ChatGPT login stays on the host: the provider keel-agent-codex
// holds the access token, the sandbox gets a placeholder in KEEL_CODEX_TOKEN, and the proxy
// puts the token into Codex's requests to OpenAI. (Not CODEX_ACCESS_TOKEN: Codex reads that
// variable itself, as an agent identity.)
//
// The access token lasts about ten days. Codex refreshes it with the refresh token, which the
// sandbox must not have, so Keel refreshes it on the host before it runs out and writes the
// new tokens back to the host's auth.json, as Codex itself would.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const codexProfileID = "keel-codex"
const codexProviderName = "keel-agent-codex"

// codexRefreshBefore is how long before it runs out the access token is refreshed.
const codexRefreshBefore = 4 * 24 * time.Hour

var codexTokenURL = "https://auth.openai.com/oauth/token"

func codexReleasesDir() string {
	return filepath.Join(home(), ".codex", "packages", "standalone", "releases")
}

// codexBinGlob matches the codex binary of every installed release.
func codexBinGlob() string { return filepath.Join(codexReleasesDir(), "*", "bin", "codex") }

func codexProfile() string {
	return `# Keel: the ChatGPT login of the Codex CLI (access token of the host's codex login).
id: keel-codex
display_name: Codex ChatGPT login (Keel)
description: ChatGPT access token for the Codex CLI
category: agent
inference_capable: false
credentials:
  - name: access_token
    description: ChatGPT access token
    env_vars: [KEEL_CODEX_TOKEN]
    required: true
    auth_style: bearer
    header_name: authorization
endpoints:
  - { host: chatgpt.com, port: 443, protocol: rest, access: read-write, enforcement: enforce }
  - { host: api.openai.com, port: 443, protocol: rest, access: read-write, enforcement: enforce }
binaries: [` + yamlString(codexBinGlob()) + "]\n"
}

func codexHostHome() string {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return expandHome(d)
	}
	return filepath.Join(home(), ".codex")
}

type codexTokens struct {
	IDToken      string `json:"id_token"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	AccountID    string `json:"account_id"`
}

// jwtClaims decodes the claims of a JWT without checking its signature.
func jwtClaims(token string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("not a JWT")
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil, err
	}
	var c map[string]any
	return c, json.Unmarshal(b, &c)
}

func jwtExpiry(token string) time.Time {
	c, err := jwtClaims(token)
	if err != nil {
		return time.Time{}
	}
	if exp, ok := c["exp"].(float64); ok {
		return time.Unix(int64(exp), 0)
	}
	return time.Time{}
}

// readCodexAuth reads the host's auth.json, keeping all its fields for writing it back.
func readCodexAuth(path string) (map[string]any, codexTokens, error) {
	var t codexTokens
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, t, fmt.Errorf("no Codex login on this machine (run codex login): %w", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, t, fmt.Errorf("%s: %w", tilde(path), err)
	}
	if raw["auth_mode"] != "chatgpt" {
		return nil, t, fmt.Errorf("the Codex login in %s is not a ChatGPT login; Keel supports only those", tilde(path))
	}
	tb, _ := json.Marshal(raw["tokens"])
	json.Unmarshal(tb, &t)
	if t.AccessToken == "" || t.RefreshToken == "" {
		return nil, t, fmt.Errorf("the Codex login in %s has no tokens (run codex login)", tilde(path))
	}
	return raw, t, nil
}

// codexLogin returns the host's Codex tokens, refreshing them first when the access token
// runs out soon. It holds Codex's own lock file (auth.json.lock, an flock, which Codex takes
// when it refreshes) and re-reads the file under it, so Keel and Codex on the host do not
// both spend the same refresh token.
func codexLogin() (codexTokens, error) {
	path := filepath.Join(codexHostHome(), "auth.json")
	_, t, err := readCodexAuth(path)
	if err != nil || time.Until(jwtExpiry(t.AccessToken)) > codexRefreshBefore {
		return t, err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return t, err
	}
	defer lock.Close()
	prog.Step("refreshing the Codex login")
	syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
	raw, t, err := readCodexAuth(path)
	if err != nil || time.Until(jwtExpiry(t.AccessToken)) > codexRefreshBefore {
		return t, err
	}
	fresh, err := refreshCodexTokens(t)
	if err != nil {
		if time.Now().Before(jwtExpiry(t.AccessToken)) {
			prog.Log("warning: could not refresh the Codex login (%v); using the current one until it runs out", err)
			return t, nil
		}
		return t, fmt.Errorf("refreshing the Codex login: %w (run codex login)", err)
	}
	tokens, _ := raw["tokens"].(map[string]any)
	tokens["id_token"], tokens["access_token"], tokens["refresh_token"] = fresh.IDToken, fresh.AccessToken, fresh.RefreshToken
	raw["last_refresh"] = time.Now().UTC().Format(time.RFC3339Nano)
	b, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return t, err
	}
	if err := writeFileAtomic(path, b, 0o600); err != nil {
		return t, fmt.Errorf("saving the refreshed Codex login: %w", err)
	}
	fresh.AccountID = t.AccountID
	return fresh, nil
}

// refreshCodexTokens asks OpenAI for new tokens, as Codex does. Fields missing in the
// answer keep their old value.
func refreshCodexTokens(t codexTokens) (codexTokens, error) {
	c, err := jwtClaims(t.AccessToken)
	if err != nil {
		return t, err
	}
	clientID, _ := c["client_id"].(string)
	if clientID == "" {
		return t, errors.New("the access token names no client")
	}
	body, _ := json.Marshal(map[string]string{
		"client_id": clientID, "grant_type": "refresh_token", "refresh_token": t.RefreshToken, "scope": "openid profile email",
	})
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Post(codexTokenURL, "application/json", bytes.NewReader(body))
	if err != nil {
		return t, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error any `json:"error"`
		}
		json.Unmarshal(b, &e)
		return t, fmt.Errorf("status %d %v", resp.StatusCode, e.Error)
	}
	var r codexTokens
	if err := json.Unmarshal(b, &r); err != nil || r.AccessToken == "" {
		return t, fmt.Errorf("unexpected answer from %s", codexTokenURL)
	}
	if r.IDToken == "" {
		r.IDToken = t.IDToken
	}
	if r.RefreshToken == "" {
		r.RefreshToken = t.RefreshToken
	}
	return r, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".keel-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// useCodexLogin stores the access token in the provider (when it changed) and attaches it.
// Sessions already running get the new token too: the proxy looks it up on every request.
func useCodexLogin(sandbox string, t codexTokens) error {
	stamp := filepath.Join(home(), ".local", "state", "keel", "codex-login.sha256")
	if old, _ := os.ReadFile(stamp); string(old) != tokenHash(t.AccessToken) {
		if _, err := openshellQuiet("profile", "describe", codexProfileID); err != nil {
			if err := importProfile(codexProfileID, codexProfile()); err != nil {
				return err
			}
		}
		args := []string{"provider", "create", "--name", codexProviderName, "--type", codexProfileID, "--credential", "KEEL_CODEX_TOKEN"}
		if _, err := openshellQuiet("provider", "get", codexProviderName); err == nil {
			args = []string{"provider", "update", codexProviderName, "--credential", "KEEL_CODEX_TOKEN"}
		}
		cmd := exec.Command("openshell", args...)
		cmd.Env = append(os.Environ(), "KEEL_CODEX_TOKEN="+t.AccessToken)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("storing the Codex login in OpenShell provider %s: %v: %s", codexProviderName, err, strings.TrimSpace(string(out)))
		}
		os.MkdirAll(filepath.Dir(stamp), 0o700)
		os.WriteFile(stamp, []byte(tokenHash(t.AccessToken)), 0o600)
	}
	return attachProvider(sandbox, codexProviderName, "the Codex login")
}

// attachProvider attaches a provider to the sandbox unless it already is.
func attachProvider(sandbox, provider, what string) error {
	prog.Quick("checking %s", what)
	out, err := openshellQuiet("sandbox", "provider", "list", sandbox)
	if err != nil {
		return fmt.Errorf("listing the providers of %s: %v: %s", sandbox, err, strings.TrimSpace(string(out)))
	}
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == provider {
			return nil
		}
	}
	prog.Step("attaching %s (takes up to 10 s)", what)
	if out, err := openshellQuiet("sandbox", "provider", "attach", sandbox, provider, "--wait", "--timeout", "60"); err != nil {
		return fmt.Errorf("attaching %s: %v: %s", provider, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// codexSandboxHome writes the sandbox's Codex home: settings, and a login whose access
// token is a marker that the start command replaces with the sandbox's placeholder. The
// refresh token is not there, and the id token, which Codex only reads, has no valid
// signature, so neither can be used outside.
func codexSandboxHome(dir string, t codexTokens) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	id := t.IDToken
	if i := strings.LastIndexByte(id, '.'); i > 0 {
		id = id[:i] + ".keel"
	}
	auth := map[string]any{
		"auth_mode":      "chatgpt",
		"OPENAI_API_KEY": nil,
		"tokens": map[string]any{
			"id_token": id, "access_token": codexTokenMarker, "refresh_token": "keel-refreshes-on-the-host", "account_id": t.AccountID,
		},
		// Codex refreshes a login older than eight days; Keel keeps it fresh instead.
		"last_refresh": time.Now().UTC().Format(time.RFC3339Nano),
	}
	b, _ := json.MarshalIndent(auth, "", "  ")
	if err := writeFileAtomic(filepath.Join(dir, "auth.json.keel"), b, 0o600); err != nil {
		return err
	}
	config := filepath.Join(dir, "config.toml")
	if _, err := os.Stat(config); err == nil {
		return nil
	}
	return os.WriteFile(config, []byte(`# Written by Keel for Codex in the sandbox. Keel does not change this file again.
# The login is in auth.json, which Keel rewrites on every start.
cli_auth_credentials_store = "file"
check_for_update_on_startup = false
`), 0o600)
}

const codexTokenMarker = "@KEEL_CODEX_TOKEN@"

const codexLoginScript = `set -e
h="$CODEX_HOME"
sed "s|` + codexTokenMarker + `|$KEEL_CODEX_TOKEN|" "$h/auth.json.keel" > "$h/auth.json.$$"
mv -f "$h/auth.json.$$" "$h/auth.json"
`

// codexStartScript puts the sandbox's placeholder into the login and runs the command.
const codexStartScript = codexLoginScript + `exec "$@"`

// codexServeScript does the same for a server that does not read its input: it runs the
// server in the background and stops it when its input ends, which is when the openshell
// connection that started it goes away (ending openshell sandbox exec does not end the
// command in the sandbox).
// (A background command reads /dev/null unless its input is given explicitly, hence fd 3.)
const codexServeScript = codexLoginScript + `exec 3<&0
"$@" < /dev/null &
pid=$!
trap 'kill $pid 2>/dev/null' TERM INT HUP
(cat <&3 > /dev/null; kill $pid 2>/dev/null) &
wait $pid`


// codexEtc writes the folder sandboxes mount read-only at /etc/codex: managed requirements
// with Keel's hook, which the agent cannot change. The hook asks the broker before every
// tool call, as Claude's does. Codex runs managed hooks from their managed_dir.
func codexEtc() (string, error) {
	dir := filepath.Join(keelDataDir(), "codex-etc")
	files := []struct {
		name, content string
		mode          os.FileMode
	}{
		{"requirements.toml", `# Written by Keel, mounted read-only at /etc/codex in sandboxes.
[hooks]
managed_dir = "/etc/codex/hooks"

[[hooks.PreToolUse]]
matcher = ""

[[hooks.PreToolUse.hooks]]
type = "command"
command = "/etc/codex/hooks/keel-hook"
timeout = 15
`, 0o644},
		{filepath.Join("hooks", "keel-hook"), "#!/bin/sh\nexec /usr/local/bin/host --hook\n", 0o755},
	}
	for _, f := range files {
		p := filepath.Join(dir, f.name)
		if b, err := os.ReadFile(p); err == nil && string(b) == f.content {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(p, []byte(f.content), f.mode); err != nil {
			return "", err
		}
		os.Chmod(p, f.mode)
	}
	return dir, nil
}
