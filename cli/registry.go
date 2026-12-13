package main

// The budgeteer's registry: every session that runs Keel's budget hook, with its kind, account,
// use, limit and state, and the budget events (extensions, refusals, warnings). SQLite in Keel's
// budget state folder, out of agents' reach. The hook writes it on every call; a failure is
// logged and never decides a call.

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const registrySchema = `
CREATE TABLE IF NOT EXISTS sessions (
	id          TEXT PRIMARY KEY,
	account     TEXT NOT NULL DEFAULT '',
	kind        TEXT NOT NULL DEFAULT '',
	cwd         TEXT NOT NULL DEFAULT '',
	transcript  TEXT NOT NULL DEFAULT '',
	first_seen  INTEGER NOT NULL,
	last_seen   INTEGER NOT NULL,
	used_usd    REAL NOT NULL DEFAULT 0,
	limit_usd   REAL NOT NULL DEFAULT 0,
	extensions  INTEGER NOT NULL DEFAULT 0,
	state       TEXT NOT NULL DEFAULT 'running',
	reason      TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS events (
	time    INTEGER NOT NULL,
	session TEXT NOT NULL,
	type    TEXT NOT NULL,
	usd     REAL NOT NULL DEFAULT 0,
	detail  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS events_session ON events(session, time);
`

// idleAfter: a running session whose hook has not run for this long is shown as idle.
const idleAfter = 30 * time.Minute

type budgetEvent struct {
	Type   string
	USD    float64
	Detail string
}

var (
	registryMu sync.Mutex
	registryDB *sql.DB
	registryAt string // the path registryDB was opened at
)

func budgetRegistryPath() string { return filepath.Join(stateDir(), "registry.db") }

// openRegistry opens the registry, once per process and path.
func openRegistry() (*sql.DB, error) {
	registryMu.Lock()
	defer registryMu.Unlock()
	path := budgetRegistryPath()
	if registryDB != nil && registryAt == path {
		return registryDB, nil
	}
	if err := os.MkdirAll(stateDir(), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(registrySchema); err != nil {
		db.Close()
		return nil, err
	}
	if registryDB != nil {
		registryDB.Close()
	}
	registryDB, registryAt = db, path
	return db, nil
}

// registerHookCall writes the session's row and the call's events.
func registerHookCall(c *Config, st *State, session string, usd float64, d *decision, now time.Time) {
	if err := writeRegistry(st, session, c.usd(st.LimitPct), usd, d, now); err != nil {
		fmt.Fprintln(os.Stderr, "keel: budget registry:", err)
	}
}

func writeRegistry(st *State, session string, limitUSD, usd float64, d *decision, now time.Time) error {
	db, err := openRegistry()
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO sessions (id, account, kind, cwd, transcript, first_seen, last_seen, used_usd, limit_usd, extensions, state, reason)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET account=excluded.account, kind=excluded.kind, cwd=excluded.cwd, transcript=excluded.transcript,
			last_seen=excluded.last_seen, used_usd=excluded.used_usd, limit_usd=excluded.limit_usd, extensions=excluded.extensions,
			state=excluded.state, reason=excluded.reason`,
		session, st.Account, st.Kind, st.Cwd, st.Transcript, now.Unix(), now.Unix(), usd, limitUSD, st.Extensions, d.state, d.reason)
	if err != nil {
		return err
	}
	for _, e := range d.events {
		if _, err := tx.Exec(`INSERT INTO events (time, session, type, usd, detail) VALUES (?, ?, ?, ?, ?)`,
			now.Unix(), session, e.Type, e.USD, e.Detail); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RegistrySession is one row of the registry.
type RegistrySession struct {
	ID, Account, Kind, Cwd, State, Reason string
	FirstSeen, LastSeen                   int64
	UsedUSD, LimitUSD                     float64
	Extensions                            int
}

// shownState is the state for display: a running session whose hook went quiet is idle.
func (s RegistrySession) shownState(now time.Time) string {
	if s.State == "running" && now.Sub(time.Unix(s.LastSeen, 0)) > idleAfter {
		return "idle"
	}
	return s.State
}

// registrySessions returns the sessions seen within since, the most recent first.
func registrySessions(since time.Duration, now time.Time) ([]RegistrySession, error) {
	db, err := openRegistry()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT id, account, kind, cwd, state, reason, first_seen, last_seen, used_usd, limit_usd, extensions
		FROM sessions WHERE last_seen >= ? ORDER BY last_seen DESC`, now.Add(-since).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RegistrySession
	for rows.Next() {
		var s RegistrySession
		if err := rows.Scan(&s.ID, &s.Account, &s.Kind, &s.Cwd, &s.State, &s.Reason, &s.FirstSeen, &s.LastSeen, &s.UsedUSD, &s.LimitUSD, &s.Extensions); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// budgetSessions is keel budget sessions: the registry's sessions of the last day, one per line.
func budgetSessions() error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	now := time.Now()
	list, err := registrySessions(24*time.Hour, now)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("no sessions in the last day")
		return nil
	}
	names := map[string]string{}
	if s, err := loadAccounts(); err == nil {
		for n, a := range s.Accounts {
			names[a.ConfigDir] = n
		}
	}
	fmt.Println("Sessions of the last day (use and limit in percent of a Pro window):")
	for _, s := range list {
		acct := names[s.Account]
		if acct == "" {
			acct = tilde(s.Account)
		}
		limit := "no limit"
		if s.LimitUSD > 0 {
			limit = fmt.Sprintf("limit %.1f%%", c.proPct(s.LimitUSD))
			if s.Extensions > 0 {
				limit += fmt.Sprintf(" (%d extensions)", s.Extensions)
			}
		}
		line := fmt.Sprintf("- %s %s on %s, %s: used %.1f%%, %s, last action %s",
			shortID(s.ID), s.Kind, acct, s.shownState(now), c.proPct(s.UsedUSD), limit, age(now.Sub(time.Unix(s.LastSeen, 0))))
		if s.Reason != "" && s.shownState(now) == "waiting" {
			line += " (" + s.Reason + ")"
		}
		fmt.Println(line)
		if s.Cwd != "" {
			fmt.Println("  " + tilde(s.Cwd))
		}
	}
	return nil
}

func shortID(id string) string {
	if i := strings.IndexByte(id, '-'); i > 0 {
		return id[:i]
	}
	return id
}
