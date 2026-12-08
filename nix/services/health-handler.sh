# The service guest's health responder, one request per process (socat forks
# it per connection; nix/service-guest.nix). Station S4 of
# docs/design/service-vm-build-plan-2026-12-06.md.
#
#   health-handler UNIT [REACH_PROGRAM]
#
# GET /health answers 200 only while UNIT is active (systemctl is-active:
# "activating", "deactivating", "failed" and "inactive" all answer 503), so the
# host's boot-ready probe (vmmanager waitForGuestReady) sees a service that has
# started its workload, not merely a guest that has booted. GET /reach, when a
# REACH_PROGRAM is configured (the probe service has one), runs it with the
# query string and returns what it prints as JSON; otherwise it is 404. Every
# other path is 404 and every other method 405. When CHOIR_SERVICE_SECRETS (names,
# space separated) is set, /health also answers 503 while any of those files is
# missing or empty under /run/choir-secrets (CHOIR_SERVICE_SECRETS_DIR in tests). Nothing else is read or
# written: no file, no state.
unit="${1:-}"
reach="${2:-}"

reply() { # CODE REASON CONTENT-TYPE BODY
	local len
	len=$(printf '%s' "$4" | wc -c | tr -d ' ')
	printf 'HTTP/1.1 %s %s\r\nContent-Type: %s\r\nContent-Length: %s\r\nConnection: close\r\n\r\n%s' "$1" "$2" "$3" "$len" "$4"
}

# a client that sends nothing, or stops, is dropped after five seconds, so a few
# half-open connections cannot hold every child of the listener
IFS= read -r -t 5 line || exit 0
line="${line%$'\r'}"
# drain the headers (a client that sends none is answered all the same)
while IFS= read -r -t 5 header; do
	header="${header%$'\r'}"
	[ -z "$header" ] && break
done

method="${line%% *}"
rest="${line#* }"
target="${rest%% *}"
path="${target%%\?*}"
query=""
case "$target" in *\?*) query="${target#*\?}" ;; esac

if [ "$method" != GET ]; then
	reply 405 "Method Not Allowed" text/plain "method not allowed
"
	exit 0
fi

case "$path" in
/health)
	secrets_ok=1
	for n in ${CHOIR_SERVICE_SECRETS:-}; do
		[ -s "${CHOIR_SERVICE_SECRETS_DIR:-/run/choir-secrets}/$n" ] || secrets_ok=0
	done
	if [ "$secrets_ok" = 1 ] && [ -n "$unit" ] && systemctl is-active --quiet -- "$unit" 2>/dev/null; then
		reply 200 OK text/plain "ok
"
	else
		reply 503 "Service Unavailable" text/plain "workload unit is not active
"
	fi
	;;
/reach)
	if [ -n "$reach" ]; then
		if out="$("$reach" "$query" 2>/dev/null)" && [ -n "$out" ]; then
			reply 200 OK application/json "$out
"
		else
			reply 502 "Bad Gateway" text/plain "the reach program failed
"
		fi
	else
		reply 404 "Not Found" text/plain "not found
"
	fi
	;;
*)
	reply 404 "Not Found" text/plain "not found
"
	;;
esac
exit 0
