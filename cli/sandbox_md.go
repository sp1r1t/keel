package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// The instructions for sandboxed agents (CLAUDE.md in the shared agent home) have two parts: Keel's
// own, between the markers, rewritten by every keel init so that improvements reach existing
// sandboxes; and anything the user writes outside the markers, which is kept.
const (
	sandboxMDBegin = "<!-- keel:begin: rewritten by keel init; write your own text outside these markers -->"
	sandboxMDEnd   = "<!-- keel:end -->"
)

func managedBlock() string {
	return sandboxMDBegin + "\n" + strings.TrimRight(sandboxClaudeMD, "\n") + "\n" + sandboxMDEnd + "\n"
}

// installSandboxMD writes Keel's part of the instructions and returns what it did: created,
// updated, up to date, or replaced (an older file without markers is kept as <file>.bak).
func installSandboxMD(path string) (string, error) {
	old, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "created", writeFileAtomic(path, []byte(managedBlock()), 0o644)
	}
	if err != nil {
		return "", err
	}
	text := string(old)
	b, e := strings.Index(text, "<!-- keel:begin"), strings.Index(text, sandboxMDEnd)
	if b < 0 || e < b {
		bak := path + ".bak"
		if _, err := os.Stat(bak); err == nil {
			bak = fmt.Sprintf("%s.%d", bak, len(text))
		}
		if err := writeFileAtomic(bak, old, 0o644); err != nil {
			return "", err
		}
		if err := writeFileAtomic(path, []byte(managedBlock()), 0o644); err != nil {
			return "", err
		}
		return "replaced; your earlier file is kept as " + tilde(bak) + ", copy your own text from it below Keel's part", nil
	}
	updated := text[:b] + managedBlock() + strings.TrimPrefix(text[e+len(sandboxMDEnd):], "\n")
	if updated == text {
		return "up to date", nil
	}
	return "updated", writeFileAtomic(path, []byte(updated), 0o644)
}
