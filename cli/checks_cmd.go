package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"keel/checks"
	"keel/complexity"
	"keel/deadcode"
	"keel/duplication"
)

const checksHelpText = `keel checks: quality checks that run on every file an agent edits

  keel checks list [--global] [--project <folder>]
  keel checks add <id> --files <globs> [--format] [--fix "<command>"] [--fail-on-output]
                  [--timeout <seconds>] [--global] [--project <folder>] -- <command> [<args>...]
  keel checks remove <id> [--global] [--project <folder>]
  keel checks edit [--global] [--project <folder>]
  keel checks run <file> [--project <folder>]
  keel checks init [<folder>]

After an agent in a sandbox edits a file, the checks whose --files globs match it run on that
file. A check that fails sends its output back to the agent, which fixes the file before going on.
Checks live in the project's .keel/checks.json, and in your own {{config}}/checks.json (--global),
which applies to every project; keel copies it into the sandboxes' shared agent home.

  add        adds a check. The command is an argument list, run without a shell, in the project
             folder; {file} stands for the edited file, relative to the project. Globs: *.go
             matches the file name anywhere; src/**/*.js matches the path, ** any folders.
             The check fails when the command exits non-zero. With --fail-on-output it fails
             when the command prints anything instead, whatever its exit status (for gofmt -l,
             rg and grep). --timeout defaults to 20 seconds. --fix is a command that runs first
             and repairs what the check reports. --format marks a formatter: it runs before
             the other checks, and every code file must have one: keel run refuses to start a
             plan that writes code no formatter covers.
  remove     removes the check with that id.
  edit       opens the file in $EDITOR and saves it only if it is valid. A check can also have
             "fix": a command that runs first, for tools that repair what they report, and
             "exclude": globs of files to skip.
  run        runs the checks that apply to a file now, and shows each result.
  init       writes a starter file from the tools it finds in the project, with the code
             health check (host complexity) for the languages it finds.

A check that cannot run (its tool is missing, it times out, or it exits 125) never blocks the
agent and never counts as passed: an agent of keel run says nothing, and the gate runs every
check again and stops the run; an interactive agent is told once to tell you. keel run also
refuses to start when a check its plan's files need cannot run in the sandbox. After 3
identical failures in a row the agent is told to stop and ask you.
See: keel docs checks
`

func checksHelp() string {
	return strings.ReplaceAll(checksHelpText, "{{config}}", tilde(filepath.Dir(configPath())))
}

func globalChecksPath() string { return filepath.Join(filepath.Dir(configPath()), "checks.json") }

func sharedChecksPath() string { return filepath.Join(sharedHome(), "checks.json") }

// syncSharedChecks mirrors the user's checks into the shared agent home, which sandboxes read.
func syncSharedChecks() error {
	src, dst := globalChecksPath(), sharedChecksPath()
	b, err := os.ReadFile(src)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := os.Stat(sharedHome()); err != nil {
		return nil // keel init has not run yet; it will copy the file
	}
	return writeFileAtomic(dst, b, 0o644)
}

func checksCmd(args []string) error {
	if len(args) == 0 || isHelp(args[0]) || args[0] == "help" {
		fmt.Print(checksHelp())
		return nil
	}
	switch args[0] {
	case "list":
		return checksList(args[1:])
	case "add":
		return checksAdd(args[1:])
	case "remove":
		return checksRemove(args[1:])
	case "edit":
		return checksEdit(args[1:])
	case "run":
		return checksRun(args[1:])
	case "init":
		return checksInit(args[1:])
	}
	return fmt.Errorf("unknown checks command %q (see keel checks --help)", args[0])
}

type checkFlags struct {
	global       bool
	project      string
	files        string
	failOnOutput bool
	format       bool
	fix          string
	timeout      int
	words        []string // positional words before --
	run          []string // everything after --
}

func parseCheckFlags(args []string) (checkFlags, error) {
	var f checkFlags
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
		case "--":
			f.run = args[i+1:]
			return f, nil
		case "--global":
			f.global = true
		case "--fail-on-output":
			f.failOnOutput = true
		case "--format":
			f.format = true
		case "--fix":
			f.fix, err = value()
		case "--project":
			f.project, err = value()
		case "--files":
			f.files, err = value()
		case "--timeout":
			var v string
			if v, err = value(); err == nil {
				if f.timeout, err = strconv.Atoi(v); err != nil {
					err = fmt.Errorf("--timeout needs a number of seconds")
				}
			}
		default:
			f.words = append(f.words, a)
		}
		if err != nil {
			return f, err
		}
	}
	return f, nil
}

func (f checkFlags) projectDir() string {
	if f.project != "" {
		return f.project
	}
	return "."
}

// target returns the file a command works on; empty (not nil) when it does not exist yet.
func (f checkFlags) target() (*checks.File, error) {
	if f.global {
		g, err := checks.Load(globalChecksPath())
		if err != nil {
			return nil, err
		}
		if g == nil {
			g = &checks.File{Path: globalChecksPath()}
		}
		return g, nil
	}
	p, root, err := checks.FindProject(f.projectDir())
	if err != nil {
		return nil, err
	}
	if p == nil {
		abs, err := filepath.Abs(f.projectDir())
		if err != nil {
			return nil, err
		}
		root = abs
		p = &checks.File{Path: filepath.Join(root, checks.ProjectFile)}
	}
	return p, nil
}

func saveChecks(f checkFlags, set *checks.File) error {
	if err := set.Save(); err != nil {
		return err
	}
	if f.global {
		return syncSharedChecks()
	}
	return nil
}

func checksList(args []string) error {
	f, err := parseCheckFlags(args)
	if err != nil {
		return err
	}
	var sets []*checks.File
	if f.global {
		g, err := checks.Load(globalChecksPath())
		if err != nil {
			return err
		}
		sets = append(sets, g)
	} else {
		p, _, err := checks.FindProject(f.projectDir())
		if err != nil {
			return err
		}
		g, err := checks.Load(globalChecksPath())
		if err != nil {
			return err
		}
		sets = append(sets, p, g)
	}
	n := 0
	for i, set := range sets {
		src := "project"
		if f.global || i == 1 {
			src = "global"
		}
		if set == nil {
			fmt.Printf("%s file: none\n", src)
			continue
		}
		fmt.Printf("%s file: %s\n", src, tilde(set.Path))
		for _, c := range set.Checks {
			n++
			fmt.Printf("\n%s [%s]\n  files:   %s\n  run:     %s\n", c.ID, src, strings.Join(c.Files, ", "), strings.Join(c.Run, " "))
			if c.Format {
				fmt.Printf("  format:  yes (runs first; every code file needs one)\n")
			}
			if len(c.Fix) > 0 {
				fmt.Printf("  fix:     %s\n", strings.Join(c.Fix, " "))
			}
			if len(c.Exclude) > 0 {
				fmt.Printf("  exclude: %s\n", strings.Join(c.Exclude, ", "))
			}
			if c.FailOnOutput {
				fmt.Printf("  fails when the command prints anything\n")
			}
		}
	}
	if n == 0 {
		fmt.Println("\nno checks yet. keel checks init writes a starter file; keel checks add adds one.")
	}
	return nil
}

func checksAdd(args []string) error {
	f, err := parseCheckFlags(args)
	if err != nil {
		return err
	}
	var id string
	if len(f.words) > 0 {
		id = f.words[0]
	}
	if id == "" {
		if id, err = ask("Check id (for example: eslint)", "", nil, false); err != nil {
			return err
		}
	}
	if f.files == "" {
		if f.files, err = ask("Files, comma-separated globs (for example: **/*.js)", "", nil, false); err != nil {
			return err
		}
	}
	if len(f.run) == 0 {
		line, err := ask("Command, with {file} for the edited file (for example: eslint --quiet {file})", "", nil, false)
		if err != nil {
			return err
		}
		f.run = strings.Fields(line)
	}
	var globs []string
	for _, g := range strings.Split(f.files, ",") {
		if g = strings.TrimSpace(g); g != "" {
			globs = append(globs, g)
		}
	}
	set, err := f.target()
	if err != nil {
		return err
	}
	for _, c := range set.Checks {
		if c.ID == id {
			return fmt.Errorf("a check %q exists in %s; remove it first, or keel checks edit", id, tilde(set.Path))
		}
	}
	c := checks.Check{ID: id, Files: globs, Run: f.run, Fix: strings.Fields(f.fix), FailOnOutput: f.failOnOutput, Format: f.format, Timeout: f.timeout}
	set.Checks = append(set.Checks, c)
	b, _ := json.Marshal(set)
	if _, err := checks.Parse(set.Path, b); err != nil {
		return err
	}
	if err := saveChecks(f, set); err != nil {
		return err
	}
	fmt.Printf("added check %q to the %s checks (%s)\n", id, scopeName(f.global), tilde(set.Path))
	if len(f.run) > 0 {
		if _, err := exec.LookPath(f.run[0]); err != nil {
			fmt.Printf("note: %q is not on this machine's PATH. It must exist in the sandbox, or the check is skipped there.\n", f.run[0])
		}
	}
	return nil
}

func checksRemove(args []string) error {
	f, err := parseCheckFlags(args)
	if err != nil {
		return err
	}
	if len(f.words) != 1 {
		return errors.New("usage: keel checks remove <id> [--global] [--project <folder>]")
	}
	set, err := f.target()
	if err != nil {
		return err
	}
	var keep []checks.Check
	found := false
	for _, c := range set.Checks {
		if c.ID == f.words[0] {
			found = true
		} else {
			keep = append(keep, c)
		}
	}
	if !found {
		return fmt.Errorf("no check %q in %s (keel checks list shows them)", f.words[0], tilde(set.Path))
	}
	set.Checks = keep
	if err := saveChecks(f, set); err != nil {
		return err
	}
	fmt.Printf("removed check %q from the %s checks (%s)\n", f.words[0], scopeName(f.global), tilde(set.Path))
	return nil
}

func checksEdit(args []string) error {
	f, err := parseCheckFlags(args)
	if err != nil {
		return err
	}
	set, err := f.target()
	if err != nil {
		return err
	}
	orig, err := os.ReadFile(set.Path)
	if errors.Is(err, os.ErrNotExist) {
		orig = []byte("{\n  \"checks\": []\n}\n")
	} else if err != nil {
		return err
	}
	edited, changed, err := editInEditor(set.Path, orig, func(b []byte) error {
		_, err := checks.Parse(set.Path, b)
		return err
	})
	if err != nil {
		return err
	}
	if !changed {
		fmt.Println("no changes")
		return nil
	}
	if err := writeFileAtomicDirs(set.Path, edited); err != nil {
		return err
	}
	if f.global {
		if err := syncSharedChecks(); err != nil {
			return err
		}
	}
	fmt.Printf("saved %s\n", tilde(set.Path))
	return nil
}

func writeFileAtomicDirs(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(path, append(bytes.TrimRight(b, "\n"), '\n'), 0o644)
}

// editInEditor lets the user edit content in $VISUAL or $EDITOR; the result is returned only when
// valid. On an invalid result it offers to edit again.
func editInEditor(name string, orig []byte, validate func([]byte) error) (edited []byte, changed bool, err error) {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	tmp, err := os.CreateTemp("", "keel-edit-*.json")
	if err != nil {
		return nil, false, err
	}
	defer os.Remove(tmp.Name())
	tmp.Close()
	content := append(bytes.TrimRight(orig, "\n"), '\n')
	for {
		if err := os.WriteFile(tmp.Name(), content, 0o600); err != nil {
			return nil, false, err
		}
		cmd := exec.Command("sh", "-c", editor+` "$1"`, "sh", tmp.Name())
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return nil, false, fmt.Errorf("editor: %w", err)
		}
		b, err := os.ReadFile(tmp.Name())
		if err != nil {
			return nil, false, err
		}
		if verr := validate(b); verr != nil {
			fmt.Fprintln(os.Stderr, "keel:", verr)
			content = b
			if again, err := confirm("Edit again?", true); err != nil || !again {
				return nil, false, fmt.Errorf("not saved; %s is unchanged", tilde(name))
			}
			continue
		}
		return b, !bytes.Equal(bytes.TrimSpace(b), bytes.TrimSpace(orig)), nil
	}
}

func checksRun(args []string) error {
	complexity.Register(globalChecksPath()) // host complexity and host duplication run inside keel here
	duplication.Register()
	deadcode.Register()
	f, err := parseCheckFlags(args)
	if err != nil {
		return err
	}
	if len(f.words) != 1 {
		return errors.New("usage: keel checks run <file> [--project <folder>]")
	}
	file, err := filepath.Abs(f.words[0])
	if err != nil {
		return err
	}
	dir := f.project
	if dir == "" {
		dir = filepath.Dir(file)
	}
	p, root, err := checks.FindProject(dir)
	if err != nil {
		return err
	}
	g, err := checks.Load(globalChecksPath())
	if err != nil {
		return err
	}
	if root == "" {
		root = dir
	}
	rel, err := filepath.Rel(root, file)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("%s is not inside the project %s", file, tilde(root))
	}
	ran := 0
	for _, c := range checks.Ordered([]*checks.File{p, g}) {
		if !c.Applies(rel) {
			continue
		}
		ran++
		o := checks.RunCheck(root, rel, c)
		switch {
		case o.Unchecked != "":
			fmt.Printf("UNCHECKED %s: %s\n", c.ID, o.Unchecked)
		case o.Failed:
			fmt.Printf("FAILED   %s: %s\n", c.ID, strings.Join(o.Command, " "))
			if out := checks.Trim(o.Output); out != "" {
				fmt.Println(indent(out))
			}
		default:
			fmt.Printf("passed   %s\n", c.ID)
		}
	}
	if ran == 0 {
		fmt.Printf("no check applies to %s\n", rel)
	}
	return nil
}

// healthGlobs are the file patterns of the languages the code health check measures that the
// project has, from its tracked files.
func healthGlobs(dir string) []string {
	langs := []struct{ exts []string }{{[]string{".go"}}, {[]string{".c", ".h"}}, {[]string{".js", ".mjs", ".cjs", ".jsx"}},
		{[]string{".ts", ".tsx"}}, {[]string{".py"}}, {[]string{".kt"}}, {[]string{".rs"}}, {[]string{".java"}}, {[]string{".swift"}}}
	have := map[string]bool{}
	if out, err := exec.Command("git", "-C", dir, "ls-files", "--cached", "--others", "--exclude-standard").Output(); err == nil {
		for _, f := range strings.Split(string(out), "\n") {
			have[strings.ToLower(filepath.Ext(f))] = true
		}
	}
	// A new project has no source yet, only the file that names its language: the plan writes the code.
	for marker, ext := range map[string]string{"package.json": ".js", "tsconfig.json": ".ts", "go.mod": ".go", "pyproject.toml": ".py",
		"requirements.txt": ".py", "setup.py": ".py", "Cargo.toml": ".rs", "build.gradle.kts": ".kt", "pom.xml": ".java", "Package.swift": ".swift"} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			have[ext] = true
		}
	}
	var globs []string
	for _, l := range langs {
		for _, e := range l.exts {
			if have[e] {
				for _, x := range l.exts {
					globs = append(globs, "**/*"+x)
				}
				break
			}
		}
	}
	return globs
}

func limitArgs(l complexity.Limits) []string {
	var args []string
	for _, m := range complexity.AllMetrics {
		if v, ok := l[m]; ok {
			args = append(args, "--"+string(m), strconv.Itoa(v))
		}
	}
	return args
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(s, "\n", "\n    ")
}

func checksInit(args []string) error {
	dir := "."
	if len(args) > 0 {
		dir = args[0]
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	p := filepath.Join(dir, checks.ProjectFile)
	if _, err := os.Stat(p); err == nil {
		say(fmt.Sprintf("checks: kept %s (edit it, or delete it and run keel checks init to start over)", rel(dir, p)))
		return initRest(dir)
	}
	if err := writeChecks(dir, p); err != nil {
		return err
	}
	return initRest(dir)
}

// initRest writes what a project needs for keel run besides its checks: the setup command and the
// gate goals, and says what to commit.
func initRest(dir string) error {
	if setup, note := setupFor(dir); setup != "" {
		sp := filepath.Join(dir, SetupFile)
		if _, err := os.Stat(sp); err != nil {
			if err := os.WriteFile(sp, []byte("# keel run runs these in its worktree before the workers start; see keel docs orchestrator\n"+setup+"\n"), 0o644); err != nil {
				return err
			}
			say(fmt.Sprintf("setup: wrote %s: %s (%s)", rel(dir, sp), setup, note))
		}
	}
	added, err := initIgnore(dir)
	if err != nil {
		return err
	}
	if len(added) > 0 {
		say("added to .gitignore: " + strings.Join(added, ", "))
	}
	msg, err := initGates(dir)
	if err != nil {
		return err
	}
	say(msg)
	say("regulator: the standard rules allow the usual edit, build and test commands; a run's report lists any other command an agent needed")
	fmt.Println("\nCommit the setup before the first plan:")
	fmt.Println()
	fmt.Println(commitAdvice(dir))
	return nil
}

// commitAdvice is the command that commits what the setup wrote, one git call per line so that it
// fits a phone; it names only the files that exist and changes into the project when needed.
func commitAdvice(dir string) string {
	var add []string
	for _, f := range []string{".gitignore", ".keel"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			add = append(add, f)
		}
	}
	if mk, ok := makefilePath(dir); ok {
		add = append(add, filepath.Base(mk))
	}
	git := "git"
	if wd, err := os.Getwd(); err != nil || wd != dir {
		git = "git -C " + tilde(dir)
	}
	return "    " + git + " add " + strings.Join(add, " ") + "\n    " + git + " commit -m \"Keel setup\""
}

// rel is p relative to the project folder, or p with ~ for home when it lies outside.
func rel(dir, p string) string {
	if r, err := filepath.Rel(dir, p); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return tilde(p)
}

// writeChecks writes the project's quality checks from the tools it finds.
func writeChecks(dir, p string) error {
	has := func(f string) bool { _, err := os.Stat(filepath.Join(dir, f)); return err == nil }
	set := &checks.File{Path: p, Checks: []checks.Check{}}
	var found []string
	if has("node_modules/.bin/prettier") {
		set.Checks = append(set.Checks, checks.Check{ID: "prettier", Format: true,
			Files:   []string{"**/*.js", "**/*.mjs", "**/*.cjs", "**/*.jsx", "**/*.ts", "**/*.tsx", "**/*.json", "**/*.css", "**/*.md"},
			Exclude: []string{"package-lock.json", "node_modules/**"},
			Run:     []string{"node_modules/.bin/prettier", "--check", "{file}"}, Fix: []string{"node_modules/.bin/prettier", "--write", "{file}"}})
		found = append(found, "Prettier (node_modules/.bin/prettier)")
	}
	if has("go.mod") {
		set.Checks = append(set.Checks, checks.Check{ID: "gofmt", Format: true, Files: []string{"**/*.go"},
			Run: []string{"gofmt", "-l", "{file}"}, Fix: []string{"gofmt", "-w", "{file}"}, FailOnOutput: true})
		found = append(found, "gofmt (go.mod)")
	}
	if slices.Contains(healthGlobs(dir), "**/*.kt") {
		set.Checks = append(set.Checks, ktformatCheck())
		found = append(found, "ktformat (Kotlin: detekt's formatting rules, which are ktlint's, in the sandbox image)")
	}
	if has("node_modules/.bin/eslint") {
		set.Checks = append(set.Checks, checks.Check{ID: "eslint", Files: []string{"**/*.js", "**/*.mjs", "**/*.cjs"},
			Run: []string{"node_modules/.bin/eslint", "--quiet", "{file}"}, Fix: []string{"node_modules/.bin/eslint", "--fix", "--quiet", "{file}"}})
		found = append(found, "ESLint (node_modules/.bin/eslint)")
	}
	if globs := healthGlobs(dir); len(globs) > 0 {
		set.Checks = append(set.Checks, complexityCheck(globs), duplicationCheck(globs))
		found = append(found, "code health (host complexity and host duplication: "+strings.Join(globs, ", ")+")")
		if dc := deadcodeGlobs(globs); len(dc) > 0 {
			set.Checks = append(set.Checks, deadcodeCheck(dc))
			found = append(found, "dead code at the gate (host deadcode: "+strings.Join(dc, ", ")+")")
		}
	}
	if err := set.Save(); err != nil {
		return err
	}
	if len(found) == 0 {
		say(fmt.Sprintf("checks: %s has none, since no ESLint, Prettier or Go module was found. Add one, for example:", rel(dir, p)))
		fmt.Println("\n    keel checks add todo --files \"**/*.js\" \\\n      --fail-on-output -- rg -n TODO {file}")
		fmt.Println()
		return nil
	}
	say(fmt.Sprintf("checks: wrote %s with %s", rel(dir, p), strings.Join(found, ", ")))
	if missing := missingFormatters(dir, set); len(missing) > 0 {
		fmt.Println()
		say(fmt.Sprintf("No formatter for %s files: keel run refuses to start a plan that writes them, since all code is always formatted the same way. Install one (for JavaScript: npm i -D prettier) and run keel checks init again, or add it:", strings.Join(missing, ", ")))
		fmt.Println("\n    keel checks add <id> --format \\\n      --files \"**/*.js\" \\\n      --fix \"<formatter> --write {file}\" \\\n      -- <formatter> --check {file}")
		fmt.Println()
	}
	return nil
}

// missingFormatters lists the code extensions in the project (outside node_modules, vendor and
// hidden folders) that no formatter check covers.
func missingFormatters(dir string, set *checks.File) []string {
	seen := map[string]bool{}
	var rels []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != dir && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if checks.CodeExts[ext] && !seen[ext] {
			seen[ext] = true
			if rel, err := filepath.Rel(dir, p); err == nil {
				rels = append(rels, rel)
			}
		}
		return nil
	})
	var missing []string
	for _, rel := range rels {
		if len(checks.Unformatted([]string{rel}, []*checks.File{set})) > 0 {
			missing = append(missing, strings.ToLower(filepath.Ext(rel)))
		}
	}
	sort.Strings(missing)
	return missing
}

// setupFor proposes the project setup: the install command for the dependencies git does not hold.
func setupFor(dir string) (cmd, why string) {
	has := func(f string) bool { _, err := os.Stat(filepath.Join(dir, f)); return err == nil }
	switch {
	case has("pnpm-lock.yaml"):
		return "pnpm install --frozen-lockfile", "pnpm-lock.yaml"
	case has("yarn.lock"):
		return "yarn install --frozen-lockfile", "yarn.lock"
	case has("package-lock.json"):
		return "npm ci", "package-lock.json"
	case has("package.json"):
		return "npm install", "package.json without a lock file"
	}
	return "", ""
}
