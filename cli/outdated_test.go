package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOutdatedBeforeImage(t *testing.T) {
	img := filepath.Join(t.TempDir(), "keel-rootfs.tar") // an image file, as on macOS
	os.WriteFile(img, nil, 0o644)
	built := time.Date(2026, 12, 13, 18, 49, 9, 0, time.UTC)
	os.Chtimes(img, built, built)
	s := &sandboxSpec{image: img}
	if why := outdated(s, &Sandbox{Added: built.Add(-time.Hour)}); !strings.Contains(why, "before the current image") {
		t.Errorf("older sandbox: %q", why)
	}
	if why := outdated(s, &Sandbox{Added: built.Add(11 * time.Second)}); why != "" {
		t.Errorf("newer sandbox: %q", why)
	}
	if why := outdated(&sandboxSpec{image: filepath.Join(t.TempDir(), "missing.tar")}, &Sandbox{}); why != "" && !strings.Contains(why, "lacks") {
		t.Errorf("unreadable image: %q", why)
	}
}

func TestParseImageTime(t *testing.T) {
	want := time.Date(2026, 12, 13, 18, 49, 9, 291377053, time.UTC)
	for _, v := range []string{"2026-12-13T18:49:09.291377053Z", "2026-12-13 19:49:09.291377053 +0100 CET"} {
		if got := parseImageTime(v); !got.Equal(want) {
			t.Errorf("%q: %v", v, got)
		}
	}
	if !parseImageTime("yesterday").IsZero() {
		t.Error("garbage parsed")
	}
}
