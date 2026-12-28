# Signed-in free accounts cannot enter the clean player at the root

On 920aa8c4c4 the registered proxy routes returned HTTP 200 HTML for both
`/` and `/read?page=%2Fpub%2Ftexture%2Fexample`. Both bodies contained
“This account has no cloud computer yet.” Neither request attempted a
vmctl resolve. A status-only smoke test would accept a notice as the app.

Reproduce from the repository root with disposable auth and vmctl fixtures.
The probe checks the zero-resolve invariant and logs the response classification.
It deliberately does not require the current broken page to remain.

```sh
d=$(mktemp -d)
probe="$PWD/docs/evidence/exact3-clean-journey-2026-12-27/free-document-probe.go.txt"
printf '{"Replace":{"%s/internal/proxy/k26_probe_test.go":"%s"}}' "$PWD" "$probe" >"$d/overlay.json"
go test -p 1 -overlay "$d/overlay.json" -run '^TestK26FreeDocumentProbe$' -v -count=1 ./internal/proxy
```

[Observed output](../evidence/exact3-clean-journey-2026-12-27/free-document-20261228.log).
The route table in `internal/proxy/guest_reach.go` sends these paths to
`HandleComputerSurface`. The signed-in handler resolves a computer before
serving a document. The permanent notice is intentional for cloud-only
work. The public player and reader must remain available to a free account.

At M3.5 serve the public client shell independently of guest entitlement.
Keep cloud API checks intact. Require the deployed client revision, visible
player or resolved story, preserved query and no VM creation for a fresh
free account. Repeat with signed-out and entitled sessions, reload and Back.
Keep publication HTML, association files, auth callbacks, API, media and
embeds separate. This probe establishes local routing only. No live account,
production routing change or successful cutover is claimed.
