package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	planpkg "keel/plan"
)

const runHelpText = `keel run: execute an implementation plan with worker agents

  keel run <plan> [options]
  keel run status <plan>
  keel run report <plan>                show the report of the plan's last run again
  keel run hooks [on|off <command>]     the slash commands run after the last group (keel run hooks --help)
  keel run clean [--profile <p>] [<folder>]

<plan> is a path, or a name for plans/<name>.md. Plan it first with an agent, check it with
keel plan check. The run happens here, on the host, in this program: it costs no tokens itself and
nothing reaches your agent session while it runs.

  1. the plan is checked; steps the progress file records as complete are left out
  2. the branch's worktree is made next to the repository, on keel/<name> (or the branch the plan
     names: --branch, or "branch" in the sidecar), starting from the repository's current commit
  3. each group runs in order; the steps of a stage run at the same time, one worker agent each,
     in a factory floor, and may write only the files of their step
  4. after each group a gate runs: a make goal, run by this program. A red gate starts one repair
     agent; steps it names are sent back; at most two rounds, then the run halts
  5. when a gate is green the group is committed to the branch
  6. after the last group the post-plan hooks run, one agent each (default /simplify; see
     keel run hooks), and their edits get a commit of their own; then the final gate runs,
     then a read-only check agent tries to refute the claim of every step
  7. a report is printed and written to <plan>.report.md; progress goes to <plan>.progress.jsonl

Keel never pushes. keel branch merge brings a finished branch into the branch it started from,
by a fast-forward after the final gate (keel branch --help).

Each keel/ branch has its own worktree (<repo>-keel-runs/<name>) and its own factory floor, kept
between plans: several plans can run one after another on one branch, in the same sandbox with the
same mounts and permissions. keel run clean removes all of them, for example to pick up a new image;
the branches stay.

Options:
  --account <a>        account of the workers and the repair agent (default account)
  --check-account <a>  account of the check agent (default: --account)
  --profile <p>        broker profile of the sandboxes (default android)
  --mode <m>           how much one agent carries: step (one agent per step, default), group (one
                       agent per group, its steps in order) or plan (one session for the whole plan,
                       continued after each group's gate). Gates, repair and the check agent are the same
  --parallel <n>       workers at the same time (default 3; --mode step only)
  --model <m>          model of the workers; --check-model <m> for the check agent
  --effort <e>         effort of the workers; --check-effort <e> for the check agent
  --gate <command>     gate between groups (default: make workflow-serial-gate)
  --final-gate <cmd>   gate after the last group (default: make workflow-final-gate)
  --no-check           no check agent at the end (it only writes a report for you)
  --no-hooks           no post-plan hooks for this run (keel run hooks sets them)
  --max-usd <n>        stop starting agents once this much was spent, at list price (default: no limit)
  --branch <name>      run on keel/<name> instead of the sidecar's branch or keel/<plan>
  --clean              afterwards delete the branch's worktree and factory floor (default: keep both)

A worker has nobody to ask: a shell command that no rule allows is refused. The standard rules
already allow the usual editing, build and test commands; the report lists every refused command and
gives one line that allows them in the project. The run copies the project's .keel/regulator.json and .keel/checks.json into the worktree.
See: keel docs orchestrator
`

type runOpts struct {
	planPath, branch               string
	account, checkAccount, profile string
	model, effort, checkModel      string
	checkEffort                    string
	mode                           string // step, group or plan
	parallel                       int
	gate, finalGate                []string
	maxUSD                         float64
	clean                          bool
	noCheck                        bool // no check agent at the end
	noHooks                        bool // no post-plan hooks
}

type stepRecord struct {
	answer *WorkerAnswer
	report string // one line for the check agent
}

type planRun struct {
	opts           runOpts
	id, name       string
	text           string
	sc             *planpkg.Sidecar
	steps          map[string]planpkg.Step
	files          map[string][]string
	repo, branch   string
	worktree, base string
	progress       string

	mu          sync.Mutex
	workers     *workerPool
	totals      map[string]*Usage // by agent kind
	cost        float64
	decisions   []string
	records     map[string]*stepRecord
	sent        []string // steps sent in this run, in order
	session     string   // --mode plan: the session that carries the plan
	sessionCost float64  // what Claude reported for that session so far: a continued session reports its whole cost
}

func planRunCmd(args []string) error {
	if len(args) == 0 || isHelp(args[0]) || args[0] == "help" {
		fmt.Print(runHelpText)
		return nil
	}
	if args[0] == "status" {
		return runStatus(args[1:])
	}
	if args[0] == "report" {
		return runReportCmd(args[1:])
	}
	if args[0] == "hooks" {
		return runHooksCmd(args[1:])
	}
	if args[0] == "clean" {
		return runClean(args[1:])
	}
	o := runOpts{profile: "android", mode: "step", parallel: 3, gate: []string{"make", "workflow-serial-gate"}, finalGate: []string{"make", "workflow-final-gate"}}
	for i := 0; i < len(args); i++ {
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s needs a value", args[i])
			}
			i++
			return args[i], nil
		}
		var v string
		var err error
		switch args[i] {
		case "--account":
			o.account, err = next()
		case "--check-account":
			o.checkAccount, err = next()
		case "--profile":
			o.profile, err = next()
		case "--model":
			o.model, err = next()
		case "--check-model":
			o.checkModel, err = next()
		case "--effort":
			o.effort, err = next()
		case "--check-effort":
			o.checkEffort, err = next()
		case "--mode":
			if o.mode, err = next(); err == nil && o.mode != "step" && o.mode != "group" && o.mode != "plan" {
				return errors.New("--mode is step, group or plan")
			}
		case "--parallel":
			if v, err = next(); err == nil {
				if _, e := fmt.Sscanf(v, "%d", &o.parallel); e != nil || o.parallel < 1 {
					return errors.New("--parallel needs a positive number")
				}
			}
		case "--gate":
			if v, err = next(); err == nil {
				o.gate = strings.Fields(v)
			}
		case "--final-gate":
			if v, err = next(); err == nil {
				o.finalGate = strings.Fields(v)
			}
		case "--max-usd":
			if v, err = next(); err == nil {
				if _, e := fmt.Sscanf(v, "%g", &o.maxUSD); e != nil || o.maxUSD < 0 {
					return errors.New("--max-usd needs an amount")
				}
			}
		case "--branch":
			o.branch, err = next()
		case "--clean":
			o.clean = true
		case "--no-check":
			o.noCheck = true
		case "--no-hooks":
			o.noHooks = true
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("unknown option %s (see keel run --help)", args[i])
			}
			if o.planPath != "" {
				return errors.New("one plan only")
			}
			o.planPath = args[i]
		}
		if err != nil {
			return err
		}
	}
	if o.checkAccount == "" {
		o.checkAccount = o.account
	}
	path, err := planPathArg([]string{o.planPath})
	if err != nil {
		return err
	}
	if o.planPath, err = filepath.Abs(path); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runPlan(ctx, o)
}

func (r *planRun) logf(format string, a ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fmt.Printf("%s  %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
}

func gitIn(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func runPlan(ctx context.Context, o runOpts) error {
	text, sc, err := loadPlan(o.planPath)
	if err != nil {
		return err
	}
	if faults := planpkg.Validate(text, sc); len(faults) > 0 {
		for _, f := range faults {
			fmt.Printf("%s: step %s: %s\n", o.planPath, f.Step, f.Fault)
		}
		return fmt.Errorf("the plan has %d fault(s); keel plan check shows them", len(faults))
	}
	r := &planRun{opts: o, text: text, sc: sc, steps: map[string]planpkg.Step{}, files: map[string][]string{},
		totals: map[string]*Usage{}, records: map[string]*stepRecord{},
		name: strings.TrimSuffix(filepath.Base(o.planPath), filepath.Ext(o.planPath)), progress: planpkg.ProgressPath(o.planPath),
		id: "r-" + time.Now().Format("20060102-150405")}
	for _, s := range planpkg.ReadSteps(text) {
		r.steps[s.Number] = s
		r.files[s.Number], _ = planpkg.StepFiles(s.Body)
	}
	repo, err := gitIn(filepath.Dir(o.planPath), "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("the plan is not inside a git repository: %s", repo)
	}
	r.repo = repo
	for _, g := range [][]string{o.gate, o.finalGate} {
		if len(g) == 2 && g[0] == "make" {
			if out, err := exec.Command("make", "-n", "-C", repo, g[1]).CombinedOutput(); err != nil {
				return fmt.Errorf("the project has no make goal %q (%s); name another gate with --gate and --final-gate", g[1], strings.TrimSpace(string(out)))
			}
		}
	}
	complete := completedSteps(readProgress(r.progress))
	total, pending := 0, 0
	for _, g := range sc.Groups {
		for _, s := range g.Steps {
			total++
			if !complete[s] {
				pending++
			}
		}
	}
	if pending == 0 {
		fmt.Printf("%s: all %d steps are complete; nothing to run (keel run status shows the record)\n", o.planPath, total)
		return nil
	}
	// An account at its reserve would have every tool call of its agents refused: say so before the
	// branch, the worktree and the factory floor are made.
	for _, a := range []string{o.account, o.checkAccount} {
		if err := accountReserve(a, time.Now()); err != nil {
			return err
		}
	}
	if err := r.prepareWorktree(); err != nil {
		return err
	}
	if err := r.setupProject(ctx); err != nil {
		return err
	}
	if err := r.preflightChecks(ctx, r.planFiles(complete)); err != nil {
		return err
	}
	r.logf("run %s: %d of %d steps to do, branch %s, worktree %s", r.id, pending, total, r.branch, r.worktree)
	appendProgress(r.progress, ProgressLine{Run: r.id, Kind: "runStarted", Branch: r.branch, Base: r.base, Groups: sc.Groups})

	ended, said := "completed", ""
	if err := r.execute(ctx, complete); err != nil {
		ended, said = "halted", err.Error()
		if ctx.Err() != nil {
			ended = "stopped"
		}
	}
	appendProgress(r.progress, ProgressLine{Run: r.id, Kind: "runEnded", Ended: ended, Said: said})
	prog.Done("")
	term, md := r.report()
	fmt.Print("\n" + term)
	os.WriteFile(strings.TrimSuffix(o.planPath, filepath.Ext(o.planPath))+".report.md", []byte(md), 0o644)
	if ended == "completed" && o.clean {
		if err := removeWorktree(repo, r.worktree, o.profile); err != nil {
			r.logf("cleaning up: %v", err)
		}
	}
	if ended != "completed" {
		os.Exit(1)
	}
	return nil
}

// runsDir is the folder next to a repository that holds its factory worktree.
func runsDir(repo string) string {
	return filepath.Join(filepath.Dir(repo), filepath.Base(repo)+"-keel-runs")
}

// branchDir is the worktree of a keel/ branch: <repo>-keel-runs/<name>. Each branch has its own, so
// branches never share files, and the factory floor that mounts it belongs to the branch: its path
// never changes, so the floor stays the same sandbox from plan to plan on that branch.
func branchDir(repo, branch string) string {
	return filepath.Join(runsDir(repo), strings.ReplaceAll(strings.TrimPrefix(branch, "keel/"), "/", "-"))
}

var branchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*)*$`)

// planBranch is the branch a plan runs on: --branch, else the sidecar's "branch", else the plan's
// name, always under keel/.
func planBranch(flag, sidecar, plan string) (string, error) {
	name := plan
	for _, n := range []string{flag, sidecar} {
		if n != "" {
			name = n
			break
		}
	}
	name = strings.TrimPrefix(name, "keel/")
	if !branchName.MatchString(name) || strings.Contains(name, "..") || strings.HasSuffix(name, ".lock") {
		return "", fmt.Errorf("%q is not a usable branch name: letters, digits, '.', '_', '-' and '/' between parts", name)
	}
	return "keel/" + name, nil
}

// prepareWorktree puts the project's factory worktree on the plan's branch.
func (r *planRun) prepareWorktree() error {
	b, err := planBranch(r.opts.branch, r.sc.Branch, r.name)
	if err != nil {
		return err
	}
	r.branch = b
	r.worktree = branchDir(r.repo, r.branch)
	if err := switchWorktree(r.repo, r.worktree, r.branch); err != nil {
		return err
	}
	r.base, _ = gitIn(r.worktree, "rev-parse", "HEAD")
	// The project's rules are not part of the branch: give the worktree the repository's own.
	os.MkdirAll(filepath.Join(r.worktree, ".keel"), 0o755)
	for _, f := range []string{"regulator.json", "checks.json", "env"} {
		if b, err := os.ReadFile(filepath.Join(r.repo, ".keel", f)); err == nil {
			os.WriteFile(filepath.Join(r.worktree, ".keel", f), b, 0o644)
		}
	}
	// The plan and its sidecar may be uncommitted, so the branch does not have them. Give agents a copy
	// they can read: .keel is read-only in a sandbox, so nobody can edit the plan under a run.
	os.RemoveAll(filepath.Join(r.worktree, ".keel", "plan"))
	os.MkdirAll(filepath.Join(r.worktree, ".keel", "plan"), 0o755)
	for _, ext := range []string{".md", ".plan.json"} {
		if b, err := os.ReadFile(strings.TrimSuffix(r.opts.planPath, filepath.Ext(r.opts.planPath)) + ext); err == nil {
			os.WriteFile(filepath.Join(r.worktree, r.agentPlanPath(ext)), b, 0o644)
		}
	}
	return nil
}

// switchWorktree makes dir a worktree of repo with branch checked out, creating either as needed. A
// branch that exists is continued; a new one starts at the repository's current commit. A worktree
// with uncommitted work of another branch (a halted run) is never overwritten.
func switchWorktree(repo, dir, branch string) error {
	if _, err := gitIn(repo, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return errors.New("the repository has no commit yet, so the plan's branch has nothing to start from. " +
			"Commit the project setup and the plan (git add -A && git commit), then run again")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return err
		}
		args := []string{"worktree", "add", "--detach", dir, "HEAD"}
		if out, err := gitIn(repo, args...); err != nil {
			return fmt.Errorf("git %s: %s", strings.Join(args, " "), out)
		}
	}
	cur, _ := gitIn(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if cur == branch {
		return nil
	}
	if dirty := dirtyFiles(dir); len(dirty) > 0 {
		label := cur
		if cur == "HEAD" {
			label = "no branch"
		}
		return fmt.Errorf("the factory worktree %s holds uncommitted work (%s, on %s, for example %s). Continue that run with keel run, or discard it with keel run clean", dir, fmt.Sprint(len(dirty), " files"), label, dirty[0])
	}
	args := []string{"switch", branch}
	if _, err := gitIn(repo, "rev-parse", "--verify", "--quiet", branch); err != nil {
		head, _ := gitIn(repo, "rev-parse", "HEAD")
		args = []string{"switch", "-c", branch, head}
	}
	if out, err := gitIn(dir, args...); err != nil {
		return fmt.Errorf("git %s: %s", strings.Join(args, " "), out)
	}
	if len(args) == 4 {
		// A new branch remembers the branch it started from: keel branch merge moves that one.
		if base, err := gitIn(repo, "symbolic-ref", "--short", "HEAD"); err == nil {
			gitIn(repo, "config", "branch."+branch+".keelbase", base)
		}
	}
	return nil
}

// dirtyFiles lists changed and untracked files of a worktree, leaving out .keel, which Keel fills.
// It reads git status -z untrimmed: the status column starts with a space for a file changed but
// not staged, and trimming the output once cut the first file's name ("src/app.js" became
// "rc/app.js"), so the gate never checked it.
func dirtyFiles(dir string) []string {
	out, err := exec.Command("git", "-C", dir, "status", "--porcelain", "-z", "--untracked-files=all").Output()
	if err != nil {
		return nil
	}
	var files []string
	entries := strings.Split(string(out), "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		if e[0] == 'R' || e[0] == 'C' {
			i++ // a rename or copy is followed by its old name
		}
		if f := e[3:]; !strings.HasPrefix(f, ".keel/") {
			files = append(files, f)
		}
	}
	return files
}

// agentPlanPath is where agents find the plan (ext ".md") or its sidecar (".plan.json"), relative to
// the worktree.
func (r *planRun) agentPlanPath(ext string) string {
	return filepath.Join(".keel", "plan", r.name+ext)
}

// pool returns the run's factory floor, created on first use with the accounts of the workers and
// of the check agent attached together.
func (r *planRun) pool() (*workerPool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.workers != nil {
		return r.workers, nil
	}
	p, err := newWorkerPool(r.worktree, r.opts.profile, r.opts.account, r.opts.checkAccount)
	if err != nil {
		return nil, err
	}
	r.workers = p
	return p, nil
}

// account adds the usage of one agent to the totals, and says whether the run may go on.
func (r *planRun) account(kind string, res *WorkerResult) {
	if res == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.totals[kind]
	if t == nil {
		t = &Usage{}
		r.totals[kind] = t
	}
	t.Input += res.Usage.Input
	t.CacheWrite += res.Usage.CacheWrite
	t.CacheRead += res.Usage.CacheRead
	t.Output += res.Usage.Output
	r.cost += res.CostUSD
}

func (r *planRun) overBudget() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.opts.maxUSD > 0 && r.cost >= r.opts.maxUSD
}

func (r *planRun) execute(ctx context.Context, complete map[string]bool) error {
	var lastGroup string
	hooks := r.postPlanHookList()
	for gi, g := range r.sc.Groups {
		stages, err := planpkg.DeriveStages(g, r.sc.Dependencies)
		if err != nil {
			return err
		}
		var todo []string
		if r.opts.mode != "step" {
			for _, st := range stages {
				for _, s := range st {
					if !complete[s] {
						todo = append(todo, s)
					}
				}
			}
			if len(todo) > 0 {
				r.logf("group %s: one agent for %d steps: %s", g.Name, len(todo), strings.Join(todo, ", "))
				if err := r.runUnit(ctx, g.Name, todo); err != nil {
					return err
				}
			}
			stages = nil
		}
		for _, st := range stages {
			var stage []string
			for _, s := range st {
				if !complete[s] {
					stage = append(stage, s)
				}
			}
			if len(stage) == 0 {
				continue
			}
			todo = append(todo, stage...)
			r.logf("group %s, stage of %d: %s", g.Name, len(stage), strings.Join(stage, ", "))
			if err := r.runStage(ctx, g.Name, stage, todo); err != nil {
				return err
			}
		}
		if len(todo) == 0 {
			r.logf("group %s: already complete", g.Name)
			continue
		}
		lastGroup = g.Name
		if gi == len(r.sc.Groups)-1 && len(hooks) == 0 {
			break // the final gate below stands in for the gate after the last group
		}
		// With post-plan hooks, the last group is gated and committed on its own too, so the
		// hooks' edits get a commit of their own that can be reviewed apart.
		if err := r.gateWithRepair(ctx, g.Name, r.opts.gate, false, todo); err != nil {
			return err
		}
		r.commit("group " + g.Name)
	}
	if lastGroup == "" {
		return nil
	}
	for _, h := range hooks {
		r.runHook(ctx, h, r.sentFiles())
	}
	if err := r.gateWithRepair(ctx, lastGroup, r.opts.finalGate, true, r.sent); err != nil {
		return err
	}
	if len(hooks) > 0 {
		r.commit("post-plan hooks (/" + strings.Join(hooks, ", /") + ")")
	} else {
		r.commit("group " + lastGroup)
	}
	if r.opts.noCheck {
		r.logf("no check agent (--no-check)")
		return nil
	}
	return r.runCheck(ctx)
}

func (r *planRun) commit(what string) {
	gitIn(r.worktree, "add", "-A", "--", ".", ":!.keel")
	if _, err := gitIn(r.worktree, "diff", "--cached", "--quiet"); err == nil {
		return
	}
	if out, err := gitIn(r.worktree, "commit", "--no-verify", "-m", "keel run "+r.name+": "+what); err != nil {
		r.logf("could not commit %s: %s", what, out)
		return
	}
	r.logf("committed %s to %s", what, r.branch)
}

// runStage runs the steps of one stage at the same time, then retries the ones that did not finish once.
func (r *planRun) runStage(ctx context.Context, group string, stage, groupSoFar []string) error {
	siblings := func(self string) []string {
		var out []string
		for _, s := range stage {
			if s != self {
				out = append(out, r.files[s]...)
			}
		}
		return out
	}
	runMany := func(steps []string, rework map[string]string) {
		sem := make(chan struct{}, r.opts.parallel)
		var wg sync.WaitGroup
		for _, s := range steps {
			s := s
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				r.runStep(ctx, group, s, siblings(s), rework[s])
			}()
		}
		wg.Wait()
	}
	runMany(stage, nil)
	for attempt := 0; attempt < 1; attempt++ {
		rework := map[string]string{}
		var again []string
		for _, s := range stage {
			if a := r.records[s].answer; a == nil || (a.Status != "done" && a.Status != "doneWithDeviation") {
				again = append(again, s)
				rework[s] = "your previous attempt did not finish: " + r.records[s].report
			}
		}
		if len(again) == 0 || ctx.Err() != nil {
			break
		}
		if err := accountReserve(r.opts.account, time.Now()); err != nil {
			return err
		}
		r.logf("group %s: sending %s again once", group, strings.Join(again, ", "))
		runMany(again, rework)
	}
	for _, s := range stage {
		if a := r.records[s].answer; a == nil || (a.Status != "done" && a.Status != "doneWithDeviation") {
			return fmt.Errorf("step %s did not finish: %s", s, r.records[s].report)
		}
	}
	return nil
}

func finished(rec *stepRecord) bool {
	return rec != nil && rec.answer != nil && (rec.answer.Status == "done" || rec.answer.Status == "doneWithDeviation")
}

// runUnit gives the steps of a group to one agent (--mode group or plan), then the steps it did not
// finish to one agent once more.
func (r *planRun) runUnit(ctx context.Context, group string, steps []string) error {
	r.runSteps(ctx, group, steps, "")
	var again, said []string
	for _, s := range steps {
		if !finished(r.records[s]) {
			again = append(again, s)
			said = append(said, "step "+s+": "+r.records[s].report)
		}
	}
	if len(again) > 0 && ctx.Err() == nil {
		if err := accountReserve(r.opts.account, time.Now()); err != nil {
			return err
		}
		r.logf("group %s: sending %s again once", group, strings.Join(again, ", "))
		r.runSteps(ctx, group, again, "Your previous attempt did not finish these steps:\n"+strings.Join(said, "\n"))
	}
	for _, s := range steps {
		if !finished(r.records[s]) {
			return fmt.Errorf("step %s did not finish: %s", s, r.records[s].report)
		}
	}
	return nil
}

// runSteps runs one agent that carries several steps in order. In --mode plan it continues the
// run's session, so the agent keeps what it read and did in earlier groups.
func (r *planRun) runSteps(ctx context.Context, group string, nums []string, rework string) {
	r.mu.Lock()
	for _, n := range nums {
		known := false
		for _, s := range r.sent {
			known = known || s == n
		}
		if !known {
			r.sent = append(r.sent, n)
		}
	}
	resume := ""
	if r.opts.mode == "plan" {
		resume = r.session
	}
	r.mu.Unlock()
	finishAll := func(status, msg string) {
		for _, n := range nums {
			appendProgress(r.progress, ProgressLine{Run: r.id, Kind: "step", Group: group, Step: n, Status: status, Error: msg})
			r.mu.Lock()
			r.records[n] = &stepRecord{report: msg}
			r.mu.Unlock()
		}
	}
	if r.overBudget() {
		finishAll("notDone", "not started: the run's --max-usd was reached")
		r.logf("steps %s: not started, --max-usd reached", strings.Join(nums, ", "))
		return
	}
	p, err := r.pool()
	if err != nil {
		finishAll("notDone", err.Error())
		return
	}
	var steps []planpkg.Step
	var boundary []string
	seen := map[string]bool{}
	for _, n := range nums {
		steps = append(steps, r.steps[n])
		for _, f := range r.files[n] {
			if !seen[f] {
				seen[f] = true
				boundary = append(boundary, f)
			}
		}
	}
	r.logf("steps %s: one agent started", strings.Join(nums, ", "))
	res, err := p.Run(ctx, WorkerSpec{Role: roleWorker, Account: r.opts.account, Schema: stepsAnswerSchema, System: multiStepSystemPrompt,
		Prompt: multiStepPrompt(r.agentPlanPath(".md"), steps, boundary, rework, resume != ""), AllowedFiles: boundary,
		Model: r.opts.model, Effort: r.opts.effort, Resume: resume, Timeout: time.Duration(len(nums)) * 20 * time.Minute})
	if res != nil && r.opts.mode == "plan" {
		r.mu.Lock()
		if resume != "" && res.SessionID == resume {
			whole := res.CostUSD
			res.CostUSD -= r.sessionCost // Claude counts a continued session's cost from its start
			r.sessionCost = whole
		} else if res.SessionID != "" {
			r.session, r.sessionCost = res.SessionID, res.CostUSD
		}
		r.mu.Unlock()
	}
	r.account("worker", res)
	var answers []json.RawMessage
	if err == nil {
		var all struct {
			Steps []json.RawMessage `json:"steps"`
		}
		err = json.Unmarshal(res.Answer, &all)
		answers = all.Steps
	}
	if err != nil {
		finishAll("notDone", err.Error())
		r.logf("steps %s: failed: %v", strings.Join(nums, ", "), err)
		return
	}
	byStep := map[string]json.RawMessage{}
	for _, a := range answers {
		var head struct {
			Step string `json:"step"`
		}
		if json.Unmarshal(a, &head) == nil {
			byStep[strings.TrimPrefix(head.Step, "Step ")] = a
		}
	}
	for i, n := range nums {
		line := ProgressLine{Run: r.id, Kind: "step", Group: group, Step: n}
		if i == 0 && res != nil { // the agent's usage is counted once, on its first step
			u := res.Usage
			line.Session, line.Usage, line.CostUSD, line.Turns, line.Denials = res.SessionID, &u, res.CostUSD, res.Turns, res.Denials
			line.Refused, line.Unruled = res.Refused, r.unruled(res)
		}
		rec := &stepRecord{}
		answer, perr := ParseWorkerAnswer(byStep[n])
		if byStep[n] == nil {
			perr = errors.New("the agent gave no record for this step")
		}
		if perr != nil {
			line.Status, line.Error, rec.report = "notDone", perr.Error(), perr.Error()
		} else {
			line.Status, line.Answer, rec.answer = answer.Status, byStep[n], answer
			rec.report = answer.Status + ": " + answer.Summary
			for _, x := range []struct{ k, v string }{{"deviation", answer.Deviation}, {"blocker", answer.Blocker}, {"carry-forward defect", answer.CarryForwardDefect}} {
				if x.v != "" && strings.ToLower(x.v) != "none" {
					rec.report += " | " + x.k + ": " + x.v
				}
			}
		}
		appendProgress(r.progress, line)
		r.mu.Lock()
		r.records[n] = rec
		r.mu.Unlock()
	}
	r.logf("steps %s: agent answered (%d turns, %d refused tool calls, $%.2f)", strings.Join(nums, ", "), res.Turns, res.Denials, res.CostUSD)
	r.logRefused(res)
}

func (r *planRun) runStep(ctx context.Context, group, num string, siblings []string, rework string) {
	st := r.steps[num]
	r.mu.Lock()
	decisions := append([]string(nil), r.decisions...)
	known := false
	for _, s := range r.sent {
		if s == num {
			known = true
		}
	}
	if !known {
		r.sent = append(r.sent, num)
	}
	r.mu.Unlock()
	rec := &stepRecord{}
	finish := func(line ProgressLine, rep string) {
		line.Run, line.Kind, line.Group, line.Step = r.id, "step", group, num
		appendProgress(r.progress, line)
		rec.report = rep
		r.mu.Lock()
		r.records[num] = rec
		r.mu.Unlock()
	}
	if r.overBudget() {
		finish(ProgressLine{Status: "notDone", Error: "the run's --max-usd was reached"}, "not started: the run's --max-usd was reached")
		r.logf("step %s: not started, --max-usd reached", num)
		return
	}
	p, err := r.pool()
	if err != nil {
		finish(ProgressLine{Status: "notDone", Error: err.Error()}, err.Error())
		r.logf("step %s: no factory floor: %v", num, err)
		return
	}
	r.logf("step %s: worker started (%s)", num, st.Title)
	spec := WorkerSpec{Role: roleWorker, Account: r.opts.account, Prompt: workerPrompt(r.agentPlanPath(".md"), st, r.files[num], siblings, decisions, rework),
		AllowedFiles: r.files[num], Model: r.opts.model, Effort: r.opts.effort}
	res, err := p.Run(ctx, spec)
	r.account("worker", res)
	line := ProgressLine{}
	if res != nil {
		u := res.Usage
		line.Session, line.Usage, line.CostUSD, line.Turns, line.Denials = res.SessionID, &u, res.CostUSD, res.Turns, res.Denials
		line.Refused, line.Unruled = res.Refused, r.unruled(res)
	}
	var answer *WorkerAnswer
	if err == nil {
		answer, err = ParseWorkerAnswer(res.Answer)
	}
	if err != nil {
		line.Status, line.Error = "notDone", err.Error()
		finish(line, err.Error())
		r.logf("step %s: failed: %v", num, err)
		return
	}
	line.Status, line.Answer = answer.Status, res.Answer
	rec.answer = answer
	rep := answer.Status + ": " + answer.Summary
	for _, x := range []struct{ k, v string }{{"deviation", answer.Deviation}, {"blocker", answer.Blocker}, {"carry-forward defect", answer.CarryForwardDefect}} {
		if x.v != "" && strings.ToLower(x.v) != "none" {
			rep += " | " + x.k + ": " + x.v
		}
	}
	if d := answer.DecisionForLaterSteps; d != "" && strings.ToLower(d) != "none" {
		r.mu.Lock()
		r.decisions = append(r.decisions, "step "+num+": "+d)
		r.mu.Unlock()
	}
	finish(line, rep)
	r.logf("step %s: %s (%d turns, %d refused tool calls, $%.2f)", num, answer.Status, res.Turns, res.Denials, res.CostUSD)
	r.logRefused(res)
}

type gateAnswer struct {
	Green       bool `json:"green"`
	NeedsRework []struct {
		Step string `json:"step"`
		Said string `json:"said"`
	} `json:"needsRework"`
	Blocked string `json:"blocked"`
	Summary string `json:"summary"`
}

// gateWithRepair runs a gate goal. A red goal starts one repair agent, sends back the steps it
// names, and runs the goal again; after two rounds the run halts.
func (r *planRun) gateWithRepair(ctx context.Context, group string, goal []string, barrier bool, sent []string) error {
	label := "gate"
	if barrier {
		label = "final gate"
	}
	for round := 0; ; round++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p, err := r.pool()
		if err != nil {
			return err
		}
		r.logf("group %s: %s: running the quality checks and %s", group, label, strings.Join(goal, " "))
		checksOut, checksOK, err := r.gateChecks(ctx)
		if err != nil {
			return err
		}
		code, out, err := p.Exec(ctx, goal, 0)
		if err != nil {
			return err
		}
		green := code == 0 && checksOK
		if !checksOK { // after the goal's output, so the repair agent's last lines keep it
			out += "\n\nThe quality checks of the group's files (host check) failed:\n" + checksOut
			r.logf("group %s: the quality checks found problems in the group's files", group)
		}
		appendProgress(r.progress, ProgressLine{Run: r.id, Kind: "gate", Group: group, Green: &green, Barrier: barrier, Tail: lastLines(out, 40)})
		if green {
			r.logf("group %s: %s is green", group, label)
			return nil
		}
		var why []string
		if !checksOK {
			why = append(why, "the quality checks failed")
		}
		if code != 0 {
			why = append(why, fmt.Sprintf("%s exited %d", strings.Join(goal, " "), code))
		}
		r.logf("group %s: %s is RED: %s", group, label, strings.Join(why, ", "))
		if round >= 2 {
			return fmt.Errorf("the %s of group %s is still red after %d repair rounds:\n%s", label, group, round, lastLines(out, 15))
		}
		if r.overBudget() {
			return errors.New("the gate is red and the run's --max-usd was reached")
		}
		var complaints []string
		for _, s := range sent {
			if rec := r.records[s]; rec != nil && rec.answer != nil && rec.answer.Blocker != "" && strings.ToLower(rec.answer.Blocker) != "none" {
				complaints = append(complaints, "step "+s+": "+rec.answer.Blocker)
			}
		}
		r.logf("group %s: repair agent started (round %d)", group, round+1)
		res, err := p.Run(ctx, WorkerSpec{Role: roleGate, Account: r.opts.account, Schema: gateAnswerSchema, Model: r.opts.model, Effort: r.opts.effort,
			Prompt: repairPrompt(strings.Join(goal, " "), lastLines(out, 80), sent, r.files, strings.Join(complaints, "\n"))})
		r.account("repair", res)
		line := ProgressLine{Run: r.id, Kind: "repair", Group: group}
		if res != nil {
			u := res.Usage
			line.Session, line.Usage, line.CostUSD, line.Turns, line.Denials, line.Answer = res.SessionID, &u, res.CostUSD, res.Turns, res.Denials, res.Answer
			line.Refused, line.Unruled = res.Refused, r.unruled(res)
		}
		var ans gateAnswer
		if err == nil {
			err = json.Unmarshal(res.Answer, &ans)
		}
		if err != nil {
			line.Error = err.Error()
			appendProgress(r.progress, line)
			return fmt.Errorf("the repair agent of group %s gave no usable answer: %v", group, err)
		}
		appendProgress(r.progress, line)
		r.logf("group %s: repair agent answered (%d turns, %d refused tool calls, $%.2f): %s", group, res.Turns, res.Denials, res.CostUSD, oneLine(ans.Summary))
		r.logRefused(res)
		if !ans.Green && len(ans.NeedsRework) == 0 && ans.Blocked != "" && strings.ToLower(ans.Blocked) != "none" {
			return fmt.Errorf("the repair agent of group %s is blocked: %s", group, ans.Blocked)
		}
		for _, nr := range ans.NeedsRework {
			if _, ok := r.steps[nr.Step]; !ok {
				continue
			}
			r.logf("step %s: sent back by the gate", nr.Step)
			r.runStep(ctx, group, nr.Step, nil, nr.Said)
		}
	}
}

type checkAnswer struct {
	Claims     []Claim     `json:"claims"`
	PlanFaults []PlanFault `json:"planFaults"`
}

// postPlanHookList returns the post-plan hooks this run will start, one agent each, after the last
// group and before the final gate, so the gate and the check agent judge their changes too. Each
// may write only the files the run's steps owned. A hook that fails or gives no usable answer is
// reported; it never stops the run.
func (r *planRun) postPlanHookList() []string {
	if r.opts.noHooks {
		r.logf("no post-plan hooks (--no-hooks)")
		return nil
	}
	hooks, _, err := postPlanHooks(r.repo)
	if err != nil {
		r.logf("post-plan hooks: %v", err)
		return nil
	}
	return hooks
}

// sentFiles are the files of the steps this run sent to agents, each once.
func (r *planRun) sentFiles() []string {
	var files []string
	seen := map[string]bool{}
	for _, s := range r.sent {
		for _, f := range r.files[s] {
			if !seen[f] {
				seen[f] = true
				files = append(files, f)
			}
		}
	}
	return files
}

func (r *planRun) runHook(ctx context.Context, name string, files []string) {
	line := ProgressLine{Run: r.id, Kind: "hook", Hook: name}
	command, err := hookCommand(r.repo, name)
	if err != nil {
		line.Error = err.Error()
		appendProgress(r.progress, line)
		r.logf("hook /%s: %v", name, err)
		return
	}
	if r.overBudget() {
		r.logf("hook /%s was not started: --max-usd reached", name)
		return
	}
	p, err := r.pool()
	if err != nil {
		r.logf("hook /%s: %v", name, err)
		return
	}
	r.logf("hook /%s started: %d file(s)", name, len(files))
	res, err := p.Run(ctx, WorkerSpec{Role: roleWorker, Account: r.opts.account, Schema: hookAnswerSchema, System: hookSystemPrompt,
		Model: r.opts.model, Effort: r.opts.effort, AllowedFiles: files,
		Prompt: hookPrompt(r.agentPlanPath(".md"), r.base, files, name, command)})
	r.account("hook", res)
	if res != nil {
		u := res.Usage
		line.Session, line.Usage, line.CostUSD, line.Turns, line.Denials = res.SessionID, &u, res.CostUSD, res.Turns, res.Denials
		line.Refused, line.Unruled = res.Refused, r.unruled(res)
		line.Answer = res.Answer
	}
	var ans hookAnswer
	if err == nil {
		err = json.Unmarshal(res.Answer, &ans)
	}
	if err != nil {
		line.Error = err.Error()
		appendProgress(r.progress, line)
		r.logf("hook /%s: no usable answer: %v", name, err)
		return
	}
	appendProgress(r.progress, line)
	r.logf("hook /%s: %d change(s), %d left as is", name, len(ans.Changed), len(ans.Left))
}

func (r *planRun) runCheck(ctx context.Context) error {
	if len(r.sent) == 0 {
		return nil
	}
	if r.overBudget() {
		r.logf("the check agent was not started: --max-usd reached")
		return nil
	}
	p, err := r.pool()
	if err != nil {
		return err
	}
	reports := map[string]string{}
	for _, s := range r.sent {
		if rec := r.records[s]; rec != nil {
			reports[s] = rec.report
		}
	}
	r.logf("check agent started: %d claim(s) to refute", len(r.sent))
	model := r.opts.checkModel
	if model == "" {
		model = r.opts.model
	}
	effort := r.opts.checkEffort
	if effort == "" {
		effort = r.opts.effort
	}
	res, err := p.Run(ctx, WorkerSpec{Role: roleCheck, Account: r.opts.checkAccount, Schema: checkAnswerSchema, Model: model, Effort: effort,
		DisallowedTools: []string{"Edit", "MultiEdit", "Write", "NotebookEdit"},
		Prompt:          checkPrompt(r.agentPlanPath(".md"), r.base, r.sent, r.files, reports)})
	r.account("check", res)
	line := ProgressLine{Run: r.id, Kind: "check"}
	if res != nil {
		u := res.Usage
		line.Session, line.Usage, line.CostUSD, line.Turns, line.Denials = res.SessionID, &u, res.CostUSD, res.Turns, res.Denials
		line.Refused, line.Unruled = res.Refused, r.unruled(res)
	}
	var ans checkAnswer
	if err == nil {
		err = json.Unmarshal(res.Answer, &ans)
	}
	if err != nil {
		line.Error = err.Error()
		appendProgress(r.progress, line)
		r.logf("check agent: no usable answer: %v", err)
		return nil // a missing check is reported, it does not undo a green run
	}
	line.Claims, line.PlanFaults = ans.Claims, ans.PlanFaults
	appendProgress(r.progress, line)
	held := 0
	for _, c := range ans.Claims {
		if c.Answer == "held" {
			held++
		}
	}
	r.logf("check agent: %d of %d claims held", held, len(ans.Claims))
	return nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

// report builds the run's report from the progress file: one for the terminal, one in Markdown for
// the file next to the plan.
func (r *planRun) report() (terminal, markdown string) {
	rep := buildReport(readProgress(r.progress), r.id, r.name, stepTitles(r.text))
	rep.Worktree, rep.Allowances = r.worktree, r.allowances()
	return rep.terminal(reportWidth(), style{color: colorWanted(false)}), rep.markdown()
}

func lastOfKind(lines []ProgressLine, run, kind string) *ProgressLine {
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].Run == run && lines[i].Kind == kind {
			return &lines[i]
		}
	}
	return nil
}

func runStatus(args []string) error {
	path, err := planPathArg(args)
	if err != nil {
		return err
	}
	text, sc, err := loadPlan(path)
	if err != nil {
		return err
	}
	lines := readProgress(planpkg.ProgressPath(path))
	done := completedSteps(lines)
	titles := map[string]string{}
	for _, s := range planpkg.ReadSteps(text) {
		titles[s.Number] = s.Title
	}
	n := 0
	for _, g := range sc.Groups {
		fmt.Printf("group %s\n", g.Name)
		for _, s := range g.Steps {
			mark := "to do"
			if done[s] {
				mark, n = "complete", n+1
			}
			fmt.Printf("  step %s  %s  %s\n", s, mark, titles[s])
		}
	}
	fmt.Printf("%d steps complete\n", n)
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].Kind == "runEnded" {
			fmt.Printf("last run %s: %s %s\n", lines[i].Run, lines[i].Ended, lines[i].Said)
			break
		}
	}
	return nil
}

// cleanProject removes all of a project's branch worktrees and deletes their factory floors.
func cleanProject(repo, profile string) error {
	entries, _ := os.ReadDir(runsDir(repo))
	for _, e := range entries {
		if e.IsDir() {
			if err := removeWorktree(repo, filepath.Join(runsDir(repo), e.Name()), profile); err != nil {
				return err
			}
		}
	}
	os.Remove(runsDir(repo))
	return nil
}

// removeWorktree removes one branch worktree and deletes the factory floor that mounts it.
func removeWorktree(repo, wd, profile string) error {
	if _, err := os.Stat(wd); err == nil {
		if out, err := gitIn(repo, "worktree", "remove", "--force", wd); err != nil {
			return fmt.Errorf("git worktree remove: %s", out)
		}
	}
	name := sandboxName(wd, profile)
	if sandboxPhase(name) != "" {
		if err := openshellRun("sandbox", "delete", name); err != nil {
			return err
		}
	}
	if reg, err := loadRegistry(); err == nil && reg.Sandboxes[name] != nil {
		return brokerRemove([]string{name})
	}
	return nil
}

func runClean(args []string) error {
	profile, folder := "android", "."
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--profile" && i+1 < len(args):
			profile = args[i+1]
			i++
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %s (see keel run --help)", args[i])
		default:
			folder = args[i]
		}
	}
	abs, err := filepath.Abs(folder)
	if err != nil {
		return err
	}
	repo, err := gitIn(abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("%s is not inside a git repository", abs)
	}
	if err := cleanProject(repo, profile); err != nil {
		return err
	}
	fmt.Printf("removed the branch worktrees and factory floors of %s; branches keel/* stay\n", tilde(repo))
	return nil
}

// logRefused lists an agent's refused tool calls under its answer, so a run shows what the guards
// stopped, not only how often.
func (r *planRun) logRefused(res *WorkerResult) {
	if res == nil {
		return
	}
	for _, x := range res.Refused {
		r.logf("  refused: %s", x)
	}
}
