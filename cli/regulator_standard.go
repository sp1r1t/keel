package main

import "strings"

// The standard rules allow the everyday commands of editing, formatting, building and testing,
// the same in every project, so that no project has to list them (see design/smooth-sailing.md).
// Paths are not checked: the sandbox's mounts are the limit. A project or the user can still deny
// any of them, because their denies come first.

// standardEditPrograms edit, format or move files.
var standardEditPrograms = []string{"sed", "perl", "cp", "mv", "mkdir", "touch", "ln",
	"prettier", "gofmt", "goimports", "black", "isort", "rustfmt", "ktlint", "shfmt", "clang-format", "biome"}

// standardToolPrograms build, run or test code with the toolchains Keel knows.
var standardToolPrograms = []string{"node", "jest", "vitest", "mocha", "tsc", "eslint", "pytest", "mypy", "ruff",
	"cargo", "rustc", "deno", "bun", "javac", "java", "kotlinc"}

// standardSubcommands are programs allowed only with the listed first argument.
var standardSubcommands = map[string][]string{
	"npm":  {"test", "run", "exec", "ls", "outdated", "view", "explain"},
	"pnpm": {"test", "run", "exec", "ls"},
	"yarn": {"test", "run", "exec"},
	"go":   {"build", "test", "vet", "run", "fmt", "list", "env", "version", "doc", "generate", "tool"},
	"pip":  {"list", "show", "freeze"},
	"uv":   {"run"},
}

// standardNpxTools are tools npx may run: they are dev dependencies, not downloads to try.
var standardNpxTools = []string{"prettier", "eslint", "jest", "vitest", "tsc", "mocha", "biome", "playwright"}

func standardEditMatch(c Cmd) bool {
	switch {
	case isProg(c, "rm"):
		return !hasFlag(c, "r", "R", "--recursive")
	case isProg(c, "chmod"):
		return !hasFlag(c, "R", "--recursive")
	}
	return isProg(c, standardEditPrograms...)
}

func standardToolMatch(c Cmd) bool {
	if len(c.Words) == 0 || c.Dynamic[0] {
		return false
	}
	prog := c.Words[0]
	if strings.HasPrefix(prog, "node_modules/.bin/") || strings.HasPrefix(prog, "./node_modules/.bin/") {
		return true
	}
	if isProg(c, "python", "python3") {
		return len(c.Words) < 2 || c.Words[1] != "-c"
	}
	if isProg(c, "npx") {
		for _, w := range c.Words[1:] {
			if !strings.HasPrefix(w, "-") {
				return hasString(standardNpxTools, w)
			}
		}
		return false
	}
	if subs, ok := standardSubcommands[prog]; ok {
		return len(c.Words) > 1 && !c.Dynamic[1] && hasString(subs, c.Words[1])
	}
	return isProg(c, standardToolPrograms...)
}

// hasFlag reports whether a command has one of the flags: a single letter is also found inside a
// group of short flags (-rf has r), a long flag only as itself.
func hasFlag(c Cmd, flags ...string) bool {
	for _, w := range c.Words[1:] {
		if w == "--" {
			return false
		}
		for _, f := range flags {
			if strings.HasPrefix(f, "--") {
				if w == f {
					return true
				}
			} else if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.Contains(w[1:], f) {
				return true
			}
		}
	}
	return false
}

func hasString(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func standardRules() []Rule {
	return []Rule{
		{ID: "standard-edit", Decision: DecAllow, Match: standardEditMatch},
		{ID: "standard-toolchain", Decision: DecAllow, Match: standardToolMatch},
		// The repair agent may run the gate's make goals to see whether its repair holds.
		{ID: "role-gate-make", Decision: DecAllow, Applies: func(ctx Context) bool { return isRole(ctx, roleGate) },
			Match: func(c Cmd) bool { return isProg(c, "make") }},
	}
}

func standardDescs() map[string]string {
	return map[string]string{
		"standard-edit": strings.Join(standardEditPrograms, ", ") + ", rm without -r, chmod without -R",
		"standard-toolchain": strings.Join(standardToolPrograms, ", ") + ", python on a file, node_modules/.bin/*, npx " +
			strings.Join(standardNpxTools, "|") + ", npm|pnpm|yarn test|run|exec, go build|test|vet|run|..., uv run",
		"role-gate-make": "make (role gate)",
	}
}

// unruledRoles are the agents that have nobody to ask: a command no rule allows is refused for
// them, and the run report lists it so the user can allow it.
var unruledRoles = []string{roleWorker, roleGate, roleCheck}

const unruledReasonText = "This command is not on Keel's allow list, and you have nobody to ask. Do the work with the commands you have " +
	"(edit files with the Edit and Write tools, not the shell). The run report lists this command so the user can allow it."
