package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUnifiedWindows(t *testing.T) {
	h := http.Header{}
	h.Set("anthropic-ratelimit-unified-5h-utilization", "0.52")
	h.Set("anthropic-ratelimit-unified-5h-reset", "1797099600")
	h.Set("anthropic-ratelimit-unified-5h-status", "allowed")
	h.Set("anthropic-ratelimit-unified-7d-utilization", "0.21")
	h.Set("anthropic-ratelimit-unified-7d-reset", "1797490800")
	h.Set("anthropic-ratelimit-unified-representative-claim", "five_hour")
	ws, claim := unifiedWindows(h)
	if len(ws) != 2 || ws[0].Name != "5h" || ws[0].UsedPct != 52 || ws[0].ResetsAt != 1797099600 || ws[0].Status != "allowed" ||
		ws[1].Name != "7d" || ws[1].UsedPct != 21 || claim != "5h" {
		t.Errorf("windows %+v claim %q", ws, claim)
	}
	if ws, _ := unifiedWindows(http.Header{}); len(ws) != 0 {
		t.Errorf("windows without headers: %+v", ws)
	}
}

func TestProbeAnthropic(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.Header().Set("anthropic-ratelimit-unified-5h-utilization", "1.0")
		w.Header().Set("anthropic-ratelimit-unified-5h-reset", "100")
		w.Header().Set("anthropic-ratelimit-unified-5h-status", "rejected")
		w.WriteHeader(http.StatusTooManyRequests) // at the limit: headers still count
	}))
	defer srv.Close()
	old := anthropicMessagesURL
	anthropicMessagesURL = srv.URL
	defer func() { anthropicMessagesURL = old }()

	r := probeAnthropic("tok", time.Unix(50, 0))
	if auth != "Bearer tok" || r.Err != "" || r.Taken != 50 || r.window("5h") == nil || r.window("5h").UsedPct != 100 || r.window("5h").Status != "rejected" {
		t.Errorf("reading %+v auth %q", r, auth)
	}

	anthropicMessagesURL = srv.URL + "/none"
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":"no"}`)
	})
	if r := probeAnthropic("tok", time.Now()); !strings.Contains(r.Err, "HTTP 403") {
		t.Errorf("error %q", r.Err)
	}
}

func TestRecordReadingKeepsLastDay(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for i := 0; i < keepReadings+5; i++ {
		if err := recordReading("a", "anthropic", Reading{Taken: int64(i), Source: "probe"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := recordReading("a", "anthropic", Reading{Taken: 9999, Err: "down"}); err != nil {
		t.Fatal(err)
	}
	m, err := loadMeasured("a")
	if err != nil || len(m.Readings) != keepReadings || m.Readings[0].Taken != 6 || m.Provider != "anthropic" {
		t.Fatalf("readings %d first %+v err %v", len(m.Readings), m.Readings[0], err)
	}
	if l := m.latest(); l == nil || l.Taken != keepReadings+4 {
		t.Errorf("latest %+v: the newest reading without an error", l)
	}
}

func TestActiveAccounts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	os.MkdirAll(stateDir(), 0o700)
	write := func(session, account string, mod time.Time) {
		p := filepath.Join(stateDir(), session+".json")
		os.WriteFile(p, []byte(`{"account":"`+account+`"}`), 0o600)
		os.Chtimes(p, mod, mod)
	}
	now := time.Now()
	write("s1", "/h/.claude-7bit", now.Add(-2*time.Minute))
	write("s2", "/h/.claude-work", now.Add(-time.Hour)) // idle: probing it could start a window
	write("s3", "/h/.claude-other", now)                // no Keel account
	s := &AccountStore{Accounts: map[string]*KeelAccount{
		"7bit": {Provider: "anthropic", ConfigDir: "/h/.claude-7bit"},
		"work": {Provider: "anthropic", ConfigDir: "/h/.claude-work"},
	}}
	if got := activeAccounts(s, now); len(got) != 1 || got[0] != "7bit" {
		t.Errorf("active %v", got)
	}
}

func TestLastCodexWindows(t *testing.T) {
	ev := func(p, s float64) string {
		return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":%g,"window_minutes":300,"resets_at":10},"secondary":{"used_percent":%g,"window_minutes":10080,"resets_at":20}}}}`, p, s)
	}
	in := strings.Join([]string{`{"type":"session_meta"}`, ev(3, 1), `{"type":"event_msg","payload":{"type":"token_count"}}`, ev(7, 2)}, "\n")
	ws := lastCodexWindows(strings.NewReader(in))
	if len(ws) != 2 || ws[0].Name != "5h" || ws[0].UsedPct != 7 || ws[1].Name != "7d" || ws[1].UsedPct != 2 || ws[1].ResetsAt != 20 {
		t.Errorf("windows %+v", ws)
	}
}

func TestMeasuredUSDPerPct(t *testing.T) {
	r := func(taken int64, used float64, reset int64, usd float64) Reading {
		return Reading{Taken: taken, Windows: []MeasuredWindow{{Name: "5h", UsedPct: used, ResetsAt: reset}}, TrackedUSD: &usd}
	}
	old := Reading{Taken: 0, Windows: []MeasuredWindow{{Name: "5h", UsedPct: 5, ResetsAt: 100}}} // recorded before tracked_usd
	m := &Measured{Readings: []Reading{
		old, r(5, 10, 100, 9), // no growth before it is known: its 5 points are counted with $9
		r(10, 14, 100, 1), {Taken: 15, Err: "down"}, r(20, 16, 100, 1), r(25, 16, 100, 2), // flat: its $2 counts
		r(30, 1, 200, 5), // a new window: no growth counted across the reset
		r(40, 3, 200, 1),
	}}
	usd, growth, ok := measuredUSDPerPct(m)
	// growth 5 + 4 + 2 + 0 + 2 = 13 points for $9 + $1 + $1 + $2 + $1
	if !ok || growth != 13 || fmt.Sprintf("%.4f", usd) != "1.0769" {
		t.Errorf("usd %v growth %v ok %v", usd, growth, ok)
	}
	if _, _, ok := measuredUSDPerPct(&Measured{Readings: []Reading{old, {Taken: 1, Windows: []MeasuredWindow{{Name: "5h", UsedPct: 20, ResetsAt: 100}}}}}); ok {
		t.Error("calibration from readings without a recorded cost")
	}
}

func TestRecordReadingTracksCostAndHistory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := (&AccountStore{Accounts: map[string]*KeelAccount{"a": {Provider: "anthropic", ConfigDir: "/cfg/a"}}}).save(); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(stateDir(), 0o700)
	st := State{Account: "/cfg/a", Entries: map[string]Entry{
		"m1": {TS: 50, Cost: 2}, "m2": {TS: 150, Cost: 3}, "m3": {TS: 250, Cost: 4}}}
	b, _ := json.Marshal(st)
	os.WriteFile(filepath.Join(stateDir(), "s.json"), b, 0o600)
	w := []MeasuredWindow{{Name: "5h", UsedPct: 1, ResetsAt: 999}}
	for _, rd := range []Reading{{Taken: 100, Windows: w}, {Taken: 120, Err: "down"}, {Taken: 200, Windows: w}} {
		if err := recordReading("a", "anthropic", rd); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := loadMeasured("a")
	if m.Readings[0].TrackedUSD != nil || m.Readings[1].TrackedUSD != nil {
		t.Errorf("first reading or error reading got a cost: %+v", m.Readings[:2])
	}
	if u := m.Readings[2].TrackedUSD; u == nil || *u != 3 {
		t.Errorf("cost since the last good reading: %v, want 3", u)
	}
	h, _ := os.ReadFile(filepath.Join(measuredDir(), "a.history.jsonl"))
	if n := strings.Count(string(h), "\n"); n != 3 {
		t.Errorf("history has %d lines, want 3", n)
	}
}

func TestDescribeReading(t *testing.T) {
	now := time.Date(2026, 12, 12, 16, 50, 0, 0, time.Local)
	r := &Reading{Taken: now.Add(-4 * time.Minute).Unix(), Source: "probe", Windows: []MeasuredWindow{
		{Name: "5h", UsedPct: 52, ResetsAt: time.Date(2026, 12, 12, 19, 20, 0, 0, time.Local).Unix(), Status: "allowed"},
		{Name: "7d", UsedPct: 21, ResetsAt: time.Date(2026, 12, 17, 8, 0, 0, 0, time.Local).Unix(), Status: "allowed_warning"},
	}}
	want := "5h 52% (resets 19:20), 7d 21% (resets Thu 08:00) allowed_warning, 4m ago (probe)"
	if got := describeReading(r, now); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestAccountWindowStart(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := (&AccountStore{Accounts: map[string]*KeelAccount{"a": {Provider: "anthropic", ConfigDir: "/cfg/a"}}}).save(); err != nil {
		t.Fatal(err)
	}
	c := &Config{WindowHours: 5}
	now := time.Unix(100_000, 0)
	rolling := now.Unix() - 5*3600
	if got := accountWindowStart(c, "/cfg/a", now); got != rolling {
		t.Errorf("no reading: %d, want the last 5 hours %d", got, rolling)
	}
	reading := func(resets int64) {
		recordReading("a", "anthropic", Reading{Taken: now.Unix() - 60, Windows: []MeasuredWindow{{Name: "5h", UsedPct: 50, ResetsAt: resets}}})
	}
	reading(now.Unix() + 2*3600) // the window began 3 hours ago
	if got := accountWindowStart(c, "/cfg/a", now); got != now.Unix()-3*3600 {
		t.Errorf("running window: %d, want %d", got, now.Unix()-3*3600)
	}
	reading(now.Unix() - 600) // reset 10 minutes ago: nothing before the reset counts
	if got := accountWindowStart(c, "/cfg/a", now); got != now.Unix()-600 {
		t.Errorf("reset window: %d, want %d", got, now.Unix()-600)
	}
	if got := accountWindowStart(c, "/cfg/other", now); got != rolling {
		t.Errorf("unknown account: %d, want %d", got, rolling)
	}
}
