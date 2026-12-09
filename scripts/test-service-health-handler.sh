#!/usr/bin/env bash
# The service guest's health responder (nix/services/health-handler.sh), run
# as a program against a fake systemctl (station S4 of docs/design/service-vm-
# build-plan-2026-12-06.md). The handler reads one HTTP request on stdin and
# answers on stdout, exactly as socat feeds it in the guest.
#
#   bash scripts/test-service-health-handler.sh
#
# NOT PROVED here: that socat starts it on the launch's guest_port, that the
# guest boots and that the real systemctl is-active reports what the fake does.
# Those need a Linux run (a NixOS VM test or the deployed proof, S6).
#
# Failure list:
#   H1  /health answers 200 while the workload unit is not active (inactive,
#       activating, deactivating, failed, unknown), or 503 while it is active
#   H2  /health answers 200 with no unit configured
#   H3  /reach answers without a reach program, or passes the query wrongly
#   H4  any other path is not 404, or any method but GET is not 405
set -u
here="$(cd "$(dirname "$0")" && pwd)"
handler="$here/../nix/services/health-handler.sh"
root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
fail=0 pass=0
ok() { pass=$((pass + 1)); echo "ok:   $*"; }
bad() { fail=$((fail + 1)); echo "FAIL: $*"; }

# fake systemctl: `is-active --quiet -- UNIT` exits 0 only when the file named
# for the unit under $STATE says "active"
mkdir -p "$root/bin" "$root/state"
cat >"$root/bin/systemctl" <<'EOF'
#!/bin/sh
[ "$1" = is-active ] || exit 3
[ "$3" = -- ] || exit 4
unit="$4"
[ "$(cat "$STATE/$unit" 2>/dev/null)" = active ]
EOF
chmod +x "$root/bin/systemctl"
cat >"$root/reach" <<'EOF'
#!/bin/sh
printf '{"query":"%s"}\n' "$1"
EOF
chmod +x "$root/reach"

ask() { # METHOD PATH [UNIT [REACH]] -> status line, body in $root/body
	local method="$1" path="$2" unit="${3-w.service}" reach="${4-}"
	printf '%s %s HTTP/1.1\r\nHost: x\r\n\r\n' "$method" "$path" \
		| env PATH="$root/bin:$PATH" STATE="$root/state" bash "$handler" "$unit" $reach >"$root/resp"
	head -1 "$root/resp" | tr -d '\r'
	sed '1,/^\r*$/d' "$root/resp" >"$root/body"
}

for st in inactive activating deactivating failed unknown; do
	echo "$st" >"$root/state/w.service"
	[ "$(ask GET /health)" = "HTTP/1.1 503 Service Unavailable" ] || bad "H1: $st answered something but 503"
done
rm -f "$root/state/w.service"
[ "$(ask GET /health)" = "HTTP/1.1 503 Service Unavailable" ] || bad "H1: a unit with no state answered something but 503"
echo active >"$root/state/w.service"
[ "$(ask GET /health)" = "HTTP/1.1 200 OK" ] || bad "H1: an active unit did not answer 200"
[ "$(ask GET '/health?x=1')" = "HTTP/1.1 200 OK" ] || bad "H1: a query string changed the answer"
echo failed >"$root/state/w.service"
[ "$(ask GET /health)" = "HTTP/1.1 503 Service Unavailable" ] || bad "H1: the answer did not follow the unit to failed"
[ $fail -eq 0 ] && ok "/health is 200 only while the unit is active, and follows it"

f0=$fail
echo active >"$root/state/w.service"
[ "$(ask GET /health '')" = "HTTP/1.1 503 Service Unavailable" ] || bad "H2: no unit configured but 200"
[ $fail -eq $f0 ] && ok "no unit configured: never healthy"

f0=$fail
[ "$(ask GET '/reach?tcp=1.2.3.4:5')" = "HTTP/1.1 404 Not Found" ] || bad "H3: /reach without a program is not 404"
[ "$(ask GET '/reach?tcp=1.2.3.4:5&gw=80' w.service "$root/reach")" = "HTTP/1.1 200 OK" ] || bad "H3: /reach with a program is not 200"
grep -q '"query":"tcp=1.2.3.4:5&gw=80"' "$root/body" || bad "H3: the query did not reach the program: $(cat "$root/body")"
[ $fail -eq $f0 ] && ok "/reach runs the configured program with the query and is 404 without one"

f0=$fail
[ "$(ask GET /nope)" = "HTTP/1.1 404 Not Found" ] || bad "H4: unknown path"
[ "$(ask POST /health)" = "HTTP/1.1 405 Method Not Allowed" ] || bad "H4: POST"
[ "$(ask DELETE /reach w.service "$root/reach")" = "HTTP/1.1 405 Method Not Allowed" ] || bad "H4: DELETE"
[ $fail -eq $f0 ] && ok "other paths are 404 and other methods 405"

# a reach program that fails or prints nothing is never a 200 with an empty body
f0=$fail
printf '#!/bin/sh\nexit 1\n' >"$root/reachfail"; printf '#!/bin/sh\n:\n' >"$root/reachempty"; chmod +x "$root/reachfail" "$root/reachempty"
[ "$(ask GET /reach w.service "$root/reachfail")" = "HTTP/1.1 502 Bad Gateway" ] || bad "H3: a failing reach program did not answer 502"
[ "$(ask GET /reach w.service "$root/reachempty")" = "HTTP/1.1 502 Bad Gateway" ] || bad "H3: an empty reach answer was not 502"
[ $fail -eq $f0 ] && ok "a failing or empty reach program answers 502, never an empty 200"

# a client that sends the first line and then stalls is answered (or dropped) within the read timeout
f0=$fail
start=$(date +%s)
{ printf 'GET /health HTTP/1.1\r\n'; sleep 9; } | { env PATH="$root/bin:$PATH" STATE="$root/state" bash "$handler" w.service >"$root/resp" 2>/dev/null; echo $(( $(date +%s) - start )) >"$root/took"; }
[ "$(cat "$root/took")" -le 8 ] || bad "H5: a stalled client held the handler past its read timeout ($(cat "$root/took")s)"
[ $fail -eq $f0 ] && ok "a stalled client does not hold the handler past the read timeout"

# W2-8 (the handler's half): with secrets named, /health is 503 while any named
# file is missing or empty under the secrets directory, and 200 once all are there
f0=$fail
mkdir -p "$root/sec"
echo active >"$root/state/w.service"
asks() { # like ask, with the secrets environment
	printf 'GET /health HTTP/1.1\r\nHost: x\r\n\r\n' \
		| env PATH="$root/bin:$PATH" STATE="$root/state" CHOIR_SERVICE_SECRETS="alpha-key beta-key" CHOIR_SERVICE_SECRETS_DIR="$root/sec" bash "$handler" w.service | head -1 | tr -d '\r'
}
[ "$(asks)" = "HTTP/1.1 503 Service Unavailable" ] || bad "W2-8: no drive (no files) but not 503"
printf 'GET /health HTTP/1.1\r\nHost: x\r\n\r\n' | env PATH="$root/bin:$PATH" STATE="$root/state" CHOIR_SERVICE_SECRETS="alpha-key beta-key" CHOIR_SERVICE_SECRETS_DIR="$root/sec" bash "$handler" w.service >"$root/resp503"
if grep -q 'alpha-key\|beta-key' "$root/resp503"; then bad "W2-8: the 503 names a secret"; fi
echo v >"$root/sec/alpha-key"
[ "$(asks)" = "HTTP/1.1 503 Service Unavailable" ] || bad "W2-8: one of two files missing but not 503"
: >"$root/sec/beta-key"
[ "$(asks)" = "HTTP/1.1 503 Service Unavailable" ] || bad "W2-8: an empty file but not 503"
echo v >"$root/sec/beta-key"
[ "$(asks)" = "HTTP/1.1 200 OK" ] || bad "W2-8: every file present and the unit active but not 200"
echo failed >"$root/state/w.service"
[ "$(asks)" = "HTTP/1.1 503 Service Unavailable" ] || bad "W2-8: files present but the unit failed, not 503"
[ $fail -eq $f0 ] && ok "W2-8: /health is 503 while a named secret file is missing, and follows the unit once they are all there"

# the Content-Length is the body's length (a client reads exactly that)
echo active >"$root/state/w.service"
ask GET /health >/dev/null
want=$(wc -c <"$root/body" | tr -d ' ')
grep -q "^Content-Length: $want" "$root/resp" && ok "Content-Length matches the body" || bad "Content-Length is not $want"

# the reach program, with no target and with a hostile one (no network is used)
reachprog="$here/../nix/services/probe-reach.sh"
out="$(bash "$reachprog" '')"
[ "$out" = '{"schema":1,"tcp":{},"gw":{},"dns":{}}' ] && ok "probe-reach with no target answers an empty object" || bad "probe-reach empty: $out"
ALLFALSE='(.tcp | length > 0 and all(.[]; . == false)) and (.gw | length > 0 and all(.[]; . == false)) and (.dns | length > 0 and all(.[]; . == false))'
out="$(bash "$reachprog" 'dns=--help&dns=*&tcp=*:80&gw=*')"
printf '%s' "$out" | jq -e "$ALLFALSE" >/dev/null 2>&1 \
	&& ok "probe-reach takes a leading-dash name and a glob for what they are in all three sections: false, nothing run or expanded" || bad "probe-reach dash or glob: $out"
out="$(bash "$reachprog" 'tcp=$(id):1&gw=abc&dns=a;b')"
printf '%s' "$out" | jq -e "$ALLFALSE" >/dev/null 2>&1 && ! printf '%s' "$out" | grep -q 'uid=' \
	&& ok "probe-reach reports a malformed target false in all three sections, without running it, and still prints JSON" || bad "probe-reach hostile: $out"

echo "service health handler tests: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
