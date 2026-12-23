---
date: 2026-12-23
title: mesm-tts static route and verified deploy helper
class: orange
---
What: The proxy serves the 27 pinned Apache-2.0 `mesm-tts` voice assets
read-only under `/mesm-tts/` from `PROXY_MESM_TTS_ROOT` (default
`/var/www/go-choir/mesm-tts-current`) through a fail-closed allowlist that
equals `MESM_ASSETS` in `mobile/AutoradioLab/mesm-tts.ts`. Only `GET` and
`HEAD` are accepted; every other path (including `espeak.mjs` and
`kokoro-phonemize.mjs`) answers 404 JSON with `Cache-Control: no-store`.
Files get exact media types, `nosniff`, a SHA-256 strong `ETag` and
`Cache-Control: public, max-age=86400`. `scripts/deploy-mesm-tts` parses
`MESM_REVISION` and `MESM_ASSETS` from the shared source, verifies the 27
file counts, sizes and SHA-256 sums, fetches into a local cache or verifies
`--dist`, and atomically swaps `mesm-tts-current`/`mesm-tts-previous` on the
host under `flock` with live route checks and `--rollback`.
[MESM-TTS](../reference/MESM-TTS.md) notes the route and helper.

Why: Choir Desk Listen and the Settings ten-voice picker need the pinned
voice fonts, engines, lexicon and weights served same-origin without GPL
eSpeak NG code, and the host needs a verified, reversible way to install them
(owner request 2026-12-22/23).

Proof: `nix develop --command env GOFLAGS=-mod=readonly go test -race
-count=1 ./internal/proxy/...` and `scripts/deploy-mesm-tts --selftest`
(38 offline checks including allowlist drift, traversal, symlinks, tampered
hashes, failed uploads, lock refusal and rollback). Not proved: the live
deployment and browser audio have not been run yet.

Replaced: nothing.

Undo: revert the commit; the route and helper disappear and any installed
`/var/www/go-choir/mesm-tts-current` tree is then unused.
