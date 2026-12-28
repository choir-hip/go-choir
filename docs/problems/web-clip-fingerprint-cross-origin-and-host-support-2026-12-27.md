# Web podcast clip relocation is blocked on some hosts by CORS and on Content-Range by missing server support (2026-12-27)

Standing: governing | kind: happened | settled-by: a Web clip with a +7 s DAI lead played from the located cut bytes on choir.news for a host without CORS headers (or after a same-origin ranged proxy exists), and a >300 s shift located by total size

## Problem

The Web deck now locates a podcast clip in the served file by fingerprint before playback (`mobile/AutoradioLab/clip-locator.ts` over `clip-fingerprint.ts`). It fetches one ranged window directly from the record's `audio_url` with `fetch` + `Range`, decodes the fetched MP3 with Web Audio, and plays the exact cut bytes. A browser cannot read that ranged response unless the podcast host sends CORS headers, and cannot read `Content-Range` unless the host also exposes it. Unlike the iOS/Android native fetchers, the browser cannot use cross-origin headers or observe the live total file size when they are absent.

## Evidence

- Public `GET https://choir.news/api/platform/podcast-clips?limit=12` on 2026-12-27, then one `Range: bytes=0-0` GET with `Origin: https://choir.news` per distinct host:
  - `sphinx.acast.com`, `dts.podtrac.com`, `traffic.megaphone.fm`, `prfx.byspotify.com`, `www.podtrac.com` answer redirects/206 with `access-control-allow-origin` present in the chain.
  - `media.morningcrew.net`, `anchor.fm` (its CloudFront landing) and `spacenexus.us` answer 206 with no `access-control-allow-origin`; browser `fetch` fails with a type error.
  - None of the inspected 206 responses sends `access-control-expose-headers: Content-Range`, so a browser fetch cannot see the live total used by the locator's >64 KiB file-size drift retry.
- Local headless Chrome over two origins (CORS-enabled host with `Access-Control-Expose-Headers: Content-Range`, synthetic non-musical MP3, +7.3 s lead): the shared locator located the clip in 133 ms (`head_peak=0.82 head_margin=0.41 tail_peak=0.86 offset_s=7.40 ok=true`, cut 30 s / 481,071 bytes); removing CORS or answering 200 both refused with `fetch failed (transport(Failed to fetch))`. This proves the browser decode/cut path, not a live podcast host.
- `internal/proxy` has no ranged audio proxy route today (`grep -R` of podcast routes); the public clips route only serves the JSON rows.

## Belief and remaining error

Belief: direct fetch is enough for CORS-enabled hosts whose DAI shift stays inside the 300 s window (all measured shifts are within 240 s), and the deck's fail-closed path is correct for the rest. The missing piece is a server route. **Concrete need:** a public, unauthenticated same-origin range proxy on choir.news, e.g. `GET /api/platform/podcast-audio?clip=<clip_id>&lo=<byte>&hi=<byte>` (or keyed by an allowlisted/opaque enclosure target), returning 206 with `Content-Range: bytes lo-hi/total` and `Accept-Ranges: bytes` for that one bounded window, refusing 200 fallbacks and non-podcast targets. The browser origin then needs neither host CORS nor `Access-Control-Expose-Headers`, and the locator's total-size drift retry works for every host. Its SSRF/redirect rules and body bound (the locator already bounds the window at 32 MiB) must be designed with the platform, not guessed here.

Remaining error: live-host Web playback with a real CORS host, the proxy route, and Safari/Firefox `OfflineAudioContext` behavior are unproved. Android's platform decoder and a live-host probe are unproved on a device.

Review found that Keep listening during location was silently ignored, the browser read an entire 206 response before truncation, retries could restart the timeout and every held clip could start a decoder. Test a delayed locator, oversized streaming response, exhausted retry deadline and multiple held clips. Publisher-direct playback remains required by the podcast rights decision. A proxy is not approved.

### Previous after Keep listening

The shared bar sends absolute zero after the cut hands off to the episode. The native remote controls know the relocated start, but the shared bar loses it. Test both positive and negative shifts, retaining ordinary absolute seek to zero as a distinct operation.

### Decode and ownership review

The 900-second bound wrongly includes two five-minute search margins. A whole-window AudioBuffer plus resampling copies can exhaust a phone. Decode bounded overlapping frame batches, keeping one final mono buffer. Track held work by queue entry so a reused clip ID survives earlier cleanup but disappears on trim. A late metadata event or fallback must preserve explicit zero and Pause through handoff.
