# Capture readiness round trip

Standing: undecided | kind: happened | settled-by: local disposable PostgreSQL and Go race run first at f7a0a847aa and repeated with the shared scope constructor

The failure to catch is a verifier that agrees with its own synthetic page
encoder but refuses real handler output, or accepts a missing middle page.
The platform overlay writes seven invented items through WriteCaptures,
runs the vector worker with a fake embedder, and copies three HTTP handler
response bodies without re-encoding them. The command overlay freezes
the actual generated capture IDs against independently specified clocks.
It requires success for all three pages and refusal without a report for
the first and third pages alone.

Run from the checkout root in the development shell with local disposable
PostgreSQL available. Check both PASS lines. A skipped fixture is no proof.

```bash
set -eo pipefail
export K27_TMP="$(mktemp -d)"
trap 'rm -rf "$K27_TMP"' EXIT
d=docs/evidence/k27-readiness-roundtrip-2026-12-30
python3 - "$d" <<'PY'
import json,os,sys
from pathlib import Path
root=Path.cwd()
m={str(root/pkg/'k27_bridge_test.go'):str(root/sys.argv[1]/(name+'.go.overlay')) for pkg,name in [('internal/platform','producer'),('cmd/choir-k27-freeze','consumer')]}
(Path(os.environ['K27_TMP'])/'overlay.json').write_text(json.dumps({'Replace':m}))
PY
for pkg in internal/platform cmd/choir-k27-freeze; do
GOMAXPROCS=3 GOFLAGS="-p=2 -trimpath -gcflags=github.com/yusefmosiah/go-choir/...=-dwarf=false" go test -overlay "$K27_TMP/overlay.json" -race -count=1 -v -run '^TestK27ReadinessBridge$' ./$pkg
done
```

Both TestK27ReadinessBridge cases passed locally on December 30. Producer
time was 2.66 seconds and consumer time was 0.03 seconds. This checks
compatibility on a controlled clock, with synthetic text and a local
handler request. It establishes neither delivery provenance nor a live
week, model service quality, remote transport or production custody.

The original measurement used an uncommitted overlay on f7a0a847aa.
The files first appeared at e43a84cc4d and the shared owner scope at
6fe6500e6a. Use this checkout for the reproduction. This manual test
calls the handler directly in a local test environment. It does not
check registered routes, middleware or enforced host authentication.
The consumer expects one compact JSON object per line from writeJSON.
