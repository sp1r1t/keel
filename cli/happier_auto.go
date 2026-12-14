package main

// keel-claude-auto is the Claude that the Happier daemon starts for every session once
// keel happier setup has set HAPPIER_CLAUDE_PATH in the daemon's service. Happier keeps neither
// a session's --env variables nor its launch profile when it restarts a stopped session: it
// starts the default Claude in the session's folder. Without this, a session keel-claude ran
// in a sandbox came back as plain claude on the host, outside the sandbox and the budget.
//
// keel-claude-auto looks the session up by HAPPIER_SESSION_ID. A session keel-claude ran goes
// back into its sandbox with the account, kind and profile it had. Every other session, and
// every call without a session (Happier's probes), runs the host's claude unchanged. When a
// Keel session's record does not fit (another folder, an unknown profile), it fails rather
// than run on the host.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func agentClaudeAuto(args []string) error {
	rec, keel, err := findHappier(os.Getenv("HAPPIER_SESSION_ID"))
	if err != nil {
		return err
	}
	if !keel {
		return execHostClaude(args)
	}
	project, err := agentProject()
	if err != nil {
		return err
	}
	if err := restoreHappierEnv(rec, project); err != nil {
		return fmt.Errorf("%v; continue it with keel resume in a terminal", err)
	}
	return agentClaude(args)
}

// restoreHappierEnv sets the KEEL_ variables keel-claude had when it first ran the session.
func restoreHappierEnv(rec happierRecord, project string) error {
	if rec.Project != "" && rec.Project != project {
		return fmt.Errorf("Happier restarted Keel session in %s, but Keel ran it in %s", project, rec.Project)
	}
	profile := rec.Profile
	if profile == "" && sandboxName(project, "android") == rec.Sandbox {
		profile = "android" // a record from before profiles were kept
	}
	if profile == "" || sandboxName(project, profile) != rec.Sandbox {
		return fmt.Errorf("cannot tell which sandbox profile Keel ran this session with (sandbox %s)", rec.Sandbox)
	}
	acct, kind := rec.Account, rec.Kind
	if acct == "" {
		acct, kind = happierRegistryAccount(os.Getenv("HAPPIER_SESSION_ID"))
	}
	if acct == "" {
		acct = sandboxAccountName(rec.Sandbox)
	}
	os.Setenv("KEEL_PROFILE", profile)
	if acct != "" {
		os.Setenv("KEEL_ACCOUNT", acct)
	} else {
		os.Unsetenv("KEEL_ACCOUNT")
	}
	if kind != "" {
		os.Setenv("KEEL_KIND", kind)
	} else {
		os.Unsetenv("KEEL_KIND")
	}
	return nil
}

// happierRegistryAccount is the Keel account and kind the registry last saw the Happier session
// run with, for records written before they kept the account.
func happierRegistryAccount(happier string) (acct, kind string) {
	db, err := openRegistry()
	if err != nil {
		return "", ""
	}
	defer db.Close()
	var dir string
	if db.QueryRow(`SELECT account, kind FROM sessions WHERE happier_session = ? ORDER BY last_seen DESC LIMIT 1`,
		happier).Scan(&dir, &kind) != nil {
		return "", ""
	}
	return keelAccountName(dir), kind
}

// execHostClaude replaces this process with the host's claude, as Happier would have started it.
func execHostClaude(args []string) error {
	bin, err := hostClaude()
	if err != nil {
		return err
	}
	return syscall.Exec(bin, append([]string{"claude"}, args...), os.Environ())
}

// hostClaude finds claude on the PATH, skipping links to this program.
func hostClaude() (string, error) {
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, "claude")
		real, err := filepath.EvalSymlinks(p)
		if err != nil || real == self {
			continue
		}
		if fi, err := os.Stat(real); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", errors.New("claude is not on the PATH")
}
