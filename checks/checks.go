// Package checks runs a project's quality checks on a file an agent just edited and turns the
// findings into a hook answer for the agent. It uses only the standard library, because the
// sandbox's host client links it. See design/quality-checks.md.
package checks

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Check is one command that runs on an edited file.
type Check struct {
	ID           string   `json:"id"`
	Files        []string `json:"files"`
	Exclude      []string `json:"exclude,omitempty"`
	Run          []string `json:"run"`
	Fix          []string `json:"fix,omitempty"`
	FailOnOutput bool     `json:"fail_on_output,omitempty"` // fail when the command prints anything, whatever its exit status
	Format       bool     `json:"format,omitempty"`         // a formatter: runs before the other checks; every code file needs one
	Timeout      int      `json:"timeout,omitempty"`        // seconds; 0 means DefaultTimeout
	// When is "edit" (the default: after each edit, and again at the gate) or "gate": only at the
	// gate, once, on all the files of the group it applies to, which {files} stands for. A check
	// of the whole change, such as dead code, belongs there: in the middle of a step a function
	// may not have its caller yet.
	When string `json:"when,omitempty"`
}

// AtGate says whether the check runs only at the gate.
func (c Check) AtGate() bool { return c.When == "gate" }

// File is a checks file: the project's .keel/checks.json or the user's.
type File struct {
	Path   string  `json:"-"`
	Checks []Check `json:"checks"`
}

const (
	// ProjectFile is where a project's checks live, relative to the project folder.
	ProjectFile    = ".keel/checks.json"
	DefaultTimeout = 20
	maxTimeout     = 300
	maxLines       = 40
	maxBytes       = 2048
	captureBytes   = 64 << 10
	// RepeatLimit is how many identical failures in a row end the retrying.
	RepeatLimit = 3
	// ExitUnchecked is the exit code by which a check command says it could not run, for example
	// because a tool it needs is missing. Such a check is unchecked, never passed.
	ExitUnchecked = 125
)

// Parse reads and validates a checks file.
func Parse(p string, b []byte) (*File, error) {
	f := &File{Path: p}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(f); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	seen := map[string]bool{}
	for i, c := range f.Checks {
		switch {
		case strings.TrimSpace(c.ID) == "":
			return nil, fmt.Errorf("%s: check %d has no id", p, i+1)
		case seen[c.ID]:
			return nil, fmt.Errorf("%s: two checks have the id %q", p, c.ID)
		case len(c.Files) == 0:
			return nil, fmt.Errorf("%s: check %q has no files patterns", p, c.ID)
		case len(c.Run) == 0 || strings.TrimSpace(c.Run[0]) == "":
			return nil, fmt.Errorf("%s: check %q has no run command", p, c.ID)
		case c.Timeout < 0 || c.Timeout > maxTimeout:
			return nil, fmt.Errorf("%s: check %q: timeout must be 1 to %d seconds", p, c.ID, maxTimeout)
		case c.When != "" && c.When != "edit" && c.When != "gate":
			return nil, fmt.Errorf("%s: check %q: when must be \"edit\" or \"gate\", not %q", p, c.ID, c.When)
		case c.AtGate() && c.Format:
			return nil, fmt.Errorf("%s: check %q: a formatter runs after each edit, not only at the gate", p, c.ID)
		}
		seen[c.ID] = true
	}
	return f, nil
}

// Ordered lists the checks of the sets with the formatters first, so the other checks see the file
// as it will be committed; otherwise in file order.
func Ordered(sets []*File) []Check {
	var format, rest []Check
	for _, set := range sets {
		if set == nil {
			continue
		}
		for _, c := range set.Checks {
			if c.Format {
				format = append(format, c)
			} else {
				rest = append(rest, c)
			}
		}
	}
	return append(format, rest...)
}

// Load reads a checks file. A missing file is no checks and no error.
func Load(p string) (*File, error) {
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(p, b)
}

// Save writes a checks file, atomically.
func (f *File) Save() error {
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.Path), ".checks-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f.Path)
}

// FindProject looks for the project's checks file from dir upward. It returns the file (nil when
// there is none) and the project folder, the one that holds .keel.
func FindProject(dir string) (*File, string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, "", err
	}
	for {
		p := filepath.Join(dir, ProjectFile)
		if _, err := os.Stat(p); err == nil {
			f, err := Load(p)
			return f, dir, err
		}
		up := filepath.Dir(dir)
		if up == dir {
			return nil, "", nil
		}
		dir = up
	}
}

// Match reports whether the slash-separated relative path matches a glob. A pattern without a
// slash matches the file name anywhere ("*.go"); with one it matches the whole path, and ** stands
// for any number of folders ("src/**/*.js").
func Match(pattern, rel string) bool {
	rel = filepath.ToSlash(rel)
	if !strings.Contains(pattern, "/") {
		ok, _ := path.Match(pattern, path.Base(rel))
		return ok
	}
	return matchSegs(strings.Split(pattern, "/"), strings.Split(rel, "/"))
}

func matchSegs(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for len(pat) > 1 && pat[1] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(name); i++ {
				if matchSegs(pat[1:], name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, _ := path.Match(pat[0], name[0]); !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

// Applies reports whether the check is for the file.
func (c Check) Applies(rel string) bool {
	for _, x := range c.Exclude {
		if Match(x, rel) {
			return false
		}
	}
	for _, p := range c.Files {
		if Match(p, rel) {
			return true
		}
	}
	return false
}

// Outcome is what running one check on one file gave.
type Outcome struct {
	Check     Check
	Command   []string
	Output    string
	Failed    bool
	Unchecked string // why the check did not run to a verdict: never a pass, and not the agent's to fix
}

// Internal, when set, runs some check commands inside this program instead of as a process (Keel's
// own, such as host complexity). ok is false for a command it does not know.
var Internal func(dir string, argv []string) (out string, code int, ok bool)

// subst puts the files into a command: an argument "{files}" becomes all of them, and "{file}" in
// an argument the first.
func subst(argv []string, files []string) []string {
	first := ""
	if len(files) > 0 {
		first = files[0]
	}
	var out []string
	for _, a := range argv {
		if a == "{files}" {
			out = append(out, files...)
			continue
		}
		out = append(out, strings.ReplaceAll(a, "{file}", first))
	}
	return out
}

// execute runs argv without a shell in dir, stopping its whole process group at the timeout.
func execute(dir string, argv []string, timeout time.Duration) (out string, exit int, started bool, timedOut bool) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var buf limitedBuffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Start(); err != nil {
		return err.Error(), -1, false, false
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			code = -1
		}
		return buf.String(), code, true, false
	case <-time.After(timeout):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return buf.String(), -1, true, true
	}
}

type limitedBuffer struct{ b bytes.Buffer }

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := captureBytes - l.b.Len(); room > 0 {
		if len(p) > room {
			l.b.Write(p[:room])
		} else {
			l.b.Write(p)
		}
	}
	return len(p), nil
}
func (l *limitedBuffer) String() string { return l.b.String() }

// run runs a command in this program when Internal knows it, else as a process.
func run(dir string, argv []string, timeout time.Duration) (out string, exit int, started bool, timedOut bool) {
	if Internal == nil {
		return execute(dir, argv, timeout)
	}
	type result struct {
		out  string
		code int
		ok   bool
	}
	done := make(chan result, 1)
	go func() {
		o, c, ok := Internal(dir, argv)
		done <- result{o, c, ok}
	}()
	select {
	case r := <-done:
		if !r.ok {
			return execute(dir, argv, timeout)
		}
		return r.out, r.code, true, false
	case <-time.After(timeout):
		return "", -1, true, true
	}
}

// RunCheck runs one check on a file (rel is relative to root): its fix step first, then the check.
func RunCheck(root, rel string, c Check) Outcome {
	return RunCheckFiles(root, []string{rel}, c)
}

// RunCheckFiles runs one check once on several files, as the gate runs a check with "when": "gate".
func RunCheckFiles(root string, rels []string, c Check) Outcome {
	o := Outcome{Check: c}
	timeout := time.Duration(c.Timeout) * time.Second
	if c.Timeout == 0 {
		timeout = DefaultTimeout * time.Second
	}
	if len(c.Fix) > 0 {
		execute(root, subst(c.Fix, rels), timeout)
	}
	o.Command = subst(c.Run, rels)
	out, code, started, timedOut := run(root, o.Command, timeout)
	switch {
	case !started:
		o.Unchecked = "could not start: " + out
	case timedOut:
		o.Unchecked = fmt.Sprintf("timed out after %s", timeout)
	case code == ExitUnchecked:
		o.Unchecked = "could not run: " + strings.TrimSpace(Trim(out))
	default:
		o.Output = out
		if c.FailOnOutput { // the verdict is the output alone: grep and rg exit 1 when they find nothing
			o.Failed = strings.TrimSpace(out) != ""
		} else {
			o.Failed = code != 0
		}
	}
	return o
}

// Trim cuts output to the first lines and bytes that fit the agent's attention.
func Trim(s string) string {
	s = strings.TrimRight(s, "\n ")
	lines := strings.Split(s, "\n")
	cut := 0
	if len(lines) > maxLines {
		cut = len(lines) - maxLines
		lines = lines[:maxLines]
	}
	s = strings.Join(lines, "\n")
	if len(s) > maxBytes {
		s = s[:maxBytes]
		if i := strings.LastIndex(s, "\n"); i > 0 {
			s = s[:i]
		}
		cut = max(cut, 1)
		return s + "\n... (output cut)"
	}
	if cut > 0 {
		return fmt.Sprintf("%s\n... (%d more lines)", s, cut)
	}
	return s
}

// Payload is the part of a PostToolUse hook event the runner reads.
type Payload struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
	ToolName  string `json:"tool_name"`
	ToolInput struct {
		FilePath string `json:"file_path"`
	} `json:"tool_input"`
}

// Options say where the runner finds the user's checks and keeps its repeat counter.
type Options struct {
	SharedFile string // the user's checks, mirrored into the sandbox; "" for none
	StateDir   string // where repeat counters are kept; "" turns them off
	// Quiet is for an agent of a run: a check that could not run is not mentioned, because the agent
	// cannot fix it and the gate runs every check again. Without Quiet the agent is told once per
	// session, to tell the user.
	Quiet bool
}

// Decide runs the checks that apply to the edited file and returns the hook answer: a block
// decision with the findings, a note when a check could not run, or "" when everything passes. A
// check that could not run never blocks, and never counts as passed either (see Options.Quiet).
func Decide(data []byte, opt Options) (string, error) {
	var p Payload
	if err := json.Unmarshal(data, &p); err != nil {
		return "", err
	}
	switch p.ToolName {
	case "Edit", "MultiEdit", "Write":
	default:
		return "", nil
	}
	if p.ToolInput.FilePath == "" {
		return "", nil
	}
	cwd := p.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	project, root, err := FindProject(cwd)
	if err != nil {
		return "", err
	}
	var shared *File
	if opt.SharedFile != "" {
		if shared, err = Load(opt.SharedFile); err != nil {
			return "", err
		}
	}
	if root == "" {
		root = cwd
	}
	file := p.ToolInput.FilePath
	if !filepath.IsAbs(file) {
		file = filepath.Join(cwd, file)
	}
	rel, err := filepath.Rel(root, file)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.Contains(filepath.ToSlash(rel), "node_modules/") {
		return "", nil
	}
	var sets []*File
	for _, f := range []*File{project, shared} {
		if f != nil {
			sets = append(sets, f)
		}
	}
	state := newState(opt.StateDir, p.SessionID)
	var report, unchecked []string
	stuck := false
	for _, c := range Ordered(sets) {
		if !c.Applies(rel) || c.AtGate() {
			continue
		}
		o := RunCheck(root, rel, c)
		key := rel + "\x00" + c.ID
		if o.Unchecked != "" {
			if told := "unchecked\x00" + c.ID; !opt.Quiet && state.M[told].Count == 0 {
				state.M[told] = entry{Count: 1}
				unchecked = append(unchecked, fmt.Sprintf("Check %q could not run on %s (%s).", c.ID, rel, o.Unchecked))
			}
			continue
		}
		if !o.Failed {
			state.clear(key)
			continue
		}
		n := state.record(key, o.Output)
		if n >= RepeatLimit {
			stuck = true
			report = append(report, fmt.Sprintf("Check %q has failed on %s with the same output %d times in a row.", c.ID, rel, n))
			continue
		}
		report = append(report, fmt.Sprintf("Check %q failed on %s. Command: %s\n\n%s", c.ID, rel, strings.Join(o.Command, " "), Trim(o.Output)))
	}
	state.save()
	note := ""
	if len(unchecked) > 0 {
		note = strings.Join(unchecked, "\n") + "\nThis is not yours to fix and does not mean the file passed. Tell the user, once, so they can fix the check; then go on."
	}
	if len(report) == 0 {
		if note == "" {
			return "", nil
		}
		out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PostToolUse", "additionalContext": note}})
		return string(out) + "\n", nil
	}
	reason := strings.Join(report, "\n\n---\n\n")
	if note != "" {
		reason += "\n\n" + note
	}
	if stuck {
		reason += "\n\nStop retrying. Tell the user what is stuck and what you tried, and ask how to go on."
	} else {
		reason += "\n\nFix this before you continue."
	}
	out, _ := json.Marshal(map[string]any{"decision": "block", "reason": reason})
	return string(out) + "\n", nil
}

// state counts identical failures in a row, per session, in a file the sandbox can write.
type state struct {
	path string
	M    map[string]entry `json:"m"`
}

type entry struct {
	Hash  string `json:"hash"`
	Count int    `json:"count"`
}

func newState(dir, session string) *state {
	s := &state{M: map[string]entry{}}
	if dir == "" || session == "" {
		return s
	}
	s.path = filepath.Join(dir, strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 {
			return '_'
		}
		return r
	}, session)+".json")
	if b, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(b, s)
		if s.M == nil {
			s.M = map[string]entry{}
		}
	}
	return s
}

func (s *state) record(key, output string) int {
	h := fmt.Sprintf("%x", sha256.Sum256([]byte(output)))
	e := s.M[key]
	if e.Hash == h {
		e.Count++
	} else {
		e = entry{Hash: h, Count: 1}
	}
	s.M[key] = e
	return e.Count
}

func (s *state) clear(key string) { delete(s.M, key) }

func (s *state) save() {
	if s.path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return
	}
	b, _ := json.Marshal(s)
	_ = os.WriteFile(s.path, b, 0o644)
}
