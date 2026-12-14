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

// registryColumns are the sessions columns added after the first schema, added to an older
// registry when it is opened.
var registryColumns = []struct{ name, def string }{
	{"happier_session", "TEXT NOT NULL DEFAULT ''"},
	{"wake", "TEXT NOT NULL DEFAULT ''"},
	{"base_usd", "REAL NOT NULL DEFAULT 0"},
	{"waiting_since", "INTEGER NOT NULL DEFAULT 0"},
	{"woken_at", "INTEGER NOT NULL DEFAULT 0"},
	{"notified_at", "INTEGER NOT NULL DEFAULT 0"},
}

// migrateRegistry adds the columns an older registry lacks.
func migrateRegistry(db *sql.DB) error {
	rows, err := db.Query(`SELECT name FROM pragma_table_info('sessions')`)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		have[n] = true
	}
	rows.Close()
	for _, c := range registryColumns {
		if !have[c.name] {
			if _, err := db.Exec(`ALTER TABLE sessions ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
				return err
			}
		}
	}
	return nil
}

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
	if err := migrateRegistry(db); err != nil {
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
	// waiting_since is kept while the session stays waiting; a call that is allowed clears the
	// waiting and the notification, so a later refusal notifies again.
	_, err = tx.Exec(`INSERT INTO sessions (id, account, kind, cwd, transcript, first_seen, last_seen, used_usd, limit_usd, extensions, state, reason,
			happier_session, wake, base_usd, waiting_since)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CASE WHEN ? = 'waiting' THEN ? ELSE 0 END)
		ON CONFLICT(id) DO UPDATE SET account=excluded.account, kind=excluded.kind, cwd=excluded.cwd, transcript=excluded.transcript,
			last_seen=excluded.last_seen, used_usd=excluded.used_usd, limit_usd=excluded.limit_usd, extensions=excluded.extensions,
			state=excluded.state, reason=excluded.reason, wake=excluded.wake, base_usd=excluded.base_usd,
			happier_session=CASE WHEN excluded.happier_session != '' THEN excluded.happier_session ELSE sessions.happier_session END,
			waiting_since=CASE WHEN excluded.state != 'waiting' THEN 0 WHEN sessions.state = 'waiting' THEN sessions.waiting_since ELSE excluded.last_seen END,
			notified_at=CASE WHEN excluded.state = 'waiting' THEN sessions.notified_at ELSE 0 END`,
		session, st.Account, st.Kind, st.Cwd, st.Transcript, now.Unix(), now.Unix(), usd, limitUSD, st.Extensions, d.state, d.reason,
		d.happier, d.wake, d.base, d.state, now.Unix())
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
	Happier, Wake                         string
	BaseUSD                               float64
	WaitingSince, WokenAt, NotifiedAt     int64
}

const registrySelect = `SELECT id, account, kind, cwd, state, reason, first_seen, last_seen, used_usd, limit_usd, extensions,
	happier_session, wake, base_usd, waiting_since, woken_at, notified_at FROM sessions`

func scanSession(rows *sql.Rows) (RegistrySession, error) {
	var s RegistrySession
	err := rows.Scan(&s.ID, &s.Account, &s.Kind, &s.Cwd, &s.State, &s.Reason, &s.FirstSeen, &s.LastSeen, &s.UsedUSD, &s.LimitUSD, &s.Extensions,
		&s.Happier, &s.Wake, &s.BaseUSD, &s.WaitingSince, &s.WokenAt, &s.NotifiedAt)
	return s, err
}

// registrySession returns one session's row.
func registrySession(id string) (RegistrySession, bool) {
	db, err := openRegistry()
	if err != nil {
		return RegistrySession{}, false
	}
	rows, err := db.Query(registrySelect+` WHERE id = ?`, id)
	if err != nil {
		return RegistrySession{}, false
	}
	defer rows.Close()
	if !rows.Next() {
		return RegistrySession{}, false
	}
	s, err := scanSession(rows)
	return s, err == nil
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
	rows, err := db.Query(registrySelect+` WHERE last_seen >= ? OR woken_at >= ? ORDER BY last_seen DESC`, now.Add(-since).Unix(), now.Add(-since).Unix())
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
	var rows []groupedRow
	extended := false
	for _, s := range list {
		acct := names[s.Account]
		if acct == "" {
			acct = tilde(s.Account)
		}
		limit := "none"
		if s.LimitUSD > 0 {
			limit = pct(c.proPct(s.LimitUSD))
			if s.Extensions > 0 {
				limit += fmt.Sprintf(" +%d", s.Extensions)
				extended = true
			}
		}
		r := groupedRow{Cells: []string{shortID(s.ID), s.Kind, acct, s.shownState(now), pct(c.proPct(s.UsedUSD)),
			limit, shortAge(now.Sub(time.Unix(s.LastSeen, 0)))}}
		if s.Cwd != "" {
			r.Folder = tilde(s.Cwd)
		}
		switch {
		case s.State == "waiting" && s.Wake == wakeNeedsUser:
			r.Note = "needs you: " + s.Reason
		case s.State == "waiting":
			r.Note = "will wake: " + s.Reason
		case s.State == "woken":
			r.Note = "woken " + age(now.Sub(time.Unix(s.WokenAt, 0)))
		}
		rows = append(rows, r)
	}
	fmt.Println("Sessions of the last day, in % of a Pro window.")
	if extended {
		fmt.Println("LIMIT +n: the limit after n extensions.")
	}
	fmt.Println()
	head := []string{"ID", "KIND", "ACCT", "STATE", "USED", "LIMIT", "LAST"}
	right := []bool{false, false, false, false, true, true, true}
	for _, l := range groupedTable(head, right, rows, outputWidth()) {
		fmt.Println(l)
	}
	return nil
}

func shortID(id string) string {
	if i := strings.IndexByte(id, '-'); i > 0 {
		return id[:i]
	}
	return id
}
