package complexity

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"

	"github.com/uudashr/gocognit"
)

// goAdapter measures Go in this process: cognitive complexity with gocognit, the rest from the
// syntax tree. It needs no tool. gocognit counts a closure into the function that holds it, with a
// charge for nesting: right for a callback full of logic, too high for a table of small closures.
type goAdapter struct{}

func (goAdapter) Name() string            { return "go" }
func (goAdapter) Handles(ext string) bool { return ext == ".go" }
func (goAdapter) Provides() []Metric      { return []Metric{Cognitive, Lines, Params, Nesting} }
func (goAdapter) Available() error        { return nil }

func (goAdapter) Measure(path, _ string) ([]Function, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(src), "\n")
	var out []Function
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		start, end := fset.Position(fn.Pos()).Line, fset.Position(fn.End()).Line
		out = append(out, Function{
			Name: goName(fn), Start: start, End: end,
			Metrics: map[Metric]int{
				Cognitive: gocognit.Complexity(fn),
				Lines:     codeLines(lines, start, end),
				Params:    goParams(fn.Type),
				Nesting:   goNesting(fn.Body),
			},
		})
	}
	return out, nil
}

// goName is Name or Recv.Name, without pointer and type parameters.
func goName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	t := fn.Recv.List[0].Type
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
			continue
		case *ast.IndexExpr:
			t = x.X
			continue
		case *ast.IndexListExpr:
			t = x.X
			continue
		case *ast.Ident:
			return x.Name + "." + fn.Name.Name
		}
		return fn.Name.Name
	}
}

func goParams(t *ast.FuncType) int {
	n := 0
	if t.Params == nil {
		return 0
	}
	for _, f := range t.Params.List {
		if len(f.Names) == 0 {
			n++
		} else {
			n += len(f.Names)
		}
	}
	return n
}

// goNesting is the deepest nesting of if, for, range, switch, select and closures in a body.
func goNesting(body *ast.BlockStmt) int {
	deepest := 0
	var walk func(n ast.Node, depth int)
	walk = func(n ast.Node, depth int) {
		ast.Inspect(n, func(c ast.Node) bool {
			if c == n || c == nil {
				return true
			}
			switch x := c.(type) {
			case *ast.IfStmt:
				deepest = max(deepest, depth+1)
				walk(x.Body, depth+1)
				if x.Else != nil {
					// else if stays at the same depth, like the if it continues
					if elif, ok := x.Else.(*ast.IfStmt); ok {
						walk(&ast.BlockStmt{List: []ast.Stmt{elif}}, depth)
					} else {
						walk(x.Else, depth+1)
					}
				}
				return false
			case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt, *ast.FuncLit:
				deepest = max(deepest, depth+1)
				walk(c, depth+1)
				return false
			}
			return true
		})
	}
	walk(body, 0)
	return deepest
}

// codeLines counts the lines from start to end that hold code: not blank, not only a comment.
func codeLines(lines []string, start, end int) int {
	n, inBlock := 0, false
	for i := start - 1; i < end && i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if inBlock {
			if j := strings.Index(l, "*/"); j >= 0 {
				inBlock = false
				l = strings.TrimSpace(l[j+2:])
			} else {
				continue
			}
		}
		if strings.HasPrefix(l, "/*") && !strings.Contains(l, "*/") {
			inBlock = true
			continue
		}
		if l == "" || strings.HasPrefix(l, "//") {
			continue
		}
		n++
	}
	return n
}
