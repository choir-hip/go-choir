# The thin-client Autoradio API: programme, queue and speech

Standing: built | kind: exists | settled-by: internal/speechcache, internal/agentcore/api_autoradio_thin.go and their tests, K17 station S2, 2026-12-20 | note: not deployed; no host has a synthesiser configured, so speech answers 503 everywhere until one is

For a device with 512 MB of RAM and a stock reader to share it with (the Kobo
thin client of [K17](../definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md)).
The device does no selection, DJ writing, learning or synthesis. All of that is
the Autoradio desk on the listener's Choir computer. These three routes are
read-only views of the one run sheet the desk already writes and the phone
already plays ([AUTORADIO-SHEET.md](AUTORADIO-SHEET.md)), made small, plus a
server-side speech cache. Code: `internal/agentcore/api_autoradio_thin.go`,
`internal/speechcache/`. Tests: `TestAutoradioThin*` in `internal/agentcore`,
`internal/speechcache`, `TestThinAutoradioRoutesRequireSignIn` in
`internal/apihandler`, `TestProxyThinAutoradioRoutesAuthAndPassThrough` in
`internal/proxy`.

## Auth and routing

The routes ride the generic `/api/` forward (`internal/proxy`
`HandleProtectedAPI`): a signed-in owner session or an API key with
`read:runtime` (a key with only `read:texture` is a 403; a write method with a
read key is a 403). The guest reads the owner from the header the proxy sets
and from nothing else; an unauthenticated request is a 401 whether or not the
entry exists. Registered in `internal/apihandler/routes.go`. The proxy passes
`Range`, `If-None-Match` and the guest's `ETag`, `Accept-Ranges`,
`Content-Range`, `Cache-Control` and status untouched (tested).

## `GET /api/autoradio/thin/programme`

Query: `ahead` (1 to 30, default 12; larger is clamped), `recent` (0 to 3,
default 3). Anything not a whole number in range is a 400.

```json
{
  "version": 41, "sheet_epoch": 0, "generated_at": "2026-12-20T05:00:00Z",
  "position_seconds": 12.5,
  "on_air": { "id": "d-s1", "kind": "story", "state": "on_air", ... } ,
  "queue":  [ { "id": "d-s2", "kind": "story", "state": "ahead", ... } ],
  "queue_total": 40, "next_after": "d-s13", "truncated": true,
  "recent": [ { "id": "d-s0", "state": "heard", "ended": "finished", ... } ],
  "speech": { "available": true, "format": "wav", "content_type": "audio/wav" },
  "limits": { "max_bytes": 32768, "max_ahead": 30, "max_recent": 3, "speech_text_max_bytes": 8192 }
}
```

`on_air` is `null` when nothing is on air; `queue` and `recent` are never
`null`. The order is the desk's play order and is never re-sorted here:
fresh-first is the desk's rule (K17 S0), not this route's. `recent` is the last
heard or skipped entries, oldest first.

One entry:

| Field | Meaning |
| --- | --- |
| `id`, `kind`, `state` | the run sheet's own (`opening`, `transition`, `story`, `clip`, `take`, ...; `ahead`, `on_air`, `heard`, `skipped`) |
| `title` | at most 200 bytes |
| `caption` | the first 160 bytes of the entry's words, on a rune boundary, whitespace folded, `…` when cut: something to show while the audio loads |
| `est_seconds` | the desk's estimate of its length (a clip's includes the clip) |
| `updated_at` | when the story the entry tells was last published (RFC 3339), copied from the desk candidate; absent when the desk had none. This is the story's true age. Entries written before 2026-12-20 do not carry it |
| `speech_url` | `/api/autoradio/thin/speech/<id>`; absent when the entry has no words, or this host cannot synthesise (`speech.available` is false) |
| `source` | `{ref, label}` of the story: `pub:<route>@v<version>` |
| `clip` | a podcast clip entry (`kind: clip`): `{clip_id, url, start, end, lookup}`. **Nothing is stripped**: `url` is the audio address and `start` and `end` the desk's cut, so the device fetches from the listener's own address (dynamic ad insertion differs per request) and relocates the exact bytes with the clip's fingerprint, found by `clip_id` at `lookup` (`GET /api/platform/podcast-clips`, [PODCAST-CLIP-FINGERPRINT.md](PODCAST-CLIP-FINGERPRINT.md)). Ads are not detected or skipped |
| `cites` | at most 3 of `{ref, role, label}` |
| `ended` | on a heard or skipped entry: `finished`, `skipped`, `cut`, `left` or `failed` |

## `GET /api/autoradio/thin/queue`

Query: `limit` (1 to 30, default 12), `after=<entry id>`. Pages the entries
ahead: `{version, sheet_epoch, queue, queue_total, next_after, truncated}`.
`next_after` is the id to pass as `after` for the next page; it is absent on the
last page. An `after` that is not in the queue (played, removed) is a 404: take
the programme again. A malformed `after` is a 400. Cheaper to poll than the
programme.

## Payload bounds

Every JSON response is at most **32 KiB** (`limits.max_bytes`), however many
entries the sheet holds and however large their fields. Each entry is bounded
field by field (above; refs 512 bytes, labels 160), so one entry is under 8 KiB
and a response always holds at least the on-air entry. The queue is cut to fit,
and the cut is stated: `truncated: true`, `queue_total`, and `next_after` naming
the last entry sent. The entry's full words are never sent (`caption` only); the
audio carries them.

Both routes answer `ETag` (weak, from the owner, the sheet's version and epoch,
the parameters, and whether speech is available) and `Cache-Control: private,
no-cache`; a request with a matching `If-None-Match` is a **304** with no body.
`generated_at` is the time of a 200; a 304 keeps the client's.

## `GET`, `HEAD /api/autoradio/thin/speech/{entry id}`

The entry's words as audio. The server looks up the entry on the *caller's own*
sheet (another owner's entry id is a 404), takes its text, and returns the
cached audio or synthesises it. The id is 1 to 64 characters of
`A-Za-z0-9_.-` (else 400); an unknown entry or one with no words is a 404.

| Status | When |
| --- | --- |
| 200, 206 | audio; `Range` is honoured (`bytes=a-b`, `a-`, `-n`), `206` with `Content-Range` |
| 304 | `If-None-Match` matches the `ETag` |
| 416 | an unsatisfiable range |
| 413 | the entry's text is over the speech bound (8 KiB, the run sheet's own entry bound) |
| 503 `{"error":"speech synthesis unavailable"}` | no synthesiser is configured, or the cache cannot open. Never fake audio; nothing is written |
| 502 `{"error":"speech synthesis failed"}` | the engine failed, timed out, exceeded its output bound or returned bytes that are not audio of the configured format. The engine's own words go to the server log only. Nothing is cached, and the next request tries again |

Headers on audio: `Content-Type` (`audio/wav`, `audio/mpeg` or `audio/ogg`),
`ETag` (strong; the hash of the stored bytes), `Accept-Ranges: bytes`,
`Content-Length`, `Last-Modified`, `Cache-Control` (`private, max-age=3600` for
private audio, `public, max-age=86400` for public), `X-Content-Type-Options:
nosniff`, and `X-Speech-Cache: hit` or `miss`. A thin player can seek, resume
and revalidate without fetching the file again.

## The cache and its privacy wall

`internal/speechcache` is a content-addressed store over a pluggable
`Synthesizer`. A `Key` has two constructors and unexported fields, and the zero
key is refused everywhere:

| | public | private |
| --- | --- | --- |
| id | sha256 of (`public`, engine, voice, format, text hash) | sha256 of (`private`, **owner**, engine, voice, format, text hash) |
| files | `<dir>/public/` | `<dir>/private/<hash of owner>/` |
| reachable by | anyone who names the same text | the same owner only |
| holds | text that carries no listener data: a published story, a shared segment. This is the `tts_pub` class of [the Autocapital design](../design/autocapital-compute-credits-and-source-matching-2026-12-20.md) | a personalised DJ line (one that uses what the desk learned about a listener), and every line the desk writes for a listener |

The rules the code and tests hold:

- A private line never enters the shared namespace, and lookups never cross
  scope: the public key, another owner's key and the same owner's other key for
  the same words are all different ids, in different directories.
  `TestSpeechCachePrivateNeverCollidesWithPublicOrAnotherOwner`,
  `TestAutoradioThinPrivateLinesNeverShared`.
- The text must hash to the key it is stored under (`ErrKeyMismatch`), so
  private words cannot be filed under a public key built from other words.
- The route decides the scope, never the client. `thinSpeechPublic` is the one
  rule: today only the programme's own fallback line (`programmeFallbackLine`)
  is public, because it is the only text the desk writes that is the same for
  every listener; two owners with that entry share one synthesis
  (`TestAutoradioThinFallbackLineIsSharedPublicSpeech`). Every other entry is
  private. A later producer of public text (a published story's `tts_pub`
  rendering, K20 C2) builds a `PublicKey` from the public store's text and
  fills the same cache; nothing on the wire changes.
- Eviction is per namespace and by recency: the public namespace is bounded to
  512 MiB and each owner's private namespace to 256 MiB; public churn cannot evict
  a private entry, one owner's writes cannot evict another's, and the entry just
  written is never evicted.
- One synthesis per key at a time: concurrent identical requests wait on one
  call (singleflight), which outlives a waiter that disconnects. A failure is
  not remembered. A restart removes half-written temp files and serves every
  completed entry.

## Plugging in a synthesiser

`speechcache.Synthesizer` is `Engine()`, `DefaultVoice()`, `Format()` and
`Synthesize(ctx, Request) ([]byte, error)`; `Engine()` is part of every key, so
a new engine never answers from an old one's audio. Today's implementation is
`CommandSynthesizer`, configured by the environment of the process that serves
`/api/autoradio/*` (the computer's autoputer). With none set, the host is
`Unavailable` and every speech request is the 503 above.

| Variable | Meaning |
| --- | --- |
| `CHOIR_TTS_CMD` | the argv: words split on whitespace, or a JSON array of strings. `{voice}`, `{format}` and `{out}` are replaced inside an argument. Unset: unavailable |
| `CHOIR_TTS_VOICE` | the default voice, `[A-Za-z0-9][A-Za-z0-9._-]{0,63}` |
| `CHOIR_TTS_FORMAT` | `wav` (default), `mp3` or `ogg`: what the command emits. Not transcoded; the bytes must begin as that format or they are refused |
| `CHOIR_TTS_ENGINE` | the engine and build name in every key (default `cmd:<program>`); change it when the engine or its model changes |
| `CHOIR_TTS_TIMEOUT` | a Go duration, default `120s` |
| `CHOIR_TTS_MAX_BYTES` | the output bound, default 32 MiB |

The command is run with **no shell**: an explicit argv, the text on standard
input (never in an argument), a private temporary directory as its working
directory (removed on every path, so a failing engine leaves nothing), and an
environment of only `PATH`, `LANG`, `TMPDIR`, `CHOIR_TTS_VOICE` and
`CHOIR_TTS_FORMAT`: the process's secrets do not reach the engine. It writes
audio to standard output, or to the path given where the argv names `{out}`. It
is killed at the timeout or at the output bound. A bad configuration (an unknown
format, a missing program, a bad duration) is logged once and is the same 503.
Piper, Kokoro or a TinyVoca server worker fit this contract as a wrapper; a
platform `tts_pub` worker implements `Synthesizer` directly.

The cache lives beside the computer's state file (`autoradio-speech/`).

## What this station does not do

- It does not choose, write or learn. The sheet is filled by the desk through
  `POST /api/autoradio/programme`, whose candidates today come from the paired
  phone's shared Exact code; a server-side candidate assembly for a client with
  no phone is a later station. The thin routes show what the desk has placed.
- It has no write route: a thin client reports nothing here. Settlement stays on
  the phone's ops route; a thin client's playback reports are station S3.
- No ad detection or skipping. A clip entry carries its attribution whole.
- No model is called by these routes; the synthesiser is not a model call of
  ours to rate-limit, and no limit is placed on it beyond the engine's own
  timeout and output bound (a bound on what one request can cost).
