// Package complexity is Keel's code health check: it measures the functions of a file with one
// adapter per language and holds the functions an agent changed to a fixed standard. A new function
// must be within the standard; a changed function that was within it must stay within it; a changed
// function that was already above it must not get worse. See design/quality-checks.md.
package complexity

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Metric is one measure of a function.
type Metric string

const (
	Cognitive  Metric = "cognitive"  // Sonar's cognitive complexity: branches, charged more when nested
	Cyclomatic Metric = "cyclomatic" // branches; measured only where no adapter knows cognitive complexity
	Lines      Metric = "lines"      // lines of code, without blank and comment-only lines
	Params     Metric = "params"     // parameters, without a method's receiver
	Nesting    Metric = "nesting"    // deepest nesting of control structures
)

// AllMetrics in the order findings are printed.
var AllMetrics = []Metric{Cognitive, Cyclomatic, Lines, Params, Nesting}

// Function is one function as an adapter measured it.
type Function struct {
	Name       string
	Start, End int            // lines, 1-based, inclusive
	Metrics    map[Metric]int // only the metrics its adapter knows
}

// Adapter measures the functions of files in some languages, with some tool.
type Adapter interface {
	Name() string
	Handles(ext string) bool // ext as filepath.Ext gives it: ".go"
	Provides() []Metric
	// Available says nil when the adapter can run here, or what is missing.
	Available() error
	// Measure measures one file. dir is the folder the file belongs in, which differs from path's
	// when an old version is measured from a copy. A file the adapter cannot parse is an error.
	Measure(path, dir string) ([]Function, error)
}

// Adapters is the registry, the preferred adapter for a metric first.
var Adapters = []Adapter{goAdapter{}, lizard{}}

// Limits is the standard: the highest allowed value of each metric. A metric not in it is not checked.
type Limits map[Metric]int

// DefaultLimits is the standard when a check names none.
var DefaultLimits = Limits{Cognitive: 15, Cyclomatic: 10, Lines: 100, Params: 6, Nesting: 3}

func (l Limits) String() string {
	var parts []string
	for _, m := range AllMetrics {
		if v, ok := l[m]; ok {
			parts = append(parts, fmt.Sprintf("%s %d", m, v))
		}
	}
	return strings.Join(parts, ", ")
}

// ErrUnavailable wraps every error that means the check could not run here (a tool is missing), as
// opposed to a finding about the file.
var ErrUnavailable = errors.New("complexity cannot be measured here")

// plan is which adapter measures which metric for one extension.
type plan map[Adapter][]Metric

// planFor picks, for each limited metric, the first adapter that handles the extension and provides
// it. Cyclomatic complexity is measured only where cognitive complexity is not limited or no adapter
// provides it. A metric
// no adapter provides for the extension is not checked; one whose adapter is not available is an
// ErrUnavailable.
func planFor(ext string, limits Limits) (plan, error) {
	owner := func(m Metric) Adapter {
		for _, a := range Adapters {
			if a.Handles(ext) && provides(a, m) {
				return a
			}
		}
		return nil
	}
	p := plan{}
	missing := map[Adapter][]string{}
	var order []Adapter
	for _, m := range AllMetrics {
		if _, ok := limits[m]; !ok {
			continue
		}
		if _, cog := limits[Cognitive]; m == Cyclomatic && cog && owner(Cognitive) != nil {
			continue
		}
		a := owner(m)
		if a == nil {
			continue
		}
		if a.Available() != nil {
			if missing[a] == nil {
				order = append(order, a)
			}
			missing[a] = append(missing[a], string(m))
			continue
		}
		p[a] = append(p[a], m)
	}
	if len(order) > 0 {
		var parts []string
		for _, a := range order {
			parts = append(parts, fmt.Sprintf("%s files need %s for %s: %v", ext, a.Name(), strings.Join(missing[a], ", "), a.Available()))
		}
		return nil, fmt.Errorf("%w: %s", ErrUnavailable, strings.Join(parts, "; "))
	}
	return p, nil
}

func provides(a Adapter, m Metric) bool {
	for _, x := range a.Provides() {
		if x == m {
			return true
		}
	}
	return false
}

func dedupe(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range s {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// Doctor reports, for each extension, what is missing to measure it with the limits; nil when all
// can be measured. Extensions no adapter handles need nothing.
func Doctor(exts []string, limits Limits) []string {
	var problems []string
	for _, ext := range dedupe(exts) {
		if _, err := planFor(ext, limits); err != nil {
			problems = append(problems, strings.TrimPrefix(err.Error(), ErrUnavailable.Error()+": "))
		}
	}
	return problems
}

// Measured is one function with the metrics measured for it, from all adapters of its file.
type measured struct {
	Function
	adapter string
}

// measure runs the plan's adapters on a file and keeps each adapter's own metrics only. Functions of
// different adapters are never merged: two tools may disagree on where a function starts.
func measure(p plan, path, dir string) ([]measured, error) {
	var out []measured
	for _, a := range Adapters { // registry order, so output is stable
		ms, ok := p[a]
		if !ok {
			continue
		}
		fns, err := a.Measure(path, dir)
		if err != nil {
			return nil, err
		}
		for _, f := range fns {
			keep := map[Metric]int{}
			for _, m := range ms {
				if v, ok := f.Metrics[m]; ok {
					keep[m] = v
				}
			}
			if len(keep) > 0 {
				f.Metrics = keep
				out = append(out, measured{f, a.Name()})
			}
		}
	}
	return out, nil
}

const notCompared = -2

// Finding is one function over the standard.
type Finding struct {
	File     string
	Line     int
	Function string
	Metric   Metric
	Value    int
	Limit    int
	Was      int  // the value before the change; -1 for a new function, -2 when not compared (--all)
	Allowed  bool // has a keel:allow-complexity comment with a reason
	Reason   string
}

func (f Finding) String() string {
	switch {
	case f.Was == notCompared:
		return fmt.Sprintf("%s:%d %s: %s %d > %d", f.File, f.Line, f.Function, f.Metric, f.Value, f.Limit)
	case f.Was < 0:
		return fmt.Sprintf("%s:%d %s: %s %d > %d (new function)", f.File, f.Line, f.Function, f.Metric, f.Value, f.Limit)
	case f.Was <= f.Limit:
		return fmt.Sprintf("%s:%d %s: %s %d > %d (was %d)", f.File, f.Line, f.Function, f.Metric, f.Value, f.Limit, f.Was)
	default:
		return fmt.Sprintf("%s:%d %s: %s %d, was %d: above the standard %d before, so it may not get worse", f.File, f.Line, f.Function, f.Metric, f.Value, f.Was, f.Limit)
	}
}

// Judge applies the rules to the functions of a file. now and old are the measured functions after
// and before the change (old is nil for a new file); changed reports whether a line range was
// touched; all ignores the change and the old version and reports every function over the standard.
func judge(file string, now, old []measured, changed func(start, end int) bool, limits Limits, all bool, src []string) []Finding {
	before := index(old)
	seen := map[string]int{}
	var out []Finding
	for _, f := range now {
		key := f.adapter + "\x00" + f.Name
		n := seen[key]
		seen[key]++
		if !all && !changed(f.Start, f.End) {
			continue
		}
		var prev *measured
		if !all {
			if list := before[key]; n < len(list) {
				prev = &list[n]
			}
		}
		reason, allowed := allowance(src, f.Start)
		for _, m := range AllMetrics {
			v, ok := f.Metrics[m]
			limit, limited := limits[m]
			if !ok || !limited || v <= limit {
				continue
			}
			was := -1
			if all {
				was = notCompared
			}
			if prev != nil {
				if pv, ok := prev.Metrics[m]; ok {
					was = pv
				}
			}
			if was > limit && v <= was {
				continue // above the standard before, and not worse
			}
			out = append(out, Finding{File: file, Line: f.Start, Function: f.Name, Metric: m, Value: v, Limit: limit, Was: was, Allowed: allowed, Reason: reason})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out
}

func index(fns []measured) map[string][]measured {
	m := map[string][]measured{}
	for _, f := range fns {
		key := f.adapter + "\x00" + f.Name
		m[key] = append(m[key], f)
	}
	return m
}

// Marker is the comment that exempts one function: keel:allow-complexity <reason>, on the line of
// the function or in the comment lines right above it. The run report lists every one.
const Marker = "keel:allow-complexity"

func allowance(src []string, start int) (string, bool) {
	for i := start - 1; i >= 0 && i < len(src) && i >= start-1-8; i-- {
		line := strings.TrimSpace(src[i])
		if i < start-1 && !isComment(line) {
			break
		}
		if j := strings.Index(line, Marker); j >= 0 {
			reason := strings.TrimSpace(strings.TrimLeft(line[j+len(Marker):], ":"))
			reason = strings.TrimSpace(strings.TrimSuffix(reason, "*/"))
			return reason, reason != ""
		}
	}
	return "", false
}

func isComment(line string) bool {
	for _, p := range []string{"//", "#", "/*", "*", "--", ";"} {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return false
}

// Ext is the extension used to pick adapters.
func Ext(path string) string { return strings.ToLower(filepath.Ext(path)) }
