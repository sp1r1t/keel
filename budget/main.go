// keel-budget enforces a rolling token budget per Claude Code session.
//
// As a hook (`keel-budget hook`) it reads the hook input from stdin. Before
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
	SessionPct float64 `json:"session_pct"`
	MaxAgents  int     `json:"max_agents"`
}

type Account struct {
	USDPerPct float64 `json:"usd_per_pct"`
}

type Config struct {
	WindowHours      float64            `json:"window_hours"`
	CacheWriteFactor float64            `json:"cache_write_factor"`
	AgentStaleMin    float64            `json:"agent_stale_minutes"`
	AgentGuardPct    float64            `json:"agent_guard_pct"`
	DefaultKind      string             `json:"default_kind"`
	Kinds            map[string]Kind    `json:"kinds"`
	Accounts         map[string]Account `json:"accounts"`
	Prices           map[string]Price   `json:"prices"`
}

type Entry struct {
	TS   int64   `json:"ts"`
	Cost float64 `json:"cost"`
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
}

type HookInput struct {
	SessionID      string          `json:"session_id"`
	TranscriptPath string          `json:"transcript_path"`
	HookEventName  string          `json:"hook_event_name"`
	ToolName       string          `json:"tool_name"`
	AgentID        string          `json:"agent_id"`
	AgentTranscr   string          `json:"agent_transcript_path"`
	ToolInput      json.RawMessage `json:"tool_input"`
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
		st.Entries[l.Message.ID+"|"+l.RequestID] = Entry{TS: t.Unix(), Cost: cost}
	}
	return nil
}

// usage updates the state from all of the session's transcripts and returns the window's cost in USD.
func usage(c *Config, st *State, transcript, session string, now time.Time) float64 {
	since := now.Add(-time.Duration(c.WindowHours * float64(time.Hour))).Unix()
	files := []string{transcript}
	_ = filepath.WalkDir(filepath.Join(filepath.Dir(transcript), session), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			files = append(files, p)
		}
		return nil
	})
	for _, f := range files {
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

func kindName(c *Config) string {
	if k := os.Getenv("KEEL_KIND"); k != "" {
		return k
	}
	return c.DefaultKind
}

func limitPct(c *Config, kind Kind) float64 {
	if v := os.Getenv("KEEL_BUDGET_PCT"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return kind.SessionPct
}

func deny(reason string) {
	out := map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "deny",
		"permissionDecisionReason": reason,
	}}
	_ = json.NewEncoder(os.Stdout).Encode(out)
}

func hook() error {
	var in HookInput
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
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
		deny("Keel budget settings and grants are managed by the user only. Do not change them; ask the user instead.")
		return nil
	}

	account := accountDir(in.TranscriptPath)
	acct, ok := c.Accounts[account]
	if !ok || acct.USDPerPct <= 0 {
		fmt.Fprintf(os.Stderr, "keel-budget: no calibration for %q, not enforcing\n", account)
		return nil
	}
	st.Account = account
	kn := kindName(c)
	kind, ok := c.Kinds[kn]
	if !ok {
		return fmt.Errorf("unknown kind %q", kn)
	}
	usedPct := usage(c, st, in.TranscriptPath, in.SessionID, now) / acct.USDPerPct
	limit := limitPct(c, kind) + st.granted(now)

	if usedPct >= limit {
		deny(fmt.Sprintf("Token budget used up: this session used %.1f%% of the %g-hour usage window; its limit is %.1f%%. "+
			"Do not call any more tools. Reply to the user with a short handoff note: what is done, what is left, and the next step. "+
			"The budget frees up as usage ages out of the window, or the user can grant more with: keel-budget grant %s <percent>",
			usedPct, c.WindowHours, limit, in.SessionID))
		return nil
	}
	if in.ToolName == "Agent" || in.ToolName == "Task" {
		if n := st.runningAgents(c, now); kind.MaxAgents > 0 && n >= kind.MaxAgents {
			deny(fmt.Sprintf("Agent limit reached: %d subagents are running and this session allows %d at once. "+
				"Wait for one to finish, or do the work without a new subagent.", n, kind.MaxAgents))
			return nil
		}
		if usedPct >= limit*c.AgentGuardPct/100 {
			deny(fmt.Sprintf("Budget nearly used up (%.1f%% of %.1f%%): no new subagents. Finish the work yourself or write a handoff note.", usedPct, limit))
			return nil
		}
		st.Pending = append(st.Pending, now.Unix())
	}
	return nil
}

// protected reports whether a tool call touches Keel's budget grants, config or state.
func protected(input string) bool {
	for _, s := range []string{"keel-budget grant", ".config/keel", ".local/state/keel"} {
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
		return err
	}
	st, unlock, err := lockState(session)
	if err != nil {
		return err
	}
	defer func() { unlock(st) }()
	now := time.Now()
	acct := c.Accounts[accountDir(transcript)]
	usd := usage(c, st, transcript, session, now)
	kind := c.Kinds[kindName(c)]
	fmt.Printf("session %s\naccount %s\nused    %.3f%% of the %g-hour window ($%.4f at API prices)\nlimit   %.1f%% (%s) + %.1f%% granted\nagents  %d running\n",
		session, accountDir(transcript), usd/acct.USDPerPct, c.WindowHours, usd, limitPct(c, kind), kindName(c), st.granted(now), st.runningAgents(c, now))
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
	fmt.Printf("granted %.1f%% to %s until %s\n", p, session, expires.Format("15:04"))
	return nil
}

const helpText = `keel-budget: token budget for Claude Code sessions

Each session may use a share of the account's 5-hour usage window,
counted over the last 5 hours. Over its limit, every tool call of the
session is denied and the agent is told to write a handoff note and stop.

Usage:
  keel-budget status <session>            show usage, limit, grants, agents
  keel-budget grant <session> <percent>   add percentage points for one window
  keel-budget hook                        run as a Claude Code hook (stdin JSON)
  keel-budget -h | --help                 show this help

<session> is the session ID: the name of the session's .jsonl file under
<config dir>/projects/<project>/, for example
~/.claude-7bit/projects/-home-jinn-projects-keel/0184d612-....jsonl

Examples:
  keel-budget status 0184d612-28ac-42e0-864e-8fd17c105c5e
  keel-budget grant 0184d612-28ac-42e0-864e-8fd17c105c5e 10
      a main session at 25% may then use 35% until the grant expires

Changing limits:
  For one session now     keel-budget grant <session> <percent>
  For all sessions        edit "kinds" in the config file; applies at once:
                            "main":   { "session_pct": 25, "max_agents": 4 }
                            "worker": { "session_pct": 10, "max_agents": 2 }
  For one new session     KEEL_BUDGET_PCT=40 claude
                          KEEL_KIND=worker claude

Environment:
  KEEL_KIND             main or worker (default: "default_kind" in the config)
  KEEL_BUDGET_PCT       limit in percent of the window, overrides the kind
  KEEL_BUDGET_CONFIG    config file (default: ~/.config/keel/budget.json)

Files:
  ~/.config/keel/budget.json          window, kinds, account calibration, prices
  ~/.local/state/keel/budget/*.json   per-session usage, grants, agents

Install as hooks in <config dir>/settings.json: PreToolUse (matcher ""),
SubagentStart and SubagentStop, each running "keel-budget hook".
Agents cannot grant themselves more: tool calls that mention grants or
Keel's config and state are denied.
`

func isHelp(a string) bool { return a == "-h" || a == "--help" || a == "help" }

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, helpText)
		os.Exit(2)
	}
	for _, a := range os.Args[1:] {
		if isHelp(a) {
			fmt.Print(helpText)
			return
		}
	}
	var err error
	switch os.Args[1] {
	case "hook":
		err = hook()
		if err != nil {
			// Fail open: a broken budget check must not stop all work.
			fmt.Fprintln(os.Stderr, "keel-budget:", err)
			os.Exit(0)
		}
	case "status":
		if len(os.Args) != 3 {
			err = errors.New("usage: keel-budget status <session> (see keel-budget --help)")
		} else {
			err = status(os.Args[2])
		}
	case "grant":
		if len(os.Args) != 4 {
			err = errors.New("usage: keel-budget grant <session> <percent> (see keel-budget --help)")
		} else {
			err = grant(os.Args[2], os.Args[3])
		}
	default:
		err = fmt.Errorf("unknown command %q (see keel-budget --help)", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "keel-budget:", err)
		os.Exit(1)
	}
}
