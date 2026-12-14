package deadcode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// TypeScript's and JavaScript's dead code comes from knip: files nothing imports, exports nothing
// imports, unused types, enum and class members, and dependencies in package.json nothing uses.
// Entries are what knip finds itself: package.json's main, bin and scripts, test files, and the
// configuration of the tools it knows. A file only HTML loads is not one of them; a project lists
// such files as entries in knip.json.

// knipKinds are the kinds of knip's report that are dead code, with how a finding reads. Unlisted
// and unresolved imports, binaries and the rest are other problems, left to other checks.
var knipKinds = map[string]string{
	"files":                    "unused file",
	"exports":                  "unused export",
	"types":                    "unused type",
	"nsExports":                "unused export in a namespace",
	"nsTypes":                  "unused type in a namespace",
	"namespaceMembers":         "unused namespace member",
	"enumMembers":              "unused enum member",
	"classMembers":             "unused class member",
	"duplicates":               "export under two names",
	"dependencies":             "unused dependency",
	"devDependencies":          "unused devDependency",
	"optionalPeerDependencies": "unused optional peer dependency",
}

func knipAvailable() error {
	if _, err := exec.LookPath("knip"); err != nil {
		return errors.New("knip is not installed")
	}
	return nil
}

func analyzeJS(dir string) ([]Func, error) {
	if _, err := os.Stat(filepath.Join(dir, "package.json")); err != nil {
		return nil, fmt.Errorf("%w: no package.json in %s, so knip has no project to analyse", ErrUnavailable, dir)
	}
	if err := knipAvailable(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var out, errb bytes.Buffer
	cmd := exec.Command("knip", "--no-progress", "--no-config-hints", "--reporter", "json")
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, &out, &errb
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) { // 1: issues found
		return nil, fmt.Errorf("%w: knip failed: %v: %s", ErrUnavailable, err, strings.TrimSpace(errb.String()+out.String()))
	}
	return parseKnip(out.Bytes())
}

func parseKnip(b []byte) ([]Func, error) {
	var report struct {
		Issues []map[string]json.RawMessage `json:"issues"`
	}
	if err := json.Unmarshal(b, &report); err != nil {
		return nil, fmt.Errorf("%w: knip's report is not JSON: %v", ErrUnavailable, err)
	}
	type item struct {
		Name string `json:"name"`
		Line int    `json:"line"`
	}
	var dead []Func
	for _, issue := range report.Issues {
		var file string
		json.Unmarshal(issue["file"], &file)
		for kind, what := range knipKinds {
			raw, ok := issue[kind]
			if !ok {
				continue
			}
			var items []json.RawMessage
			json.Unmarshal(raw, &items)
			for _, r := range items {
				var its []item
				if json.Unmarshal(r, &its) != nil { // duplicates are groups of names
					var it item
					json.Unmarshal(r, &it)
					its = []item{it}
				}
				var names []string
				for _, it := range its {
					names = append(names, "'"+it.Name+"'")
				}
				name := what + " " + strings.Join(names, " and ")
				if kind == "files" {
					name = what
				}
				line := 1
				if len(its) > 0 && its[0].Line > 0 {
					line = its[0].Line
				}
				dead = append(dead, Func{Pkg: file, Name: name, File: filepath.ToSlash(file), Line: line})
			}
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
