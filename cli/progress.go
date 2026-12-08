package main

import (
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// progress shows what keel start is waiting for. On a terminal it is one status line on
// stderr that is redrawn in place, with a spinner and the elapsed time; otherwise each
// step is printed once as a plain line.
type progress struct {
	mu      sync.Mutex
	tty     bool
	start   time.Time
	step    string
	since   time.Time
	stop    chan struct{}
	stopped chan struct{}
	drawn   bool
}

var spinner = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// prog is the status line of the running keel start or keel resume.
var prog = newProgress()

func newProgress() *progress {
	return &progress{tty: isTerminal(os.Stderr) && os.Getenv("TERM") != "dumb", start: time.Now()}
}

// Step sets what is happening now.
func (p *progress) Step(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	p.mu.Lock()
	defer p.mu.Unlock()
	if msg == p.step {
		return
	}
	p.step, p.since = msg, time.Now()
	if !p.tty {
		fmt.Fprintf(os.Stderr, "keel: %s\n", msg)
		return
	}
	if p.stop == nil {
		p.stop, p.stopped = make(chan struct{}), make(chan struct{})
		go p.run()
	}
	p.draw(0)
}

// Quick is a Step that usually takes a moment; without a terminal it is not printed.
func (p *progress) Quick(format string, a ...any) {
	if p.tty {
		p.Step(format, a...)
	}
}

// Log prints a message above the status line.
func (p *progress) Log(format string, a ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clear()
	fmt.Fprintf(os.Stderr, "keel: "+format+"\n", a...)
	if p.step != "" && p.stop != nil {
		p.draw(0)
	}
}

// Done removes the status line and, if the wait was noticeable, says how long it took.
func (p *progress) Done(format string, a ...any) {
	p.mu.Lock()
	if p.stop != nil {
		close(p.stop)
		p.mu.Unlock()
		<-p.stopped
		p.mu.Lock()
		p.stop = nil
	}
	p.clear()
	waited := p.step != ""
	p.step = ""
	p.mu.Unlock()
	if waited && format != "" && time.Since(p.start) > 2*time.Second {
		fmt.Fprintf(os.Stderr, "keel: "+format+" (%s)\n", append(a, round(time.Since(p.start)))...)
	}
}

func (p *progress) run() {
	defer close(p.stopped)
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for i := 1; ; i++ {
		select {
		case <-p.stop:
			return
		case <-t.C:
			p.mu.Lock()
			p.draw(i)
			p.mu.Unlock()
		}
	}
}

// draw must be called with p.mu held.
func (p *progress) draw(i int) {
	if !p.tty || p.step == "" {
		return
	}
	// The time comes first, so cutting a long line never hides it.
	line := fmt.Sprintf("%c %5s  %s", spinner[i%len(spinner)], round(time.Since(p.start)), p.step)
	// A line wider than the terminal wraps, and \r only returns to the start of its
	// last row, so every redraw would leave a row behind: cut it to fit.
	fmt.Fprintf(os.Stderr, "\r\033[K\033[2m%s\033[0m", fit(line, termWidth(os.Stderr)-1))
	p.drawn = true
}

func (p *progress) clear() {
	if p.drawn {
		fmt.Fprint(os.Stderr, "\r\033[K")
		p.drawn = false
	}
}

func round(d time.Duration) string {
	if d < 10*time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return d.Round(time.Second).String()
}

// termWidth returns the terminal's width in columns, or 80 if it cannot be read.
func termWidth(f *os.File) int {
	var ws struct{ Row, Col, X, Y uint16 }
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(&ws))); e != 0 || ws.Col == 0 {
		return 80
	}
	return int(ws.Col)
}

// fit shortens s to at most width characters, ending in … when cut.
func fit(s string, width int) string {
	r := []rune(s)
	if width < 2 || len(r) <= width {
		return s
	}
	return string(r[:width-1]) + "…"
}
