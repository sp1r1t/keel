package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// resolveSession finds a session from its ID or any unique start of it: in the registry, which knows
// every session the hook has seen, host and sandbox alike, and in the transcripts of the accounts
// and of the sandboxes' agent homes. It returns the full ID and the session's transcript.
func resolveSession(c *Config, ref string) (string, string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.ContainsAny(ref, "/%_*?") {
		return "", "", fmt.Errorf("not a session ID: %q", ref)
	}
	found := map[string]string{} // id -> transcript ("" when unknown)
	if db, err := openRegistry(); err == nil {
		if rows, err := db.Query(`SELECT id, transcript FROM sessions WHERE substr(id, 1, ?) = ?`, len(ref), ref); err == nil {
			for rows.Next() {
				var id, tr string
				if rows.Scan(&id, &tr) == nil {
					found[id] = tr
				}
			}
			rows.Close()
		}
	}
	var dirs []string
	for acct := range c.Accounts {
		dirs = append(dirs, acct)
	}
	homes, _ := filepath.Glob(filepath.Join(homesRoot(), "*"))
	dirs = append(dirs, homes...)
	for _, d := range dirs {
		matches, _ := filepath.Glob(filepath.Join(d, "projects", "*", ref+"*.jsonl"))
		for _, m := range matches {
			id := strings.TrimSuffix(filepath.Base(m), ".jsonl")
			if tr, ok := found[id]; !ok || !exists(tr) {
				found[id] = m
			}
		}
	}
	var ids []string
	for id := range found {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	switch len(ids) {
	case 0:
		return "", "", fmt.Errorf("no session starts with %s (keel budget sessions lists them)", ref)
	case 1:
		if !exists(found[ids[0]]) {
			return "", "", fmt.Errorf("session %s has no transcript on this machine", ids[0])
		}
		return ids[0], found[ids[0]], nil
	}
	return "", "", fmt.Errorf("%d sessions start with %s; give more of the ID:\n  %s", len(ids), ref, strings.Join(ids, "\n  "))
}

func exists(p string) bool {
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}
