package main

import (
	"errors"
	"fmt"
	"time"
)

// errAccountReserve marks an agent that cannot work because its account has reached the reserve:
// the budget hook then refuses every tool call, so the agent can only answer with nothing, and
// sending it again cannot help.
var errAccountReserve = errors.New("account reserve reached")

// accountReserve says why agents of the Keel account name ("" is the default account) cannot work
// now, or nil when they can. It decides as the budget hook does: from the account's latest measured
// reading, else Keel's estimate. An account the budget does not calibrate is never held back, since
// the hook does not enforce it either.
func accountReserve(name string, now time.Time) error {
	s, err := loadAccounts()
	if err != nil {
		return nil
	}
	n, a, err := s.resolve(name)
	if err != nil || a.ConfigDir == "" {
		return nil
	}
	c, err := loadConfig()
	if err != nil {
		return nil
	}
	acct, ok := c.Accounts[a.ConfigDir]
	if !ok || acct.USDPerPct <= 0 {
		return nil
	}
	room := accountRoom(c, a.ConfigDir, acct, now)
	if room.Pct > 0 {
		return nil
	}
	return fmt.Errorf("%w: account %s has used %.0f%% of its window (%s), and the last %.0f%% is kept for you, "+
		"so the budget refuses every tool call of an agent. Run the plan again when the window has room "+
		"(keel budget measure %s shows it), or with another account (--account)",
		errAccountReserve, n, room.UsedPct, room.Source, reservePct(acct), n)
}
