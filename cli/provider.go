package main

import (
	"fmt"
	"os"
	"os/exec"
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
	f, err := os.CreateTemp("", "keel-claude-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	f.WriteString(claudeProfile)
	f.Close()
	if out, err := openshellQuiet("profile", "import", "-f", f.Name()); err != nil {
		return fmt.Errorf("importing the OpenShell profile %s: %v: %s", claudeProfileID, err, strings.TrimSpace(string(out)))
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
		if f := strings.Fields(line); len(f) > 0 && strings.HasPrefix(f[0], "keel-") {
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
	prog.Quick("%s: checking the login", sandbox)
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
		prog.Log("switching %s from account %s to %s; sessions still running there with %s lose their login",
			sandbox, strings.TrimPrefix(p, "keel-"), acct.name, strings.TrimPrefix(p, "keel-"))
		prog.Step("%s: removing the login of account %s (OpenShell applies it within about 10 s)", sandbox, strings.TrimPrefix(p, "keel-"))
		if out, err := openshellQuiet("sandbox", "provider", "detach", sandbox, p, "--wait", "--timeout", "60"); err != nil {
			return fmt.Errorf("detaching %s: %v: %s", p, err, strings.TrimSpace(string(out)))
		}
	}
	if !attached {
		prog.Step("%s: attaching the login of account %s (OpenShell applies it within about 10 s)", sandbox, acct.name)
		if out, err := openshellQuiet("sandbox", "provider", "attach", sandbox, want, "--wait", "--timeout", "60"); err != nil {
			return fmt.Errorf("attaching %s: %v: %s", want, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}
