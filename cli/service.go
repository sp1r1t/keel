package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

// ---- keel broker init ----

func firstExisting(paths ...string) string {
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func which(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

// defaultSubnet returns the IPv4 network of the interface that carries the default route.
func defaultSubnet() string {
	conn, err := net.Dial("udp", "192.0.2.1:9") // no packet is sent
	if err != nil {
		return ""
	}
	local := conn.LocalAddr().(*net.UDPAddr).IP
	conn.Close()
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(local) {
				return (&net.IPNet{IP: n.IP.Mask(n.Mask), Mask: n.Mask}).String()
			}
		}
	}
	return ""
}

// detectBrokerConfig builds a config from the tools found on this machine.
func detectBrokerConfig() (*BrokerConfig, []string) {
	h := home()
	var notes []string
	c := &BrokerConfig{Listen: "127.0.0.1:7777", TailLines: 40, Env: map[string]string{},
		Tools: map[string]BrokerTool{}, Profiles: map[string]BrokerProfile{}}

	javaHome := os.Getenv("JAVA_HOME")
	if javaHome == "" {
		javaHome = firstExisting(filepath.Join(h, ".sdkman/candidates/java/current"))
	}
	if javaHome == "" && runtime.GOOS == "darwin" {
		if out, err := exec.Command("/usr/libexec/java_home").Output(); err == nil {
			javaHome = strings.TrimSpace(string(out))
		}
	}
	if javaHome != "" {
		if r, err := filepath.EvalSymlinks(javaHome); err == nil && !strings.Contains(javaHome, "/current") {
			javaHome = r
		}
		c.Env["JAVA_HOME"] = javaHome
		c.Path = append(c.Path, filepath.Join(javaHome, "bin"))
	} else {
		notes = append(notes, "no Java found: set env.JAVA_HOME for Gradle builds")
	}

	sdk := firstExisting(os.Getenv("ANDROID_HOME"), os.Getenv("ANDROID_SDK_ROOT"),
		filepath.Join(h, "Android/Sdk"), filepath.Join(h, "Library/Android/sdk"))
	adb := ""
	if sdk != "" {
		c.Env["ANDROID_HOME"], c.Env["ANDROID_SDK_ROOT"] = sdk, sdk
		c.Path = append(c.Path, filepath.Join(sdk, "platform-tools"))
		adb = firstExisting(filepath.Join(sdk, "platform-tools", "adb"))
	} else {
		notes = append(notes, "no Android SDK found: set env.ANDROID_HOME")
	}
	if adb == "" {
		adb = which("adb")
	}

	var android []string
	c.Tools["gradle"] = BrokerTool{Path: firstNonEmpty(which("gradle"), "gradle"), TimeoutMin: 30}
	android = append(android, "gradle")
	if adb != "" {
		c.Tools["adb"] = BrokerTool{Path: adb, TimeoutMin: 10}
	} else {
		notes = append(notes, "no adb found: adb is left out")
	}
	if dev := firstExisting(filepath.Join(h, ".suave-development/device")); dev != "" {
		t := BrokerTool{Path: dev, TimeoutMin: 5, Register: filepath.Join(filepath.Dir(dev), "devices.json"), Phones: map[string]string{}}
		if b, err := os.ReadFile(dev); err == nil {
			for _, m := range regexp.MustCompile(`([\w-]+)\) model=(\w+)`).FindAllStringSubmatch(string(b), -1) {
				t.Phones[m[1]] = m[2]
			}
		}
		c.Tools["device"] = t
		if adb != "" {
			android = append(android, "adb")
		}
		android = append(android, "device")
	} else if adb != "" {
		notes = append(notes, "no device script found: adb needs device claims, so it is left out of the android profile")
	}
	if osh := which("openshell"); osh != "" {
		c.Tools["serve"] = BrokerTool{Path: osh, TimeoutMin: 72 * 60}
		android = append(android, "serve")
		notes = append(notes, `serve forwards to the host's loopback only; set "serve_lan": true in a profile to open its servers from a phone on the LAN`)
	}
	c.Profiles["android"] = BrokerProfile{Tools: android}

	if nmap := which("nmap"); nmap != "" {
		c.Tools["nmap"] = BrokerTool{Path: nmap, TimeoutMin: 30}
		subnet := defaultSubnet()
		var targets []string
		if subnet != "" {
			targets = []string{subnet}
		}
		c.Profiles["recon"] = BrokerProfile{Tools: []string{"nmap"}, NmapTargets: targets, NmapScans: []string{"-sn", "-sT", "-sV"}}
		if subnet == "" {
			notes = append(notes, "no local network found: profiles.recon.nmap_targets is empty, so nmap refuses every target")
		}
	} else {
		notes = append(notes, "no nmap found: the recon profile is left out")
	}
	return c, notes
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func brokerInit(args []string) error {
	force, show := false, false
	for _, a := range args {
		switch a {
		case "--force":
			force = true
		case "--print":
			show = true
		default:
			return fmt.Errorf("unknown option %s (see keel broker --help)", a)
		}
	}
	c, notes := detectBrokerConfig()
	b, _ := json.MarshalIndent(c, "", "  ")
	b = append(b, '\n')
	if show {
		os.Stdout.Write(b)
		return nil
	}
	p := brokerConfigPath()
	if _, err := os.Stat(p); err == nil && !force {
		return fmt.Errorf("%s exists; keel broker init --force replaces it (keel broker init --print shows the new one)", tilde(p))
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s:\n%s", tilde(p), b)
	for _, n := range notes {
		fmt.Println("note:", n)
	}
	return nil
}

// ---- keel broker install / uninstall ----

const systemdUnit = `[Unit]
Description=Keel host broker: allowlisted host commands for sandboxes

[Service]
ExecStart=%s broker serve
Restart=on-failure
RestartSec=2

[Install]
WantedBy=default.target
`

const launchdPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>%s</string>
	<key>ProgramArguments</key>
	<array><string>%s</string><string>broker</string><string>serve</string></array>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
	<key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`

const launchdLabel = "sh.keel.broker"

func servicePaths() (unit, logHint string) {
	h := home()
	if runtime.GOOS == "darwin" {
		return filepath.Join(h, "Library/LaunchAgents", launchdLabel+".plist"), filepath.Join(h, "Library/Logs/keel-broker.log")
	}
	return filepath.Join(h, ".config/systemd/user/keel-broker.service"), "journalctl --user -u keel-broker"
}

func runCmd(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func brokerInstall(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unknown option %s (see keel broker --help)", args[0])
	}
	c, err := loadBrokerConfig()
	if err != nil {
		return fmt.Errorf("%w (create it first with: keel broker init)", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if strings.HasPrefix(exe, os.TempDir()) || strings.Contains(exe, "/go-build") {
		return fmt.Errorf("%s is a temporary build; install keel first (go build -o ~/.local/bin/keel .)", exe)
	}
	unit, logs := servicePaths()
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "linux":
		if err := os.WriteFile(unit, []byte(fmt.Sprintf(systemdUnit, exe)), 0o644); err != nil {
			return err
		}
		if err := runCmd("systemctl", "--user", "daemon-reload"); err != nil {
			return err
		}
		if err := runCmd("systemctl", "--user", "enable", "keel-broker"); err != nil {
			return err
		}
		if err := runCmd("systemctl", "--user", "restart", "keel-broker"); err != nil {
			return err
		}
	case "darwin":
		if err := os.MkdirAll(filepath.Dir(logs), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(unit, []byte(fmt.Sprintf(launchdPlist, launchdLabel, exe, logs)), 0o644); err != nil {
			return err
		}
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		_ = runCmd("launchctl", "bootout", domain+"/"+launchdLabel)
		var err error
		for i := 0; i < 10; i++ { // bootout finishes asynchronously
			if err = runCmd("launchctl", "bootstrap", domain, unit); err == nil {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("no service support for %s", runtime.GOOS)
	}
	// Wait until the broker accepts connections.
	for i := 0; i < 20; i++ {
		if conn, err := net.DialTimeout("tcp", c.Listen, 500*time.Millisecond); err == nil {
			conn.Close()
			fmt.Printf("installed %s\nthe broker runs %s broker serve and listens on %s\nlogs: %s\n", tilde(unit), tilde(exe), c.Listen, tilde(logs))
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("installed %s, but the broker does not listen on %s; see %s", tilde(unit), c.Listen, tilde(logs))
}

func brokerUninstall(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unknown option %s (see keel broker --help)", args[0])
	}
	unit, _ := servicePaths()
	switch runtime.GOOS {
	case "linux":
		if err := runCmd("systemctl", "--user", "disable", "--now", "keel-broker"); err != nil && !errors.Is(err, os.ErrNotExist) {
			if _, statErr := os.Stat(unit); statErr == nil {
				return err
			}
		}
		os.Remove(unit)
		_ = runCmd("systemctl", "--user", "daemon-reload")
	case "darwin":
		_ = runCmd("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), launchdLabel))
		os.Remove(unit)
	default:
		return fmt.Errorf("no service support for %s", runtime.GOOS)
	}
	fmt.Printf("removed the broker service (%s); config and registry are kept\n", tilde(unit))
	return nil
}

// ---- keel broker status ----

type serviceState struct {
	installed, enabled, running bool
	pid                         string
	detail                      string
}

func serviceStatus(unit string) serviceState {
	var s serviceState
	if _, err := os.Stat(unit); err == nil {
		s.installed = true
	}
	switch runtime.GOOS {
	case "linux":
		out, _ := exec.Command("systemctl", "--user", "show", "keel-broker", "-p", "ActiveState,UnitFileState,MainPID,SubState").Output()
		props := map[string]string{}
		for _, l := range strings.Split(string(out), "\n") {
			if k, v, ok := strings.Cut(l, "="); ok {
				props[k] = v
			}
		}
		s.enabled = props["UnitFileState"] == "enabled"
		s.running = props["ActiveState"] == "active"
		if props["MainPID"] != "0" {
			s.pid = props["MainPID"]
		}
		s.detail = props["ActiveState"] + " (" + props["SubState"] + ")"
	case "darwin":
		out, err := exec.Command("launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), launchdLabel)).Output()
		if err != nil {
			s.detail = "not loaded"
			return s
		}
		s.enabled = true // a loaded agent with RunAtLoad starts at login
		for _, l := range strings.Split(string(out), "\n") {
			l = strings.TrimSpace(l)
			if v, ok := strings.CutPrefix(l, "state = "); ok && s.detail == "" {
				s.detail, s.running = v, v == "running"
			}
			if v, ok := strings.CutPrefix(l, "pid = "); ok && s.pid == "" {
				s.pid = v
			}
		}
	}
	return s
}

// processStart returns when a process started (ps works the same on Linux and macOS).
func processStart(pid string) (time.Time, bool) {
	out, err := exec.Command("ps", "-o", "lstart=", "-p", pid).Output()
	if err != nil {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("Mon Jan _2 15:04:05 2006", strings.Join(strings.Fields(string(out)), " "), time.Local)
	if err != nil {
		t, err = time.ParseInLocation("Mon Jan 2 15:04:05 2006", strings.Join(strings.Fields(string(out)), " "), time.Local)
	}
	return t, err == nil
}

func recentLog(lines int) []string {
	var out []byte
	switch runtime.GOOS {
	case "linux":
		out, _ = exec.Command("journalctl", "--user", "-u", "keel-broker", "--no-pager", "-o", "cat", "-n", fmt.Sprint(lines)).Output()
	case "darwin":
		_, logs := servicePaths()
		out, _ = exec.Command("tail", "-n", fmt.Sprint(lines), logs).Output()
	}
	var res []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l != "" {
			res = append(res, l)
		}
	}
	return res
}

func brokerStatus(args []string) error {
	logLines := 5
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--logs", "-n":
			if i+1 >= len(args) {
				return fmt.Errorf("%s needs a number", args[i])
			}
			if _, err := fmt.Sscan(args[i+1], &logLines); err != nil {
				return fmt.Errorf("%s needs a number", args[i])
			}
			i++
		default:
			return fmt.Errorf("unknown option %s (see keel broker --help)", args[i])
		}
	}
	up := true
	yes := func(b bool, y, n string) string {
		if b {
			return y
		}
		return n
	}

	c, cerr := loadBrokerConfig()
	if cerr != nil {
		fmt.Printf("config:     %v\n            create it with: keel broker init\n", cerr)
		up = false
	} else {
		fmt.Printf("config:     %s\n", tilde(brokerConfigPath()))
	}

	unit, _ := servicePaths()
	s := serviceStatus(unit)
	switch {
	case !s.installed:
		fmt.Println("service:    not installed (keel broker install)")
		up = false
	default:
		fmt.Printf("service:    %s, %s, %s\n", tilde(unit), yes(s.enabled, "starts at login", "does not start at login"), s.detail)
		if !s.running {
			up = false
		}
	}
	if s.pid != "" {
		line := "process:    pid " + s.pid
		if started, ok := processStart(s.pid); ok {
			line += ", running since " + started.Format("2006-01-02 15:04")
			if exe, err := os.Executable(); err == nil {
				if exe, err = filepath.EvalSymlinks(exe); err == nil {
					if info, err := os.Stat(exe); err == nil && info.ModTime().After(started.Add(time.Second)) { // start times are whole seconds
						line += "\n            keel was rebuilt since; keel broker install restarts it with the new binary"
					}
				}
			}
		}
		fmt.Println(line)
	}

	if c != nil {
		conn, err := net.DialTimeout("tcp", c.Listen, time.Second)
		if err == nil {
			conn.Close()
		}
		fmt.Printf("listening:  %s, %s\n", c.Listen, yes(err == nil, "answers", "no answer"))
		if err != nil {
			up = false
		}
		names := make([]string, 0, len(c.Profiles))
		for n := range c.Profiles {
			names = append(names, n)
		}
		sortStrings(names)
		fmt.Println("profiles:")
		for _, n := range names {
			p := c.Profiles[n]
			extra := ""
			if contains(p.Tools, "nmap") {
				extra = fmt.Sprintf(" (targets %s; scans %s)", strings.Join(p.NmapTargets, " "), strings.Join(p.NmapScans, " "))
			}
			if contains(p.Tools, "serve") && p.ServeLAN {
				extra += " (serve on the LAN)"
			}
			fmt.Printf("  %-10s  %s%s\n", n, strings.Join(p.Tools, ", "), extra)
		}
		if lines := serveLines(); len(lines) > 0 {
			fmt.Println("serving:")
			for _, l := range lines {
				fmt.Println(l)
			}
		}
	}

	if reg, err := loadRegistry(); err != nil {
		fmt.Printf("sandboxes:  %v\n", err)
	} else {
		names := make([]string, 0, len(reg.Sandboxes))
		for n := range reg.Sandboxes {
			names = append(names, n+" ("+reg.Sandboxes[n].Profile+")")
		}
		sortStrings(names)
		if len(names) == 0 {
			fmt.Println("sandboxes:  none registered (keel broker add)")
		} else {
			fmt.Printf("sandboxes:  %s\n", strings.Join(names, ", "))
		}
	}

	if logLines > 0 && s.installed {
		if l := recentLog(logLines); len(l) > 0 {
			fmt.Println("log:")
			for _, line := range l {
				fmt.Println("  " + line)
			}
		}
	}
	if !up {
		os.Exit(3)
	}
	return nil
}

func sortStrings(s []string) { sort.Strings(s) }
