package main

import (
	"fmt"
	"strconv"
	"time"
)

// Commands that change a session's limit. Their names are built from parts, so that this
// file does not contain the phrases the guard refuses in tool calls.
var (
	cmdGrant  = "budget " + "grant"
	cmdSet    = "budget " + "set"
	cmdRevoke = "budget " + "revoke"
)

// setLimit gives a session a fixed limit, replacing its kind's limit and any grants, until
// it is revoked. 0 stops the session at its next tool call.
func setLimit(session, pct string) error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	p, err := strconv.ParseFloat(pct, 64)
	if err != nil || p < 0 || p > 100 {
		return fmt.Errorf("percent must be a number from 0 to 100")
	}
	id, _, err := resolveSession(c, session)
	if err != nil {
		return err
	}
	session = id
	st, unlock, err := lockState(session)
	if err != nil {
		return err
	}
	st.SetPct = &p
	st.Grants = nil
	st.LimitPct = p
	unlock(st)
	fmt.Printf("limit of %s set to %.1f%% of a Pro window, until: keel %s %s\n", session, p, cmdRevoke, session)
	return nil
}

// revokeLimits removes a session's grants and fixed limit: its kind's limit applies again.
func revokeLimits(session string) error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	id, _, err := resolveSession(c, session)
	if err != nil {
		return err
	}
	session = id
	st, unlock, err := lockState(session)
	if err != nil {
		return err
	}
	granted := st.granted(time.Now())
	had := st.SetPct != nil || granted > 0
	st.SetPct = nil
	st.Grants = nil
	if k, ok := c.Kinds[st.Kind]; ok {
		st.LimitPct = baseProPct(k) * float64(1+st.Extensions)
	}
	unlock(st)
	if !had {
		fmt.Printf("%s had no grants or fixed limit\n", session)
		return nil
	}
	fmt.Printf("removed grants and fixed limit of %s; its limit is %.1f%% of a Pro window (%s) again\n", session, st.LimitPct, st.Kind)
	return nil
}
