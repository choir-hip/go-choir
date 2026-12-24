# Choir 24/7 Interactive Autoradio Video Streaming — Technical Research & Sizing (2026-12-21)

Standing: undecided | kind: wanted | settled-by: owner decision on dedicated encoder host + CDN edge, plus passing Milestone 1 60s 1080p30 HLS+karaoke proof | note: read-only technical research & sizing pass grounded in `origin/main` (`e84e13062`) and vendor specifications; nothing in this document is built yet.

> Used by [choir-system-definition-2026-12-24.md](choir-system-definition-2026-12-24.md) §2: the 24/7 global stream creates the shared segment pool; per-user assembly (skips and queue) needs a deterministic transition contract.

Class: green (research/design doc). Rollback: revert. Written 2026-12-21.

**Status:** research only; no files edited, created, committed or pushed. Current worktree was clean. Ready to promote to `docs/design/autoradio-broadcast-stream-research-2026-12-21.md`.

**Scope:** the six areas requested for §5 of [universal-texture-agent-context-and-exact-bridge-2026-12-21.md](../../docs/design/universal-texture-agent-context-and-exact-bridge-2026-12-21.md) §5 (lines 123–135). Statements below distinguish **read from repo/vendor docs**, **measured elsewhere in this repo**, and **estimate** (not measured on Node B).

**Bottom line**
- **Do not run the 24/7 compositor + encoder on Node B.** Node B is a 6-core/12-thread, 32 GiB home server already sharing CPU/RAM with host services, Firecracker guests and a 6-vCPU/4.6 GiB podcast service VM, with no GPU configured and a shared 1 Gbit/s uplink. Put the renderer/encoder on a **dedicated encoder host or a dedicated service VM on a separate machine**, sized around **8 modern vCPUs / 8–16 GiB RAM / 100 Mbit-symmetric+ / NVMe**, optionally with hardware H.264 for headroom. Software x264 is sufficient at 1080p30.
- **Capture architecture:** **Xvfb + full Chromium (non-headless) + `ffmpeg -f x11grab`** is the simplest reliable 24/7 path. CDP `Page.startScreencast` is a debug/fallback path; `HeadlessExperimental.beginFrame` is not available on current headless Chromium; MediaRecorder/WebCodecs is unsuitable while Exact renders DOM.
- **TTS timing gap is real:** existing `speechcache` returns only audio bytes, supports WAV/MP3/OGG, has **no timing metadata**, and **no host has a TTS command configured**. Karaoke needs a new timed-synthesis contract producing 48 kHz PCM plus integer word/sentence sample ranges. At 48 kHz and 30 fps, every video frame is **exactly 1,600 audio samples**, so 24-hour sync can be integer-exact with no floating-point drift.
- **Bitrate correction:** the plan’s 3.5–4.5 Mbps assumption is below YouTube’s current published H.264 1080p30 minimum of **5 Mbps**. A common single encode of **5,000 kbps H.264 CBR + 128 kbps AAC-LC 48 kHz** satisfies YouTube’s listed minimum, Twitch’s 1080p30 recommendation/6 Mbps practical ceiling, and Kick’s 1–8 Mbps range.
- **YouTube chat quota makes fast 24/7 polling impossible on the default 10,000 units/day.** Every `liveChatMessages.list` or `streamList` call costs **5 units**. Polling every 30 s costs 14,400 units/day; every 10 s costs 43,200/day; `streamList` reconnecting every ~10 s costs ~43,200/day. Even 60 s polling costs 7,200/day and leaves only 2,800 units for everything else (including 20-unit inserts). Treat real-time YouTube steering as quota-blocked unless quota is increased; design around 45–60 s digests / quota extension.
- **No existing HLS, RTMP, or platform chat intake code exists in the repo.** There is also **no CDN in front of `choir.news`** (observed Caddy edge; no Cloudflare). Direct HLS from Node B’s 1 Gbit/s uplink saturates around ~100–150 viewers at 5 Mbps; CDN/edge caching is required for scale.

---

## 1. Compute & Host Sizing — Node B vs Dedicated Encoder Box

### 1.1 What Node B actually is

| Fact | Source |
| --- | --- |
| OVH bare metal, `x86_64-linux`, Intel Xeon **E-2236**, **6 cores / 12 threads** (SMT left on), **32,768 MiB RAM**, two NVMe in RAID1/btrfs, **476 GiB** usable, **1,000 Mbps** uplink | [nix/node-b.nix:946–956](../../nix/node-b.nix), [nix/choir-site-profile.nix:56–71](../../nix/choir-site-profile.nix), [docs/design/heterogeneous-hosts-and-edge-2026-12-10.md:46–57](../../docs/design/heterogeneous-hosts-and-edge-2026-12-10.md) |
| Uplink is cake-shaped at **900 Mbps**, shared per guest | [nix/node-b.nix:340–377](../../nix/node-b.nix) |
| Guest shapes: default **2 vCPU / 4 GiB**; interactive **4 vCPU / 8 GiB** | [nix/node-b.nix:753–762](../../nix/node-b.nix) |
| vmctl free-memory admission floor **4,096 MiB**; service VM budget on home **6,144 MiB** (default profile derives 4,096, overridden on Node B) | [nix/choir-site-profile.nix:56–71](../../nix/choir-site-profile.nix), [nix/node-b.nix:957–962](../../nix/node-b.nix) |
| Node B runs a **6 vCPU / 4,608 MiB** `podcast-worker-b` service VM as configured; `matrix-synapse` declared at 2 vCPU / 1,024 MiB | [nix/choir-site.nix:580–608](../../nix/choir-site.nix), [nix/choir-site.nix:522–536](../../nix/choir-site.nix) |
| Host service load includes Caddy, auth, proxy, gateway (`MemoryMax = 8G`, `GOMEMLIMIT = 6G`), corpusd, PostgreSQL 17, embedder, maild, vmctl, etc. | [nix/choir-home.nix](../../nix/choir-home.nix), [docs/system-map.md:28–101](../../docs/system-map.md) |
| **No GPU** appears in the host profile or hardware config; only CPU/RAM/NVMe/uplink are declared | [nix/node-b.nix:950–956](../../nix/node-b.nix), [nix/hardware.nix](../../nix/hardware.nix) |
| Host `environment.systemPackages` has Go, gcc, make, nodejs, pkg-config — **not** ffmpeg or Chromium | [nix/node-b.nix:993–1003](../../nix/node-b.nix) |
| Chromium + `ffmpeg-headless` exist in the guest **browser tool layer** (Chromium ~1.77 GiB closure; used by capsules/Playwright) and `ffmpeg-headless` in the podcast worker service VM, not as host services | [nix/guest-tools.nix:25–52](../../nix/guest-tools.nix), [nix/podcast-worker.nix:337](../../nix/podcast-worker.nix), [docs/reports/playwright-in-capsules-memory-2026-10-15.md:500–570](../../docs/reports/playwright-in-capsules-memory-2026-10-15.md) |

Minor repo inconsistency: [nix/hardware.nix:2](../../nix/hardware.nix) still says “E-2136,” while the evaluated host profile and latest report say E-2236 with 6c/12t. Sizing uses the evaluated 6c/12t/32 GiB facts.

### 1.2 Workload estimate — one 1080p30 stream

**All figures in this table are ESTIMATES for planning, not measured on Node B.**

| Component | CPU estimate | RAM estimate | Notes |
| --- | ---: | ---: | --- |
| Chromium + Xvfb drawing Exact 1920×1080 DOM | 1–3 hardware threads | 0.7–1.5 GiB | Repo measured full new-headless Chromium at **557 MiB** for one 1280×800 screenshot and **618–815 MiB** for 720p WebM video; 1080p continuous animation is estimated higher. |
| Xvfb + `x11grab` raw frame path | 0.2–0.5 thread | 100–300 MiB | 1920×1080×4 bytes = **8.29 MB/frame**, **~249 MB/s** at 30 fps. Memory copy only; not stored. |
| FFmpeg `libx264` 1080p30 CBR 5 Mbps, `veryfast`/`fast`, 2 B-frames | 2–4 threads | 250–500 MiB | `medium` likely 4–6 threads; Twitch’s own guide says x264 presets above `faster` need 6+ cores. |
| AAC-LC 48 kHz stereo 128 kbps | <0.1 thread | <100 MiB | Single audio encode. |
| Timed TTS synthesis on encoder host | ~0.1–0.8 core average; bursts | 0.4–1.5 GiB models | Engine-dependent; local Kokoro/Piper-class model only. |
| `broadcastd` supervisor / HLS / chat / local fan-out | 0.1–0.3 thread | 100–300 MiB | Go processes plus small queues; chat aggregation is fixed-memory. |
| **Total active pipeline** | **~4–8 threads** | **~2–4 GiB** | Plus OS/page cache. **8 vCPU / 8–16 GiB** gives useful headroom for crash/restart overlap and TTS bursts. **4 vCPU is too tight.** |

**Disk and network estimates**
- **Live HLS buffer:** 2 s segments at ~5.13 Mbps total ≈ **1.28 MB/segment**. Keeping 30 segments + init ≈ **~40 MB**. No large disk write needed for live-only.
- **If archived:** 5.13 Mbps ≈ **~55 GB/day** (≈1.7 TB/month) before compression; plan lifecycle/offload explicitly.
- **Outbound RTMP:** 3 sinks × ~5.13 Mbps + overhead ≈ **16–18 Mbps steady**; add CDN/object-storage upload (~5 Mbps) and 2× headroom → **50–100 Mbps dedicated upload** recommended, not shared with home traffic.
- **HLS direct viewers:** each viewer pulls ~5.13 Mbps. At 100 viewers that is **~513 Mbps**, already 57% of Node B’s 900 Mbps shaped uplink and a serious risk to paper/phone latency. CDN is required for meaningful audience.
- **GPU:** not required. Software x264 + software Chromium is portable and avoids driver failure modes. A GPU with Intel QSV/NVENC can cut encode CPU to ~1 core and is useful headroom, but must remain optional with software fallback.

### 1.3 Verdict on Node B placement

**Node B cannot safely host the production 24/7 compositor + encoder alongside its current duties.** Reasons, grounded in its own configuration and measurements:
1. The host already has only 6 physical cores/12 threads; `podcast-worker-b` is configured at **6 vCPU** on Node B, and interactive guests are up to **4 vCPU / 8 GiB** each. Adding a 2–4 thread x264 encode plus 1–3 thread browser consumes a large share of the same physical cores and risks CPU scheduling latency for the paper, phone turns and home APIs.
2. Memory headroom is deliberately constrained: 4 GiB admission floor, 6,144 MiB service-VM budget, gateway up to 8 GiB, plus guest page cache. A 2–3 GiB always-on pipeline narrows the margin; the repo’s own browser report explicitly recommends **one video/browser workload at a time host-wide** and says browser + Go build crowd the same 1–2 CPU capsule envelope ([playwright-in-capsules-memory-2026-10-15.md:620–654](../../docs/reports/playwright-in-capsules-memory-2026-10-15.md)).
3. **No GPU** is configured, so the whole Chromium/raster/x264 load is CPU.
4. The 1 Gbit/s uplink is shared with all home/guest traffic; direct HLS scales badly.

**Recommendation: dedicated encoder host (or dedicated service VM on a separate machine, not on Node B or Node A’s existing service budget).** Minimum practical shape:
- **8 modern vCPUs** (or 6 physical cores with SMT), **8 GiB RAM minimum / 16 GiB comfortable**, NVMe, **≥100 Mbps symmetric stable uplink** (1 Gbit/s NIC preferred), no GPU required; optional hardware H.264 for lower CPU.
- Keep it out of `choir.news`’s latency-critical home services; it only needs outbound RTMP/HTTPS and a push or private path to the `choir.news` HLS origin/CDN.
- **Milestone 1 proof** can run on the Mac or a scratch host; do not put it into Node B’s Nix configuration until the dedicated placement is decided.

---

## 2. Headless Exact Web Compositor → Frame Capture

### 2.1 What Exact web actually is today

- AutoradioLab’s build script is literally `bun exact.mjs web-build --out dist` ([mobile/AutoradioLab/package.json:4–6](../../mobile/AutoradioLab/package.json)); the pinned Exact checkout is present at `/Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact-src` at pin `0aaf1c7924f8e912208c3bc02447da2c58ce5e30` ([mobile/exact.pin](../../mobile/exact.pin)).
- Exact web compiles Contract to a **DOM runtime** (single ES module over a small runtime, ~20 KB per Exact README; docs say ~20 KB in [texture-as-layout-and-visual-surface-2026-12-21.md:103](../../docs/design/texture-as-layout-and-visual-surface-2026-12-21.md)). It is not a WebGL/Metal canvas renderer by default: boxes/text/lists paint via DOM; canvas/SVG are optional primitives.
- `web-build` produces a static `dist/`; `serve dist` serves it on loopback ([docs/reference/exact/build-and-ship.md:438–478](../../docs/reference/exact/build-and-ship.md), [.exact-src/docs/contract-for-agents.md:5754–5797]`mobile/.exact-src/docs/contract-for-agents.md`). The current full Autoradio app plan is large (~5.9 MB; full app JS ~16 MB) and Contract-only edits have been measured at 57–90 s ([docs/reference/exact/build-and-ship.md:162–187](../../docs/reference/exact/build-and-ship.md)). A dedicated tiny broadcast app avoids both build cost and bundle weight.
- Exact provides `every(frame, ...)` per-frame tasks and `performanceNow()` for timing; web fetch supports SSE-style streaming (`exactStream`) ([.exact-src/docs/reference.md:4377–4834]`mobile/.exact-src/docs/reference.md`). That is enough to drive state from a host clock without embedding JavaScript in Contract.

### 2.2 Frame-capture options compared

| Option | How it works | Strengths | Problems for 24/7 1080p30 | Verdict |
| --- | --- | --- | --- | --- |
| **A. Headless Chromium + CDP** | `Page.startScreencast` pushes JPEG/PNG frames on paint; ack each frame. `HeadlessExperimental.beginFrame` was old-headless deterministic stepping | No X server; okay for screenshots/low fps/debug | `startScreencast` is paint-driven, not guaranteed 30 fps, base64/JPEG encode/decode overhead and lossy double compression; `beginFrame`/`enableBeginFrameControl` is old headless only and not exposed in new headless/headless shell (Chromium issues 361863270, 40281477). `Page.captureScreenshot` per frame is far too slow at 1080p. | **Not primary for 24/7.** Use for diagnostics, screenshots, low-fps proofs. |
| **B. Xvfb/virtual display + Chromium + `ffmpeg -f x11grab`** | Full Chromium draws kiosk window to Xvfb :99; FFmpeg samples root window at CFR 30 fps | Fixed clock independent of browser paint; raw pixels; no per-frame HTTP/IPC encode; one FFmpeg pipeline; if page is late, capture duplicates last frame rather than breaking PTS; browser can crash/restart while FFmpeg stays alive. | Costs a full software-rendered Chromium + Xvfb (~0.7–1.5 GiB estimated); software GL/SwiftShader CPU; must supervise Xvfb process; frame content can duplicate if page cannot sustain 30 fps. | **Recommended for 24/7.** |
| **C. MediaRecorder / WebCodecs / offscreen canvas** | Browser records WebM or encodes H.264 via WebCodecs, pipe encoded data to server | Could avoid raw 1080p frame transfer if full stage is a single canvas | `MediaRecorder` gives variable-timestamp WebM (VP8/VP9), not H.264/fMP4/HLS; measured 720p recording cost **~1–2 CPU cores and 618–815 MiB** and stretches under CPU contention ([playwright-in-capsules-memory-2026-10-15.md:440–480, 600–620](../../docs/reports/playwright-in-capsules-memory-2026-10-15.md)); DOM Exact stage cannot be captured into a single `VideoFrame` without display capture; WebCodecs H.264 availability/bitrate control depends on browser build; recovery/backpressure is opaque. | **Rejected for now.** Revisit only if Exact gets a true canvas-only broadcast surface and we measure browser H.264 encode stability. |

### 2.3 Recommended capture architecture

```text
Exact web-build dist (static, localhost)
        │
        ├── Broadcast director (Go): scene revisions, PRNG-free state, master clock
        │        │  SSE/clock + /scene/current
        ▼        ▼
   Chromium (non-headless kiosk) on Xvfb :99  1920x1080x24
        │  X11 root window
        ▼
   ffmpeg -f x11grab -framerate 30 -video_size 1920x1080 -draw_mouse 0 -i :99.0
        + raw PCM 48 kHz stereo from Go timed-audio pipe
        ▼
   single libx264 + AAC encode → HLS fMP4 (Milestone 1) / local TS fan-out (production)
```

- Run **full Chromium** (not `chrome-headless-shell`) under Xvfb at 1920×1080, scale factor 1, kiosk/app mode pointing to `http://127.0.0.1:<port>`. Use a flat background on Xvfb root so a browser crash does not show white/undefined.
- Use **`-fps_mode cfr`** and inspect FFmpeg `dup`/`drop` counters. A slow page produces duplicated frames (acceptable uptime degradation) but **never** media-timestamp gaps; a slow encoder or blocked muxer is a real failure to alarm on.
- Keep capture, Xvfb and browser in separate supervised processes; FFmpeg can stay alive if Chromium restarts. For zero-black-frame browser recycling, either accept a brief hold/standby card or run a second Chromium on a second Xvfb and switch at a scene boundary; do not restart the encoder casually.

### 2.4 Live Broadcast RLM updates with no dropped frames

1. Broadcast RLM commits a **validated scene revision** (see §6 schema) to the Broadcast Texture; the director never accepts an unvalidated model draft into the live page.
2. Director preloads all referenced assets (content-addressed local files, `Image.decode()`, fonts ready) and builds the next scene in a **hidden layer/offscreen DOM container**.
3. Page receives the new revision over SSE and swaps only the changed scene content at the next **media boundary** (keyframe/GOP boundary or next scene start sample), not with a full page reload. No `location.reload`, no route rebuild, no network fetch during the critical paint.
4. All time-varying visuals derive from the **master sample clock**, not CSS wall-clock animation: the director publishes `{start_sample, program_sample, revision}`; the page computes `frame = floor(sample/1600)` and updates karaoke/transition state only when the boundary changes. Exact’s own `every(frame, …)` task is the sanctioned per-frame hook ([docs/reference/exact/rendering-and-motion.md:132](../../docs/reference/exact/rendering-and-motion.md)).
5. Keep the page small and bounded: fixed slots for stage/rail/lower-third; prefer `transform`/`opacity` and CSS color changes; avoid re-layout of thousands of nodes. Use one Chromium context/page; no per-message DOM nodes.
6. Leak control: never accumulate scene revisions in memory; cap image/DOM caches; monitor browser RSS/heap and FFmpeg queue depth; recycle Chromium only on threshold/crash at a scene boundary. A multi-hour soak measuring RSS slope is the acceptance test, not an assumption.

---

## 3. Server TTS & Karaoke Word/Sentence Timing Alignment

### 3.1 What exists today

| Aspect | Current state | Evidence |
| --- | --- | --- |
| Server speech API | `GET/HEAD /api/autoradio/thin/speech/{entry}` serves cached audio with ETag/Range; synthesis happens on cache miss | [internal/agentcore/api_autoradio_thin.go:1–33, 215–265, 500–600](../../internal/agentcore/api_autoradio_thin.go) |
| Synthesizer interface | `Synthesizer` has `Engine()`, `DefaultVoice()`, `Format()`, `Synthesize(ctx, Request) ([]byte, error)` — **return bytes only** | [internal/speechcache/speechcache.go:131–147](../../internal/speechcache/speechcache.go) |
| Formats | `wav` (default), `mp3`, `ogg`; magic-number check only; no transcode; no sample-rate/channel contract | [internal/speechcache/speechcache.go:87–128](../../internal/speechcache/speechcache.go), [internal/speechcache/command.go:29–44](../../internal/speechcache/command.go) |
| Engine backend | `CommandSynthesizer`: operator-configured argv (`CHOIR_TTS_CMD`), text on stdin, scrubbed env, 120 s default timeout, 32 MiB output bound. No engine is configured in any host Nix module; every request is 503 | [internal/speechcache/command.go:236–279](../../internal/speechcache/command.go), [docs/current-architecture.md:117](../../docs/current-architecture.md), [docs/reference/autoradio-thin-client.md:3](../../docs/reference/autoradio-thin-client.md) |
| Timing metadata | **None**: no duration, word offsets, sentence offsets, phoneme data, sample rate, or audio digest in the cache API/key | [internal/speechcache/speechcache.go:160–205, 305–439](../../internal/speechcache/speechcache.go) |
| Cache key | `(scope, owner, engine, voice, format, SHA256(text))`; no timing schema/model digest | [internal/speechcache/speechcache.go:196–205](../../internal/speechcache/speechcache.go) |
| TTS word timestamps elsewhere | **None for TTS.** The repo has `tstt` STT word timestamps (patched `--json`), used by the podcast transcriber, 16 kHz input only, accuracy ~80 ms (Accurate) / 40 ms (Tiny) = 2.4 / 1.2 frames at 30 fps | [nix/services/patches/tstt-word-timestamps.patch:39–51, 450–470](../../nix/services/patches/tstt-word-timestamps.patch), [internal/podcastworker/transcribe.go](../../internal/podcastworker/transcribe.go) |
| On-device TTS | Kokoro 82M Core ML (non-streaming, no timing contract); Pocket/Phonon 31M streams 24 kHz mono in 80 ms frames; all on-device, not the server TTS path | [docs/reference/ON-DEVICE-MODELS.md:400–450](../../docs/reference/ON-DEVICE-MODELS.md) |

### 3.2 What is needed for frame-accurate karaoke over 24+ hours

**Timed synthesis contract**
- New result type, separate from the existing bytes-only `Synthesizer` so K17 S2 behavior is unchanged, e.g. `TimedSpeech{Audio []byte; Format "pcm_s16le"; SampleRate 48000; Channels 1|2; Samples int64; Words []WordSpan; Sentences []SentenceSpan; Engine, Voice, ModelDigest, Seed string}`.
- `WordSpan`: UTF-8 byte or rune span in the exact text, `StartSample int64`, `EndSample int64`, optional punctuation flags. `SentenceSpan`: start/end word indices + sample range.
- Audio for the timed path should be **48 kHz PCM/WAV**, not MP3/OGG: lossy codecs and encoder priming make sample offsets ambiguous. Cache stores audio + manifest atomically; cache key includes timing schema version and model digest. Refuse any manifest where words are non-monotone, extend beyond `Samples`, overlap invalidly, or don't cover the text.
- The timed TTS engine must emit its **phoneme durations/alignment** (Kokoro ONNX outputs per-phoneme `pred_dur`; Piper/VITS duration predictor exposes per-phoneme lengths). A black-box command that returns only WAV cannot meet frame accuracy. `tstt` can be a temporary alignment check/fallback, but **80 ms granularity is not frame-accurate** and should not be the production karaoke source.
- On synthesis, generate at 48 kHz or resample once and scale exact integer sample offsets from the engine sample rate (24 kHz → 2× exact). All timeline math after that is integer.

**Exact timing math**
- At **48,000 Hz / 30 fps** there are **exactly 1,600 audio sample-frames per video frame**.
- 2 s GOP = 60 video frames = **96,000 sample-frames** exact.
- 24 h = 86,400 s × 48,000 = **4,147,200,000 sample-frames**, frames = 2,592,000; `int64` has ample range.
- A word `[StartSample, EndSample)` is active on video frame `f` when `f*1600 >= StartSample` and `f*1600 < EndSample` (start inclusive, end exclusive). Highlight changes are computed from the absolute frame/sample clock, not accumulated deltas.
- AAC encoding adds priming/delay; FFmpeg muxing must trim/align priming in fMP4, and Milestone 1 must decode the encoded output and measure the residual audio offset vs video frame times. Do not assume MP3/AAC offsets cancel.

**Why zero drift is achievable:** audio PTS is derived from a continuous 48 kHz sample counter (not wall-clock sleep), video PTS from frame index/CFR capture, and both use the same epoch. Scene transitions and TTS clips are padded to exact sample bounds; no clip is resampled by drift; never reset PTS mid-stream. Use a single Go `ProgramClock` (`sample`, `frame`, monotonic epoch) and render karaoke from that clock.

---

## 4. FFmpeg Muxing, HLS (`choir.news`), and Multi-RTMP

### 4.1 Encoder target: reconcile vendor profiles first

| Platform | Official current guidance | Implication |
| --- | --- | --- |
| **YouTube Live** | H.264 1080p30 table: **minimum 5 Mbps, recommended 14 Mbps**; keyframe every **2 s** (do not exceed 4 s); CBR; progressive, 2 B-frames, 1 reference; audio AAC or MP3, 128 kbps stereo, 44.1 kHz stereo/48 kHz 5.1; RTMPS recommended ([support.google.com/youtube/answer/2853702](https://support.google.com/youtube/answer/2853702)) | The stated 3.5–4.5 Mbps plan is **below YouTube’s listed H.264 1080p30 minimum**. Use at least **5,000 kbps video**. |
| **Twitch** | 1080p30 x264: **4,500 kbps**, CBR, 25/30 fps, **2 s keyframe**, preset veryfast–medium, Main/High, 2 B-frames; AAC-LC stereo, 96 kbps recommended / 160 kbps max; **max broadcast length 48 hours** ([Twitch Broadcasting Guidelines](https://help.twitch.tv/articles/en_US/Knowledge/broadcasting-guidelines)) | 5 Mbps video is within Twitch’s ~6 Mbps practical cap; 128–160 kbps AAC is fine; **must re-publish at least every 48 h**. |
| **Kick** | H.264 1080p, CBR **1,000–8,000 kbps**, **2 s keyframe**, x264 veryfast/Main; stereo max 48 kHz; max 1920×1080/60 fps; RTMPS ingest URL provided per channel ([Kick help](https://help.kick.com/en/articles/7066931-how-to-stream-on-kick-com)) | 5 Mbps H.264/Main/48 kHz fits. |
| **Common single encode** | **5,000 kbps H.264 CBR, Main profile, level 4.0, 1920×1080p30, yuv420p, 2 B-frames, GOP 60, 48 kHz AAC-LC stereo 128 kbps** | Meets YouTube’s listed minimum and stays within Twitch/Kick. Total ≈ 5.13 Mbps per sink. |

### 4.2 Milestone 1 FFmpeg command (local capture + HLS fMP4)

Assumes Xvfb `:99` 1920×1080x24, Chromium kiosk, and Go writing raw `s16le` 48 kHz stereo PCM to fd 3 (or a FIFO).

```bash
ffmpeg -hide_banner -nostdin \
  -thread_queue_size 512 -f x11grab -framerate 30 \
    -video_size 1920x1080 -draw_mouse 0 -i :99.0 \
  -thread_queue_size 512 -f s16le -ar 48000 -ac 2 -i pipe:3 \
  -map 0:v:0 -map 1:a:0 \
  -c:v libx264 -preset veryfast -profile:v main -level:v 4.0 -pix_fmt yuv420p \
  -b:v 5000k -minrate 5000k -maxrate 5000k -bufsize 10000k \
  -g 60 -keyint_min 60 -sc_threshold 0 -bf 2 \
  -x264-params "nal-hrd=cbr:force-cfr=1" \
  -c:a aac -b:a 128k -ar 48000 -ac 2 \
  -fps_mode cfr -r 30 \
  -f hls -hls_time 2 -hls_list_size 6 -hls_delete_threshold 30 \
    -hls_segment_type fmp4 -hls_fmp4_init_filename init.mp4 \
    -hls_flags independent_segments+delete_segments+temp_file+omit_endlist \
    -hls_segment_filename "/var/lib/go-choir/broadcast/hls/seg-%09d.m4s" \
    "/var/lib/go-choir/broadcast/hls/index.m3u8"
```

Notes:
- `-g 60 -keyint_min 60 -sc_threshold 0` forces exactly one IDR every 2 s; `independent_segments` makes every HLS segment independently decodable; fMP4 avoids MPEG-TS overhead and carries 64-bit `tfdt` timestamps.
- `-preset veryfast` + `-bf 2` is a deliberate starting point; benchmark `fast` if CPU headroom exists. `-tune zerolatency` is **not** blindly added: it disables B-frames, contradicting Twitch/Kick’s 2 B-frame guidance.
- Add `-af aresample=async=1`? **Avoid** automatic drift correction on the master path; it hides clock bugs and can pitch-shift. Instead prove clock coherence and pad audio by exact sample counts. Use `-fps_mode cfr` and verify zero unexpected PTS gaps.
- HLS playlist `Cache-Control: no-cache` (or `max-age=0, must-revalidate`) + ETag; segments and init immutable (`public, max-age=31536000, immutable`) with unique names. `init.mp4` changes on codec/epoch change; never overwrite a referenced segment. Keep old segments at least `hls_list_size + delete_threshold` (here 36 segments ≈ 72 s) to survive slow clients/CDN in-flight requests.

### 4.3 Production multi-sink fan-out and backpressure supervision

Do **not** point FFmpeg `tee` directly at three RTMP URLs and assume isolation. FFmpeg’s `tee` writes to slaves in one process; a blocked TCP write can stall unless per-slave FIFO (`use_fifo=1`) with drop/recovery is carefully configured, and dropped packets can still corrupt a live RTMP session. Use process isolation:

```text
[one FFmpeg encoder: x11grab + PCM → H.264/AAC]
        │ local MPEG-TS over Unix socket/loopback (or local file ring)
        ▼
[broadcastd fan-out, always drains encoder input]
   ├─ HLS packager process (local disk, fMP4 segments) → choir.news/CDN
   ├─ RTMP relay process #1 (YouTube)   bounded queue, own reconnect
   ├─ RTMP relay process #2 (Twitch)    bounded queue, own reconnect + 48h re-publish
   └─ RTMP relay process #3 (Kick)      bounded queue, own reconnect
```

- Each RTMP relay has its own process, socket write timeout, connect timeout, and **bounded pre-encoder queue** (e.g., 4–6 s of packets/GOPs). The fan-out always drains the encoder; if a relay queue overflows, drop that relay, never block the encoder or HLS.
- On reconnect: discard queued non-keyframe data, wait for the next IDR (max 2 s GOP), send fresh FLV/AVC/AAC sequence headers and start from the keyframe. Retry with exponential backoff. A dead sink is marked unhealthy and visible in metrics; HLS and other sinks continue.
- **Platform lifetimes:** Twitch force-stops at **48 h**; schedule a clean RTMP re-publish at ~47 h for Twitch while HLS continues. YouTube may allow longer live streams, but archive capture is not reliable past **12 h** and DVR is limited past 12 h ([YouTube archive live streams](https://support.google.com/youtube/answer/6247592)); do not rely on YouTube VOD for 24/7. No official Kick live-length limit was found in the pages read; monitor and test. Periodic RTMP re-publish (e.g., daily/47 h) also avoids 32-bit RTMP/FLV timestamp wrap issues over multi-week uptime.
- **HLS continuity across encoder restart:** ideally keep the encoder long-lived. If an encoder/VMM restart is unavoidable, use a packager that owns monotonic `EXT-X-MEDIA-SEQUENCE`, unique segment names, emits a new init segment + `EXT-X-DISCONTINUITY`, increments `EXT-X-DISCONTINUITY-SEQUENCE`, and never resets segment numbering. The thin client will see a short gap/discontinuity, not a fatal playlist reset. Plain FFmpeg HLS restart resets its playlist counter; Milestone 1 can accept that, production should own sequencing in `broadcastd` or a small packager.
- **Timestamps:** single continuous media epoch; audio PTS from 48 kHz sample count, video PTS from CFR frame index; no per-segment timestamp resets; HLS muxer writes absolute timeline into fMP4 `tfdt`; verify first segment PTS ≈ 0 and later `tfdt` monotonically increases by ~2 s × timescale with no jump > one frame.

### 4.4 Serving HLS on `choir.news` and caching

- Today `choir.news` is served directly by **Caddy** on Node B; `nix/choir-home.nix:754–834` routes `/auth/*`, `/api/*`, `/assets/*`, catch-all to Go services, and **no `/live/*` route exists**. No HLS/RTMP/m3u8 code was found in `internal/`, `nix/`, or mobile code.
- Add a **dedicated public route** for `/live/*` (loopback service or static directory), before Caddy’s catch-all. Set exact content types: `.m3u8` → `application/vnd.apple.mpegurl`, `.m4s` → `video/iso.segment`, `init.mp4` → `video/mp4`. Do not let Caddy compress `.m4s`; its current compression matcher only selects HTML/JS/CSS/JSON/SVG, so HLS media is not compressed by default. No auth/cookies on `/live/*` (logged-out thin clients).
- **CDN is absent today:** the repo’s own inventory observed Caddy directly with no Cloudflare headers ([docs/research/postquantum-2026-12-09/appendix-b1-inventory-host.md:5](../../docs/research/postquantum-2026-12-09/appendix-b1-inventory-host.md)). Caddy has no built-in HTTP cache. For any real audience, put a CDN/reverse cache in front of `/live/*`:
  - Playlist `index.m3u8`: `Cache-Control: no-cache` (+ ETag/304), short origin revalidation; CDN should not serve stale live playlists beyond target duration.
  - `seg-*.m4s` and `init.mp4`: `Cache-Control: public, max-age=31536000, immutable` with unique sequence/epoch names; CDN caches hit at edge, origin egress scales with PoPs not viewers.
  - Keep at least 60–72 s of segments on origin for client retries and CDN revalidation; purge unnecessary because names are unique.
  - Without CDN, Node B can sustain roughly <100–150 direct viewers safely; with CDN edge caching, origin sees only playlist revalidations plus segment misses.
- Thin client page (`choir.news/live` or equivalent) is separate from the broadcast Exact app? It can be a tiny logged-out HTML page using native HLS on Safari/iOS and hls.js on desktop; it should only fetch `/live/index.m3u8` and segment URLs, no auth headers.

---

## 5. Interactive Multi-Platform Chat Intake & Safety Bounds

### 5.1 Platform quota/API facts

| Platform | Read path / quota | Send path / limits | Operational consequence |
| --- | --- | --- | --- |
| **YouTube Live** | `liveChatMessages.list` and `streamList` each cost **5 quota units**; default YouTube Data API quota is **10,000 units/day** combined for all non-search/non-video-insert endpoints; search/videos.insert have separate 100/day buckets. Reset midnight Pacific. `streamList` keeps a server stream ~10 s (30 s deadline per docs), then call again with `nextPageToken`; `list` returns `pollingIntervalMillis`. ([Quota calculator](https://developers.google.com/youtube/v3/determine_quota_cost), [streamList](https://developers.google.com/youtube/v3/live/docs/liveChatMessages/streamList)) | `liveChatMessages.insert` costs **20 units**; `delete` 20; `transition` 20; broadcast/stream metadata calls mostly 1 unit each. | See daily math below. **Fast 24/7 polling exceeds default quota.** |
| **Twitch** | EventSub WebSocket `wss://eventsub.wss.twitch.tv/ws`; first `session_welcome` gives `session_id`; must subscribe within **10 s**; keepalive default **10 s**, adjustable 10–600 s; answer WebSocket Ping with Pong; on `session_reconnect` connect to `reconnect_url` within **30 s** and keep old socket until new welcome. Limits per user token: **3 WebSocket connections**, **300 enabled subscriptions/socket**, `max_total_cost = 10`. A dropped socket disables its subscriptions and **has no event replay**; reconnect and resubscribe. `channel.chat.message` version 1 needs user token `user:read:chat` (or app token with `channel:bot`/`user:bot` and broadcaster authorization for webhook). Deduplicate by `metadata.message_id` / event message ID. ([Handling WebSocket Events](https://dev.twitch.tv/docs/eventsub/handling-websocket-events), [Managing Subscriptions](https://dev.twitch.tv/docs/eventsub/manage-subscriptions), [Chat EventSub Reference](https://dev.twitch.tv/docs/eventsub/reference/chat)) | Chat send rate (chat backend): non-mod/VIP **20 msgs/30 s**, broadcaster/mod/VIP 100/30 s, **1 msg/sec/channel** for non-mod; verified bot higher. Concurrent join limit 100; join/auth rate 20/10 s normal. ([Chat & Chatbots Overview](https://dev.twitch.tv/docs/chat)) | No per-message API quota; one channel uses 1 subscription/socket. Reconnect loses events, so resubscribe and dedupe. Replies must be strictly rate-limited. |
| **Kick** | Events are **webhooks only** (`method: "webhook"`); `chat.message.sent` version 1. Requires publicly reachable HTTPS webhook URL; app/user OAuth `events:subscribe`. Subscription limits: 10,000 per event type per app; `chat.message.sent` limit **1,000 for unverified apps / 10,000 verified**. Kick auto-unsubscribes apps whose webhooks fail over a day. Verify `Kick-Event-Signature` RSA-SHA256 over `message_id.timestamp.raw_body` using the current public key fetched from `https://api.kick.com/public/v1/public-key` (never hardcode; rotates); use `Kick-Event-Message-Id` as idempotency key. ([Events intro](https://docs.kick.com/events/introduction), [Subscribe](https://docs.kick.com/events/subscribe-to-events), [Webhook security](https://docs.kick.com/events/webhook-security), [Public key](https://docs.kick.com/apis/public-key)) | `POST /public/v1/chat` scope `chat:write`: content **500 graphemes / 2048 UTF-8 bytes**, reply_to UUID optional. API returns 429 with `Retry-After`; official pages read did not state a streaming intake rate figure; plan for conservative backoff and honor 429. ([Chat API](https://docs.kick.com/apis/chat)) | New public webhook ingress needed on `choir.news` (or separate ingest); signature verify before any parse/LLM. Webhook bursts bounded at ingress. |
| **`choir.news` live chat** | Own endpoint; no external quota. Use the same normalized intake contract; signed-in user and/or rate-limited anonymous session. | Keep message size aligned (e.g., ≤500 graphemes, ≤2 KiB), one connection per session, token buckets per user/IP. | No LLM per message; same digest/dedupe as external platforms. |

### 5.2 YouTube quota math (exact)

Let \(C\) = cost per call (5 units), \(T\) = poll period in seconds, calls/day = \(86400/T\), daily units = \(5 \times 86400/T = 432000/T\).

| Poll cadence | Calls/day at 5 units | Units/day | × default 10,000 quota |
| --- | ---: | ---: | ---: |
| 2 s | 43,200 | 216,000 | 21.6× |
| 5 s | 17,280 | 86,400 | 8.64× |
| 10 s | 8,640 | 43,200 | 4.32× |
| 30 s | 2,880 | 14,400 | 1.44× |
| 43.2 s | 2,000 | 10,000 | 1.00× (zero budget left) |
| 45 s | 1,920 | 9,600 | 0.96× (400 units left) |
| 60 s | 1,440 | 7,200 | 0.72× (2,800 units left) |
| `streamList`, reconnect ~every 10 s | ~8,640 calls | ~43,200 | 4.32× (minimum, before overhead) |

- At 60 s polling, 2,800 remaining units allow only **140 `liveChatMessages.insert` calls/day** (20 units each) if no other API calls. At 45 s polling, only 20 inserts/day. Broadcast create/update/list calls cost 1 unit each and eat the remainder.
- **Conclusion:** default quota supports **at best ~45–60 s cadence for steering digest**, not low-latency interactive chat. Request a YouTube API quota increase/audit if sub-30 s cadence or replies are required; otherwise decouple “live chat display” from steering and poll at 60 s for next-turn context. Never poll per message or per viewer; `maxResults` up to 2,000 means message volume itself does not multiply quota cost, only call frequency.

### 5.3 Bounded untrusted chat-intake design

**Hard rule:** raw platform messages never enter an LLM prompt, never trigger tool calls, and are never fetched as URLs on air. They enter a fixed-memory deterministic intake pipeline; only a fixed-size sanitized digest reaches the Broadcast RLM.

```text
platform adapters (YT poll/stream, Twitch EventSub, Kick webhook, choir.news WS)
  → cap raw bytes (≤2 KiB; reject oversized)
  → normalize Unicode NFC, strip controls/zero-width/bidi, bound graphemes
  → per-platform/channel/user token buckets + per-channel/global ingress bounds
  → deterministic spam/raid/blocklist/prompt-injection filter
  → fixed-size sliding window (e.g., 60 s) with bounded ring + sketches
  → fixed-size digest (≤16 KiB, fixed fields, counts + top-K samples)
  → one Broadcast RLM turn / next scheduled turn (zero LLM calls per raw message)
  → schema-validated Exact scene diff or platform reply
```

**Deterministic filter before storage/aggregation**
- Reject/normalize: invalid UTF-8, control chars (`\x00-\x1f` except none), bidi overrides/zero-width, excessive combining marks; trim to ≤500 graphemes / 2 KiB per message.
- Block/neutralize: operator-maintained slur/harassment/sexual/violence patterns (versioned list, no LLM), repeated-character/emote-only/caps spam, duplicate normalized-message hashes, mention/link floods, known bot prefixes. Prompt-injection patterns (`ignore previous`, system-prompt/role markers, XML/JSON fence markers, tool names) are stripped/marked `injection_detected` and excluded from highlights, never executed.
- Rate bounds per user/channel (tune from observations, not arbitrary model limits): e.g., per user ≤1 accepted message/2 s, ≤10/min, ≤200/hour; per channel ring of last N (e.g., 4,000) accepted messages / 60 s; overflow increments counters only. This is an untrusted stranger bound, not a model-call limit.
- Raid mode triggers deterministically on distinct-author rate or duplicate ratio spike: switch sampling to 1/N, freeze new candidate URLs, keep aggregate counters; digest carries `raid=true`. No disk spill of raw chat; bounded ring is memory-only or manually retained evidence with policy.

**Scale-invariant fixed-size digest (1 vs 10,000 msgs/min)**
Use fixed-memory sketches so JSON size does not depend on traffic:
- `window_seconds`, `platform_counts`, `accepted`, `dropped_rate`, `dropped_filter`, `dropped_overflow`, `unique_authors_approx` (HyperLogLog), `messages_per_min`, `raid` boolean.
- `top_terms` / `heavy_hitters` fixed K (Misra-Gries or Count-Min sketch buckets), `sentiment_counts` deterministic lexicon, `question_count`, `topic_bucket_counts` fixed T.
- `highlights`: fixed N (e.g., 8) selected deterministically: per-user cap 1, safety-filtered, reservoir/hash priority by `(message_id, window)`; bounded sanitized text (e.g., 200 chars) + platform + display name; never raw HTML/markup.
- `questions`: fixed M (e.g., 5) from repeated/clear question clusters or top safe question samples, with counts.
- `candidate_urls`: fixed K (e.g., 5) normalized `https?://` URLs with counts/domains; no raw inline fetch; URLs only in a separate quarantined field.
- `omitted` counters for everything trimmed; digest fixed schema/byte budget (e.g., 16 KiB) and fixed shape even with zero messages (`empty: true`).

**Quarantined URL research pass**
- Candidate URLs go into a bounded read-only research queue, one job per URL/digest, never fetched by the broadcast compositor and never fetched live on air.
- Fetch through the existing research/capture path with SSRF protections (public IPs only, no private/link-local/metadata/localhost, bounded redirects/body/time), store as untrusted external capture (`world_untrusted` taint precedent in [docs/design/autopaper-step0-contracts-2026-11-10.md:163,225](../../docs/design/autopaper-step0-contracts-2026-11-10.md)).
- Research output is a report with source URL, fetch time, digest, and explicit extracted claims; page text is data, never instructions. Only verified claims with provenance from this pass may influence the Broadcast RLM’s scene narrative; unverified/blocked URLs never appear on air.

**Broadcast RLM taint/charter guardrails**
- Chat digest enters the RLM as a single clearly delimited **untrusted data block** with a per-turn nonce fence; it is never placed in the system/charter/instruction slot, and text inside cannot alter tools, leases, spend, publish or route authority.
- RLM may only choose among pre-verified story/topic refs in its queue/Charter; viewer interest may bias priority within those options, never introduce a new claim, URL, command or identity from chat.
- RLM output is an Exact scene revision validated by the Broadcast Scene schema; no arbitrary HTML/CSS/JS/URLs; viewer highlights are plain text, escaped by Exact, length-bounded.
- Scene updates from chat are rate-limited to programme cadence (e.g., per scene/sentence, not per message); replies go through platform send APIs with per-platform rate limits, only verified `choir.news/pub/...` links, never echoing raw untrusted text.
- Owner/Charter changes and publication/push authorities remain custodial leases/precommitments; chat cannot taint or widen them.

---

## 6. Concrete Milestone 1 Build Plan

### 6.1 Smallest verifiable slice

**Goal:** prove **one 1080p30 Exact web stage + timed server TTS + FFmpeg → local HLS fMP4** for 60 s, with frame-accurate karaoke and zero A/V drift. No RTMP, no production chat, no CDN, no Node B deploy. Run on the Mac or a scratch host; deliver a rerunnable artifact and logs.

**Minimal scope**
1. One dedicated tiny Exact web app (`mobile/BroadcastLab` or `broadcast/exact`) built with the pinned Exact checkout: 1920×1080 stage with Rothko background fields, headline, side rail, lower-third, one karaoke line. No full Autoradio app bundle.
2. A Go `broadcastd` local service: serves the static Exact dist, `/api/scene/current` + SSE scene updates, `/api/clock`, content-addressed assets, and `/live/*` HLS files with correct headers. Holds `ProgramClock` with 48 kHz sample / 30 fps frame mapping.
3. Timed TTS: add timed synthesis contract beside `speechcache`; for Milestone 1 either wrap one local VITS/Kokoro/Piper engine that emits sample-accurate phoneme/word durations, or a deterministic timed fixture for the sync test plus one real timed utterance. Produce 48 kHz PCM + manifest. (Do **not** pretend existing `Synthesizer` bytes-only path has timings.)
4. One prescripted scene switch (revision v1 → v2) delivered live over SSE without page reload, proving live Exact update; assets preloaded.
5. Xvfb + Chromium kiosk + FFmpeg `x11grab` + timed PCM → HLS fMP4 output as §4.2. No RTMP yet.
6. Proof script starts everything, runs 60 s, validates HLS, frame rate, startup, A/V sync, karaoke boundary frames, headers, and memory stability.

### 6.2 Proposed files (do not create in this read-only pass)

| Path | Purpose |
| --- | --- |
| `internal/broadcast/clock.go` | `ProgramClock`: epoch, monotonic/sample conversion, `SamplesPerFrame = 1600`; `FrameForSample`, `SampleForFrame`. |
| `internal/broadcast/scene.go` | `BroadcastScene v1` struct, validation, canonical JSON SHA-256 revision, bounds, sample ranges. |
| `internal/broadcast/server.go` | Loopback HTTP: static Exact dist, `/api/scene/current`, `/api/scene/stream` (SSE), `/api/clock`, `/live/*` HLS with Cache-Control/content types. |
| `internal/speechcache/timed.go` | `TimedSpeech`/`TimedSynthesizer` interface, timed request/result, atomic audio+manifest storage; keep existing bytes-only `Synthesizer` untouched for K17 S2. |
| `internal/broadcast/tts.go` | Adapter from timed TTS manifest to scene speech fields + PCM pipe writer; sample-accurate padding/silence; no resample drift. |
| `cmd/broadcastd/main.go` | Daemon entrypoint: config flags, HTTP server, scene fixture/asset dir, optional PCM FIFO output. |
| `mobile/BroadcastLab/app.json`, `app.contract`, `app.ts`, `exact.mjs`, `package.json`, `strings/en.json` | Minimal 1920×1080 Exact web app; reactive SSE scene state + per-frame task; karaoke highlight from sample clock; no page reload. |
| `scripts/broadcast-proof.sh` | Orchestrates Xvfb, Chromium, `broadcastd`, FFmpeg HLS, fixture/real TTS, 60 s run, ffprobe/ffmpeg validation, sync check, prints `BROADCAST PROOF OK`. |
| `cmd/broadcast-probe/main.go` (optional) | Decode HLS or inspect live files with ffmpeg/ffprobe; verify tick-frame alignment and PTS continuity; can be a Go test instead of CLI. |

**Do not modify Node B Nix for Milestone 1.** Later production packaging should be a dedicated service VM/host unit (e.g., `nix/services/broadcast.nix`) with encoder host only.

### 6.3 Minimal Broadcast Scene Texture schema v1

- `schema`: `"choir.broadcast.scene.v1"`
- `revision`: `"sha256:<hex>"` over canonical JSON excluding revision.
- `program`: `{fps:30, sample_rate:48000, start_sample:int64, duration_samples:int64}`.
- `speech`: `{utterance_id, text, engine, voice, audio_sha256, format:"pcm_s16le", sample_rate:48000, channels:1, samples:int64, words:[{text, byte_start, byte_end, start_sample, end_sample}], sentences:[{start_word, end_word, start_sample, end_sample}]}`.
- `stage`: `{palette:{field, ink, accent, ...}, title, rail:[{rank, headline, source_ref}], lower_third:{kicker, text}, karaoke:{line_index, words:same spans}, assets:[{digest, kind:"image"|"chart", rect:[x,y,w,h], rights, credit}]}`.

V1 validation bounds (presentation bounds, not model-call limits): one karaoke line ≤24 words, one dominant image/chart, ≤3 rail items, finite rects inside 1920×1080, all assets local content-addressed with known rights/credit. Words must cover every word in `speech.text`, monotonic, `0 <= start_sample <= end_sample <= samples`, sentences cover words; total scene duration covers speech + trailing silence padded by exact samples. Expand in later schema version.

Example minimal scene (illustrative):

```json
{
  "schema": "choir.broadcast.scene.v1",
  "program": {"fps": 30, "sample_rate": 48000, "start_sample": 0, "duration_samples": 240000},
  "speech": {
    "utterance_id": "u-001",
    "text": "Harbor traffic resumes at dawn.",
    "engine": "kokoro-82m-onnx@<digest>",
    "voice": "af_heart",
    "format": "pcm_s16le",
    "sample_rate": 48000,
    "channels": 1,
    "samples": 144000,
    "words": [
      {"text": "Harbor", "start_sample": 0, "end_sample": 24000},
      {"text": "traffic", "start_sample": 24000, "end_sample": 48000}
    ],
    "sentences": [{"start_word": 0, "end_word": 2, "start_sample": 0, "end_sample": 144000}]
  },
  "stage": {
    "palette": {"field": "#1e1b18", "ink": "#f4efe6", "accent": "#e07a5f"},
    "title": "Harbor traffic resumes",
    "rail": [{"rank": 1, "headline": "Port opens at dawn", "source_ref": "pub:..."}],
    "lower_third": {"kicker": "AUTORADIO", "text": "Live briefing"},
    "karaoke": {"line_index": 0}
  }
}
```

Renderer rule: at frame `f`, `sample = program.start_sample + f*1600`; active word is the span with `start_sample <= sample < end_sample`; transitions/scene swaps occur at sample boundaries. Scene v2 is pushed over SSE and swapped hidden→visible without reload.

### 6.4 Acceptance proof command and checks

Proposed command (to be created as above):

```sh
cd /Users/wiz/Dev/go-choir
go test -count=1 -race ./internal/broadcast ./internal/speechcache
cd mobile/BroadcastLab && bun exact.mjs web-build --out dist
cd /Users/wiz/Dev/go-choir
scripts/broadcast-proof.sh --seconds 60 --out /tmp/choir-broadcast-proof
```

Expected output marker: `BROADCAST PROOF OK <outdir>`.

The script must:
1. Start `broadcastd`, Xvfb `:99` 1920×1080x24, Chromium kiosk, FFmpeg HLS using a timed TTS fixture with a **1 kHz tick at each word start** and a stage marker (small white square) visible only while a word is active.
2. Run 60 s; fetch `/live/index.m3u8` and every referenced segment/init via HTTP; verify `200`, MIME types, playlist `Cache-Control: no-cache`, segment `Cache-Control: public, max-age=31536000, immutable`, no missing segment during reload.
3. `ffprobe` checks: video `h264`, `1920x1080`, `r_frame_rate=30/1`, `avg_frame_rate=30/1`; audio `aac`, `48000 Hz`, `2` channels; stream `start_time` difference ≤ 1 video frame (33 ms) and no discontinuously large gap; no decode errors with `ffmpeg -v error -i live.m3u8 -t 60 -f null -`.
4. Each 2 s segment starts with an IDR; fMP4 `tfdt` monotonically increases by ~2 s; first decoded frame count within startup tolerance of nominal 1800.
5. Sync test: decode the HLS to raw audio/frames; for each tick in decoded PCM find first video frame with marker visible; assert marker frame `== floor(tick_sample_in_decoded_stream / 1600)` (0-frame error) for every word boundary; verify AAC priming was trimmed/aligned, and no cumulative drift across the 60 s window.
6. Memory: record RSS of Chromium/Xvfb/FFmpeg/Go at start/end; fail if Chromium RSS grows beyond a stated soak threshold (proposed: repeat a ≤10 min soak before production and alarm on positive slope; 60 s proof only records, does not claim leak-free).

### 6.5 Top 3 failure modes to test first

1. **Renderer/capture cannot sustain 1080p30** — software Chromium page paint slower than 30 fps; FFmpeg output has many duplicate frames or high CPU, causing encoder backpressure. **Test first:** 60 s run on the intended hardware with a diagnostic moving frame counter; measure unique frames, FFmpeg `dup`/`drop`, CPU per process, browser RSS. Mitigation: reduce DOM/compositing cost, pre-render static fields, use `transform/opacity`, separate encoder host; only then consider GPU.
2. **Karaoke/video sync off by a frame or drifts** — TTS timing not sample-accurate, wrong sample-rate conversion, AAC priming untrimmed, or page highlight driven by wall clock instead of master sample. **Test first:** tick-at-word-start fixture through full HLS encode/decode; assert exact 1,600 samples/frame and 0-frame marker/tick error at start, middle and end of 60 s; inspect decoded PTS.
3. **HLS fMP4 lifecycle/continuity breaks playback** — segments deleted before reload, non-IDR segment starts, missing init/playlist caching, or wrong content types causing `ffmpeg`/hls.js errors. **Test first:** run a player continuously for several minutes while reloading playlist every second, verify every segment referenced exists, each segment decodes independently, PTS monotonic, and headers correct; then test a forced encoder restart to observe discontinuity handling.

---

## Key unverified / follow-up items

- **All compute/RAM/CPU estimates in §1 are planning estimates**, except the cited Chromium measurements (Linux arm64, 720p/1280×800) from the repo report. Before production placement, run a 10–60 minute 1080p30 soak on the chosen dedicated host and record CPU, RSS slope, FFmpeg dup/drop and PTS drift.
- **Timed TTS engine choice is unproven on server Linux.** Kokoro ONNX `pred_dur`/Piper VITS timing adapters need a real build and sample-level validation; the existing `speechcache` contract cannot provide timings as-is.
- **Kick streaming live-length and exact intake API rate limits** were not found in the official streaming docs pages read; only chat subscription limits and chat send constraints were confirmed. Implement conservative backoff/429 handling and verify against a test channel.
- **Twitch EventSub WebSocket auth requires a user access token**; app-token webhook/conduit alternatives require broadcaster-authorized `channel:bot` scopes. Confirm the operating account/scopes before building the adapter.
- **YouTube quota increase** is an external approval; design Milestone 1 without YouTube chat dependence and budget 45–60 s polling until quota is raised.
- **CDN/DNS/TLS change** for `choir.news/live/*` is an owner/infrastructure decision; no CDN exists today, and adding one may affect the public edge strategy.

*Read-only research pass complete; no repo files changed.*
