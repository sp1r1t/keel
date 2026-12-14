package main

// keel happier install points the Happier daemon's default Claude at keel-claude-auto (see
// happier_auto.go), with a systemd drop-in for the daemon's user service.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const happierHelp = `keel happier - keep Keel sessions in their sandbox when Happier restarts them

Usage:
  keel happier              show whether the Happier daemon starts Claude through Keel
  keel happier install      make it do so
  keel happier remove       undo install

Happier does not keep a session's environment or launch profile when it restarts a stopped
session, for example when you write to it in the app: it starts its default Claude. For a
session Keel ran in a sandbox that was plain claude on the host, outside the sandbox and the
budget.

install sets HAPPIER_CLAUDE_PATH=~/.local/bin/keel-claude-auto in the daemon's systemd user
service (a drop-in, keel.conf). keel-claude-auto runs a session keel-claude started in its
sandbox again, with its account, kind and profile; every other session runs the host's claude
unchanged. A launch profile that sets HAPPIER_CLAUDE_PATH itself still decides for its sessions.
The daemon reads the setting when it starts: restart it afterwards.
`

const happierDropIn = `# Written by keel happier install. Happier starts Claude through keel-claude-auto: sessions
# Keel ran in a sandbox run there again when Happier restarts them; every other session runs
# the host's claude unchanged. keel happier remove deletes this file.
[Service]
Environment=HAPPIER_CLAUDE_PATH=%s
`

func happierCommand(args []string) error {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Print(happierHelp)
		return nil
	}
	units, err := happierUnits()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		for _, u := range units {
			state := "starts Claude as Happier would"
			if b, err := os.ReadFile(happierDropInPath(u)); err == nil {
				state = "starts Claude through " + strings.TrimSpace(strings.TrimPrefix(lastLine(string(b)), "Environment=HAPPIER_CLAUDE_PATH="))
			}
			fmt.Printf("%s: %s\n", u, state)
		}
		return nil
	}
	switch args[0] {
	case "install":
		link, err := keelClaudeAutoLink()
		if err != nil {
			return err
		}
		for _, u := range units {
			p := happierDropInPath(u)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, []byte(fmt.Sprintf(happierDropIn, link)), 0o644); err != nil {
				return err
			}
			fmt.Printf("wrote %s\n", tilde(p))
		}
	case "remove":
		for _, u := range units {
			p := happierDropInPath(u)
			if err := os.Remove(p); err == nil {
				fmt.Printf("removed %s\n", tilde(p))
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	default:
		return fmt.Errorf("unknown happier command %q (see keel happier --help)", args[0])
	}
	if out, err := exec.Command("systemctl", "--user", "daemon-reload").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl --user daemon-reload: %v: %s", err, strings.TrimSpace(string(out)))
	}
	fmt.Printf("restart the daemon to apply it: systemctl --user restart %s\n", strings.Join(units, " "))
	return nil
}

// happierUnits are the Happier daemon's systemd user services, for example
// happier-daemon.default.service.
func happierUnits() ([]string, error) {
	files, _ := filepath.Glob(filepath.Join(systemdUserDir(), "happier-daemon.*.service"))
	var units []string
	for _, f := range files {
		units = append(units, filepath.Base(f))
	}
	if len(units) == 0 {
		return nil, fmt.Errorf("no Happier daemon service in %s: is the daemon installed as a service (happier daemon install)?", tilde(systemdUserDir()))
	}
	return units, nil
}

func systemdUserDir() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "systemd", "user")
	}
	return filepath.Join(home(), ".config", "systemd", "user")
}

func happierDropInPath(unit string) string {
	return filepath.Join(systemdUserDir(), unit+".d", "keel.conf")
}

// keelClaudeAutoLink is the keel-claude-auto link beside keel-claude, created if missing.
func keelClaudeAutoLink() (string, error) {
	claude, err := keelClaudePath()
	if err != nil {
		return "", err
	}
	link := filepath.Join(filepath.Dir(claude), "keel-claude-auto")
	if _, err := os.Stat(link); err == nil {
		return link, nil
	}
	target, err := filepath.EvalSymlinks(claude)
	if err != nil {
		return "", err
	}
	return link, os.Symlink(target, link)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}
