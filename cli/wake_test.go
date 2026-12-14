package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// recordHappier replaces the happier CLI for a test and returns the calls it received.
func recordHappier(t *testing.T) *[][]string {
	var calls [][]string
	old := runHappier
	runHappier = func(args ...string) error { calls = append(calls, args); return nil }
	t.Cleanup(func() { runHappier = old })
	return &calls
}

func (e *poolEnv) callAs(session, kind, happier string) string {
	in := map[string]any{"session_id": session, "transcript_path": filepath.Join(filepath.Dir(e.transcript), session+".jsonl"),
		"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}}
	os.WriteFile(in["transcript_path"].(string), nil, 0o600)
	data, _ := json.Marshal(in)
	var out strings.Builder
	if err := runHookFrom(data, &out, kind, "", happier); err != nil {
		e.t.Fatal(err)
	}
	return out.String()
}

func setUse(pct float64) {
	recordReading("x", "anthropic", Reading{Taken: time.Now().Unix(), Source: "probe",
		Windows: []MeasuredWindow{{Name: "5h", UsedPct: pct, ResetsAt: time.Now().Add(time.Hour).Unix()}}})
}

func session(t *testing.T, id string) RegistrySession {
	list, err := registrySessions(time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no session %s in %+v", id, list)
	return RegistrySession{}
}

func TestWakeWhenRoomReturns(t *testing.T) {
	e := newPoolEnv(t, poolConfig)
	calls := recordHappier(t)
	setUse(96)
	if out := e.callAs("w1", "worker", "happier-w1"); !strings.Contains(out, "reserve") {
		t.Fatalf("not refused: %q", out)
	}
	if out := e.callAs("m1", "main", "happier-m1"); !strings.Contains(out, "reserve") {
		t.Fatalf("not refused: %q", out)
	}
	if s := session(t, "m1"); s.State != "waiting" || s.Wake != wakeOnRoom || s.Happier != "happier-m1" || s.WaitingSince == 0 {
		t.Fatalf("waiting session %+v", s)
	}

	wakeDue(time.Now()) // no room yet
	if len(*calls) != 0 {
		t.Fatalf("woke without room: %v", *calls)
	}

	setUse(50)
	wakeDue(time.Now())
	if len(*calls) != 1 || (*calls)[0][0] != "session" || (*calls)[0][2] != "happier-m1" || !strings.Contains((*calls)[0][3], "Continue from your handoff note") {
		t.Fatalf("calls %v: the main session first", *calls)
	}
	if s := session(t, "m1"); s.State != "woken" || s.WokenAt == 0 {
		t.Errorf("woken session %+v", s)
	}
	wakeDue(time.Now()) // the next wake on the account waits wakeSpacing
	if len(*calls) != 1 {
		t.Errorf("woke two sessions at once: %v", *calls)
	}
	wakeDue(time.Now().Add(wakeSpacing + time.Minute))
	if len(*calls) != 2 || (*calls)[1][2] != "happier-w1" {
		t.Errorf("worker not woken after the spacing: %v", *calls)
	}

	// The woken session runs again: running, no longer waiting.
	e.callAs("m1", "main", "happier-m1")
	if s := session(t, "m1"); s.State != "running" || s.WaitingSince != 0 {
		t.Errorf("resumed session %+v", s)
	}
}

func TestNeedsUserNotifiesOnce(t *testing.T) {
	e := newPoolEnv(t, poolConfig)
	calls := recordHappier(t)
	e.spend(e.transcript, 5) // over the ceiling of 3 starting limits
	if out := e.call("main", ""); !strings.Contains(out, "ceiling") {
		t.Fatalf("not refused: %q", out)
	}
	if s := session(t, e.session); s.Wake != wakeNeedsUser {
		t.Fatalf("session %+v", s)
	}
	wakeDue(time.Now())
	wakeDue(time.Now())
	if len(*calls) != 1 || (*calls)[0][0] != "notify" || !strings.Contains(strings.Join((*calls)[0], " "), "needs you") {
		t.Fatalf("calls %v", *calls)
	}
	// The user gives it more: it is woken. (The session has no Happier ID, so it is a notification.)
	st, unlock, _ := lockState(e.session)
	st.Grants = append(st.Grants, Grant{Pct: 10, Expires: time.Now().Add(time.Hour).Unix()})
	unlock(st)
	markSession(e.session, `notified_at = 0`)
	wakeDue(time.Now())
	if len(*calls) != 2 || !strings.Contains(strings.Join((*calls)[1], " "), "can continue") {
		t.Errorf("not woken after a grant: %v", *calls)
	}
}

func TestWithoutHappierNotifies(t *testing.T) {
	e := newPoolEnv(t, poolConfig)
	calls := recordHappier(t)
	setUse(96)
	e.call("main", "")
	setUse(10)
	wakeDue(time.Now())
	if len(*calls) != 1 || (*calls)[0][0] != "notify" || !strings.Contains(strings.Join((*calls)[0], " "), "resume it yourself") {
		t.Errorf("calls %v", *calls)
	}
}

func TestHappierRegistration(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := registerHappier("k-a", "cmxkgeauu9ws1sd2zdnk0tiag", happierRecord{}); err != nil {
		t.Fatal(err)
	}
	if !happierRegistered("k-a", "cmxkgeauu9ws1sd2zdnk0tiag") || happierRegistered("k-b", "cmxkgeauu9ws1sd2zdnk0tiag") ||
		happierRegistered("k-a", "../k-b/x") || registerHappier("k-a", "a/b", happierRecord{}) == nil {
		t.Error("registration")
	}
}

func TestRegistryMigratesOldSchema(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	os.MkdirAll(stateDir(), 0o700)
	db, err := sql.Open("sqlite", budgetRegistryPath())
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`CREATE TABLE sessions (id TEXT PRIMARY KEY, account TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL DEFAULT '', cwd TEXT NOT NULL DEFAULT '',
		transcript TEXT NOT NULL DEFAULT '', first_seen INTEGER NOT NULL, last_seen INTEGER NOT NULL, used_usd REAL NOT NULL DEFAULT 0,
		limit_usd REAL NOT NULL DEFAULT 0, extensions INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL DEFAULT 'running', reason TEXT NOT NULL DEFAULT '')`)
	db.Exec(`INSERT INTO sessions (id, first_seen, last_seen) VALUES ('old', ?, ?)`, time.Now().Unix(), time.Now().Unix())
	db.Close()
	if s := session(t, "old"); s.Happier != "" || s.WokenAt != 0 {
		t.Errorf("migrated row %+v", s)
	}
}

func TestArchivedHappierSessionEnds(t *testing.T) {
	e := newPoolEnv(t, poolConfig)
	calls := recordHappier(t)
	runHappier = func(args ...string) error {
		*calls = append(*calls, args)
		if args[0] == "session" && args[2] == "happier-gone" {
			return errors.New("happier session: exit status 1: x session_archived")
		}
		return nil
	}
	setUse(96)
	e.callAs("m1", "main", "happier-gone")
	e.callAs("m2", "main", "happier-m2")
	setUse(50)
	wakeDue(time.Now())
	if s := session(t, "m1"); s.State != "ended" || !strings.Contains(s.Reason, "archived") {
		t.Errorf("archived session %+v", s)
	}
	// The next in line is woken in the same pass, and the ended one is not tried again.
	if s := session(t, "m2"); s.State != "woken" {
		t.Errorf("next in line %+v", s)
	}
	n := len(*calls)
	wakeDue(time.Now().Add(wakeSpacing + time.Minute))
	for _, c := range (*calls)[n:] {
		if strings.Contains(strings.Join(c, " "), "happier-gone") {
			t.Errorf("archived session tried again: %v", c)
		}
	}
	// Resumed after all: running again.
	e.callAs("m1", "main", "")
	if s := session(t, "m1"); s.State != "running" {
		t.Errorf("resumed session %+v", s)
	}
}

func TestUnclaimedSessionEnds(t *testing.T) {
	e := newPoolEnv(t, poolConfig)
	calls := recordHappier(t)
	setUse(96)
	e.call("main", "")
	setUse(10)
	wakeDue(time.Now())
	if len(*calls) != 1 || (*calls)[0][0] != "notify" {
		t.Fatalf("calls %v", *calls)
	}
	wakeDue(time.Now().Add(unclaimedAfter - time.Minute))
	if s := session(t, e.session); s.State != "waiting" {
		t.Errorf("ended too early: %+v", s)
	}
	wakeDue(time.Now().Add(unclaimedAfter + time.Minute))
	if s := session(t, e.session); s.State != "ended" || !strings.Contains(s.Reason, "not resumed") {
		t.Errorf("unclaimed session %+v", s)
	}
}
