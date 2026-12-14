package quality

import (
	"os"
	"strings"
	"testing"
)

// The documentation's table is the table in the code, so the docs cannot promise a tool keel does
// not run. When this fails, paste the output of keel quality table into docs/quality.md.
func TestDocsHoldTheTable(t *testing.T) {
	b, err := os.ReadFile("../docs/quality.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), Table()) {
		t.Fatalf("docs/quality.md does not contain the table; it should be:\n\n%s", Table())
	}
}

func TestEveryCapabilityCoversEveryLanguage(t *testing.T) {
	for _, c := range Capabilities {
		for _, l := range Languages {
			if _, ok := c.Tools[l.Name]; !ok {
				t.Errorf("%s has no tool for %s", c.ID, l.Name)
			}
		}
		for name := range c.Tools {
			found := false
			for _, l := range Languages {
				found = found || l.Name == name
			}
			if !found {
				t.Errorf("%s names a tool for %q, which is not a language", c.ID, name)
			}
		}
	}
}

func TestFind(t *testing.T) {
	if c, err := Find("complexity"); err != nil || !c.Built() {
		t.Fatal(c, err)
	}
	if c, err := Find("mutation"); err != nil || c.Built() {
		t.Fatal(c, err)
	}
	if _, err := Find("speed"); err == nil || !strings.Contains(err.Error(), "complexity, duplication") {
		t.Fatal(err)
	}
}
