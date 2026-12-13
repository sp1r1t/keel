package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeRules(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".keel"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, projectRulesFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const sampleRules = `{
  "allow": ["make", "jest", "npm test", "npm run *", "node"],
  "ask":   [{"command": "npm install", "reason": "Confirm before installing packages."}],
  "deny":  [{"command": "npx", "reason": "Install the tool and run it directly, not with npx."}]
}`

func TestProjectRules(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, sampleRules)
	pr, err := loadProjectRules(dir)
	if err != nil || pr == nil {
		t.Fatalf("load: %v %v", pr, err)
	}
	for line, want := range map[string]Decision{
		"make test":                         DecAllow,
		"make":                              DecAllow,
		"timeout 60 jest a.test.js":         DecAllow,
		"cd app && make test | tee out.log": DecAllow,
		"npm test":                          DecAllow,
		"npm run lint":                      DecAllow,
		"npm run":                           DecAllow, // the standard rules allow npm run
		"npm install":                       DecAsk,
		"npm install left-pad":              DecAsk,
		"npm publish":                       DecNone,
		"npx jest":                          DecDeny,
		"make test && npx jest":             DecDeny,
		"make test && npm install":          DecAsk,
		"cmd=make; $cmd test":               DecDeny, // variable as command
		"git push":                          DecDeny,
	} {
		if got := Regulate(line, Context{Project: pr}).Decision; got != want {
			t.Errorf("%q: got %s, want %s", line, got, want)
		}
	}
	// Without the project's rules, the same commands have no rule.
	if got := Regulate("make test", Context{}).Decision; got != DecNone {
		t.Errorf("make test without project rules: %s", got)
	}
}

func TestProjectCannotAllowDefaultDenies(t *testing.T) {
	pr := &RuleSet{Allow: []string{"git", "sudo", "sleep"}}
	for _, line := range []string{"git push origin main", "sudo ls", "sleep 120"} {
		if got := Regulate(line, Context{Project: pr}).Decision; got != DecDeny {
			t.Errorf("%q: got %s, want deny", line, got)
		}
	}
	if got := Regulate("git commit -m x", Context{Project: pr}).Decision; got != DecAllow {
		t.Errorf("a project may allow what the defaults only ask about: %s", got)
	}
}

func TestProjectRulesWildcardAndDynamic(t *testing.T) {
	pr := &RuleSet{Allow: []string{"deploy staging", "run *"}}
	for line, want := range map[string]Decision{
		"deploy staging":  DecAllow,
		"deploy prod":     DecNone,
		"deploy $ENV":     DecNone,
		"run $TARGET":     DecAllow,
		"run x y":         DecAllow,
		"FOO=1 run build": DecAllow,
	} {
		if got := Regulate(line, Context{Project: pr}).Decision; got != want {
			t.Errorf("%q: got %s, want %s", line, got, want)
		}
	}
}

func TestProjectRulesErrors(t *testing.T) {
	for name, body := range map[string]string{
		"not json":         `{`,
		"unknown field":    `{"permit": ["make"]}`,
		"empty allow":      `{"allow": [" "]}`,
		"deny no reason":   `{"deny": [{"command": "npx"}]}`,
		"ask no command":   `{"ask": [{"reason": "sure?"}]}`,
		"wrong value type": `{"allow": "make"}`,
	} {
		dir := t.TempDir()
		writeRules(t, dir, body)
		if _, err := loadProjectRules(dir); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if pr, err := loadProjectRules(t.TempDir()); pr != nil || err != nil {
		t.Errorf("no file: want nil, nil; got %v %v", pr, err)
	}
}

func TestFindProjectRulesUpward(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, sampleRules)
	sub := filepath.Join(dir, "a", "b")
	os.MkdirAll(sub, 0o755)
	pr, err := findProjectRules(sub)
	if err != nil || pr == nil || !strings.HasPrefix(pr.Path, dir) {
		t.Fatalf("find from subfolder: %v %v", pr, err)
	}
}

func TestStarterRules(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "Makefile"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o644)
	f := starterRules(dir)
	got := strings.Join(f.Allow, ",")
	for _, w := range []string{"make", "npm test", "jest"} {
		if !strings.Contains(got, w) {
			t.Errorf("starter allow list lacks %q: %s", w, got)
		}
	}
	if err := regulateInit([]string{dir}); err != nil {
		t.Fatal(err)
	}
	if pr, err := loadProjectRules(dir); err != nil || pr == nil {
		t.Fatalf("the starter file must load: %v %v", pr, err)
	}
	if err := regulateInit([]string{dir}); err == nil {
		t.Error("init must not overwrite")
	}
}

func TestRegulatorHookUsesProject(t *testing.T) {
	in := HookInput{HookEventName: "PreToolUse", ToolName: "Bash", ToolInput: []byte(`{"command":"make test"}`)}
	if regulatorHook(in, Context{}) != "" {
		t.Error("no rule without a project")
	}
	got := regulatorHook(in, Context{Project: &RuleSet{Allow: []string{"make"}}})
	if !strings.Contains(got, `"permissionDecision":"allow"`) {
		t.Errorf("project allow: %s", got)
	}
}
