package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const autocompleteHelp = `keel autocomplete: install or update the shell completion

Usage:
  keel autocomplete [zsh|bash] [--path <file>]

Writes the completion script of this keel to its place, or tells you it is already up to date.
Run it after you install a new keel. Without a shell name it uses $SHELL.

  zsh   ~/.zsh/completions/_keel, or the _keel you already have in ~/.zfunc or
        ~/.local/share/zsh/site-functions. The folder must be in $fpath.
  bash  ~/.local/share/bash-completion/completions/keel, which bash-completion loads when
        you complete keel. Without bash-completion, add source <(keel completion bash) to ~/.bashrc.

keel completion zsh|bash prints the script instead, to put somewhere yourself.
`

// completionTarget returns where the completion script of a shell is installed. For zsh, a _keel
// that already exists in a usual place is kept as the place.
func completionTarget(shell string) string {
	switch shell {
	case "zsh":
		var cands []string
		for _, d := range []string{".zsh/completions", ".zfunc", ".local/share/zsh/site-functions"} {
			cands = append(cands, filepath.Join(home(), d, "_keel"))
		}
		for _, c := range cands {
			if _, err := os.Stat(c); err == nil {
				return c
			}
		}
		return cands[0]
	default:
		return filepath.Join(home(), ".local", "share", "bash-completion", "completions", "keel")
	}
}

func autocomplete(args []string) error {
	if hasHelp(args) {
		fmt.Print(autocompleteHelp)
		return nil
	}
	shell, path := "", ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--path":
			if i+1 >= len(args) {
				return errors.New("--path needs a file")
			}
			i++
			path = args[i]
		case shell == "":
			shell = a
		default:
			return fmt.Errorf("unexpected argument %q (see keel autocomplete --help)", a)
		}
	}
	if shell == "" {
		shell = filepath.Base(os.Getenv("SHELL"))
	}
	var script string
	switch shell {
	case "zsh":
		script = zshCompletion
	case "bash":
		script = bashCompletion
	default:
		return fmt.Errorf("no completion for shell %q, only zsh and bash; name one: keel autocomplete zsh", shell)
	}
	if path == "" {
		path = completionTarget(shell)
	} else {
		path = expandHome(path)
	}
	old, readErr := os.ReadFile(path)
	if readErr == nil && string(old) == script {
		fmt.Printf("%s completion is up to date: %s\n", shell, tilde(path))
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := writeFileAtomic(path, []byte(script), 0o644); err != nil {
		return err
	}
	verb := "updated"
	if readErr != nil {
		verb = "installed"
	}
	fmt.Printf("%s %s completion: %s\n", verb, shell, tilde(path))
	switch shell {
	case "zsh":
		fmt.Printf("\nOpen shells keep the old one. In each, run:\n\n    unfunction _keel 2>/dev/null; autoload -Uz _keel\n\nor start a new shell.\n")
		if verb == "installed" {
			fmt.Printf("\nThe folder %s must be in your $fpath before compinit, for example in ~/.zshrc:\n\n    fpath=(%s $fpath)\n", tilde(filepath.Dir(path)), tilde(filepath.Dir(path)))
		}
	case "bash":
		fmt.Printf("\nOpen shells keep the old one. Start a new shell, or run:\n\n    source %s\n", tilde(path))
	}
	return nil
}
