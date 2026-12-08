package main

import (
	"fmt"
	"os"
	"sync"
	"time"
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
	line := fmt.Sprintf("%c %s  %s", spinner[i%len(spinner)], p.step, round(time.Since(p.since)))
	if total := time.Since(p.start); total-time.Since(p.since) > time.Second {
		line += fmt.Sprintf(", %s in total", round(total))
	}
	fmt.Fprintf(os.Stderr, "\r\033[K\033[2m%s\033[0m", line)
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
