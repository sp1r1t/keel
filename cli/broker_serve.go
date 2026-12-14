package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ---- serve: show a sandbox's web server on the host ----
//
// A sandbox cannot be reached from outside: its only way out is the broker. host serve start
// gives it a port: the broker claims one on the host and runs an OpenShell port forward from the
// host's port to the same port on the sandbox's loopback. The agent then starts its own server
// there (python3 -m http.server, a dev server) and the user opens the link. Nothing from the
// project runs on the host; the forward only carries requests in and answers out.
//
// The host side binds to loopback, unless the sandbox's profile sets serve_lan: then it binds to
// the host's LAN address, so a phone on the same network can open it. One forward per sandbox; it
// ends after the tool's time limit (72 hours), on host serve stop, and on keel stop or delete. The
// forwards are kept in serves.json next to the registry. The broker checks them every few minutes:
// it ends the expired ones and those of removed sandboxes, and starts again the ones that died
// (an ssh process of the broker's service, so a broker restart ends them).

const defaultServeLifetime = 72 * time.Hour

// serveHolder is the name a sandbox's port is claimed under in the device register. It is not the
// sandbox's own name, so host device release --all does not free a port that is still forwarded.
func serveHolder(sandbox string) string { return sandbox + "-serve" }

type serveEntry struct {
	Sandbox string    `json:"sandbox"`
	Port    int       `json:"port"`
	Bind    string    `json:"bind"`
	Started time.Time `json:"started"`
	Expires time.Time `json:"expires"`
}

func (e serveEntry) url() string { return fmt.Sprintf("http://%s:%d/", e.Bind, e.Port) }

func servesPath() string { return filepath.Join(filepath.Dir(registryPath()), "serves.json") }

// withServes runs f on the forwards under a file lock, shared by the broker and keel stop|delete,
// and saves what f leaves.
func withServes(f func(list []serveEntry) []serveEntry) error {
	p := servesPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(p+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	var list []serveEntry
	if b, err := os.ReadFile(p); err == nil {
		if err := json.Unmarshal(b, &list); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	list = f(list)
	if list == nil {
		list = []serveEntry{}
	}
	b, _ := json.MarshalIndent(list, "", "  ")
	return writeFileAtomic(p, b, 0o600)
}

func planServe(c *BrokerConfig, prof BrokerProfile, name string, args []string) (*Plan, error) {
	t := c.Tools["serve"]
	usage := errors.New("usage: host serve start | stop | list")
	if len(args) != 1 {
		return nil, usage
	}
	var fn func() (string, error)
	switch args[0] {
	case "start":
		fn = func() (string, error) { return serveStart(c, t, prof, name) }
	case "stop":
		fn = func() (string, error) { return serveStop(c, name) }
	case "list":
		fn = func() (string, error) { return serveList(name) }
	default:
		return nil, usage
	}
	return &Plan{Path: t.Path, Args: args, Fn: fn}, nil
}

func serveLifetime(t BrokerTool) time.Duration {
	if t.TimeoutMin > 0 {
		return time.Duration(t.TimeoutMin * float64(time.Minute))
	}
	return defaultServeLifetime
}

func serveStart(c *BrokerConfig, t BrokerTool, prof BrokerProfile, name string) (string, error) {
	var msg string
	err := withServes(func(list []serveEntry) []serveEntry {
		list = reapServes(c, list)
		for _, e := range list {
			if e.Sandbox == name {
				msg = "This sandbox already has a forward.\n" + serveHowTo(e)
				return list
			}
		}
		bind := "127.0.0.1"
		if prof.ServeLAN {
			if bind = t.Bind; bind == "" {
				bind = lanAddress()
			}
			if bind == "" {
				msg = "error: no LAN address found on the host; the user can set tools.serve.bind in the broker config"
				return list
			}
		}
		port, err := claimServePort(c, t, name, bind, list)
		if err != nil {
			msg = "error: " + err.Error()
			return list
		}
		e := serveEntry{Sandbox: name, Port: port, Bind: bind, Started: time.Now()}
		e.Expires = e.Started.Add(serveLifetime(t))
		if err := startForward(c, e); err != nil {
			releaseServePort(c, name, port)
			msg = "error: " + err.Error()
			return list
		}
		msg = serveHowTo(e)
		return append(list, e)
	})
	if err != nil {
		return "", err
	}
	if m, ok := strings.CutPrefix(msg, "error: "); ok {
		return "", errors.New(m)
	}
	return msg, nil
}

func serveHowTo(e serveEntry) string {
	reach := "on the host only"
	if !net.ParseIP(e.Bind).IsLoopback() {
		reach = "from the local network, a phone on the same Wi-Fi included"
	}
	return fmt.Sprintf(`Port %[1]d is forwarded to this sandbox until %[2]s.
Start your server inside the sandbox on 127.0.0.1:%[1]d, detached so that it outlives this
shell, for example:
  setsid nohup timeout 72h python3 -m http.server %[1]d --bind 127.0.0.1 > /tmp/serve.log 2>&1 < /dev/null &
The user opens it at %[3]s (reachable %[4]s).
Give the user that link. Stop with: host serve stop`, e.Port, e.Expires.Format("Mon 2 Jan 15:04"), e.url(), reach)
}

func serveStop(c *BrokerConfig, name string) (string, error) {
	msg := "This sandbox has no forward."
	err := withServes(func(list []serveEntry) []serveEntry {
		var kept []serveEntry
		for _, e := range list {
			if e.Sandbox != name {
				kept = append(kept, e)
				continue
			}
			endServe(c, e)
			msg = fmt.Sprintf("Stopped the forward of port %d. Stop your server inside the sandbox too.", e.Port)
		}
		return kept
	})
	return msg, err
}

func serveList(name string) (string, error) {
	msg := "This sandbox has no forward (start one with: host serve start)."
	err := withServes(func(list []serveEntry) []serveEntry {
		for _, e := range list {
			if e.Sandbox == name {
				msg = serveHowTo(e)
			}
		}
		return list
	})
	return msg, err
}

// stopServes ends a sandbox's forward; keel stop and delete call it.
func stopServes(sandbox string) {
	c, err := loadBrokerConfig()
	if err != nil {
		return
	}
	withServes(func(list []serveEntry) []serveEntry {
		var kept []serveEntry
		for _, e := range list {
			if e.Sandbox == sandbox {
				endServe(c, e)
			} else {
				kept = append(kept, e)
			}
		}
		return kept
	})
}

// reapServes ends expired forwards and those of sandboxes no longer registered, and starts again
// the forwards that died while their sandbox runs.
func reapServes(c *BrokerConfig, list []serveEntry) []serveEntry {
	reg, err := loadRegistry()
	if err != nil {
		return list
	}
	running := runningForwards(c)
	var kept []serveEntry
	for _, e := range list {
		if time.Now().After(e.Expires) || reg.Sandboxes[e.Sandbox] == nil {
			endServe(c, e)
			continue
		}
		if !running[forwardKey(e.Sandbox, e.Port)] && sandboxPhase(e.Sandbox) == "Ready" {
			// The port may have been released meanwhile; a claim gives back the holder's own.
			if c.Tools["device"].Path != "" {
				if port, err := claimServePort(c, BrokerTool{}, e.Sandbox, e.Bind, nil); err != nil || port != e.Port {
					if err == nil {
						releaseServePort(c, e.Sandbox, port)
					}
					endServe(c, e)
					continue
				}
			}
			if err := startForward(c, e); err != nil {
				logRequest(e.Sandbox, []string{"serve", "restart"}, "error: "+err.Error())
			}
		}
		kept = append(kept, e)
	}
	return kept
}

// reapServesLoop runs in the broker: now, and then every five minutes.
func reapServesLoop() {
	for {
		if c, err := loadBrokerConfig(); err == nil {
			withServes(func(list []serveEntry) []serveEntry { return reapServes(c, list) })
		}
		time.Sleep(5 * time.Minute)
	}
}

func endServe(c *BrokerConfig, e serveEntry) {
	openshellIn(c, "forward", "stop", strconv.Itoa(e.Port), e.Sandbox)
	releaseServePort(c, e.Sandbox, e.Port)
	logRequest(e.Sandbox, []string{"serve", "end", strconv.Itoa(e.Port)}, "ended")
}

func startForward(c *BrokerConfig, e serveEntry) error {
	out, err := openshellIn(c, "forward", "start", net.JoinHostPort(e.Bind, strconv.Itoa(e.Port)), e.Sandbox, "--background")
	if err != nil {
		return fmt.Errorf("openshell forward start: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func openshellIn(c *BrokerConfig, args ...string) (string, error) {
	path := c.Tools["serve"].Path
	if path == "" {
		path = "openshell"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, lookPath(c, path), args...)
	cmd.Env = c.environ()
	// The output goes to a file, not a pipe: forward start --background leaves an ssh process
	// behind that inherits it, and a pipe would keep this call waiting until that ssh ends.
	out, err := os.CreateTemp("", "keel-openshell-*.log")
	if err != nil {
		return "", err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	b, _ := os.ReadFile(out.Name())
	return string(b), err
}

func forwardKey(sandbox string, port int) string { return sandbox + ":" + strconv.Itoa(port) }

// runningForwards reads openshell forward list: WORKSPACE SANDBOX BIND PORT PID STATUS.
func runningForwards(c *BrokerConfig) map[string]bool {
	out, _ := openshellIn(c, "forward", "list")
	running := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) >= 6 && f[5] == "running" {
			if port, err := strconv.Atoi(f[3]); err == nil {
				running[forwardKey(f[1], port)] = true
			}
		}
	}
	return running
}

// claimServePort claims a port through the device script, which keeps the machine's port
// register, or else takes the first free one of the tool's range.
func claimServePort(c *BrokerConfig, t BrokerTool, sandbox, bind string, list []serveEntry) (int, error) {
	if dev := c.Tools["device"].Path; dev != "" {
		cmd := exec.Command(lookPath(c, dev), "port", "claim", "--as", serveHolder(sandbox), "--for", "keel: host serve of "+sandbox)
		cmd.Env = c.environ()
		out, err := cmd.CombinedOutput()
		port, perr := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil || perr != nil {
			return 0, fmt.Errorf("claiming a port: %s", strings.TrimSpace(string(out)))
		}
		return port, nil
	}
	lo, hi, err := servePorts(t)
	if err != nil {
		return 0, err
	}
	taken := map[int]bool{}
	for _, e := range list {
		taken[e.Port] = true
	}
	for p := lo; p <= hi; p++ {
		if taken[p] {
			continue
		}
		if l, err := net.Listen("tcp", net.JoinHostPort(bind, strconv.Itoa(p))); err == nil {
			l.Close()
			return p, nil
		}
	}
	return 0, fmt.Errorf("no free port in %d-%d", lo, hi)
}

func servePorts(t BrokerTool) (int, int, error) {
	r := t.Ports
	if r == "" {
		r = "8800-8899"
	}
	a, b, ok := strings.Cut(r, "-")
	lo, err1 := strconv.Atoi(a)
	hi, err2 := strconv.Atoi(b)
	if !ok || err1 != nil || err2 != nil || lo < 1024 || hi > 65535 || lo > hi {
		return 0, 0, fmt.Errorf("broker config: tools.serve.ports %q must be a range like 8800-8899", r)
	}
	return lo, hi, nil
}

func releaseServePort(c *BrokerConfig, sandbox string, port int) {
	if dev := c.Tools["device"].Path; dev != "" {
		cmd := exec.Command(lookPath(c, dev), "port", "release", "--as", serveHolder(sandbox), "--port", strconv.Itoa(port))
		cmd.Env = c.environ()
		cmd.Run()
	}
}

// lanAddress is the host's address on the network its default route uses.
func lanAddress() string {
	conn, err := net.Dial("udp", "192.0.2.1:9") // no packet is sent
	if err != nil {
		return ""
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

// serveLines describes the forwards for keel broker status.
func serveLines() []string {
	var lines []string
	b, err := os.ReadFile(servesPath())
	if err != nil {
		return nil
	}
	var list []serveEntry
	if json.Unmarshal(b, &list) != nil {
		return nil
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Sandbox < list[j].Sandbox })
	for _, e := range list {
		lines = append(lines, fmt.Sprintf("  %s  %s  until %s", e.Sandbox, e.url(), e.Expires.Format("2006-01-02 15:04")))
	}
	return lines
}
