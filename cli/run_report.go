package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	planpkg "keel/plan"
)

// The report of a run, built from the progress file alone, so that keel run report can show it again
// at any time. It is rendered twice: for the terminal (wrapped to the window, with marks, colour and
// aligned columns) and as Markdown for <plan>.report.md.

type reportStep struct {
	Num, Title, Status, Summary, Error string
	Notes                              [][2]string // label, text: deviation, blocker, defect, later
}

type reportGroup struct {
	Name    string
	Steps   []reportStep
	Gate    string   // green, red, or "" when it did not run
	Repairs []string // what each repair agent said
}

type reportCost struct {
	Kind string
	Usage
	USD float64
}

type runReport struct {
	ID, Plan, Ended, Said  string
	Branch, Base, Worktree string
	Groups                 []reportGroup
	Allowances             []string
	Unruled                []string // patterns of refused commands no rule allowed
	Simplified             bool
	SimplifyError          string
	Simplify               simplifyAnswer
	Checked                bool
	CheckError             string
	Claims                 []Claim
	PlanFaults             []PlanFault
	Costs                  []reportCost
	Total                  reportCost
}

// buildReport gathers the run's lines of the progress file. titles names the plan's steps.
func buildReport(lines []ProgressLine, runID, plan string, titles map[string]string) runReport {
	rep := runReport{ID: runID, Plan: plan}
	costs := map[string]*reportCost{}
	groupAt := map[string]int{}
	group := func(name string) *reportGroup {
		if i, ok := groupAt[name]; ok {
			return &rep.Groups[i]
		}
		groupAt[name] = len(rep.Groups)
		rep.Groups = append(rep.Groups, reportGroup{Name: name})
		return &rep.Groups[len(rep.Groups)-1]
	}
	for _, l := range lines {
		if l.Run != runID {
			continue
		}
		kind := map[string]string{"step": "worker", "repair": "repair", "simplify": "simplify", "check": "check"}[l.Kind]
		if kind != "" && l.Usage != nil {
			c := costs[kind]
			if c == nil {
				c = &reportCost{Kind: kind}
				costs[kind] = c
			}
			c.Input += l.Usage.Input
			c.CacheWrite += l.Usage.CacheWrite
			c.CacheRead += l.Usage.CacheRead
			c.Output += l.Usage.Output
			c.USD += l.CostUSD
		}
		rep.Unruled = mergeUnruled(rep.Unruled, l.Unruled)
		switch l.Kind {
		case "runStarted":
			rep.Branch, rep.Base = l.Branch, l.Base
			for _, g := range l.Groups {
				group(g.Name)
			}
		case "step":
			s := reportStep{Num: l.Step, Title: titles[l.Step], Status: l.Status, Error: l.Error}
			var a WorkerAnswer
			if json.Unmarshal(l.Answer, &a) == nil {
				s.Summary = a.Summary
				for _, n := range [][2]string{{"deviation", a.Deviation}, {"blocker", a.Blocker}, {"defect", a.CarryForwardDefect}, {"for later", a.DecisionForLaterSteps}} {
					if t := strings.TrimSpace(n[1]); t != "" && !strings.EqualFold(t, "none") {
						s.Notes = append(s.Notes, [2]string{n[0], t})
					}
				}
			}
			g := group(l.Group)
			for i := range g.Steps { // a step sent back replaces its first answer
				if g.Steps[i].Num == s.Num {
					g.Steps[i] = s
					s.Num = ""
				}
			}
			if s.Num != "" {
				g.Steps = append(g.Steps, s)
			}
		case "gate":
			if l.Green != nil {
				group(l.Group).Gate = map[bool]string{true: "green", false: "red"}[*l.Green]
			}
		case "repair":
			var a gateAnswer
			if json.Unmarshal(l.Answer, &a) == nil && a.Summary != "" {
				g := group(l.Group)
				g.Repairs = append(g.Repairs, a.Summary)
			}
		case "simplify":
			rep.Simplified, rep.SimplifyError = true, l.Error
			_ = json.Unmarshal(l.Answer, &rep.Simplify)
		case "check":
			rep.Checked, rep.CheckError = true, l.Error
			rep.Claims, rep.PlanFaults = l.Claims, l.PlanFaults
		case "runEnded":
			rep.Ended, rep.Said = l.Ended, l.Said
		}
	}
	for _, g := range rep.Groups {
		sort.SliceStable(g.Steps, func(i, j int) bool { return stepLess(g.Steps[i].Num, g.Steps[j].Num) })
	}
	for _, k := range []string{"worker", "repair", "simplify", "check"} {
		if c := costs[k]; c != nil {
			rep.Costs = append(rep.Costs, *c)
			rep.Total.Input += c.Input
			rep.Total.CacheWrite += c.CacheWrite
			rep.Total.CacheRead += c.CacheRead
			rep.Total.Output += c.Output
			rep.Total.USD += c.USD
		}
	}
	rep.Total.Kind = "total"
	if rep.Ended == "" {
		rep.Ended = "running"
	}
	return rep
}

// stepLess orders step numbers as numbers: 1.2 before 1.10.
func stepLess(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		if as[i] != bs[i] {
			var x, y int
			fmt.Sscan(as[i], &x)
			fmt.Sscan(bs[i], &y)
			return x < y
		}
	}
	return len(as) < len(bs)
}

// words turns a status such as doneWithDeviation into "done with deviation".
func words(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) && i > 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// stepMark is a step's mark: done, done with something to look at, or not done.
func stepMark(s reportStep) string {
	attention := false
	for _, n := range s.Notes {
		attention = attention || n[0] != "for later" // a decision for later steps is information, not a warning
	}
	switch {
	case s.Status == "done" && !attention:
		return "ok"
	case s.Status == "done" || s.Status == "doneWithDeviation":
		return "warn"
	}
	return "bad"
}

func claimMark(answer string) string {
	return map[string]string{"held": "ok", "notProvable": "warn"}[answer] + map[bool]string{true: "bad"}[answer == "notHeld"]
}

// --- terminal ---

type style struct{ color bool }

func (s style) wrap(code, t string) string {
	if !s.color || t == "" {
		return t
	}
	return "\033[" + code + "m" + t + "\033[0m"
}
func (s style) bold(t string) string { return s.wrap("1", t) }
func (s style) dim(t string) string  { return s.wrap("2", t) }
func (s style) mark(m string) string {
	switch m {
	case "ok":
		return s.wrap("32", "✓")
	case "warn":
		return s.wrap("33", "!")
	case "bad":
		return s.wrap("31", "✗")
	}
	return " "
}

// wrapText breaks t into lines of at most width runes; a word longer than that gets its own line.
func wrapText(t string, width int) []string {
	var lines []string
	cur := ""
	for _, w := range strings.Fields(t) {
		switch {
		case cur == "":
			cur = w
		case utf8.RuneCountInString(cur)+1+utf8.RuneCountInString(w) <= width:
			cur += " " + w
		default:
			lines = append(lines, cur)
			cur = w
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// para writes t wrapped at width, every line indented; label, when set, stands in the first
// line's label column (labelWidth wide) and the text follows it.
func para(b *strings.Builder, st style, t string, indent, labelWidth, width int, label string) {
	pad := strings.Repeat(" ", indent)
	textWidth := max(20, width-indent-labelWidth)
	for i, l := range wrapText(t, textWidth) {
		lab := strings.Repeat(" ", labelWidth)
		if i == 0 && label != "" {
			lab = st.dim(fmt.Sprintf("%-*s", labelWidth, label))
		}
		fmt.Fprintf(b, "%s%s%s\n", pad, lab, l)
	}
}

func rule(b *strings.Builder, st style, title, right string, width int) {
	head := "── " + title + " "
	fill := width - utf8.RuneCountInString(head) - utf8.RuneCountInString(right) - 1
	if right != "" {
		right = " " + right
	} else {
		fill++
	}
	if !strings.HasSuffix(b.String(), "\n\n") {
		b.WriteString("\n")
	}
	fmt.Fprintf(b, "%s%s%s\n\n", st.bold(head), st.dim(strings.Repeat("─", max(3, fill))), right)
}

func (rep runReport) terminal(width int, st style) string {
	var b strings.Builder
	const indent, label = 9, 11
	endMark := map[string]string{"completed": "ok", "halted": "bad", "stopped": "warn"}[rep.Ended]
	title := fmt.Sprintf("Run %s · %s", rep.ID, rep.Plan)
	state := rep.Ended
	gap := max(2, width-utf8.RuneCountInString(title)-utf8.RuneCountInString(state)-2)
	fmt.Fprintf(&b, "%s%s%s %s\n", st.bold(title), strings.Repeat(" ", gap), st.mark(endMark), st.bold(state))
	fmt.Fprintf(&b, "%s\n", st.dim("branch "+rep.Branch+" · never merged or pushed by Keel"))
	if rep.Said != "" {
		b.WriteString("\n")
		para(&b, st, rep.Said, 0, label, width, "stopped")
	}

	rule(&b, st, "Steps", "", width)
	for _, g := range rep.Groups {
		gate := map[string]string{"green": st.wrap("32", "gate green"), "red": st.wrap("31", "gate red"), "": st.dim("not reached")}[g.Gate]
		fmt.Fprintf(&b, "%s  %s\n\n", st.dim("group "+g.Name), gate)
		for _, s := range g.Steps {
			status := words(s.Status)
			head := fmt.Sprintf(" %s %-5s %s", st.mark(stepMark(s)), s.Num, st.bold(s.Title))
			fmt.Fprintf(&b, "%s  %s\n", head, st.dim(status))
			if s.Summary != "" {
				para(&b, st, s.Summary, indent, 0, width, "")
			}
			if s.Error != "" {
				para(&b, st, s.Error, indent, label, width, "error")
			}
			for _, n := range s.Notes {
				para(&b, st, n[1], indent, label, width, n[0])
			}
			b.WriteString("\n")
		}
		for _, r := range g.Repairs {
			para(&b, st, r, indent, label, width, "repair")
			b.WriteString("\n")
		}
	}

	if len(rep.Allowances) > 0 {
		rule(&b, st, "Exempt from the code health standard", "", width)
		for _, a := range rep.Allowances {
			para(&b, st, a, 1, 2, width, "!")
		}
	}

	if rep.Simplified {
		rule(&b, st, "Simplify", fmt.Sprintf("%d changed · %d left", len(rep.Simplify.Changed), len(rep.Simplify.Left)), width)
		if rep.SimplifyError != "" {
			para(&b, st, rep.SimplifyError, 1, 8, width, "no answer")
		}
		for _, c := range rep.Simplify.Changed {
			para(&b, st, c, 1, 8, width, "changed")
		}
		for _, l := range rep.Simplify.Left {
			para(&b, st, l, 1, 8, width, "left")
		}
		if rep.Simplify.Checks != "" {
			para(&b, st, rep.Simplify.Checks, 1, 8, width, "checks")
		}
		b.WriteString("\n")
	}

	if rep.Checked {
		count := map[string]int{}
		for _, c := range rep.Claims {
			count[c.Answer]++
		}
		var parts []string
		for _, a := range []string{"notHeld", "notProvable", "held"} {
			if count[a] > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", count[a], words(a)))
			}
		}
		rule(&b, st, "Check agent", strings.Join(parts, " · "), width)
		if rep.CheckError != "" {
			para(&b, st, rep.CheckError, 1, label, width, "no answer")
		}
		claims := append([]Claim(nil), rep.Claims...)
		order := map[string]int{"notHeld": 0, "notProvable": 1, "held": 2}
		sort.SliceStable(claims, func(i, j int) bool { return order[claims[i].Answer] < order[claims[j].Answer] })
		for _, c := range claims {
			fmt.Fprintf(&b, " %s %-5s %s\n", st.mark(claimMark(c.Answer)), c.Step, st.dim(words(c.Answer)))
			para(&b, st, c.Claim, indent, 0, width, "")
			if c.Answer != "held" { // a held claim's evidence is in the report file
				para(&b, st, c.Evidence, indent, label, width, "evidence")
				if c.Repair != "" {
					para(&b, st, words(c.Repair)+": "+c.Inspect, indent, label, width, "repair")
				}
			}
			b.WriteString("\n")
		}
		for _, f := range rep.PlanFaults {
			fmt.Fprintf(&b, " %s %s\n", st.mark("warn"), st.dim("plan fault"))
			para(&b, st, f.Fault, indent, 0, width, "")
			b.WriteString("\n")
		}
	}

	if len(rep.Unruled) > 0 {
		rule(&b, st, "Refused for lack of a rule", "", width)
		para(&b, st, "These commands were refused because no rule allows them: "+strings.Join(rep.Unruled, ", ")+
			". To let agents run them in this project:", 1, 0, width, "")
		fmt.Fprintf(&b, " %s\n", allowLine(rep.Unruled, rep.project()))
	}

	rule(&b, st, "Cost", "", width)
	b.WriteString(costTable(rep, st))
	b.WriteString(st.dim(" list price; a cache read costs a tenth of an input token") + "\n")

	rule(&b, st, "Next", "", width)
	if rep.Ended == "completed" {
		fmt.Fprintf(&b, " git log %s\n git diff %s..%s\n", rep.Branch, short(rep.Base), rep.Branch)
	} else {
		fmt.Fprintf(&b, " keel run %s    continues from the progress file\n %s\n", rep.Plan, st.dim("the worktree "+rep.Worktree+" is kept"))
	}
	return b.String()
}

// costTable aligns the token counts and the cost in columns, numbers to the right, with a rule above
// the total.
func costTable(rep runReport, st style) string {
	row := func(c reportCost) []string {
		return []string{c.Kind, thousands(c.Input), thousands(c.CacheWrite), thousands(c.CacheRead), thousands(c.Output), fmt.Sprintf("$%.2f", c.USD)}
	}
	rows := [][]string{{"", "input", "cache write", "cache read", "output", "cost"}}
	for _, c := range rep.Costs {
		rows = append(rows, row(c))
	}
	rows = append(rows, row(rep.Total))
	w := make([]int, len(rows[0]))
	for _, r := range rows {
		for i, c := range r {
			w[i] = max(w[i], utf8.RuneCountInString(c))
		}
	}
	format := func(r []string) string {
		var b strings.Builder
		b.WriteString(" ")
		for i, c := range r {
			if i == 0 {
				fmt.Fprintf(&b, "%-*s", w[i], c)
			} else {
				fmt.Fprintf(&b, "   %*s", w[i], c)
			}
		}
		return b.String()
	}
	var b strings.Builder
	for i, r := range rows {
		switch {
		case i == 0:
			b.WriteString(st.dim(format(r)) + "\n")
		case i == len(rows)-1:
			b.WriteString(st.dim(" "+strings.Repeat("─", utf8.RuneCountInString(format(r))-1)) + "\n")
			b.WriteString(st.bold(format(r)) + "\n")
		default:
			b.WriteString(format(r) + "\n")
		}
	}
	return b.String()
}

func thousands(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func short(sha string) string { return sha[:min(8, len(sha))] }

// --- Markdown ---

func (rep runReport) markdown() string {
	var b strings.Builder
	sym := map[string]string{"ok": "✓", "warn": "!", "bad": "✗"}
	fmt.Fprintf(&b, "# Run %s of %s: %s\n\nBranch `%s`, never merged or pushed by Keel.\n", rep.ID, rep.Plan, rep.Ended, rep.Branch)
	if rep.Said != "" {
		fmt.Fprintf(&b, "\n**Stopped:** %s\n", rep.Said)
	}
	b.WriteString("\n## Steps\n")
	for _, g := range rep.Groups {
		gate := g.Gate
		if gate == "" {
			gate = "not reached"
		}
		fmt.Fprintf(&b, "\n### Group %s (gate %s)\n", g.Name, gate)
		for _, s := range g.Steps {
			fmt.Fprintf(&b, "\n**%s %s %s**: %s\n", sym[stepMark(s)], s.Num, s.Title, words(s.Status))
			if s.Summary != "" {
				fmt.Fprintf(&b, "\n%s\n", s.Summary)
			}
			if s.Error != "" || len(s.Notes) > 0 {
				b.WriteString("\n")
			}
			if s.Error != "" {
				fmt.Fprintf(&b, "- **error:** %s\n", s.Error)
			}
			for _, n := range s.Notes {
				fmt.Fprintf(&b, "- **%s:** %s\n", n[0], n[1])
			}
		}
		for _, r := range g.Repairs {
			fmt.Fprintf(&b, "\n**Repair agent:** %s\n", r)
		}
	}
	if len(rep.Unruled) > 0 {
		fmt.Fprintf(&b, "\n## Refused for lack of a rule\n\nThese commands were refused because no rule allows them: `%s`. To let agents run them in this project:\n\n```\n%s\n```\n",
			strings.Join(rep.Unruled, "`, `"), allowLine(rep.Unruled, rep.project()))
	}
	if len(rep.Allowances) > 0 {
		fmt.Fprintf(&b, "\n## Exempt from the code health standard\n\n- %s\n", strings.Join(rep.Allowances, "\n- "))
	}
	if rep.Simplified {
		b.WriteString("\n## Simplify\n\n")
		if rep.SimplifyError != "" {
			fmt.Fprintf(&b, "No usable answer: %s\n\n", rep.SimplifyError)
		}
		for _, c := range rep.Simplify.Changed {
			fmt.Fprintf(&b, "- **changed:** %s\n", c)
		}
		for _, l := range rep.Simplify.Left {
			fmt.Fprintf(&b, "- **left as is:** %s\n", l)
		}
		if rep.Simplify.Checks != "" {
			fmt.Fprintf(&b, "- **checks:** %s\n", rep.Simplify.Checks)
		}
	}
	if rep.Checked {
		b.WriteString("\n## Check agent\n")
		if rep.CheckError != "" {
			fmt.Fprintf(&b, "\nNo usable answer: %s\n", rep.CheckError)
		}
		for _, c := range rep.Claims {
			fmt.Fprintf(&b, "\n**%s %s %s**: %s\n\n- **evidence:** %s\n", sym[claimMark(c.Answer)], c.Step, words(c.Answer), c.Claim, c.Evidence)
			if c.Repair != "" {
				fmt.Fprintf(&b, "- **repair:** %s: %s\n", words(c.Repair), c.Inspect)
			}
		}
		for _, f := range rep.PlanFaults {
			fmt.Fprintf(&b, "\n**! plan fault**: %s\n", f.Fault)
		}
	}
	b.WriteString("\n## Cost\n\n| agent | input | cache write | cache read | output | cost |\n|---|--:|--:|--:|--:|--:|\n")
	for _, c := range append(append([]reportCost(nil), rep.Costs...), rep.Total) {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | $%.2f |\n", c.Kind, thousands(c.Input), thousands(c.CacheWrite), thousands(c.CacheRead), thousands(c.Output), c.USD)
	}
	b.WriteString("\nList price; a cache read costs a tenth of an input token.\n")
	if rep.Ended == "completed" {
		fmt.Fprintf(&b, "\n## Next\n\n```\ngit log %s\ngit diff %s..%s\n```\n", rep.Branch, short(rep.Base), rep.Branch)
	} else {
		fmt.Fprintf(&b, "\n## Next\n\n`keel run %s` continues from the progress file; the worktree %s is kept.\n", rep.Plan, rep.Worktree)
	}
	return b.String()
}

// --- keel run report ---

// reportWidth is the terminal's width, at most 120 columns; 100 when stdout is not a terminal.
func reportWidth() int {
	if !isTerminal(os.Stdout) {
		return 100
	}
	return min(120, termWidth(os.Stdout))
}

// runReportCmd prints the report of a plan's last run again.
func runReportCmd(args []string) error {
	path, err := planPathArg(args)
	if err != nil {
		return err
	}
	text, _, err := loadPlan(path)
	if err != nil {
		return err
	}
	lines := readProgress(planpkg.ProgressPath(path))
	var last *ProgressLine
	for i := len(lines) - 1; i >= 0 && last == nil; i-- {
		if lines[i].Kind == "runStarted" {
			last = &lines[i]
		}
	}
	if last == nil {
		return fmt.Errorf("%s has not been run yet", path)
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	rep := buildReport(lines, last.Run, name, stepTitles(text))
	if repo, err := gitIn(filepath.Dir(path), "rev-parse", "--show-toplevel"); err == nil {
		rep.Worktree = workDir(repo)
		rep.Allowances = allowancesIn(rep.Worktree, rep.Base)
	}
	fmt.Print(rep.terminal(reportWidth(), style{color: colorWanted(false)}))
	return nil
}

func stepTitles(text string) map[string]string {
	titles := map[string]string{}
	for _, s := range planpkg.ReadSteps(text) {
		titles[s.Number] = s.Title
	}
	return titles
}

// project is the user's project folder: the factory worktree <repo>-keel-runs/<name> sits next to it.
func (rep runReport) project() string {
	if rep.Worktree == "" {
		return "."
	}
	return tilde(filepath.Join(filepath.Dir(filepath.Dir(rep.Worktree)), filepath.Base(rep.Worktree)))
}
