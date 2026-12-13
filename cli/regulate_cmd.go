package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const regulateHelpText = `keel regulate: the regulator, which checks the shell commands an agent runs

  keel regulate list [--global] [--project <folder>]
  keel regulate add allow|ask|deny <command> [--reason <text>] [--global]
  keel regulate remove [allow|ask|deny] <command> [--global]
  keel regulate edit [--global]
  keel regulate explain [--role <role>] [--project <folder>] <command>
  keel regulate init [<folder>]

Rules live in two files, both JSON: the project's .keel/regulator.json, and your own
{{config}}/regulator.json (--global), which applies to every project. Without --global,
a command works on the project of the current folder (found upward), or --project <folder>.

  list      the rules in the order they are checked, each with its source: project,
            global or default. With --global: only the entries of your own file.
  add       adds a command. A command is matched word by word, after wrappers such as
            timeout are removed: "npm run" matches "npm run lint", and * matches any one
            word. ask and deny need a reason, which is what the agent is told. Anything
            left out is asked for.
  remove    removes the entries with that command.
  edit      opens the file in $EDITOR and saves it only if it is valid.
  explain   shows how a command line is read and which rule decides each command.
  init      writes a starter project file, guessed from the project's files. It never
            overwrites one.

Order: the project's denies and asks, yours, the built-in denies (nobody can allow remote
git or sudo), the project's allows, yours, then the other built-ins.

The regulator is part of the factory, not a security boundary: the sandbox and the broker are.
See: keel docs regulator
`

func regulateHelp() string {
	return strings.ReplaceAll(regulateHelpText, "{{config}}", tilde(filepath.Dir(globalRulesPath())))
}

func regulate(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Print(regulateHelp())
		return nil
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "explain":
		return regulateExplain(rest)
	case "init":
		return regulateInit(rest)
	case "list":
		return regulateList(rest)
	case "add":
		return regulateAdd(rest)
	case "remove":
		return regulateRemove(rest)
	case "edit":
		return regulateEdit(rest)
	}
	return fmt.Errorf("unknown regulate command %q (see keel regulate --help)", sub)
}

// regFlags are the options the regulate commands share; the rest are positional words.
type regFlags struct {
	global  bool
	project string
	role    string
	reason  string
	entries bool
	words   []string
}

func parseRegFlags(args []string) (regFlags, error) {
	var f regFlags
	for i := 0; i < len(args); i++ {
		a := args[i]
		value := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s needs a value", a)
			}
			i++
			return args[i], nil
		}
		var err error
		switch a {
		case "--global":
			f.global = true
		case "--project":
			f.project, err = value()
		case "--role":
			f.role, err = value()
		case "--reason":
			f.reason, err = value()
		case "--entries":
			f.entries = true
		default:
			f.words = append(f.words, a)
		}
		if err != nil {
			return f, err
		}
	}
	return f, nil
}

// target returns the rule set a command works on, and where it will be saved. The set is empty
// (not nil) when its file does not exist yet.
func (f regFlags) target() (*RuleSet, error) {
	if f.global {
		p := globalRulesPath()
		r, err := loadRuleFile(p)
		if err != nil {
			return nil, err
		}
		if r == nil {
			r = &RuleSet{Path: p}
		}
		return r, nil
	}
	dir := f.project
	if dir == "" {
		dir = "."
	}
	r, err := findProjectRules(dir)
	if err != nil {
		return nil, err
	}
	if r == nil {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		r = &RuleSet{Path: filepath.Join(abs, projectRulesFile)}
	}
	return r, nil
}

func (f regFlags) context() (Context, error) {
	g, err := loadGlobalRules()
	if err != nil {
		return Context{}, err
	}
	dir := f.project
	if dir == "" {
		dir = "."
	}
	p, err := findProjectRules(dir)
	if err != nil {
		return Context{}, err
	}
	return Context{Role: f.role, Global: g, Project: p}, nil
}

func scopeName(global bool) string {
	if global {
		return "global"
	}
	return "project"
}

func regulateExplain(args []string) error {
	f, err := parseRegFlags(args)
	if err != nil {
		return err
	}
	if len(f.words) == 0 {
		return errors.New("usage: keel regulate explain [--role <role>] [--project <folder>] <command>")
	}
	ctx, err := f.context()
	if err != nil {
		return err
	}
	for _, s := range []struct {
		name string
		r    *RuleSet
	}{{"global rules", ctx.Global}, {"project rules", ctx.Project}} {
		if s.r != nil {
			fmt.Printf("%s: %s\n", s.name, tilde(s.r.Path))
		}
	}
	fmt.Print(explainVerdict(strings.Join(f.words, " "), ctx))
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

// ruleSource names where a rule comes from, by its id.
func ruleSource(id string) string {
	switch {
	case strings.HasPrefix(id, "project-"):
		return "project"
	case strings.HasPrefix(id, "global-"):
		return "global"
	case strings.HasPrefix(id, "standard-"):
		return "standard"
	}
	return "default"
}

func regulateList(args []string) error {
	f, err := parseRegFlags(args)
	if err != nil {
		return err
	}
	if len(f.words) > 0 {
		return errors.New("usage: keel regulate list [--global] [--project <folder>]")
	}
	if f.entries { // for shell completion: the entries of the file that remove works on
		set, err := f.target()
		if err != nil {
			return nil
		}
		for _, a := range set.Allow {
			fmt.Printf("%s\tallow\n", normalize(a))
		}
		for _, x := range set.Ask {
			fmt.Printf("%s\task\n", normalize(x.Command))
		}
		for _, x := range set.Deny {
			fmt.Printf("%s\tdeny\n", normalize(x.Command))
		}
		return nil
	}
	var rules []Rule
	if f.global {
		g, err := loadGlobalRules()
		if err != nil {
			return err
		}
		if g == nil {
			fmt.Printf("no global rules yet (%s). Add one: keel regulate add allow <command> --global\n", tilde(globalRulesPath()))
			return nil
		}
		rules = g.rules("global", DecDeny, DecAsk, DecAllow)
		fmt.Printf("global rules in %s\n\n", tilde(g.Path))
	} else {
		ctx, err := f.context()
		if err != nil {
			return err
		}
		rules = rulesFor(ctx.Global, ctx.Project)
		fmt.Println("rules in the order they are checked; the first match decides")
		for _, s := range []struct {
			name string
			r    *RuleSet
		}{{"global", ctx.Global}, {"project", ctx.Project}} {
			if s.r != nil {
				fmt.Printf("%s file: %s\n", s.name, tilde(s.r.Path))
			} else {
				fmt.Printf("%s file: none\n", s.name)
			}
		}
		fmt.Println()
	}
	for _, r := range rules {
		fmt.Printf("%-5s [%s] %s\n", r.Decision, ruleSource(r.ID), r.Desc)
		if r.Decision != DecAllow && r.Reason != nil {
			fmt.Printf("      %s\n", r.Reason(Cmd{Original: "<command>"}))
		}
	}
	return nil
}

func parseKind(s string) (Decision, error) {
	switch s {
	case "allow":
		return DecAllow, nil
	case "ask":
		return DecAsk, nil
	case "deny":
		return DecDeny, nil
	}
	return DecNone, fmt.Errorf("%q is not allow, ask or deny", s)
}

func normalize(s string) string { return strings.Join(strings.Fields(s), " ") }

func regulateAdd(args []string) error {
	f, err := parseRegFlags(args)
	if err != nil {
		return err
	}
	var kindWord string
	if len(f.words) > 0 {
		kindWord, f.words = f.words[0], f.words[1:]
	}
	if kindWord == "" {
		if kindWord, err = ask("Decision (allow, ask, deny)", "", completeChoices([]string{"allow", "ask", "deny"}), false); err != nil {
			return err
		}
	}
	kind, err := parseKind(kindWord)
	if err != nil {
		return err
	}
	command := normalize(strings.Join(f.words, " "))
	if command == "" {
		if command, err = ask("Command (for example: npm run *)", "", nil, false); err != nil {
			return err
		}
		command = normalize(command)
	}
	if command == "" {
		return errors.New("no command given")
	}
	reason := strings.TrimSpace(f.reason)
	if kind != DecAllow && reason == "" {
		if reason, err = ask("Reason, what the agent is told", "", nil, false); err != nil {
			return err
		}
		if reason = strings.TrimSpace(reason); reason == "" {
			return fmt.Errorf("%s needs a reason: it is what the agent is told", kind)
		}
	}
	set, err := f.target()
	if err != nil {
		return err
	}
	switch kind {
	case DecAllow:
		if hasWord(set.Allow, command) {
			fmt.Printf("already allowed in the %s rules: %s\n", scopeName(f.global), command)
			return nil
		}
		set.Allow = append(set.Allow, command)
	case DecAsk:
		if hasCommand(set.Ask, command) {
			fmt.Printf("already asked about in the %s rules: %s\n", scopeName(f.global), command)
			return nil
		}
		set.Ask = append(set.Ask, ProjectRule{Command: command, Reason: reason})
	case DecDeny:
		if hasCommand(set.Deny, command) {
			fmt.Printf("already denied in the %s rules: %s\n", scopeName(f.global), command)
			return nil
		}
		set.Deny = append(set.Deny, ProjectRule{Command: command, Reason: reason})
	}
	if err := set.save(); err != nil {
		return err
	}
	fmt.Printf("%s %q in the %s rules (%s)\n", kind, command, scopeName(f.global), tilde(set.Path))
	if kind == DecAllow {
		if ctx, err := f.context(); err == nil {
			probe := strings.ReplaceAll(command, "*", "x")
			if v := Regulate(probe, ctx); v.Decision == DecDeny {
				for _, s := range v.Steps {
					if s.Decision == DecDeny && ruleSource(s.RuleID) == "default" {
						fmt.Printf("note: the built-in rule %s still denies this; a rule of yours cannot allow it.\n", s.RuleID)
					}
				}
			}
		}
	}
	return nil
}

func hasWord(l []string, s string) bool {
	for _, x := range l {
		if normalize(x) == s {
			return true
		}
	}
	return false
}

func hasCommand(l []ProjectRule, s string) bool {
	for _, x := range l {
		if normalize(x.Command) == s {
			return true
		}
	}
	return false
}

func regulateRemove(args []string) error {
	f, err := parseRegFlags(args)
	if err != nil {
		return err
	}
	kinds := []Decision{DecAllow, DecAsk, DecDeny}
	if len(f.words) > 1 {
		if k, err := parseKind(f.words[0]); err == nil {
			kinds, f.words = []Decision{k}, f.words[1:]
		}
	}
	command := normalize(strings.Join(f.words, " "))
	if command == "" {
		return errors.New("usage: keel regulate remove [allow|ask|deny] <command> [--global]")
	}
	set, err := f.target()
	if err != nil {
		return err
	}
	var removed []string
	for _, k := range kinds {
		switch k {
		case DecAllow:
			var keep []string
			for _, x := range set.Allow {
				if normalize(x) == command {
					removed = append(removed, "allow")
				} else {
					keep = append(keep, x)
				}
			}
			set.Allow = keep
		case DecAsk, DecDeny:
			list := &set.Ask
			if k == DecDeny {
				list = &set.Deny
			}
			var keep []ProjectRule
			for _, x := range *list {
				if normalize(x.Command) == command {
					removed = append(removed, k.String())
				} else {
					keep = append(keep, x)
				}
			}
			*list = keep
		}
	}
	if len(removed) == 0 {
		return fmt.Errorf("no %s rule for %q in %s (keel regulate list shows them)", scopeName(f.global), command, tilde(set.Path))
	}
	if err := set.save(); err != nil {
		return err
	}
	fmt.Printf("removed %s %q from the %s rules (%s)\n", strings.Join(removed, " and "), command, scopeName(f.global), tilde(set.Path))
	return nil
}

func regulateEdit(args []string) error {
	f, err := parseRegFlags(args)
	if err != nil {
		return err
	}
	if len(f.words) > 0 {
		return errors.New("usage: keel regulate edit [--global] [--project <folder>]")
	}
	set, err := f.target()
	if err != nil {
		return err
	}
	orig, err := os.ReadFile(set.Path)
	if errors.Is(err, os.ErrNotExist) {
		seed := projectFile{}
		if !f.global {
			seed = starterRules(filepath.Dir(filepath.Dir(set.Path)))
		}
		if len(seed.Allow) == 0 && len(seed.Ask) == 0 && len(seed.Deny) == 0 {
			seed.Allow = []string{}
		}
		orig, _ = json.MarshalIndent(seed, "", "  ")
	} else if err != nil {
		return err
	}
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	tmp, err := os.CreateTemp("", "keel-regulator-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	tmp.Close()
	content := append(bytes.TrimRight(orig, "\n"), '\n')
	for {
		if err := os.WriteFile(tmp.Name(), content, 0o600); err != nil {
			return err
		}
		cmd := exec.Command("sh", "-c", editor+` "$1"`, "sh", tmp.Name())
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("editor: %w", err)
		}
		edited, err := os.ReadFile(tmp.Name())
		if err != nil {
			return err
		}
		if _, perr := parseRuleSet(set.Path, edited); perr != nil {
			fmt.Fprintln(os.Stderr, "keel:", perr)
			content = edited
			if again, err := confirm("Edit again?", true); err != nil || !again {
				return fmt.Errorf("not saved; %s is unchanged", tilde(set.Path))
			}
			continue
		}
		if bytes.Equal(bytes.TrimSpace(edited), bytes.TrimSpace(orig)) {
			fmt.Println("no changes")
			return nil
		}
		if err := writeRuleFile(set.Path, edited); err != nil {
			return err
		}
		fmt.Printf("saved %s\n", tilde(set.Path))
		return nil
	}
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
	if err := writeRuleFile(p, b); err != nil {
		return err
	}
	fmt.Printf("wrote %s\n\n%s\n\nEdit it, then check a command:\n\n    keel regulate explain 'make test'\n", tilde(p), b)
	return nil
}
