package boundary

import (
	"strings"
	"testing"
)

func payload(tool, file string) []byte {
	return []byte(`{"hook_event_name":"PreToolUse","tool_name":"` + tool + `","cwd":"/work","tool_input":{"file_path":"` + file + `"}}`)
}

func TestDecide(t *testing.T) {
	allowed := Parse("cli/a.go, cli/a_test.go\ndocs/**/*.md")
	cases := []struct {
		tool, file string
		deny       bool
	}{
		{"Edit", "/work/cli/a.go", false},
		{"Write", "cli/a_test.go", false},
		{"Edit", "/work/docs/x/y.md", false},
		{"Edit", "/work/other/a.go", true}, // same file name, other folder
		{"Edit", "/work/cli/b.go", true},
		{"Write", "/etc/passwd", true},            // outside the root
		{"Edit", "/work/../work/cli/a.go", false}, // cleaned
		{"Edit", "/work/cli/../../x", true},
		{"Read", "/work/anything", false}, // not an editing tool
		{"Bash", "", false},
	}
	for _, c := range cases {
		out := Decide(payload(c.tool, c.file), allowed, "")
		if (out != "") != c.deny {
			t.Errorf("%s %s: deny=%v, got %q", c.tool, c.file, c.deny, out)
		}
	}
}

func TestDecideDetails(t *testing.T) {
	if Decide(payload("Edit", "/work/x"), nil, "") != "" {
		t.Error("an empty list must mean no boundary")
	}
	out := Decide(payload("Edit", "/work/x.go"), []string{"a.go"}, "")
	if !strings.Contains(out, `"permissionDecision":"deny"`) || !strings.Contains(out, "carryForwardDefect") || !strings.Contains(out, "x.go") {
		t.Error(out)
	}
	// an explicit root overrides the payload's cwd
	if Decide(payload("Edit", "/other/a.go"), []string{"a.go"}, "/other") != "" {
		t.Error("root ignored")
	}
	if Decide([]byte(`{"hook_event_name":"PostToolUse","tool_name":"Edit"}`), []string{"a"}, "") != "" || Decide([]byte("junk"), []string{"a"}, "") != "" {
		t.Error("other events and junk must pass")
	}
}
