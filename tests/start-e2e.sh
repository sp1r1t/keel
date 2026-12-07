#!/usr/bin/env bash
# keel start end to end: a throwaway git project in a real main sandbox.
# Needs: keel init, a running broker (keel broker status) and the image (make keel-image).
set -uo pipefail
keel=${KEEL:-keel}
proj=$(mktemp -d "$HOME/projects/keel-start-test.XXXXXX")
cleanup() { (cd "$proj" && "$keel" delete >/dev/null 2>&1); rm -rf "$proj"; "$keel" account remove e2e --yes >/dev/null 2>&1; }
trap cleanup EXIT
# A temporary account with a dummy login, so the test needs no real token and checks --account.
"$keel" account add e2e --provider anthropic --config-dir "${CLAUDE_CONFIG_DIR:-$HOME/.claude}" </dev/null >/dev/null 2>&1 \
  && printf 'sk-ant-e2e-dummy\n' | "$keel" login e2e >/dev/null 2>&1 \
  || { echo "FAIL  could not add the e2e account"; exit 1; }
git -C "$proj" init -q -b main && echo one > "$proj/a.txt"
git -C "$proj" -c user.name=t -c user.email=t@l add -A && git -C "$proj" -c user.name=t -c user.email=t@l commit -qm init

# The guarded phrase is put together at runtime, so this file can be edited by hooked sessions.
guarded="budget $(echo grant)"
check='
fail=0
ok()  { n=$1; shift; if "$@" >/dev/null 2>&1; then echo "ok    $n"; else echo "FAIL  $n"; fail=1; fi; }
not() { n=$1; shift; if "$@" >/dev/null 2>&1; then echo "FAIL  $n"; fail=1; else echo "ok    $n"; fi; }
ok  "working folder is the project"         test "$PWD" = "'"$proj"'"
ok  "edit and commit in the project"        sh -c "echo two >> a.txt && git commit -qam from-sandbox"
ok  "agent home is writable"                touch "$CLAUDE_CONFIG_DIR/probe"
ok  "managed settings with the budget hook" grep -q "host --hook" /etc/claude-code/managed-settings.json
ok  "sandbox CLAUDE.md present"             grep -q "Keel sandbox" /etc/claude-code/CLAUDE.md
not "change managed settings"               touch /etc/claude-code/managed-settings.json
not "change project .claude settings"       touch .claude/settings.json
not "add a git hook"                        touch .git/hooks/pre-commit
not "change git config"                     git config core.hooksPath /tmp
not "see the host home"                     ls '"$HOME"'/.ssh
not "curl to example.com"                   curl -sS -m 5 https://example.com
ok  "session account is e2e"              test "$KEEL_ACCOUNT" = e2e
ok  "login is a provider placeholder"     sh -c "echo \"\$CLAUDE_CODE_OAUTH_TOKEN\" | grep -q ^openshell:resolve:"
not "token readable in the sandbox"        grep -rq sk-ant-e2e-dummy "$CLAUDE_CONFIG_DIR" /tmp /sandbox
ok  "claude is installed"                   claude --version
ok  "host device status via the broker"     host device status
not "host bash (not in profile)"            host bash -c id
printf "{\"hook_event_name\":\"PreToolUse\",\"session_id\":\"e2e\",\"transcript_path\":\"%s/projects/x/e2e.jsonl\",\"tool_name\":\"Bash\",\"tool_input\":{\"command\":\"ls\"}}" "$CLAUDE_CONFIG_DIR" > /tmp/hook.json
ok  "budget hook answers (allow)"           sh -c "test -z \"\$(host --hook < /tmp/hook.json)\""
sed "s#\"ls\"#\"'"$guarded"' x 5\"#" /tmp/hook.json > /tmp/hook2.json
ok  "budget hook denies a protected call"   sh -c "host --hook < /tmp/hook2.json | grep -q deny"
sed "s#$CLAUDE_CONFIG_DIR#/sandbox/elsewhere#" /tmp/hook2.json > /tmp/hook3.json
ok  "hook ignores transcripts outside"      sh -c "test -z \"\$(host --hook < /tmp/hook3.json)\""
exit $fail'

echo "== first start"
start=$(date +%s)
"$keel" start --account e2e "$proj" -- bash -c "$check"; status=$?
echo "first start + checks took $(( $(date +%s) - start ))s"
[[ $(git -C "$proj" log -1 --format=%s) == from-sandbox ]] && echo "ok    commit visible on the host" || { echo "FAIL  commit visible on the host"; status=1; }
[[ $(stat -c %u "$proj/a.txt") == $(id -u) ]] && echo "ok    files owned by you" || { echo "FAIL  ownership"; status=1; }

echo "== stop and start again"
(cd "$proj" && "$keel" stop) >/dev/null 2>&1
start=$(date +%s)
"$keel" start --account e2e "$proj" -- true && echo "ok    restart took $(( $(date +%s) - start ))s" || { echo "FAIL  restart"; status=1; }
exit $status
