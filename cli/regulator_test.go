package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func cmdsOf(t *testing.T, line string) []string {
	t.Helper()
	cs, err := parseCommands(line, 0)
	if err != nil {
		t.Fatalf("%q: %v", line, err)
	}
	var out []string
	for _, c := range cs {
		out = append(out, strings.Join(c.Words, " "))
	}
	return out
}

// Which commands are found in a line. Cases follow the splitting and unwrapping tests of the
// Software Factory Workshop regulator, so a different parser can be compared with it.
func TestParseCommands(t *testing.T) {
	cases := []struct {
		line string
		want []string
	}{
		{"ls -la", []string{"ls -la"}},
		{"", nil},
		{"   ", nil},
		{"cd src && ls", []string{"cd src", "ls"}},
		{"echo a ; echo b", []string{"echo a", "echo b"}},
		{"make build || echo failed", []string{"make build", "echo failed"}},
		{"cat foo | grep bar", []string{"cat foo", "grep bar"}},
		{"echo a\necho b", []string{"echo a", "echo b"}},
		{"a && b ; c || d", []string{"a", "b", "c", "d"}},
		{"a | b || c", []string{"a", "b", "c"}},
		{"echo 'a && b'", []string{"echo a && b"}},
		{`echo "a || b"`, []string{"echo a || b"}},
		{`echo a \&\& b`, []string{"echo a && b"}},
		{"echo 'a; b'", []string{"echo a; b"}},
		{"echo a && \\\necho b", []string{"echo a", "echo b"}},
		{"echo \\\nfoo", []string{"echo foo"}},
		{"echo $(a && b)", []string{"echo $(a && b)", "a", "b"}},
		{"echo `a && b`", []string{"echo $(a && b)", "a", "b"}},
		{"echo $(a) && ls", []string{"echo $(a)", "a", "ls"}},
		{"for f in /a /b ; do\n  echo hi\n  grep -n foo /a\ndone", []string{"echo hi", "grep -n foo /a"}},
		{"cat <<EOF\nhello\nEOF", []string{"cat"}},
		{"cat <<-EOF\n\tfoo\n\tEOF", []string{"cat"}},
		{"cat <<EOF\n$(whoami)\nEOF", []string{"cat", "whoami"}},
		{"diff <(ls a) <(ls b)", []string{"diff <(ls a) <(ls b)", "ls a", "ls b"}},
		{"FOO=1 make test", []string{"make test"}},
		{"A=1 B=2 make deploy", []string{"make deploy"}},
		{"make test &", []string{"make test"}},
		{"make test > out.log 2>&1", []string{"make test"}},
		{"time make test", []string{"make test"}},
		{"time -p make test", []string{"make test"}},
		{"nohup make deploy", []string{"make deploy"}},
		{"nohup -- make deploy", []string{"make deploy"}},
		{"nice -n 10 make build", []string{"make build"}},
		{"nice -n10 make build", []string{"make build"}},
		{"xargs ls", []string{"ls"}},
		{"xargs -n1 -P4 ls", []string{"ls"}},
		{"xargs -I {} basename {}", []string{"basename {}"}},
		{"env TARGET=x REGION=y make deploy", []string{"make deploy"}},
		{"env -u TEST make", []string{"make"}},
		{"timeout 400 make test", []string{"make test"}},
		{"timeout 30s jest foo", []string{"jest foo"}},
		{"timeout -s KILL 5m make build", []string{"make build"}},
		{"time timeout 400 make test", []string{"make test"}},
		{"time nohup nice make build", []string{"make build"}},
		{"command rm -rf x", []string{"rm -rf x"}},
		{"command -v chromium", []string{"command -v chromium"}},
		{"/usr/bin/git status", []string{"git status"}},
		{"/bin/ls", []string{"ls"}},
		{"/opt/tools/git status", []string{"/opt/tools/git status"}},
		{"bash -c 'sudo ls; npx jest'", []string{"sudo ls", "npx jest"}},
		{`sh -c "git status && git push"`, []string{"git status", "git push"}},
		{"time bash -c 'make a | tee b'", []string{"make a", "tee b"}},
		{"timeout 30s", []string{"timeout 30s"}},
		{"cmd=rm; $cmd -rf x", []string{"$cmd -rf x"}},
	}
	for _, c := range cases {
		got := cmdsOf(t, c.line)
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%q\n got  %q\n want %q", c.line, got, c.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, line := range []string{"echo 'hello", `echo "hello`, "echo $(ls", "bash -c 'echo \"x'"} {
		if _, err := parseCommands(line, 0); err == nil {
			t.Errorf("%q: want a parse error", line)
		}
	}
}

func TestRegulate(t *testing.T) {
	cases := []struct {
		line string
		role string
		want Decision
		rule string // the rule that decided the line, "" for none
	}{
		{"ls -la", "", DecAllow, "read-and-inspect"},
		{"cat a.txt | grep x | wc -l", "", DecAllow, ""},
		{"cd app && git status", "", DecAllow, ""},
		{"git -C /p diff --stat", "", DecAllow, "git-readonly"},
		{"git --no-pager log -5", "", DecAllow, "git-readonly"},
		{"git stash list", "", DecAllow, "git-stash-readonly"},
		{"git commit -m x", "", DecAsk, "git-mutating-local"},
		{"git stash", "", DecAsk, "git-mutating-local"},
		{"git checkout main", "", DecAsk, "git-mutating-local"},
		{"git push origin main", "", DecDeny, "git-remote"},
		{"git -C x fetch", "", DecDeny, "git-remote"},
		{"git status && git push", "", DecDeny, "git-remote"},
		{"git commit -m x && git push", "", DecDeny, "git-remote"},
		{"ls && git commit -m x", "", DecAsk, ""},
		{"sudo ls", "", DecDeny, "sudo"},
		{"echo $(sudo cat /etc/shadow)", "", DecDeny, "sudo"},
		{"bash -c 'sudo ls'", "", DecDeny, "sudo"},
		{"timeout 60 sudo make install", "", DecDeny, "sudo"},
		{"export FOO=1", "", DecDeny, "export-env-var"},
		{"export PATH=$PATH:/x", "", DecDeny, "export-env-var"},
		{"declare -x A=1", "", DecNone, ""},
		{"cmd=rm; $cmd -rf x", "", DecDeny, "variable-as-command"},
		{"${tool} --help", "", DecDeny, "variable-as-command"},
		{"sleep 5", "", DecAllow, ""},
		{"sleep 30", "", DecAllow, ""},
		{"sleep 31", "", DecDeny, "long-sleep"},
		{"sleep 2m", "", DecDeny, "long-sleep"},
		{"sleep 0.5", "", DecAllow, ""},
		{"python3 <<EOF\nprint(1)\nEOF", "", DecDeny, "interpreter-heredoc"},
		{"make test", "", DecNone, ""},
		{"jest a.test.js | tee out.log", "", DecAllow, ""},
		{"find . -name '*.go'", "", DecAllow, ""},
		{"find . -name x -delete", "", DecNone, ""},
		{"find . -exec rm {} ;", "", DecNone, ""},
		{"echo 'unbalanced", "", DecDeny, "unreadable-command"},
		{"", "", DecNone, ""},
	}
	for _, c := range cases {
		v := Regulate(c.line, Context{Role: c.role})
		if v.Decision != c.want {
			t.Errorf("%q: got %s, want %s (%+v)", c.line, v.Decision, c.want, v.Steps)
			continue
		}
		if c.rule != "" && c.want != DecAllow {
			found := false
			for _, s := range v.Steps {
				if s.RuleID == c.rule {
					found = true
				}
			}
			if !found {
				t.Errorf("%q: rule %s did not decide: %+v", c.line, c.rule, v.Steps)
			}
		}
	}
}

// Every deny and ask reason is written to the agent: not empty, and it says what to do.
func TestReasonsAreAdvice(t *testing.T) {
	for _, r := range defaultRules() {
		if r.Decision == DecAllow {
			continue
		}
		if r.Reason == nil || len(r.Reason(Cmd{Original: "x"})) < 20 {
			t.Errorf("rule %s has no useful reason", r.ID)
		}
	}
}

// Deny wins over ask, ask over allow, and a command with no rule downgrades an all-allow line.
func TestMerge(t *testing.T) {
	rules := []Rule{
		{ID: "d", Decision: DecDeny, Reason: func(Cmd) string { return "no" }, Match: func(c Cmd) bool { return isProg(c, "d") }},
		{ID: "k", Decision: DecAsk, Reason: func(Cmd) string { return "sure?" }, Match: func(c Cmd) bool { return isProg(c, "k") }},
		{ID: "a", Decision: DecAllow, Match: func(c Cmd) bool { return isProg(c, "a") }},
	}
	for line, want := range map[string]Decision{
		"a && a": DecAllow, "a && k": DecAsk, "k && d": DecDeny, "a && x": DecNone, "k && x": DecAsk, "d && x": DecDeny, "x": DecNone,
	} {
		if got := regulateWith(line, Context{}, rules).Decision; got != want {
			t.Errorf("%q: got %s, want %s", line, got, want)
		}
	}
}

func TestRuleAppliesTo(t *testing.T) {
	rules := []Rule{{ID: "w", Decision: DecDeny, Reason: func(Cmd) string { return "worker only" },
		Applies: func(c Context) bool { return c.Role == "worker" }, Match: func(c Cmd) bool { return isProg(c, "make") }}}
	if regulateWith("make test", Context{Role: "worker"}, rules).Decision != DecDeny {
		t.Error("worker should be denied")
	}
	if regulateWith("make test", Context{}, rules).Decision != DecNone {
		t.Error("main session should not be affected")
	}
}

func TestRegulatorHook(t *testing.T) {
	mk := func(tool, cmd string) HookInput {
		return HookInput{HookEventName: "PreToolUse", ToolName: tool, ToolInput: []byte(`{"command":` + jsonString(cmd) + `}`)}
	}
	for _, c := range []struct {
		in   HookInput
		want string // permissionDecision, "" for no output
	}{
		{mk("Bash", "ls -la"), "allow"},
		{mk("Bash", "git push"), "deny"},
		{mk("Bash", "git commit -m x"), "ask"},
		{mk("Bash", "make test"), ""},
		{mk("Read", "git push"), ""},
		{mk("Bash", "  "), ""},
		{HookInput{HookEventName: "SubagentStart", ToolName: "Bash"}, ""},
	} {
		got := regulatorHook(c.in, Context{})
		if c.want == "" {
			if got != "" {
				t.Errorf("%s %s: want no output, got %s", c.in.ToolName, c.in.ToolInput, got)
			}
			continue
		}
		if !strings.Contains(got, `"permissionDecision":"`+c.want+`"`) {
			t.Errorf("%s: want %s, got %s", c.in.ToolInput, c.want, got)
		}
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
