package main

import (
	"strings"
)

// Which account a start or resume uses when --account is not given. Switching a sandbox's login
// ends the login of every session still running in it, so Keel never switches on its own: a
// session resumes on the account it last ran on, and a folder keeps the login its sandbox has.

// sessionAccountName is the Keel account the registry last saw the session run on, or "".
func sessionAccountName(id string) string {
	db, err := openRegistry()
	if err != nil {
		return ""
	}
	defer db.Close()
	var dir string
	if err := db.QueryRow(`SELECT account FROM sessions WHERE id = ?`, id).Scan(&dir); err != nil {
		return ""
	}
	return keelAccountName(dir)
}

// sandboxAccountName is the Keel account whose login the sandbox has attached, or "" when it has
// none, or more than one, or the sandbox does not run.
func sandboxAccountName(sandbox string) string {
	if sandboxPhase(sandbox) == "" {
		return ""
	}
	have, err := attachedKeelProviders(sandbox)
	if err != nil || len(have) != 1 {
		return ""
	}
	return strings.TrimPrefix(have[0], "keel-")
}

// keepAccount picks the account for a start or resume: the one asked for, else the given guesses
// in order, else "" (the default account).
func keepAccount(asked string, guesses ...func() string) string {
	if asked != "" {
		return asked
	}
	for _, g := range guesses {
		if a := g(); a != "" {
			if s, err := loadAccounts(); err == nil && s.Accounts[a] != nil {
				return a
			}
		}
	}
	return ""
}
