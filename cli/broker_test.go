package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testSetup(t *testing.T) (*BrokerConfig, *Sandbox, string) {
	t.Helper()
	root := t.TempDir()
	root, _ = filepath.EvalSymlinks(root)
	for _, d := range []string{"proj/app", "proj/vendor", "ro", "outside"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	os.WriteFile(filepath.Join(root, "proj/gradlew"), []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(root, "ro/app.apk"), []byte("apk"), 0o644)
	os.WriteFile(filepath.Join(root, "outside/x.apk"), []byte("apk"), 0o644)
	os.Symlink(filepath.Join(root, "outside"), filepath.Join(root, "proj/escape"))
	reg := filepath.Join(root, "devices.json")
	os.WriteFile(reg, []byte(`{"devices":[
		{"id":"emulator-5554","holder":"sb1"},
		{"id":"emulator-5556","holder":"other"},
		{"id":"serenity-8","holder":"sb1"}]}`), 0o644)
	phoneSerial = func(adb, model string) string {
		if model == "SM_F776B" {
			return "R5CX1234"
		}
		return ""
	}
	c := &BrokerConfig{
		Tools: map[string]BrokerTool{
			"gradle": {Path: "gradle"}, "adb": {Path: "adb"}, "nmap": {Path: "nmap"},
			"device": {Path: "device", Register: reg, Phones: map[string]string{"serenity-8": "SM_F776B"}},
		},
		Profiles: map[string]BrokerProfile{
			"android": {Tools: []string{"gradle", "adb", "device"}},
			"recon":   {Tools: []string{"nmap"}, NmapTargets: []string{"10.37.0.0/24"}, NmapScans: []string{"-sn", "-sT"}},
		},
	}
	sb := &Sandbox{Profile: "android", Mounts: []Mount{
		{Path: filepath.Join(root, "proj"), RW: true},
		{Path: filepath.Join(root, "proj/vendor"), RW: false},
		{Path: filepath.Join(root, "ro"), RW: false},
	}}
	return c, sb, root
}

func TestPlan(t *testing.T) {
	c, sb, root := testSetup(t)
	proj := filepath.Join(root, "proj")
	recon := &Sandbox{Profile: "recon", Mounts: sb.Mounts}
	cases := []struct {
		sb      *Sandbox
		cwd     string
		argv    string
		refused string // "" = allowed
	}{
		{sb, proj, "gradle :app:assembleDebug", ""},
		{sb, proj + "/app", "gradle -p .. build", ""},
		{sb, proj, "gradle --init-script /tmp/x.gradle build", "--init-script"},
		{sb, proj, "gradle -I/tmp/x.gradle build", "-I"},
		{sb, proj, "gradle --gradle-user-home=/tmp build", "--gradle-user-home"},
		{sb, proj, "gradle -p " + root + "/outside build", "not inside a read-write mount"},
		{sb, proj, "gradle -p escape build", "not inside a read-write mount"},
		{sb, root + "/outside", "gradle build", "working folder"},
		{sb, root + "/ro", "gradle build", "working folder"},
		{sb, proj + "/vendor", "gradle build", "working folder"},
		{sb, proj + "/escape", "gradle build", "working folder"},
		{sb, proj, "nmap 10.37.0.1", "not allowed for profile android"},
		{sb, proj, "bash -c id", "no support for bash"},
		{sb, proj, "ping -c 3 google.com", "adding it to a profile is not enough"},
		{sb, proj, "adb devices", ""},
		{sb, proj, "adb -s emulator-5554 shell getprop", ""},
		{sb, proj, "adb -s R5CX1234 logcat -d", ""},
		{sb, proj, "adb shell id", "needs -s"},
		{sb, proj, "adb -s emulator-5556 shell id", "not claimed by this sandbox"},
		{sb, proj, "adb -s emulator-5554 install x.apk", "device install"},
		{sb, proj, "adb -s emulator-5554 root", "not allowed"},
		{sb, proj, "adb -H 10.0.0.1 devices", "not allowed"},
		{sb, proj, "adb -s emulator-5554 push app/f /sdcard/", ""},
		{sb, proj, "adb -s emulator-5554 push " + root + "/outside/x.apk /sdcard/", "not inside a mount"},
		{sb, proj, "adb -s emulator-5554 pull /sdcard/f out.txt", ""},
		{sb, proj, "adb -s emulator-5554 pull /sdcard/f " + root + "/ro/f", "read-write"},
		{sb, proj, "device claim emulator", ""},
		{sb, proj, "device claim emulator --as other", "always this sandbox"},
		{sb, proj, "device release --all", ""},
		{sb, proj, "device install emulator-5554 " + root + "/ro/app.apk", ""},
		{sb, proj, "device install emulator-5554 escape/x.apk", "not inside a mount"},
		{sb, proj, "device port claim", "not allowed"},
		{sb, proj, "device --as sb1", "needs a command"},
		{recon, proj, "nmap -sT -p 22,80 10.37.0.0/28", ""},
		{recon, proj, "nmap -sn -T4 10.37.0.5 10.37.0.6", ""},
		{recon, proj, "nmap -sT 10.37.0.0/16", "outside the allowed ranges"},
		{recon, proj, "nmap -sT 8.8.8.8", "outside the allowed ranges"},
		{recon, proj, "nmap -sT example.com", "outside the allowed ranges"},
		{recon, proj, "nmap -sS 10.37.0.1", "scan type -sS"},
		{recon, proj, "nmap --script vuln 10.37.0.1", "--script"},
		{recon, proj, "nmap -iL targets.txt", "-iL"},
		{recon, proj, "nmap -sT -oN scan.txt 10.37.0.1", ""},
		{recon, proj, "nmap -sT -oN " + root + "/ro/scan.txt 10.37.0.1", "read-write"},
		{recon, proj, "nmap -sT", "needs a target"},
	}
	for _, tc := range cases {
		name := map[*Sandbox]string{sb: "sb1", recon: "sb2"}[tc.sb]
		p, err := plan(c, name, tc.sb, strings.Fields(tc.argv), tc.cwd)
		switch {
		case tc.refused == "" && err != nil:
			t.Errorf("%q: refused: %v", tc.argv, err)
		case tc.refused != "" && err == nil:
			t.Errorf("%q: allowed (%s %v), want refused with %q", tc.argv, p.Path, p.Args, tc.refused)
		case tc.refused != "" && !strings.Contains(err.Error(), tc.refused):
			t.Errorf("%q: refused with %q, want %q", tc.argv, err, tc.refused)
		}
	}
}

func TestPlanDetails(t *testing.T) {
	c, sb, root := testSetup(t)
	proj := filepath.Join(root, "proj")
	p, err := plan(c, "sb1", sb, []string{"gradle", "build"}, proj+"/app/../")
	if err != nil {
		t.Fatal(err)
	}
	if p.Path != proj+"/gradlew" || p.Dir != proj || p.LogDir != proj+"/.keel/logs" || p.Lock != "gradle:"+proj {
		t.Errorf("gradle plan: %+v", p)
	}
	p, _ = plan(c, "sb1", sb, []string{"device", "claim", "emulator", "--as=sb1"}, proj)
	if strings.Join(p.Args, " ") != "claim emulator --as sb1" {
		t.Errorf("device args: %v", p.Args)
	}
}
