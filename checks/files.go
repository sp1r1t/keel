package checks

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Doctor, when set, says what is missing for one of Keel's own check commands (such as host
// complexity) to run on files with these extensions. ok is false for a command it does not know.
var Doctor func(argv []string, exts []string) (problems []string, ok bool)

// Sets loads the project's checks, found from dir upward, and the shared ones. root is the project
// folder, or dir when the project has no checks file.
func Sets(dir, shared string) (sets []*File, root string, err error) {
	project, root, err := FindProject(dir)
	if err != nil {
		return nil, "", err
	}
	if root == "" {
		root = dir
	}
	if project != nil {
		sets = append(sets, project)
	}
	if shared != "" {
		f, err := Load(shared)
		if err != nil {
			return nil, "", err
		}
		if f != nil {
			sets = append(sets, f)
		}
	}
	return sets, root, nil
}

// RunFiles runs every check that applies on each file (relative to root) and returns a report and
// an exit code: 0 when all passed, 1 when a check failed, ExitUnchecked when none failed but one
// could not run. A file deleted from the work tree is left out; a file that is not there and that
// git never knew is unchecked, not passed: a wrong name once hid a group's first file from the gate.
// It is the gate's second look at the files of a group: it also checks files written without the
// edit tools, which the hook never saw. Formatters run first.
func RunFiles(root string, rels []string, sets []*File) (string, int) {
	var failed, unchecked []string
	ordered := Ordered(sets)
	gate := map[string][]string{} // the files of each gate check, deleted ones included
	for _, rel := range rels {
		for _, c := range ordered {
			if c.AtGate() && c.Applies(rel) {
				gate[c.ID] = append(gate[c.ID], rel)
			}
		}
		if _, err := os.Stat(filepath.Join(root, rel)); errors.Is(err, os.ErrNotExist) {
			if !knownToGit(root, rel) {
				unchecked = append(unchecked, fmt.Sprintf("%s: not found, and git does not know it, so it was not checked", rel))
			}
			continue
		}
		for _, c := range ordered {
			if !c.Applies(rel) || c.AtGate() {
				continue
			}
			o := RunCheck(root, rel, c)
			switch {
			case o.Unchecked != "":
				unchecked = append(unchecked, fmt.Sprintf("check %q on %s: %s", c.ID, rel, o.Unchecked))
			case o.Failed:
				failed = append(failed, fmt.Sprintf("Check %q failed on %s. Command: %s\n\n%s", c.ID, rel, strings.Join(o.Command, " "), Trim(o.Output)))
			}
		}
	}
	for _, c := range ordered {
		files := gate[c.ID]
		if len(files) == 0 {
			continue
		}
		o := RunCheckFiles(root, files, c)
		switch {
		case o.Unchecked != "":
			unchecked = append(unchecked, fmt.Sprintf("check %q on the %d changed files: %s", c.ID, len(files), o.Unchecked))
		case o.Failed:
			failed = append(failed, fmt.Sprintf("Check %q failed on the changed files. Command: %s\n\n%s", c.ID, shortCommand(o.Command), Trim(o.Output)))
		}
	}
	var b strings.Builder
	b.WriteString(strings.Join(failed, "\n\n---\n\n"))
	if len(unchecked) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "Could not run (unchecked, not passed):\n- %s\n", strings.Join(unchecked, "\n- "))
	}
	switch {
	case len(failed) > 0:
		return b.String() + "\n", 1
	case len(unchecked) > 0:
		return b.String(), ExitUnchecked
	}
	return "", 0
}

// knownToGit says whether git has the file in HEAD or in the index: a file that was deleted.
func knownToGit(root, rel string) bool {
	for _, args := range [][]string{{"cat-file", "-e", "HEAD:./" + filepath.ToSlash(rel)}, {"ls-files", "--error-unmatch", "--", rel}} {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if cmd.Run() == nil {
			return true
		}
	}
	return false
}

// CodeExts are the extensions of source code, which must have a formatter: every file of them is
// always formatted the same way.
var CodeExts = map[string]bool{
	".go": true, ".js": true, ".mjs": true, ".cjs": true, ".jsx": true, ".ts": true, ".tsx": true,
	".py": true, ".rb": true, ".rs": true, ".kt": true, ".kts": true, ".java": true, ".swift": true,
	".c": true, ".h": true, ".cc": true, ".cpp": true, ".hpp": true, ".cs": true, ".scala": true,
	".php": true, ".lua": true, ".dart": true,
}

// Unformatted lists, per extension, the code files (relative to root) that no formatter check covers,
// as "no formatter for .js files (3, for example src/app.js)".
func Unformatted(rels []string, sets []*File) []string {
	byExt := map[string][]string{}
	for _, rel := range rels {
		ext := strings.ToLower(filepath.Ext(rel))
		if !CodeExts[ext] {
			continue
		}
		covered := false
		for _, c := range Ordered(sets) {
			if c.Format && c.Applies(rel) {
				covered = true
				break
			}
		}
		if !covered {
			byExt[ext] = append(byExt[ext], rel)
		}
	}
	var exts []string
	for e := range byExt {
		exts = append(exts, e)
	}
	sort.Strings(exts)
	var out []string
	for _, e := range exts {
		fs := byExt[e]
		sort.Strings(fs)
		out = append(out, fmt.Sprintf("no formatter for %s files (%d, for example %s): formatting is required; add one with keel checks add <id> --format --files \"**/*%s\" --fix \"<formatter> --write {file}\" -- <formatter> --check {file}", e, len(fs), fs[0], e))
	}
	return out
}

// Preflight says what is missing for the checks that apply to the files (relative to root; they need
// not exist yet) to run here: a code file without a formatter, a program that is not installed, or a
// tool one of Keel's own checks needs for these languages. nil means every check can run.
func Preflight(root string, rels []string, sets []*File) []string {
	var problems []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			problems = append(problems, p)
		}
	}
	for _, p := range Unformatted(rels, sets) {
		add(p)
	}
	for _, set := range sets {
		for _, c := range set.Checks {
			var files, exts []string
			for _, rel := range rels {
				if c.Applies(rel) {
					files = append(files, rel)
					exts = append(exts, strings.ToLower(filepath.Ext(rel)))
				}
			}
			if len(files) == 0 {
				continue
			}
			sort.Strings(files)
			example := files[0]
			if Doctor != nil {
				if ps, ok := Doctor(c.Run, exts); ok {
					for _, p := range ps {
						add(fmt.Sprintf("check %q (%d files, for example %s): %s", c.ID, len(files), example, p))
					}
					continue
				}
			}
			for _, argv := range [][]string{c.Run, c.Fix} {
				if len(argv) == 0 {
					continue
				}
				if err := findProgram(root, argv[0]); err != nil {
					add(fmt.Sprintf("check %q (%d files, for example %s): %v", c.ID, len(files), example, err))
				}
			}
		}
	}
	return problems
}

// findProgram finds a command's program as the runner would: a path with a slash relative to the
// project folder, else on PATH.
func findProgram(root, prog string) error {
	if strings.Contains(prog, "/") {
		p := prog
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, p)
		}
		if st, err := os.Stat(p); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
			return fmt.Errorf("%s is not installed in the factory worktree (name the install command in .keel/setup, for example npm ci; keel checks init proposes one)", prog)
		}
		return nil
	}
	if _, err := exec.LookPath(prog); err != nil {
		return fmt.Errorf("%s is not installed here", prog)
	}
	return nil
}

// shortCommand is a command for a report, with a long list of files cut short.
func shortCommand(argv []string) string {
	if len(argv) > 8 {
		return strings.Join(argv[:8], " ") + fmt.Sprintf(" ... (%d more)", len(argv)-8)
	}
	return strings.Join(argv, " ")
}
