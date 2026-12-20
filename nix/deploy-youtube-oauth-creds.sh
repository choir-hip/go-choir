#!/usr/bin/env bash
# Deploy Shows "Connect YouTube" OAuth credentials to Node B for go-choir-corpusd.
#
# These credentials are intentionally isolated to go-choir-corpusd (never placed
# in go-choir-gateway's gateway-provider.env) so no agent or guest VM can reach
# the OAuth client secret or user refresh-token sealing key.
#
# Reads CHOIR_GOOGLE_YOUTUBE_CLIENT_ID, CHOIR_GOOGLE_YOUTUBE_CLIENT_SECRET,
# CHOIR_GOOGLE_YOUTUBE_REDIRECT_URI (and optional CHOIR_YOUTUBE_TOKEN_KEY and
# CHOIR_YOUTUBE_APP_RETURN_URL) from ${CHOIR_YOUTUBE_ENV_FILE:-./.env} or the
# current environment, writes /var/lib/go-choir/unit-env/corpusd-youtube.env on
# Node B (root:root 0600, hidden from all units via InaccessiblePaths), and
# restarts go-choir-corpusd.
#
# If CHOIR_YOUTUBE_TOKEN_KEY is omitted locally, an existing key already stored
# in /var/lib/go-choir/unit-env/corpusd-youtube.env on the host is preserved so
# sealed grants remain readable; if none exists yet, a fresh 32-byte base64 key
# is generated on the host from /dev/urandom (coreutils head + base64).
#
# Secrets travel over stdin only (never in argv) and are never printed.
#
# Usage:
#   ./nix/deploy-youtube-oauth-creds.sh
#   ./nix/deploy-youtube-oauth-creds.sh node-b
#   ./nix/deploy-youtube-oauth-creds.sh --dry-run
set -euo pipefail

HOST="node-b"
DRY_RUN=0

usage() {
  cat <<'USAGE'
Usage:
  nix/deploy-youtube-oauth-creds.sh [host] [--dry-run]

Environment:
  CHOIR_YOUTUBE_ENV_FILE  Optional base env file. Default: ./.env

Required variables (in env file or environment):
  CHOIR_GOOGLE_YOUTUBE_CLIENT_ID
  CHOIR_GOOGLE_YOUTUBE_CLIENT_SECRET
  CHOIR_GOOGLE_YOUTUBE_REDIRECT_URI

Optional variables:
  CHOIR_YOUTUBE_TOKEN_KEY       32-byte base64 sealing key (preserved or generated on host if omitted)
  CHOIR_YOUTUBE_APP_RETURN_URL  HTTPS app return URL (defaults to https://<redirect-host>/app/shows)
USAGE
}

while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    -*)
      echo "error: unknown flag: $1" >&2
      usage >&2
      exit 2
      ;;
    *)
      HOST="$1"
      shift
      ;;
  esac
done

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="${CHOIR_YOUTUBE_ENV_FILE:-${REPO_ROOT}/.env}"
REMOTE_ENV_DIR="/var/lib/go-choir/unit-env"
REMOTE_ENV_FILE="${REMOTE_ENV_DIR}/corpusd-youtube.env"

if [ -f "$ENV_FILE" ]; then
  set -a
  # shellcheck disable=SC1090
  source "$ENV_FILE"
  set +a
else
  echo "warning: $ENV_FILE not found; relying on exported environment variables" >&2
fi

required=()
for key in CHOIR_GOOGLE_YOUTUBE_CLIENT_ID CHOIR_GOOGLE_YOUTUBE_CLIENT_SECRET CHOIR_GOOGLE_YOUTUBE_REDIRECT_URI; do
  if [ -z "${!key:-}" ]; then
    required+=("$key")
  fi
done

if [ ${#required[@]} -gt 0 ]; then
  echo "error: missing required YouTube OAuth credential(s): ${required[*]}" >&2
  exit 1
fi

check_systemd_env_value() {
  local key="$1"
  local val="$2"
  case "$val" in
    *$'\n'*|*$'\r'*)
      echo "error: ${key} must be a single line" >&2
      exit 1
      ;;
    [[:space:]]*|*[[:space:]])
      echo "error: ${key} must not have leading or trailing whitespace" >&2
      exit 1
      ;;
    *\\*|*\"*|*\'*)
      echo "error: ${key} must not contain backslashes or quotes (unsafe for unquoted systemd EnvironmentFile)" >&2
      exit 1
      ;;
  esac
}

check_https_url() {
  local key="$1"
  local val="$2"
  case "$val" in
    https://*)
      ;;
    *)
      echo "error: ${key} must start with https://" >&2
      exit 1
      ;;
  esac
  case "$val" in
    *[[:space:]]*)
      echo "error: ${key} must not contain whitespace" >&2
      exit 1
      ;;
  esac
}

check_systemd_env_value CHOIR_GOOGLE_YOUTUBE_CLIENT_ID "$CHOIR_GOOGLE_YOUTUBE_CLIENT_ID"
check_systemd_env_value CHOIR_GOOGLE_YOUTUBE_CLIENT_SECRET "$CHOIR_GOOGLE_YOUTUBE_CLIENT_SECRET"
check_systemd_env_value CHOIR_GOOGLE_YOUTUBE_REDIRECT_URI "$CHOIR_GOOGLE_YOUTUBE_REDIRECT_URI"
check_https_url CHOIR_GOOGLE_YOUTUBE_REDIRECT_URI "$CHOIR_GOOGLE_YOUTUBE_REDIRECT_URI"

ENVS=(
  "CHOIR_GOOGLE_YOUTUBE_CLIENT_ID=${CHOIR_GOOGLE_YOUTUBE_CLIENT_ID}"
  "CHOIR_GOOGLE_YOUTUBE_CLIENT_SECRET=${CHOIR_GOOGLE_YOUTUBE_CLIENT_SECRET}"
  "CHOIR_GOOGLE_YOUTUBE_REDIRECT_URI=${CHOIR_GOOGLE_YOUTUBE_REDIRECT_URI}"
)
KEYS=(
  "CHOIR_GOOGLE_YOUTUBE_CLIENT_ID"
  "CHOIR_GOOGLE_YOUTUBE_CLIENT_SECRET"
  "CHOIR_GOOGLE_YOUTUBE_REDIRECT_URI"
)

if [ -n "${CHOIR_YOUTUBE_APP_RETURN_URL:-}" ]; then
  check_systemd_env_value CHOIR_YOUTUBE_APP_RETURN_URL "$CHOIR_YOUTUBE_APP_RETURN_URL"
  check_https_url CHOIR_YOUTUBE_APP_RETURN_URL "$CHOIR_YOUTUBE_APP_RETURN_URL"
  ENVS+=("CHOIR_YOUTUBE_APP_RETURN_URL=${CHOIR_YOUTUBE_APP_RETURN_URL}")
  KEYS+=("CHOIR_YOUTUBE_APP_RETURN_URL")
fi

HAS_LOCAL_TOKEN_KEY=0
if [ -n "${CHOIR_YOUTUBE_TOKEN_KEY:-}" ]; then
  check_systemd_env_value CHOIR_YOUTUBE_TOKEN_KEY "$CHOIR_YOUTUBE_TOKEN_KEY"
  # Validate standard or URL-safe base64 (padded or unpadded, matching
  # youtubeoauth.decodeKey) decodes to 32 bytes without printing the key.
  norm_b64=$(printf '%s' "$CHOIR_YOUTUBE_TOKEN_KEY" | tr -- '-_' '+/')
  case $(( ${#norm_b64} % 4 )) in
    2) norm_b64="${norm_b64}==" ;;
    3) norm_b64="${norm_b64}=" ;;
  esac
  if ! byte_len=$(printf '%s' "$norm_b64" | base64 -d 2>/dev/null | wc -c | tr -d '[:space:]'); then
    echo "error: CHOIR_YOUTUBE_TOKEN_KEY must be valid base64 of 32 bytes" >&2
    exit 1
  fi
  if [ "$byte_len" != "32" ]; then
    echo "error: CHOIR_YOUTUBE_TOKEN_KEY must be base64 of exactly 32 bytes (got ${byte_len:-0})" >&2
    exit 1
  fi
  ENVS+=("CHOIR_YOUTUBE_TOKEN_KEY=${CHOIR_YOUTUBE_TOKEN_KEY}")
  KEYS+=("CHOIR_YOUTUBE_TOKEN_KEY")
  HAS_LOCAL_TOKEN_KEY=1
fi

if [ "$DRY_RUN" -eq 1 ]; then
  echo "YouTube OAuth credential deploy dry-run."
  echo "target: ${HOST}:${REMOTE_ENV_FILE}"
  echo "base_env_file: ${ENV_FILE}"
  echo "configured_keys:"
  for key in "${KEYS[@]}"; do
    printf '  - %s\n' "$key"
  done
  if [ "$HAS_LOCAL_TOKEN_KEY" -eq 0 ]; then
    printf '  - CHOIR_YOUTUBE_TOKEN_KEY (preserve existing on host, or generate 32-byte key if absent)\n'
  fi
  echo "No remote files changed and go-choir-corpusd was not restarted."
  exit 0
fi

echo "Deploying YouTube OAuth credentials to ${HOST}:${REMOTE_ENV_FILE}"

# Secrets travel strictly over stdin, never in remote command arguments.
printf '%s\n' "${ENVS[@]}" | ssh "$HOST" "set -euo pipefail
umask 077
dir='${REMOTE_ENV_DIR}'
target='${REMOTE_ENV_FILE}'
if [ ! -d \"\$dir\" ]; then
  echo \"error: \$dir does not exist on host\" >&2
  exit 1
fi
tmp=\$(mktemp \"\${dir}/.corpusd-youtube.env.XXXXXX\")
trap 'rm -f \"\$tmp\"' EXIT
cat > \"\$tmp\"
if ! grep -q '^CHOIR_YOUTUBE_TOKEN_KEY=.' \"\$tmp\"; then
  existing_key=''
  if [ -f \"\$target\" ]; then
    existing_key=\$(grep -m1 '^CHOIR_YOUTUBE_TOKEN_KEY=.' \"\$target\" || true)
  fi
  if [ -n \"\$existing_key\" ]; then
    printf '%s\n' \"\$existing_key\" >> \"\$tmp\"
  else
    gen_key=\$(head -c 32 /dev/urandom | base64 | tr -d '\n')
    if [ -z \"\$gen_key\" ] || [ \"\$(printf '%s' \"\$gen_key\" | base64 -d | wc -c)\" != \"32\" ]; then
      echo 'error: failed to generate 32-byte CHOIR_YOUTUBE_TOKEN_KEY' >&2
      exit 1
    fi
    printf 'CHOIR_YOUTUBE_TOKEN_KEY=%s\n' \"\$gen_key\" >> \"\$tmp\"
  fi
fi
printf '# Auto-generated by deploy-youtube-oauth-creds.sh - DO NOT COMMIT\n' >> \"\$tmp\"
chmod 600 \"\$tmp\"
chown root:root \"\$tmp\"
mv -f \"\$tmp\" \"\$target\"
trap - EXIT
systemctl restart go-choir-corpusd
systemctl is-active go-choir-corpusd"

echo "Done."
