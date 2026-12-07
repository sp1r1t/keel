#!/usr/bin/env bash
# End to end: a sandbox runs host commands through the broker.
# Usage: tests/broker-e2e.sh <image or rootfs.tar> <driver: docker|podman|vm> <host client for the sandbox> [port]
# Uses its own broker config, registry, device register and fake tools; touches nothing else.
set -uo pipefail
image=$1 driver=$2 client=$3 port=${4:-17777}
keel=${KEEL:-keel}
name=broker-e2e
T=$(mktemp -d "$HOME/.cache/keel-e2e.XXXXXX")
proj=$T/proj bin=$T/bin
broker_pid=
cleanup() {
	openshell sandbox delete "$name" >/dev/null 2>&1
	[[ -z $broker_pid ]] || kill "$broker_pid" 2>/dev/null
	rm -rf "$T"
}
trap cleanup EXIT

mkdir -p "$proj" "$bin" "$T/outside"
cp "$client" "$bin/host" && chmod 755 "$bin/host"
cat > "$proj/gradlew" <<'EOF'
#!/bin/sh
case "$1" in
  fail) echo "compiling"; echo "BUILD FAILED" >&2; exit 3 ;;
  slow) sleep 4; echo "slow done"; exit 0 ;;
  env) env | sort; exit 0 ;;
esac
i=1; while [ $i -le 50 ]; do echo "line $i"; i=$((i + 1)); done
echo "BUILD SUCCESSFUL"
EOF
cat > "$T/device" <<'EOF'
#!/bin/sh
echo "device called with: $*"
EOF
chmod 755 "$proj/gradlew" "$T/device"
echo '{"devices":[{"id":"emulator-5554","holder":"broker-e2e"}]}' > "$T/devices.json"
cat > "$T/broker.json" <<EOF
{
  "listen": "127.0.0.1:$port",
  "tail_lines": 5,
  "env": { "JAVA_HOME": "/opt/test-jdk" },
  "tools": {
    "gradle": { "path": "gradle", "timeout_min": 1 },
    "device": { "path": "$T/device", "register": "$T/devices.json" }
  },
  "profiles": { "android": { "tools": ["gradle", "device"] } }
}
EOF
export KEEL_BROKER_CONFIG=$T/broker.json KEEL_BROKER_REGISTRY=$T/registry.json
token=$("$keel" broker add "$name" --profile android --mount "$proj") || exit 1
"$keel" broker serve 2> "$T/broker.log" &
broker_pid=$!
sleep 1

cat > "$T/policy.yaml" <<EOF
version: 1
filesystem_policy:
  include_workdir: true
  read_only: [/usr, /lib, /lib64, /bin, /etc, /proc, /dev/urandom, /var/log, "$bin"]
  read_write: [/sandbox, /tmp, /dev/null, "$proj"]
landlock:
  compatibility: hard_requirement
network_policies:
  broker:
    endpoints:
      - { host: host.openshell.internal, port: $port }
    binaries:
      - { path: "$bin/host" }
EOF
drv=$(jq -nc --arg d "$driver" --arg p "$proj" --arg b "$bin" \
	'{($d): {mounts: [{type: "bind", source: $p, target: $p, read_only: false}, {type: "bind", source: $b, target: $b, read_only: true}]}}')
start=$(date +%s)
openshell sandbox create --name "$name" --from "$image" --policy "$T/policy.yaml" --driver-config-json "$drv" \
	--env "KEEL_HOST_TOKEN=$token" --env "KEEL_HOST_URL=http://host.openshell.internal:$port" \
	--no-auto-providers --detach -- sleep infinity 2>&1 | tail -1
echo "create took $(( $(date +%s) - start ))s"
openshell sandbox exec --name "$name" -- true >/dev/null 2>&1 || { echo "FAIL sandbox did not start"; exit 1; }

X() { openshell sandbox exec --name "$name" --workdir "$proj" -- sh -c "$1" 2>&1; }
fail=0
check() { # check <label> <command> <expected exit> [<pattern in output>] [<pattern that must not appear>]
	out=$(X "$2; echo \"exit=\$?\"")
	code=$(sed -n 's/^exit=//p' <<<"$out" | tail -1)
	if [[ $code == "$3" ]] && { [[ -z ${4:-} ]] || grep -qE -- "$4" <<<"$out"; } && { [[ -z ${5:-} ]] || ! grep -qE -- "$5" <<<"$out"; }; then
		echo "ok    $1"
	else
		echo "FAIL  $1 (exit $code, want $3)"; sed 's/^/        /' <<<"$out" | tail -8; fail=1
	fi
}

H=$bin/host
check "gradle build runs on the host"                 "$H gradle build"                 0 "BUILD SUCCESSFUL"
check "only the last lines come back (tail_lines 5)"   "$H gradle build"                 0 "line 47" "line 45"
check "--tail picks the number of lines"               "$H --tail 2 gradle build"        0 "line 50" "line 49"
check "exit code of the command comes back"            "$H gradle fail"                  3 "BUILD FAILED"
check "full output is in the project's log"            "cat .keel/logs/*-gradle.log | grep -c 'line '" 0 "^1[0-9]{2}$"
check "clean environment, configured env only"         "$H --tail 20 gradle env"         0 "JAVA_HOME=/opt/test-jdk" "KEEL_HOST_TOKEN"
check "refused: gradle --init-script"                  "$H gradle --init-script x build" 126 "not allowed"
check "refused: tool not in profile"                   "$H bash -c id"                   126 "not allowed for profile"
check "refused: working folder outside the mounts"     "cd /tmp && $H gradle build"      126 "working folder"
check "device: --as is set to the sandbox"             "$H device claim emulator"        0 "claim emulator --as broker-e2e"
check "refused: device --as someone else"              "$H device claim emulator --as x" 126 "always this sandbox"
check "refused: wrong token"                           "KEEL_HOST_TOKEN=nope $H gradle build" 126 "unknown sandbox token"
check "refused: curl to the broker (not in policy)"    "curl -sS -m 5 -X POST http://host.openshell.internal:$port/v1/run" 7
check "one build per project at a time"                "$H gradle slow & sleep 1; $H gradle slow; wait" 0 "waiting"
echo "== broker log"
tail -4 "$T/broker.log" | cut -c1-150
exit $fail
