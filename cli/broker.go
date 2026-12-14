package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"
)

// The two %s are the config file and the registry (printed with their real paths).
const brokerHelp = `keel broker: run allowlisted host commands for sandboxes

Sandboxes have no Android SDK, Gradle or nmap of their own. Inside a
sandbox, the host client sends a command to the broker, for example
  host gradle :app:assembleDebug
and the broker runs it on the host, if the sandbox's profile allows it.

Usage:
  keel broker init [--force] [--print]       write the config from the tools found here
  keel broker install                        run the broker as a user service (systemd
                                             on Linux, launchd on macOS), now and at login
  keel broker uninstall                      stop and remove the service
  keel broker status [--logs N]              service, process, address, profiles,
                                             sandboxes and the last N log lines (5);
                                             exits 3 when the broker is not up
  keel broker serve                          run the broker in the foreground
  keel broker add <sandbox> --profile <p> [--kind main|worker] --mount <path>[:ro] ...
                                             register a sandbox, print its token
  keel broker remove <sandbox>               forget a sandbox and its token
  keel broker list                           list registered sandboxes
  keel broker check <sandbox> [--cwd <dir>] -- <tool> <args>...
                                             show what a command would run, or why not

Rules:
  - Commands run without a shell, with a clean environment.
  - The working folder must be inside a read-write mount of the sandbox.
    Mounts have the same path inside the sandbox and on the host.
  - gradle: ./gradlew of the working folder, else the configured gradle.
    One build per project at a time. Options that point Gradle at files
    outside the project (init scripts, settings, user home) are refused.
  - adb: needs -s <serial> of a device the sandbox has claimed (holder =
    sandbox name). Installing goes through "device install".
  - device: claim, release, install, status; --as is always the sandbox.
  - nmap: only the profile's target ranges and scan types.
  - serve: start | stop | list. Forwards a claimed host port (8800-8899) to the
    same port on the sandbox's loopback with openshell forward, for 72 hours
    (timeout_min). The host side binds to loopback, or to the LAN address when
    the profile sets "serve_lan": true. One forward per sandbox.
  - Full output goes to <mount>/.keel/logs/; the client gets the exit code
    and the last lines.
  - Config and registry are read on every request; no restart needed.

Files:
  %s    listen address, tools, profiles
  %s    registered sandboxes (token hashes)

Example config:
  {
    "listen": "127.0.0.1:7777",
    "path": ["/home/me/Android/Sdk/platform-tools"],
    "env": { "JAVA_HOME": "/usr/lib/jvm/default", "ANDROID_HOME": "/home/me/Android/Sdk" },
    "tools": {
      "gradle": { "path": "gradle", "timeout_min": 30 },
      "adb":    { "path": "adb", "timeout_min": 10 },
      "device": { "path": "/home/me/.suave-development/device",
                  "register": "/home/me/.suave-development/devices.json",
                  "phones": { "serenity-8": "SM_F776B" } },
      "nmap":   { "path": "nmap", "timeout_min": 30 },
      "serve":  { "path": "openshell", "timeout_min": 4320 }
    },
    "profiles": {
      "android": { "tools": ["gradle", "adb", "device", "serve"], "serve_lan": true },
      "recon":   { "tools": ["nmap"], "nmap_targets": ["10.37.0.0/24"],
                   "nmap_scans": ["-sn", "-sT", "-sV"] }
    }
  }
`

type BrokerTool struct {
	Path       string            `json:"path"`
	TimeoutMin float64           `json:"timeout_min"`
	Register   string            `json:"register,omitempty"` // device: claim register (devices.json)
	Phones     map[string]string `json:"phones,omitempty"`   // device: phone name -> adb model
	Bind       string            `json:"bind,omitempty"`     // serve: LAN address (default: the default route's)
	Ports      string            `json:"ports,omitempty"`    // serve: port range without a device script (8800-8899)
}

type BrokerProfile struct {
	Tools       []string `json:"tools"`
	NmapTargets []string `json:"nmap_targets,omitempty"`
	NmapScans   []string `json:"nmap_scans,omitempty"`
	// ServeLAN binds host serve to the host's LAN address instead of loopback.
	ServeLAN bool `json:"serve_lan,omitempty"`
}

type BrokerConfig struct {
	Listen    string                   `json:"listen"`
	TailLines int                      `json:"tail_lines"`
	Path      []string                 `json:"path"`
	Env       map[string]string        `json:"env"`
	Tools     map[string]BrokerTool    `json:"tools"`
	Profiles  map[string]BrokerProfile `json:"profiles"`
	// HappierTools are the Happier MCP tools sandboxed sessions may call; unset means
	// defaultHappierTools.
	HappierTools []string `json:"happier_mcp_tools,omitempty"`
	// NoRegulator turns the command regulator off (see design/regulator.md).
	NoRegulator bool `json:"no_regulator,omitempty"`
}

type Mount struct {
	Path string `json:"path"`
	RW   bool   `json:"rw"`
}

type Sandbox struct {
	Profile     string    `json:"profile"`
	Kind        string    `json:"kind,omitempty"` // budget kind: main or worker
	TokenSHA256 string    `json:"token_sha256"`
	Mounts      []Mount   `json:"mounts"`
	Added       time.Time `json:"added"`
	// PolicyVersion is the version of keel's network policy the sandbox runs with.
	PolicyVersion int `json:"policy_version,omitempty"`
	// Features are what the sandbox was created with beyond its mounts, such as codex-etc.
	Features []string `json:"features,omitempty"`
}

type Registry struct {
	Sandboxes map[string]*Sandbox `json:"sandboxes"`
}

func brokerConfigPath() string {
	if p := os.Getenv("KEEL_BROKER_CONFIG"); p != "" {
		return p
	}
	return filepath.Join(home(), ".config", "keel", "broker.json")
}

func registryPath() string {
	if p := os.Getenv("KEEL_BROKER_REGISTRY"); p != "" {
		return p
	}
	return filepath.Join(home(), ".local", "state", "keel", "broker", "sandboxes.json")
}

func loadBrokerConfig() (*BrokerConfig, error) {
	c := &BrokerConfig{Listen: "127.0.0.1:7777", TailLines: 40}
	b, err := os.ReadFile(brokerConfigPath())
	if err != nil {
		return nil, fmt.Errorf("broker config: %w", err)
	}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("broker config %s: %w", brokerConfigPath(), err)
	}
	return c, nil
}

func loadRegistry() (*Registry, error) {
	r := &Registry{Sandboxes: map[string]*Sandbox{}}
	b, err := os.ReadFile(registryPath())
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, r); err != nil {
		return nil, err
	}
	if r.Sandboxes == nil {
		r.Sandboxes = map[string]*Sandbox{}
	}
	return r, nil
}

func saveRegistry(r *Registry) error {
	p := registryPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(r, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// ---- paths ----

// realPath makes p absolute (relative to cwd) and resolves symlinks. For a path
// that does not exist yet, the nearest existing parent is resolved.
func realPath(p, cwd string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	p = filepath.Clean(p)
	rest := ""
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func inside(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// mountOf returns the sandbox mount containing the real path p, or nil.
// With rw set, only read-write mounts count, and a deeper read-only mount
// makes the path read-only. The deepest mount wins.
func (sb *Sandbox) mountOf(p string, rw bool) *Mount {
	var best *Mount
	for i := range sb.Mounts {
		m := &sb.Mounts[i]
		if inside(p, realPath(m.Path, "/")) && (best == nil || len(m.Path) > len(best.Path)) {
			best = m
		}
	}
	if best == nil || (rw && !best.RW) {
		return nil
	}
	return best
}

func (sb *Sandbox) needPath(p, cwd string, rw bool, what string) (string, error) {
	r := realPath(p, cwd)
	if sb.mountOf(r, rw) == nil {
		access := "a mount"
		if rw {
			access = "a read-write mount"
		}
		return "", fmt.Errorf("%s %s is not inside %s of this sandbox", what, p, access)
	}
	return r, nil
}

// ---- plans ----

type Plan struct {
	Tool    string
	Path    string
	Args    []string
	Dir     string
	LogDir  string
	Lock    string
	Timeout time.Duration
	// Fn, when set, is done by the broker itself instead of running Path.
	Fn func() (string, error)
}

func optValue(a, name string) (string, bool) {
	if strings.HasPrefix(a, name+"=") {
		return a[len(name)+1:], true
	}
	return "", false
}

func planGradle(c *BrokerConfig, sb *Sandbox, args []string, cwd string) (*Plan, error) {
	t := c.Tools["gradle"]
	projectDir := cwd
	refused := []string{"-I", "--init-script", "-c", "--settings-file", "-b", "--build-file",
		"-g", "--gradle-user-home", "--project-cache-dir", "--include-build"}
	for i := 0; i < len(args); i++ {
		a := args[i]
		for _, r := range refused {
			if a == r || strings.HasPrefix(a, r+"=") || (len(r) == 2 && strings.HasPrefix(a, r) && !strings.HasPrefix(a, "--")) {
				return nil, fmt.Errorf("gradle option %s is not allowed", r)
			}
		}
		for _, name := range []string{"-p", "--project-dir"} {
			if v, ok := optValue(a, name); ok || a == name {
				if !ok {
					if i+1 >= len(args) {
						return nil, fmt.Errorf("%s needs a folder", name)
					}
					i++
					v = args[i]
				}
				r, err := sb.needPath(v, cwd, true, "project folder")
				if err != nil {
					return nil, err
				}
				projectDir = r
			}
		}
	}
	path := t.Path
	if path == "" {
		path = "gradle"
	}
	if info, err := os.Stat(filepath.Join(projectDir, "gradlew")); err == nil && !info.IsDir() {
		path = filepath.Join(projectDir, "gradlew")
	}
	return &Plan{Path: path, Args: args, Lock: "gradle:" + projectDir}, nil
}

// deviceHolder returns the holder of the device with the given adb serial.
func deviceHolder(t BrokerTool, adb, serial string) (string, error) {
	if t.Register == "" {
		return "", errors.New(`adb needs the device tool's "register" in the broker config`)
	}
	b, err := os.ReadFile(t.Register)
	if err != nil {
		return "", err
	}
	var reg struct {
		Devices []struct {
			ID     string  `json:"id"`
			Holder *string `json:"holder"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(b, &reg); err != nil {
		return "", fmt.Errorf("device register: %w", err)
	}
	ids := map[string]string{}
	for _, d := range reg.Devices {
		if d.Holder != nil {
			ids[d.ID] = *d.Holder
		}
	}
	if h, ok := ids[serial]; ok {
		return h, nil
	}
	// Phones are registered by name; find the name whose model has this serial.
	for name, model := range t.Phones {
		if h, ok := ids[name]; ok && phoneSerial(adb, model) == serial {
			return h, nil
		}
	}
	return "", nil
}

var phoneSerial = func(adb, model string) string {
	if adb == "" {
		adb = "adb"
	}
	out, err := exec.Command(adb, "devices", "-l").Output()
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) > 1 && strings.Contains(l, "model:"+model) {
			return f[0]
		}
	}
	return ""
}

func planAdb(c *BrokerConfig, sb *Sandbox, name string, args []string, cwd string) (*Plan, error) {
	serial, i := "", 0
	for ; i < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		switch args[i] {
		case "-s":
			if i+1 >= len(args) {
				return nil, errors.New("-s needs a serial")
			}
			i++
			serial = args[i]
		default:
			return nil, fmt.Errorf("adb option %s is not allowed; use -s <serial>", args[i])
		}
	}
	if i >= len(args) {
		return nil, errors.New("adb needs a command")
	}
	sub, rest := args[i], args[i+1:]
	allowed := map[string]bool{"devices": true, "shell": true, "exec-out": true, "logcat": true, "push": true, "pull": true,
		"forward": true, "reverse": true, "uninstall": true, "get-state": true, "get-serialno": true, "wait-for-device": true, "emu": true}
	switch {
	case sub == "install" || sub == "install-multiple":
		return nil, errors.New("install with: host device install <device> <apk>")
	case !allowed[sub]:
		return nil, fmt.Errorf("adb %s is not allowed", sub)
	}
	if sub != "devices" {
		if serial == "" {
			return nil, fmt.Errorf("adb %s needs -s <serial> of a device this sandbox has claimed (host device claim ...)", sub)
		}
		holder, err := deviceHolder(c.Tools["device"], c.Tools["adb"].Path, serial)
		if err != nil {
			return nil, err
		}
		if holder != name {
			return nil, fmt.Errorf("device %s is not claimed by this sandbox (%s); claim it first with: host device claim %s", serial, name, serial)
		}
	}
	var paths []string
	for _, a := range rest {
		if !strings.HasPrefix(a, "-") {
			paths = append(paths, a)
		}
	}
	switch sub {
	case "push": // local... remote
		for _, p := range paths[:max(len(paths)-1, 0)] {
			if _, err := sb.needPath(p, cwd, false, "file"); err != nil {
				return nil, err
			}
		}
	case "pull": // remote... [local]
		if len(paths) > 1 {
			if _, err := sb.needPath(paths[len(paths)-1], cwd, true, "target"); err != nil {
				return nil, err
			}
		}
	}
	return &Plan{Path: c.Tools["adb"].Path, Args: args}, nil
}

func planDevice(c *BrokerConfig, sb *Sandbox, name string, args []string, cwd string) (*Plan, error) {
	if len(args) == 0 {
		return nil, errors.New("device needs a command: claim, release, install, status")
	}
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--as" {
			if i+1 >= len(args) || args[i+1] != name {
				return nil, fmt.Errorf("device --as is always this sandbox (%s)", name)
			}
			i++
			continue
		}
		if v, ok := optValue(a, "--as"); ok {
			if v != name {
				return nil, fmt.Errorf("device --as is always this sandbox (%s)", name)
			}
			continue
		}
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, errors.New("device needs a command: claim, release, install, status")
	}
	switch out[0] {
	case "status":
	case "claim", "release":
		out = append(out, "--as", name)
	case "install":
		if len(out) != 3 {
			return nil, errors.New("usage: host device install <device> <apk>")
		}
		apk, err := sb.needPath(out[2], cwd, false, "apk")
		if err != nil {
			return nil, err
		}
		out[2] = apk
		out = append(out, "--as", name)
	default:
		return nil, fmt.Errorf("device %s is not allowed", out[0])
	}
	return &Plan{Path: c.Tools["device"].Path, Args: out}, nil
}

func planNmap(c *BrokerConfig, sb *Sandbox, p BrokerProfile, args []string, cwd string) (*Plan, error) {
	var ranges []*net.IPNet
	for _, t := range p.NmapTargets {
		_, n, err := net.ParseCIDR(t)
		if err != nil {
			ip := net.ParseIP(t)
			if ip == nil {
				return nil, fmt.Errorf("broker config: bad nmap target %q", t)
			}
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			n = &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}
		}
		ranges = append(ranges, n)
	}
	scans := map[string]bool{}
	for _, s := range p.NmapScans {
		scans[s] = true
	}
	flags := map[string]bool{"-Pn": true, "-n": true, "-v": true, "-vv": true, "-F": true, "--open": true, "--reason": true}
	valued := map[string]bool{"-p": true, "--top-ports": true, "--max-rate": true, "--min-rate": true,
		"--max-retries": true, "--host-timeout": true}
	outputs := map[string]bool{"-oN": true, "-oX": true, "-oG": true}
	targets := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case strings.HasPrefix(a, "-s"):
			if !scans[a] {
				return nil, fmt.Errorf("nmap scan type %s is not allowed (allowed: %s)", a, strings.Join(p.NmapScans, " "))
			}
		case flags[a]:
		case len(a) == 3 && strings.HasPrefix(a, "-T") && a[2] >= '0' && a[2] <= '5':
		case valued[a] || outputs[a]:
			if i+1 >= len(args) {
				return nil, fmt.Errorf("%s needs a value", a)
			}
			i++
			if outputs[a] {
				r, err := sb.needPath(args[i], cwd, true, "output file")
				if err != nil {
					return nil, err
				}
				args[i] = r
			}
		case strings.HasPrefix(a, "-"):
			return nil, fmt.Errorf("nmap option %s is not allowed", a)
		default:
			if !targetAllowed(a, ranges) {
				return nil, fmt.Errorf("nmap target %s is outside the allowed ranges (%s); targets must be IPs or CIDRs", a, strings.Join(p.NmapTargets, " "))
			}
			targets++
		}
	}
	if targets == 0 {
		return nil, errors.New("nmap needs a target")
	}
	return &Plan{Path: c.Tools["nmap"].Path, Args: args}, nil
}

// targetAllowed reports whether an IP or CIDR lies entirely within one of the ranges.
func targetAllowed(t string, ranges []*net.IPNet) bool {
	var first net.IP
	var ones, bits int
	if ip, n, err := net.ParseCIDR(t); err == nil {
		first = ip.Mask(n.Mask)
		ones, bits = n.Mask.Size()
	} else if ip := net.ParseIP(t); ip != nil {
		first, bits = ip, 32
		if ip.To4() == nil {
			bits = 128
		}
		ones = bits
	} else {
		return false
	}
	for _, r := range ranges {
		rOnes, rBits := r.Mask.Size()
		if rBits == bits && ones >= rOnes && r.Contains(first) {
			return true
		}
	}
	return false
}

// supportedTools have validators below; any other command is refused.
var supportedTools = []string{"gradle", "adb", "device", "nmap", "serve"}

// plan checks a command of a sandbox and returns what to run.
func plan(c *BrokerConfig, name string, sb *Sandbox, argv []string, cwd string) (*Plan, error) {
	if len(argv) == 0 {
		return nil, errors.New("no command")
	}
	prof, ok := c.Profiles[sb.Profile]
	if !ok {
		return nil, fmt.Errorf("profile %q is not in the broker config", sb.Profile)
	}
	tool := argv[0]
	if !contains(supportedTools, tool) {
		return nil, fmt.Errorf("the broker has no support for %s: every host command needs its own rules in the broker's code, "+
			"so adding it to a profile is not enough (supported: %s). Ask the user", tool, strings.Join(supportedTools, ", "))
	}
	if !contains(prof.Tools, tool) {
		return nil, fmt.Errorf("%s is not allowed for profile %s (allowed: %s); the user can add it to the profile in the broker config",
			tool, sb.Profile, strings.Join(prof.Tools, ", "))
	}
	t, ok := c.Tools[tool]
	if !ok {
		return nil, fmt.Errorf("tool %s is not configured in the broker config", tool)
	}
	if !filepath.IsAbs(cwd) {
		return nil, errors.New("the working folder must be absolute")
	}
	dir := realPath(cwd, "/")
	m := sb.mountOf(dir, true)
	if m == nil {
		return nil, fmt.Errorf("working folder %s is not inside a read-write mount of this sandbox", cwd)
	}
	args := append([]string(nil), argv[1:]...)
	var p *Plan
	var err error
	switch tool {
	case "gradle":
		p, err = planGradle(c, sb, args, dir)
	case "adb":
		p, err = planAdb(c, sb, name, args, dir)
	case "device":
		p, err = planDevice(c, sb, name, args, dir)
	case "nmap":
		p, err = planNmap(c, sb, prof, args, dir)
	case "serve":
		p, err = planServe(c, prof, name, args)
	default:
		return nil, fmt.Errorf("the broker has no rules for %s", tool)
	}
	if err != nil {
		return nil, err
	}
	p.Tool, p.Dir = tool, dir
	p.LogDir = filepath.Join(realPath(m.Path, "/"), ".keel", "logs")
	p.Timeout = time.Duration(t.TimeoutMin * float64(time.Minute))
	if p.Timeout <= 0 {
		p.Timeout = 30 * time.Minute
	}
	if p.Path == "" {
		p.Path = tool
	}
	return p, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ---- running ----

func (c *BrokerConfig) environ() []string {
	path := append([]string(nil), c.Path...)
	if runtime.GOOS == "darwin" {
		path = append(path, "/opt/homebrew/bin")
	}
	path = append(path, "/usr/local/bin", "/usr/bin", "/bin")
	env := []string{"PATH=" + strings.Join(path, ":"), "HOME=" + home(), "LANG=C.UTF-8", "TERM=dumb"}
	keys := make([]string, 0, len(c.Env))
	for k := range c.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+c.Env[k])
	}
	return env
}

func lookPath(c *BrokerConfig, p string) string {
	if strings.Contains(p, "/") {
		return p
	}
	for _, kv := range c.environ() {
		if dirs, ok := strings.CutPrefix(kv, "PATH="); ok {
			for _, d := range strings.Split(dirs, ":") {
				if info, err := os.Stat(filepath.Join(d, p)); err == nil && !info.IsDir() {
					return filepath.Join(d, p)
				}
			}
		}
	}
	return p
}

type event struct {
	Event   string `json:"event"`
	Log     string `json:"log,omitempty"`
	Code    int    `json:"code"`
	Tail    string `json:"tail,omitempty"`
	Message string `json:"message,omitempty"`
	Elapsed int    `json:"elapsed,omitempty"`
}

type ring struct {
	lines []string
	n     int
}

func (r *ring) add(l string) {
	if len(r.lines) < r.n {
		r.lines = append(r.lines, l)
		return
	}
	copy(r.lines, r.lines[1:])
	r.lines[len(r.lines)-1] = l
}

var locks sync.Map // lock key -> chan struct{} (size 1)

func run(ctx context.Context, c *BrokerConfig, name string, p *Plan, tail int, send func(event)) {
	if p.Lock != "" {
		l, _ := locks.LoadOrStore(p.Lock, make(chan struct{}, 1))
		ch := l.(chan struct{})
		select {
		case ch <- struct{}{}:
		default:
			send(event{Event: "wait", Message: "another build of this project is running; waiting"})
			select {
			case ch <- struct{}{}:
			case <-ctx.Done():
				return
			}
		}
		defer func() { <-ch }()
	}
	if err := os.MkdirAll(p.LogDir, 0o755); err != nil {
		send(event{Event: "error", Code: 1, Message: err.Error()})
		return
	}
	logPath := filepath.Join(p.LogDir, time.Now().Format("20060102-150405.000")+"-"+p.Tool+".log")
	logf, err := os.Create(logPath)
	if err != nil {
		send(event{Event: "error", Code: 1, Message: err.Error()})
		return
	}
	defer logf.Close()
	fmt.Fprintf(logf, "# sandbox %s, in %s\n# %s %s\n\n", name, p.Dir, p.Path, strings.Join(p.Args, " "))
	if p.Fn != nil {
		send(event{Event: "start", Log: logPath})
		out, err := p.Fn()
		code := 0
		if err != nil {
			out, code = err.Error(), 1
		}
		fmt.Fprintln(logf, out)
		send(event{Event: "exit", Code: code, Tail: out, Log: logPath})
		return
	}

	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()
	cmd := exec.Command(lookPath(c, p.Path), p.Args...)
	cmd.Dir, cmd.Env = p.Dir, c.environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	send(event{Event: "start", Log: logPath})
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(logf, "# "+err.Error())
		send(event{Event: "exit", Code: 127, Message: err.Error(), Log: logPath})
		return
	}
	r := &ring{n: tail}
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			fmt.Fprintln(logf, sc.Text())
			r.add(sc.Text())
		}
		io.Copy(io.Discard, pr)
		close(done)
	}()
	waited := make(chan error, 1)
	go func() { err := cmd.Wait(); pw.Close(); waited <- err }()
	start, tick := time.Now(), time.NewTicker(20*time.Second)
	defer tick.Stop()
	var werr error
	msg := ""
loop:
	for {
		select {
		case werr = <-waited:
			break loop
		case <-tick.C:
			send(event{Event: "alive", Elapsed: int(time.Since(start).Seconds())})
		case <-ctx.Done():
			syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			kill := time.AfterFunc(10*time.Second, func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
			werr = <-waited
			kill.Stop()
			msg = "stopped: the client went away"
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				msg = fmt.Sprintf("stopped after the time limit of %s", p.Timeout)
			}
			break loop
		}
	}
	<-done
	code := 0
	if werr != nil {
		code = 1
		var ee *exec.ExitError
		if errors.As(werr, &ee) && ee.ExitCode() >= 0 {
			code = ee.ExitCode()
		}
	}
	if msg != "" {
		fmt.Fprintln(logf, "# "+msg)
	}
	send(event{Event: "exit", Code: code, Tail: strings.Join(r.lines, "\n"), Log: logPath, Message: msg})
}

// ---- server ----

type runRequest struct {
	Argv []string `json:"argv"`
	Cwd  string   `json:"cwd"`
	Tail int      `json:"tail"`
}

func serveBroker() error {
	c, err := loadBrokerConfig()
	if err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return fmt.Errorf("listen %q: %w", c.Listen, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("listen %q: the broker listens on a loopback address only", c.Listen)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/run", handleRun)
	mux.HandleFunc("POST /v1/hook", handleHook)
	mux.HandleFunc("/v1/mcp/{route}", handleMCP)
	srv := &http.Server{Addr: c.Listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(os.Stderr, "keel broker: listening on %s\n", c.Listen)
	startMeasuring()
	go reapServesLoop()
	return srv.ListenAndServe()
}

func refuse(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(event{Event: "refused", Code: 126, Message: msg})
}

// caller returns the registered sandbox whose token the request carries.
func caller(req *http.Request) (string, *Sandbox, error) {
	reg, err := loadRegistry()
	if err != nil {
		return "", nil, err
	}
	token, _ := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	h := tokenHash(token)
	name, sb := "", (*Sandbox)(nil)
	for n, s := range reg.Sandboxes {
		if subtle.ConstantTimeCompare([]byte(h), []byte(s.TokenSHA256)) == 1 {
			name, sb = n, s
		}
	}
	if sb == nil || token == "" {
		return "", nil, errors.New("unknown sandbox token")
	}
	return name, sb, nil
}

// handleHook runs the token budget hook for a Claude Code session inside a sandbox.
// The budget state lives on the host, out of the agent's reach. The answer is the
// hook's own output (empty = allow); errors allow the call (fail open), like the host hook.
func handleHook(w http.ResponseWriter, req *http.Request) {
	name, sb, err := caller(req)
	if err != nil {
		w.WriteHeader(401)
		return
	}
	data, err := io.ReadAll(io.LimitReader(req.Body, 1<<20))
	if err != nil {
		return
	}
	var in HookInput
	if json.Unmarshal(data, &in) != nil || in.TranscriptPath == "" {
		return
	}
	// The transcript must be one of this sandbox's own: inside its mounts.
	if sb.mountOf(realPath(in.TranscriptPath, "/"), true) == nil {
		logRequest(name, []string{"hook", in.HookEventName}, "ignored: transcript outside the sandbox's mounts")
		return
	}
	// The session's own kind (KEEL_KIND in the sandbox) comes before the sandbox's.
	kind := req.Header.Get("X-Keel-Kind")
	if kind == "" {
		kind = sb.Kind
	}
	if kind == "" {
		kind = "main"
	}
	// The session's account (keel start --account) decides the budget calibration.
	accountDir := ""
	if name := req.Header.Get("X-Keel-Account"); name != "" {
		if s, err := loadAccounts(); err == nil && s.Accounts[name] != nil {
			accountDir = s.Accounts[name].ConfigDir
		}
	}
	var out strings.Builder
	// The session's Happier ID, accepted only when keel-claude registered it for this sandbox.
	happier := req.Header.Get("X-Keel-Happier")
	if happier != "" && !happierRegistered(name, happier) {
		logRequest(name, []string{"hook", in.HookEventName}, "ignored an unregistered Happier session ID")
		happier = ""
	}
	if err := runHookFrom(data, &out, kind, accountDir, happier); err != nil {
		logRequest(name, []string{"hook", in.HookEventName}, "error: "+err.Error())
		return
	}
	if out.Len() > 0 {
		logRequest(name, []string{"hook", in.HookEventName, in.ToolName}, "denied")
	} else if c, err := loadBrokerConfig(); err == nil && !c.NoRegulator {
		// The budget allowed the call: the regulator advises on shell commands.
		role := validRole(req.Header.Get("X-Keel-Role"))
		ctx := Context{Role: role}
		if role == roleObserve {
			ctx.Role = "" // judged as a main session would be
		}
		if g, err := loadGlobalRules(); err != nil {
			logRequest(name, []string{"hook", "regulator"}, "global rules ignored: "+err.Error())
		} else {
			ctx.Global = g
		}
		if in.Cwd != "" {
			if m := sb.mountOf(realPath(in.Cwd, "/"), false); m != nil {
				pr, err := loadProjectRules(realPath(m.Path, "/"))
				if err != nil {
					logRequest(name, []string{"hook", "regulator"}, "project rules ignored: "+err.Error())
				}
				ctx.Project = pr
			}
		}
		if r := regulatorHook(in, ctx); r != "" && role == roleObserve {
			recordObserved(name, in, r)
		} else if r != "" {
			out.WriteString(r)
			var d struct {
				H struct {
					D string `json:"permissionDecision"`
				} `json:"hookSpecificOutput"`
			}
			if json.Unmarshal([]byte(r), &d) == nil && d.H.D != "allow" {
				logRequest(name, []string{"hook", "regulator", d.H.D}, "regulator")
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, out.String())
}

// recordObserved appends what the regulator would have told an observed agent to
// ~/.local/share/keel/observe/<sandbox>.jsonl. The agent is told nothing.
func recordObserved(name string, in HookInput, answer string) {
	var d struct {
		H struct {
			D string `json:"permissionDecision"`
			R string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if json.Unmarshal([]byte(answer), &d) != nil {
		return
	}
	var ti struct {
		Command string `json:"command"`
	}
	json.Unmarshal(in.ToolInput, &ti)
	dir := filepath.Join(keelDataDir(), "observe")
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	line, _ := json.Marshal(map[string]string{"ts": time.Now().Format(time.RFC3339), "decision": d.H.D,
		"reason": d.H.R, "command": ti.Command, "cwd": in.Cwd})
	f, err := os.OpenFile(filepath.Join(dir, name+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	f.Write(append(line, '\n'))
}

func handleRun(w http.ResponseWriter, req *http.Request) {
	// Config and registry are read per request, so changes apply without a restart.
	c, err := loadBrokerConfig()
	if err != nil {
		refuse(w, 500, err.Error())
		return
	}
	name, sb, err := caller(req)
	if err != nil {
		refuse(w, 401, err.Error())
		return
	}
	var r runRequest
	if err := json.NewDecoder(io.LimitReader(req.Body, 1<<20)).Decode(&r); err != nil {
		refuse(w, 400, "bad request: "+err.Error())
		return
	}
	p, err := plan(c, name, sb, r.Argv, r.Cwd)
	if err != nil {
		logRequest(name, r.Argv, "refused: "+err.Error())
		refuse(w, 403, err.Error())
		return
	}
	tail := r.Tail
	if tail <= 0 {
		tail = c.TailLines
	}
	tail = min(tail, 1000)
	logRequest(name, r.Argv, "run")
	w.Header().Set("Content-Type", "application/x-ndjson")
	fl, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	var mu sync.Mutex
	send := func(e event) {
		mu.Lock()
		defer mu.Unlock()
		enc.Encode(e)
		if fl != nil {
			fl.Flush()
		}
	}
	run(req.Context(), c, name, p, tail, send)
}

func logRequest(name string, argv []string, result string) {
	fmt.Fprintf(os.Stderr, "%s %s: %q %s\n", time.Now().Format(time.RFC3339), name, argv, result)
}

// ---- commands ----

func brokerAdd(args []string) error {
	if len(args) < 1 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: keel broker add <sandbox> --profile <p> --mount <path>[:ro] ...")
	}
	name, sb := args[0], &Sandbox{Added: time.Now()}
	for i := 1; i < len(args); i++ {
		if i+1 >= len(args) {
			return fmt.Errorf("%s needs a value", args[i])
		}
		switch args[i] {
		case "--profile":
			sb.Profile = args[i+1]
		case "--kind":
			sb.Kind = args[i+1]
		case "--mount":
			path, rw := args[i+1], true
			if p, ok := strings.CutSuffix(path, ":ro"); ok {
				path, rw = p, false
			}
			path, _ = strings.CutSuffix(path, ":rw")
			abs, err := filepath.Abs(path)
			if err != nil {
				return err
			}
			sb.Mounts = append(sb.Mounts, Mount{Path: abs, RW: rw})
		default:
			return fmt.Errorf("unknown option %s", args[i])
		}
		i++
	}
	if sb.Profile == "" || len(sb.Mounts) == 0 {
		return errors.New("add needs --profile and at least one --mount")
	}
	c, err := loadBrokerConfig()
	if err != nil {
		return err
	}
	if _, ok := c.Profiles[sb.Profile]; !ok {
		return fmt.Errorf("profile %q is not in the broker config", sb.Profile)
	}
	reg, err := loadRegistry()
	if err != nil {
		return err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	token := hex.EncodeToString(b)
	sb.TokenSHA256 = tokenHash(token)
	reg.Sandboxes[name] = sb
	if err := saveRegistry(reg); err != nil {
		return err
	}
	fmt.Println(token)
	return nil
}

// registerSandbox registers (or re-registers) a sandbox and returns its new token.
func registerSandbox(name, profile, kind string, mounts []Mount, features []string) (string, error) {
	reg, err := loadRegistry()
	if err != nil {
		return "", err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	reg.Sandboxes[name] = &Sandbox{Profile: profile, Kind: kind, Mounts: mounts, Added: time.Now(), TokenSHA256: tokenHash(token), PolicyVersion: policyVersion, Features: features}
	return token, saveRegistry(reg)
}

func brokerRemove(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: keel broker remove <sandbox>")
	}
	reg, err := loadRegistry()
	if err != nil {
		return err
	}
	if _, ok := reg.Sandboxes[args[0]]; !ok {
		return fmt.Errorf("no sandbox %q", args[0])
	}
	delete(reg.Sandboxes, args[0])
	if err := saveRegistry(reg); err != nil {
		return err
	}
	stopServes(args[0])
	return nil
}

func brokerList() error {
	reg, err := loadRegistry()
	if err != nil {
		return err
	}
	names := make([]string, 0, len(reg.Sandboxes))
	for n := range reg.Sandboxes {
		names = append(names, n)
	}
	sort.Strings(names)
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SANDBOX\tPROFILE\tADDED\tMOUNTS")
	for _, n := range names {
		s := reg.Sandboxes[n]
		var ms []string
		for _, m := range s.Mounts {
			acc := "ro"
			if m.RW {
				acc = "rw"
			}
			ms = append(ms, tilde(m.Path)+":"+acc)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", n, s.Profile, s.Added.Format("2006-01-02 15:04"), strings.Join(ms, " "))
	}
	return w.Flush()
}

func brokerCheck(args []string) error {
	usage := errors.New("usage: keel broker check <sandbox> [--cwd <dir>] -- <tool> <args>...")
	if len(args) < 3 {
		return usage
	}
	name, cwd, rest := args[0], "", args[1:]
	if rest[0] == "--cwd" && len(rest) > 1 {
		cwd, rest = rest[1], rest[2:]
	}
	if len(rest) < 2 || rest[0] != "--" {
		return usage
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	cwd, _ = filepath.Abs(cwd)
	c, err := loadBrokerConfig()
	if err != nil {
		return err
	}
	reg, err := loadRegistry()
	if err != nil {
		return err
	}
	sb, ok := reg.Sandboxes[name]
	if !ok {
		return fmt.Errorf("no sandbox %q (see keel broker list)", name)
	}
	p, err := plan(c, name, sb, rest[1:], cwd)
	if err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	if p.Fn != nil {
		fmt.Printf("allowed: %s %s, done by the broker itself\n", p.Tool, strings.Join(p.Args, " "))
		return nil
	}
	fmt.Printf("allowed: %s %s\n  in %s, time limit %s, log in %s\n", lookPath(c, p.Path), strings.Join(p.Args, " "), p.Dir, p.Timeout, p.LogDir)
	return nil
}

func broker(args []string) error {
	if len(args) == 0 || isHelp(args[0]) {
		fmt.Printf(brokerHelp, tilde(brokerConfigPath()), tilde(registryPath()))
		return nil
	}
	switch args[0] {
	case "init":
		return brokerInit(args[1:])
	case "install":
		return brokerInstall(args[1:])
	case "uninstall":
		return brokerUninstall(args[1:])
	case "status":
		return brokerStatus(args[1:])
	case "serve":
		return serveBroker()
	case "add":
		return brokerAdd(args[1:])
	case "remove":
		return brokerRemove(args[1:])
	case "list":
		return brokerList()
	case "check":
		return brokerCheck(args[1:])
	}
	return fmt.Errorf("unknown broker command %q (see keel broker --help)", args[0])
}
