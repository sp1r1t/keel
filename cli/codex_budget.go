package main

// The token budget for Codex sessions. Codex reports its own usage limits in its
// transcript: every token_count event carries rate_limits.primary, the share of the
// 5-hour window used so far by the whole account. A session's use is how much that
// share grew while the session ran (other Codex use at the same time counts as well).

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// isCodexTranscript tells a Codex rollout file from a Claude transcript by its first line.
func isCodexTranscript(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	line, _ := bufio.NewReaderSize(f, 64<<10).ReadSlice('\n')
	return bytes.Contains(line, []byte(`"type":"session_meta"`))
}

type codexWindow struct {
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes float64 `json:"window_minutes"`
	ResetsAt      int64   `json:"resets_at"`
}

// codexUsage returns the session's share of Codex's 5-hour window, in percent, and the
// window's current state (nil if the transcript reports no usage yet).
func codexUsage(path string) (float64, *codexWindow, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	return codexUsageFrom(f)
}

func codexUsageFrom(r io.Reader) (float64, *codexWindow, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var used, first float64
	var last *codexWindow
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"token_count"`)) {
			continue
		}
		var e struct {
			Payload struct {
				Type       string `json:"type"`
				RateLimits *struct {
					Primary *codexWindow `json:"primary"`
				} `json:"rate_limits"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &e) != nil || e.Payload.Type != "token_count" || e.Payload.RateLimits == nil || e.Payload.RateLimits.Primary == nil {
			continue
		}
		w := e.Payload.RateLimits.Primary
		switch {
		case last == nil:
			first = w.UsedPercent
		case w.ResetsAt != last.ResetsAt && w.UsedPercent < last.UsedPercent:
			// A new window began: count what the old one grew by, and the new one from zero.
			used += last.UsedPercent - first
			first = 0
		}
		last = w
	}
	if last == nil {
		return 0, nil, sc.Err()
	}
	return used + last.UsedPercent - first, last, sc.Err()
}

// codexHook decides a Codex tool call: denied once the session has used its limit.
func codexHook(w io.Writer, c *Config, st *State, in HookInput, kind string, now time.Time) error {
	kn := kindName(c, kind)
	k, ok := c.Kinds[kn]
	if !ok {
		return fmt.Errorf("unknown kind %q", kn)
	}
	st.Account = "codex"
	st.Kind = kn
	if k.Control {
		return nil // the user's own session: not limited
	}
	st.LimitPct = limitPct(c, k)
	if st.SetPct != nil {
		st.LimitPct = *st.SetPct
	}
	st.Transcript = in.TranscriptPath
	used, win, err := codexUsage(in.TranscriptPath)
	if err != nil || win == nil {
		return err
	}
	if err := recordCodexWindows(in.TranscriptPath, now); err != nil {
		fmt.Fprintln(os.Stderr, "keel: recording Codex usage:", err)
	}
	limit := st.LimitPct + st.granted(now)
	if used >= limit {
		deny(w, fmt.Sprintf("Token budget used up: this session used %.1f%% of Codex's %g-hour usage window; its limit is %.1f%%. "+
			"Do not call any more tools. Reply to the user with a short handoff note: what is done, what is left, and the next step. "+
			"To give more now, end your reply with this command alone in a fenced code block, "+
			"so the user can copy it, and tell them to change 10 to the percentage points to add:\n\n```\nkeel %s %s 10\n```",
			used, win.WindowMinutes/60, limit, cmdGrant, in.SessionID))
	}
	return nil
}

var codexSessionID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// findCodexSession finds a Codex session's transcript in the sandboxes' Codex homes.
func findCodexSession(session string) string {
	if !codexSessionID.MatchString(session) {
		return ""
	}
	matches, _ := filepath.Glob(filepath.Join(homesRoot(), "*", "codex", "sessions", "*", "*", "*", "rollout-*-"+session+".jsonl"))
	if len(matches) == 0 {
		return ""
	}
	return matches[len(matches)-1]
}

func codexStatus(session, transcript string) error {
	st, unlock, err := lockState(session)
	if err != nil {
		return err
	}
	defer func() { unlock(st) }()
	used, win, err := codexUsage(transcript)
	if err != nil {
		return err
	}
	fmt.Printf("session %s (Codex)\ntranscript %s\n", session, tilde(transcript))
	if win == nil {
		fmt.Println("used    nothing reported yet")
	} else {
		fmt.Printf("used    %.1f%% of Codex's %g-hour window (the account has used %.0f%% of it; it resets at %s)\n",
			used, win.WindowMinutes/60, win.UsedPercent, time.Unix(win.ResetsAt, 0).Format("15:04"))
	}
	if st.Kind != "" {
		fmt.Printf("limit   %.1f%% (%s) + %.1f%% granted\n", st.LimitPct, st.Kind, st.granted(time.Now()))
	} else {
		fmt.Println("limit   none: the budget hook has not run for this session")
	}
	return nil
}
