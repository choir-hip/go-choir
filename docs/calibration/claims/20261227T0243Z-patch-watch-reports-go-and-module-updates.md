---
id: 20261227T0243Z-patch-watch-reports-go-and-module-updates
recorded: 2026-12-27T02:43Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.85
settle_by: 2026-12-29T06:30Z
evidence_source: a Patch Watch workflow run on main (schedule or workflow_dispatch) whose step summary contains the "Go toolchain and module updates (not vulnerability status)" section, both module sections (repository root and cmd/desktop), and no incomplete error on a reachable module proxy
status: open
---
Once landed on main, Patch Watch's daily report will include a section distinct from vulnerability status that names the latest stable Go from go.dev against the declared production Go and lists available module updates from `go list -m -u` for the repository root and cmd/desktop (when present), with explicit INCOMPLETE lines and a red run if a source or query fails, without changing any existing patch-sla issue condition. Settled by reading a Patch Watch run on main and its step summary; local fixture tests do not settle it.
