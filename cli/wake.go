package main

// Waking (design/budgeteer.md, phase 2b): a session refused for budget writes a handoff note and
// stops. Once a minute the broker looks at the waiting sessions and, when one's account has room
// again, sends it a message through Happier on the host, which continues it. Sessions that need
// the user (their limit reached the ceiling or is fixed) and sessions Happier does not run are
// not messaged: the user gets one push notification instead.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	wakeRoomFactor = 3                // wake when this many starting limits fit in the account's room
	wakeSpacing    = 10 * time.Minute // between two wakes on one account, so the first one's use shows
	happierTimeout = 60 * time.Second
	// unclaimedAfter ends a session Happier does not run once the user has had this long since the
	// notification to resume it. A later hook call makes it running again.
	unclaimedAfter = 24 * time.Hour
)

var happierID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

func happierDir() string { return filepath.Join(stateDir(), "happier") }

// happierRecord is how keel-claude started a Happier session, kept so a restart by Happier runs
// it the same way (see keel-claude-auto in happier_auto.go).
type happierRecord struct {
	Sandbox string `json:"-"`
	Project string `json:"project"`
	Account string `json:"account"`
	Kind    string `json:"kind,omitempty"`
	Profile string `json:"profile"`
}

// registerHappier records that sandbox runs the Happier session id, so the broker accepts the ID
// from that sandbox's hook calls, and how the session was started.
func registerHappier(sandbox, id string, rec happierRecord) error {
	if !happierID.MatchString(id) {
		return fmt.Errorf("unexpected Happier session ID %q", id)
	}
	dir := filepath.Join(happierDir(), sandbox)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, id), b, 0o600)
}

// findHappier returns the record of a Happier session keel-claude started; ok is false when
// Keel never ran it. Records of Keel before 14 December 2026 are empty and give only the sandbox.
func findHappier(id string) (rec happierRecord, ok bool, err error) {
	if !happierID.MatchString(id) {
		return rec, false, nil
	}
	files, err := filepath.Glob(filepath.Join(happierDir(), "*", id))
	if err != nil || len(files) == 0 {
		return rec, false, err
	}
	if len(files) > 1 {
		return rec, true, fmt.Errorf("Happier session %s is registered for several sandboxes", id)
	}
	b, err := os.ReadFile(files[0])
	if err != nil {
		return rec, true, err
	}
	if len(strings.TrimSpace(string(b))) > 0 {
		if err := json.Unmarshal(b, &rec); err != nil {
			return rec, true, fmt.Errorf("record of Happier session %s: %v", id, err)
		}
	}
	rec.Sandbox = filepath.Base(filepath.Dir(files[0]))
	return rec, true, nil
}

// happierRegistered reports whether keel-claude registered the Happier session id for sandbox.
func happierRegistered(sandbox, id string) bool {
	if !happierID.MatchString(id) {
		return false
	}
	_, err := os.Stat(filepath.Join(happierDir(), sandbox, id))
	return err == nil
}

// runHappier runs the happier CLI; a variable so tests can record the calls instead.
var runHappier = func(args ...string) error {
	bin, err := exec.LookPath("happier")
	if err != nil {
		bin = filepath.Join(home(), ".happier", "bin", "happier") // the broker's service PATH may lack it
	}
	ctx, cancel := context.WithTimeout(context.Background(), happierTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("happier %s: %v: %s", args[0], err, shortBody(out))
	}
	return nil
}

var kindOrder = map[string]int{"main": 0, "worker": 1}

// waitingSessions returns the registry's waiting sessions: main before worker, then the one
// waiting longest first.
func waitingSessions() ([]RegistrySession, error) {
	db, err := openRegistry()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(registrySelect + ` WHERE state = 'waiting'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RegistrySession
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	order := func(k string) int {
		if o, ok := kindOrder[k]; ok {
			return o
		}
		return len(kindOrder)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if order(out[i].Kind) != order(out[j].Kind) {
			return order(out[i].Kind) < order(out[j].Kind)
		}
		return out[i].WaitingSince < out[j].WaitingSince
	})
	return out, rows.Err()
}

// lastWakes returns the time of each account's latest wake.
func lastWakes() map[string]int64 {
	out := map[string]int64{}
	db, err := openRegistry()
	if err != nil {
		return out
	}
	rows, err := db.Query(`SELECT account, MAX(woken_at) FROM sessions GROUP BY account`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		var t int64
		if rows.Scan(&a, &t) == nil {
			out[a] = t
		}
	}
	return out
}

// sessionNow reads a waiting session's budget state (no transcript is read): its use in the
// current window, which ages down after the refusal, and its limit now, which grows when the
// user grants more or revokes a fixed limit.
func sessionNow(c *Config, s RegistrySession, now time.Time) (used, limit float64) {
	limit = s.LimitUSD
	var st State
	b, err := os.ReadFile(filepath.Join(stateDir(), s.ID+".json"))
	if err != nil || json.Unmarshal(b, &st) != nil {
		return 0, limit
	}
	since := now.Add(-time.Duration(c.WindowHours * float64(time.Hour))).Unix()
	for _, e := range st.Entries {
		if e.TS >= since {
			used += e.Cost
		}
	}
	if st.SetPct != nil {
		return used, c.usd(*st.SetPct)
	}
	return used, s.BaseUSD*float64(1+st.Extensions) + c.usd(st.granted(now))
}

func markSession(session, set string, args ...any) {
	db, err := openRegistry()
	if err != nil {
		return
	}
	if _, err := db.Exec(`UPDATE sessions SET `+set+` WHERE id = ?`, append(args, session)...); err != nil {
		fmt.Fprintln(os.Stderr, "keel: budget registry:", err)
	}
}

func addEvent(session, typ string, usd float64, detail string, now time.Time) {
	db, err := openRegistry()
	if err != nil {
		return
	}
	_, _ = db.Exec(`INSERT INTO events (time, session, type, usd, detail) VALUES (?, ?, ?, ?, ?)`, now.Unix(), session, typ, usd, detail)
}

// notifyOnce sends the user one push notification about a waiting session.
func notifyOnce(s RegistrySession, msg string, now time.Time) {
	if s.NotifiedAt > 0 {
		return
	}
	if err := runHappier("notify", "-t", "Keel budget", "-p", msg); err != nil {
		fmt.Fprintln(os.Stderr, "keel broker:", err)
		return
	}
	markSession(s.ID, `notified_at = ?`, now.Unix())
	addEvent(s.ID, "notified", s.UsedUSD, msg, now)
}

func sessionLabel(s RegistrySession) string {
	where := filepath.Base(s.Cwd)
	if where == "." || where == "/" {
		where = s.Cwd
	}
	return fmt.Sprintf("%s session %s in %s", s.Kind, shortID(s.ID), where)
}

// wakeDue wakes the waiting sessions that have room now, at most one per account and per
// wakeSpacing, and notifies the user about the ones that need them.
func wakeDue(now time.Time) {
	c, err := loadConfig()
	if err != nil {
		return
	}
	list, err := waitingSessions()
	if err != nil {
		fmt.Fprintln(os.Stderr, "keel broker: budget registry:", err)
		return
	}
	last := lastWakes()
	done := map[string]bool{} // accounts that woke a session, or whose first in line has no room
	for _, s := range list {
		if s.Happier == "" && s.NotifiedAt > 0 && now.Sub(time.Unix(s.NotifiedAt, 0)) > unclaimedAfter {
			endSession(s, fmt.Sprintf("not resumed within %s of the notification", unclaimedAfter), now)
			continue
		}
		acct, ok := c.Accounts[s.Account]
		if !ok || acct.USDPerPct <= 0 || s.BaseUSD <= 0 {
			continue
		}
		used, limit := sessionNow(c, s, now)
		if s.Wake == wakeNeedsUser && used+s.BaseUSD > limit {
			notifyOnce(s, fmt.Sprintf("%s stopped: %s. It needs you: give it more (see keel budget status %s) and it continues within a minute, or it continues once its use ages out.",
				sessionLabel(s), s.Reason, shortID(s.ID)), now)
			continue
		}
		if done[s.Account] || now.Unix()-last[s.Account] < int64(wakeSpacing.Seconds()) {
			continue
		}
		room := accountRoom(c, s.Account, acct, now)
		if room.Pct*acct.USDPerPct < wakeRoomFactor*s.BaseUSD {
			done[s.Account] = true // strict order: a later session does not overtake the first in line
			continue
		}
		roomPro := c.proPct(room.Pct * acct.USDPerPct)
		if s.Happier == "" {
			notifyOnce(s, fmt.Sprintf("%s can continue: its account has room for about %.0f%% of a Pro window again. Happier does not run it, so resume it yourself.",
				sessionLabel(s), roomPro), now)
			continue
		}
		msg := fmt.Sprintf("Keel budget: budget is available again. The account has room for about %.0f%% of a Pro window; this session has used %.1f%% of its %.1f%% limit in the current window, and gets more as it goes while the account has room. Continue from your handoff note.",
			roomPro, c.proPct(used), c.proPct(limit))
		if err := runHappier("session", "send", s.Happier, msg); err != nil {
			if happierGone(err) {
				// Archived or deleted in Happier: nobody will continue it there, and retrying every
				// minute only fills the log. The next in line may take its place.
				endSession(s, "its Happier session "+s.Happier+" is archived or gone", now)
				continue
			}
			fmt.Fprintln(os.Stderr, "keel broker: waking", shortID(s.ID)+":", err)
			continue
		}
		markSession(s.ID, `state = 'woken', woken_at = ?`, now.Unix())
		addEvent(s.ID, "woken", used, msg, now)
		last[s.Account] = now.Unix()
		done[s.Account] = true
	}
}

// endSession stops waiting for a session: it is no longer woken or counted as waiting. A hook call
// from it later makes it running again.
func endSession(s RegistrySession, why string, now time.Time) {
	markSession(s.ID, `state = 'ended', reason = ?`, why)
	addEvent(s.ID, "ended", s.UsedUSD, why, now)
}

// happierGone says whether a happier error means the session no longer exists to be messaged.
func happierGone(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "session_archived") || strings.Contains(msg, "session_not_found") || strings.Contains(msg, "not_found")
}
