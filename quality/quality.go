// Package quality is the table of Keel's quality capabilities: the kinds of quality measure a
// project can switch on (complexity, duplication, dead code, mutation testing), with the tool that
// provides each one in each language and when it runs. keel quality prints it and switches
// capabilities on and off, and docs/quality.md holds the same table, which a test keeps in step.
// See design/capabilities.md.
package quality

import (
	"fmt"
	"strings"
)

// Language is one column of the table.
type Language struct {
	Name string
	Exts []string // as filepath.Ext gives them
}

// Languages are the languages Keel's capabilities are built for first.
var Languages = []Language{
	{"Go", []string{".go"}},
	{"TypeScript / JavaScript", []string{".ts", ".tsx", ".js", ".mjs", ".cjs", ".jsx"}},
	{"Python", []string{".py"}},
	{"Kotlin", []string{".kt", ".kts"}},
}

// Tool provides a capability in one language.
type Tool struct {
	Name  string
	Built bool // false: designed, not built yet
}

// Capability is one row of the table.
type Capability struct {
	ID      string
	Summary string
	When    string          // after each edit, at the gate, at the final gate
	Tools   map[string]Tool // by Language.Name
	// Others names further languages the capability covers beyond Languages, or is empty.
	Others string
}

// Built says whether the capability can be switched on: some tool of it is built.
func (c Capability) Built() bool {
	for _, t := range c.Tools {
		if t.Built {
			return true
		}
	}
	return false
}

// Capabilities is the table, in the order it is built.
var Capabilities = []Capability{
	{ID: "complexity", Summary: "cognitive complexity, lines, parameters and nesting of changed functions, held to a fixed standard",
		When: "after each edit, and at the gate", Others: "lizard: C, C++, Java, Rust, Swift and about 15 more",
		Tools: map[string]Tool{"Go": {"gocognit (in host)", true}, "TypeScript / JavaScript": {"lizard", true}, "Python": {"lizard", true}, "Kotlin": {"lizard", true}}},
	{ID: "duplication", Summary: "no new copy of code that involves changed lines, renamed variables included",
		When: "after each edit, and at the gate", Others: "jscpd: about 150 formats",
		Tools: map[string]Tool{"Go": {"jscpd", true}, "TypeScript / JavaScript": {"jscpd", true}, "Python": {"jscpd", true}, "Kotlin": {"jscpd", true}}},
	{ID: "deadcode", Summary: "no code that the change left unused, wherever it lives",
		When:  "at the gate",
		Tools: map[string]Tool{"Go": {"deadcode (in host)", true}, "TypeScript / JavaScript": {"knip", false}, "Python": {"vulture", true}, "Kotlin": {"detekt", false}}},
	{ID: "mutation", Summary: "no surviving mutant in changed lines: every change some test would notice",
		When:  "at the final gate",
		Tools: map[string]Tool{"Go": {"gremlins", false}, "TypeScript / JavaScript": {"Stryker", false}, "Python": {"mutmut", false}, "Kotlin": {"pitest", false}}},
}

// Find returns the capability with this id.
func Find(id string) (Capability, error) {
	var ids []string
	for _, c := range Capabilities {
		if c.ID == id {
			return c, nil
		}
		ids = append(ids, c.ID)
	}
	return Capability{}, fmt.Errorf("no capability %q (there are %s)", id, strings.Join(ids, ", "))
}

// Table is the table as Markdown: one row per capability, one column per language. A tool not
// built yet is in parentheses.
func Table() string {
	var b strings.Builder
	b.WriteString("| Capability | Runs |")
	for _, l := range Languages {
		b.WriteString(" " + l.Name + " |")
	}
	b.WriteString(" Other languages |\n|---|---|")
	for range Languages {
		b.WriteString("---|")
	}
	b.WriteString("---|\n")
	for _, c := range Capabilities {
		fmt.Fprintf(&b, "| `%s` | %s |", c.ID, c.When)
		for _, l := range Languages {
			t, ok := c.Tools[l.Name]
			switch {
			case !ok:
				b.WriteString(" — |")
			case t.Built:
				b.WriteString(" " + t.Name + " |")
			default:
				b.WriteString(" (" + t.Name + ") |")
			}
		}
		others := c.Others
		if others == "" {
			others = "—"
		}
		b.WriteString(" " + others + " |\n")
	}
	return b.String()
}
