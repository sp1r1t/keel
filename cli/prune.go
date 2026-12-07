package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

const pruneHelp = `keel sessions prune: delete Keel's budget state of old sessions

Usage:
  keel sessions prune [--older-than <age>] [--yes]

Keel keeps one budget state file per session (usage, grants, read positions).
prune deletes the files of sessions that were last active longer ago than
<age> (default 30d), and of sessions whose transcript no longer exists.
It lists them and asks first; --yes skips the question.

<age> is a number with d, h or m, for example 30d, 7d, 12h.

Claude Code's own transcripts are not touched: Claude Code deletes them
itself after cleanupPeriodDays (a settings.json setting, 30 days by default).
`

type pruneItem struct {
	id, reason, title string
	age               time.Duration
	size              int64
	path              string
}

func parseAge(s string) (time.Duration, error) {
	if strings.HasSuffix(s, "d") {
		n, err := strconv.ParseFloat(strings.TrimSuffix(s, "d"), 64)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("invalid age %q (for example 30d, 12h)", s)
		}
		return time.Duration(n * 24 * float64(time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("invalid age %q (for example 30d, 12h)", s)
	}
	return d, nil
}

func sessionsPrune(args []string) error {
	olderThan, yes := 30*24*time.Hour, false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case isHelp(a):
			fmt.Print(pruneHelp)
			return nil
		case a == "--yes" || a == "-y":
			yes = true
		case a == "--older-than" && i+1 < len(args):
			d, err := parseAge(args[i+1])
			if err != nil {
				return err
			}
			olderThan = d
			i++
		case strings.HasPrefix(a, "--older-than="):
			d, err := parseAge(strings.TrimPrefix(a, "--older-than="))
			if err != nil {
				return err
			}
			olderThan = d
		default:
			return fmt.Errorf("unknown option %q (see keel sessions prune --help)", a)
		}
	}

	files, _ := filepath.Glob(filepath.Join(stateDir(), "*.json"))
	now := time.Now()
	var items []pruneItem
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(filepath.Base(f), ".json")
		var st State
		if b, err := os.ReadFile(f); err == nil {
			json.Unmarshal(b, &st)
		}
		it := pruneItem{id: id, size: info.Size(), path: f}
		last := info.ModTime()
		switch {
		case st.Transcript == "":
			// Written before Keel recorded transcripts: judge by the state file's age.
		default:
			if _, err := os.Stat(st.Transcript); errors.Is(err, os.ErrNotExist) {
				it.reason = "transcript deleted"
			} else if t := lastActivity(st.Transcript, id); t.After(last) {
				last = t
			}
			if it.reason == "" {
				it.title = displayTitle(st.Transcript)
			}
		}
		it.age = now.Sub(last)
		if it.reason == "" && it.age > olderThan {
			it.reason = "inactive " + ago(last, now)
		}
		if it.reason != "" {
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		fmt.Printf("nothing to prune: %d sessions, none inactive for more than %s and none without a transcript\n", len(files), fmtAge(olderThan))
		return nil
	}
	sort.Slice(items, func(i, j int) bool { return items[i].age > items[j].age })

	var total int64
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SESSION\tWHY\tSIZE\tTITLE")
	for _, it := range items {
		total += it.size
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", it.id, it.reason, fmtSize(it.size), it.title)
	}
	w.Flush()
	fmt.Printf("\n%d of %d sessions, %s of budget state\n", len(items), len(files), fmtSize(total))

	if !yes {
		if !isTerminal(os.Stdin) {
			return errors.New("not deleted; run with --yes to delete without asking")
		}
		ok, err := confirm("Delete their budget state?", false)
		if err != nil || !ok {
			fmt.Println("nothing deleted")
			return err
		}
	}
	deleted := 0
	for _, it := range items {
		if err := os.Remove(it.path); err == nil {
			deleted++
			os.Remove(it.path + ".lock")
		}
	}
	fmt.Printf("deleted the budget state of %d %s\n", deleted, plural(deleted, "session", "sessions"))
	return nil
}

func fmtAge(d time.Duration) string {
	if d >= 24*time.Hour && d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	}
	return d.String()
}

func fmtSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
