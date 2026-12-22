---
date: 2026-12-22
title: choir CLI default computer selection, computers list and use command
class: orange
---
What: The `choir` CLI remembers a computer target instead of requiring a computer ID
on every call. The credentials file (`~/.config/choir/credentials`, still mode 0600)
gains an optional `default_computer` field and `choir use <id|primary|personal|name>`
resolves the selector against the owner's `/api/compute/status` list and saves the
stable computer ID without touching the saved key or host. `choir computers` lists
the owner's computers with ID, friendly desktop/name, role, warmness class and
state, marking the effective default. Target precedence is explicit `--computer` >
`CHOIR_COMPUTER` > `CHOIR_REPORTS_COMPUTER` > credentials `default_computer`. A
non-`computer-...` target (`primary`, `personal`, or a case-insensitive friendly
name/label/desktop) resolves via the computers list and fails closed on an unknown
or ambiguous name, listing the matches/available computers. `choir login` keeps an
existing `default_computer` only when it appears in the newly authenticated
account's complete computers list, and for an owner-wide device key with no
surviving default it saves the computer automatically only when there is exactly
one personal (non-protected) computer; it never auto-selects a `public_platform`
or `critical_protected` Paper computer and prints a `choir use` hint when multiple
computers or only protected computers exist. A degraded `/api/compute/status`
status or an incomplete-list warning (`user computer list unavailable`) fails
closed: login selects nothing and name/alias resolution and `choir use` refuse
with the warning text rather than guessing. A resolved `computer-...` ID fills
the URL path, request body and `X-Choir-Computer` header together for
computer-targeted commands and MCP tools, so `choir computer status --computer
primary` and `choir computer status` with a saved default agree everywhere; the
`primary` alias no longer falls back to another personal computer when the
primary desktop is protected (`personal` keeps the generic fallback). The saved
`default_computer` is used only with the credentials file's own key, never with
an env/flag-supplied key, and `choir paper` ignores it and
`CHOIR_REPORTS_COMPUTER` entirely (only explicit `--computer` or
`$CHOIR_COMPUTER`, then the platform roster). `choir files put --local report.pdf
Reports/report.pdf` works with zero target flags. The server's fail-closed rule
in `internal/proxy/api_key_computer_authority.go` is unchanged: an owner-wide key
still must name a computer on every targeted request.

Why: The owner asked to send a file to their Choir computer without looking up a
computer ID ("Ease of use matters"), while keeping the server-side safety that an
owner-wide key cannot accidentally write to the Paper computer.

Proof: not proved on live host yet (local -race tests pass). Failure-list-first tests
in `cmd/choir/computers_test.go` and `cmd/choir/login_test.go` cover backward-compatible
credentials without `default_computer`, target precedence, `choir use` saving with
0600 mode and preserved key/host, friendly-name/primary resolution with fail-closed
ambiguous/unknown errors and protected-primary refusal, login auto-selection,
list-verified default preservation, protected/ambiguous refusal, degraded/partial
list refusal, `choir paper restart` ignoring the saved personal default, resolved
path/body/header parity for aliases and saved defaults (CLI and MCP), env/flag key
override not inheriting the saved default, `choir computers` markers, and zero-flag
`choir files put` resolving `X-Choir-Computer`.

Replaced: Every `choir` invocation requiring an explicit `computer-...` ID or
`CHOIR_COMPUTER` env value to target an owner-wide key's computer.

Undo: revert the commit. Existing credentials files with a `default_computer` field
remain valid JSON for older CLI builds, and the server enforcement was not changed.
