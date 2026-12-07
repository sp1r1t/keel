package main

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// Terminal view of the docs: markdown with colours, in a pager.

const (
	ansiReset = "\x1b[0m"
	ansiBold  = "\x1b[1m"
	ansiDim   = "\x1b[2m"
	ansiUnder = "\x1b[4m"
	ansiH1    = "\x1b[1;4;36m" // bold, underlined, cyan
	ansiH2    = "\x1b[1;36m"
	ansiH3    = "\x1b[1m"
	ansiCode  = "\x1b[33m" // yellow
	ansiBlock = "\x1b[32m" // green
	ansiMark  = "\x1b[36m"
)

// colorWanted says whether to colour output: a terminal, no NO_COLOR, no --plain.
func colorWanted(plain bool) bool {
	return !plain && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && isTerminal(os.Stdout)
}

var (
	mdLink   = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	mdBold   = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	mdCode   = regexp.MustCompile("`([^`]+)`")
	mdBullet = regexp.MustCompile(`^(\s*)[-*] `)
	mdNumber = regexp.MustCompile(`^(\s*)(\d+)\. `)
)

// renderMarkdown turns the markdown the docs use into text with ANSI colours.
func renderMarkdown(md string) string {
	var b strings.Builder
	inCode := false
	for _, line := range strings.Split(md, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inCode = !inCode
			continue
		}
		if inCode {
			b.WriteString("    " + ansiBlock + line + ansiReset + "\n")
			continue
		}
		switch {
		case strings.HasPrefix(line, "# "):
			b.WriteString(ansiH1 + strings.TrimPrefix(line, "# ") + ansiReset + "\n")
			continue
		case strings.HasPrefix(line, "## "):
			b.WriteString(ansiH2 + "▌ " + strings.TrimPrefix(line, "## ") + ansiReset + "\n")
			continue
		case strings.HasPrefix(line, "### "):
			b.WriteString(ansiH3 + strings.TrimPrefix(line, "### ") + ansiReset + "\n")
			continue
		}
		// The list marker is added after the text is rendered: its colour code contains "[",
		// which the link pattern would otherwise take for the start of a link.
		prefix := ""
		if m := mdBullet.FindStringSubmatch(line); m != nil {
			prefix = m[1] + ansiMark + "•" + ansiReset + " "
			line = line[len(m[0]):]
		} else if m := mdNumber.FindStringSubmatch(line); m != nil {
			prefix = m[1] + ansiMark + m[2] + "." + ansiReset + " "
			line = line[len(m[0]):]
		}
		b.WriteString(prefix + inline(line) + "\n")
	}
	return b.String()
}

// inline colours code, bold text and links within a line. Code spans are cut out first,
// so their contents are not treated as markdown.
func inline(line string) string {
	var out strings.Builder
	last := 0
	for _, m := range mdCode.FindAllStringSubmatchIndex(line, -1) {
		out.WriteString(inlineText(line[last:m[0]]))
		out.WriteString(ansiCode + line[m[2]:m[3]] + ansiReset)
		last = m[1]
	}
	out.WriteString(inlineText(line[last:]))
	return out.String()
}

func inlineText(s string) string {
	s = mdLink.ReplaceAllStringFunc(s, func(m string) string {
		p := mdLink.FindStringSubmatch(m)
		text, target := p[1], p[2]
		if strings.HasSuffix(target, ".md") || strings.Contains(target, ".md#") {
			topic := strings.TrimSuffix(strings.SplitN(target, "#", 2)[0], ".md")
			return ansiUnder + text + ansiReset + ansiDim + " (keel docs " + topic + ")" + ansiReset
		}
		return ansiUnder + text + ansiReset + ansiDim + " <" + target + ">" + ansiReset
	})
	return mdBold.ReplaceAllString(s, ansiBold+"$1"+ansiReset)
}

// page shows text through $PAGER (default: less), or prints it when that fails.
// less gets -R (colours), -F (quit if it fits one screen) and -X (keep it on screen)
// unless $LESS says otherwise.
func page(text string) {
	pager := os.Getenv("PAGER")
	if pager == "" {
		pager = "less"
	}
	cmd := exec.Command("sh", "-c", pager)
	cmd.Stdin = strings.NewReader(text)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = os.Environ()
	if os.Getenv("LESS") == "" {
		cmd.Env = append(cmd.Env, "LESS=-RFX")
	}
	if err := cmd.Run(); err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			os.Stdout.WriteString(text)
		}
	}
}

// highlightWords marks the search words in a line (case-insensitive), in reverse video.
func highlightWords(line string, words []string) string {
	for _, w := range words {
		re, err := regexp.Compile(`(?i)` + regexp.QuoteMeta(w))
		if err != nil {
			continue
		}
		line = re.ReplaceAllStringFunc(line, func(m string) string { return "\x1b[1;7m" + m + ansiReset })
	}
	return line
}
