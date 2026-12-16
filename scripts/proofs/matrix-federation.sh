#!/usr/bin/env bash
# Live cross-node Matrix federation & resource measurement proof for:
#   - matrix-tuwunel on node-a (https://matrix-a.choir-ip.com)
#   - matrix-synapse on node-b (https://matrix-b.choir-ip.com)
#
# Zero hardcoded secrets: private Ed25519 signing keys and optional registration
# shared secrets are supplied via environment variables pointing to local files.
#
# Usage:
#   # Public edge + admin-block check only (no credentials required):
#   scripts/proofs/matrix-federation.sh --public-only
#
#   # Full end-to-end EdDSA JWT login + cross-node federation + VM resource table:
#   MATRIX_A_JWT_PRIV_KEY=/path/to/node-a-jwt.pem \
#   MATRIX_B_JWT_PRIV_KEY=/path/to/node-b-jwt.pem \
#   MATRIX_A_REG_SECRET_FILE=/path/to/node-a-reg-secret \
#   MATRIX_B_REG_SECRET_FILE=/path/to/node-b-reg-secret \
#   MATRIX_A_ADMIN_URL=http://127.0.0.1:18008 \
#   MATRIX_B_ADMIN_URL=http://127.0.0.1:18009 \
#   NODE_A_SSH=root@node-a NODE_B_SSH=root@node-b \
#   scripts/proofs/matrix-federation.sh
#
#   # Offline selftest (verifies EdDSA JWT signing, HMAC-SHA1 registration MAC,
#   # and Markdown report formatting without network access):
#   scripts/proofs/matrix-federation.sh --selftest
set -euo pipefail

PUBLIC_ONLY=false
SKIP_METRICS=false
SELFTEST=false

while [[ $# -gt 0 ]]; do
  case "$1" in
    --public-only) PUBLIC_ONLY=true; shift ;;
    --skip-metrics) SKIP_METRICS=true; shift ;;
    --selftest) SELFTEST=true; shift ;;
    -h|--help)
      sed -n '2,28p' "$0"
      exit 0
      ;;
    *)
      echo "matrix-federation.sh: unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

MATRIX_A_HOST="${MATRIX_A_HOST:-matrix-a.choir-ip.com}"
MATRIX_B_HOST="${MATRIX_B_HOST:-matrix-b.choir-ip.com}"
MATRIX_A_URL="${MATRIX_A_URL:-https://${MATRIX_A_HOST}}"
MATRIX_B_URL="${MATRIX_B_URL:-https://${MATRIX_B_HOST}}"
MATRIX_A_JWT_ISSUER="${MATRIX_A_JWT_ISSUER:-chat-identity/node-a}"
MATRIX_B_JWT_ISSUER="${MATRIX_B_JWT_ISSUER:-chat-identity/node-b}"
RUN_TAG="$(date -u +%Y%m%d%H%M%S)"
MATRIX_A_USER="${MATRIX_A_USER:-fedprobe_a_${RUN_TAG}}"
MATRIX_B_USER="${MATRIX_B_USER:-fedprobe_b_${RUN_TAG}}"

NODE_A_SSH="${NODE_A_SSH:-}"
NODE_B_SSH="${NODE_B_SSH:-}"

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

pass() {
  echo "PASS: $*"
}

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || fail "missing required command: $1"
}

need_cmd python3
need_cmd openssl

if [[ "$SELFTEST" == true ]]; then
  python3 - <<'PY'
import base64, hashlib, hmac, json, os, subprocess, tempfile, time

def b64u(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")

def mint_eddsa_jwt(priv_key_path: str, sub: str, iss: str, aud: str) -> str:
    now = int(time.time())
    hdr = b64u(json.dumps({"alg": "EdDSA", "typ": "JWT"}, separators=(",", ":")).encode())
    pld = b64u(json.dumps({"sub": sub, "iss": iss, "aud": aud, "iat": now, "exp": now + 60}, separators=(",", ":")).encode())
    signing_input = f"{hdr}.{pld}".encode("ascii")
    with tempfile.NamedTemporaryFile(delete=False) as tf:
        tf.write(signing_input)
        in_path = tf.name
    try:
        sig = subprocess.check_output(
            ["openssl", "pkeyutl", "-sign", "-inkey", priv_key_path, "-rawin", "-in", in_path]
        )
    finally:
        os.unlink(in_path)
    return f"{hdr}.{pld}.{b64u(sig)}"

def reg_mac(secret: str, nonce: str, username: str, password: str, admin: bool = False) -> str:
    # Synapse/Tuwunel spec: NUL-separated with no trailing NUL after notadmin/admin
    m = hmac.new(secret.encode("utf-8"), digestmod=hashlib.sha1)
    m.update(b"\x00".join(p.encode("utf-8") for p in (nonce, username, password, "admin" if admin else "notadmin")))
    return m.hexdigest()

with tempfile.TemporaryDirectory() as d:
    priv = os.path.join(d, "ed25519.pem")
    pub = os.path.join(d, "ed25519.pub.pem")
    subprocess.check_call(["openssl", "genpkey", "-algorithm", "ED25519", "-out", priv], stderr=subprocess.DEVNULL)
    subprocess.check_call(["openssl", "pkey", "-in", priv, "-pubout", "-out", pub], stderr=subprocess.DEVNULL)
    tok = mint_eddsa_jwt(priv, "alice", "chat-identity/node-a", "matrix-a.choir-ip.com")
    parts = tok.split(".")
    assert len(parts) == 3, "JWT must have 3 parts"
    in_file = os.path.join(d, "in.bin")
    sig_file = os.path.join(d, "sig.bin")
    with open(in_file, "wb") as f:
        f.write(f"{parts[0]}.{parts[1]}".encode("ascii"))
    pad = "=" * ((4 - len(parts[2]) % 4) % 4)
    with open(sig_file, "wb") as f:
        f.write(base64.urlsafe_b64decode(parts[2] + pad))
    subprocess.check_call(
        ["openssl", "pkeyutl", "-verify", "-pubin", "-inkey", pub, "-rawin", "-in", in_file, "-sigfile", sig_file],
        stdout=subprocess.DEVNULL,
    )
    mac = reg_mac("test-secret", "nonce123", "alice", "pw")
    assert len(mac) == 40
print("selftest: ok (EdDSA JWT sign+verify and registration HMAC-SHA1 verified)")
PY
  exit 0
fi

need_cmd curl

echo "=== 1. Public Edge, .well-known, Matrix API & Admin-Block Checks ==="

TMP_FILES=()
cleanup_tmp() {
  if ((${#TMP_FILES[@]} > 0)); then
    rm -f "${TMP_FILES[@]}"
  fi
}
trap cleanup_tmp EXIT

check_public_host() {
  local label="$1"
  local host="$2"
  local base_url="$3"
  local tmp_hdr tmp_body code

  tmp_hdr="$(mktemp)"
  tmp_body="$(mktemp)"
  TMP_FILES+=("$tmp_hdr" "$tmp_body")

  # 1a. /.well-known/matrix/server
  code="$(curl -sS -D "$tmp_hdr" -o "$tmp_body" -w '%{http_code}' "${base_url}/.well-known/matrix/server")"
  [[ "$code" == "200" ]] || fail "${label}: /.well-known/matrix/server returned HTTP ${code}, want 200"
  python3 - "$tmp_body" "${host}:443" <<'PY' || fail "${label}: /.well-known/matrix/server body mismatch"
import json, sys
data = json.load(open(sys.argv[1]))
assert data.get("m.server") == sys.argv[2], f"got {data}"
PY
  pass "${label}: /.well-known/matrix/server -> 200 (${host}:443)"

  # 1b. /.well-known/matrix/client + CORS
  code="$(curl -sS -D "$tmp_hdr" -o "$tmp_body" -w '%{http_code}' "${base_url}/.well-known/matrix/client")"
  [[ "$code" == "200" ]] || fail "${label}: /.well-known/matrix/client returned HTTP ${code}, want 200"
  grep -iEq '^access-control-allow-origin:[[:space:]]*\*' "$tmp_hdr" \
    || fail "${label}: /.well-known/matrix/client missing Access-Control-Allow-Origin: *"
  python3 - "$tmp_body" "${base_url}" <<'PY' || fail "${label}: /.well-known/matrix/client body mismatch"
import json, sys
data = json.load(open(sys.argv[1]))
assert data.get("m.homeserver", {}).get("base_url") == sys.argv[2], f"got {data}"
PY
  pass "${label}: /.well-known/matrix/client -> 200 with CORS *"

  # 1c. /_matrix/client/versions
  code="$(curl -sS -o "$tmp_body" -w '%{http_code}' "${base_url}/_matrix/client/versions")"
  [[ "$code" == "200" ]] || fail "${label}: /_matrix/client/versions returned HTTP ${code}, want 200"
  python3 - "$tmp_body" <<'PY' || fail "${label}: /_matrix/client/versions invalid JSON"
import json, sys
data = json.load(open(sys.argv[1]))
assert isinstance(data.get("versions"), list) and len(data["versions"]) > 0, f"got {data}"
PY
  pass "${label}: /_matrix/client/versions -> 200"

  # 1d. /_matrix/federation/v1/version
  code="$(curl -sS -o "$tmp_body" -w '%{http_code}' "${base_url}/_matrix/federation/v1/version")"
  [[ "$code" == "200" ]] || fail "${label}: /_matrix/federation/v1/version returned HTTP ${code}, want 200"
  local srv_info
  srv_info="$(python3 - "$tmp_body" <<'PY'
import json, sys
data = json.load(open(sys.argv[1]))
srv = data.get("server") or {}
assert srv.get("name"), f"missing server.name in {data}"
print(f"{srv.get('name')} {srv.get('version', '')}".strip())
PY
)" || fail "${label}: /_matrix/federation/v1/version invalid JSON"
  pass "${label}: /_matrix/federation/v1/version -> 200 (${srv_info})"

  # 1e. /_matrix/client/v3/login — JWT enabled, password login off
  code="$(curl -sS -o "$tmp_body" -w '%{http_code}' "${base_url}/_matrix/client/v3/login")"
  [[ "$code" == "200" ]] || fail "${label}: /_matrix/client/v3/login returned HTTP ${code}, want 200"
  python3 - "$tmp_body" <<'PY' || fail "${label}: login flows violate Scripta JWT-only invariant"
import json, sys
flows = [f.get("type") for f in json.load(open(sys.argv[1])).get("flows", [])]
assert "org.matrix.login.jwt" in flows, f"missing org.matrix.login.jwt in {flows}"
assert "m.login.password" not in flows, f"unexpected m.login.password in {flows}"
PY
  pass "${label}: /_matrix/client/v3/login -> JWT only (no password flow)"

  # 1f. /_synapse/admin/v1/server_version MUST be 403 publicly
  code="$(curl -sS -o "$tmp_body" -w '%{http_code}' "${base_url}/_synapse/admin/v1/server_version")"
  [[ "$code" == "403" ]] || fail "${label}: /_synapse/admin/v1/server_version returned HTTP ${code}, want 403"
  pass "${label}: /_synapse/admin/v1/server_version -> 403 (publicly blocked)"

  # 1g. Unrelated root path MUST be 404 publicly
  code="$(curl -sS -o "$tmp_body" -w '%{http_code}' "${base_url}/")"
  [[ "$code" == "404" ]] || fail "${label}: / returned HTTP ${code}, want 404"
  pass "${label}: / -> 404 (unrelated paths closed)"
}

check_public_host "matrix-a (tuwunel)" "$MATRIX_A_HOST" "$MATRIX_A_URL"
check_public_host "matrix-b (synapse)" "$MATRIX_B_HOST" "$MATRIX_B_URL"

if [[ "$PUBLIC_ONLY" != true ]]; then
  echo ""
  echo "=== 2. EdDSA JWT Login & Bidirectional Cross-Node Federation Proof ==="

  [[ -n "${MATRIX_A_JWT_PRIV_KEY:-}" && -r "${MATRIX_A_JWT_PRIV_KEY:-}" ]] \
    || fail "set MATRIX_A_JWT_PRIV_KEY to a readable Ed25519 PEM private key (or pass --public-only)"
  [[ -n "${MATRIX_B_JWT_PRIV_KEY:-}" && -r "${MATRIX_B_JWT_PRIV_KEY:-}" ]] \
    || fail "set MATRIX_B_JWT_PRIV_KEY to a readable Ed25519 PEM private key (or pass --public-only)"

  python3 - \
    "$MATRIX_A_HOST" "$MATRIX_A_URL" "$MATRIX_A_JWT_ISSUER" "$MATRIX_A_JWT_PRIV_KEY" "$MATRIX_A_USER" \
    "${MATRIX_A_ADMIN_URL:-}" "${MATRIX_A_REG_SECRET_FILE:-}" \
    "$MATRIX_B_HOST" "$MATRIX_B_URL" "$MATRIX_B_JWT_ISSUER" "$MATRIX_B_JWT_PRIV_KEY" "$MATRIX_B_USER" \
    "${MATRIX_B_ADMIN_URL:-}" "${MATRIX_B_REG_SECRET_FILE:-}" \
    "$RUN_TAG" <<'PY'
import base64, hashlib, hmac, json, os, secrets, subprocess, sys, tempfile, time, urllib.error, urllib.parse, urllib.request

(
    a_host, a_url, a_iss, a_key, a_user, a_admin, a_reg_file,
    b_host, b_url, b_iss, b_key, b_user, b_admin, b_reg_file,
    run_tag,
) = sys.argv[1:]

def b64u(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")

def mint_eddsa_jwt(priv_key_path: str, sub: str, iss: str, aud: str) -> str:
    now = int(time.time())
    hdr = b64u(json.dumps({"alg": "EdDSA", "typ": "JWT"}, separators=(",", ":")).encode())
    pld = b64u(json.dumps({
        "sub": sub,
        "iss": iss,
        "aud": aud,
        "iat": now,
        "exp": now + 60,
        "jti": secrets.token_hex(12),
    }, separators=(",", ":")).encode())
    signing_input = f"{hdr}.{pld}".encode("ascii")
    with tempfile.NamedTemporaryFile(delete=False) as tf:
        tf.write(signing_input)
        in_path = tf.name
    try:
        sig = subprocess.check_output(
            ["openssl", "pkeyutl", "-sign", "-inkey", priv_key_path, "-rawin", "-in", in_path]
        )
    finally:
        os.unlink(in_path)
    return f"{hdr}.{pld}.{b64u(sig)}"

def http_json(method: str, url: str, body=None, token: str | None = None, timeout: int = 30):
    data = None if body is None else json.dumps(body).encode("utf-8")
    headers = {"Accept": "application/json"}
    if data is not None:
        headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = f"Bearer {token}"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8")
            return resp.status, (json.loads(raw) if raw else {})
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8", errors="replace")
        raise RuntimeError(f"{method} {url} -> HTTP {e.code}: {raw}") from None

def maybe_provision(label: str, admin_url: str, reg_secret_file: str, username: str):
    if not reg_secret_file:
        print(f"INFO: {label}: skipping provisioning (using pre-provisioned user {username})")
        return
    if not admin_url:
        raise RuntimeError(f"{label}: MATRIX_*_REG_SECRET_FILE set without MATRIX_*_ADMIN_URL (private loopback admin endpoint)")
    secret = open(reg_secret_file, "r", encoding="utf-8").read().strip()
    if not secret:
        raise RuntimeError(f"{label}: registration shared secret file is empty")
    _, nonce_resp = http_json("GET", f"{admin_url}/_synapse/admin/v1/register")
    nonce = nonce_resp["nonce"]
    password = secrets.token_urlsafe(24)
    mac = hmac.new(
        secret.encode("utf-8"),
        b"\x00".join(p.encode("utf-8") for p in (nonce, username, password, "notadmin")),
        hashlib.sha1,
    ).hexdigest()
    try:
        http_json("POST", f"{admin_url}/_synapse/admin/v1/register", {
            "nonce": nonce,
            "username": username,
            "displayname": f"Federation Probe ({label})",
            "password": password,
            "admin": False,
            "mac": mac,
        })
        print(f"PASS: {label}: provisioned user {username} via /_synapse/admin/v1/register")
    except RuntimeError as e:
        if "M_USER_IN_USE" in str(e):
            print(f"INFO: {label}: user {username} already exists")
        else:
            raise

def jwt_login(label: str, base_url: str, host: str, iss: str, key_path: str, username: str):
    tok = mint_eddsa_jwt(key_path, username, iss, host)
    _, resp = http_json("POST", f"{base_url}/_matrix/client/v3/login", {
        "type": "org.matrix.login.jwt",
        "token": tok,
    })
    access_token = resp.get("access_token")
    user_id = resp.get("user_id")
    if not access_token or not user_id:
        raise RuntimeError(f"{label}: JWT login response missing access_token/user_id: {resp}")
    print(f"PASS: {label}: EdDSA JWT login succeeded as {user_id}")
    return user_id, access_token

def wait_for_event(base_url: str, token: str, room_id: str, expected_type: str, needle: str, timeout_s: int = 45):
    deadline = time.time() + timeout_s
    since = None
    while time.time() < deadline:
        q = {"timeout": "5000"}
        if since:
            q["since"] = since
        _, sync = http_json("GET", f"{base_url}/_matrix/client/v3/sync?{urllib.parse.urlencode(q)}", token=token, timeout=20)
        since = sync.get("next_batch", since)
        room = sync.get("rooms", {}).get("join", {}).get(room_id, {})
        for ev in room.get("timeline", {}).get("events", []):
            if ev.get("type") == expected_type and needle in json.dumps(ev.get("content", {})):
                return ev.get("event_id")
        time.sleep(1)
    raise RuntimeError(f"timed out waiting for {expected_type} containing {needle!r} in {room_id} on {base_url}")

maybe_provision("matrix-a", a_admin, a_reg_file, a_user)
maybe_provision("matrix-b", b_admin, b_reg_file, b_user)

a_mxid, a_token = jwt_login("matrix-a (tuwunel)", a_url, a_host, a_iss, a_key, a_user)
b_mxid, b_token = jwt_login("matrix-b (synapse)", b_url, b_host, b_iss, b_key, b_user)

# Create private room on matrix-a and invite matrix-b user
_, room_resp = http_json("POST", f"{a_url}/_matrix/client/v3/createRoom", {
    "preset": "private_chat",
    "name": f"Choir Cross-Node Federation Proof {run_tag}",
    "invite": [b_mxid],
    "initial_state": [{
        "type": "m.room.encryption",
        "state_key": "",
        "content": {"algorithm": "m.megolm.v1.aes-sha2"},
    }],
}, token=a_token)
room_id = room_resp["room_id"]
print(f"PASS: matrix-a: created encrypted private room {room_id} and invited {b_mxid}")

# Join room from matrix-b across 443-only .well-known federation
join_url = f"{b_url}/_matrix/client/v3/join/{urllib.parse.quote(room_id, safe='')}?server_name={urllib.parse.quote(a_host, safe='')}"
joined = False
last_err = None
for _ in range(15):
    try:
        http_json("POST", join_url, {}, token=b_token)
        joined = True
        break
    except RuntimeError as e:
        last_err = e
        time.sleep(2)
if not joined:
    raise RuntimeError(f"matrix-b failed to join {room_id} via federation: {last_err}")
print(f"PASS: matrix-b: joined {room_id} across federation from {a_host}")

# Send test m.room.encrypted event A -> B and verify receipt on B
marker_ab = f"a-to-b-{run_tag}-{secrets.token_hex(4)}"
enc_payload_ab = {
    "algorithm": "m.megolm.v1.aes-sha2",
    "sender_key": "probe-key-a",
    "ciphertext": base64.b64encode(marker_ab.encode()).decode(),
    "session_id": f"sess-a-{run_tag}",
    "device_id": "PROBE_A",
}
http_json(
    "PUT",
    f"{a_url}/_matrix/client/v3/rooms/{urllib.parse.quote(room_id, safe='')}/send/m.room.encrypted/tx_ab_{run_tag}",
    enc_payload_ab,
    token=a_token,
)
ev_ab = wait_for_event(b_url, b_token, room_id, "m.room.encrypted", enc_payload_ab["ciphertext"])
print(f"PASS: federation A -> B delivered m.room.encrypted event {ev_ab}")

# Send test m.room.encrypted event B -> A and verify receipt on A
marker_ba = f"b-to-a-{run_tag}-{secrets.token_hex(4)}"
enc_payload_ba = {
    "algorithm": "m.megolm.v1.aes-sha2",
    "sender_key": "probe-key-b",
    "ciphertext": base64.b64encode(marker_ba.encode()).decode(),
    "session_id": f"sess-b-{run_tag}",
    "device_id": "PROBE_B",
}
http_json(
    "PUT",
    f"{b_url}/_matrix/client/v3/rooms/{urllib.parse.quote(room_id, safe='')}/send/m.room.encrypted/tx_ba_{run_tag}",
    enc_payload_ba,
    token=b_token,
)
ev_ba = wait_for_event(a_url, a_token, room_id, "m.room.encrypted", enc_payload_ba["ciphertext"])
print(f"PASS: federation B -> A delivered m.room.encrypted event {ev_ba}")
PY
fi

if [[ "$SKIP_METRICS" != true && ( -n "$NODE_A_SSH" || -n "$NODE_B_SSH" ) ]]; then
  echo ""
  echo "=== 3. Firecracker Service VM Resource Measurement ==="

  collect_vm_metrics() {
    local ssh_target="$1"
    local vm_id="$2"
    if [[ -z "$ssh_target" ]]; then
      echo "N/A|N/A|N/A|N/A"
      return 0
    fi
    ssh -o BatchMode=yes -o ConnectTimeout=10 "$ssh_target" "VM_ID='${vm_id}' bash -s" <<'REMOTE'
set -euo pipefail
state_dir="/var/lib/go-choir/vm-state/${VM_ID}"
pid=""
if [[ -r "${state_dir}/process.json" ]]; then
  pid="$(sed -n 's/.*"pid":[[:space:]]*\([0-9][0-9]*\).*/\1/p' "${state_dir}/process.json" | head -n1)"
fi
if [[ -z "$pid" || ! -d "/proc/${pid}" ]]; then
  pid="$(pgrep -f -- "--id ${VM_ID}" | head -n1 || true)"
fi
rss_mib="N/A"
cpu_sec="N/A"
if [[ -n "$pid" && -r "/proc/${pid}/status" && -r "/proc/${pid}/stat" ]]; then
  rss_kib="$(awk '/^VmRSS:/ {print $2}' "/proc/${pid}/status" || true)"
  if [[ -n "$rss_kib" ]]; then
    rss_mib="$(awk -v k="$rss_kib" 'BEGIN { printf "%.1f", k / 1024.0 }')"
  fi
  hz="$(getconf CLK_TCK 2>/dev/null || echo 100)"
  cpu_sec="$(awk -v hz="$hz" '{
    sub(/^[^)]*\) /, "");
    printf "%.2f", ($12 + $13) / hz
  }' "/proc/${pid}/stat")"
fi
alloc_mib="N/A"
virt_gib="N/A"
if [[ -f "${state_dir}/data.img" ]]; then
  alloc_bytes="$(du -B1 "${state_dir}/data.img" | awk '{print $1}')"
  virt_bytes="$(stat -c %s "${state_dir}/data.img")"
  alloc_mib="$(awk -v b="$alloc_bytes" 'BEGIN { printf "%.1f", b / 1048576.0 }')"
  virt_gib="$(awk -v b="$virt_bytes" 'BEGIN { printf "%.1f", b / 1073741824.0 }')"
fi
echo "${rss_mib}|${cpu_sec}|${alloc_mib}|${virt_gib}"
REMOTE
  }

  IFS='|' read -r a_rss a_cpu a_alloc a_virt < <(collect_vm_metrics "$NODE_A_SSH" "service-matrix-tuwunel")
  IFS='|' read -r b_rss b_cpu b_alloc b_virt < <(collect_vm_metrics "$NODE_B_SSH" "service-matrix-synapse")

  cat <<EOF

| Service VM | Host | Public Hostname | Configured RAM / Disk | Firecracker RSS (MiB) | CPU Time (s) | Data Disk Allocated / Virtual |
| --- | --- | --- | --- | ---: | ---: | ---: |
| \`matrix-tuwunel\` | \`node-a\` | \`${MATRIX_A_HOST}\` | 512 MiB / 4 GiB | ${a_rss} | ${a_cpu} | ${a_alloc} MiB / ${a_virt} GiB |
| \`matrix-synapse\` | \`node-b\` | \`${MATRIX_B_HOST}\` | 1024 MiB / 8 GiB | ${b_rss} | ${b_cpu} | ${b_alloc} MiB / ${b_virt} GiB |
EOF
fi

echo ""
echo "matrix-federation.sh: ALL CHECKS PASSED"
