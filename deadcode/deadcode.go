// Package deadcode is Keel's dead code capability: code that nothing uses is dead, and a change must
// not leave any behind. One analyser per language (lang.go); this file is Go's: the analysis of
// golang.org/x/tools/cmd/deadcode (reachability by rapid type analysis from every main and test),
// linked into host so the sandbox needs no extra program. Like the other capabilities it judges the
// change: only what is dead now and was not dead at HEAD counts. See design/capabilities.md.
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

// Func is code nothing uses: a function, or in other languages also a class, import, export, file
// or dependency.
type Func struct {
	Pkg  string // Go: the import path; other languages: the file
	Name string // Go: F, T.M or (*T).M; other languages: the finding, such as "unused import 'os'"
	File string // relative to the analysed folder
	Line int
	Go   bool // Name is a Go function, so the finding is that it is never called
}

// key identifies the code across versions: lines move, packages and names stay.
func (f Func) key() string { return f.Pkg + " " + f.Name }

func (f Func) String() string {
	if f.Go {
		return fmt.Sprintf("%s:%d: %s is never called", f.File, f.Line, f.Name)
	}
	return fmt.Sprintf("%s:%d: %s", f.File, f.Line, f.Name)
}

// ErrUnavailable wraps every error that means the check could not run here.
var ErrUnavailable = errors.New("dead code cannot be looked for here")

// errBuild is code that does not build or parse: an agent can fix that, so it is a finding, not
// unchecked.
var errBuild = errors.New("the code does not build")

// goAvailable says nil when the Go analysis can run here: it needs the go command to load packages.
func goAvailable() error {
	if _, err := exec.LookPath("go"); err != nil {
		return errors.New("the go command is not installed")
	}
	return nil
}

// analyzeGo returns the dead functions of the Go module in dir, tests included as callers.
func analyzeGo(dir string) ([]Func, error) {
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		return nil, fmt.Errorf("%w: no go.mod in %s, so there is no Go module to analyse", ErrUnavailable, dir)
	}
	if err := goAvailable(); err != nil {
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
		return nil, fmt.Errorf("%w: the Go code does not build, so dead code was not looked for:\n%s", errBuild, strings.Join(dedupe(problems), "\n"))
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
		dead = append(dead, Func{Pkg: path, Name: fn.RelString(fn.Pkg.Pkg), File: filepath.ToSlash(rel), Line: pos.Line, Go: true})
	}
	sort.Slice(dead, func(i, j int) bool {
		if dead[i].File != dead[j].File {
			return dead[i].File < dead[j].File
		}
		return dead[i].Line < dead[j].Line
	})
	return dead, nil
}

// New returns what l finds dead in dir now that was not dead at HEAD, or did not exist there.
// Without a commit, or when HEAD cannot be analysed, everything dead counts.
func New(dir string, l Lang) ([]Func, error) {
	now, err := l.Analyze(dir)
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
	// git does not hold installed packages; the copy uses the project's, so imports resolve the same.
	if nm := filepath.Join(dir, "node_modules"); exists(nm) {
		if err := os.Symlink(nm, filepath.Join(tmp, "node_modules")); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
	}
	before, err := l.Analyze(tmp)
	if err != nil {
		return now, nil // HEAD cannot be analysed: hold everything dead against the change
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

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
