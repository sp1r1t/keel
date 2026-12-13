package main

import "testing"

func TestKeepAccount(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := (&AccountStore{Default: "a", Accounts: map[string]*KeelAccount{"a": {Provider: "anthropic"}, "w": {Provider: "anthropic"}}}).save(); err != nil {
		t.Fatal(err)
	}
	none := func() string { return "" }
	gone := func() string { return "deleted" }
	work := func() string { return "w" }
	if got := keepAccount("a", work); got != "a" {
		t.Errorf("asked for a: %q", got)
	}
	if got := keepAccount("", none, gone, work); got != "w" {
		t.Errorf("first known guess: %q", got)
	}
	if got := keepAccount("", none); got != "" {
		t.Errorf("no guess: %q, want the default", got)
	}
}
