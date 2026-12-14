package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"keel/checks"
	"keel/complexity"
	"keel/deadcode"
	"keel/duplication"
	"keel/quality"
)

const qualityHelpText = `keel quality: switch quality capabilities on and off

  keel quality list [--global] [--project <folder>]
  keel quality on <capability> [--global] [--project <folder>]
  keel quality off <capability> [--global] [--project <folder>]
  keel quality table

A capability is one kind of quality measure, such as complexity, duplication, dead code or
mutation testing, with one tool for each language. A capability that is on is the quality
check with its id in the project's .keel/checks.json, or in your own checks (--global).

  list   each capability: on or off, and whether it is built yet.
  on     adds the capability's check, for the languages the project has. Run it again to
         replace an edited check with keel's current one.
  off    removes it.
  table  the table of capabilities and languages, as Markdown.

See: keel docs quality
`

func qualityCmd(args []string) error {
	if len(args) == 0 || isHelp(args[0]) || args[0] == "help" {
		fmt.Print(qualityHelpText)
		return nil
	}
	switch args[0] {
	case "table":
		fmt.Print(quality.Table())
		return nil
	case "list":
		return qualityList(args[1:])
	case "on":
		return qualitySwitch(args[1:], true)
	case "off":
		return qualitySwitch(args[1:], false)
	}
	return fmt.Errorf("unknown quality command %q (see keel quality --help)", args[0])
}

func qualityList(args []string) error {
	f, err := parseCheckFlags(args)
	if err != nil {
		return err
	}
	if len(f.words) > 0 || f.run != nil {
		return errors.New("usage: keel quality list [--global] [--project <folder>]")
	}
	set, err := f.target()
	if err != nil {
		return err
	}
	for _, c := range quality.Capabilities {
		state := "off"
		if i := checkIndex(set, c.ID); i >= 0 {
			state = "on: " + strings.Join(set.Checks[i].Files, ", ")
		} else if !c.Built() {
			state = "not built yet"
		}
		fmt.Printf("%-12s %s\n%-12s %s; runs %s\n", c.ID, state, "", c.Summary, c.When)
	}
	return nil
}

func qualitySwitch(args []string, on bool) error {
	f, err := parseCheckFlags(args)
	if err != nil {
		return err
	}
	verb := map[bool]string{true: "on", false: "off"}[on]
	if len(f.words) != 1 || f.run != nil {
		return fmt.Errorf("usage: keel quality %s <capability> [--global] [--project <folder>]", verb)
	}
	c, err := quality.Find(f.words[0])
	if err != nil {
		return err
	}
	set, err := f.target()
	if err != nil {
		return err
	}
	i := checkIndex(set, c.ID)
	if !on {
		if i < 0 {
			fmt.Printf("%s is already off in the %s checks (%s)\n", c.ID, scopeName(f.global), tilde(set.Path))
			return nil
		}
		set.Checks = append(set.Checks[:i], set.Checks[i+1:]...)
		if err := saveChecks(f, set); err != nil {
			return err
		}
		fmt.Printf("%s is off in the %s checks (%s)\n", c.ID, scopeName(f.global), tilde(set.Path))
		return nil
	}
	if !c.Built() {
		return fmt.Errorf("%s is designed but not built yet (see keel quality table)", c.ID)
	}
	dir, err := filepath.Abs(filepath.Dir(filepath.Dir(set.Path)))
	if err != nil {
		return err
	}
	if f.global {
		dir = ""
	}
	chk, err := capabilityCheck(c, dir)
	if err != nil {
		return err
	}
	if i >= 0 {
		set.Checks[i] = chk
	} else {
		set.Checks = append(set.Checks, chk)
	}
	if err := saveChecks(f, set); err != nil {
		return err
	}
	fmt.Printf("%s is on in the %s checks (%s), for %s\n", c.ID, scopeName(f.global), tilde(set.Path), strings.Join(chk.Files, ", "))
	return nil
}

// capabilityCheck is the check that switches a capability on, for the languages of the project in
// dir, or for every language it covers when dir is empty (the user's own checks).
func capabilityCheck(c quality.Capability, dir string) (checks.Check, error) {
	globs := codeGlobs(dir)
	if len(globs) == 0 {
		return checks.Check{}, fmt.Errorf("found no source files or project file of a known language in %s", dir)
	}
	switch c.ID {
	case "complexity":
		return complexityCheck(globs), nil
	case "duplication":
		return duplicationCheck(globs), nil
	case "deadcode":
		dc := deadcodeGlobs(globs)
		if len(dc) == 0 {
			return checks.Check{}, fmt.Errorf("dead code is built for Go and Python so far, and %s has neither", dir)
		}
		return deadcodeCheck(dc), nil
	}
	return checks.Check{}, fmt.Errorf("%s has no check yet", c.ID)
}

// codeGlobs are the file patterns of the project's languages, or of every language in the table
// when dir is empty.
func codeGlobs(dir string) []string {
	if dir != "" {
		return healthGlobs(dir)
	}
	var globs []string
	for _, l := range quality.Languages {
		for _, e := range l.Exts {
			globs = append(globs, "**/*"+e)
		}
	}
	return globs
}

// complexityCheck is the code health check for these files, with the default standard.
func complexityCheck(globs []string) checks.Check {
	return checks.Check{ID: "complexity", Files: globs, Timeout: 60,
		Run: append(append([]string{"host", "complexity"}, limitArgs(complexity.DefaultLimits)...), "{file}")}
}

// duplicationCheck finds new copies of code in these files.
func duplicationCheck(globs []string) checks.Check {
	return checks.Check{ID: "duplication", Files: globs, Timeout: 60,
		Run: []string{"host", "duplication", "--min-tokens", strconv.Itoa(duplication.DefaultMinTokens), "{file}"}}
}

// ktformatCheck is the Kotlin formatter: ktformat in the sandbox image runs detekt with only its
// formatting rules (ktlint's), and with --fix corrects what it can. It reads the project's
// .editorconfig, so ktlint_code_style = android_studio there gives Android Studio's style.
func ktformatCheck() checks.Check {
	return checks.Check{ID: "ktformat", Format: true, Files: []string{"**/*.kt", "**/*.kts"},
		Exclude: []string{"build/**", "**/build/**"}, Timeout: 60,
		Run: []string{"ktformat", "{file}"}, Fix: []string{"ktformat", "--fix", "{file}"}}
}

// deadcodeCheck finds code that a group's changes left unused, once, at the gate.
func deadcodeCheck(globs []string) checks.Check {
	return checks.Check{ID: "deadcode", Files: globs, When: "gate", Timeout: 180,
		Run: []string{"host", "deadcode", "{files}"}}
}

// deadcodeGlobs are those of the globs that host deadcode has an analyser for.
func deadcodeGlobs(globs []string) []string {
	var out []string
	for _, g := range globs {
		if slices.Contains(deadcode.Globs(), g) {
			out = append(out, g)
		}
	}
	return out
}

func checkIndex(set *checks.File, id string) int {
	for i, c := range set.Checks {
		if c.ID == id {
			return i
		}
	}
	return -1
}
