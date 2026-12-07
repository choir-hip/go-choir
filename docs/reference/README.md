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
- [RIVER.md](RIVER.md): River, the host for DeepSeek V4.1 Flash 1017: the one model we use, Chat Completions versus Responses, reasoning values, caching, the gateway variables and the procedure to register the key on Node B (not yet done on 2026-11-14).
- [AUTORADIO-TURNS.md](AUTORADIO-TURNS.md): `POST /api/autoradio/turns`, the Autoradio desk's fast answer: request, server-sent event shapes, records, pool order, measuring (slice 1).
- [AUTORADIO-PROGRAMME.md](AUTORADIO-PROGRAMME.md): `POST /api/autoradio/programme`, the DJ's stretch with one forecast claim per content segment (station L1 of the learning engine): request, events, validators, records, replay.
- [AUTORADIO-SHEET.md](AUTORADIO-SHEET.md): the server run sheet, `GET /api/autoradio/sheet`, `POST /api/autoradio/sheet/ops`, `GET /api/autoradio/sheet/stream`: shapes, dropped reasons, bounds, records, replay (slice D1).
- [AUTORADIO-EDITION-PICKS.md](AUTORADIO-EDITION-PICKS.md): the phone's edition picks as shared Exact code: the old Swift file's carry-over rule (proof from the account's notebook), and the state table, account by account.
- [PODCAST-CLIP-FINGERPRINT.md](PODCAST-CLIP-FINGERPRINT.md): the podcast clip fingerprint (8 log-mel bands, 10 frames a second, 12 s head and tail), the locate algorithm the phone runs, the clip record fields, how the worker makes and repairs them; conformance fixture in `mobile/fixtures/`; built in a lane, not deployed.
- [CORPUS-REPL.md](CORPUS-REPL.md): the corpus as values in a desk cell: the four verbs, their bounds, the edges that exist, and the custody lines.
- [CAPTURE-FULLTEXT.md](CAPTURE-FULLTEXT.md): the full-text index of captured pages (BM25 over passages, SQLite FTS5 in corpusd): what text a capture holds, the four engines measured on a synthetic corpus and why FTS5, the passage table the vector index will key on, resource projections at 250,000 and a million pages, the catch-up and its restart rules, and the follow-up that removes the title term table's search role.
- [LANE.md](LANE.md): `lane`, copy-on-write git worktrees (two seconds, about 100 MB): how a worktree is made here, the rules, what we do not use.
- [BACKUP-DRIVE.md](BACKUP-DRIVE.md): the ChoirArchive external drive (single copy of the paper's tape, snapshot chunks, capture bodies and a torn state.db copy): what is on it, how it was verified, how to check it.
- [STATE-SHIP.md](STATE-SHIP.md): the standby's shipping machinery (`cmd/stateship`, `nix/choir-state-ship.nix`): the commands, the operator's set-up, what a rehearsal proves and what it cannot; nothing runs it yet.
- [ORDINARY-PROMPT-PATH.md](ORDINARY-PROMPT-PATH.md): the policy for a prompt, in the owner's words (v0 raw, v1 from model weights, v2 at research's first message, one way to open a Texture, Texture woken by messages), where each clause lives in the code, and the tests that pin it.
- [HOME-STATE-LAYOUT.md](HOME-STATE-LAYOUT.md): every path Node B writes durably (owner, uid assignment, size, whether it travels in the state subvolume, rewrite-in-place, absolute references), the surprises (the NixOS `postgresql.conf` link, vmctl records beside the VM images, compiled-in paths), the cutover state table, the four-piece split, the read-only commands for the host, and `scripts/home-state-move --check/--rehearse`.
- [HANDOFF-FILE.md](HANDOFF-FILE.md): the home switch's handoff file: its format, the two copies on root and the third inside the state, the reader's rule, the write table and the accept table (checked against the model's rows), the host lock, the two repairs with their refusals and exit codes, and `cmd/choir-handoff`.
