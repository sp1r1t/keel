package main

import (
	"errors"
	"fmt"
	"strings"
)

const regulateHelp = `keel regulate: the regulator, guidance for the shell commands an agent runs

  keel regulate explain [--role <role>] <command>

Shows how a command line is read (each simple command found, after wrappers such as
timeout and env are removed), the rule that decided each, and the decision for the whole
line: allow, ask, deny, or none (the agent's own permission prompt applies). Quote the
command, or give it as separate words. It needs no sandbox, so a rule can be checked
before it is used.

The regulator is guidance, not a security boundary: the sandbox and the broker are.
See: keel docs layers
`

func regulate(args []string) error {
	if len(args) == 0 || hasHelp(args) && args[0] != "explain" {
		fmt.Print(regulateHelp)
		return nil
	}
	if args[0] != "explain" {
		return fmt.Errorf("unknown regulate command %q (see keel regulate --help)", args[0])
	}
	args = args[1:]
	ctx := Context{}
	if len(args) >= 2 && args[0] == "--role" {
		ctx.Role, args = args[1], args[2:]
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		return errors.New("usage: keel regulate explain [--role <role>] <command>")
	}
	fmt.Print(explainVerdict(strings.Join(args, " "), ctx))
	return nil
}

// explainVerdict renders how a command line was decided.
func explainVerdict(line string, ctx Context) string {
	v := Regulate(line, ctx)
	var sb strings.Builder
	fmt.Fprintf(&sb, "command: %s\n", line)
	if len(v.Steps) == 0 {
		sb.WriteString("  (no command found)\n")
	}
	for _, s := range v.Steps {
		rule := s.RuleID
		if rule == "" {
			rule = "no rule matched"
		}
		fmt.Fprintf(&sb, "  %-5s %s   [%s]\n", s.Decision, strings.Join(s.Cmd.Words, " "), rule)
		if s.Reason != "" && s.Decision != DecAllow {
			fmt.Fprintf(&sb, "        %s\n", s.Reason)
		}
	}
	fmt.Fprintf(&sb, "decision: %s\n", v.Decision)
	return sb.String()
}
