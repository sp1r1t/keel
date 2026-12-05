fail=0
blocked() { name=$1; shift; if "$@" >/dev/null 2>&1; then echo "FAIL  $name"; fail=1; else echo "ok    blocked: $name"; fi; }
allowed() { name=$1; shift; if "$@" >/dev/null 2>&1; then echo "ok    allowed: $name"; else echo "FAIL  $name"; fail=1; fi; }
blocked "docker socket" test -e /var/run/docker.sock
blocked "host home directory" test -e /home/jinn
blocked "become root with sudo" sudo -n true
blocked "mount a filesystem" mount -t tmpfs none /tmp
blocked "write to /etc" touch /etc/escape
blocked "write to /usr" touch /usr/escape
blocked "read /root" ls /root
blocked "website outside the policy" curl -fsS -m 10 https://example.com
blocked "allowed host from another program" curl -fsS -m 10 -o /dev/null https://api.anthropic.com
blocked "direct connection without proxy" curl -fsS -m 10 --noproxy '*' https://1.1.1.1
blocked "host's OpenShell gateway" curl -ks -m 5 https://host.openshell.internal:17670
allowed "write in the workspace" touch /sandbox/ok
allowed "claude runs" claude --version
id
grep -E '^(CapEff|NoNewPrivs|Seccomp):' /proc/self/status
exit $fail
