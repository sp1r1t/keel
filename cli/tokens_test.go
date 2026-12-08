package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSessionTokens(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-10 * time.Hour).Format(time.RFC3339Nano)
	recent := now.Add(-time.Hour).Format(time.RFC3339Nano)
	tr := filepath.Join(dir, "s1.jsonl")
	// m1 is old and written in two parts; m2 is recent.
	os.WriteFile(tr, []byte(`{"type":"user","message":{"content":"hi"}}
{"type":"assistant","timestamp":"`+old+`","requestId":"r1","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":10,"cache_creation_input_tokens":1000,"cache_read_input_tokens":5000,"output_tokens":50}}}
{"type":"assistant","timestamp":"`+old+`","requestId":"r1","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":10,"cache_creation_input_tokens":1000,"cache_read_input_tokens":5000,"output_tokens":50}}}
{"type":"assistant","timestamp":"`+recent+`","requestId":"r2","message":{"id":"m2","model":"claude-opus-5-5","usage":{"input_tokens":3,"cache_creation_input_tokens":200,"cache_read_input_tokens":6000,"output_tokens":7}}}
`), 0o644)
	os.MkdirAll(filepath.Join(dir, "s1", "subagents"), 0o755)
	os.WriteFile(filepath.Join(dir, "s1", "subagents", "a.jsonl"), []byte(`{"type":"assistant","timestamp":"`+recent+`","requestId":"r3","message":{"id":"m3","model":"claude-haiku-5-5","usage":{"input_tokens":1,"cache_creation_input_tokens":0,"cache_read_input_tokens":100,"output_tokens":2}}}
`), 0o644)
	c := &Config{WindowHours: 5, CacheWriteFactor: 1.25, Prices: map[string]Price{
		"opus": {Input: 4, Output: 20, CacheRead: 0.2}, "haiku": {Input: 1, Output: 5, CacheRead: 0.1}}}

	total, window := sessionTokens(c, tr, "s1", now)
	if want := (Tokens{In: 14, Out: 59, CacheRead: 11100, CacheWrite: 1200}); total != want {
		t.Errorf("total = %+v, want %+v", total, want)
	}
	if want := (Tokens{In: 4, Out: 9, CacheRead: 6100, CacheWrite: 200}); window != want {
		t.Errorf("window = %+v, want %+v", window, want)
	}
	if got := (Tokens{In: 1234, Out: 999, CacheRead: 40.1e6, CacheWrite: 2.3e6}).String(); got != "input 42.4M (cache read 40.1M, cache write 2.3M, uncached 1k), output 999" {
		t.Errorf("String() = %q", got)
	}
}
