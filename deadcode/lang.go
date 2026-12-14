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
}

// Langs are the languages dead code is looked for in. A language is one more entry here.
var Langs = []Lang{
	{Name: "Go", Exts: []string{".go"}, Tool: "go", Available: goAvailable, Analyze: analyzeGo},
	{Name: "Python", Exts: []string{".py"}, Tool: "vulture", Available: vultureAvailable, Analyze: analyzePython},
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
