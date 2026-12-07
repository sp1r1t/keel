package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"keel/docs"
)

const docsHelp = `keel docs: Keel's documentation, by topic

Usage:
  keel docs                       list the topics with a one-line summary
  keel docs <topic>               print a topic (markdown)
  keel docs search <words>...     find topics and lines that mention all the words
  keel docs --json [<topic>]      the same as structured JSON: title, summary,
                                  commands, related topics, sections
  keel docs ... --plain           no colours and no pager (also when the output is
                                  not a terminal, or NO_COLOR is set)
  keel docs export <folder>       write the topics as markdown files, with this
                                  machine's paths filled in (used by make docs)

In a terminal, a topic opens with colours in $PAGER (default: less -RFX).
Topics can be shortened to any unique prefix: keel docs acc
The same pages, as a website: make docs (see keel docs install).
`

// DocTopic is one documentation page.
type DocTopic struct {
	Name     string       `json:"name"`
	Title    string       `json:"title"`
	Summary  string       `json:"summary"`
	Order    int          `json:"order"`
	Commands []string     `json:"commands,omitempty"`
	Related  []string     `json:"related,omitempty"`
	Sections []DocSection `json:"sections,omitempty"`
	Body     string       `json:"-"`
	Front    string       `json:"-"`
}

type DocSection struct {
	Heading string `json:"heading"`
	Text    string `json:"text"`
}

// docPlaceholders are filled in with this machine's values. Paths are written as
// placeholders in the markdown, so the pages show the paths of the machine they run on.
func docPlaceholders() *strings.Replacer {
	return strings.NewReplacer(
		"{{config}}", tilde(filepath.Dir(configPath())),
		"{{state}}", tilde(filepath.Dir(stateDir())),
		"{{data}}", tilde(keelDataDir()),
		"{{grant}}", "keel "+cmdGrant,
		"{{set}}", "keel "+cmdSet,
		"{{revoke}}", "keel "+cmdRevoke,
	)
}

func loadDocs() ([]*DocTopic, error) {
	files, err := fs.Glob(docs.FS, "*.md")
	if err != nil {
		return nil, err
	}
	fill := docPlaceholders()
	var out []*DocTopic
	for _, f := range files {
		b, err := docs.FS.ReadFile(f)
		if err != nil {
			return nil, err
		}
		t := &DocTopic{Name: strings.TrimSuffix(f, ".md"), Order: 999}
		text := fill.Replace(string(b))
		if strings.HasPrefix(text, "---\n") {
			if end := strings.Index(text[4:], "\n---\n"); end >= 0 {
				t.Front = text[4 : 4+end]
				text = text[4+end+5:]
				parseFront(t, t.Front)
			}
		}
		t.Body = strings.TrimLeft(text, "\n")
		t.Sections = splitSections(t.Body)
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// parseFront reads the small YAML subset the pages use: "key: value" and "key: [a, b]".
func parseFront(t *DocTopic, front string) {
	for _, line := range strings.Split(front, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		list := func() []string {
			var l []string
			for _, s := range strings.Split(strings.Trim(v, "[]"), ",") {
				if s = strings.Trim(strings.TrimSpace(s), `"'`); s != "" {
					l = append(l, s)
				}
			}
			return l
		}
		switch strings.TrimSpace(k) {
		case "title":
			t.Title = strings.Trim(v, `"'`)
		case "summary":
			t.Summary = strings.Trim(v, `"'`)
		case "order":
			t.Order, _ = strconv.Atoi(v)
		case "commands":
			t.Commands = list()
		case "related":
			t.Related = list()
		}
	}
}

func splitSections(body string) []DocSection {
	var out []DocSection
	cur := DocSection{}
	flush := func() {
		cur.Text = strings.TrimSpace(cur.Text)
		if cur.Heading != "" || cur.Text != "" {
			out = append(out, cur)
		}
	}
	inCode := false
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "```") {
			inCode = !inCode
		}
		if !inCode && strings.HasPrefix(line, "## ") {
			flush()
			cur = DocSection{Heading: strings.TrimPrefix(line, "## ")}
			continue
		}
		cur.Text += line + "\n"
	}
	flush()
	return out
}

func findTopic(topics []*DocTopic, name string) (*DocTopic, error) {
	var matches []*DocTopic
	for _, t := range topics {
		if t.Name == name {
			return t, nil
		}
		if strings.HasPrefix(t.Name, name) {
			matches = append(matches, t)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return nil, fmt.Errorf("no topic %q (keel docs lists them)", name)
	}
	var n []string
	for _, m := range matches {
		n = append(n, m.Name)
	}
	return nil, fmt.Errorf("%q matches several topics: %s", name, strings.Join(n, ", "))
}

func docsCmd(args []string) error {
	if hasHelp(args) {
		fmt.Print(docsHelp)
		return nil
	}
	topics, err := loadDocs()
	if err != nil {
		return err
	}
	asJSON, plain := false, false
	var rest []string
	for _, a := range args {
		if a == "--json" {
			asJSON = true
		} else if a == "--plain" {
			plain = true
		} else {
			rest = append(rest, a)
		}
	}
	printJSON := func(v any) error {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}

	switch {
	case len(rest) == 0:
		if asJSON {
			return printJSON(topics)
		}
		color := colorWanted(plain)
		for _, t := range topics {
			if color {
				fmt.Printf("%s%-13s%s %s%s%s\n%-13s %s%s%s\n", ansiMark, t.Name, ansiReset, ansiBold, t.Title, ansiReset, "", ansiDim, t.Summary, ansiReset)
			} else {
				fmt.Printf("%-13s %s\n%-13s %s\n", t.Name, t.Title, "", t.Summary)
			}
		}
		fmt.Println("\nkeel docs <topic> prints one; keel docs search <words> searches all.")
		return nil

	case rest[0] == "names": // for shell completion
		for _, t := range topics {
			fmt.Printf("%s\t%s\n", t.Name, t.Summary)
		}
		return nil

	case rest[0] == "search":
		if len(rest) < 2 {
			return errors.New("usage: keel docs search <words>...")
		}
		return docsSearch(topics, rest[1:], asJSON, colorWanted(plain))

	case rest[0] == "export":
		if len(rest) != 2 {
			return errors.New("usage: keel docs export <folder>")
		}
		return docsExport(topics, rest[1])

	case len(rest) == 1:
		t, err := findTopic(topics, rest[0])
		if err != nil {
			return err
		}
		if asJSON {
			return printJSON(t)
		}
		text := fmt.Sprintf("# %s\n\n%s", t.Title, t.Body)
		if len(t.Related) > 0 {
			text += fmt.Sprintf("\nRelated: keel docs %s\n", strings.Join(t.Related, ", keel docs "))
		}
		if !colorWanted(plain) {
			fmt.Print(text)
			return nil
		}
		page(renderMarkdown(text))
		return nil
	}
	return errors.New("usage: keel docs [<topic>] (see keel docs --help)")
}

type docHit struct {
	Topic   string `json:"topic"`
	Section string `json:"section"`
	Line    string `json:"line"`
}

func docsSearch(topics []*DocTopic, words []string, asJSON, color bool) error {
	for i := range words {
		words[i] = strings.ToLower(words[i])
	}
	all := func(s string) bool {
		s = strings.ToLower(s)
		for _, w := range words {
			if !strings.Contains(s, w) {
				return false
			}
		}
		return true
	}
	var hits []docHit
	for _, t := range topics {
		for _, s := range t.Sections {
			if all(s.Heading) {
				hits = append(hits, docHit{t.Name, s.Heading, ""})
				continue
			}
			for _, line := range strings.Split(s.Text, "\n") {
				if line = strings.TrimSpace(line); line != "" && all(line) {
					hits = append(hits, docHit{t.Name, s.Heading, line})
				}
			}
		}
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(hits)
	}
	if len(hits) == 0 {
		return fmt.Errorf("nothing found for %q", strings.Join(words, " "))
	}
	last := ""
	for _, h := range hits {
		where := h.Topic
		if h.Section != "" {
			where += " › " + h.Section
		}
		if where != last {
			if color {
				fmt.Printf("%s%s%s   %s(keel docs %s)%s\n", ansiH2, where, ansiReset, ansiDim, h.Topic, ansiReset)
			} else {
				fmt.Printf("%s   (keel docs %s)\n", where, h.Topic)
			}
			last = where
		}
		if h.Line != "" {
			if color {
				fmt.Printf("    %s\n", inline(highlightWords(h.Line, words)))
			} else {
				fmt.Printf("    %s\n", h.Line)
			}
		}
	}
	return nil
}

// docsExport writes the pages with front matter and filled-in paths, for the web build.
func docsExport(topics []*DocTopic, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var nav []string
	for _, t := range topics {
		nav = append(nav, t.Name+"\t"+t.Title+"\t"+t.Summary)
		page := "---\n" + t.Front + "\n---\n\n" + t.Body
		if err := os.WriteFile(filepath.Join(dir, t.Name+".md"), []byte(page), 0o644); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, "nav.tsv"), []byte(strings.Join(nav, "\n")+"\n"), 0o644)
}
