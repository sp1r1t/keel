// keel budget enforces a rolling token budget per Claude Code session.
//
// As a hook (`keel budget hook`) it reads the hook input from stdin. Before
// every tool call it adds up the session's usage of the last window (main
// transcript plus all subagent transcripts), priced at API rates, and denies
// the call when the session is over its budget. It also caps how many
// subagents run at once.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Price struct {
	Input     float64 `json:"input"`
	Output    float64 `json:"output"`
	CacheRead float64 `json:"cache_read"`
}

type Kind struct {
	// BaseProPct is a Claude session's starting limit, in percent of a Pro 5-hour window.
	BaseProPct float64 `json:"base_pro_pct,omitempty"`
	// SessionPct is a Codex session's limit, in percent of Codex's own window.
	SessionPct float64 `json:"session_pct,omitempty"`
	MaxAgents  int     `json:"max_agents"`
	// Control sessions are the user's own: never refused for budget, only warned.
	Control bool `json:"control,omitempty"`
}

type Account struct {
	USDPerPct float64 `json:"usd_per_pct"`
	// ReservePct of the account's windows is kept free for control sessions.
	ReservePct float64 `json:"reserve_pct,omitempty"`
}

type Config struct {
	WindowHours      float64            `json:"window_hours"`
	CacheWriteFactor float64            `json:"cache_write_factor"`
	AgentStaleMin    float64            `json:"agent_stale_minutes"`
	AgentGuardPct    float64            `json:"agent_guard_pct"`
	DefaultKind      string             `json:"default_kind"`
	ProUSDPerPct     float64            `json:"pro_usd_per_pct"`   // budget dollars per 1% of a Pro window
	SubagentProPct   float64            `json:"subagent_pro_pct"`  // each subagent's own starting limit
	ExtensionCeiling float64            `json:"extension_ceiling"` // a limit grows to at most this many base limits
	Kinds            map[string]Kind    `json:"kinds"`
	Accounts         map[string]Account `json:"accounts"`
	Prices           map[string]Price   `json:"prices"`
}

type Entry struct {
	TS    int64   `json:"ts"`
	Cost  float64 `json:"cost"`
	Agent string  `json:"agent,omitempty"` // the subagent the reply came from
	// Token counts, kept only in the temporary state of sessionTokens.
	In         float64 `json:"-"`
	Out        float64 `json:"-"`
	CacheRead  float64 `json:"-"`
	CacheWrite float64 `json:"-"`
}

type FileState struct {
	Offset int64 `json:"offset"`
}

type Grant struct {
	Pct     float64 `json:"pct"`
	Expires int64   `json:"expires"`
}

type State struct {
	Files   map[string]*FileState `json:"files"`
	Entries map[string]Entry      `json:"entries"`
	Agents  map[string]string     `json:"agents"`  // agent_id -> transcript path
	Pending []int64               `json:"pending"` // allowed Agent calls whose subagent has not started yet
	Grants  []Grant               `json:"grants"`
	Account string                `json:"account"`
	// Recorded by the hook, so status and sessions show the session's own kind and limit.
	Kind     string  `json:"kind,omitempty"`
	LimitPct float64 `json:"limit_pct,omitempty"`
	// A fixed limit set by the user, replacing the kind's limit until revoked.
	SetPct     *float64 `json:"set_pct,omitempty"`
	Transcript string   `json:"transcript,omitempty"`
	Cwd        string   `json:"cwd,omitempty"`
	// Extensions the budgeteer added to the session's base limit in the current window, and
	// to each subagent's; when each was last added; control-session warnings given.
	Extensions int              `json:"extensions,omitempty"`
	AgentExt   map[string]int   `json:"agent_ext,omitempty"`
	ExtendedAt int64            `json:"extended_at,omitempty"`
	Warned     map[string]int64 `json:"warned,omitempty"`
}

type HookInput struct {
	SessionID      string          `json:"session_id"`
	TranscriptPath string          `json:"transcript_path"`
	HookEventName  string          `json:"hook_event_name"`
	ToolName       string          `json:"tool_name"`
	AgentID        string          `json:"agent_id"`
	AgentTranscr   string          `json:"agent_transcript_path"`
	ToolInput      json.RawMessage `json:"tool_input"`
	Cwd            string          `json:"cwd"`
}

func home() string { h, _ := os.UserHomeDir(); return h }

func configPath() string {
	if p := os.Getenv("KEEL_BUDGET_CONFIG"); p != "" {
		return p
	}
	return filepath.Join(home(), ".config", "keel", "budget.json")
}

func stateDir() string { return filepath.Join(home(), ".local", "state", "keel", "budget") }

func loadConfig() (*Config, error) {
	data, err := os.ReadFile(configPath())
	if err != nil {
		return nil, err
	}
	c := &Config{}
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("%s: %w", configPath(), err)
	}
	if c.WindowHours == 0 {
		c.WindowHours = 5
	}
	if c.CacheWriteFactor == 0 {
		c.CacheWriteFactor = 1.25
	}
	if c.AgentStaleMin == 0 {
		c.AgentStaleMin = 20
	}
	if c.AgentGuardPct == 0 {
		c.AgentGuardPct = 90
	}
	if c.DefaultKind == "" {
		c.DefaultKind = "main"
	}
	c.applyDefaults()
	return c, nil
}

func (c *Config) price(model string) (Price, bool) {
	keys := make([]string, 0, len(c.Prices))
	for k := range c.Prices {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, k := range keys {
		if strings.Contains(model, k) {
			return c.Prices[k], true
		}
	}
	return Price{}, false
}

// accountDir returns the Claude config dir a transcript belongs to.
// account returns the calibrated account of a transcript: the config dir before
// /projects/, or else the longest configured folder that contains the transcript
// (for example the root of all Keel agent homes).
func (c *Config) account(transcript string) (string, Account, bool) {
	dir := accountDir(transcript)
	if a, ok := c.Accounts[dir]; ok {
		return dir, a, true
	}
	best := ""
	for k := range c.Accounts {
		if inside(transcript, k) && len(k) > len(best) {
			best = k
		}
	}
	if best == "" {
		return dir, Account{}, false
	}
	return best, c.Accounts[best], true
}

func accountDir(transcript string) string {
	if i := strings.Index(transcript, string(filepath.Separator)+"projects"+string(filepath.Separator)); i > 0 {
		return transcript[:i]
	}
	return ""
}

// lockState opens and locks the session's state; the caller must call the returned unlock.
func lockState(session string) (*State, func(*State), error) {
	if err := os.MkdirAll(stateDir(), 0o700); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(stateDir(), session+".json")
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		lock.Close()
		return nil, nil, err
	}
	st := &State{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, st)
	}
	if st.Files == nil {
		st.Files = map[string]*FileState{}
	}
	if st.Entries == nil {
		st.Entries = map[string]Entry{}
	}
	if st.Agents == nil {
		st.Agents = map[string]string{}
	}
	unlock := func(s *State) {
		if s != nil {
			if data, err := json.Marshal(s); err == nil {
				tmp := path + ".tmp"
				if os.WriteFile(tmp, data, 0o600) == nil {
					_ = os.Rename(tmp, path)
				}
			}
		}
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
	}
	return st, unlock, nil
}

type line struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	RequestID string `json:"requestId"`
	Message   struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			Input      float64 `json:"input_tokens"`
			CacheWrite float64 `json:"cache_creation_input_tokens"`
			CacheRead  float64 `json:"cache_read_input_tokens"`
			Output     float64 `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// scan reads new complete lines of one transcript file into the state.
func scan(c *Config, st *State, path string, since int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fs := st.Files[path]
	if fs == nil {
		fs = &FileState{}
		st.Files[path] = fs
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() < fs.Offset { // file was replaced
		fs.Offset = 0
	}
	if _, err := f.Seek(fs.Offset, io.SeekStart); err != nil {
		return err
	}
	agent := transcriptAgent(path)
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		raw, err := r.ReadBytes('\n')
		if err != nil { // incomplete last line: read again next time
			break
		}
		fs.Offset += int64(len(raw))
		if !strings.Contains(string(raw), `"usage"`) {
			continue
		}
		var l line
		if json.Unmarshal(raw, &l) != nil || l.Type != "assistant" || l.Message.Usage == nil {
			continue
		}
		p, ok := c.price(l.Message.Model)
		if !ok {
			continue // not a priced Claude model (for example a synthetic message)
		}
		t, err := time.Parse(time.RFC3339Nano, l.Timestamp)
		if err != nil || t.Unix() < since {
			continue
		}
		u := l.Message.Usage
		cost := (u.Input*p.Input + u.CacheWrite*p.Input*c.CacheWriteFactor + u.CacheRead*p.CacheRead + u.Output*p.Output) / 1e6
		st.Entries[l.Message.ID+"|"+l.RequestID] = Entry{TS: t.Unix(), Cost: cost, Agent: agent,
			In: u.Input, Out: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
	}
	return nil
}

// usage updates the state from all of the session's transcripts and returns the window's cost in USD.
func usage(c *Config, st *State, transcript, session string, now time.Time) float64 {
	since := now.Add(-time.Duration(c.WindowHours * float64(time.Hour))).Unix()
	for _, f := range sessionFiles(transcript, session) {
		_ = scan(c, st, f, since)
	}
	total := 0.0
	for k, e := range st.Entries {
		if e.TS < since {
			delete(st.Entries, k)
			continue
		}
		total += e.Cost
	}
	return total
}

// sessionFiles returns the session's transcript and its subagents' transcripts.
func sessionFiles(transcript, session string) []string {
	files := []string{transcript}
	_ = filepath.WalkDir(filepath.Join(filepath.Dir(transcript), session), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			files = append(files, p)
		}
		return nil
	})
	return files
}

// Tokens adds up the token counts of a set of replies.
type Tokens struct{ In, Out, CacheRead, CacheWrite float64 }

func (t *Tokens) add(e Entry) {
	t.In += e.In
	t.Out += e.Out
	t.CacheRead += e.CacheRead
	t.CacheWrite += e.CacheWrite
}

func (t Tokens) String() string {
	// input_tokens only counts what follows the last cache breakpoint, so the
	// real input is the sum of all three parts.
	return fmt.Sprintf("input %s (cache read %s, cache write %s, uncached %s), output %s",
		fmtTokens(t.In+t.CacheRead+t.CacheWrite), fmtTokens(t.CacheRead), fmtTokens(t.CacheWrite), fmtTokens(t.In), fmtTokens(t.Out))
}

func fmtTokens(n float64) string {
	switch {
	case n >= 1e6:
		return fmt.Sprintf("%.1fM", n/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.0fk", n/1e3)
	}
	return fmt.Sprintf("%.0f", n)
}

// sessionTokens re-reads all of the session's transcripts into a temporary state
// (the saved state is not touched) and returns the token totals for the whole
// session and for the current window. Each reply is counted once.
func sessionTokens(c *Config, transcript, session string, now time.Time) (total, window Tokens) {
	since := now.Add(-time.Duration(c.WindowHours * float64(time.Hour))).Unix()
	tmp := &State{Entries: map[string]Entry{}, Files: map[string]*FileState{}}
	for _, f := range sessionFiles(transcript, session) {
		_ = scan(c, tmp, f, 0)
	}
	for _, e := range tmp.Entries {
		total.add(e)
		if e.TS >= since {
			window.add(e)
		}
	}
	return total, window
}

func (st *State) granted(now time.Time) float64 {
	sum := 0.0
	kept := st.Grants[:0]
	for _, g := range st.Grants {
		if g.Expires > now.Unix() {
			kept = append(kept, g)
			sum += g.Pct
		}
	}
	st.Grants = kept
	return sum
}

func (st *State) runningAgents(c *Config, now time.Time) int {
	fresh := st.Pending[:0]
	for _, ts := range st.Pending {
		if now.Unix()-ts < 120 {
			fresh = append(fresh, ts)
		}
	}
	st.Pending = fresh
	for id, p := range st.Agents {
		if info, err := os.Stat(p); err == nil && now.Sub(info.ModTime()).Minutes() > c.AgentStaleMin {
			delete(st.Agents, id)
		}
	}
	return len(st.Agents) + len(st.Pending)
}

func kindName(c *Config, override string) string {
	if override != "" {
		return override
	}
	if k := os.Getenv("KEEL_KIND"); k != "" {
		return k
	}
	return c.DefaultKind
}

// limitPct is a Codex session's limit in percent of Codex's window: KEEL_BUDGET_PCT or the kind's.
func limitPct(c *Config, kind Kind) float64 {
	if v := os.Getenv("KEEL_BUDGET_PCT"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return kind.SessionPct
}

func deny(w io.Writer, reason string) {
	out := map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "deny",
		"permissionDecisionReason": reason,
	}}
	_ = json.NewEncoder(w).Encode(out)
}

func hook() error {
	b, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	// A host session started by Happier has its Happier session ID in the environment.
	return runHookFrom(b, os.Stdout, "", "", os.Getenv("HAPPIER_SESSION_ID"))
}

// runHook handles one hook event. kind overrides KEEL_KIND (the broker passes the sandbox's kind);
// accountDir, if set, is the calibrated account the session is logged in with.
func runHook(data []byte, w io.Writer, kind, accountDir string) error {
	return runHookFrom(data, w, kind, accountDir, "")
}

// runHookFrom is runHook for a session that Happier runs as happier (a Happier session ID), so
// the budgeteer can wake it.
func runHookFrom(data []byte, w io.Writer, kind, accountDir, happier string) error {
	var in HookInput
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	if in.SessionID == "" || in.TranscriptPath == "" {
		return nil
	}
	c, err := loadConfig()
	if err != nil {
		return err
	}
	st, unlock, err := lockState(in.SessionID)
	if err != nil {
		return err
	}
	defer func() { unlock(st) }()
	now := time.Now()

	switch in.HookEventName {
	case "SubagentStart":
		p := filepath.Join(filepath.Dir(in.TranscriptPath), in.SessionID, "subagents", "agent-"+in.AgentID+".jsonl")
		st.Agents[in.AgentID] = p
		if len(st.Pending) > 0 {
			st.Pending = st.Pending[1:]
		}
		return nil
	case "SubagentStop":
		delete(st.Agents, in.AgentID)
		return nil
	case "PreToolUse":
	default:
		return nil
	}

	if protected(string(in.ToolInput)) {
		deny(w, "Keel budget settings and grants are managed by the user only. Do not change them; ask the user instead.")
		return nil
	}

	if isCodexTranscript(in.TranscriptPath) {
		return codexHook(w, c, st, in, kind, now)
	}
	return claudeHook(w, c, st, in, kind, accountDir, happier, now)
}

// protected reports whether a tool call touches Keel's budget grants, config or state.
func protected(input string) bool {
	for _, s := range []string{cmdGrant, cmdSet + " ", cmdRevoke, ".config/keel", ".local/state/keel"} {
		if strings.Contains(input, s) {
			return true
		}
	}
	return false
}

// findSession locates a session's transcript in the configured accounts.
func findSession(c *Config, session string) (string, error) {
	for acct := range c.Accounts {
		matches, _ := filepath.Glob(filepath.Join(acct, "projects", "*", session+".jsonl"))
		if len(matches) > 0 {
			return matches[0], nil
		}
	}
	return "", errors.New("session not found in any configured account")
}

func status(session string) error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	transcript, err := findSession(c, session)
	if err != nil {
		if cx := findCodexSession(session); cx != "" {
			return codexStatus(session, cx)
		}
		return err
	}
	st, unlock, err := lockState(session)
	if err != nil {
		return err
	}
	defer func() { unlock(st) }()
	now := time.Now()
	account, acct, _ := c.account(transcript)
	usd := usage(c, st, transcript, session, now)
	fmt.Printf("session %s\ntitle   %s\naccount %s\nproject %s\n", session, sessionTitle(transcript), tilde(account), tilde(sessionCwd(st, transcript)))
	fmt.Printf("kind    %s\n", st.Kind)
	if acct.USDPerPct > 0 {
		fmt.Printf("used    %.1f%% of a Pro window, %.1f%% of this account's %g-hour window ($%.2f at API prices)\n",
			c.proPct(usd), usd/acct.USDPerPct, c.WindowHours, usd)
		room := accountRoom(c, account, acct, now)
		fmt.Printf("account %.0f%% used (%s), %.0f%% kept in reserve, room %.0f%%\n", room.UsedPct, room.Source, reservePct(acct), room.Pct)
	} else {
		fmt.Printf("used    $%.4f at API prices in the last %g hours (account not calibrated)\n", usd, c.WindowHours)
	}
	k, known := c.Kinds[st.Kind]
	switch {
	case st.Kind == "":
		fmt.Printf("limit   none: the budget hook has not run for this session\n")
	case known && k.Control:
		fmt.Printf("limit   none: a control session is only warned\n")
	case st.SetPct != nil:
		fmt.Printf("limit   %.1f%% of a Pro window (set by you; keel %s %s undoes it)\n", st.LimitPct, cmdRevoke, session)
	default:
		// The session's own starting limit, as the hook recorded it: it may differ from the
		// kind's (KEEL_BUDGET_PCT in the session's environment).
		base := baseProPct(k)
		if s, ok := registrySession(session); ok && s.BaseUSD > 0 {
			base = c.proPct(s.BaseUSD)
		}
		fmt.Printf("limit   %.2g%% of a Pro window: base %.2g%%, %d extensions, %.1f%% granted\n",
			st.LimitPct, base, st.Extensions, st.granted(now))
	}
	fmt.Printf("agents  %d running\n", st.runningAgents(c, now))
	total, window := sessionTokens(c, transcript, session, now)
	fmt.Printf("tokens  total:  %s\n        window: %s\n", total, window)
	return nil
}

func grant(session, pct string) error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	p, err := strconv.ParseFloat(pct, 64)
	if err != nil || p <= 0 {
		return fmt.Errorf("percent must be a positive number")
	}
	if _, err := findSession(c, session); err != nil {
		return err
	}
	st, unlock, err := lockState(session)
	if err != nil {
		return err
	}
	expires := time.Now().Add(time.Duration(c.WindowHours * float64(time.Hour)))
	st.Grants = append(st.Grants, Grant{Pct: p, Expires: expires.Unix()})
	unlock(st)
	fmt.Printf("granted %.1f%% of a Pro window to %s until %s\n", p, session, expires.Format("15:04"))
	return nil
}
