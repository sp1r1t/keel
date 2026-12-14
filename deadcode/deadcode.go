// Package deadcode is Keel's dead code capability for Go: a function that no main and no test can
// reach is dead, and a change must not leave one behind. It is the analysis of
// golang.org/x/tools/cmd/deadcode (reachability by rapid type analysis from every main and test),
// linked into host so the sandbox needs no extra program. Like the other capabilities it judges the
// change: only functions that are dead now and were not dead at HEAD count. See
// design/capabilities.md.
package deadcode

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/callgraph/rta"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"

	"keel/headcopy"
)

// Func is a function nothing reaches.
type Func struct {
	Pkg  string // import path
	Name string // F, T.M or (*T).M
	File string // relative to the module folder
	Line int
}

func (f Func) key() string { return f.Pkg + " " + f.Name }

func (f Func) String() string {
	return fmt.Sprintf("%s:%d: %s is never called", f.File, f.Line, f.Name)
}

// ErrUnavailable wraps every error that means the check could not run here.
var ErrUnavailable = errors.New("dead code cannot be looked for here")

// errBuild is code that does not build: an agent can fix that, so it is a finding, not unchecked.
var errBuild = errors.New("the Go code does not build")

// Available says nil when the analysis can run here: it needs the go command to load packages.
func Available() error {
	if _, err := exec.LookPath("go"); err != nil {
		return errors.New("the go command is not installed")
	}
	return nil
}

// Analyze returns the dead functions of the Go module in dir, tests included as callers.
func Analyze(dir string) ([]Func, error) {
	if err := Available(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	cfg := &packages.Config{Dir: dir, Mode: packages.LoadAllSyntax | packages.NeedModule, Tests: true}
	initial, err := packages.Load(cfg, "./...")
	if err != nil {
		return nil, fmt.Errorf("%w: loading the packages: %v", ErrUnavailable, err)
	}
	var problems []string
	packages.Visit(initial, nil, func(p *packages.Package) {
		for _, e := range p.Errors {
			problems = append(problems, e.Error())
		}
	})
	if len(problems) > 0 {
		return nil, fmt.Errorf("%w, so dead code was not looked for:\n%s", errBuild, strings.Join(dedupe(problems), "\n"))
	}
	module := ""
	for _, p := range initial {
		if p.Module != nil && module == "" {
			module = p.Module.Path
		}
	}
	prog, pkgs := ssautil.AllPackages(initial, ssa.InstantiateGenerics)
	var roots []*ssa.Function
	for _, m := range ssautil.MainPackages(pkgs) {
		roots = append(roots, m.Func("init"), m.Func("main"))
	}
	var source []*ssa.Function
	generated := map[string]bool{}
	packages.Visit(initial, nil, func(p *packages.Package) {
		for _, file := range p.Syntax {
			if ast.IsGenerated(file) {
				generated[p.Fset.File(file.Pos()).Name()] = true
			}
			for _, decl := range file.Decls {
				if d, ok := decl.(*ast.FuncDecl); ok {
					source = append(source, prog.FuncValue(p.TypesInfo.Defs[d.Name].(*types.Func)))
				}
			}
		}
	})
	prog.Build()
	reached := map[token.Position]bool{}
	if len(roots) > 0 {
		for fn := range rta.Analyze(roots, false).Reachable {
			// Test variants of a package are distinct functions with the same position: one live
			// variant makes the declaration live.
			if fn.Pos().IsValid() || fn.Name() == "init" {
				reached[prog.Fset.Position(fn.Pos())] = true
			}
		}
	}
	var dead []Func
	for _, fn := range source {
		pos := prog.Fset.Position(fn.Pos())
		if reached[pos] || generated[pos.Filename] || fn.Pkg == nil {
			continue
		}
		reached[pos] = true // once per declaration
		path := fn.Pkg.Pkg.Path()
		if module != "" && path != module && !strings.HasPrefix(path, module+"/") {
			continue
		}
		rel, err := filepath.Rel(dir, pos.Filename)
		if err != nil {
			rel = pos.Filename
		}
		dead = append(dead, Func{Pkg: path, Name: fn.RelString(fn.Pkg.Pkg), File: filepath.ToSlash(rel), Line: pos.Line})
	}
	sort.Slice(dead, func(i, j int) bool {
		if dead[i].File != dead[j].File {
			return dead[i].File < dead[j].File
		}
		return dead[i].Line < dead[j].Line
	})
	return dead, nil
}

// New returns the functions of the module in dir that are dead now and were not dead at HEAD, or
// did not exist there. Without a commit, or when HEAD does not build, every dead function counts.
func New(dir string) ([]Func, error) {
	now, err := Analyze(dir)
	if err != nil || len(now) == 0 || !headcopy.HasHead(dir) {
		return now, err
	}
	tmp, err := os.MkdirTemp("", "keel-deadcode-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := headcopy.Export(dir, tmp); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	before, err := Analyze(tmp)
	if err != nil {
		return now, nil // HEAD cannot be measured: hold every dead function against the change
	}
	was := map[string]bool{}
	for _, f := range before {
		was[f.key()] = true
	}
	var fresh []Func
	for _, f := range now {
		if !was[f.key()] {
			fresh = append(fresh, f)
		}
	}
	return fresh, nil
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
