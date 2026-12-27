#!/usr/bin/env bash
set -euo pipefail
B="$(cd "$(dirname "$0")/.." && pwd)"
python3 "$B/scripts/verify.py" --negative
cat <<'EOF'
Negative controls checked:
- truncated article B frame is exactly 36 bytes and a strict prefix of the approved B frame;
- iOS and Moto rejected it with rc -4 and retained revision rev 239B 27ca467b at total 630;
- offline edits reached no server request and kept local totals 840 / 720 / 810;
- offline relaunch restored saved days 8 at 720 and logged timeout / ECONNREFUSED;
- the sanitized bundle contains no private network address, device UDID or signing material.
EOF
