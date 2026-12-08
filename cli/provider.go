package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Logins reach sandboxes as OpenShell providers: one provider per Keel account, named
// keel-<account>. The sandbox only sees a placeholder in CLAUDE_CODE_OAUTH_TOKEN; the OpenShell
// proxy puts the real token into the Authorization header of Claude Code's requests to
// Anthropic and nowhere else.

const claudeProfileID = "keel-claude"

const claudeProfile = `# Keel: a Claude subscription login (token from "claude setup-token") for Claude Code.
id: keel-claude
display_name: Claude subscription (Keel)
description: Claude Code OAuth token from claude setup-token
category: agent
inference_capable: false
credentials:
  - name: oauth_token
    description: Long-lived Claude Code OAuth token
    env_vars: [CLAUDE_CODE_OAUTH_TOKEN]
    required: true
    auth_style: bearer
    header_name: authorization
endpoints:
  - { host: api.anthropic.com, port: 443, protocol: rest, access: read-write, enforcement: enforce }
  - { host: platform.claude.com, port: 443, protocol: rest, access: read-write, enforcement: enforce }
  - { host: claude.ai, port: 443, protocol: rest, access: read-write, enforcement: enforce }
binaries: [/usr/bin/claude]
`

func providerName(account string) string { return "keel-" + account }

func openshellQuiet(args ...string) ([]byte, error) {
	return exec.Command("openshell", args...).CombinedOutput()
}

// ensureClaudeProfile imports Keel's provider profile into the gateway once.
func ensureClaudeProfile() error {
	if _, err := openshellQuiet("profile", "describe", claudeProfileID); err == nil {
		return nil
	}
	return importProfile(claudeProfileID, claudeProfile)
}

func importProfile(id, yaml string) error {
	f, err := os.CreateTemp("", "keel-profile-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	f.WriteString(yaml)
	f.Close()
	if out, err := openshellQuiet("profile", "import", "-f", f.Name()); err != nil {
		return fmt.Errorf("importing the OpenShell profile %s: %v: %s", id, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// syncProvider creates or updates an account's provider with its token. The token goes to
// openshell through the environment, never on the command line.
func syncProvider(account, token string) error {
	if err := ensureClaudeProfile(); err != nil {
		return err
	}
	name := providerName(account)
	args := []string{"provider", "create", "--name", name, "--type", claudeProfileID, "--credential", "CLAUDE_CODE_OAUTH_TOKEN"}
	if _, err := openshellQuiet("provider", "get", name); err == nil {
		args = []string{"provider", "update", name, "--credential", "CLAUDE_CODE_OAUTH_TOKEN"}
	}
	cmd := exec.Command("openshell", args...)
	cmd.Env = append(os.Environ(), "CLAUDE_CODE_OAUTH_TOKEN="+token)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("storing the login in OpenShell provider %s: %v: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// deleteProvider removes an account's provider, if there is one.
func deleteProvider(account string) {
	openshellQuiet("provider", "delete", providerName(account))
}

// attachedKeelProviders lists the keel-* providers attached to a sandbox.
func attachedKeelProviders(sandbox string) ([]string, error) {
	out, err := openshellQuiet("sandbox", "provider", "list", sandbox)
	if err != nil {
		return nil, fmt.Errorf("listing the providers of %s: %v: %s", sandbox, err, strings.TrimSpace(string(out)))
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		// keel-agent-* are the logins of other agents (Cursor), which stay attached.
		if f := strings.Fields(line); len(f) > 0 && strings.HasPrefix(f[0], "keel-") && !strings.HasPrefix(f[0], "keel-agent-") {
			names = append(names, f[0])
		}
	}
	return names, nil
}

// useAccount makes the account's provider the only Keel login attached to the sandbox.
// Switching accounts ends the login of sessions still running there with another account.
func useAccount(sandbox string, acct *sessionAccount) error {
	want := providerName(acct.name)
	if _, err := openshellQuiet("provider", "get", want); err != nil {
		if err := syncProvider(acct.name, acct.token); err != nil {
			return err
		}
	}
	prog.Quick("checking the login")
	have, err := attachedKeelProviders(sandbox)
	if err != nil {
		return err
	}
	attached := false
	for _, p := range have {
		if p == want {
			attached = true
			continue
		}
		prog.Log("switching from account %s to %s; sessions still running in %s with %s lose their login",
			strings.TrimPrefix(p, "keel-"), acct.name, sandbox, strings.TrimPrefix(p, "keel-"))
		prog.Step("removing login %s (takes up to 10 s)", strings.TrimPrefix(p, "keel-"))
		if out, err := openshellQuiet("sandbox", "provider", "detach", sandbox, p, "--wait", "--timeout", "60"); err != nil {
			return fmt.Errorf("detaching %s: %v: %s", p, err, strings.TrimSpace(string(out)))
		}
	}
	if !attached {
		prog.Step("attaching login %s (takes up to 10 s)", acct.name)
		if out, err := openshellQuiet("sandbox", "provider", "attach", sandbox, want, "--wait", "--timeout", "60"); err != nil {
			return fmt.Errorf("attaching %s: %v: %s", want, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// ---- Cursor ----

// The Cursor login reaches sandboxes the same way: the provider keel-agent-cursor holds the
// access token of the host's Cursor login, the sandbox sees a placeholder in
// CURSOR_AUTH_TOKEN, and the proxy puts the token into requests of Cursor's node binary
// to Cursor's hosts.

const cursorProfileID = "keel-cursor"
const cursorProviderName = "keel-agent-cursor"

func cursorInstallDir() string { return filepath.Join(home(), ".local", "share", "cursor-agent") }

func cursorProfile() string {
	return `# Keel: the Cursor CLI login (access token of the host's cursor-agent login).
id: keel-cursor
display_name: Cursor CLI login (Keel)
description: Cursor CLI access token
category: agent
inference_capable: false
credentials:
  - name: auth_token
    description: Cursor access token
    env_vars: [CURSOR_AUTH_TOKEN]
    required: true
    auth_style: bearer
    header_name: authorization
endpoints:
  - { host: api2.cursor.sh, port: 443, protocol: rest, access: read-write, enforcement: enforce }
  - { host: api3.cursor.sh, port: 443, protocol: rest, access: read-write, enforcement: enforce }
  - { host: repo42.cursor.sh, port: 443, protocol: rest, access: read-write, enforcement: enforce }
  - { host: api.cursor.com, port: 443, protocol: rest, access: read-write, enforcement: enforce }
  - { host: cursor.com, port: 443, protocol: rest, access: read-write, enforcement: enforce }
  - { host: www.cursor.com, port: 443, protocol: rest, access: read-write, enforcement: enforce }
binaries: [` + yamlString(cursorNodeGlob()) + "]\n"
}

// cursorNodeGlob matches the node binary of every installed Cursor CLI version, so the
// policy still fits after Cursor updates itself.
func cursorNodeGlob() string { return filepath.Join(cursorInstallDir(), "versions", "*", "node") }

// cursorToken reads the access token of the host's Cursor login.
func cursorToken() (string, error) {
	dir := os.Getenv("CURSOR_CONFIG_DIR")
	if dir == "" {
		dir = filepath.Join(home(), ".config", "cursor")
	}
	b, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		return "", fmt.Errorf("no Cursor login on this machine (run cursor-agent login): %w", err)
	}
	var a struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.Unmarshal(b, &a); err != nil || a.AccessToken == "" {
		return "", errors.New("the Cursor login has no access token (run cursor-agent login)")
	}
	return a.AccessToken, nil
}

// useCursorLogin stores the host's Cursor login in the provider, updating it when the
// host's login has changed, and attaches it to the sandbox.
func useCursorLogin(sandbox string) error {
	token, err := cursorToken()
	if err != nil {
		return err
	}
	stamp := filepath.Join(home(), ".local", "state", "keel", "cursor-login.sha256")
	if old, _ := os.ReadFile(stamp); string(old) != tokenHash(token) {
		if _, err := openshellQuiet("profile", "describe", cursorProfileID); err != nil {
			if err := importProfile(cursorProfileID, cursorProfile()); err != nil {
				return err
			}
		}
		args := []string{"provider", "create", "--name", cursorProviderName, "--type", cursorProfileID, "--credential", "CURSOR_AUTH_TOKEN"}
		if _, err := openshellQuiet("provider", "get", cursorProviderName); err == nil {
			args = []string{"provider", "update", cursorProviderName, "--credential", "CURSOR_AUTH_TOKEN"}
		}
		cmd := exec.Command("openshell", args...)
		cmd.Env = append(os.Environ(), "CURSOR_AUTH_TOKEN="+token)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("storing the Cursor login in OpenShell provider %s: %v: %s", cursorProviderName, err, strings.TrimSpace(string(out)))
		}
		os.MkdirAll(filepath.Dir(stamp), 0o700)
		os.WriteFile(stamp, []byte(tokenHash(token)), 0o600)
	}
	prog.Quick("checking the Cursor login")
	out, err := openshellQuiet("sandbox", "provider", "list", sandbox)
	if err != nil {
		return fmt.Errorf("listing the providers of %s: %v: %s", sandbox, err, strings.TrimSpace(string(out)))
	}
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == cursorProviderName {
			return nil
		}
	}
	prog.Step("attaching the Cursor login (takes up to 10 s)")
	if out, err := openshellQuiet("sandbox", "provider", "attach", sandbox, cursorProviderName, "--wait", "--timeout", "60"); err != nil {
		return fmt.Errorf("attaching %s: %v: %s", cursorProviderName, err, strings.TrimSpace(string(out)))
	}
	return nil
}
