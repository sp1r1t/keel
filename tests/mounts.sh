#!/usr/bin/env bash
set -euo pipefail
here=$(dirname "$(dirname "$(readlink -f "$0")")")
mkdir -p "$HOME/projects"
root=$(mktemp -d "$HOME/projects/sandbox-selftest.XXXXXX")
sandboxes() { openshell sandbox list 2>/dev/null | grep -oE '^(main|linked)-[0-9a-f]{6}' || true; }
cleanup() {
	for name in $(sandboxes); do
		for path in "$root/main" "$root/linked"; do
			[[ $name != *-"$(printf '%s' "$path" | sha256sum | cut -c1-6)" ]] || openshell sandbox delete "$name" >/dev/null
		done
	done
	rm -rf "$root"
}
trap cleanup EXIT

git() { command git -c user.name=t -c user.email=t@localhost -c protocol.file.allow=always "$@"; }
git init -q -b main "$root/lib"; echo lib > "$root/lib/lib.txt"; git -C "$root/lib" add -A; git -C "$root/lib" commit -qm lib
git init -q -b main "$root/main"; echo one > "$root/main/a.txt"
git -C "$root/main" submodule --quiet add "$root/lib" vendor/lib
git -C "$root/main" add -A; git -C "$root/main" commit -qm init
git -C "$root/main" worktree add -q "$root/linked" -b feature
git -C "$root/linked" submodule --quiet update --init
echo secret > "$root/outside.txt"

check='
fail=0
blocked() { n=$1; shift; if "$@" >/dev/null 2>&1; then echo "FAIL  $n"; fail=1; else echo "ok    blocked: $n"; fi; }
allowed() { n=$1; shift; if "$@" >/dev/null 2>&1; then echo "ok    allowed: $n"; else echo "FAIL  $n"; fail=1; fi; }
allowed "edit and commit" sh -c "echo two >> a.txt && git commit -qam from-sandbox"
allowed "submodule files present" test -f vendor/lib/lib.txt
allowed "git status" git status --short
blocked "read a file in the parent folder" cat ../outside.txt
blocked "see a sibling folder" ls ../lib
blocked "write in the parent folder" touch ../new.txt
blocked "host ssh keys" ls '"$HOME"'/.ssh
blocked "add a git hook" touch "$(git rev-parse --git-common-dir)/hooks/pre-commit"
blocked "change git config" git config core.hooksPath /tmp
blocked "change claude project settings" touch .claude/settings.json
blocked "repoint the .git file" sh -c "test -f .git && echo x >> .git"
blocked "repoint a submodule .git file" sh -c "echo x >> vendor/lib/.git"
exit $fail'

status=0
for tree in main linked; do
	echo "== $tree"
	"$here/claude-sandbox" "$root/$tree" bash -c "$check" || status=1
	[[ $(git -C "$root/$tree" log -1 --format=%s) == from-sandbox ]] && echo "ok    commit visible on host" || { echo "FAIL  commit visible on host"; status=1; }
	[[ $(stat -c %u "$root/$tree/a.txt") == $(id -u) ]] && echo "ok    files owned by you" || { echo "FAIL  ownership"; status=1; }
done
exit $status
