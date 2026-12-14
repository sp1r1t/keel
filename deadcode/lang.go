package deadcode

import (
	"path/filepath"
	"strings"
)

// Lang is one language's dead code analyser. Analyze always looks at the whole project in dir:
// code a change left unused may sit in a file the change did not touch.
type Lang struct {
	Name      string
	Exts      []string
	Tool      string       // for messages: what has to be installed
	Available func() error // nil when the analyser can run here
	Analyze   func(dir string) ([]Func, error)
	Hint      string // how to fix what is special in this language, or empty
}

// Langs are the languages dead code is looked for in. A language is one more entry here.
var Langs = []Lang{
	{Name: "Go", Exts: []string{".go"}, Tool: "go", Available: goAvailable, Analyze: analyzeGo},
	{Name: "TypeScript / JavaScript", Exts: []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"}, Tool: "knip", Available: knipAvailable, Analyze: analyzeJS,
		Hint: `A file that only HTML or a tool loads is an entry: list it under "entry" in knip.json. An
unused dependency comes out of package.json.`},
	{Name: "Python", Exts: []string{".py"}, Tool: "vulture", Available: vultureAvailable, Analyze: analyzePython,
		Hint: `An argument that a caller's signature requires gets a leading underscore (_context).`},
	{Name: "Kotlin", Exts: []string{".kt", ".kts"}, Tool: "detekt", Available: detektAvailable, Analyze: analyzeKotlin,
		Hint: `A parameter an interface or framework requires: @Suppress("UnusedParameter") on it.`},
}

// LangFor returns the language of a file name, and false for a file no analyser reads.
func LangFor(name string) (Lang, bool) {
	ext := strings.ToLower(filepath.Ext(name))
	for _, l := range Langs {
		for _, e := range l.Exts {
			if e == ext {
				return l, true
			}
		}
	}
	return Lang{}, false
}

// Globs are the file patterns of every language with an analyser, for the check's "files".
func Globs() []string {
	var g []string
	for _, l := range Langs {
		for _, e := range l.Exts {
			g = append(g, "**/*"+e)
		}
	}
	return g
}
