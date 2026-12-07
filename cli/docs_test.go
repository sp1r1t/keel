package main

import (
	"regexp"
	"strings"
	"testing"
)

// Every page has a title and summary, and every related topic and page link exists.
func TestDocsConsistent(t *testing.T) {
	topics, err := loadDocs()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, d := range topics {
		names[d.Name] = true
	}
	link := regexp.MustCompile(`\]\(([a-z-]+)\.md(#[^)]*)?\)`)
	for _, d := range topics {
		if d.Title == "" || d.Summary == "" || d.Order == 999 {
			t.Errorf("%s: missing title, summary or order", d.Name)
		}
		for _, r := range d.Related {
			if !names[r] {
				t.Errorf("%s: related topic %q does not exist", d.Name, r)
			}
		}
		for _, m := range link.FindAllStringSubmatch(d.Body, -1) {
			if !names[m[1]] {
				t.Errorf("%s: link to missing page %s.md", d.Name, m[1])
			}
		}
		if strings.Contains(d.Body, "{{") {
			t.Errorf("%s: unknown placeholder left in the page", d.Name)
		}
	}
}
