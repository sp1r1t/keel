package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const sessionsHelp = `keel sessions: list Claude Code sessions of the configured accounts

Usage:
  keel sessions [--all] [--ids] [<words>...]
  keel sessions prune [--older-than 30d] [--yes]   delete budget state of old sessions

Lists every session with usage in the usage window (default 5 hours),
grouped by project folder, newest first, with the title under each. --all also lists sessions without usage in the window.
With words, it searches all sessions, also older ones, for those whose
ID, account, project folder or title contain every word (any case):
  keel sessions gboard
  keel sessions suave translat
--ids prints only "<session>, tab, <used>, <title>" lines, for shell completion.

Columns:
  ID        start of the session ID, enough for keel budget status and grant
  ACCT      Keel account of the login (see keel accounts); * when the
            session ran in a sandbox on it
  ACTIVE    time since the last model reply (or file change, without usage)
  USED      use in the last hours, in percent of a Pro window (Claude) or of
            Codex's window
  LIMIT     limit with extensions and grants, same unit; "none" for a
            control session; "-" when the budget hook has not run for it
  AGENTS    subagents running now, when there are any

Accounts come from "accounts" in ~/.config/keel/budget.json.
`

type sessionRow struct {
	id, account, project, title string
	acctDir                     string // the account's config dir
	sandbox                     bool   // ran in a sandbox on acctDir's login
	active                      time.Time
	usedPct                     float64
	calibrated                  bool
	limit                       string
	agents                      int
}

// matches says whether every word occurs in the session's ID, account, project or title.
func (r sessionRow) matches(words []string) bool {
	hay := strings.ToLower(strings.Join([]string{r.id, r.account, r.project, r.title}, "\n"))
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// lastActivity returns the newest modification time of a session's transcripts.
func lastActivity(transcript, session string) time.Time {
	var t time.Time
	if info, err := os.Stat(transcript); err == nil {
		t = info.ModTime()
	}
	_ = filepath.WalkDir(filepath.Join(filepath.Dir(transcript), session), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			if info, err := d.Info(); err == nil && info.ModTime().After(t) {
				t = info.ModTime()
			}
		}
		return nil
	})
	return t
}

// sessionCwd returns the session's working directory, read once from its transcript.
func sessionCwd(st *State, transcript string) string {
	if st.Cwd != "" {
		return st.Cwd
	}
	f, err := os.Open(transcript)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for n := 0; n < 200 && sc.Scan(); n++ {
		var l struct {
			Cwd string `json:"cwd"`
		}
		if json.Unmarshal(sc.Bytes(), &l) == nil && l.Cwd != "" {
			st.Cwd = l.Cwd
			break
		}
	}
	return st.Cwd
}

// lastUsage returns the time of the session's newest priced reply in the window.
func lastUsage(st *State) time.Time {
	var ts int64
	for _, e := range st.Entries {
		if e.TS > ts {
			ts = e.TS
		}
	}
	if ts == 0 {
		return time.Time{}
	}
	return time.Unix(ts, 0)
}

// sessionTitle returns the newest title Claude Code wrote into the transcript, read from its end.
func sessionTitle(transcript string) string {
	f, err := os.Open(transcript)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	const tail = 512 << 10
	off := info.Size() - tail
	if off < 0 {
		off = 0
	}
	buf := make([]byte, info.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil {
		return ""
	}
	title := ""
	for _, raw := range strings.Split(string(buf), "\n") {
		if !strings.Contains(raw, `"ai-title"`) {
			continue
		}
		var l struct {
			Type  string `json:"type"`
			Title string `json:"aiTitle"`
		}
		if json.Unmarshal([]byte(raw), &l) == nil && l.Type == "ai-title" && l.Title != "" {
			title = l.Title
		}
	}
	return title
}

// firstPrompt returns the first typed prompt of a session, a fallback title.
func firstPrompt(transcript string) string {
	f, err := os.Open(transcript)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for n := 0; n < 500 && sc.Scan(); n++ {
		if !strings.Contains(sc.Text(), `"type":"user"`) {
			continue
		}
		var l struct {
			Type    string `json:"type"`
			IsMeta  bool   `json:"isMeta"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.Type != "user" || l.IsMeta {
			continue
		}
		var text string
		if json.Unmarshal(l.Message.Content, &text) != nil {
			var parts []struct {
				Type, Text string
			}
			json.Unmarshal(l.Message.Content, &parts)
			for _, p := range parts {
				if p.Type == "text" {
					text = p.Text
					break
				}
			}
		}
		text = strings.Join(strings.Fields(text), " ")
		if text != "" && !strings.HasPrefix(text, "<") {
			return text
		}
	}
	return ""
}

// displayTitle is the session's title, or its first prompt in quotes.
func displayTitle(transcript string) string {
	if t := sessionTitle(transcript); t != "" {
		return t
	}
	if p := []rune(firstPrompt(transcript)); len(p) > 0 {
		if len(p) > 60 {
			p = append(p[:59], '…')
		}
		return "“" + string(p) + "”"
	}
	return ""
}

func tilde(p string) string {
	if h := home(); h != "" && (p == h || strings.HasPrefix(p, h+string(filepath.Separator))) {
		return "~" + p[len(h):]
	}
	return p
}

func ago(t time.Time, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func sessions(args []string) error {
	if len(args) > 0 && args[0] == "prune" {
		return sessionsPrune(args[1:])
	}
	all, ids := false, false
	var words []string
	for _, a := range args {
		switch {
		case a == "--all" || a == "-a":
			all = true
		case a == "--ids":
			ids = true
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("unknown option %q (see keel sessions --help)", a)
		default:
			words = append(words, strings.ToLower(a))
		}
	}
	if len(words) > 0 {
		all = true // a search looks at every session, not only recent ones
	}
	c, err := loadConfig()
	if err != nil {
		return err
	}
	now := time.Now()
	window := time.Duration(c.WindowHours * float64(time.Hour))
	var rows []sessionRow
	// keel agent claude links sandbox transcripts into a host config dir for Happier;
	// list such sessions once, under their sandbox.
	inSandbox := map[string]bool{}
	sandboxed, _ := filepath.Glob(filepath.Join(homesRoot(), "*", "projects", "*", "*.jsonl"))
	for _, t := range sandboxed {
		inSandbox[strings.TrimSuffix(filepath.Base(t), ".jsonl")] = true
	}
	for account, acct := range c.Accounts {
		transcripts, _ := filepath.Glob(filepath.Join(account, "projects", "*", "*.jsonl"))
		// Keel agent homes: one config dir per sandbox below the account folder.
		nested, _ := filepath.Glob(filepath.Join(account, "*", "projects", "*", "*.jsonl"))
		transcripts = append(transcripts, nested...)
		for _, transcript := range transcripts {
			id := strings.TrimSuffix(filepath.Base(transcript), ".jsonl")
			if inSandbox[id] && !inside(transcript, homesRoot()) {
				continue
			}
			active := lastActivity(transcript, id)
			recent := now.Sub(active) < window
			if !recent && !all {
				continue
			}
			row := sessionRow{id: id, account: tilde(account), acctDir: account, active: active, limit: "-", title: displayTitle(transcript)}
			if recent {
				st, unlock, err := lockState(id)
				if err != nil {
					return err
				}
				usd := usage(c, st, transcript, id, now)
				if usd == 0 && !all {
					unlock(st)
					continue
				}
				if t := lastUsage(st); !t.IsZero() {
					row.active = t
				}
				cal := acct
				if a, ok := c.Accounts[st.Account]; ok && st.Account != account {
					cal = a
					row.account = tilde(st.Account) + " (sandbox)"
					row.acctDir, row.sandbox = st.Account, true
				}
				if cal.USDPerPct > 0 {
					row.usedPct, row.calibrated = c.proPct(usd), true
				}
				if k, ok := c.Kinds[st.Kind]; ok && k.Control {
					row.limit = "none"
				} else if st.Kind != "" {
					row.limit = fmt.Sprintf("%.0f%%", st.LimitPct)
				}
				row.agents = st.runningAgents(c, now)
				row.project = tilde(sessionCwd(st, transcript))
				unlock(st)
			} else {
				row.project = tilde(sessionCwd(&State{}, transcript))
			}
			rows = append(rows, row)
		}
	}
	if len(words) > 0 {
		kept := rows[:0]
		for _, r := range rows {
			if r.matches(words) {
				kept = append(kept, r)
			}
		}
		rows = kept
		if len(rows) == 0 && !ids {
			fmt.Printf("no session matches %q\n", strings.Join(words, " "))
			return nil
		}
	}
	if ids {
		sort.Slice(rows, func(i, j int) bool { return rows[i].active.After(rows[j].active) })
		for _, r := range rows {
			used := ""
			if r.calibrated {
				used = fmt.Sprintf("%.1f%%, ", r.usedPct)
			}
			fmt.Printf("%s\t%s%s, %s\n", r.id, used, ago(r.active, now), r.title)
		}
		return nil
	}
	if len(rows) == 0 {
		fmt.Printf("no sessions with usage in the last %g hours (keel sessions --all lists all)\n", c.WindowHours)
		return nil
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].active.After(rows[j].active) })
	width := outputWidth()
	var table []groupedRow
	anySandbox := false
	for _, r := range rows {
		used := "-"
		if r.calibrated {
			used = pct(r.usedPct)
		}
		acct := accountLabel(r.acctDir)
		if r.sandbox {
			acct += "*"
			anySandbox = true
		}
		agents := ""
		if r.agents > 0 {
			agents = fmt.Sprint(r.agents)
		}
		table = append(table, groupedRow{Folder: r.project, Note: fit(r.title, width-4),
			Cells: []string{shortID(r.id), acct, ago(r.active, now), used, r.limit, agents}})
	}
	fmt.Println("Use and limit in % of a Pro window, in the last hours.")
	if anySandbox {
		fmt.Println("ACCT *: the session ran in a sandbox on that login.")
	}
	fmt.Println()
	head := []string{"ID", "ACCT", "ACTIVE", "USED", "LIMIT", "AGENTS"}
	right := []bool{false, false, true, true, true, true}
	for _, l := range groupedTable(head, right, table, width) {
		fmt.Println(l)
	}
	return nil
}

// accountLabel is the Keel account name of a config dir, else the dir's name without its
// leading dot (claude-work for ~/.claude-work).
func accountLabel(dir string) string {
	if n := keelAccountName(dir); n != "" {
		return n
	}
	return strings.TrimPrefix(filepath.Base(dir), ".")
}
