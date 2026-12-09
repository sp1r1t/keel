package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const regulateHelp = `keel regulate: the regulator, guidance for the shell commands an agent runs

  keel regulate explain [--role <role>] [--project <folder>] <command>
  keel regulate init [<folder>]

explain applies the project's rules too: <folder>/.keel/regulator.json, found from the
current folder upward unless --project names one. init writes a starter file, with an allow
list guessed from the project's files, and never overwrites an existing one.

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
	if args[0] == "init" {
		return regulateInit(args[1:])
	}
	if args[0] != "explain" {
		return fmt.Errorf("unknown regulate command %q (see keel regulate --help)", args[0])
	}
	args = args[1:]
	ctx := Context{}
	project := ""
	for len(args) >= 2 && (args[0] == "--role" || args[0] == "--project") {
		if args[0] == "--role" {
			ctx.Role = args[1]
		} else {
			project = args[1]
		}
		args = args[2:]
	}
	if project == "" {
		project = "."
	}
	pr, err := findProjectRules(project)
	if err != nil {
		return err
	}
	ctx.Project = pr
	if pr != nil {
		fmt.Printf("project rules: %s\n", tilde(pr.Path))
	} else {
		fmt.Println("project rules: none (keel regulate init writes a starter file)")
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

func regulateInit(args []string) error {
	dir := "."
	if len(args) > 0 {
		dir = args[0]
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	p := filepath.Join(dir, projectRulesFile)
	if _, err := os.Stat(p); err == nil {
		return fmt.Errorf("%s exists; edit it, or delete it to start over", tilde(p))
	}
	f := starterRules(dir)
	if len(f.Allow) == 0 {
		f.Allow = []string{"make"}
	}
	b, _ := json.MarshalIndent(f, "", "  ")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s\n\n%s\n\nEdit it, then check a command:\n\n    keel regulate explain 'make test'\n", tilde(p), b)
	return nil
}
