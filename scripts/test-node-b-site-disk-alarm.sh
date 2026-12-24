#!/usr/bin/env bash
# Behavioural test for scripts/node-b-site-disk-alarm: the home-side oneshot
# that reads the site's disk status over the tunnel, exits nonzero while the
# site's disk is low or its check cannot be read (so the existing host alert
# sweep mails a failed unit), and exits 0 only on a clear ok line. Fake curl
# on PATH; no network, no root.
#
#   bash scripts/test-node-b-site-disk-alarm.sh
#
# Failure list (written before the script):
#   P1 an ok line exits 0 and prints the reading (visible state every run)
#   P2 a warning line exits nonzero and prints the warning line
#   P3 an error line (unreadable disk included) exits nonzero and prints it
#   P4 a curl failure (unreachable, timeout, HTTP error) exits nonzero with a
#      visible error line and names no address
#   P5 an empty, blank, multi-line or unrecognized answer exits nonzero and is
#      never read as ok; a forged line without the anchored priority fails
#   P6 the script calls curl once with the configured URL, --max-time and no
#      credential/header, and sends no mail itself
#   P7 SITE_DISK_STATUS_URL unset fails loudly before calling curl
set -u
here="$(cd "$(dirname "$0")" && pwd)"
script="$here/node-b-site-disk-alarm"
fail=0
pass=0
root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
mkdir -p "$root/bin"

ok() { pass=$((pass + 1)); }
bad() { fail=$((fail + 1)); echo "FAIL: $1"; }

cat >"$root/bin/curl" <<'EOF'
#!/usr/bin/env bash
R="${FAKE_ROOT:?}"
echo "curl $*" >>"$R/calls"
[ -f "$R/curl-fail" ] && exit "$(cat "$R/curl-fail")"
cat "$R/body"
exit 0
EOF
chmod +x "$root/bin/curl"

url="http://site.invalid:8095/disk"
run() { # [env...]
  rm -f "$root/calls" "$root/curl-fail"
  env -u SITE_DISK_STATUS_URL PATH="$root/bin:$PATH" FAKE_ROOT="$root" "$@" \
    bash "$script" >"$root/out" 2>"$root/err"
  rc=$?
}
body() { printf '%s\n' "$1" >"$root/body"; }

line='<6>host disk ok: free 200 GiB, btrfs unallocated 40 GiB, metadata 84% of 18.6 GiB'
body "$line"; run SITE_DISK_STATUS_URL="$url"
[ "$rc" = 0 ] && ok || bad "P1 ok rc $rc: $(cat "$root/out" "$root/err")"
[ "$(cat "$root/out")" = "$line" ] && ok || bad "P1 ok line: $(cat "$root/out")"

line='<4>host disk WARNING: free 90 GiB below 120 GiB; free 90 GiB, btrfs unallocated 40 GiB, metadata 84% of 18.6 GiB'
body "$line"; run SITE_DISK_STATUS_URL="$url"
[ "$rc" != 0 ] && ok || bad "P2 warning exited 0"
[ "$(cat "$root/out")" = "$line" ] && ok || bad "P2 warning line: $(cat "$root/out")"

line='<3>host disk ERROR: cannot read free space on /'
body "$line"; run SITE_DISK_STATUS_URL="$url"
[ "$rc" != 0 ] && ok || bad "P3 error exited 0"
[ "$(cat "$root/out")" = "$line" ] && ok || bad "P3 error line: $(cat "$root/out")"

line='<3>host disk ERROR: free 40 GiB below 48 GiB; free 40 GiB, btrfs unallocated 40 GiB, metadata 84% of 18.6 GiB'
body "$line"; run SITE_DISK_STATUS_URL="$url"
[ "$rc" != 0 ] && ok || bad "P3 low-disk error exited 0"

body ''; echo 28 >"$root/curl-fail"; run SITE_DISK_STATUS_URL="$url"
[ "$rc" != 0 ] && ok || bad "P4 curl failure exited 0"
case "$(cat "$root/out")" in '<3>SITE-DISK-ALARM:'*) ok ;; *) bad "P4 curl failure line: $(cat "$root/out")" ;; esac
case "$(cat "$root/out")" in *site.invalid*|*10.66.*) bad "P4 address leaked: $(cat "$root/out")" ;; *) ok ;; esac
case "$(cat "$root/out")" in *"curl"*) bad "P4 curl stderr leaked: $(cat "$root/out")" ;; *) ok ;; esac

for desc in empty blank multiline unprefixed leading unknown; do
  rm -f "$root/curl-fail"
  case "$desc" in
    empty) : >"$root/body" ;;
    blank) printf '  \n' >"$root/body" ;;
    multiline) printf '<6>host disk ok: free 200 GiB\n<3>host disk ERROR: x\n' >"$root/body" ;;
    unprefixed) printf 'host disk ok: free 200 GiB\n' >"$root/body" ;;
    leading) printf ' <6>host disk ok: free 200 GiB\n' >"$root/body" ;;
    unknown) printf '<6>something else\n' >"$root/body" ;;
  esac
  run SITE_DISK_STATUS_URL="$url"
  [ "$rc" != 0 ] && ok || bad "P5 $desc was read as ok"
  case "$(cat "$root/out")" in '<3>SITE-DISK-ALARM:'*) ok ;; *) bad "P5 $desc line: $(cat "$root/out")" ;; esac
done

body "$line"; run SITE_DISK_STATUS_URL="$url"
[ "$(wc -l <"$root/calls" | tr -d ' ')" = 1 ] && ok || bad "P6 curl calls: $(cat "$root/calls")"
grep -q -- "$url" "$root/calls" && ok || bad "P6 URL absent: $(cat "$root/calls")"
grep -q -- '--max-time' "$root/calls" && ok || bad "P6 no timeout: $(cat "$root/calls")"
case "$(cat "$root/calls")" in *-H*|*X-Internal*|*token*) bad "P6 credential/header sent: $(cat "$root/calls")" ;; *) ok ;; esac
[ ! -s "$root/err" ] && ok || bad "P6 stderr: $(cat "$root/err")"

: >"$root/body"; run
[ "$rc" != 0 ] && ok || bad "P7 unset URL exited 0"
[ ! -e "$root/calls" ] && ok || bad "P7 curl called with no URL: $(cat "$root/calls")"
case "$(cat "$root/out")" in *SITE_DISK_STATUS_URL*) ok ;; *) bad "P7 missing config line: $(cat "$root/out")" ;; esac

echo "node-b-site-disk-alarm: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
