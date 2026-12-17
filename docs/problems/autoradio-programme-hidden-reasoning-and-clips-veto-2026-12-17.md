# Site-placed computer status, Autoradio programme hidden reasoning, and podcast clips veto (2026-12-17)

## Problem

Three live defects were observed on 2026-12-17 against `https://choir.news` and the owner's iPhone diagnostic report (`autoradio-diag-20261217T090642Z.json`):

1. **Remote site-placed computers reported `state: "stopped"` and stale `realization_epoch`:** Both `GET /api/compute/status` and `GET /api/computers/{id}/lifecycle/status` reported `state: "stopped"` and `realization_epoch: 2065` for the owner's computer (`computer-03335285269bdba4f94377e56879f9e6`) and `d@e` while both were running live on `node-a` at placement epoch 4 and boot epoch 2144.
2. **`POST /api/autoradio/programme` took 30–48 s per call:** Five consecutive programme calls took 47,925 ms, 46,187 ms, 46,148 ms, 38,399 ms, and 30,084 ms; concurrently, `GET /health` in the phone's diagnostic log showed 26,208 ms and 14,362 ms latencies.
3. **Zero podcast clips emitted across 62 playback events:** Despite 59–64 valid, relocatable public clips (18 matching top-40 front stories) being fetched by the phone and included in the programme prompt, every programme call emitted zero `podcast_clip` segments.

## Evidence

- **Status endpoints:** `internal/proxy/compute_status.go` (`HandleComputeStatus`, `userComputersForStatus`) and `internal/proxy/computer_lifecycle.go` (`HandleComputerLifecycle` when `action == "status"`) read only Node B's local `vmctl` ownership registry (`LookupDesktopContext` / `LookupComputerContext` / `ListOwnershipsContext`) and never consulted `placements` or the placed site's live status.
- **Programme latency (`node-b` gateway journal + `node-a` guest console, 2026-12-17 08:53–09:03Z):** All 5 calls ran `river/deepseek-ai/DeepSeek-V4.1-Flash-1017` with `reasoning=low`, `stream=true`, no tools, generating 4,031–7,160 `tokens_out` for 2.5–6.0 kB of JSON text. `first_segment` took 25.8–40.4 s because ~3.4k–5.6k hidden reasoning tokens ran before the first content delta, and `api_autoradio_programme.go` never mapped `ReasoningOff` to `TextStreamRequest.ReasoningOff: true` while `modelpolicy` forced `autoradio_programme` to `low`. Additionally, capped stretches returned before recording `c.usage = resp.Usage`, logging `tokens_in=0 tokens_out=0`.
- **`GET /health` stalls (`node-b` Caddy log + `node-a` vmctl/guest logs):** Across all 349 `GET /health` requests on 2026-12-17, Node B Caddy served every request in 3–30 ms (4 ms for the two requests finishing 31–36 ms after programme #1 and #2 completed). Guest `/health` responds in <5 ms with a 1 s `healthStoreBudget`. The 14–26 s `/health` stalls happened client-side before reaching Caddy (head-of-line queuing behind the 46–48 s programme POST in the phone's Exact/network stack).
- **Zero podcast clips:** Guest logs confirmed `askPodcastClips` succeeded via site relay on port 8086 in 6–12 ms with 0 refusals, and gateway logs showed `system_chars=13634` (base 12,339 B + clips prompt), proving clips were offered in all 5 calls. However, `internal/appdesk/firstparty_prompts/autoradio_programme.md:15` stated `"Mail and podcasts are not in this programme yet, so do not pretend to have them."`, directly contradicting the appended `autoradio_programme_clips.md` (`"you may also write one more kind, podcast_clip ... zero is fine"`).

## Belief

- Routing status reads through a read-only home `vmctl` combined-status endpoint (that queries `SiteClient.Status` over WireGuard with bounded timeouts and read-only site `VerifyVM` when a computer is placed on a remote site) fixes stale `stopped`/epoch reports without giving the proxy the instruction key or mutating site state.
- Switching `autoradio_programme` default reasoning to `off` (matching `autoradio` fast turns, already admitted by `gateway/handlers.go:489` for no-tools autoradio-pool calls) removes the 25–40 s hidden-reasoning stall, and removing the base prompt's podcast veto with positive clip placement instructions unblocks `podcast_clip` emission.

## Remaining error

- Client-side request serialization in the phone app that caused `/health` to queue behind a long POST is out of server scope and tracked separately on Track B; shortening programme calls from 30–48 s to single-digit seconds reduces its symptom immediately.
- Live staging verification (deployed `GET /api/compute/status`, `GET /api/computers/{id}/lifecycle/status`, `POST /api/autoradio/programme` latency and emitted `podcast_clip` segments) is owed after landing.
