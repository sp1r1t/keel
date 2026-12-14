package main

// The tables of keel sessions and keel budget sessions. They are read in a desktop terminal and on a
// phone (about 50 columns), so sessions are grouped under their folder and each takes one short
// line: a long folder is printed once per group instead of on every line, and nothing wraps
// mid-word.

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// groupedRow is one line of a grouped table: its folder, its cells, and an optional note printed
// indented under it.
type groupedRow struct {
	Folder string
	Cells  []string
	Note   string
}

// groupedTable lays rows out for a width of about 50 columns and up: a heading per folder, in the
// order the folders first appear, and one aligned line per row under it. right marks the columns
// aligned to the right.
func groupedTable(head []string, right []bool, rows []groupedRow, width int) []string {
	w := make([]int, len(head))
	for i, h := range head {
		w[i] = len([]rune(h))
	}
	for _, r := range rows {
		for i, c := range r.Cells {
			w[i] = max(w[i], len([]rune(c)))
		}
	}
	line := func(c []string) string {
		var b strings.Builder
		b.WriteString("  ")
		for i, s := range c {
			if i > 0 {
				b.WriteByte(' ')
			}
			pad := strings.Repeat(" ", w[i]-len([]rune(s)))
			switch {
			case right[i]:
				b.WriteString(pad + s)
			case i < len(c)-1:
				b.WriteString(s + pad)
			default:
				b.WriteString(s)
			}
		}
		return strings.TrimRight(b.String(), " ")
	}

	var order []string
	byFolder := map[string][]groupedRow{}
	for _, r := range rows {
		if _, ok := byFolder[r.Folder]; !ok {
			order = append(order, r.Folder)
		}
		byFolder[r.Folder] = append(byFolder[r.Folder], r)
	}
	out := []string{line(head)}
	for _, f := range order {
		label := f
		if label == "" {
			label = "(no folder)"
		}
		out = append(out, "", fitLeft(label, width))
		for _, r := range byFolder[f] {
			out = append(out, line(r.Cells))
			if r.Note != "" {
				out = append(out, wrapIndented(r.Note, "    ", width)...)
			}
		}
	}
	return out
}

// outputWidth is the terminal's width, or 80 when the output is not a terminal.
func outputWidth() int {
	if isTerminal(os.Stdout) {
		return termWidth(os.Stdout)
	}
	return 80
}

// fitLeft shortens s to at most width characters by cutting its start, which keeps a path's
// last folders.
func fitLeft(s string, width int) string {
	r := []rune(s)
	if width < 2 || len(r) <= width {
		return s
	}
	return "…" + string(r[len(r)-width+1:])
}

// wrapIndented breaks text into lines of at most width characters, each starting with indent.
func wrapIndented(text, indent string, width int) []string {
	var out []string
	cur := indent
	for _, word := range strings.Fields(text) {
		if cur != indent && len([]rune(cur))+1+len([]rune(word)) > width {
			out = append(out, cur)
			cur = indent
		}
		if cur != indent {
			cur += " "
		}
		cur += word
	}
	return append(out, cur)
}

// pct formats a share of a Pro window: one decimal below 10%, whole numbers above.
func pct(p float64) string {
	if p < 9.95 {
		return fmt.Sprintf("%.1f%%", p)
	}
	return fmt.Sprintf("%.0f%%", p)
}

// shortAge is age without "ago", for a table column.
func shortAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// say prints text wrapped to the terminal; lines after the first are indented by two spaces, so
// a message that starts with a label ("gates: …") stays readable on a narrow phone terminal.
func say(text string) {
	for _, l := range wrapHanging(text, "  ", outputWidth()) {
		fmt.Println(l)
	}
}

// wrapHanging breaks text into lines of at most width characters; every line but the first
// starts with indent.
func wrapHanging(text, indent string, width int) []string {
	lines := wrapIndented(text, "", width)
	if len(lines) <= 1 {
		return lines
	}
	rest := wrapIndented(strings.Join(lines[1:], " "), indent, width)
	return append(lines[:1], rest...)
}
