package main

import (
	"regexp"
	"strings"
	"testing"
)

var ansiCodes = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func TestRenderMarkdown(t *testing.T) {
	md := "# Title\n\n## Part\n\n- a `code **x**` and **bold**\n  - nested [accounts](accounts.md#logging-in)\n1. one [site](https://example.com)\n\n```\n- not a bullet\n```\n"
	out := renderMarkdown(md)
	plain := ansiCodes.ReplaceAllString(out, "")
	for _, want := range []string{
		"Title\n", "▌ Part\n",
		"• a code **x** and bold\n", // code spans keep their text unchanged
		"  • nested accounts (keel docs accounts)\n",
		"1. one site <https://example.com>\n",
		"    - not a bullet\n", // code block: indented, not rendered
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q in:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "```") || strings.Contains(plain, "# Title") {
		t.Errorf("markdown syntax left in:\n%s", plain)
	}
	if !strings.Contains(out, ansiCode+"code **x**"+ansiReset) {
		t.Errorf("inline code not coloured: %q", out)
	}
}

func TestEveryPageRenders(t *testing.T) {
	topics, err := loadDocs()
	if err != nil {
		t.Fatal(err)
	}
	for _, tp := range topics {
		plain := ansiCodes.ReplaceAllString(renderMarkdown(tp.Body), "")
		if strings.Contains(plain, "```") || strings.Contains(plain, "](") {
			t.Errorf("%s: markdown left after rendering", tp.Name)
		}
	}
}

func TestFit(t *testing.T) {
	for _, c := range []struct {
		in    string
		width int
		want  string
	}{
		{"⠋ attaching the login", 30, "⠋ attaching the login"},
		{"⠋ attaching the login", 10, "⠋ attachi…"},
		{"⠋ attaching", 11, "⠋ attaching"},
	} {
		if got := fit(c.in, c.width); got != c.want {
			t.Errorf("fit(%q, %d) = %q, want %q", c.in, c.width, got, c.want)
		}
	}
}
