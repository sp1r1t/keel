package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

// A small line editor for prompts: Tab completion, backspace, Ctrl-U, Ctrl-C.
// Without a terminal it reads plain lines (no completion, no hidden input).

var errInterrupted = errors.New("interrupted")

var stdinLines = bufio.NewReader(os.Stdin)

type completer func(input string) []string

func termios(fd uintptr, req uintptr, t *syscall.Termios) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(unsafe.Pointer(t))); errno != 0 {
		return errno
	}
	return nil
}

// ask prompts for a value. def is used for empty input; hidden input is not echoed.
func ask(label, def string, complete completer, hidden bool) (string, error) {
	shown := label
	if def != "" && !hidden {
		shown += " [" + tilde(def) + "]"
	}
	shown += ": "
	if !isTerminal(os.Stdin) {
		fmt.Fprint(os.Stderr, shown)
		line, err := stdinLines.ReadString('\n')
		if err != nil && line == "" {
			return "", fmt.Errorf("%s: no input", label)
		}
		if v := strings.TrimSpace(line); v != "" {
			return v, nil
		}
		return def, nil
	}

	fd := os.Stdin.Fd()
	var old syscall.Termios
	if err := termios(fd, ioctlGetTermios, &old); err != nil {
		return "", err
	}
	raw := old
	raw.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Iflag &^= syscall.ICRNL | syscall.IXON
	raw.Cc[syscall.VMIN], raw.Cc[syscall.VTIME] = 1, 0
	if err := termios(fd, ioctlSetTermios, &raw); err != nil {
		return "", err
	}
	defer termios(fd, ioctlSetTermios, &old)

	var buf []byte
	redraw := func() {
		v := string(buf)
		if hidden {
			v = strings.Repeat("*", utf8.RuneCount(buf))
		}
		fmt.Fprint(os.Stderr, "\r\033[K"+shown+v)
	}
	redraw()
	in := make([]byte, 64)
	for {
		n, err := os.Stdin.Read(in)
		if err != nil {
			return "", err
		}
		for i := 0; i < n; i++ {
			c := in[i]
			switch {
			case c == 3 || (c == 4 && len(buf) == 0): // Ctrl-C, Ctrl-D
				fmt.Fprint(os.Stderr, "\r\n")
				return "", errInterrupted
			case c == '\r' || c == '\n':
				fmt.Fprint(os.Stderr, "\r\n")
				if v := strings.TrimSpace(string(buf)); v != "" {
					return v, nil
				}
				return def, nil
			case c == 127 || c == 8: // backspace
				if len(buf) > 0 {
					_, size := utf8.DecodeLastRune(buf)
					buf = buf[:len(buf)-size]
				}
				redraw()
			case c == 21: // Ctrl-U
				buf = buf[:0]
				redraw()
			case c == 27: // escape sequences (arrow keys): skip them
				i += 2
			case c == '\t':
				if complete == nil || hidden {
					continue
				}
				cands := complete(string(buf))
				switch {
				case len(cands) == 1:
					buf = []byte(cands[0])
				case len(cands) > 1:
					if p := commonPrefix(cands); len(p) > len(buf) {
						buf = []byte(p)
					} else {
						fmt.Fprint(os.Stderr, "\r\n"+columns(cands))
					}
				}
				redraw()
			case c >= 32:
				buf = append(buf, c)
				redraw()
			}
		}
	}
}

func commonPrefix(s []string) string {
	p := s[0]
	for _, v := range s[1:] {
		for !strings.HasPrefix(v, p) {
			p = p[:len(p)-1]
		}
	}
	return p
}

// columns lays out completion candidates for the terminal, showing the last path element of paths.
func columns(cands []string) string {
	names := make([]string, len(cands))
	width := 0
	for i, c := range cands {
		n := c
		if strings.HasSuffix(c, "/") {
			n = filepath.Base(strings.TrimSuffix(c, "/")) + "/"
		}
		names[i] = n
		width = max(width, utf8.RuneCountInString(n))
	}
	per := max(1, 80/(width+2))
	var b strings.Builder
	for i, n := range names {
		b.WriteString(n + strings.Repeat(" ", width+2-utf8.RuneCountInString(n)))
		if (i+1)%per == 0 || i == len(names)-1 {
			b.WriteString("\r\n")
		}
	}
	return b.String()
}

// completeChoices completes from a fixed list.
func completeChoices(choices []string) completer {
	return func(in string) []string {
		var out []string
		for _, c := range choices {
			if strings.HasPrefix(c, in) {
				out = append(out, c)
			}
		}
		return out
	}
}

// completeDir completes folders; ~ stands for the home folder, hidden folders need a leading dot.
func completeDir(in string) []string {
	if in == "~" {
		return []string{"~/"}
	}
	// Split what was typed, then expand only the folder part: expanding first would lose
	// a trailing slash ("~/" becomes the home folder itself).
	shownDir, prefix := filepath.Split(in)
	dir := expandHome(shownDir)
	if dir == "" {
		dir = "."
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, prefix) || (strings.HasPrefix(name, ".") && !strings.HasPrefix(prefix, ".")) {
			continue
		}
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.IsDir() {
			out = append(out, shownDir+name+"/")
		}
	}
	sort.Strings(out)
	return out
}

func expandHome(p string) string {
	if p == "~" {
		return home()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home(), p[2:])
	}
	return p
}

// confirm asks a yes/no question; def is the answer for empty input.
func confirm(question string, def bool) (bool, error) {
	hint := "y/N"
	if def {
		hint = "Y/n"
	}
	a, err := ask(question+" ("+hint+")", "", completeChoices([]string{"yes", "no"}), false)
	if err != nil {
		return false, err
	}
	if a == "" {
		return def, nil
	}
	return strings.HasPrefix(strings.ToLower(a), "y"), nil
}
