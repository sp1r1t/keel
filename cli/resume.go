package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const resumeHelp = `keel resume: continue a Claude session of a Keel sandbox

Usage:
  keel resume [--account <a>] <session> [--yes]   continue that session in its sandbox and folder
  keel resume [--account <a>] [<folder>]          pick a session in the folder's planning room
  keel resume --ids                list sandbox sessions (for shell completion)

Without --account, a session resumes on the account it last ran on, and a folder
keeps the login its sandbox has. Switching a sandbox's login ends the login of every
session still running in it, so only --account switches.

The sandbox is started or resumed first if needed. Session IDs complete in
zsh and bash, newest first, with age, folder and title.

A session idle for more than an hour has lost its prompt cache: its first
reply reads the whole conversation again at full price. keel resume shows
that cost and asks first; --yes skips the question. For long pauses, a
fresh session with a handoff note is usually cheaper.
`

type sandboxSession struct {
	id, sandbox, transcript, cwd, title string
	modified                            time.Time
}

func sandboxSessions() []sandboxSession {
	paths, _ := filepath.Glob(filepath.Join(homesRoot(), "*", "projects", "*", "*.jsonl"))
	var out []sandboxSession
	for _, p := range paths {
		rel, _ := filepath.Rel(homesRoot(), p)
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		out = append(out, sandboxSession{
			id:         strings.TrimSuffix(filepath.Base(p), ".jsonl"),
			sandbox:    strings.SplitN(rel, string(filepath.Separator), 2)[0],
			transcript: p,
			modified:   info.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].modified.After(out[j].modified) })
	return out
}

// contextSize returns the model and the prompt size in tokens of the session's last reply.
func contextSize(transcript string) (string, float64) {
	f, err := os.Open(transcript)
	if err != nil {
		return "", 0
	}
	defer f.Close()
	model, tokens := "", 0.0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		if !strings.Contains(sc.Text(), `"usage"`) {
			continue
		}
		var l line
		if json.Unmarshal(sc.Bytes(), &l) == nil && l.Type == "assistant" && l.Message.Usage != nil {
			u := l.Message.Usage
			model, tokens = l.Message.Model, u.Input+u.CacheWrite+u.CacheRead
		}
	}
	return model, tokens
}

// resumeCost warns about an expired prompt cache and asks; it returns false to stop.
func resumeCost(s sandboxSession, yes bool) bool {
	idle := time.Since(s.modified)
	if idle < time.Hour {
		return true
	}
	model, tokens := contextSize(s.transcript)
	if tokens == 0 {
		return true
	}
	msg := fmt.Sprintf("keel: this session has been idle for %s, so its prompt cache has expired.\n"+
		"      Its first reply reads the whole conversation again: about %.0fk tokens", ago(s.modified, time.Now()), tokens/1000)
	if c, err := loadConfig(); err == nil {
		if pr, ok := c.price(model); ok {
			usd := tokens / 1e6 * pr.Input * c.CacheWriteFactor
			msg += fmt.Sprintf(" (%s), about $%.2f at API prices", model, usd)
			if _, acct, ok := c.account(s.transcript); ok && acct.USDPerPct > 0 {
				msg += fmt.Sprintf(", %.1f%% of the 5-hour window", usd/acct.USDPerPct)
			}
		}
	}
	fmt.Fprintln(os.Stderr, msg+".")
	if yes {
		return true
	}
	if !isTerminal(os.Stdin) {
		fmt.Fprintln(os.Stderr, "keel: not resuming without a terminal to ask; use --yes")
		return false
	}
	fmt.Fprint(os.Stderr, "      Resume anyway? [y/N] ")
	answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(answer)), "y")
}

func keelResume(args []string) error {
	if hasHelp(args) {
		fmt.Print(resumeHelp)
		return nil
	}
	acctName, args := takeAccount(args)
	yes, ids := false, false
	var rest []string
	for _, a := range args {
		switch a {
		case "--yes", "-y":
			yes = true
		case "--ids":
			ids = true
		default:
			rest = append(rest, a)
		}
	}
	sessions := sandboxSessions()
	if ids {
		now := time.Now()
		for _, s := range sessions {
			cwd := tilde(sessionCwd(&State{}, s.transcript))
			title := displayTitle(s.transcript)
			if title == "" {
				title = "(untitled)"
			}
			fmt.Printf("%s\t%s, %s, %s\n", s.id, ago(s.modified, now), cwd, title)
		}
		return nil
	}

	// A session ID: continue it where it ran.
	if len(rest) == 1 && !strings.HasPrefix(rest[0], "-") {
		for _, s := range sessions {
			if s.id != rest[0] {
				continue
			}
			s.cwd = sessionCwd(&State{}, s.transcript)
			if s.cwd == "" {
				return fmt.Errorf("session %s has no working folder in its transcript", s.id)
			}
			bc, err := loadBrokerConfig()
			if err != nil {
				return err
			}
			// The sandbox name is derived from folder and profile; find the profile.
			profile := ""
			for p := range bc.Profiles {
				if sandboxName(s.cwd, p) == s.sandbox {
					profile = p
				}
			}
			if profile == "" {
				return fmt.Errorf("session %s ran in %s, which no profile of the broker config matches for %s", s.id, s.sandbox, s.cwd)
			}
			if !resumeCost(s, yes) {
				return nil
			}
			acct := keepAccount(acctName, func() string { return sessionAccountName(s.id) },
				func() string { return sandboxAccountName(s.sandbox) })
			login, err := sessionLogin(acct)
			if err != nil {
				return err
			}
			name, err := ensureSandbox(s.cwd, profile, false)
			if err != nil {
				return err
			}
			return execIn(name, s.cwd, login, []string{"claude", "--resume", s.id})
		}
		if info, err := os.Stat(rest[0]); err != nil || !info.IsDir() {
			return fmt.Errorf("no sandbox session %s (keel resume --ids lists them)", rest[0])
		}
	}

	// A folder (or none): Claude's own session picker in the folder's planning room.
	project, profile, _, _, err := parseStartArgs(rest, false)
	if err != nil {
		return err
	}
	acct := keepAccount(acctName, func() string { return sandboxAccountName(sandboxName(project, profile)) })
	login, err := sessionLogin(acct)
	if err != nil {
		return err
	}
	name, err := ensureSandbox(project, profile, false)
	if err != nil {
		return err
	}
	return execIn(name, project, login, []string{"claude", "--resume"})
}

// isTerminal reports whether f is a terminal (a character device alone could be /dev/null).
func isTerminal(f *os.File) bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), uintptr(ioctlGetTermios), uintptr(unsafe.Pointer(&t)))
	return errno == 0
}
