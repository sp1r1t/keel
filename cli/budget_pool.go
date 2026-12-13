package main

// The budgeteer's decisions in the budget hook (design/budgeteer.md, phase 2a): limits in budget
// dollars, shown to the user in percent of a Pro window; extensions while the account has room;
// a reserve per account kept for control sessions; each subagent's own limit; warnings instead of
// refusals for control sessions.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultProUSDPerPct     = 0.158 // a Pro window is about $16 at API prices
	defaultSubagentProPct   = 6.25
	defaultExtensionCeiling = 8
	readingFreshFor         = 15 * time.Minute // a measured reading older than this is not used
)

// defaultBase is the starting limit of a kind without base_pro_pct, by its name.
var defaultBase = map[string]float64{"main": 25, "worker": 6.25}

var defaultMaxAgents = map[string]int{"main": 4, "worker": 2, "control": 2}

// controlWarnings are the shares of the account's window at which a control session is told.
var controlWarnings = []float64{10, 25, 50}

// applyDefaults fills in what the budget config leaves out.
func (c *Config) applyDefaults() {
	if c.ProUSDPerPct <= 0 {
		c.ProUSDPerPct = defaultProUSDPerPct
	}
	if c.SubagentProPct <= 0 {
		c.SubagentProPct = defaultSubagentProPct
	}
	if c.ExtensionCeiling < 1 {
		c.ExtensionCeiling = defaultExtensionCeiling
	}
	if c.Kinds == nil {
		c.Kinds = map[string]Kind{}
	}
	for _, n := range []string{"main", "worker", "control"} {
		if _, ok := c.Kinds[n]; !ok {
			c.Kinds[n] = Kind{Control: n == "control"}
		}
	}
	for n, k := range c.Kinds {
		if k.BaseProPct <= 0 && !k.Control {
			if k.BaseProPct = defaultBase[n]; k.BaseProPct == 0 {
				k.BaseProPct = defaultBase["main"]
			}
		}
		if k.MaxAgents == 0 {
			if k.MaxAgents = defaultMaxAgents[n]; k.MaxAgents == 0 {
				k.MaxAgents = defaultMaxAgents["main"]
			}
		}
		c.Kinds[n] = k
	}
}

// proPct turns budget dollars into percent of a Pro window, and usd the other way.
func (c *Config) proPct(usd float64) float64 { return usd / c.ProUSDPerPct }
func (c *Config) usd(proPct float64) float64 { return proPct * c.ProUSDPerPct }

// baseProPct is a Claude session's starting limit: KEEL_BUDGET_PCT (Pro percent) or the kind's.
func baseProPct(k Kind) float64 {
	if v := os.Getenv("KEEL_BUDGET_PCT"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return k.BaseProPct
}

// reservePct is the share of the account's windows kept for control sessions: the configured
// value, else 5 for a Max plan (more than $0.50 per 1%) and 10 for others.
func reservePct(a Account) float64 {
	switch {
	case a.ReservePct > 0:
		return a.ReservePct
	case a.USDPerPct > 0.5:
		return 5
	}
	return 10
}

// Room is how much of an account's window agents may still use, above its reserve.
type Room struct {
	Pct     float64 // percentage points of the account's window
	UsedPct float64 // the account's use that the room was computed from
	Source  string  // "measured 5h", "measured 7d" or "estimated"
}

// accountRoom computes an account's room from its latest measured reading, or from Keel's own
// estimate when there is no fresh reading.
func accountRoom(c *Config, configDir string, a Account, now time.Time) Room {
	r := Room{Source: "estimated"}
	if name := keelAccountName(configDir); name != "" {
		if m, err := loadMeasured(name); err == nil {
			if l := m.latest(); l != nil && now.Sub(time.Unix(l.Taken, 0)) < readingFreshFor {
				r.Source = "measured"
				for _, w := range l.Windows {
					if w.ResetsAt > 0 && w.ResetsAt <= now.Unix() {
						continue // the window has reset since the reading
					}
					if r.Source == "measured" || w.UsedPct > r.UsedPct {
						r.UsedPct, r.Source = w.UsedPct, "measured "+w.Name
					}
				}
			}
		}
	}
	if r.Source == "estimated" && a.USDPerPct > 0 {
		r.UsedPct = accountUsage(c, configDir) / a.USDPerPct
	}
	r.Pct = 100 - reservePct(a) - r.UsedPct
	return r
}

// keelAccountName is the Keel account whose Claude config folder is configDir, or "".
func keelAccountName(configDir string) string {
	s, err := loadAccounts()
	if err != nil {
		return ""
	}
	for n, a := range s.Accounts {
		if a.ConfigDir == configDir {
			return n
		}
	}
	return ""
}

// transcriptAgent is the subagent ID of a subagent transcript (…/subagents/agent-<id>.jsonl), or "".
func transcriptAgent(path string) string {
	b := filepath.Base(path)
	if filepath.Base(filepath.Dir(path)) != "subagents" || !strings.HasPrefix(b, "agent-") {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(b, "agent-"), ".jsonl")
}

// agentUSD is a subagent's cost in the window (usage has already dropped older entries).
func (st *State) agentUSD(agent string) float64 {
	sum := 0.0
	for _, e := range st.Entries {
		if e.Agent == agent {
			sum += e.Cost
		}
	}
	return sum
}

// decision collects what the hook decided, for the registry.
type decision struct {
	state, reason string
	wake          string  // for a waiting session: wakeOnRoom or wakeNeedsUser
	happier       string  // the session's Happier session ID, if Happier runs it
	base          float64 // the session's starting limit in budget dollars
	events        []budgetEvent
}

const (
	wakeOnRoom    = "room" // woken when its account has room again
	wakeNeedsUser = "user" // needs the user: the user is notified; woken only once its use ages out
)

func (d *decision) event(typ string, usd float64, detail string) {
	d.events = append(d.events, budgetEvent{Type: typ, USD: usd, Detail: detail})
}

// claudeHook decides a Claude Code tool call.
func claudeHook(w io.Writer, c *Config, st *State, in HookInput, kind, accountDir, happier string, now time.Time) error {
	account, acct, ok := c.account(in.TranscriptPath)
	if a, found := c.Accounts[accountDir]; accountDir != "" && found {
		account, acct, ok = accountDir, a, true
	}
	if !ok || acct.USDPerPct <= 0 {
		fmt.Fprintf(os.Stderr, "keel: no calibration for %q, not enforcing\n", account)
		return nil
	}
	kn := kindName(c, kind)
	k, ok := c.Kinds[kn]
	if !ok {
		return fmt.Errorf("unknown kind %q", kn)
	}
	windowStart := now.Add(-time.Duration(c.WindowHours * float64(time.Hour))).Unix()
	if st.ExtendedAt < windowStart { // extensions last one window, like grants
		st.Extensions, st.AgentExt = 0, nil
	}
	st.Account, st.Kind, st.Transcript = account, kn, in.TranscriptPath
	if in.Cwd != "" {
		st.Cwd = in.Cwd
	}
	usd := usage(c, st, in.TranscriptPath, in.SessionID, now)
	d := &decision{state: "running", happier: happier}
	defer func() { registerHookCall(c, st, in.SessionID, usd, d, now) }()

	if k.Control {
		st.LimitPct = 0
		return controlCall(w, c, st, k, in, acct, usd, d, now)
	}

	base := c.usd(baseProPct(k))
	d.base = base
	limit := base*float64(1+st.Extensions) + c.usd(st.granted(now))
	if st.SetPct != nil {
		limit = c.usd(*st.SetPct)
	}
	room := accountRoom(c, account, acct, now)
	if room.Pct <= 0 {
		st.LimitPct = c.proPct(limit)
		d.state, d.reason, d.wake = "waiting", "account reserve reached", wakeOnRoom
		d.event("refused", usd, d.reason)
		deny(w, fmt.Sprintf("Account reserve reached: the account has used %.0f%% of its window (%s); the last %.0f%% is kept for the user. "+
			"Do not call any more tools. Reply to the user with a short handoff note: what is done, what is left, and the next step. "+
			"Work continues when the window has room again.", room.UsedPct, room.Source, reservePct(acct)))
		return nil
	}
	for usd >= limit && st.SetPct == nil && float64(1+st.Extensions+1) <= c.ExtensionCeiling && room.Pct >= base/acct.USDPerPct {
		st.Extensions++
		st.ExtendedAt = now.Unix()
		limit += base
		room.Pct -= base / acct.USDPerPct
		d.event("extended", usd, fmt.Sprintf("limit now %.1f%% of a Pro window (%d extensions)", c.proPct(limit), st.Extensions))
	}
	st.LimitPct = c.proPct(limit)
	if usd >= limit {
		why, wake := "its limit reached the ceiling of extensions", wakeNeedsUser
		switch {
		case st.SetPct != nil:
			why = "its limit is fixed by the user"
		case room.Pct < base/acct.USDPerPct:
			why, wake = "the account has no room for another extension", wakeOnRoom
		}
		d.state, d.reason, d.wake = "waiting", "limit reached: "+why, wake
		d.event("refused", usd, d.reason)
		deny(w, fmt.Sprintf("Token budget used up: this session used %.1f%% of a Pro window; its limit is %.1f%% and %s. "+
			"Do not call any more tools. Reply to the user with a short handoff note: what is done, what is left, and the next step. "+
			"The budget frees up as usage ages out of the window. To give more now, end your reply with this command alone in a fenced code block, "+
			"so the user can copy it, and tell them to change 10 to the percent of a Pro window to add:\n\n```\nkeel %s %s 10\n```",
			c.proPct(usd), c.proPct(limit), why, cmdGrant, in.SessionID))
		return nil
	}
	if in.AgentID != "" && !subagentCall(w, c, st, in.AgentID, acct, room, d, now) {
		return nil
	}
	if in.ToolName == "Agent" || in.ToolName == "Task" {
		if n := st.runningAgents(c, now); k.MaxAgents > 0 && n >= k.MaxAgents {
			deny(w, fmt.Sprintf("Agent limit reached: %d subagents are running and this session allows %d at once. "+
				"Wait for one to finish, or do the work without a new subagent.", n, k.MaxAgents))
			return nil
		}
		ceiling := base * c.ExtensionCeiling
		if st.SetPct != nil {
			ceiling = limit
		}
		if usd >= ceiling*c.AgentGuardPct/100 {
			deny(w, fmt.Sprintf("Budget nearly used up (%.1f%% of at most %.1f%% of a Pro window): no new subagents. Finish the work yourself or write a handoff note.",
				c.proPct(usd), c.proPct(ceiling)))
			return nil
		}
		st.Pending = append(st.Pending, now.Unix())
	}
	return nil
}

// subagentCall checks a tool call made inside a subagent against the subagent's own limit,
// extending it like a session's. It reports whether the call may go on.
func subagentCall(w io.Writer, c *Config, st *State, agent string, acct Account, room Room, d *decision, now time.Time) bool {
	base := c.usd(c.SubagentProPct)
	used := st.agentUSD(agent)
	ext := st.AgentExt[agent]
	limit := base * float64(1+ext)
	for used >= limit && float64(1+ext+1) <= c.ExtensionCeiling && room.Pct >= base/acct.USDPerPct {
		ext++
		limit += base
		room.Pct -= base / acct.USDPerPct
		d.event("extended", used, fmt.Sprintf("subagent %s: limit now %.1f%% of a Pro window", agent, c.proPct(limit)))
	}
	if ext > 0 {
		if st.AgentExt == nil {
			st.AgentExt = map[string]int{}
		}
		st.AgentExt[agent] = ext
		st.ExtendedAt = now.Unix()
	}
	if used < limit {
		return true
	}
	d.event("refused", used, "subagent "+agent+" used its budget")
	deny(w, fmt.Sprintf("Subagent budget used up: this subagent used %.1f%% of a Pro window, its limit. "+
		"Do not call any more tools. Finish with a short report: what you found or did, what is left, and the next step.", c.proPct(used)))
	return false
}

// controlCall handles a control session's tool call: never refused for budget. Its subagents
// keep their own limits and its subagent count still applies; passing a share of the
// account's window gives a warning the user sees.
func controlCall(w io.Writer, c *Config, st *State, k Kind, in HookInput, acct Account, usd float64, d *decision, now time.Time) error {
	if in.AgentID != "" {
		room := accountRoom(c, st.Account, acct, now)
		if !subagentCall(w, c, st, in.AgentID, acct, room, d, now) {
			return nil
		}
	}
	if in.ToolName == "Agent" || in.ToolName == "Task" {
		if n := st.runningAgents(c, now); k.MaxAgents > 0 && n >= k.MaxAgents {
			deny(w, fmt.Sprintf("Agent limit reached: %d subagents are running and this session allows %d at once. "+
				"Wait for one to finish, or do the work without a new subagent.", n, k.MaxAgents))
			return nil
		}
		st.Pending = append(st.Pending, now.Unix())
	}
	pct := usd / acct.USDPerPct
	window := int64(c.WindowHours * 3600)
	if st.Warned == nil {
		st.Warned = map[string]int64{}
	}
	for i := len(controlWarnings) - 1; i >= 0; i-- {
		t := controlWarnings[i]
		key := strconv.FormatFloat(t, 'f', -1, 64)
		if pct < t {
			continue
		}
		if now.Unix()-st.Warned[key] < window {
			break // this threshold was already told in this window
		}
		for _, lower := range controlWarnings[:i+1] {
			st.Warned[strconv.FormatFloat(lower, 'f', -1, 64)] = now.Unix()
		}
		msg := fmt.Sprintf("Keel: this session has used %.0f%% of the account's %g-hour window (%.0f%% of a Pro window). It is a control session, so it is not limited.",
			pct, c.WindowHours, c.proPct(usd))
		d.event("warned", usd, msg)
		_ = json.NewEncoder(w).Encode(map[string]any{"systemMessage": msg})
		break
	}
	return nil
}
