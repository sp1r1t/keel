package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
)

const accountHelp = `keel account: the logins sandboxes use

Usage:
  keel accounts                         list accounts (same as keel account list)
  keel account add [<name>] [--provider anthropic] [--config-dir <dir>]
                                        add an account; asks for missing values
  keel account default [<name>]         make an account the default
  keel account remove [<name>]          remove an account and its login
  keel login [<account>]                store the account's login token

Every value left out is asked for, with Tab completion (folders, names).

An account is a login of a provider. Sandboxes pick one per session:
  keel start --account <name>, keel resume --account <name>
and use the default account otherwise. The first account added becomes the
default.

Providers: anthropic (Claude subscription; the login is a token from
"claude setup-token"). Other providers are planned.

--config-dir is the account's Claude config folder on the host, for example
~/.claude-work. Keel takes the account's budget calibration from it and
names it in the login instructions.
`

var providers = []string{"anthropic"}

type KeelAccount struct {
	Provider  string    `json:"provider"`
	ConfigDir string    `json:"config_dir,omitempty"`
	Added     time.Time `json:"added"`
}

type AccountStore struct {
	Default  string                  `json:"default"`
	Accounts map[string]*KeelAccount `json:"accounts"`
}

func keelConfigDir() string        { return filepath.Dir(configPath()) }
func accountsPath() string         { return filepath.Join(keelConfigDir(), "accounts.json") }
func tokenPath(name string) string { return filepath.Join(keelConfigDir(), "tokens", name) }

func loadAccounts() (*AccountStore, error) {
	s := &AccountStore{Accounts: map[string]*KeelAccount{}}
	b, err := os.ReadFile(accountsPath())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, fmt.Errorf("%s: %w", tilde(accountsPath()), err)
	}
	if s.Accounts == nil {
		s.Accounts = map[string]*KeelAccount{}
	}
	return s, nil
}

func (s *AccountStore) save() error {
	if err := os.MkdirAll(keelConfigDir(), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(accountsPath(), append(b, '\n'), 0o644)
}

func (s *AccountStore) names() []string {
	n := make([]string, 0, len(s.Accounts))
	for k := range s.Accounts {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

// pick returns the named account, or asks for one (default preselected) when name is empty.
func (s *AccountStore) pick(name, question string) (string, error) {
	if len(s.Accounts) == 0 {
		return "", errors.New("no accounts yet; add one with: keel account add")
	}
	if name == "" {
		if len(s.Accounts) == 1 {
			return s.names()[0], nil
		}
		var err error
		if name, err = ask(question+" ("+strings.Join(s.names(), ", ")+")", s.Default, completeChoices(s.names()), false); err != nil {
			return "", err
		}
	}
	if _, ok := s.Accounts[name]; !ok {
		return "", fmt.Errorf("no account %q (keel accounts lists them)", name)
	}
	return name, nil
}

// resolve returns the account to use for a session: the named one, or the default.
func (s *AccountStore) resolve(name string) (string, *KeelAccount, error) {
	if name == "" {
		name = s.Default
	}
	if name == "" {
		return "", nil, errors.New("no accounts yet; add one with: keel account add")
	}
	a, ok := s.Accounts[name]
	if !ok {
		return "", nil, fmt.Errorf("no account %q (keel accounts lists them)", name)
	}
	return name, a, nil
}

var accountName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)

func accountAdd(args []string) error {
	var name, provider, configDir string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--provider" && i+1 < len(args):
			provider = args[i+1]
			i++
		case args[i] == "--config-dir" && i+1 < len(args):
			configDir = args[i+1]
			i++
		case !strings.HasPrefix(args[i], "-") && name == "":
			name = args[i]
		default:
			return fmt.Errorf("unknown option %s (see keel account --help)", args[i])
		}
	}
	s, err := loadAccounts()
	if err != nil {
		return err
	}
	for name == "" || !accountName.MatchString(name) || s.Accounts[name] != nil {
		if name != "" {
			if s.Accounts[name] != nil {
				fmt.Fprintf(os.Stderr, "account %s exists already\n", name)
			} else {
				fmt.Fprintln(os.Stderr, "use lowercase letters, digits and dashes")
			}
			if !isTerminal(os.Stdin) {
				return errors.New("invalid account name")
			}
		}
		if name, err = ask("Account name (for example work)", "", nil, false); err != nil {
			return err
		}
	}
	if provider == "" {
		if provider, err = ask("Provider ("+strings.Join(providers, ", ")+")", "anthropic", completeChoices(providers), false); err != nil {
			return err
		}
	}
	if !contains(providers, provider) {
		return fmt.Errorf("provider %q is not supported yet (supported: %s)", provider, strings.Join(providers, ", "))
	}
	if configDir == "" {
		def := os.Getenv("CLAUDE_CONFIG_DIR")
		if def == "" {
			def = filepath.Join(home(), ".claude")
		}
		if configDir, err = ask("Claude config folder of this account on the host", def, completeDir, false); err != nil {
			return err
		}
	}
	configDir, _ = filepath.Abs(expandHome(strings.TrimSuffix(configDir, "/")))
	if info, err := os.Stat(configDir); err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a folder", configDir)
	}
	s.Accounts[name] = &KeelAccount{Provider: provider, ConfigDir: configDir, Added: time.Now()}
	if s.Default == "" {
		s.Default = name
	}
	// The single login of earlier Keel versions becomes the first account's.
	legacy := filepath.Join(keelConfigDir(), "claude-oauth-token")
	if _, err := os.Stat(legacy); err == nil && len(s.Accounts) == 1 {
		os.MkdirAll(filepath.Dir(tokenPath(name)), 0o700)
		if os.Rename(legacy, tokenPath(name)) == nil {
			fmt.Fprintf(os.Stderr, "moved the earlier sandbox login to account %s\n", name)
		}
	}
	if err := s.save(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "added account %s (%s, %s)%s\n", name, provider, tilde(configDir), map[bool]string{true: ", the default", false: ""}[s.Default == name])
	if c, err := loadConfig(); err == nil {
		if a, ok := c.Accounts[configDir]; !ok || a.USDPerPct <= 0 {
			fmt.Fprintf(os.Stderr, "note: the budget config has no calibration for %s, so budgets of this account's sessions are not enforced\n", tilde(configDir))
		}
	}
	if _, err := os.Stat(tokenPath(name)); err != nil && isTerminal(os.Stdin) {
		if ok, err := confirm("Log in now?", true); err != nil || !ok {
			fmt.Fprintf(os.Stderr, "later: keel login %s\n", name)
			return err
		}
		return login(s, name)
	}
	return nil
}

func keelLogin(args []string) error {
	if hasHelp(args) {
		fmt.Print(accountHelp)
		return nil
	}
	if len(args) > 1 {
		return errors.New("usage: keel login [<account>]")
	}
	s, err := loadAccounts()
	if err != nil {
		return err
	}
	name := ""
	if len(args) == 1 {
		name = args[0]
	}
	if name, err = s.pick(name, "Log in which account"); err != nil {
		return err
	}
	return login(s, name)
}

func login(s *AccountStore, name string) error {
	a := s.Accounts[name]
	tok := ""
	if isTerminal(os.Stdin) {
		if _, err := exec.LookPath("claude"); err == nil {
			fmt.Fprintf(os.Stderr, "Running claude setup-token for account %s. Log in in the browser with that account.\n\n", name)
			t, err := runSetupToken(a.ConfigDir)
			if err != nil {
				fmt.Fprintf(os.Stderr, "\nkeel: %v\n", err)
			}
			tok = t
		}
	}
	if tok == "" {
		if isTerminal(os.Stdin) {
			fmt.Fprintf(os.Stderr, "Paste the token from:\n  CLAUDE_CONFIG_DIR=%s claude setup-token\n", tilde(a.ConfigDir))
		}
		var err error
		if tok, err = ask("Paste the token", "", nil, true); err != nil {
			return err
		}
	}
	if !strings.HasPrefix(tok, "sk-ant-") {
		return errors.New("that does not look like a token from claude setup-token (sk-ant-...)")
	}
	if err := os.MkdirAll(filepath.Dir(tokenPath(name)), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(tokenPath(name), []byte(tok+"\n"), 0o600); err != nil {
		return err
	}
	if err := syncProvider(name, tok); err != nil {
		return fmt.Errorf("stored the login, but %v", err)
	}
	fmt.Fprintf(os.Stderr, "\nstored the login of account %s; sessions use it from their next start\n", name)
	return nil
}

var (
	ansiSeq   = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)
	tokenText = regexp.MustCompile(`sk-ant-[a-z]+[0-9]*-[A-Za-z0-9_-]{20,}`)
)

// runSetupToken runs "claude setup-token" on the user's terminal under script(1), which records
// the session, and returns the token it printed. The recording sits in a private temporary
// folder and is deleted right away. The terminal is made very wide for the command, so the
// token is not wrapped across lines.
func runSetupToken(configDir string) (string, error) {
	dir, err := os.MkdirTemp("", "keel-login-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	rec := filepath.Join(dir, "typescript")
	inner := "stty cols 1000 2>/dev/null; exec claude setup-token"
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("script", "-q", rec, "sh", "-c", inner)
	} else {
		cmd = exec.Command("script", "-q", "-e", "-c", inner, rec)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+configDir)
	runErr := cmd.Run()
	b, err := os.ReadFile(rec)
	if err != nil {
		return "", fmt.Errorf("could not read the setup-token output: %v", err)
	}
	if tok := findToken(b); tok != "" {
		return tok, nil
	}
	if runErr != nil {
		return "", fmt.Errorf("claude setup-token failed: %v", runErr)
	}
	return "", errors.New("found no token in the output of claude setup-token")
}

// findToken returns the last token in terminal output, ignoring escape sequences.
func findToken(out []byte) string {
	clean := ansiSeq.ReplaceAll(out, nil)
	m := tokenText.FindAll(clean, -1)
	if len(m) == 0 {
		return ""
	}
	return string(m[len(m)-1])
}

func accountToken(name string) (string, error) {
	b, err := os.ReadFile(tokenPath(name))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// accountUsage sums the Keel-tracked usage of an account's sessions in the window, in API dollars.
func accountUsage(c *Config, configDir string) float64 {
	since := accountWindowStart(c, configDir, time.Now())
	paths, _ := filepath.Glob(filepath.Join(stateDir(), "*.json"))
	total := 0.0
	for _, p := range paths {
		var st State
		b, err := os.ReadFile(p)
		if err != nil || json.Unmarshal(b, &st) != nil || st.Account != configDir {
			continue
		}
		for _, e := range st.Entries {
			if e.TS >= since {
				total += e.Cost
			}
		}
	}
	return total
}

// accountWindowStart is when the account's current 5-hour window began, as far as Keel knows.
// The provider's window is fixed: it starts with the first request and resets at a set time.
// The latest reading's reset time gives it; a window that has reset since began at that reset
// at the earliest. Without a reading it is the last WindowHours.
func accountWindowStart(c *Config, configDir string, now time.Time) int64 {
	window := time.Duration(c.WindowHours * float64(time.Hour))
	rolling := now.Add(-window).Unix()
	name := keelAccountName(configDir)
	if configDir == codexAccount {
		name = codexAccount
	}
	if name == "" {
		return rolling
	}
	m, err := loadMeasured(name)
	if err != nil {
		return rolling
	}
	l := m.latest()
	if l == nil {
		return rolling
	}
	w := l.window("5h")
	if w == nil || w.ResetsAt == 0 {
		return rolling
	}
	start := w.ResetsAt
	if w.ResetsAt > now.Unix() {
		start = w.ResetsAt - int64(window/time.Second)
	}
	return max(start, rolling)
}

func accountsList() error {
	s, err := loadAccounts()
	if err != nil {
		return err
	}
	if len(s.Accounts) == 0 {
		fmt.Println("no accounts yet; add one with: keel account add")
		return nil
	}
	c, _ := loadConfig()
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ACCOUNT\tDEFAULT\tPROVIDER\tCONFIG DIR\tLOGIN\tUSED (KEEL-TRACKED)")
	for _, n := range s.names() {
		a := s.Accounts[n]
		login := "missing: keel login " + n
		if info, err := os.Stat(tokenPath(n)); err == nil {
			login = "since " + info.ModTime().Format("2006-01-02")
			if age := time.Since(info.ModTime()); age > 330*24*time.Hour {
				login += " (expires soon)"
			}
		}
		used := "-"
		if c != nil {
			if cal, ok := c.Accounts[a.ConfigDir]; ok && cal.USDPerPct > 0 {
				used = fmt.Sprintf("%.1f%% of the window", accountUsage(c, a.ConfigDir)/cal.USDPerPct)
			}
		}
		def := ""
		if n == s.Default {
			def = "*"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", n, def, a.Provider, tilde(a.ConfigDir), login, used)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	printMeasured(s, c, time.Now())
	return nil
}

func accountDefault(args []string) error {
	s, err := loadAccounts()
	if err != nil {
		return err
	}
	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	if name, err = s.pick(name, "Default account"); err != nil {
		return err
	}
	s.Default = name
	if err := s.save(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "default account: %s\n", name)
	return nil
}

func accountRemove(args []string) error {
	s, err := loadAccounts()
	if err != nil {
		return err
	}
	name, yes := "", false
	for _, a := range args {
		if a == "--yes" || a == "-y" {
			yes = true
		} else {
			name = a
		}
	}
	if name == "" { // always ask, also with a single account
		if name, err = ask("Remove which account ("+strings.Join(s.names(), ", ")+")", "", completeChoices(s.names()), false); err != nil {
			return err
		}
	}
	if name, err = s.pick(name, "Remove which account"); err != nil {
		return err
	}
	if !yes {
		ok, err := confirm("Remove account "+name+" and its stored login?", false)
		if err != nil || !ok {
			return err
		}
	}
	delete(s.Accounts, name)
	os.Remove(tokenPath(name))
	deleteProvider(name)
	if s.Default == name {
		s.Default = ""
		if n := s.names(); len(n) > 0 {
			s.Default = n[0]
			fmt.Fprintf(os.Stderr, "default account is now %s\n", s.Default)
		}
	}
	if err := s.save(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "removed account %s\n", name)
	return nil
}

func account(args []string) error {
	if len(args) == 0 || isHelp(args[0]) {
		fmt.Print(accountHelp)
		return nil
	}
	switch args[0] {
	case "add":
		return accountAdd(args[1:])
	case "list":
		return accountsList()
	case "names": // for shell completion
		s, err := loadAccounts()
		if err != nil {
			return err
		}
		for _, n := range s.names() {
			fmt.Println(n)
		}
		return nil
	case "default":
		return accountDefault(args[1:])
	case "remove":
		return accountRemove(args[1:])
	}
	return fmt.Errorf("unknown account command %q (see keel account --help)", args[0])
}
