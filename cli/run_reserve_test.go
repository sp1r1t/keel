package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An account at its reserve holds a run's agents back with the reason, so the run says "account
// reserve reached" rather than that the agent's answer was empty.
func TestAccountReserve(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("KEEL_BUDGET_CONFIG", filepath.Join(cfg, "budget.json"))
	t.Setenv("HOME", t.TempDir())
	os.WriteFile(filepath.Join(cfg, "accounts.json"), []byte(`{"default": "full", "accounts": {
		"full": {"provider": "anthropic", "config_dir": "/x/full"},
		"free": {"provider": "anthropic", "config_dir": "/x/free"},
		"raw": {"provider": "anthropic", "config_dir": "/x/raw"}}}`), 0o644)
	os.WriteFile(filepath.Join(cfg, "budget.json"), []byte(`{"accounts": {
		"/x/full": {"usd_per_pct": 0.85}, "/x/free": {"usd_per_pct": 0.85}}}`), 0o644)
	now := time.Now()
	reading := func(pct float64) Reading {
		return Reading{Taken: now.Unix(), Source: "probe", Windows: []MeasuredWindow{{Name: "5h", UsedPct: pct, ResetsAt: now.Add(time.Hour).Unix()}}}
	}
	if err := recordReading("full", "anthropic", reading(96)); err != nil {
		t.Fatal(err)
	}
	if err := recordReading("free", "anthropic", reading(40)); err != nil {
		t.Fatal(err)
	}

	err := accountReserve("", now) // the default account, full
	if !errors.Is(err, errAccountReserve) || !strings.Contains(err.Error(), "account full has used 96%") || !strings.Contains(err.Error(), "--account") {
		t.Fatalf("default account at 96%%: %v", err)
	}
	if err := accountReserve("free", now); err != nil {
		t.Fatalf("an account with room: %v", err)
	}
	// Not calibrated: the budget hook does not enforce it, so neither does the run.
	if err := accountReserve("raw", now); err != nil {
		t.Fatalf("an uncalibrated account: %v", err)
	}
	// Once the window resets, the reading no longer counts.
	if err := accountReserve("full", now.Add(2*time.Hour)); err != nil {
		t.Fatalf("after the reset: %v", err)
	}
}
