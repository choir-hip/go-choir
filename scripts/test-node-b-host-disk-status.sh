#!/usr/bin/env bash
# Behavioural test for scripts/node-b-host-disk-status: the one-connection
# HTTP responder the site's systemd socket runs for the home's disk check.
# Drives the real script with a fake HOST_DISK_ALARM, on stdin/stdout, so it
# needs no socket and no root.
#
#   bash scripts/test-node-b-host-disk-status.sh
#
# Failure list (written before the script):
#   S1 a GET /disk returns HTTP 200 text/plain with the alarm script's one
#      line and the exact Content-Length
#   S2 a POST or another path is refused, never answered with disk state
#   S3 an alarm script that exits nonzero, or prints nothing, is still
#      answered with an ERROR line that makes the failed check visible
#   S4 the responder runs the configured HOST_DISK_ALARM with its thresholds
#      in the environment (it does not copy the disk-reading logic)
#   S5 the responder writes no file and changes nothing in its cwd
set -u
here="$(cd "$(dirname "$0")" && pwd)"
script="$here/node-b-host-disk-status"
fail=0
pass=0
root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT

ok() { pass=$((pass + 1)); }
bad() { fail=$((fail + 1)); echo "FAIL: $1"; }

cat >"$root/alarm" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "${FAKE_ALARM_LINE-}"
[ -n "${FAKE_ALARM_LOG:-}" ] && {
  printf 'args=%s\n' "$*" >>"$FAKE_ALARM_LOG"
  printf 'warn=%s\n' "${HOST_DISK_WARN_FREE_GIB:-unset}" >>"$FAKE_ALARM_LOG"
}
exit "${FAKE_ALARM_RC:-0}"
EOF
chmod +x "$root/alarm"

# run_http METHOD PATH [env...]: stdin is one simple HTTP/1.1 request; sets $rc.
run_http() {
  local method="$1" path="$2"; shift 2
  mkdir -p "$root/cwd"
  (cd "$root/cwd" && env HOST_DISK_ALARM="$root/alarm" "$@" \
    bash "$script" >"$root/http" 2>"$root/err" <<EOF
$method $path HTTP/1.1
Host: site.invalid
Connection: close

EOF
  )
  rc=$?
}

# http_body / http_header name: parse the response.
http_body() { python3 -c 'import sys; d=open(sys.argv[1],"rb").read(); p=d.split(b"\r\n\r\n",1); print(p[1].decode("utf-8","replace"), end="")' "$root/http"; }
http_check() { # want status, want body-line
  python3 - "$root/http" "$1" "$2" <<'PY'
import sys
path, want_status, want_body = sys.argv[1], sys.argv[2], sys.argv[3]
data = open(path, "rb").read()
head, sep, body = data.partition(b"\r\n\r\n")
lines = head.split(b"\r\n")
ok = bool(sep) and lines[0].decode("ascii", "replace") == "HTTP/1.1 " + want_status
hs = {}
for l in lines[1:]:
    k, _, v = l.partition(b":")
    hs[k.decode("ascii", "replace").lower()] = v.strip().decode("ascii", "replace")
ok = ok and hs.get("content-type") == "text/plain; charset=utf-8"
ok = ok and hs.get("content-length") == str(len(body))
ok = ok and hs.get("connection") == "close"
ok = ok and body == (want_body + "\n").encode()
sys.exit(0 if ok else 1)
PY
}

line='<6>host disk ok: free 200 GiB, btrfs unallocated 40 GiB, metadata 84% of 18.6 GiB'
run_http GET /disk FAKE_ALARM_LINE="$line"
[ "$rc" = 0 ] && ok || bad "S1 exit $rc: $(cat "$root/err")"
http_check "200 OK" "$line" && ok || bad "S1 response: $(cat "$root/http" | tr '\r\n' '  ')"

run_http POST /disk FAKE_ALARM_LINE="$line"
[ "$rc" = 0 ] && ok || bad "S2 POST exit $rc"
http_check "405 Method Not Allowed" "method not allowed" && ok || bad "S2 POST response: $(cat "$root/http" | tr '\r\n' '  ')"
run_http GET /other FAKE_ALARM_LINE="$line"
[ "$rc" = 0 ] && ok || bad "S2 other path exit $rc"
http_check "404 Not Found" "not found" && ok || bad "S2 other path response: $(cat "$root/http" | tr '\r\n' '  ')"

run_http GET /disk FAKE_ALARM_LINE="ignored" FAKE_ALARM_RC=7
[ "$rc" = 0 ] && ok || bad "S3 alarm failure exit $rc"
http_check "200 OK" "<3>host disk ERROR: the disk alarm check failed (exit 7)" && ok || bad "S3 alarm failure response: $(cat "$root/http" | tr '\r\n' '  ')"
run_http GET /disk FAKE_ALARM_LINE=""
[ "$rc" = 0 ] && ok || bad "S3 empty alarm exit $rc"
http_check "200 OK" "<3>host disk ERROR: the disk alarm check printed nothing" && ok || bad "S3 empty alarm response: $(cat "$root/http" | tr '\r\n' '  ')"

log="$root/alarm.log"
run_http GET /disk FAKE_ALARM_LINE="$line" FAKE_ALARM_LOG="$log" HOST_DISK_WARN_FREE_GIB=120 HOST_DISK_ERR_FREE_GIB=48
[ "$rc" = 0 ] && ok || bad "S4 exit $rc"
[ "$(sed -n '1p' "$log")" = "args=" ] && ok || bad "S4 alarm got arguments: $(cat "$log" 2>/dev/null)"
[ "$(sed -n '2p' "$log")" = "warn=120" ] && ok || bad "S4 threshold env not inherited: $(cat "$log" 2>/dev/null)"

mkdir -p "$root/cwd"
before="$(ls -la "$root/cwd")"
run_http GET /disk FAKE_ALARM_LINE="$line"
after="$(ls -la "$root/cwd")"
[ "$before" = "$after" ] && ok || bad "S5 responder wrote in its cwd"
[ ! -s "$root/err" ] && ok || bad "S5 unexpected stderr: $(cat "$root/err")"

echo "node-b-host-disk-status: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
