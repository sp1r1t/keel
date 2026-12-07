#!/usr/bin/env bash
# Can a VM sandbox reach a service on the host, and only through the policy?
# Run on the macOS host (VM driver). Usage: tests/host-reach.sh <rootfs.tar> [lan-ip]
set -uo pipefail
rootfs=$1
lan=${2:-$(ipconfig getifaddr en0 2>/dev/null || ip -4 route get 1.1.1.1 | awk '{for (i = 1; i < NF; i++) if ($i == "src") print $(i + 1)}')}
name=reach-test
T=$(mktemp -d)
pids=()
cleanup() {
	openshell sandbox delete "$name" >/dev/null 2>&1
	kill "${pids[@]}" 2>/dev/null
	rm -rf "$T"
}
trap cleanup EXIT

# Results (OpenShell 0.1.11): host.openshell.internal (198.18.0.2) reaches the host,
# including services bound to 127.0.0.1 only, for allowed programs and ports only.
# Same on macOS (VM driver) and Linux (Docker driver).

# Host services: one on loopback only, one on all interfaces, one not in the policy.
for spec in 127.0.0.1:18080 0.0.0.0:18081 0.0.0.0:18082; do
	mkdir -p "$T/${spec#*:}" && echo "hello from ${spec}" > "$T/${spec#*:}/index.html"
	python3 -m http.server --bind "${spec%:*}" --directory "$T/${spec#*:}" "${spec#*:}" >/dev/null 2>&1 &
	pids+=($!)
done
sleep 1

cat > "$T/policy.yaml" <<EOF
version: 1
filesystem_policy:
  include_workdir: true
  read_only: [/usr, /lib, /lib64, /bin, /etc, /proc, /dev/urandom, /var/log]
  read_write: [/sandbox, /tmp, /dev/null]
landlock:
  compatibility: hard_requirement
network_policies:
  broker:
    endpoints:
      - { host: host.openshell.internal, port: 18080 }
      - { host: host.openshell.internal, port: 18081 }
      - { host: "$lan", port: 18081 }
    binaries:
      - { path: /usr/bin/curl }
EOF

start=$(date +%s)
openshell sandbox create --name "$name" --from "$rootfs" --policy "$T/policy.yaml" \
	--no-auto-providers --detach -- sleep infinity 2>&1 | tail -12
echo "create took $(( $(date +%s) - start ))s"
openshell sandbox exec --name "$name" -- true >/dev/null 2>&1 || { echo "FAIL sandbox did not start"; exit 1; }

X() { openshell sandbox exec --name "$name" -- sh -c "$1" 2>&1; }
fail=0
reach() { # reach <expect: ok|blocked> <label> <command>
	out=$(X "$3")
	if grep -q "hello from" <<<"$out"; then got=ok; else got=blocked; fi
	if [[ $1 == info ]]; then mark="info"
	elif [[ $got == "$1" ]]; then mark="ok  "; else mark="FAIL"; fail=1; fi
	printf '%s %-8s %s\n' "$mark" "$got" "$2"
	[[ $got == ok ]] || sed 's/^/       /' <<<"$out" | tail -2
}

echo "== name resolution"
X 'getent hosts host.openshell.internal || echo "no host.openshell.internal"'
X 'env | grep -i proxy || echo "no proxy variables"'
echo "== reachability"
reach ok      "curl to host.openshell.internal:18081 (host service on all interfaces)" "curl -sS -m 10 http://host.openshell.internal:18081/"
reach info    "curl to $lan:18081 (host LAN address: blocked by the macOS VM, reachable on Linux)" "curl -sS -m 10 http://$lan:18081/; echo exit=\$?"
reach ok      "curl to host.openshell.internal:18080 (host service on loopback only)" "curl -sS -m 10 http://host.openshell.internal:18080/"
reach blocked "curl to host.openshell.internal:18082 (port not in policy)" "curl -sS -m 10 http://host.openshell.internal:18082/"
reach blocked "bash /dev/tcp to :18081 (program not in policy)" \
	"bash -c 'exec 3<>/dev/tcp/host.openshell.internal/18081 && printf \"GET / HTTP/1.0\r\n\r\n\" >&3 && cat <&3'"
reach blocked "curl --noproxy to :18082 (bypassing the proxy, port not in policy)" "curl -sS -m 10 --noproxy '*' http://host.openshell.internal:18082/"
reach blocked "curl --noproxy to 198.18.0.2:18082 (gateway address directly)" "curl -sS -m 10 --noproxy '*' http://198.18.0.2:18082/"
reach blocked "curl to example.com:80 (not in policy)" "curl -sS -m 10 http://example.com/ | head -c 200; echo exit=\$?"
exit $fail
