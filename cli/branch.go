package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

const branchHelpText = `keel branch: the keel/ branches that plans run on

  keel branch [list]                         the branches, how far they are from their base, their plans
  keel branch merge <name> [options]         bring a finished branch into its base
  keel branch drop <name> [--force]          remove a branch with its worktree and factory floor

A plan runs on keel/<plan>, or on the branch its sidecar names ("branch": "login"), or on the one
given with keel run --branch. Several plans can run on one branch, one after another. Each branch
has its own worktree (<repo>-keel-runs/<name>) and factory floor. A new branch starts at the
repository's current commit and remembers the branch checked out then as its base.

The planning session sees every branch through git, without a worktree of its own:
git log main..keel/login, git diff main...keel/login, git show keel/login:src/app.js.

merge, in the branch's worktree:
  1. when the base moved on since the branch started, merges the base into the branch, so that
     the base can then fast-forward; no commit is rewritten (a conflict stops it and leaves
     everything as it was)
  2. runs the final gate (make workflow-final-gate) in the branch's factory floor; when it is
     red, that merge commit is undone and nothing is merged
  3. fast-forwards the base to the branch
  4. removes the worktree, the factory floor and the branch (all its commits are now in the base)

Options of merge:
  --into <branch>       the base to merge into (default: the branch the keel/ branch started from)
  --keep                keep the branch, its worktree and its factory floor
  --final-gate <cmd>    the gate before merging (default: make workflow-final-gate)
  --profile <p>         broker profile of the factory floor (default android)
  --account <a>         account attached to the factory floor (default account)

drop removes the worktree, the factory floor and the branch. It refuses a branch with commits
that are not in its base, or with uncommitted work in its worktree, unless --force is given.`

func branchCmd(args []string) error {
	if len(args) == 0 || args[0] == "list" {
		return branchList()
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Println(branchHelpText)
		return nil
	case "merge":
		return branchMerge(args[1:])
	case "drop":
		return branchDrop(args[1:])
	}
	return fmt.Errorf("unknown keel branch command %s (see keel branch --help)", args[0])
}

// projectRepo is the repository of the current folder.
func projectRepo() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	repo, err := gitIn(wd, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("%s is not inside a git repository", tilde(wd))
	}
	return repo, nil
}

// branchBase is the branch a keel/ branch merges into: the one it started from.
func branchBase(repo, branch string) string {
	base, _ := gitIn(repo, "config", "--get", "branch."+branch+".keelbase")
	return base
}

// branchPlans lists the plans that ran on a branch, read from the progress files under plans/.
func branchPlans(repo, branch string) []string {
	files, _ := filepath.Glob(filepath.Join(repo, "plans", "*.progress.jsonl"))
	var plans []string
	for _, f := range files {
		for _, l := range readProgress(f) {
			if l.Kind == "runStarted" && l.Branch == branch {
				plans = append(plans, strings.TrimSuffix(filepath.Base(f), ".progress.jsonl"))
				break
			}
		}
	}
	sort.Strings(plans)
	return plans
}

func branchList() error {
	repo, err := projectRepo()
	if err != nil {
		return err
	}
	out, _ := gitIn(repo, "for-each-ref", "--format=%(refname:short)", "refs/heads/keel/")
	if out == "" {
		fmt.Println("no keel/ branches yet; a plan's run makes one (keel branch --help)")
		return nil
	}
	for _, b := range strings.Split(out, "\n") {
		base := branchBase(repo, b)
		where := "no base recorded (merge with --into)"
		if base != "" {
			ahead, _ := gitIn(repo, "rev-list", "--count", base+".."+b)
			behind, _ := gitIn(repo, "rev-list", "--count", b+".."+base)
			where = fmt.Sprintf("on %s: %s ahead, %s behind", base, ahead, behind)
		}
		say(b + "  " + where)
		if plans := branchPlans(repo, b); len(plans) > 0 {
			say("  plans: " + strings.Join(plans, ", "))
		}
		if wd := branchDir(repo, b); exists(wd) {
			if dirty := dirtyFiles(wd); len(dirty) > 0 {
				say(fmt.Sprintf("  %d uncommitted files in its worktree (a halted run: run the plan again, or keel branch drop --force)", len(dirty)))
			}
		}
	}
	return nil
}

// branchArg is the keel/ branch a command names; it must exist.
func branchArg(repo, name string) (string, error) {
	b := "keel/" + strings.TrimPrefix(name, "keel/")
	if _, err := gitIn(repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+b); err != nil {
		return "", fmt.Errorf("there is no branch %s (keel branch lists them)", b)
	}
	return b, nil
}

func isAncestor(repo, a, b string) bool {
	_, err := gitIn(repo, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

func branchMerge(args []string) error {
	var name, into, profile, account string
	profile = "android"
	gate := []string{"make", "workflow-final-gate"}
	keep := false
	for i := 0; i < len(args); i++ {
		val := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s needs a value", args[i])
			}
			i++
			return args[i], nil
		}
		var err error
		switch a := args[i]; a {
		case "--into":
			into, err = val()
		case "--keep":
			keep = true
		case "--profile":
			profile, err = val()
		case "--account":
			account, err = val()
		case "--final-gate":
			var v string
			if v, err = val(); err == nil {
				gate = strings.Fields(v)
			}
		default:
			if strings.HasPrefix(a, "-") || name != "" {
				return fmt.Errorf("unexpected %s (see keel branch --help)", a)
			}
			name = a
		}
		if err != nil {
			return err
		}
	}
	if name == "" {
		return errors.New("which branch? keel branch merge <name> (keel branch lists them)")
	}
	repo, err := projectRepo()
	if err != nil {
		return err
	}
	b, err := branchArg(repo, name)
	if err != nil {
		return err
	}
	base := into
	if base == "" {
		if base = branchBase(repo, b); base == "" {
			return fmt.Errorf("%s does not know the branch it started from; say where it goes with --into <branch>", b)
		}
	}
	if _, err := gitIn(repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+base); err != nil {
		return fmt.Errorf("there is no branch %s to merge into", base)
	}
	if isAncestor(repo, b, base) {
		fmt.Printf("%s has nothing that %s lacks\n", b, base)
		return finishMerge(repo, b, base, profile, keep)
	}
	// The base must be movable: checked out only in the project folder, where git moves it with its
	// files, or nowhere.
	held := checkedOutAt(repo, base)
	if held != "" && held != repo {
		return fmt.Errorf("%s is checked out in %s; keel branch merge moves it only when it is checked out in the project folder or nowhere", base, tilde(held))
	}
	if held == repo {
		if dirty := dirtyFiles(repo); len(dirty) > 0 {
			return fmt.Errorf("the project folder has uncommitted changes (%d files, for example %s); commit or stash them first, so the fast-forward cannot touch them", len(dirty), dirty[0])
		}
	}

	wd := branchDir(repo, b)
	if err := switchWorktree(repo, wd, b); err != nil {
		return err
	}
	if dirty := dirtyFiles(wd); len(dirty) > 0 {
		return fmt.Errorf("the worktree of %s holds uncommitted work (%d files, for example %s): a halted run. Finish it with keel run, or drop it", b, len(dirty), dirty[0])
	}
	old, _ := gitIn(wd, "rev-parse", "HEAD")
	if !isAncestor(repo, base, b) {
		say(fmt.Sprintf("%s moved on since %s started: merging it into the branch", base, b))
		if out, err := gitIn(wd, "merge", "--no-edit", "-m", "Merge "+base+" into "+b, base); err != nil {
			conflicts, _ := gitIn(wd, "diff", "--name-only", "--diff-filter=U")
			gitIn(wd, "merge", "--abort")
			if conflicts == "" {
				return fmt.Errorf("git merge %s failed: %s", base, lastLines(out, 10))
			}
			return fmt.Errorf("%s conflicts with %s in %s. Nothing was changed. Resolve it in a plan on the branch, or merge %s by hand in %s",
				b, base, strings.ReplaceAll(conflicts, "\n", ", "), base, tilde(wd))
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	say(fmt.Sprintf("running the final gate on %s: %s", b, strings.Join(gate, " ")))
	code, out, err := mergeGate(ctx, repo, wd, b, profile, account, gate)
	if err != nil || code != 0 {
		gitIn(wd, "reset", "--hard", old)
		if err == nil {
			err = fmt.Errorf("%s exited %d", strings.Join(gate, " "), code)
		}
		return fmt.Errorf("the final gate on %s with %s merged in is red (%v); nothing was merged and the branch is as it was:\n%s", b, base, err, lastLines(out, 15))
	}

	tip, _ := gitIn(wd, "rev-parse", "HEAD")
	if held == repo {
		if out, err := gitIn(repo, "merge", "--ff-only", b); err != nil {
			return fmt.Errorf("git merge --ff-only %s: %s", b, out)
		}
	} else {
		was, _ := gitIn(repo, "rev-parse", "refs/heads/"+base)
		if out, err := gitIn(repo, "update-ref", "refs/heads/"+base, tip, was); err != nil {
			return fmt.Errorf("moving %s: %s", base, out)
		}
	}
	say(fmt.Sprintf("%s now includes %s (fast-forward to %s)", base, b, short(tip)))
	return finishMerge(repo, b, base, profile, keep)
}

// mergeGate runs the gate in the branch's factory floor, after the project's setup. Tests replace it.
var mergeGate = func(ctx context.Context, repo, wd, branch, profile, account string, gate []string) (int, string, error) {
	r := &planRun{repo: repo, worktree: wd, branch: branch}
	if err := r.setupProject(ctx); err != nil {
		return 0, "", err
	}
	pool, err := newWorkerPool(wd, profile, account)
	if err != nil {
		return 0, "", err
	}
	return pool.Exec(ctx, gate, 0)
}

// finishMerge removes a merged branch with its worktree and factory floor, unless --keep.
func finishMerge(repo, b, base, profile string, keep bool) error {
	if keep {
		say(fmt.Sprintf("kept %s, its worktree and its factory floor", b))
		return nil
	}
	if err := removeWorktree(repo, branchDir(repo, b), profile); err != nil {
		return err
	}
	os.Remove(runsDir(repo)) // only when no other branch has a worktree there
	if out, err := gitIn(repo, "branch", "-D", b); err != nil {
		return fmt.Errorf("git branch -D %s: %s", b, out)
	}
	say(fmt.Sprintf("removed %s with its worktree and factory floor", b))
	return nil
}

// checkedOutAt is the worktree that has branch checked out, or "".
func checkedOutAt(repo, branch string) string {
	out, _ := gitIn(repo, "worktree", "list", "--porcelain")
	dir := ""
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "worktree "):
			dir = strings.TrimPrefix(l, "worktree ")
		case l == "branch refs/heads/"+branch:
			return dir
		}
	}
	return ""
}

func branchDrop(args []string) error {
	var name string
	profile, force := "android", false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--force":
			force = true
		case a == "--profile" && i+1 < len(args):
			profile = args[i+1]
			i++
		case strings.HasPrefix(a, "-") || name != "":
			return fmt.Errorf("unexpected %s (see keel branch --help)", a)
		default:
			name = a
		}
	}
	if name == "" {
		return errors.New("which branch? keel branch drop <name> (keel branch lists them)")
	}
	repo, err := projectRepo()
	if err != nil {
		return err
	}
	b, err := branchArg(repo, name)
	if err != nil {
		return err
	}
	if !force {
		wd := branchDir(repo, b)
		if exists(wd) {
			if dirty := dirtyFiles(wd); len(dirty) > 0 {
				return fmt.Errorf("the worktree of %s holds uncommitted work (%d files); --force drops it anyway", b, len(dirty))
			}
		}
		base := branchBase(repo, b)
		if base == "" || !isAncestor(repo, b, base) {
			n := "some"
			if base != "" {
				n, _ = gitIn(repo, "rev-list", "--count", base+".."+b)
			}
			return fmt.Errorf("%s has commits that are not in its base (%s); --force drops them anyway", b, n)
		}
	}
	return finishMerge(repo, b, "", profile, false)
}
