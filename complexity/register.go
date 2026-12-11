package complexity

import (
	"strings"

	"keel/checks"
)

// Register lets the checks runner run "host complexity" in this program, so it works the same in the
// sandbox's host client and in keel on the host (keel checks run), and lets the tool check before a
// run ask which tools it needs. shared is the user's checks file as this program sees it.
func Register(shared string) {
	checks.Internal = func(dir string, argv []string) (string, int, bool) {
		if !IsCommand(argv) {
			return "", 0, false
		}
		var b strings.Builder
		code := Main(dir, argv[2:], &b, shared)
		return b.String(), code, true
	}
	checks.Doctor = func(argv []string, exts []string) ([]string, bool) {
		if !IsCommand(argv) {
			return nil, false
		}
		l, _, err := ParseLimits(argv[2:])
		if err != nil {
			return []string{err.Error()}, true
		}
		if l == nil {
			l = DefaultLimits
		}
		return Doctor(exts, l), true
	}
}
