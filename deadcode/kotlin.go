package deadcode

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Kotlin's dead code comes from detekt's unused rules: private functions, classes and properties,
// parameters and imports nothing uses. They are file-local by nature (private
// code can only be used in its own file), so unlike Go they do not find a public function that no
// one calls any more. detekt runs without type resolution, which these rules do not need.

// kotlinRules are the detekt rules that are dead code. Their messages say what is unused.
var kotlinRules = map[string]bool{"UnusedPrivateMember": true, "UnusedPrivateClass": true,
	"UnusedPrivateProperty": true, "UnusedParameter": true, "UnusedImports": true}

// detektConfig turns on the unused rules (detekt 1.23 has these five; UnusedImports is off by
// default); the rest of detekt's default rules run too, and their findings are left out.
const detektConfig = `style:
  UnusedImports:
    active: true
  UnusedPrivateMember:
    active: true
  UnusedPrivateClass:
    active: true
  UnusedPrivateProperty:
    active: true
  UnusedParameter:
    active: true
`

func detektAvailable() error {
	if _, err := exec.LookPath("detekt"); err != nil {
		return errors.New("detekt is not installed")
	}
	if _, err := exec.LookPath("java"); err != nil {
		return errors.New("java is not installed, and detekt needs it")
	}
	return nil
}

func analyzeKotlin(dir string) ([]Func, error) {
	if err := detektAvailable(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	files, err := projectFiles(dir, []string{".kt", ".kts"})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if len(files) == 0 {
		return nil, nil
	}
	tmp, err := os.MkdirTemp("", "keel-detekt-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	config, report := filepath.Join(tmp, "config.yml"), filepath.Join(tmp, "report.xml")
	if err := os.WriteFile(config, []byte(detektConfig), 0o644); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	cmd := exec.Command("detekt", "--build-upon-default-config", "--config", config,
		"--input", strings.Join(files, ","), "--report", "xml:"+report)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, &out, &out
	err = cmd.Run()
	var exit *exec.ExitError
	// detekt exits 2 when it found issues (of any rule), 0 when none.
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 2) {
		return nil, fmt.Errorf("%w: detekt failed: %v: %s", ErrUnavailable, err, lastLines(out.String(), 15))
	}
	b, err := os.ReadFile(report)
	if err != nil {
		return nil, fmt.Errorf("%w: detekt wrote no report: %s", ErrUnavailable, lastLines(out.String(), 15))
	}
	return parseDetekt(dir, b)
}

func parseDetekt(dir string, b []byte) ([]Func, error) {
	var report struct {
		Files []struct {
			Name   string `xml:"name,attr"`
			Errors []struct {
				Line    int    `xml:"line,attr"`
				Message string `xml:"message,attr"`
				Source  string `xml:"source,attr"`
			} `xml:"error"`
		} `xml:"file"`
	}
	if err := xml.Unmarshal(b, &report); err != nil {
		return nil, fmt.Errorf("%w: detekt's report is not XML: %v", ErrUnavailable, err)
	}
	var dead []Func
	for _, f := range report.Files {
		file := f.Name
		if rel, err := filepath.Rel(dir, f.Name); err == nil && !strings.HasPrefix(rel, "..") {
			file = rel
		}
		file = filepath.ToSlash(file)
		for _, e := range f.Errors {
			if !kotlinRules[strings.TrimPrefix(e.Source, "detekt.")] {
				continue
			}
			dead = append(dead, Func{Pkg: file, Name: strings.TrimSuffix(e.Message, "."), File: file, Line: e.Line})
		}
	}
	sort.SliceStable(dead, func(i, j int) bool {
		if dead[i].File != dead[j].File {
			return dead[i].File < dead[j].File
		}
		return dead[i].Line < dead[j].Line
	})
	return dead, nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
