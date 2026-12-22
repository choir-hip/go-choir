# Reference pages: dependencies newer than training data

Convention (owner, 2026-11-10): a dependency that is newer than a coding
agent's training data (a model, an API, a framework, a runtime) gets one
page here, named in capitals after the dependency (`SYSTEM1.md`, `EXACT.md`).

Each page states:

- what the dependency is, and the version or date observed;
- how we call it, with file:line;
- its limits and prices, each figure marked **verified** (how, when) or
  **relayed-unverified**;
- the rules we follow;
- the mistakes already made;
- sources, with fetch dates.

Upkeep: a page is updated in the same change that changes how we use the
dependency. An agent reads the page before touching the dependency and never
answers a question about it from memory. A figure that cannot be re-checked
stays marked as relayed, never promoted by repetition.

Pages:

- [MESM-TTS.md](MESM-TTS.md) covers candidate Autoradio speech engines, publisher benchmarks and device tests still needed.
- [SYSTEM1.md](SYSTEM1.md): System 1 decision models (Jev today, via OpenRouter): rules, wire shape, surprises, patterns, our measurements; eight evidence subpages in [system1/](system1/).
- [ON-DEVICE-MODELS.md](ON-DEVICE-MODELS.md): models and runtimes for the
  Autoradio phone app, including the 2026-11-25 Android portability matrix and
  its unproved target-device rows (section 14); only Silero and Parakeet EOU
  were measured on a phone by us in the earlier 2026-11-11 work, and the
  Motorola ASR benchmark is in `docs/evidence/model-bench-2026-11-22/`.
- [AUTORADIO-ANDROID-PARITY.md](AUTORADIO-ANDROID-PARITY.md): the checked shipped-iOS journey and native-call inventory for the Motorola, with physical evidence, missing seams and owning stations.
- [EMBEDDINGGEMMA.md](EMBEDDINGGEMMA.md): EmbeddingGemma 2 (Core AI port by Everpaper, macOS 27 only as declared; files, prompts, Matryoshka, licence), the GGUF alternative, the on-device vector store pick (brute force first, sqlite-vec later) and BM25 + RRF hybrid ranking; sources fetched 2026-11-17, nothing measured on a phone.
- [EXACT.md](EXACT.md): the Exact app-shell runtime (pinned commit, model, surprises, decision guide), with subpages in [exact/](exact/): ui-model, native-modules, deck, audio, build-and-ship, testing-and-debugging, internals, gaps, auth-session. The runnable example is [mobile/exact-spike/](../../mobile/exact-spike/README.md).
- [CERAMIC.md](CERAMIC.md): Ceramic, a lexical web search service (English pages, keyword queries, 50 words, 20 results): the call, query rules, errors, limits, price, and what its documents do not say.
- [OPENROUTER-FREE-AND-SYNTHETIC.md](OPENROUTER-FREE-AND-SYNTHETIC.md): OpenRouter's free-model limits (20 a minute; 50 or 1,000 a day), the owner's three catalogued models (Muse Ember 1.1, Flint Latest, Inkling 2 Mini on Synthetic) and Synthetic's allowance; observed 2026-12-09, no model call made.
- [RIVER.md](RIVER.md): River, the host for DeepSeek V4.1 Flash 1017: the one model we use, Chat Completions versus Responses, reasoning values, caching, the gateway variables and the procedure to register the key on Node B (not yet done on 2026-11-14).
- [AUTORADIO-TURNS.md](AUTORADIO-TURNS.md): `POST /api/autoradio/turns`, the Autoradio desk's fast answer: request, server-sent event shapes, records, pool order, measuring (slice 1).
- [AUTORADIO-PROGRAMME.md](AUTORADIO-PROGRAMME.md): `POST /api/autoradio/programme`, the DJ's stretch with one forecast claim per content segment (station L1 of the learning engine): request, events, validators, records, replay.
- [AUTORADIO-SHEET.md](AUTORADIO-SHEET.md): the server run sheet, `GET /api/autoradio/sheet`, `POST /api/autoradio/sheet/ops`, `GET /api/autoradio/sheet/stream`: shapes, dropped reasons, bounds, records, replay (slice D1).
- [autoradio-thin-client.md](autoradio-thin-client.md): `GET /api/autoradio/thin/programme`, `.../thin/queue` and `.../thin/speech/{entry}`: the compact programme and queue for a 512 MB thin client (32 KiB cap, desk order, `updated_at`, clip attribution kept), the server-side content-addressed speech cache (`internal/speechcache`, public versus owner-private namespaces, `ETag`/`Range`), the pluggable `CHOIR_TTS_*` synthesiser and the 503 when none is set (K17 S2).
- [AUTORADIO-EDITION-PICKS.md](AUTORADIO-EDITION-PICKS.md): the phone's edition picks as shared Exact code: the old Swift file's carry-over rule (proof from the account's notebook), and the state table, account by account.
- [PODCAST-CLIP-FINGERPRINT.md](PODCAST-CLIP-FINGERPRINT.md): the podcast clip fingerprint (8 log-mel bands, 10 frames a second, 12 s head and tail), the locate algorithm the phone runs, the clip record fields, how the worker makes and repairs them; conformance fixture in `mobile/fixtures/`; built in a lane, not deployed.
- [CORPUS-REPL.md](CORPUS-REPL.md): the corpus as values in a desk cell: the four verbs, their bounds, the edges that exist, and the custody lines.
- [CAPTURE-FULLTEXT.md](CAPTURE-FULLTEXT.md): the full-text index of captured pages (BM25 over passages, SQLite FTS5 in corpusd): what text a capture holds, the four engines measured on a synthetic corpus and why FTS5, the passage table the vector index will key on, resource projections at 250,000 and a million pages, the catch-up and its restart rules, and the follow-up that removes the title term table's search role.
- [LANE.md](LANE.md): `lane`, copy-on-write git worktrees (two seconds, about 100 MB): how a worktree is made here, the rules, what we do not use.
- [BACKUP-DRIVE.md](BACKUP-DRIVE.md): the ChoirArchive external drive (single copy of the paper's tape, snapshot chunks, capture bodies and a torn state.db copy): what is on it, how it was verified, how to check it.
- [ORDINARY-PROMPT-PATH.md](ORDINARY-PROMPT-PATH.md): the policy for a prompt, in the owner's words (v0 raw, v1 from model weights, v2 at research's first message, one way to open a Texture, Texture woken by messages), where each clause lives in the code, and the tests that pin it.
- [HOME-STATE-LAYOUT.md](HOME-STATE-LAYOUT.md): every path Node B writes durably (owner, uid assignment, size, rewrite-in-place, absolute references), the surprises (the NixOS `postgresql.conf` link, vmctl records beside the VM images, compiled-in paths) and the one named setting per state path. The one-time move into a subvolume it was written for was stopped on 2026-12-08.
- [TINKER.md](TINKER.md): Tinker, Thinking Machines' hosted LoRA training API: what it trains, the one free model (Inkling 2 Mini, 26B, not a phone model), prices, the terms on ownership, download, resale and sensitive data, export, and the rules we follow; read 2026-12-08, nothing run, no account.
- [MLS.md](MLS.md): Messaging Layer Security (RFC 9420) and its post-quantum drafts as read on 2026-12-09: the two services it assumes, what it does not do, who runs it, the draft suites (not registered, not an RFC), the libraries and their gaps. Nothing here uses it; the room protocol sketch recommends it.
- [POST-QUANTUM.md](POST-QUANTUM.md): the post-quantum dependencies a research program recommends (Go stdlib `crypto/mlkem`, `crypto/hpke`, `crypto/mldsa` from Go 1.27, OpenSSH hybrid kex and signature, age, the WireGuard preshared key), the ones not recommended, the defaults we rely on, and the rules; read 2026-12-09, nothing built.
- [COHERE-TRANSCRIBE-2-NANO.md](COHERE-TRANSCRIBE-2-NANO.md): Cohere Transcribe 2 Nano (450M, Apache 2.0, 14 languages, 10 ms word times) as a candidate for the podcast worker and the phone: runtimes, pinned quant revisions, a Mac benchmark against parakeet.cpp on two real episodes, the x86 measuring command, the FluidAudio Core ML route and an iOS station plan; no engine switch, nothing measured on x86 or on a phone (2026-12-08).
- [tstt.md](tstt.md): tstt, the podcast worker's speech recogniser (pinned commit, our word-timestamps patch, the real one-hour limit and the split around it, N jobs on one thread each, the model's hash, licences); measured on Node A 2026-12-09, not yet on the service VM.
- [autocapital.md](autocapital.md): the K20 C1 shadow meter and shadow attribution as built: what the hooks emit, the shadow table, `Attribute` and its rules, the report command, the reconciliation, the reference measurement script, and what none of it does (no account, balance, currency or payout); nothing measured on staging yet (2026-12-20).
