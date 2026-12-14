// Package plan reads an implementation plan and finds the faults that would make a run fail.
//
// A plan is a markdown file with an "## Implementation Plan" section of steps, and a sidecar
// <name>.plan.json that says in which order groups of steps run and what each step waits for. The
// format and the faults follow the Software Factory Workshop's workflow tooling (MIT), so its plans
// stay usable. The package uses only the standard library.
package plan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Step is one step of the Implementation Plan section.
type Step struct {
	Number string // "1.2": text, so 1.10 stays apart from 1.1
	Title  string
	Body   string
	From   int // 1-based line of the heading
	To     int // line after the last body line
}

// Group is a set of steps after which the tree should be green: a gate runs at its end.
type Group struct {
	Name  string   `json:"name"`
	Steps []string `json:"steps"`
}

// Sidecar is the content of <plan>.plan.json.
type Sidecar struct {
	Groups       []Group             `json:"groups"`
	Dependencies map[string][]string `json:"dependencies"`
	// Branch is the keel/ branch the plan runs on, without "keel/"; empty means the plan's name.
	// Several plans may name one branch: they run one after another on it.
	Branch string `json:"branch,omitempty"`
}

// Fault is one structural problem of a plan. Step is empty for a fault of the whole plan.
type Fault struct {
	Step  string
	Fault string
}

// SidecarPath is the sidecar of a plan file: .md replaced by .plan.json.
func SidecarPath(planPath string) string {
	return strings.TrimSuffix(planPath, filepath.Ext(planPath)) + ".plan.json"
}

// ProgressPath is the progress file of a plan file.
func ProgressPath(planPath string) string {
	return strings.TrimSuffix(planPath, filepath.Ext(planPath)) + ".progress.jsonl"
}

// Resolve turns the argument of a command into a plan path: a path as given, or a bare name for
// plans/<name>.md.
func Resolve(arg string) string {
	if strings.ContainsAny(arg, "/.") {
		return arg
	}
	return filepath.Join("plans", arg+".md")
}

// Load reads a plan file and its sidecar. A missing sidecar is an error that names the path.
func Load(path string) (string, *Sidecar, error) {
	text, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	sp := SidecarPath(path)
	data, err := os.ReadFile(sp)
	if err != nil {
		return "", nil, fmt.Errorf("%s: the sidecar is missing; the plan needs %s (groups and dependencies)", path, sp)
	}
	sc, err := ParseSidecar(sp, data)
	if err != nil {
		return "", nil, err
	}
	return string(text), sc, nil
}

// FaultLines formats faults as one line each: "<path>: step <n>: <fault>", or without the step.
func FaultLines(path string, faults []Fault) []string {
	var out []string
	for _, f := range faults {
		if f.Step == "" {
			out = append(out, path+": "+f.Fault)
		} else {
			out = append(out, path+": step "+f.Step+": "+f.Fault)
		}
	}
	return out
}

// StageLines describes the run of a plan: its groups, their stages and the gates.
func StageLines(text string, sc *Sidecar) ([]string, error) {
	titles := map[string]string{}
	for _, s := range ReadSteps(text) {
		titles[s.Number] = s.Title
	}
	var out []string
	for _, g := range sc.Groups {
		out = append(out, "group "+g.Name)
		stages, err := DeriveStages(g, sc.Dependencies)
		if err != nil {
			return nil, err
		}
		for i, st := range stages {
			var parts []string
			for _, s := range st {
				parts = append(parts, s+" "+titles[s])
			}
			out = append(out, fmt.Sprintf("  stage %d (parallel): %s", i+1, strings.Join(parts, "; ")))
		}
		out = append(out, "  gate")
	}
	return append(out, "final gate, then check"), nil
}

var (
	planSection    = regexp.MustCompile(`^##\s+Implementation Plan\s*$`)
	sectionHeading = regexp.MustCompile(`^##\s`)
	anyHeading     = regexp.MustCompile(`^#{1,6}\s`)
	separator      = regexp.MustCompile(`^-{3,}\s*$`)
	fence          = regexp.MustCompile("^\\s*```")
	stepHeading    = regexp.MustCompile(`^#{1,6}\s+Step\s+(\d[\w.]*)\s*:\s*(.+?)\s*$`)
)

// ReadSteps returns every step of the Implementation Plan section, in file order. A step runs from
// its heading to the next heading, thematic break or the end of the section; headings inside fenced
// code are text of the step.
func ReadSteps(text string) []Step {
	lines := strings.Split(text, "\n")
	code := make([]bool, len(lines))
	open := false
	for i, l := range lines {
		if fence.MatchString(l) {
			open = !open
			code[i] = true
		} else {
			code[i] = open
		}
	}
	start := -1
	for i, l := range lines {
		if !code[i] && planSection.MatchString(l) {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if !code[i] && sectionHeading.MatchString(lines[i]) {
			end = i
			break
		}
	}
	var steps []Step
	for i := start + 1; i < end; i++ {
		if code[i] {
			continue
		}
		m := stepHeading.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		to := end
		for j := i + 1; j < end; j++ {
			if !code[j] && (anyHeading.MatchString(lines[j]) || separator.MatchString(lines[j])) {
				to = j
				break
			}
		}
		steps = append(steps, Step{Number: m[1], Title: m[2], Body: trimBlank(lines[i+1 : to]), From: i + 1, To: to})
	}
	return steps
}

func trimBlank(lines []string) string {
	first, last := -1, -1
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return ""
	}
	return strings.Join(lines[first:last+1], "\n")
}

var (
	fileHeadings = []string{"Files to create", "Files to modify", "Files to delete"}
	listItem     = regexp.MustCompile(`^\d+\.\s+(.*)$`)
	continuation = regexp.MustCompile(`^\s+\S`)
	noneWord     = regexp.MustCompile("(?i)^[\\s:`]*none[\\s`.]*$")
	quoted       = regexp.MustCompile("`([^`]+)`")
)

func quotedTokens(s string) []string {
	var out []string
	for _, m := range quoted.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

// StepFiles returns the file boundary of a step: the union of its three file lists. When a heading
// is missing, files is nil and absent names the missing headings.
func StepFiles(body string) (files []string, absent []string) {
	lines := strings.Split(body, "\n")
	seen := map[string]bool{}
	for _, name := range fileHeadings {
		marked := "**" + name + "**"
		h := -1
		for i, l := range lines {
			if strings.HasPrefix(l, marked) {
				h = i
				break
			}
		}
		if h < 0 {
			absent = append(absent, name)
			continue
		}
		beside := lines[h][len(marked):]
		var paths []string
		switch {
		case noneWord.MatchString(beside):
		case len(quotedTokens(beside)) > 0:
			paths = quotedTokens(beside)
		default:
			for i := h + 1; i < len(lines); i++ {
				l := lines[i]
				item := listItem.FindStringSubmatch(l)
				if strings.TrimSpace(l) != "" && !continuation.MatchString(l) && item == nil {
					break
				}
				if item != nil {
					if q := quotedTokens(item[1]); len(q) > 0 {
						paths = append(paths, q[0])
					}
				}
			}
		}
		for _, p := range paths {
			if !seen[p] {
				seen[p] = true
				files = append(files, p)
			}
		}
	}
	if len(absent) > 0 {
		return nil, absent
	}
	if files == nil {
		files = []string{}
	}
	return files, nil
}

// ParseSidecar reads the sidecar text. Only "groups", "dependencies" and "branch" are allowed.
func ParseSidecar(path string, data []byte) (*Sidecar, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var sc Sidecar
	if err := dec.Decode(&sc); err != nil {
		return nil, fmt.Errorf("%s: %v (the file holds one JSON object with only \"groups\", \"dependencies\" and \"branch\")", path, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%s: more than one JSON value", path)
	}
	if sc.Dependencies == nil {
		sc.Dependencies = map[string][]string{}
	}
	return &sc, nil
}

// DeriveStages returns the stages of one group in run order. The steps of a stage may run at the
// same time. A dependency outside the group is already satisfied. An error names a cycle.
func DeriveStages(g Group, deps map[string][]string) ([][]string, error) {
	in := map[string]bool{}
	for _, s := range g.Steps {
		in[s] = true
	}
	placed := map[string]bool{}
	waiting := append([]string(nil), g.Steps...)
	var stages [][]string
	for len(waiting) > 0 {
		var stage, rest []string
		for _, s := range waiting {
			ok := true
			for _, p := range deps[s] {
				if in[p] && !placed[p] {
					ok = false
				}
			}
			if ok {
				stage = append(stage, s)
			} else {
				rest = append(rest, s)
			}
		}
		if len(stage) == 0 {
			return nil, fmt.Errorf("group %q has a dependency cycle among the steps %s", g.Name, strings.Join(waiting, ", "))
		}
		for _, s := range stage {
			placed[s] = true
		}
		stages = append(stages, stage)
		waiting = rest
	}
	return stages, nil
}

var (
	totalLine   = regexp.MustCompile(`^\*\*Total\b`)
	statedCount = regexp.MustCompile(`(\d+)\s+steps\b`)
	makeCommand = regexp.MustCompile("`(make\\s+[^`\\n]+)`")
	lineRef     = regexp.MustCompile(`([\w.\-/]+\.[a-z]+):(\d+)`)
	stepNumber  = regexp.MustCompile(`^\d+(?:\.\d+)*$`)
)

const numberShape = "a step number holds digits and dots alone"

// Validate returns every structural fault of a plan, in the order the checks run.
func Validate(text string, sc *Sidecar) []Fault {
	steps := ReadSteps(text)
	c := &checker{text: text, steps: steps, sc: sc}
	c.index()
	var f []Fault
	f = append(f, c.sharedSteps()...)
	f = append(f, c.unknownSteps()...)
	f = append(f, c.laterGroups()...)
	f = append(f, c.cycles()...)
	f = append(f, c.groupNumbers()...)
	f = append(f, c.dependencyNumbers()...)
	f = append(f, c.statedSteps()...)
	f = append(f, c.statedCount()...)
	f = append(f, c.makeCommands()...)
	f = append(f, c.stageFiles()...)
	f = append(f, c.boundaries()...)
	f = append(f, c.driftedLines()...)
	f = append(f, c.proseNumbers()...)
	return f
}

type checker struct {
	text      string
	steps     []Step
	sc        *Sidecar
	holders   map[string][]string // step -> names of groups holding it
	holdOrder []string            // steps in first-seen order
	order     map[string]int      // step -> index of the first group holding it
	depKeys   []string
}

func (c *checker) index() {
	c.holders = map[string][]string{}
	c.order = map[string]int{}
	for gi, g := range c.sc.Groups {
		for _, s := range g.Steps {
			if _, ok := c.holders[s]; !ok {
				c.holdOrder = append(c.holdOrder, s)
				c.order[s] = gi
			}
			c.holders[s] = append(c.holders[s], g.Name)
		}
	}
	for k := range c.sc.Dependencies {
		c.depKeys = append(c.depKeys, k)
	}
	sort.Slice(c.depKeys, func(i, j int) bool { return stepLess(c.depKeys[i], c.depKeys[j]) })
}

// stepLess orders 1.2 before 1.10.
func stepLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		if ea == nil && eb == nil && na != nb {
			return na < nb
		}
		if (ea != nil || eb != nil) && pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return len(pa) < len(pb)
}

func quotedList(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = strconv.Quote(n)
	}
	if len(q) > 1 {
		return strings.Join(q[:len(q)-1], ", ") + " and " + q[len(q)-1]
	}
	return strings.Join(q, "")
}

func (c *checker) sharedSteps() []Fault {
	var f []Fault
	for _, s := range c.holdOrder {
		if names := c.holders[s]; len(names) > 1 {
			f = append(f, Fault{s, fmt.Sprintf("the groups %s hold this step, and one group holds a step", quotedList(names))})
		}
	}
	return f
}

func (c *checker) unknownSteps() []Fault {
	var f []Fault
	for _, s := range c.depKeys {
		if _, ok := c.order[s]; !ok {
			f = append(f, Fault{s, "this step states a dependency, and no group holds it"})
		}
		for _, one := range c.sc.Dependencies[s] {
			if _, ok := c.order[one]; !ok {
				f = append(f, Fault{s, fmt.Sprintf("this step waits for the step %s, and no group holds that step", one)})
			}
		}
	}
	return f
}

func (c *checker) laterGroups() []Fault {
	var f []Fault
	for _, s := range c.depKeys {
		so, ok := c.order[s]
		if !ok {
			continue
		}
		for _, one := range c.sc.Dependencies[s] {
			if oo, ok := c.order[one]; ok && oo > so {
				f = append(f, Fault{s, fmt.Sprintf("this step waits for the step %s of the later group %q", one, c.sc.Groups[oo].Name)})
			}
		}
	}
	return f
}

func (c *checker) cycles() []Fault {
	var f []Fault
	settled := map[string]bool{}
	var walk func(step string, path []string)
	walk = func(step string, path []string) {
		for i, p := range path {
			if p == step {
				cycle := append(append([]string(nil), path[i:]...), step)
				for _, one := range cycle {
					if settled[one] {
						return
					}
				}
				f = append(f, Fault{cycle[0], "the dependencies make a cycle: " + strings.Join(cycle, " waits for ")})
				for _, one := range cycle {
					settled[one] = true
				}
				return
			}
		}
		if settled[step] {
			return
		}
		for _, next := range c.sc.Dependencies[step] {
			walk(next, append(append([]string(nil), path...), step))
		}
	}
	for _, s := range c.depKeys {
		walk(s, nil)
	}
	return f
}

func malformed(steps []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range steps {
		if !seen[s] && !stepNumber.MatchString(s) {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func (c *checker) groupNumbers() []Fault {
	var f []Fault
	for _, g := range c.sc.Groups {
		for _, s := range malformed(g.Steps) {
			f = append(f, Fault{s, fmt.Sprintf("the group %q holds this step number, and %s", g.Name, numberShape)})
		}
	}
	return f
}

func (c *checker) dependencyNumbers() []Fault {
	var all []string
	for _, s := range c.depKeys {
		all = append(all, s)
		all = append(all, c.sc.Dependencies[s]...)
	}
	var f []Fault
	for _, s := range malformed(all) {
		f = append(f, Fault{s, "the dependencies name this step number, and " + numberShape})
	}
	return f
}

func (c *checker) statedSteps() []Fault {
	stated := map[string]bool{}
	for _, s := range c.steps {
		stated[s.Number] = true
	}
	var f []Fault
	for _, s := range c.steps {
		if _, ok := c.order[s.Number]; !ok {
			f = append(f, Fault{s.Number, "the prose states this step, and no group of the sidecar holds it"})
		}
	}
	for _, s := range c.holdOrder {
		if !stated[s] {
			f = append(f, Fault{s, "a group of the sidecar holds this step, and the prose states no step heading for it"})
		}
	}
	return f
}

func (c *checker) statedCount() []Fault {
	var f []Fault
	for _, l := range strings.Split(c.text, "\n") {
		if !totalLine.MatchString(l) {
			continue
		}
		if m := statedCount.FindStringSubmatch(l); m != nil {
			if n, _ := strconv.Atoi(m[1]); n != len(c.steps) {
				f = append(f, Fault{"", fmt.Sprintf("the plan states %s steps, and the count of the step headings is %d", m[1], len(c.steps))})
			}
		}
	}
	return f
}

func (c *checker) makeCommands() []Fault {
	var f []Fault
	for _, s := range c.steps {
		seen := map[string]bool{}
		for _, m := range makeCommand.FindAllStringSubmatch(s.Body, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				f = append(f, Fault{s.Number, fmt.Sprintf("this step names the command %q, and a step of a plan runs no build tool", m[1])})
			}
		}
	}
	return f
}

func (c *checker) filesOf() map[string][]string {
	out := map[string][]string{}
	for _, s := range c.steps {
		files, _ := StepFiles(s.Body)
		out[s.Number] = files
	}
	return out
}

func (c *checker) stages() [][][]string {
	out := make([][][]string, len(c.sc.Groups))
	for i, g := range c.sc.Groups {
		out[i], _ = DeriveStages(g, c.sc.Dependencies)
	}
	return out
}

func (c *checker) stageFiles() []Fault {
	filesOf := c.filesOf()
	var f []Fault
	for gi, g := range c.sc.Groups {
		for _, stage := range c.stages()[gi] {
			writers := map[string][]string{}
			var fileOrder []string
			for _, s := range stage {
				for _, file := range filesOf[s] {
					if _, ok := writers[file]; !ok {
						fileOrder = append(fileOrder, file)
					}
					writers[file] = append(writers[file], s)
				}
			}
			for _, file := range fileOrder {
				if w := writers[file]; len(w) > 1 {
					f = append(f, Fault{w[0], fmt.Sprintf("the steps %s of one stage of the group %q write the file %q", quotedList(w), g.Name, file)})
				}
			}
		}
	}
	return f
}

func (c *checker) boundaries() []Fault {
	var f []Fault
	for _, s := range c.steps {
		files, absent := StepFiles(s.Body)
		if absent != nil {
			f = append(f, Fault{s.Number, "this step states no " + quotedList(absent) + " heading"})
		} else if len(files) == 0 {
			f = append(f, Fault{s.Number, "this step names no file in its three file lists"})
		}
	}
	return f
}

type position struct{ group, stage int }

func (c *checker) driftedLines() []Fault {
	filesOf := c.filesOf()
	pos := map[string]position{}
	for gi, stages := range c.stages() {
		for si, stage := range stages {
			for _, s := range stage {
				pos[s] = position{gi, si}
			}
		}
	}
	before := func(w, r position) bool {
		return w.group < r.group || (w.group == r.group && w.stage < r.stage)
	}
	var f []Fault
	for _, s := range c.steps {
		named := map[string]string{}
		var bases []string
		for _, m := range lineRef.FindAllStringSubmatch(s.Body, -1) {
			b := filepath.Base(m[1])
			if _, ok := named[b]; !ok {
				named[b] = m[0]
				bases = append(bases, b)
			}
		}
		for _, b := range bases {
			rp, rok := pos[s.Number]
			for _, w := range c.steps {
				if w.Number == s.Number || !rok {
					continue
				}
				wp, wok := pos[w.Number]
				if !wok || !before(wp, rp) {
					continue
				}
				hit := false
				for _, file := range filesOf[w.Number] {
					if filepath.Base(file) == b {
						hit = true
					}
				}
				if hit {
					f = append(f, Fault{s.Number, fmt.Sprintf("this step names the line %q, and the earlier step %s writes that file, so the line drifts before this step reads it", named[b], w.Number)})
					break
				}
			}
		}
	}
	return f
}

func (c *checker) proseNumbers() []Fault {
	var nums []string
	for _, s := range c.steps {
		nums = append(nums, s.Number)
	}
	var f []Fault
	for _, s := range malformed(nums) {
		f = append(f, Fault{s, "the prose states this step number, and " + numberShape})
	}
	return f
}
