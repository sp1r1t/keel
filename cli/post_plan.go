package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Post-plan hooks: slash commands that keel run gives to one agent each after the last group,
// before the final gate. A hook is one of Keel's commands (cli/commands) or a command of the
// project (.claude/commands/<name>.md). Which hooks are on is set per project in .keel/run.json,
// else globally in run.json beside Keel's config, else defaultPostPlan.

var defaultPostPlan = []string{"simplify"}

var hookName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

const postPlanHelp = `keel run hooks: the slash commands keel run runs after a plan's last group

Usage:
  keel run hooks [<folder>]                     list the hooks that are on, and where that is set
  keel run hooks on <command> [--global] [<folder>]    turn a hook on
  keel run hooks off <command> [--global] [<folder>]   turn a hook off

After the last group, keel run starts one agent per hook, in order, with the
command's text as its task. It may change only the files the run's steps wrote,
must not change behaviour, and reports what it changed and left. The final gate
and the check agent run after it, so they judge its changes. A hook is one of
Keel's commands (simplify) or a command of the project in .claude/commands/.

The setting is the project's .keel/run.json, or with --global run.json beside
Keel's config; a project setting replaces the global one. Without either, simplify
is on. keel run --no-hooks skips them for one run.
`

type runSettings struct {
	PostPlan *[]string `json:"post_plan,omitempty"`
}

func projectRunSettingsPath(project string) string {
	return filepath.Join(project, ".keel", "run.json")
}
func globalRunSettingsPath() string { return filepath.Join(keelConfigDir(), "run.json") }

func loadRunSettings(path string) (runSettings, error) {
	var s runSettings
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// postPlanHooks returns the hooks that are on for the project, and where that is set.
func postPlanHooks(project string) ([]string, string, error) {
	for _, path := range []string{projectRunSettingsPath(project), globalRunSettingsPath()} {
		s, err := loadRunSettings(path)
		if err != nil {
			return nil, "", err
		}
		if s.PostPlan != nil {
			return *s.PostPlan, path, nil
		}
	}
	return defaultPostPlan, "default", nil
}

// hookCommand returns the text of a hook's command, without its front matter: the project's
// .claude/commands/<name>.md first, else Keel's own.
func hookCommand(project, name string) (string, error) {
	if !hookName.MatchString(name) {
		return "", fmt.Errorf("%q is not a command name", name)
	}
	data, err := os.ReadFile(filepath.Join(project, ".claude", "commands", name+".md"))
	if err != nil {
		if data, err = sandboxCommands.ReadFile("commands/" + name + ".md"); err != nil {
			return "", fmt.Errorf("no command %s: neither %s nor one of Keel's", name, tilde(filepath.Join(project, ".claude", "commands", name+".md")))
		}
	}
	return stripFrontMatter(string(data)), nil
}

func stripFrontMatter(s string) string {
	if rest, ok := strings.CutPrefix(s, "---\n"); ok {
		if i := strings.Index(rest, "\n---\n"); i >= 0 {
			return strings.TrimLeft(rest[i+len("\n---\n"):], "\n")
		}
	}
	return s
}

// runHooksCmd is keel run hooks.
func runHooksCmd(args []string) error {
	if hasHelp(args) {
		fmt.Print(postPlanHelp)
		return nil
	}
	global, args := takeFlag(args, "--global")
	var op, name, folder string
	if len(args) > 0 && (args[0] == "on" || args[0] == "off") {
		if len(args) < 2 {
			return fmt.Errorf("usage: keel run hooks %s <command> [--global] [<folder>]", args[0])
		}
		op, name, args = args[0], args[1], args[2:]
	}
	if len(args) > 1 {
		return errors.New("one folder only (see keel run hooks --help)")
	}
	if len(args) == 1 {
		folder = args[0]
	}
	project, err := filepath.Abs(folder)
	if err != nil {
		return err
	}
	hooks, from, err := postPlanHooks(project)
	if err != nil {
		return err
	}
	if op == "" {
		if len(hooks) == 0 {
			fmt.Printf("no post-plan hooks (%s)\n", describeFrom(from))
			return nil
		}
		fmt.Printf("post-plan hooks, in order (%s):\n", describeFrom(from))
		for _, h := range hooks {
			fmt.Printf("  /%s\n", h)
		}
		return nil
	}
	if op == "on" {
		if _, err := hookCommand(project, name); err != nil {
			return err
		}
	}
	path := projectRunSettingsPath(project)
	if global {
		path = globalRunSettingsPath()
	}
	s, err := loadRunSettings(path)
	if err != nil {
		return err
	}
	// Start from what is in effect there now, so turning one hook off keeps the others.
	list := slices.Clone(hooks)
	if s.PostPlan != nil {
		list = slices.Clone(*s.PostPlan)
	} else if global {
		list = slices.Clone(defaultPostPlan) // a global file without a setting: the default is in effect there
	}
	list = slices.DeleteFunc(list, func(h string) bool { return h == name })
	if op == "on" {
		list = append(list, name)
	}
	s.PostPlan = &list
	if err := writeRunSettings(path, s); err != nil {
		return err
	}
	fmt.Printf("/%s is %s after a plan's last group (%s)\n", name, op, tilde(path))
	if !global {
		fmt.Println("commit .keel/run.json so the setting travels with the project")
	}
	return nil
}

func describeFrom(from string) string {
	if from == "default" {
		return "Keel's default"
	}
	return "set in " + tilde(from)
}

func writeRunSettings(path string, s runSettings) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
