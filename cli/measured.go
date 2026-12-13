package main

// Measured usage: each account's usage windows as its provider reports them, the first part of
// the budgeteer (design/budgeteer.md). The per-session budget estimates usage from transcripts;
// these readings are what the provider enforces.
//
//   - Anthropic: Keel's login token cannot read the usage endpoint (it lacks the user:profile
//     scope), but every model reply carries the account's windows in its
//     anthropic-ratelimit-unified-* headers. The broker sends one minimal request per account
//     every few minutes, only while Keel sessions run on the account: a request starts a new
//     5-hour window when none runs, so an idle account is never probed.
//   - Codex: every token_count event in a Codex transcript carries the account's windows; the
//     budget hook records them as it reads the transcript.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// anthropicMessagesURL is a variable so tests can point it at a local server.
var anthropicMessagesURL = "https://api.anthropic.com/v1/messages"

const (
	anthropicOAuthBeta = "oauth-2025-04-20"
	probeModel         = "claude-haiku-5-5"

	measureEvery   = 5 * time.Minute  // probe an active account this often
	activeWithin   = 10 * time.Minute // an account is active while a session's hook ran this recently
	measureTick    = time.Minute      // how often the broker looks for accounts to probe
	keepReadings   = 288              // a day of readings at measureEvery
	codexAccount   = "codex"          // Codex sessions are recorded under this account
	readingTimeout = 30 * time.Second
)

// MeasuredWindow is one usage window as the provider reports it.
type MeasuredWindow struct {
	Name     string  `json:"name"` // "5h" or "7d"
	UsedPct  float64 `json:"used_pct"`
	ResetsAt int64   `json:"resets_at"`        // Unix seconds
	Status   string  `json:"status,omitempty"` // Anthropic: allowed, allowed_warning, rejected
}

// Reading is what one measurement found.
type Reading struct {
	Taken   int64            `json:"taken"`
	Source  string           `json:"source"` // probe or transcript
	Windows []MeasuredWindow `json:"windows,omitempty"`
	Claim   string           `json:"claim,omitempty"` // the window that limits the account now
	Err     string           `json:"error,omitempty"`
	// TrackedUSD is the Keel-tracked API cost of the account's sessions since the previous
	// reading, summed when this reading was recorded. Calibration uses it; readings recorded
	// before it existed have none.
	TrackedUSD *float64 `json:"tracked_usd,omitempty"`
}

// Measured is an account's readings, oldest first.
type Measured struct {
	Account  string    `json:"account"`
	Provider string    `json:"provider"`
	Readings []Reading `json:"readings"`
}

func measuredDir() string { return filepath.Join(stateDir(), "measured") }

// window returns the reading's window of that name, or nil.
func (r *Reading) window(name string) *MeasuredWindow {
	for i := range r.Windows {
		if r.Windows[i].Name == name {
			return &r.Windows[i]
		}
	}
	return nil
}

// latest returns the newest reading without an error, or nil.
func (m *Measured) latest() *Reading {
	for i := len(m.Readings) - 1; i >= 0; i-- {
		if m.Readings[i].Err == "" {
			return &m.Readings[i]
		}
	}
	return nil
}

// loadMeasured reads an account's readings; an account never measured has none.
func loadMeasured(account string) (*Measured, error) {
	m := &Measured{Account: account}
	data, err := os.ReadFile(filepath.Join(measuredDir(), account+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("measured usage of %s: %w", account, err)
	}
	return m, nil
}

// recordReading appends a reading to the account's file, under a lock. The file keeps the last
// day for quick lookups; every reading is also appended to the account's history file, which is
// never shortened.
func recordReading(account, provider string, r Reading) error {
	if err := os.MkdirAll(measuredDir(), 0o700); err != nil {
		return err
	}
	path := filepath.Join(measuredDir(), account+".json")
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	m, err := loadMeasured(account)
	if err != nil {
		m = &Measured{Account: account} // a broken file is replaced, not kept forever
	}
	m.Provider = provider
	if prev := m.latest(); prev != nil && r.Err == "" && r.TrackedUSD == nil {
		if dir := readingConfigDir(account); dir != "" {
			usd := accountCostBetween(dir, prev.Taken, r.Taken)
			r.TrackedUSD = &usd
		}
	}
	if err := appendHistory(account, provider, r); err != nil {
		return err
	}
	m.Readings = append(m.Readings, r)
	if len(m.Readings) > keepReadings {
		m.Readings = m.Readings[len(m.Readings)-keepReadings:]
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// historyLine is one line of an account's history file.
type historyLine struct {
	Account  string `json:"account"`
	Provider string `json:"provider"`
	Reading
}

// appendHistory appends a reading to the account's history file, one JSON line per reading.
func appendHistory(account, provider string, r Reading) error {
	line, err := json.Marshal(historyLine{account, provider, r})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(measuredDir(), account+".history.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

// readingConfigDir is what the budget state records as the account of the sessions that a
// reading of this Keel account measures: its Claude config folder, or "codex".
func readingConfigDir(account string) string {
	if account == codexAccount {
		return codexAccount
	}
	s, err := loadAccounts()
	if err != nil || s.Accounts[account] == nil {
		return ""
	}
	return s.Accounts[account].ConfigDir
}

// --- Anthropic ---

var probeClient = &http.Client{Timeout: readingTimeout}

// probeAnthropic sends one minimal model request with the account's token and reads the
// account's windows from the answer's headers. The headers come with refused answers too
// (429 when the account is at its limit), so the status code alone is not an error.
func probeAnthropic(token string, now time.Time) Reading {
	r := Reading{Taken: now.Unix(), Source: "probe"}
	body := `{"model":"` + probeModel + `","max_tokens":16,` +
		`"system":"You are Claude Code, Anthropic's official CLI for Claude.",` +
		`"messages":[{"role":"user","content":"Reply with OK."}]}`
	req, err := http.NewRequest("POST", anthropicMessagesURL, strings.NewReader(body))
	if err != nil {
		r.Err = err.Error()
		return r
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", anthropicOAuthBeta)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")
	resp, err := probeClient.Do(req)
	if err != nil {
		r.Err = err.Error()
		return r
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	r.Windows, r.Claim = unifiedWindows(resp.Header)
	if len(r.Windows) == 0 {
		r.Err = fmt.Sprintf("HTTP %d without usage headers: %s", resp.StatusCode, shortBody(answer))
	}
	return r
}

// unifiedWindows reads the 5-hour and weekly windows from Anthropic's unified rate-limit headers.
// Utilization is a fraction (0.52 is 52%); resets are Unix seconds.
func unifiedWindows(h http.Header) ([]MeasuredWindow, string) {
	var out []MeasuredWindow
	for _, name := range []string{"5h", "7d"} {
		prefix := "anthropic-ratelimit-unified-" + name + "-"
		util, err := strconv.ParseFloat(h.Get(prefix+"utilization"), 64)
		if err != nil {
			continue
		}
		reset, _ := strconv.ParseInt(h.Get(prefix+"reset"), 10, 64)
		out = append(out, MeasuredWindow{Name: name, UsedPct: util * 100, ResetsAt: reset, Status: h.Get(prefix + "status")})
	}
	claim := h.Get("anthropic-ratelimit-unified-representative-claim")
	switch claim {
	case "five_hour":
		claim = "5h"
	case "seven_day":
		claim = "7d"
	}
	return out, claim
}

// measureAccount probes a Keel account now and records the reading.
func measureAccount(name string, acct *KeelAccount, now time.Time) (Reading, error) {
	if acct.Provider != "anthropic" {
		return Reading{}, fmt.Errorf("account %s: measuring provider %q is not built", name, acct.Provider)
	}
	token, err := accountToken(name)
	if err != nil {
		return Reading{}, fmt.Errorf("account %s has no stored login (keel login %s)", name, name)
	}
	r := probeAnthropic(token, now)
	return r, recordReading(name, acct.Provider, r)
}

// activeAccounts returns the Keel accounts on which a session's budget hook ran within
// activeWithin: their sessions keep the window running, so probing them starts nothing.
func activeAccounts(s *AccountStore, now time.Time) []string {
	byDir := map[string]string{}
	for n, a := range s.Accounts {
		if a.ConfigDir != "" {
			byDir[a.ConfigDir] = n
		}
	}
	paths, _ := filepath.Glob(filepath.Join(stateDir(), "*.json"))
	seen := map[string]bool{}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil || now.Sub(info.ModTime()) > activeWithin {
			continue
		}
		var st struct {
			Account string `json:"account"`
		}
		b, err := os.ReadFile(p)
		if err != nil || json.Unmarshal(b, &st) != nil {
			continue
		}
		if n, ok := byDir[st.Account]; ok {
			seen[n] = true
		}
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// measureDue probes each active account whose last reading is older than measureEvery.
func measureDue(now time.Time) {
	s, err := loadAccounts()
	if err != nil {
		return
	}
	for _, n := range activeAccounts(s, now) {
		m, err := loadMeasured(n)
		if err == nil && len(m.Readings) > 0 && now.Sub(time.Unix(m.Readings[len(m.Readings)-1].Taken, 0)) < measureEvery {
			continue
		}
		r, err := measureAccount(n, s.Accounts[n], now)
		switch {
		case err != nil:
			fmt.Fprintf(os.Stderr, "keel broker: measuring %s: %v\n", n, err)
		case r.Err != "":
			fmt.Fprintf(os.Stderr, "keel broker: measuring %s: %s\n", n, r.Err)
		}
	}
}

// startMeasuring runs measureDue and wakeDue in the broker once a minute.
func startMeasuring() {
	go func() {
		for {
			measureDue(time.Now())
			wakeDue(time.Now())
			time.Sleep(measureTick)
		}
	}()
}

// --- Codex ---

// recordCodexWindows records the windows of a Codex transcript's last token_count event.
func recordCodexWindows(transcript string, now time.Time) error {
	f, err := os.Open(transcript)
	if err != nil {
		return err
	}
	defer f.Close()
	ws := lastCodexWindows(f)
	if len(ws) == 0 {
		return nil
	}
	return recordReading(codexAccount, "openai", Reading{Taken: now.Unix(), Source: "transcript", Windows: ws})
}

// lastCodexWindows returns the primary (5-hour) and secondary (weekly) windows of the last
// token_count event that reports rate limits.
func lastCodexWindows(r io.Reader) []MeasuredWindow {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var last []MeasuredWindow
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"token_count"`)) {
			continue
		}
		var e struct {
			Payload struct {
				Type       string `json:"type"`
				RateLimits *struct {
					Primary   *codexWindow `json:"primary"`
					Secondary *codexWindow `json:"secondary"`
				} `json:"rate_limits"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &e) != nil || e.Payload.Type != "token_count" || e.Payload.RateLimits == nil {
			continue
		}
		var ws []MeasuredWindow
		for _, w := range []*codexWindow{e.Payload.RateLimits.Primary, e.Payload.RateLimits.Secondary} {
			if w != nil {
				ws = append(ws, MeasuredWindow{Name: codexWindowName(w.WindowMinutes), UsedPct: w.UsedPercent, ResetsAt: w.ResetsAt})
			}
		}
		if len(ws) > 0 {
			last = ws
		}
	}
	return last
}

func codexWindowName(minutes float64) string {
	switch {
	case minutes == 300:
		return "5h"
	case minutes == 7*24*60:
		return "7d"
	case minutes >= 60:
		return fmt.Sprintf("%gh", minutes/60)
	}
	return fmt.Sprintf("%gm", minutes)
}

// --- Calibration ---

// measuredUSDPerPct estimates an account's dollars per 1% of its 5-hour window from its readings:
// the Keel-tracked cost recorded with each reading, divided by how much the window grew since the
// reading before, within one window. Use outside Keel (claude.ai, sessions without the hook) grows the window
// without Keel seeing the cost, so the figure is a lower bound. Readings without a recorded cost
// are skipped. It needs at least minGrowth points of growth; ok is false otherwise.
func measuredUSDPerPct(m *Measured) (usdPerPct, growth float64, ok bool) {
	const minGrowth = 2
	var usd float64
	var prev *Reading
	for i := range m.Readings {
		r := &m.Readings[i]
		if r.Err != "" || r.window("5h") == nil {
			continue
		}
		if prev != nil && r.TrackedUSD != nil {
			a, b := prev.window("5h"), r.window("5h")
			// The provider reports whole percents, so cost spent while the figure stood still
			// counts too; across a reset neither counts.
			if a.ResetsAt == b.ResetsAt && b.UsedPct >= a.UsedPct {
				growth += b.UsedPct - a.UsedPct
				usd += *r.TrackedUSD
			}
		}
		prev = r
	}
	if growth < minGrowth || usd <= 0 {
		return 0, growth, false
	}
	return usd / growth, growth, true
}

// accountCostBetween sums the Keel-tracked API cost of an account's sessions in (from, to].
func accountCostBetween(configDir string, from, to int64) float64 {
	paths, _ := filepath.Glob(filepath.Join(stateDir(), "*.json"))
	total := 0.0
	for _, p := range paths {
		var st State
		b, err := os.ReadFile(p)
		if err != nil || json.Unmarshal(b, &st) != nil || st.Account != configDir {
			continue
		}
		for _, e := range st.Entries {
			if e.TS > from && e.TS <= to {
				total += e.Cost
			}
		}
	}
	return total
}

// --- Commands ---

// measureCmd is keel budget measure [<account>]: probe the account now and show the reading.
func measureCmd(args []string) error {
	if len(args) > 1 || (len(args) == 1 && strings.HasPrefix(args[0], "-")) {
		return errors.New("usage: keel budget measure [<account>]")
	}
	s, err := loadAccounts()
	if err != nil {
		return err
	}
	name := ""
	if len(args) == 1 {
		name = args[0]
	}
	name, acct, err := s.resolve(name)
	if err != nil {
		return err
	}
	r, err := measureAccount(name, acct, time.Now())
	if err != nil {
		return err
	}
	if r.Err != "" {
		return fmt.Errorf("account %s: %s", name, r.Err)
	}
	fmt.Printf("%s: %s\n", name, describeReading(&r, time.Now()))
	return nil
}

// describeReading puts a reading on one line: each window's use and reset, and its age.
func describeReading(r *Reading, now time.Time) string {
	var parts []string
	for _, w := range r.Windows {
		p := fmt.Sprintf("%s %.0f%%", w.Name, w.UsedPct)
		if w.ResetsAt > 0 {
			p += " (resets " + resetTime(time.Unix(w.ResetsAt, 0), now) + ")"
		}
		if w.Status != "" && w.Status != "allowed" {
			p += " " + w.Status
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ", ") + ", " + age(now.Sub(time.Unix(r.Taken, 0))) + " (" + r.Source + ")"
}

// resetTime is the clock time today, or the weekday and time later.
func resetTime(t, now time.Time) string {
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return t.Format("Mon 15:04")
}

func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// printMeasured lists each account's latest reading and measured calibration, for keel accounts.
func printMeasured(s *AccountStore, c *Config, now time.Time) {
	names := s.names()
	if m, err := loadMeasured(codexAccount); err == nil && len(m.Readings) > 0 {
		names = append(names, codexAccount)
	}
	fmt.Println("\nMeasured usage (as the provider reports it):")
	for _, n := range names {
		m, err := loadMeasured(n)
		if err != nil {
			fmt.Printf("- %s: %v\n", n, err)
			continue
		}
		r := m.latest()
		switch {
		case r == nil && len(m.Readings) > 0:
			fmt.Printf("- %s: no reading yet; last error: %s\n", n, m.Readings[len(m.Readings)-1].Err)
			continue
		case r == nil:
			fmt.Printf("- %s: not measured yet (measured while sessions run; now: keel budget measure %s)\n", n, n)
			continue
		}
		fmt.Printf("- %s: %s\n", n, describeReading(r, now))
		if a := s.Accounts[n]; a != nil && a.ConfigDir != "" {
			dir := a.ConfigDir
			if usd, growth, ok := measuredUSDPerPct(m); ok {
				line := fmt.Sprintf("  measured $%.3f per 1%% of 5h over %.0f points", usd, growth)
				if c != nil {
					if cal, ok := c.Accounts[dir]; ok && cal.USDPerPct > 0 {
						line += fmt.Sprintf(" (configured $%.3f)", cal.USDPerPct)
					}
				}
				fmt.Println(line)
			}
		}
	}
}

// shortBody is a server's answer on one line, cut to a readable length.
func shortBody(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > 400 {
		s = s[:400] + "..."
	}
	return s
}
