// keel is the command line of Keel, a guarded environment for coding agents.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const mainHelp = `keel: guardrails for coding agents

Usage:
  keel init [--account <dir>]                   create the agent homes for sandboxes
  keel accounts | account add|default|remove    the logins sandboxes use
  keel login [<account>]                        store an account's login
  keel start [--account <a>] [<folder>]         start a folder's planning room, run claude
  keel stop|delete [<folder>]                   stop or delete it
  keel agent claude [args]                      Claude in the sandbox, for Happier (keel-claude)
  keel agent cursor [args]                      Cursor CLI in the sandbox, for Happier (keel-cursor)
  keel agent codex [args]                       Codex in the sandbox, for Happier (keel-codex)
  keel resume [<session>|<folder>]              continue a sandbox session
  keel happier [install|remove]                 keep Keel sessions sandboxed when Happier restarts them
  keel sessions [--all]                         list sessions and their budget use
  keel budget status <session>                  show one session's usage and limit
  keel budget grant <session> <percent>         give a session more budget
  keel {{b}} set|revoke <session> ...          fix a session's limit, or undo grants
  keel budget hook                              run as a Claude Code hook
  keel broker init|install|add|list|check ...   run host commands for sandboxes
  keel regulate explain <command>               show how the regulator decides a command
  keel checks list|add|remove|edit|run|init     quality checks run on every file an agent edits
  keel quality list|on|off|table                switch quality capabilities on and off
  keel plan check|stages <plan>                 check an implementation plan for faults
  keel run <plan>|status <plan>                 execute a plan with worker agents; see where it stands
  keel branch [list|merge|drop]                 the keel/ branches plans run on; merge one into its base
  keel worker run [options] -- <prompt>         run one orchestrator agent in a factory floor (dev tool)
  keel docs [<topic>|search <words>]            documentation: concepts, how things work
  keel autocomplete [zsh|bash]                  install or update the shell completion
  keel completion zsh|bash                      print a shell completion script
  keel <command> -h                             help for a command

Examples:
  keel sessions
  keel budget grant 0184d612-28ac-42e0-864e-8fd17c105c5e 10
`

const budgetHelp = `keel budget: token budget for Claude Code sessions

Limits are shown and entered in percent of a Pro 5-hour window, counted
over the last 5 hours, the same on every account. A session that reaches
its limit gets one more base limit (an extension) while its account has
room, up to 8 base limits; then every tool call is denied and the agent
is told to write a handoff note and stop. When its account has room
again, the broker wakes it through Happier. Each account keeps a reserve
(5% on Max, 10% on Pro) for control sessions, which are never limited.

Usage:
  keel budget sessions                    sessions of the last day: kind, state,
                                          use and limit
  keel budget status <session>            show usage, limit, extensions, the
                                          account's room, agents, tokens
  keel {{b}} grant <session> <percent>   add percent of a Pro window for one window
  keel {{b}} set <session> <percent>     fix the limit at that value (replaces kind,
                                          extensions and grants) until revoked; 0 stops it
  keel {{b}} revoke <session>            remove grants and a fixed limit
  keel budget measure [<account>]         read the account's usage windows from the
                                          provider now (the broker does this every
                                          5 minutes while sessions run on it)
  keel budget hook                        run as a Claude Code hook (stdin JSON)

<session> is a session ID as listed by keel sessions.

Kinds (starting limit, subagents at once):
  main      25% of a Pro window, 4     sessions you start (the default)
  worker    6.25%, 2                   agents the orchestrator starts
  control   no limit, 2                your steering sessions: warned at 10%,
                                       25% and 50% of the account's window
Each subagent has its own starting limit of 6.25%, extended the same way,
and counts against its session too.

Changing limits:
  For one session now     keel {{b}} grant <session> <percent>
                          keel {{b}} set <session> <percent>   (exactly)
                          keel {{b}} revoke <session>          (back to default)
  For all sessions        edit the config file; applies at once:
                            "kinds": { "main": { "base_pro_pct": 25, "max_agents": 4 } }
                            "subagent_pro_pct": 6.25, "extension_ceiling": 8
                            "accounts": { "<dir>": { "usd_per_pct": 0.742, "reserve_pct": 5 } }
  For one new session     KEEL_BUDGET_PCT=40 claude
                          KEEL_KIND=control claude

Environment:
  KEEL_KIND             main, worker or control (default: "default_kind" in the config)
  KEEL_BUDGET_PCT       starting limit in percent of a Pro window, overrides the kind
  KEEL_BUDGET_CONFIG    config file: window, kinds, accounts, prices (default below)

Files (in Keel's config and state folders):
  budget.json           the config file
  budget/*.json         per-session usage, grants, extensions, agents
  budget/registry.db    the registry of sessions and budget events (SQLite)
  budget/measured/      each account's measured usage windows

Install as hooks in <config dir>/settings.json: PreToolUse (matcher ""),
SubagentStart and SubagentStop, each running "keel budget hook".
Agents cannot give themselves more: tool calls that mention the grant, set
or revoke commands, or Keel's config and state folders, are denied.

Default config file:
  KEEL_BUDGET_CONFIG    config file (default: ~/.config/keel/budget.json)`

func isHelp(a string) bool { return a == "-h" || a == "--help" || a == "help" }

func hasHelp(args []string) bool {
	for _, a := range args {
		if isHelp(a) {
			return true
		}
	}
	return false
}

func budget(args []string) error {
	if len(args) == 0 || hasHelp(args) {
		fmt.Print(strings.ReplaceAll(budgetHelp, "{{b}}", "budget"))
		return nil
	}
	switch args[0] {
	case "hook":
		if err := hook(); err != nil {
			// Fail open: a broken budget check must not stop all work.
			fmt.Fprintln(os.Stderr, "keel:", err)
		}
		return nil
	case "status":
		if len(args) != 2 {
			return errors.New("usage: keel budget status <session> (see keel budget --help)")
		}
		return status(args[1])
	case "measure":
		return measureCmd(args[1:])
	case "sessions":
		return budgetSessions()
	case "grant":
		if len(args) != 3 {
			return errors.New("usage: keel budget grant <session> <percent> (see keel budget --help)")
		}
		return grant(args[1], args[2])
	case "set":
		if len(args) != 3 {
			return fmt.Errorf("usage: keel %s <session> <percent> (see keel budget --help)", cmdSet)
		}
		return setLimit(args[1], args[2])
	case "revoke":
		if len(args) != 2 {
			return fmt.Errorf("usage: keel %s <session> (see keel budget --help)", cmdRevoke)
		}
		return revokeLimits(args[1])
	}
	return fmt.Errorf("unknown budget command %q (see keel budget --help)", args[0])
}

func main() {
	args := os.Args[1:]
	switch filepath.Base(os.Args[0]) {
	case "keel-claude", "keel-claude-auto", "keel-cursor", "keel-codex":
		// Started as the agent by another program, for example Happier: all arguments are the agent's.
		args = append([]string{"agent", strings.TrimPrefix(filepath.Base(os.Args[0]), "keel-")}, args...)
	}
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, strings.ReplaceAll(mainHelp, "{{b}}", "budget"))
		os.Exit(2)
	}
	var err error
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Print(strings.ReplaceAll(mainHelp, "{{b}}", "budget"))
	case "budget":
		err = budget(args[1:])
	case "init":
		err = keelInit(args[1:])
	case "accounts":
		err = accountsList()
	case "account":
		err = account(args[1:])
	case "login":
		err = keelLogin(args[1:])
	case "start":
		err = keelStart(args[1:])
	case "resume":
		err = keelResume(args[1:])
	case "stop":
		err = keelStop(args[1:], false)
	case "delete":
		err = keelStop(args[1:], true)
	case "broker":
		err = broker(args[1:])
	case "regulate":
		err = regulate(args[1:])
	case "checks":
		err = checksCmd(args[1:])
	case "quality":
		err = qualityCmd(args[1:])
	case "plan":
		err = planCmd(args[1:])
	case "run":
		err = planRunCmd(args[1:])
	case "branch":
		err = branchCmd(args[1:])
	case "worker":
		err = workerCmd(args[1:])
	case "happier":
		err = happierCommand(args[1:])
	case "agent":
		err = agentCommand(args[1:])
	case "docs":
		err = docsCmd(args[1:])
	case "completion":
		err = completion(args[1:])
	case "autocomplete":
		err = autocomplete(args[1:])
	case "sessions":
		if hasHelp(args[1:]) {
			fmt.Print(sessionsHelp)
		} else {
			err = sessions(args[1:])
		}
	default:
		err = fmt.Errorf("unknown command %q (see keel --help)", args[0])
	}
	if err != nil {
		prog.Done("")
		fmt.Fprintln(os.Stderr, "keel:", err)
		os.Exit(1)
	}
}
