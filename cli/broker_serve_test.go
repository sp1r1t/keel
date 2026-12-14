package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// serveSetup fakes openshell and the device script; both append their arguments to calls.log.
// The fake openshell lists every forward it was asked to start as running.
func serveSetup(t *testing.T, withDevice bool) (*BrokerConfig, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	fake := `#!/bin/sh
echo "$(basename "$0") $*" >> ` + log + `
case "$1 $2" in
  "forward list") echo "WORKSPACE SANDBOX BIND PORT PID STATUS"
    grep '^openshell forward start' ` + log + ` | while read -r _ _ _ addr sb _; do echo "default $sb x ${addr##*:} 1 running"; done ;;
  "port claim") echo 8814 ;;
  "forward start") sleep 30 & ;; # like ssh, a background process that keeps the output open
  "sandbox get") echo "Phase: Ready" ;;
esac
`
	for _, n := range []string{"openshell", "device"} {
		os.WriteFile(filepath.Join(dir, n), []byte(fake), 0o755)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("KEEL_BROKER_REGISTRY", filepath.Join(dir, "sandboxes.json"))
	c := &BrokerConfig{
		Tools: map[string]BrokerTool{"serve": {Path: filepath.Join(dir, "openshell"), Bind: "10.0.0.5"}},
		Profiles: map[string]BrokerProfile{
			"lan":   {Tools: []string{"serve"}, ServeLAN: true},
			"local": {Tools: []string{"serve"}},
			"none":  {Tools: []string{"gradle"}},
		},
	}
	if withDevice {
		c.Tools["device"] = BrokerTool{Path: filepath.Join(dir, "device")}
	}
	reg := &Registry{Sandboxes: map[string]*Sandbox{}}
	for _, n := range []string{"sb1", "sb2"} {
		reg.Sandboxes[n] = &Sandbox{Profile: "lan", Mounts: []Mount{{Path: dir, RW: true}}}
	}
	if err := saveRegistry(reg); err != nil {
		t.Fatal(err)
	}
	return c, log
}

func calls(t *testing.T, log string) string {
	b, _ := os.ReadFile(log)
	return string(b)
}

func doServe(t *testing.T, c *BrokerConfig, name, profile, sub string) (string, error) {
	t.Helper()
	p, err := planServe(c, c.Profiles[profile], name, []string{sub})
	if err != nil {
		return "", err
	}
	return p.Fn()
}

func TestServeStartStopLAN(t *testing.T) {
	c, log := serveSetup(t, true)
	began := time.Now()
	out, err := doServe(t, c, "sb1", "lan", "start")
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(began); d > 10*time.Second {
		t.Errorf("start waited %s for the forward's background process", d)
	}
	if !strings.Contains(out, "http://10.0.0.5:8814/") || !strings.Contains(out, "127.0.0.1:8814") {
		t.Errorf("start told the agent:\n%s", out)
	}
	got := calls(t, log)
	for _, want := range []string{"device port claim --as sb1-serve", "openshell forward start 10.0.0.5:8814 sb1 --background"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing call %q in:\n%s", want, got)
		}
	}
	// A second start keeps the one forward.
	out, err = doServe(t, c, "sb1", "lan", "start")
	if err != nil || !strings.Contains(out, "already has a forward") {
		t.Errorf("second start: %v\n%s", err, out)
	}
	if n := strings.Count(calls(t, log), "forward start"); n != 1 {
		t.Errorf("forward started %d times", n)
	}
	if out, _ := doServe(t, c, "sb2", "lan", "list"); !strings.Contains(out, "no forward") {
		t.Errorf("another sandbox sees the forward:\n%s", out)
	}
	out, err = doServe(t, c, "sb1", "lan", "stop")
	if err != nil || !strings.Contains(out, "Stopped the forward of port 8814") {
		t.Errorf("stop: %v\n%s", err, out)
	}
	got = calls(t, log)
	for _, want := range []string{"openshell forward stop 8814 sb1", "device port release --as sb1-serve --port 8814"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing call %q in:\n%s", want, got)
		}
	}
	if out, _ := doServe(t, c, "sb1", "lan", "list"); !strings.Contains(out, "no forward") {
		t.Errorf("forward left after stop:\n%s", out)
	}
}

func TestServeLoopbackWithoutDevice(t *testing.T) {
	c, log := serveSetup(t, false)
	out, err := doServe(t, c, "sb1", "local", "start")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "http://127.0.0.1:88") || !strings.Contains(out, "on the host only") {
		t.Errorf("start told the agent:\n%s", out)
	}
	if got := calls(t, log); !strings.Contains(got, "openshell forward start 127.0.0.1:88") || strings.Contains(got, "device") {
		t.Errorf("calls:\n%s", got)
	}
}

func TestServeRefusals(t *testing.T) {
	c, _ := serveSetup(t, true)
	sb := &Sandbox{Profile: "none", Mounts: []Mount{{Path: "/", RW: true}}}
	if _, err := plan(c, "sb1", sb, []string{"serve", "start"}, "/"); err == nil || !strings.Contains(err.Error(), "not allowed for profile") {
		t.Errorf("serve outside the profile: %v", err)
	}
	for _, args := range [][]string{nil, {"start", "8080"}, {"open"}} {
		if _, err := planServe(c, c.Profiles["lan"], "sb1", args); err == nil {
			t.Errorf("serve %v was allowed", args)
		}
	}
	if _, _, err := servePorts(BrokerTool{Ports: "80-90"}); err == nil {
		t.Error("ports below 1024 were allowed")
	}
}

func TestServeReap(t *testing.T) {
	c, log := serveSetup(t, true)
	list := []serveEntry{
		{Sandbox: "sb1", Port: 8801, Bind: "127.0.0.1", Expires: time.Now().Add(-time.Minute)},
		{Sandbox: "gone", Port: 8802, Bind: "127.0.0.1", Expires: time.Now().Add(time.Hour)},
		{Sandbox: "sb2", Port: 8803, Bind: "127.0.0.1", Expires: time.Now().Add(time.Hour)},
	}
	kept := reapServes(c, list)
	if len(kept) != 0 {
		t.Fatalf("kept %+v", kept)
	}
	// A forward that died while its port is still claimed is started again.
	list = []serveEntry{{Sandbox: "sb2", Port: 8814, Bind: "127.0.0.1", Expires: time.Now().Add(time.Hour)}}
	kept = reapServes(c, list)
	if len(kept) != 1 || kept[0].Sandbox != "sb2" {
		t.Fatalf("kept %+v", kept)
	}
	got := calls(t, log)
	// sb2's port 8803 was released meanwhile (the claim gives 8814): its forward ends.
	for _, want := range []string{"forward stop 8801 sb1", "forward stop 8802 gone", "forward stop 8803 sb2",
		"device port release --as sb2-serve --port 8814", "forward start 127.0.0.1:8814 sb2"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing call %q in:\n%s", want, got)
		}
	}
}

func TestStopServesOnRemove(t *testing.T) {
	c, log := serveSetup(t, true)
	cfg := filepath.Join(t.TempDir(), "broker.json")
	os.WriteFile(cfg, []byte(`{"tools":{"serve":{"path":"`+c.Tools["serve"].Path+`"},"device":{"path":"`+c.Tools["device"].Path+`"}}}`), 0o644)
	t.Setenv("KEEL_BROKER_CONFIG", cfg)
	if _, err := doServe(t, c, "sb1", "lan", "start"); err != nil {
		t.Fatal(err)
	}
	if err := brokerRemove([]string{"sb1"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(calls(t, log), "forward stop 8814 sb1") {
		t.Errorf("remove left the forward:\n%s", calls(t, log))
	}
}
