#!/usr/bin/env bash
# Behavioural test for scripts/choir-s3-restic (the wrapper and the probe the
# go-choir-s3-backup-check unit runs; nix/choir-site-s3-backup.nix). It drives the
# real script against a fake restic named by CHOIR_S3_RESTIC_BIN and a
# temporary secrets directory. No nix, no network, no root.
#
#   env -u BASH_ENV bash scripts/test-choir-s3-restic.sh
#
# FAILURE LIST (written before the script; each failed while it did not exist,
# and each names the change that makes its test fail):
#   S1 a missing repository, s3-credentials or restic-password file, or an
#      empty one, does not fail (exit 0, or restic runs), or the message does
#      not name the file; restic must not be started
#   S2 an s3-credentials file that does not parse (a line that is not NAME=value,
#      an `export` prefix, a name outside the five allowed, a duplicate, an empty
#      value, a carriage return, a missing AWS_ACCESS_KEY_ID or
#      AWS_SECRET_ACCESS_KEY) does not fail, or its message holds a value
#   S3 restic failing makes the probe fail, with its exit status; restic's own
#      stderr may name the repository, the key id or the secret: the output holds
#      none of them
#   S4 a restic that hangs past the probe's timeout does not fail the probe
#      within the timeout (and says "timed out"), or leaves the probe waiting
#   S5 on success the probe exits 0 and restic received exactly: the repository
#      string, the key id, the secret, the region, the password FILE (never the
#      password) and the arguments `cat config`; the wrapper passes its own
#      arguments through unchanged
#   S6 no value of any of the four files appears in the output of any case, on
#      stdout or stderr
#   S7 the wrapper allows only --probe, snapshots, check, ls, stats, find, diff,
#      backup, restore, unlock (no --remove-all), and `cat config`; it refuses
#      forget, prune, rewrite, key, tag, repair, migrate, copy, init, debug,
#      self-update, cat masterkey/key, unlock --remove-all, a verb not first,
#      or any option that redirects repo/password/options/TLS (-r, --repo,
#      --repository-file, --password-file, --password-command, --key-hint, -o,
#      --option, --from-*, --cacert, --tls-client-cert, --insecure-tls, --,
#      --repair*, short cluster holding r or o)
#   S10 any RESTIC_* or AWS_* variable of the caller is cleared; only the
#       wrapper-controlled vars (plus RESTIC_CACHE_DIR strictly via validated
#       CHOIR_S3_CACHE_DIR, and safe GOGC/GOMEMLIMIT) reach restic; invalid
#       CHOIR_S3_CACHE_DIR (relative, '..', '.') is refused
#   S11 a credential value with a trailing space is accepted
#   S12 a message ends with the exit code (die echoed all its arguments)
#   S13 a credentials value with an unterminated quote is accepted or reshaped
#   S14 a proxy or trust-store variable of the caller (HTTP(S)_PROXY, ALL_PROXY, NO_PROXY,
#       SSL_CERT_FILE, SSL_CERT_DIR) reaches restic
#   S16 `cat` runs with any target but `config` (cat masterkey and cat key print key
#       material), or with extra arguments; `--repair` (also `check --repair`) is accepted
#   S17 a killed restic (exit 137, not a timeout) is called "timed out"
#   S18 leading white space in a credentials value is accepted
#   S19 the probe takes a repository lock (restic gets no --no-lock)
#   S15 an AWS_SESSION_TOKEN that restic names in its own failure message is printed
#   S9 a repository file that is not exactly one line RESTIC_REPOSITORY=<value> (a bare
#      string, another name, a repeat, a second line, an empty value, quotes, a carriage
#      return) is accepted, or its message holds the value
#   S8 an ambient RESTIC_PASSWORD or AWS_PROFILE of the caller reaches restic
set -u
here="$(cd "$(dirname "$0")" && pwd)"
command -v timeout >/dev/null 2>&1 || { echo "FAIL: this test needs GNU timeout on PATH (Linux, or the nix dev shell); nothing ran"; exit 1; }
script="$here/choir-s3-restic"
fail=0; pass=0
check() { if eval "$2"; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "FAIL: $1"; echo "  condition: $2"; fi; }

root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
REPO='s3:s3.example.invalid/SECRETBUCKETNAME/prefix'
KEYID='AKIAFAKEKEYIDVALUE'
SECRET='fake/SecretAccessKey+Value1234'
PASS='fakeResticPasswordValue'
REGION='xx-fake-1'
ALLVALUES=("$REPO" "$KEYID" "$SECRET" "$PASS" "SECRETBUCKETNAME")

mkdir -p "$root/bin"
# The fake restic: records what it was given (environment names it should see
# and its arguments) and behaves as FAKE_MODE says. Its failure message names
# the secrets on purpose: the wrapper must not pass them on.
cat >"$root/bin/restic" <<'FAKE'
#!/usr/bin/env bash
{
  echo "args:$*"
  echo "repo:${RESTIC_REPOSITORY:-}"
  echo "key:${AWS_ACCESS_KEY_ID:-}"
  echo "secret:${AWS_SECRET_ACCESS_KEY:-}"
  echo "region:${AWS_DEFAULT_REGION:-}"
  echo "pwfile:${RESTIC_PASSWORD_FILE:-}"
  echo "pwenv:${RESTIC_PASSWORD:-}"
  echo "profile:${AWS_PROFILE:-}"
  [ -n "${RESTIC_PASSWORD_FILE:-}" ] && echo "pwcontent:$(cat "$RESTIC_PASSWORD_FILE" 2>/dev/null)"
} >"$FAKE_RECORD"
case "${FAKE_MODE:-ok}" in
  ok) echo '{"version":2,"id":"fakeid"}' ;;
  fail) echo "Fatal: unable to open config file: Stat: The specified key does not exist. repo=$RESTIC_REPOSITORY key=$AWS_ACCESS_KEY_ID secret=$AWS_SECRET_ACCESS_KEY" >&2; exit 10 ;;
  hang) exec sleep 60 ;;
esac
FAKE
chmod +x "$root/bin/restic"

new_dir() { # a good secrets directory
  d="$root/s.$1"; rm -rf "$d"; mkdir -p "$d"
  printf 'RESTIC_REPOSITORY=%s\n' "$REPO" >"$d/repository"
  printf 'AWS_ACCESS_KEY_ID=%s\nAWS_SECRET_ACCESS_KEY=%s\nAWS_DEFAULT_REGION=%s\n' "$KEYID" "$SECRET" "$REGION" >"$d/s3-credentials"
  printf '%s\n' "$PASS" >"$d/restic-password"
}
# run <dir> <args...>: output in $root/out, status in $rc, restic's record in $root/rec
run() {
  local d="$1"; shift
  rm -f "$root/rec"
  FAKE_RECORD="$root/rec" CHOIR_S3_SECRETS_DIR="$d" CHOIR_S3_RESTIC_BIN="$root/bin/restic" \
    CHOIR_S3_PROBE_TIMEOUT="${PROBE_TIMEOUT:-3}" "$script" "$@" >"$root/out" 2>&1
  rc=$?
}
no_values() { # S6: none of the values in the output
  local v
  for v in "${ALLVALUES[@]}"; do grep -qF -- "$v" "$root/out" && return 1; done
  return 0
}

# S5 success, probe and passthrough
new_dir ok
FAKE_MODE=ok run "$root/s.ok" --probe
check "S5 probe succeeds" '[ $rc = 0 ]'
check "S5 restic got the repository, key id, secret and region" 'grep -qxF "repo:$REPO" "$root/rec" && grep -qxF "key:$KEYID" "$root/rec" && grep -qxF "secret:$SECRET" "$root/rec" && grep -qxF "region:$REGION" "$root/rec"'
check "S5 restic got the password FILE, whose content is the password, and no password in its environment" 'grep -qxF "pwfile:$root/s.ok/restic-password" "$root/rec" && grep -qxF "pwcontent:$PASS" "$root/rec" && grep -qxF "pwenv:" "$root/rec"'
check "S5 the probe asks restic for cat config and nothing else" 'grep -q "^args:.*cat config" "$root/rec" && ! grep -qE "^args:.*(forget|prune|rewrite|backup)" "$root/rec"'
check "S6 success prints no value" 'no_values'
FAKE_MODE=ok run "$root/s.ok" snapshots --json
check "S5 the wrapper passes its arguments through" '[ $rc = 0 ] && grep -qxF "args:snapshots --json" "$root/rec"'
check "S6 passthrough prints no value of its own (the fake restic prints none)" 'no_values'

# S1 a missing or empty file
for f in repository s3-credentials restic-password; do
  new_dir "m$f"; rm "$root/s.m$f/$f"
  FAKE_MODE=ok run "$root/s.m$f" --probe
  check "S1 missing $f: fails, names it, restic not started" '[ $rc != 0 ] && grep -qF "$f" "$root/out" && [ ! -e "$root/rec" ]'
  check "S6 missing $f: no value printed" 'no_values'
  new_dir "e$f"; : >"$root/s.e$f/$f"
  FAKE_MODE=ok run "$root/s.e$f" --probe
  check "S1 empty $f: fails, names it, restic not started" '[ $rc != 0 ] && grep -qF "$f" "$root/out" && [ ! -e "$root/rec" ]'
done
rm -rf "$root/s.nodir"
FAKE_MODE=ok run "$root/s.nodir" --probe
check "S1 a missing directory fails and restic is not started" '[ $rc != 0 ] && [ ! -e "$root/rec" ]'

# S2 unparsable credentials
creds_case() { # name, content
  new_dir "c$1"; printf '%b' "$2" >"$root/s.c$1/s3-credentials"
  FAKE_MODE=ok run "$root/s.c$1" --probe
  check "S2 credentials ($1): fails, restic not started, s3-credentials named" '[ $rc != 0 ] && [ ! -e "$root/rec" ] && grep -qF "s3-credentials" "$root/out"'
  check "S6 credentials ($1): no value printed" 'no_values'
}
creds_case garbage "this is $SECRET not a pair\n"
creds_case export "export AWS_ACCESS_KEY_ID=$KEYID\nexport AWS_SECRET_ACCESS_KEY=$SECRET\n"
creds_case spaces "AWS_ACCESS_KEY_ID = $KEYID\nAWS_SECRET_ACCESS_KEY=$SECRET\n"
creds_case unknown "AWS_ACCESS_KEY_ID=$KEYID\nAWS_SECRET_ACCESS_KEY=$SECRET\nLD_PRELOAD=$SECRET\n"
creds_case dup "AWS_ACCESS_KEY_ID=$KEYID\nAWS_ACCESS_KEY_ID=$KEYID\nAWS_SECRET_ACCESS_KEY=$SECRET\n"
creds_case emptyval "AWS_ACCESS_KEY_ID=\nAWS_SECRET_ACCESS_KEY=$SECRET\n"
creds_case crlf "AWS_ACCESS_KEY_ID=$KEYID\r\nAWS_SECRET_ACCESS_KEY=$SECRET\r\n"
creds_case nokeyid "AWS_SECRET_ACCESS_KEY=$SECRET\n"
creds_case nosecret "AWS_ACCESS_KEY_ID=$KEYID\n"
new_dir shell; printf 'AWS_ACCESS_KEY_ID=$(touch %s/pwned)\nAWS_SECRET_ACCESS_KEY=%s\n' "$root" "$SECRET" >"$root/s.shell/s3-credentials"
FAKE_MODE=ok run "$root/s.shell" --probe
check "S2 a command substitution in a value is a value, never run" '[ ! -e "$root/pwned" ] && grep -qF "key:\$(touch" "$root/rec"'
# accepted forms: comments, blank lines, one pair of quotes, no region
new_dir okforms; printf '# comment\n\nAWS_ACCESS_KEY_ID="%s"\nAWS_SECRET_ACCESS_KEY=%s\n' "$KEYID" "$SECRET" >"$root/s.okforms/s3-credentials"
FAKE_MODE=ok run "$root/s.okforms" --probe
check "S2 control: comments, blank lines, quotes and no region parse; the quotes are stripped" '[ $rc = 0 ] && grep -qxF "key:$KEYID" "$root/rec" && grep -qxF "region:" "$root/rec"'

# S9 the repository file is exactly one line RESTIC_REPOSITORY=<value>
repo_case() { # name, content
  new_dir "r$1"; printf '%b' "$2" >"$root/s.r$1/repository"
  FAKE_MODE=ok run "$root/s.r$1" --probe
  check "S9 repository ($1): refused, restic not started, repository named" '[ $rc != 0 ] && [ ! -e "$root/rec" ] && grep -qF "repository" "$root/out"'
  check "S6 repository ($1): no value printed" 'no_values'
}
repo_case bare "$REPO\n"
repo_case othername "RESTIC_REPOSITORY_FILE=$REPO\n"
repo_case repeat "RESTIC_REPOSITORY=$REPO\nRESTIC_REPOSITORY=$REPO\n"
repo_case second "RESTIC_REPOSITORY=$REPO\nAWS_REGION=x\n"
repo_case emptyval "RESTIC_REPOSITORY=\n"
repo_case quoted "RESTIC_REPOSITORY=\"$REPO\"\n"
repo_case export "export RESTIC_REPOSITORY=$REPO\n"
repo_case crlf "RESTIC_REPOSITORY=$REPO\r\n"
repo_case spaced "RESTIC_REPOSITORY = $REPO\n"

# S3 restic fails
new_dir fail
FAKE_MODE=fail run "$root/s.fail" --probe
check "S3 a failing restic fails the probe and says its exit status" '[ $rc != 0 ] && grep -qF "10" "$root/out"'
check "S3 the message says it is restic that failed" 'grep -qi "restic" "$root/out"'
check "S6 the failure message holds none of the values restic named" 'no_values'
check "S3 restics own reason is still shown (the text around the values)" 'grep -qF "unable to open config file" "$root/out"'

# S4 a hang
new_dir hang
start=$(date +%s)
PROBE_TIMEOUT=2 FAKE_MODE=hang run "$root/s.hang" --probe
took=$(( $(date +%s) - start ))
check "S4 a hanging restic fails the probe, naming the timeout" '[ $rc != 0 ] && grep -qi "timed out" "$root/out"'
check "S4 and within the timeout plus a small grace, not the 60 s of the fake" '[ $took -lt 20 ]'
check "S6 the timeout message holds no value" 'no_values'

# S7 an allowlist of verbs, no repository or password options
for ok in "snapshots --json" "check" "ls latest" "stats --mode raw-data" "cat config" "find foo" "diff a b" "snapshots -c -H host" "backup --host node-b --json /var/lib/go-choir/secrets" "restore latest --target /var/tmp/r --include /foo" "unlock"; do
  FAKE_MODE=ok run "$root/s.ok" $ok
  check "S7 allowed: $ok" '[ $rc = 0 ] && grep -qxF "args:$ok" "$root/rec"'
done
for verb in forget prune rewrite key tag repair migrate copy init debug self-update mount dump list generate recover rebuild-index cache version help; do
  FAKE_MODE=ok run "$root/s.ok" $verb --x
  check "S7 verb $verb is refused and restic is not started" '[ $rc != 0 ] && [ ! -e "$root/rec" ] && grep -qF "$verb" "$root/out"'
done
FAKE_MODE=ok run "$root/s.ok" key remove abc
check "S7 key remove is refused" '[ $rc != 0 ] && [ ! -e "$root/rec" ]'
FAKE_MODE=ok run "$root/s.ok" unlock --remove-all
check "S7 unlock --remove-all is refused" '[ $rc != 0 ] && [ ! -e "$root/rec" ]'
FAKE_MODE=ok run "$root/s.ok" --repo-x forget
check "S7 a first argument that is not an allowed verb is refused, whatever follows" '[ $rc != 0 ] && [ ! -e "$root/rec" ]'
FAKE_MODE=ok run "$root/s.ok" -o s3.foo=bar snapshots
check "S7 a global option before the verb is refused (the verb must come first)" '[ $rc != 0 ] && [ ! -e "$root/rec" ]'
for opt in "-r other" "-rother" "--repo other" "--repo=other" "--repository-file f" "--repository-file=f" "--password-file f" "--password-file=f" "--password-command c" "--password-command=c" "--key-hint k" "-o x=y" "-ox=y" "--option x=y" "--option=x=y" "--from-repo r" "--from-repository-file f" "--from-password-file f" "--cacert /x" "--cacert=/x" "--tls-client-cert /x" "--insecure-tls" "--" "-cr" "-co"; do
  FAKE_MODE=ok run "$root/s.ok" backup $opt
  check "S7 option '$opt' on backup is refused and restic is not started" '[ $rc != 0 ] && [ ! -e "$root/rec" ]'
  check "S6 option '$opt': the refusal echoes no value" 'no_values && ! grep -qF "other" "$root/out"'
done

# S8 the caller's environment
RESTIC_PASSWORD=ambientpw AWS_PROFILE=ambientprofile FAKE_MODE=ok run "$root/s.ok" --probe
check "S8 an ambient RESTIC_PASSWORD or AWS_PROFILE does not reach restic" '[ $rc = 0 ] && grep -qxF "pwenv:" "$root/rec" && grep -qxF "profile:" "$root/rec"'

# S10 any RESTIC_* or AWS_* of the caller is cleared, whatever its name; CHOIR_S3_CACHE_DIR is validated
cat >"$root/bin/restic-env" <<'ENVFAKE'
#!/usr/bin/env bash
env | grep -E '^(RESTIC_|AWS_)' | sort >"$FAKE_RECORD"
printf 'GOGC=%s\nGOMEMLIMIT=%s\n' "${GOGC:-}" "${GOMEMLIMIT:-}" >"${FAKE_RECORD}.go"
ENVFAKE
chmod +x "$root/bin/restic-env"
rm -f "$root/rec" "$root/rec.go"
RESTIC_FROM_PASSWORD_COMMAND=x RESTIC_CACHE_DIR=/tmp/x RESTIC_PACK_SIZE=1 RESTIC_COMPRESSION=off RESTIC_READ_CONCURRENCY=99 AWS_CA_BUNDLE=/x AWS_ENDPOINT_URL=http://x RESTIC_FROM_KEY_HINT=k \
  FAKE_RECORD="$root/rec" CHOIR_S3_SECRETS_DIR="$root/s.ok" CHOIR_S3_RESTIC_BIN="$root/bin/restic-env" "$script" snapshots >"$root/out" 2>&1
check "S10 only wrapper-controlled RESTIC_/AWS_ variables reach restic (no caller override)" \
  '[ "$(cut -d= -f1 "$root/rec" | tr "\n" " ")" = "AWS_ACCESS_KEY_ID AWS_DEFAULT_REGION AWS_SECRET_ACCESS_KEY RESTIC_COMPRESSION RESTIC_PACK_SIZE RESTIC_PASSWORD_FILE RESTIC_READ_CONCURRENCY RESTIC_REPOSITORY " ] && grep -qxF "RESTIC_PACK_SIZE=64" "$root/rec" && grep -qxF "RESTIC_COMPRESSION=auto" "$root/rec" && grep -qxF "RESTIC_READ_CONCURRENCY=2" "$root/rec" && grep -qxF "GOGC=50" "$root/rec.go" && grep -qxF "GOMEMLIMIT=7GiB" "$root/rec.go"'

rm -f "$root/rec" "$root/rec.go"
CHOIR_S3_CACHE_DIR="/var/tmp/s3-cache" GOGC=40 GOMEMLIMIT=6GiB \
  FAKE_RECORD="$root/rec" CHOIR_S3_SECRETS_DIR="$root/s.ok" CHOIR_S3_RESTIC_BIN="$root/bin/restic-env" "$script" backup /tmp/a >"$root/out" 2>&1
check "S10 valid CHOIR_S3_CACHE_DIR sets RESTIC_CACHE_DIR without overriding repo/secrets" \
  '[ $? = 0 ] && grep -qxF "RESTIC_CACHE_DIR=/var/tmp/s3-cache" "$root/rec" && grep -qxF "RESTIC_REPOSITORY=$REPO" "$root/rec" && grep -qxF "GOGC=40" "$root/rec.go" && grep -qxF "GOMEMLIMIT=6GiB" "$root/rec.go"'

for bad_cache in "relative/cache" "/tmp/../escape" "/tmp/./dot" "/"; do
  rm -f "$root/rec"
  CHOIR_S3_CACHE_DIR="$bad_cache" FAKE_RECORD="$root/rec" CHOIR_S3_SECRETS_DIR="$root/s.ok" CHOIR_S3_RESTIC_BIN="$root/bin/restic-env" "$script" snapshots >"$root/out" 2>&1
  check "S10 bad CHOIR_S3_CACHE_DIR '$bad_cache' is refused and restic is not started" '[ $? != 0 ] && [ ! -e "$root/rec" ]'
done

# S11 a trailing space in a value
new_dir tsp; printf 'AWS_ACCESS_KEY_ID=%s \nAWS_SECRET_ACCESS_KEY=%s\n' "$KEYID" "$SECRET" >"$root/s.tsp/s3-credentials"
FAKE_MODE=ok run "$root/s.tsp" --probe
check "S11 a trailing space in a credentials value is refused, naming the file and no value" '[ $rc != 0 ] && [ ! -e "$root/rec" ] && grep -qF "s3-credentials" "$root/out" && no_values'

# S16 cat is only `cat config`; --repair is refused
for t in "cat masterkey" "cat key abc" "cat snapshot abc" "cat config extra" "cat" "cat config --repair"; do
  FAKE_MODE=ok run "$root/s.ok" $t
  check "S16 '$t' is refused and restic is not started" '[ $rc != 0 ] && [ ! -e "$root/rec" ]'
done
FAKE_MODE=ok run "$root/s.ok" cat config
check "S16 cat config runs" '[ $rc = 0 ] && grep -qxF "args:cat config" "$root/rec"'
for t in "check --repair" "check --repair-index" "snapshots --repair"; do
  FAKE_MODE=ok run "$root/s.ok" $t
  check "S16 '$t' is refused and restic is not started" '[ $rc != 0 ] && [ ! -e "$root/rec" ]'
done

# S17 a kill that is not the timeout
new_dir kill
cat >"$root/bin/restic-kill" <<'KILLFAKE'
#!/usr/bin/env bash
kill -KILL $$
KILLFAKE
chmod +x "$root/bin/restic-kill"
FAKE_RECORD="$root/rec" CHOIR_S3_SECRETS_DIR="$root/s.kill" CHOIR_S3_RESTIC_BIN="$root/bin/restic-kill" "$script" --probe >"$root/out" 2>&1; rc=$?
check "S17 a restic that is killed is reported as killed, not as timed out" '[ $rc != 0 ] && grep -qi "killed" "$root/out" && ! grep -qi "timed out" "$root/out"'

# S18 leading white space in a value
new_dir lsp; printf 'AWS_ACCESS_KEY_ID= %s\nAWS_SECRET_ACCESS_KEY=%s\n' "$KEYID" "$SECRET" >"$root/s.lsp/s3-credentials"
FAKE_MODE=ok run "$root/s.lsp" --probe
check "S18 leading white space in a credentials value is refused, naming the file and no value" '[ $rc != 0 ] && [ ! -e "$root/rec" ] && grep -qF "s3-credentials" "$root/out" && no_values'

# S19 the probe does not take a lock
FAKE_MODE=ok run "$root/s.ok" --probe
check "S19 the probe asks restic for --no-lock" 'grep -q "^args:.*--no-lock" "$root/rec"'

# S12 messages carry no exit code
FAKE_MODE=ok run "$root/s.ok" forget
check "S12 a refusal message does not end with the exit code" '! grep -qE " [0-9]+$" "$root/out"'
new_dir miss12; rm "$root/s.miss12/repository"; FAKE_MODE=ok run "$root/s.miss12" --probe
check "S12 a missing-file message does not end with the exit code" '! grep -qE " [0-9]+$" "$root/out"'

# S13 unterminated quotes
for q in '"abc' 'abc"' "'abc" 'abc'"'"; do
  new_dir q13; printf 'AWS_ACCESS_KEY_ID=%s\nAWS_SECRET_ACCESS_KEY=%s\n' "$KEYID" "$q" >"$root/s.q13/s3-credentials"
  FAKE_MODE=ok run "$root/s.q13" --probe
  check "S13 an unterminated quote ($q) is refused, restic not started, no value printed" '[ $rc != 0 ] && [ ! -e "$root/rec" ] && grep -qF "s3-credentials" "$root/out" && ! grep -qF -- "abc" "$root/out"'
done

# S14 proxy and trust-store variables
cat >"$root/bin/restic-env2" <<'ENVFAKE'
#!/usr/bin/env bash
env | grep -iE '^(http_proxy|https_proxy|all_proxy|no_proxy|ssl_cert_file|ssl_cert_dir)=' | sed 's/=.*//' >"$FAKE_RECORD"
ENVFAKE
chmod +x "$root/bin/restic-env2"; rm -f "$root/rec"
HTTP_PROXY=x HTTPS_PROXY=x http_proxy=x https_proxy=x ALL_PROXY=x all_proxy=x NO_PROXY=x no_proxy=x SSL_CERT_FILE=/x SSL_CERT_DIR=/x \
  FAKE_RECORD="$root/rec" CHOIR_S3_SECRETS_DIR="$root/s.ok" CHOIR_S3_RESTIC_BIN="$root/bin/restic-env2" "$script" snapshots >"$root/out" 2>&1
check "S14 no proxy or trust-store variable reaches restic" '[ -e "$root/rec" ] && [ ! -s "$root/rec" ]'

# S15 a session token restic names is redacted
TOKEN='fakeSessionTokenValue987'
new_dir tok; printf 'AWS_ACCESS_KEY_ID=%s\nAWS_SECRET_ACCESS_KEY=%s\nAWS_SESSION_TOKEN=%s\n' "$KEYID" "$SECRET" "$TOKEN" >"$root/s.tok/s3-credentials"
cat >"$root/bin/restic-tok" <<'TOKFAKE'
#!/usr/bin/env bash
echo "Fatal: denied for token $AWS_SESSION_TOKEN and key $AWS_ACCESS_KEY_ID" >&2; exit 10
TOKFAKE
chmod +x "$root/bin/restic-tok"
FAKE_RECORD="$root/rec" CHOIR_S3_SECRETS_DIR="$root/s.tok" CHOIR_S3_RESTIC_BIN="$root/bin/restic-tok" "$script" --probe >"$root/out" 2>&1; rc=$?
check "S15 the probe fails and prints neither the token nor the key id" '[ $rc != 0 ] && ! grep -qF "$TOKEN" "$root/out" && ! grep -qF "$KEYID" "$root/out" && grep -qF "denied for token" "$root/out"'

# S20 short -p / -cp password redirect, --delete, --stdin-from-command refused, and passthrough stderr redacted
for badarg in "-p" "-p/tmp/pw" "-cp" "--delete" "--stdin-from-command"; do
  FAKE_MODE=ok run "$root/s.ok" backup "$badarg" /tmp/x
  check "S20 refused option ($badarg): rejected and restic not started" '[ $rc = 3 ] && [ ! -e "$root/rec" ]'
done
FAKE_MODE=fail run "$root/s.ok" backup /tmp/x
check "S20 passthrough failure redacts repo, key id, secret, and password from stderr" '[ $rc = 10 ] && no_values && grep -qF "<redacted>" "$root/out"'

# no arguments
FAKE_MODE=ok run "$root/s.ok"
check "no arguments: usage and a failure, restic not started" '[ $rc != 0 ] && [ ! -e "$root/rec" ] && grep -qi usage "$root/out"'

echo "choir-s3-restic test: $pass passed, $fail failed"
[ "$fail" = 0 ]
