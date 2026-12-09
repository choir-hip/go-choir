# J: The adopt-Matrix case, made as strong as the evidence allows (read 2026-12-09)

One researcher's page for [the chat-protocol report](README.md), read-only, 2026-12-09. Kept as written apart from local paths; the lead's synthesis, and where it differs from this page, is in [appendix I](appendix-i-build-or-adopt.md). Proposals here are the researcher's.

Researcher J. Not a verdict: an advocate's brief plus the facts against. Status words are the
common rules': VERIFIED (primary source read today), RELAYED (secondary, named), NOT FOUND.
"Fetch summary" means the page was read through a summarising fetch, not raw text; I say so where a
load-bearing fact rests on one. Facts about our own code are not the subject here except Mike's
shape, which I checked in the Mike repository (read only).

Prior pages are not repeated: A1 section 2.6 (spec v1.19, vodozemac, server list, Synapse
v1.167, Dendrite, Tuwunel, ESS pricing, appservice device text) and H Q3 (Hydra, 2025 attack
wave, v1.18 invite blocking, server ACLs). Where I re-checked, I say so.

## 1. Answer in ten lines

1. **Stock Matrix cannot meet the hybrid post-quantum requirement today, and will not for a
   while.** The tracker issue A1 did not read is `matrix-org/matrix-spec` #2491, opened
   2026-12-04 by a Matrix core developer. It lists every place the spec uses elliptic-curve
   crypto and links work items. The Olm key-agreement fix (#2492, "switch to Signal's PQXDH")
   was filed the same day; the code PR (vodozemac #120) has been open since 2024-01-30 and on
   2026-06-04 a maintainer wrote "still on hold ... basically waiting on funding ... ideally
   incorporate an independent audit." No date is given anywhere I read.
2. **MLS in Matrix is research and one government fork, not a product.** arewemlsyet.com says
   "Not Yet" (last edit 2025-06-20). MSC2883 is a 2020 work-in-progress. MSC4256 (a German
   armed-forces contractor's MLS mode) is open; its maintainers answered a 2026-09-28 "any
   update?" with "updates at the Matrix conference". Element's CEO spoke on "Decentralised MLS"
   in October 2026. The Foundation's own board report (Nov 2026) names "Risk of fragmentation
   around MLS implementation and MIMI."
3. **Option (a), our own hybrid-PQ MLS inside Matrix events, is technically open and ordinary
   in the SDK** (`Room::send_raw` takes any event type and any JSON; `encrypt_room_event_raw`
   takes any type string) **but it throws away the main thing Matrix would give: readable
   encrypted rooms in stock clients.** We would own the cryptography, the epoch ordering and
   the client, and adopt only the server.
4. **The server side is real and mature.** Synapse v1.167.0 (2026-12-08, AGPL-3.0 or paid),
   Tuwunel v2.1.0 (Apache-2.0, Rust, a government-funded project), continuwuity (Apache-2.0).
   The client SDK (matrix-rust-sdk 0.20.0, Apache-2.0, "production ready") backs Element X.
   Federation can be turned off or restricted to a private allowlist with named options.
5. **Free for an App Store messaging app: much, but not push and not the app.** Report, ignore,
   lock/suspend, invite blocking, authenticated media, erase-on-deactivate and a policy-server
   hook are in the spec. Push is not free: APNs needs the app's own key, so "each app must have
   its own push gateway"; Sygnal moved from the Foundation to Element and is AGPL-3.0.
6. **Costs are not small.** Synapse had 13 security advisories in 2026 up to 2026-07-28 (11 on
   that day, 6 of them rated high; 7 high in all for 2026). The Foundation has a 2026 budget of
   $1.2 million, a loan from Element, flat membership, and "painfully underfunded" security and
   spec work. Element X needs native sliding sync and (for most hosts) OIDC; MAS supports only
   Synapse.
7. **Licence:** server AGPL-3.0 (Synapse, MAS, Sygnal, Element X apps) or commercial; SDK
   Apache-2.0. Mike is AGPL-3.0, so licence fit with Synapse is easy; the Apache servers need no
   source offer at all.
8. **Embeds, private agents and "no agent in the room" fit Matrix trivially** because Matrix
   has no agent concept: an embed is a normal message with a link and a custom field; URL
   preview is client-driven and the spec itself says to avoid it in encrypted rooms.
9. **Shared computers: nothing in Matrix.** Work R12 is untouched either way.
10. **What I could not establish:** memory and disk for a small federated Synapse or Tuwunel
    (NOT FOUND in any primary source), whether the Rust timeline renders unknown event types
    usefully (NOT FOUND), Synapse Pro's list of withheld features (NOT FOUND), and the full
    2026 incident record for the lighter servers.

## 2. Findings by question

### Q1. Encryption and post-quantum

| Claim | Status | URL | Date read |
| --- | --- | --- | --- |
| #2491 is `matrix-org/matrix-spec` issue "Post-quantum cryptography in Matrix", open, created 2026-12-04, last comment 2026-12-08, by `richvdh`. "There are a number of places in today's Matrix specification that rely on asymmetric cryptography that is not believed to be secure against attack by a quantum computer." He calls #975 a thread that "descended into a flame war". Symmetric crypto (AES, SHA, ChaCha20, Poly1305) is "believed sufficiently safe". | VERIFIED (GitHub API) | https://github.com/matrix-org/matrix-spec/issues/2491 | 2026-12-09 |
| Its survey. Key-agreement (harvest-now-decrypt-later): Olm (#2492), server-side key backup (ECDH X25519; MSC4048 "doesn't address quantum resistance"), the QR-login out-of-band channel (X25519), TLS ("somewhat out of scope"). Authentication, "a bit less urgent": server signatures (request auth, event signatures, policy server, notary), identity-server keys, device keys, cross-signing, Megolm message authentication (all ed25519), SAS verification. A further sub-issue is #2495. | VERIFIED | same | 2026-12-09 |
| Comment 2026-12-04: "it remains unclear exactly what is broken ... it appears that OpenAI have discovered an attack using classical computing which weakens classical asymmetric cryptography -- possibly against the elliptic-curve discrete log in particular ... We do not see a need for panic." Another commenter: no crypto agility today; "I would prefer that rooms don't need to be upgraded, but it seems unlikely." | VERIFIED | same | 2026-12-09 |
| #2492 "Quantum-resistant key agreement in Olm", open since 2026-12-04. Olm's 3-way X25519 ECDH exposes "the initial prekey messages" and, with root-ratchet compromise, "all Olm-encrypted messages sent between a pair of users: typically that would include Megolm message keys and ... key backup decryption keys." Proposal: "switch to Signal's PQXDH. Implementation work has started at vodozemac/pull/120, but this needs cleanup, and specification." Also "we also need to think about key distribution ... PQ device keys ... signed with the cross-signing keys ... (whether cross-signing itself is PQ safe (it isn't ...))". | VERIFIED | https://github.com/matrix-org/matrix-spec/issues/2492 | 2026-12-09 |
| #2495 "Quantum-resistant root key advancement in Olm", opened 2026-12-07: "much less urgent than #2492"; "Likely we would do something similar to Signal's SPQR." | VERIFIED | https://github.com/matrix-org/matrix-spec/issues/2495 | 2026-12-09 |
| MSC4597 "Post-Quantum Hybrid Server Signing Keys": open, created 2026-12-04. "Homeservers adopt pure ML-DSA-65 in addition to Ed25519"; "Starting in a new room version" PDUs carry both signatures; notary servers must sign both. A commenter on the same day wants crypto agility without room upgrades; no answer yet. | VERIFIED | https://github.com/matrix-org/matrix-spec-proposals/pull/4597 | 2026-12-09 |
| vodozemac PR #120 "Add support for PQXDH": opened 2024-01-30, still open, draft-stage ("this PR does not use an AEAD"; Kyber fallback key missing). 2026-05-16 a user asks for status; 2026-06-04 a maintainer: "No updates, still on hold ... There is some sort of vague plan but it's basically waiting on funding. Getting this PR over the line would ideally incorporate an independent audit." (Five months later #2492 says work "has started".) | VERIFIED | https://github.com/matrix-org/vodozemac/pull/120 | 2026-12-09 |
| vodozemac 0.12.0 released 2026-12-02, Apache-2.0 (A1 had the release; re-read the GitHub API). | VERIFIED | https://github.com/matrix-org/vodozemac | 2026-12-09 |
| Foundation's December 2025 "holiday special" lists "progressing Post Quantum encryption (with or without MLS)" and "progressing MLS as an alternative to Olm/Megolm" as work remaining. The November 2026 board report does not mention post-quantum at all. | VERIFIED (fetch summary of both) | https://matrix.org/blog/2025/12/24/matrix-holiday-special/ ; https://matrix.org/blog/2026/11/governing-board-report-2026h1/ | 2026-12-09 |
| A Brazilian team (msgGX) published a "hybrid design adapted to the Brazilian scenario" for ML-KEM in the Olm double ratchet, a Matrix Conference 2026 talk; the #2491 commenter calls its approach "minimal" and is "not perfectly convinced". | RELAYED (the #2491 comment; the talk recording not opened) | https://media.ccc.de/v/matrix-conference-2026-102429-towards-a-post-quantum-matrix-protocol-a-hybrid-design-adapted-to-the-brazilian-scenario | 2026-12-09 |

What Matrix PQ would be, if it lands as the issues now say: PQXDH-style hybrid key agreement at
session set-up (Olm), then a later ratchet fix, then server signatures in a new room version, then
key backup and cross-signing as separate unspecified items. Inference: that is four or more
separate changes across spec, vodozemac, every SDK and every client, with no stated date and a
named funding gap on the first. Whether PQXDH-only counts as the "hybrid" the owner wants is a
design question for the PQ program: it protects session set-up against harvesting; the ongoing
ratchet stays classical until #2495 lands, which the issue itself says is the less urgent half.

**MLS in Matrix today**

| Claim | Status | URL | Date read |
| --- | --- | --- | --- |
| arewemlsyet.com: headline "Not Yet", last updated 2025-06-20. Done: trial implementations, performance comparison, OpenMLS evaluation (`matrix-dmls`), external commits, historical decryption and key backup. In progress: an Element Web proof of concept that "does not persist state, so reloading the page loses data. Use only with test accounts", and MSCs. Not started: "Integrating decentralised MLS into the Rust crypto crate", bindings, "Full client support for MLS". | VERIFIED (fetch summary) | https://arewemlsyet.com/ | 2026-12-09 |
| MSC2883 "[WIP] Matrix-flavoured MLS": open since 2020-11-27, labels `needs-implementation`, "The MSC cannot enter FCP"; last comment 2026-06-02. | VERIFIED (API and fetch) | https://github.com/matrix-org/matrix-spec-proposals/pull/2883 | 2026-12-09 |
| MSC4256 "RFC 9420 MLS mode Matrix": open since 2025-01-24, updated 2026-11-24. Server `synapse-mls` and client `mls-test-client` are on a German public-sector GitLab (BWI, the armed forces' IT contractor); the Synapse fork is AGPL-3.0 (licence link read). Maintainer 2026-09-29: "There will be updates at the Matrix conference". BWI's conference talk (2026-10-22) says "the existing Olm and Megolm protocols struggled with very large rooms at government scale, which led them to MLS" and "We wrote MSC2546 ourselves" (that number is a closed 2020 soft-logout MSC; I infer they meant 4256). | VERIFIED (issue, comments, talk abstract; README of the fork not read) | https://github.com/matrix-org/matrix-spec-proposals/issues/4256 ; https://cfp.2026.matrix.org/matrix-conference-2026/talk/8ZCYUQ/ ; https://gitlab.opencode.de/bwi/bundesmessenger/mls/synapse-mls | 2026-12-09 |
| Element CEO's talk "Next Generation Matrix: P2P, DMLS and more!" (2026-10-21): "Project Tachyon ... uses Decentralised MLS for device membership and client-side state resolution". | VERIFIED (abstract) | https://cfp.2026.matrix.org/matrix-conference-2026/talk/7GYBAP/ | 2026-12-09 |
| Decentralised MLS design notes: "MLS requires that commits are made by only one participant at a time"; Matrix has no Delivery Service, so it "does not have a way to ensure that multiple users do not make simultaneous (and conflicting) commits"; the answer is epochs as a graph, identified by counter and creator, reconciled by the application's membership. Costs: participants must "keep some old group state", lost entropy when updates are discarded, "we will blank a bunch of nodes ... decreased performance"; assumes one device per user; several MLS proposal types uncovered, sections FIXME. | VERIFIED (fetch summary of the design document) | https://gitlab.matrix.org/matrix-org/mls-ts/-/raw/decentralised2/decentralised.org | 2026-12-09 |
| Element crypto engineer's FOSDEM 2026 slides: two IETF drafts both called DMLS. Phoenix R&D's "Decentralized MLS": epochs form a tree; storage "potentially unbounded, but depends on whether you can prune old forks"; "has more details to work out". Germ's "Distributed MLS": each sender its own group, O(n) per operation, loses shared membership, "more ready-to-use". The slides suggest decentralised for Matrix "since servers are usually online". | VERIFIED (fetch summary) | https://www.uhoreg.ca/documents/fosdem-2026/__/dmls_vs_dmls.html | 2026-12-09 |
| Foundation board report, Nov 2026: "Risk of fragmentation around MLS implementation and MIMI"; the board "can do more to help people improve Matrix together rather than build their own solutions". | VERIFIED (fetch summary) | https://matrix.org/blog/2026/11/governing-board-report-2026h1/ | 2026-12-09 |

**Option (a): our own hybrid-PQ MLS carried in Matrix events.**

What the spec and SDK give it (VERIFIED unless marked):

- Any message-like event type can be sent with any JSON: `Room::send_raw(event_type: &str,
  content)`, "custom JSON content", and "will transparently encrypt the event if this room is
  encrypted" (matrix-sdk 0.20.0 docs). `OlmMachine::encrypt_room_event_raw(room_id, event_type:
  &str, ...)` "operating on an arbitrary JSON value" (matrix-sdk-crypto 0.20.0 docs; "Beware that
  a room key needs to be shared before this method can be called"). https://docs.rs/matrix-sdk/latest/matrix_sdk/room/struct.Room.html ;
  https://docs.rs/matrix-sdk-crypto/latest/matrix_sdk_crypto/struct.OlmMachine.html (2026-12-09).
- So there are two sub-options. (a1) Leave the room unencrypted at the Matrix layer and put an
  MLS (hybrid PQ) ciphertext in a custom event's content: the server then sees room, sender,
  type, timestamps, relations and the ciphertext, exactly as for any MLS design with an
  untrusted server. (a2) Matrix's Megolm stays on and MLS sits inside: double encryption, the
  outer layer classical and unnecessary against an adversary who can only read the server.
  Megolm off gives the cleaner security story and loses nothing we would use.
- Relations (edits, replies, threads) must be in the clear part: "the m.relates_to property must
  be sent in the unencrypted (cleartext) part of the event" (spec 1.19). So an edit that
  announces a new embed version is visible to the server as an edit of event X, with its
  new content inside the ciphertext.

What Matrix ordering gives MLS and what it does not:

- Matrix rooms are a DAG of events from many servers, with state resolved by an algorithm (A1,
  room v12). Nothing in the spec I read gives "one commit per epoch in a total order". The
  Matrix team's own papers say exactly this and answer it by changing MLS (epochs as a graph or
  tree, retained old state), not by adding ordering to Matrix. That is evidence, not just
  inference, that plain MLS over a Matrix room needs one of: (i) an application convention that
  only one party commits (a designated committer, which is the "hub" shape the sketch already
  uses and which gives up Matrix's server symmetry), or (ii) a DMLS variant that is an IETF
  individual draft "with more details to work out".
- MIMI's own ordering point (H): the IETF design uses one hub per room. I did not find a primary
  Matrix statement for why Matrix's MIMI work linearised (H: NOT FOUND). Inference: a Matrix
  room used as a transport for a hub-ordered MLS group works if the hub is one named account
  and its events are the only commits; Matrix then adds federation delivery and nothing more.

What is lost under (a1) or (a2):

| Lost | Basis |
| --- | --- |
| Stock clients read nothing: Element X, Element Web and others show a custom event type as unknown or hidden. Day-one interop with ordinary Matrix users is gone for content (members can still join the room; membership events stay readable) | inference from the spec; I did not run a client. NOT FOUND for how matrix-sdk-ui's timeline renders unknown types |
| Key backup, recovery key, cross-signing and device verification UX: these are Megolm and ed25519 machinery, with no MLS counterpart. Matrix's key backup is X25519 ECDH (#2491), the very thing we would not use | VERIFIED (#2491) for the algorithm; inference for the loss |
| Content push rules and server search: the spec already says "For encrypted events, the homeserver has limited access to the event content", and "The search will not include rooms that are end to end encrypted". An opaque custom event is the same | VERIFIED (spec 1.19) |
| Our own client is required in every case: `matrix-sdk-crypto` has no pluggable crypto layer I could find; the two Matrix MLS efforts (arewemlsyet, BWI) are separate forks that are not released | NOT FOUND (no extension point); VERIFIED for the forks' state above |

(b) Wait for Matrix PQ: the facts above. We would be waiting on a funding-limited, audit-wanting,
multi-MSC programme whose first step started the week of 2026-12-04, with the fix for the
non-urgent half and for signatures further out, and the Foundation's own report ranking
MLS fragmentation as a risk. A third path, (c), follow BWI's fork: AGPL-3.0, from a government
contractor; not read beyond the page header, so I cannot judge its maturity (NOT FOUND).

### Q2. Homeservers today

| Server | Facts | Status | URL | Date read |
| --- | --- | --- | --- | --- |
| Synapse | v1.167.0, 2026-12-08, Python with Rust parts, AGPL-3.0 (LICENSE-AGPL-3.0 and LICENSE-COMMERCIAL both in the repo). "There is no support provided by Element unless you have a subscription from Element." Install doc: "At least 1GB of free RAM if you want to join large public rooms"; SQLite for convenience only, "Almost all installations should opt to use PostgreSQL". Python 3.11 to 3.14. No storage or CPU figure for a small private install. | VERIFIED | https://github.com/element-hq/synapse ; https://element-hq.github.io/synapse/latest/setup/installation.html | 2026-12-09 |
| Synapse Pro | Part of ESS Pro, commercial. Vendor page: "5x smaller" memory footprint, "80% resource saving", Rust workers, "up to 90%" RAM saving for hosts with 50 tenants per shard, ISO 27001 and CRA compliance (community version "is not"). The page does not say which features are withheld from AGPL Synapse. A search result gave a January 2025 editor's note that core work stays open source; I could not verify it on Element's own page. | VERIFIED (vendor claims, fetch summary); the withheld-feature list NOT FOUND | https://element.io/server-suite/synapse-pro | 2026-12-09 |
| ESS Community | free, "small-/mid-scale, non-commercial community use cases" (README), 1 to 100 users (A1). | VERIFIED | https://github.com/element-hq/synapse (README) | 2026-12-09 |
| Tuwunel | v2.1.0, 2026-11-26, Apache-2.0, Rust. "primarily sponsored by the government of Switzerland ... where it is currently deployed for citizens"; "used by many companies ... full-time staff". "fully implementing the Matrix Specification for all but the most niche uses" (its own claim). Migration from Synapse "Not yet". Static binaries, Docker, Nix, deb/rpm. Config has built-in OIDC server for next-gen login. Its example config sizes caches by `rocksdb.cache_capacity_mb` ("varies by system"); no stated memory or disk figure. | VERIFIED | https://github.com/matrix-construct/tuwunel ; raw `tuwunel-example.toml` | 2026-12-09 |
| continuwuity | v26.9.4, 2026-11-26, Apache-2.0, Rust; "community continuation of conduwuit", donations via Open Collective; main forge is a self-hosted Forgejo with GitHub mirror. No funder statement read. | VERIFIED (README) | https://github.com/continuwuity/continuwuity | 2026-12-09 |
| Dendrite | Element's, AGPL, last release v0.15.2 (2025-08-15); A1: "maintenance mode", no MSC4186 or MSC3861. | VERIFIED (A1; API re-read) | https://github.com/element-hq/dendrite | 2026-12-09 |
| Conduit | listed beta on matrix.org's server page (A1). I could not find a current repository by API under the names I tried. | NOT FOUND (repo status) | | |
| Matrix Authentication Service | v1.31.0, 2026-12-08, AGPL-3.0 or commercial, Rust. Needs PostgreSQL 13 or later. "It currently only supports Synapse version 1.136.0 or later" (kind: synapse). Supports upstream OIDC providers (any provider with the authorization-code flow), local passwords alongside; no SAML. The Synapse option is `matrix_authentication_service` (default disabled). | VERIFIED | https://github.com/element-hq/matrix-authentication-service ; raw docs/setup/{database,homeserver,sso}.md ; Synapse config reference | 2026-12-09 |
| Element X and auth | areweoidcyet lists Element X iOS and Android as "Next-gen auth native" clients; legacy `m.login.password` "isn't going away"; Synapse (via MAS) and Tuwunel are the supported homeservers; Dendrite and Conduit are not. Page last updated 2026-01-30. A search result says Element X supports only native OIDC or password login, and needs native sliding sync. Whether Element X strictly requires MAS: the page does not say so. | VERIFIED (areweoidcyet fetch summary); the strict requirement RELAYED/NOT FOUND | https://areweoidcyet.com/ | 2026-12-09 |

Is any embeddable? None is a library. Tuwunel and continuwuity are single static Rust binaries
with an embedded RocksDB, which is the smallest shape available; there is no stated memory
figure, so "small enough for a small VM" is UNVERIFIED by any primary source, and plausible from
the architecture only. Synapse needs Python, PostgreSQL and (to be modern) MAS and PostgreSQL
for MAS: three or four processes for a federated install.

### Q3. Client SDKs

| Claim | Status | URL | Date read |
| --- | --- | --- | --- |
| matrix-rust-sdk 0.20.0 (2026-11-25), Apache-2.0. "The library is considered production ready and backs multiple client implementations such as Element X ..., Fractal and iamb. Client developers should feel confident to build upon it." Crates: `matrix-sdk-ui` ("high-level client library that makes it easy to build full-featured UI clients with minimal setup"; reference client "multiverse"), `matrix-sdk` (mid-level), `matrix-sdk-crypto` ("standalone encryption state machine with no network I/O"). Element "has plans to introduce it to the web and desktop clients as well". | VERIFIED | https://github.com/matrix-org/matrix-rust-sdk | 2026-12-09 |
| Bindings: UniFFI Swift and Kotlin (`matrix-sdk-ffi`), crypto-only FFI, JS/WASM (`matrix-sdk-crypto-wasm`, Apache-2.0, v19.1.0 2026-12-02), Node. Swift package `matrix-rust-components-swift` (Apache-2.0, release 26.12.07): "Please note: The Swift components for the Rust SDK are unstable meaning that the API could change at any point." Its release asset is a 132 MB xcframework zip (all slices; this is not the in-app size). Kotlin components repo (release sdk-v26.12.02) shows no licence in the API. | VERIFIED | https://github.com/matrix-org/matrix-rust-sdk/tree/main/bindings ; https://github.com/matrix-org/matrix-rust-components-swift | 2026-12-09 |
| Element X iOS and Android: AGPL-3.0 (or commercial); iOS is "a total rewrite using the Matrix Rust SDK underneath", through an FFI layer as a Swift package. Releases: iOS 26.12.0 (2026-12-02), Android v26.11.1. | VERIFIED | https://github.com/element-hq/element-x-ios | 2026-12-09 |
| matrix-js-sdk v45.2.0 (2026-11-24), Apache-2.0. E2EE "is based on the WebAssembly bindings of the Rust matrix-sdk-crypto"; default store is the browser's IndexedDB; "WARNING: the cryptography stack is not thread-safe. Having multiple MatrixClient instances connected to the same Indexed DB will cause data corruption and decryption failures." | VERIFIED | https://github.com/matrix-org/matrix-js-sdk | 2026-12-09 |
| In-app binary size of the FFI or WASM crypto: not stated anywhere I read. | NOT FOUND | | |

Capacitor shell. Mike's shell, by its own config comment, is "a native shell around the hosted
web app" with `server.url` loading the deployed server (`mobile/capacitor.config.ts`, read).
With the web SDK, the crypto (WASM) and its code arrive from the server at each launch and the
keys live in the WebView's IndexedDB. The go-choir report (G) already says the phone app cannot
be an end-to-end client as it is for that reason; the web SDK changes nothing about it. The
alternative is the Rust SDK compiled into the signed iOS and Android app via the Swift and
Kotlin bindings, with the UI native or still the WebView talking to native code through a
plugin. That puts Swift and Kotlin native code into a project whose rule (CLAUDE.md) is Exact,
voice only native. That is a fit question for the owner, not a Matrix fact.

### Q4. What comes free toward an App Store messaging app

| Need | What Matrix gives | Status | URL | Date |
| --- | --- | --- | --- | --- |
| Push | The homeserver calls a push gateway's `/_matrix/push/v1/notify`; format may be `event_id_only` (only event id, room id, counts, devices), so an encrypted room's notification need carry no content and the client fetches and decrypts. For APNs "As APNS requires that the sender has a private key owned by the app developer, each app must have its own push gateway." Our app needs our own gateway. Sygnal: moved to `element-hq/sygnal` (README: "The Matrix.org Foundation is not able to resource maintenance of Sygnal and it continues to be developed by Element"), AGPL-3.0, v0.17.0 2025-11-05, last push 2026-12-08, APNs and GCM/FCM both documented; the `matrix-org/sygnal` repo is archived. | VERIFIED | https://spec.matrix.org/latest/push-gateway-api/ ; https://spec.matrix.org/v1.19/client-server-api/ ; https://github.com/element-hq/sygnal ; https://github.com/matrix-org/sygnal | 2026-12-09 |
| Encrypted push content | For encrypted events "the homeserver has limited access to the event content ... processing push rules falls on the client." The default `.m.rule.encrypted` notifies on any `m.room.encrypted`. What the iOS notification extension does to decrypt: not read (Element X source not opened). | VERIFIED / NOT FOUND | spec 1.19 | 2026-12-09 |
| Report | `POST /rooms/{roomId}/report`, `/rooms/{roomId}/report/{eventId}`, `/users/{userId}/report` (v1.13; user report in v1.18): "report it to the server administrators or room moderators for review"; "How such information is delivered is left up to implementations." A report of an encrypted event can only carry what the reporter's client chooses to send. | VERIFIED | spec 1.19 | 2026-12-09 |
| Ignore, block | `m.ignored_user_list` in account data; the client "will no longer receive events sent by that user, with the exception of state events" (server enforces). | VERIFIED | spec 1.19 | 2026-12-09 |
| Server moderation | v1.18 (2026-03-26): lock and suspend endpoints, invite blocking (MSC4380 single on/off toggle), policy servers, moderation policy lists (m.ban); Draupnir, Mjolnir, Meowlnir as ecosystem tools (H). Per-user invite filter (MSC4155) still a proposal (H). | VERIFIED (H) | https://matrix.org/blog/2026/03/26/matrix-v1.18-release/ | 2026-12-09 |
| Deactivate and erase | `erase` parameter: "Erasure means that any users (or servers) which join the room after the erasure request are served redacted copies of the events sent by this account. Users which had visibility on those events prior to the erasure are still able to see unredacted copies. No redactions are sent and the erasure request is not shared over federation, so other servers might still serve unredacted copies." So erase is best-effort, not deletion. Tuwunel has `enforce_erasure_over_federation = true`, serving pruned copies under MSC4025 (config comment). | VERIFIED | spec 1.19 ; tuwunel-example.toml | 2026-12-09 |
| Media | Authenticated media (`/_matrix/client/v1/media/...`, v1.11) with the legacy `/_matrix/media/v3` endpoints "(deprecated)"; Foundation: it "stops abuse of Matrix as a content distribution network" (H). | VERIFIED | spec 1.19 | 2026-12-09 |
| Account deletion in the app | The legacy `deactivate` endpoint exists; Apple's in-app deletion rule is G's matter. With MAS, account management is in MAS's web UI (spec: with the OAuth API "The end user must do that directly in the homeserver's web UI"). | VERIFIED (spec); fit with Mike's own account NOT checked | spec 1.19 | 2026-12-09 |

### Q5. Federation maturity and costs

| Claim | Status | URL | Date read |
| --- | --- | --- | --- |
| Default federation: the server name is the domain others reach "via port 8448"; delegation via `.well-known`; "Joining a room over federation is a complicated dance which requires connections in both directions"; the typical failure is "401: Unauthorized". The server name "cannot be changed later". Synapse ships a federation tester. | VERIFIED | https://element-hq.github.io/synapse/latest/federate.html ; installation.html | 2026-12-09 |
| Restricting federation in Synapse: `federation_domain_whitelist` (list); "If specified as an empty list ( [] ), federation will be denied with all servers. ... the recommended way of disabling federation. If unset or null, allows federation with all servers." And: "this does not stop a server from joining rooms that servers not on the whitelist are in. As such, this option is really only useful to establish a 'private federation', where a group of servers all whitelist each other and have the same whitelist." Also advises firewalling the federation listener. `federation_whitelist_endpoint_enabled` exposes the config. `allow_public_rooms_over_federation` defaults to false. | VERIFIED | https://element-hq.github.io/synapse/latest/usage/configuration/config_documentation.html | 2026-12-09 |
| Tuwunel: `forbidden_remote_server_names` (regexes, "from incoming and outgoing federation and client joins or remote invites") and `allowed_remote_server_names_experimental` ("The behavior will change and the `_experimental` suffix will be removed in an upcoming release"). | VERIFIED | tuwunel-example.toml | 2026-12-09 |
| Synapse security advisories on `element-hq/synapse` (GitHub API): 2026-07-28 eleven (high: memory exhaustion by multipart, 401 relayed to clients logging them out, `/get_missing_events` discloses events from another room, user push rules exhaust resources, spoofed to-device messages from another server, room aliases redirected; medium or low: timestamp_to_event, event_auth disclosure, sliding sync, path-suffix issues); 2026-05-08 two (CPU starvation high; pagination DoS medium); 2025-10-08 invalid device keys degrade federation (high); 2025-03-26 federation DoS by malformed events (high); 2024 several. Several of the 2026 entries name federation endpoints or a remote server in their titles (my reading of the titles). | VERIFIED (counts are mine) | https://github.com/element-hq/synapse/security/advisories (API) | 2026-12-09 |
| CVE-2026-24471, "malicious Matrix homeserver could inject arbitrary signed events", critical 9.3 by NVD; a feed ties it to Conduit. I did not confirm which servers it affects. Tuwunel's advisory list through the API returned no advisories. | RELAYED (search results) | https://feedly.com/cve/CVE-2026-24471 | 2026-12-09 |
| Hydra and room v12 (A1, H): state resets in State Resolution before v2.1; "Affects only servers federating with untrusted or malicious servers, such as the public Matrix network." Foundation board report Nov 2026: Hydra "a more watertight room DAG" is ongoing work; the holiday post says phases 2 and 3 (finality against backdating) are still to come. | VERIFIED (H); VERIFIED (fetch summaries) | | |
| 2025 abuse wave and the Foundation's "regret" about its public directory (H). | VERIFIED (H) | | |

What a small operator runs and watches (from the above): TLS on 8448 or `.well-known` delegation;
the signing key (publishing `/_matrix/key/v2/server`); upgrades at Synapse's pace (a release
every week or two judging by v1.167 with a high-severity batch on 2026-07-28); a media store;
for Synapse, PostgreSQL, a reverse proxy, MAS (+its PostgreSQL) and Sygnal. With federation off
or allowlisted none of the "public network" abuse reaches us (H's finding, and Synapse's text
agrees: the Hydra exposure is for servers federating "with untrusted or malicious servers").
Even then the advisories are mostly about what a remote server can do, so an allowlist of
servers we run is the control that matters.

"Learned the hard way, for free": room version 12 and State Resolution v2.1; authenticated media;
report and lock/suspend endpoints; invite blocking; policy servers; server ACLs; ignore; key
backup and cross-signing UX (only for Megolm); device-verification UX; the sliding-sync and OIDC
migrations; 13 patched advisories in 2026. Not free: those fixes arrive only as fast as we
upgrade, and a third party's home has the same duty.

### Q6. How the three additions fit

(a) Embeds as links. A link is an ordinary `m.room.message` text with a URL; an extra custom
field is allowed (spec: events have `content` objects; clients ignore unknown keys; I did not
find a sentence in the spec saying so, so this is common practice, UNVERIFIED). Matrix has an
"Extensible events" family; I did not read its state (NOT READ). URL previews: `GET
/_matrix/client/v1/media/preview_url` makes the homeserver fetch the page; the spec says
"Clients should consider avoiding this endpoint for URLs posted in encrypted rooms. Encrypted
rooms often contain more sensitive information the users do not want to share with the
homeserver." Synapse's preview is off by default and needs an IP range blocklist
(`url_preview_enabled`, `url_preview_ip_range_blacklist`). Under our design the card is made by
our client from our artifact service, so no server fetch is needed; this is the same as the
sketch. Edits: `m.replace` is standard; for encrypted events "m.new_content is placed in the
content of the encrypted payload", the relation stays visible. A new embed version announced as
an edit costs the server a visible "event X edited" fact.

(b) A person's private agent posting for them. Client-side act by the person: nothing needed,
the same as typing. As an appservice or bot: the spec lets an appservice create and delete
devices "to manage the encryption for their users" and masquerade as a device (v1.17); it says
nothing about delivering to-device events or decrypted events to appservices (VERIFIED, the
page read). So an encrypting bot is a normal client with its own device, not an appservice
feature. The design says no agent is a member; Matrix's agnostic model allows that.

(c) Shared computers. Nothing in Matrix. Widgets and "integrations" (Integration Manager,
widgets in rooms) are an old Matrix extension point for embedding third-party apps in a room;
NOT READ today, and our design puts cards in links, not widgets.

### Q7. Interop

- Day one with stock clients and servers: yes, in a plain-Matrix adoption (Olm/Megolm). Not with
  option (a), as above. With our encrypted rooms open to the public federation, anyone running a
  homeserver can ask to join a room we host, subject to our invites; the Synapse allowlist keeps
  it closed (private federation) or off.
- Is open federation an asset or an abuse surface for a new small operator? The evidence read:
  surface. The Foundation's 2025 posts (H) and the 2026 advisories (above) are about remote
  servers acting against ours; public rooms drew illegal imagery floods "overloading homeservers
  with malicious federation traffic"; the Foundation regrets its open directory. An asset only if
  the owner wants "any Matrix user can DM a Choir person". No evidence read either way on how
  many Matrix users would do so.
- Bridges, briefly (matrix.org bridge page, fetch summary): one or two bridges each for Slack,
  Signal, Telegram, WhatsApp, Messenger, iMessage, Google Chat, email, LINE and others; four
  for Discord; KakaoTalk and GroupMe "No active bridge"; ActivityPub "No bridge". Maintenance
  labels and encryption behaviour of bridges were not on the page (NOT FOUND). Under a
  human-only, end-to-end design a bridge is a member that can read, so bridges conflict with the
  design; I mention it only because bridging is the usual selling point.

### Q8. Licence and governance

| Claim | Status | URL | Date read |
| --- | --- | --- | --- |
| Synapse licence history: until 2023 Apache-2.0, assigned to the Foundation since 2019 by Element; 2023-11-06: Element "will be forking Synapse and Dendrite. ... Future contributions to Element's forks will use the reciprocal AGPLv3 license, with a Contributor License Agreement (CLA)." Today: "dual-licensed by Element Creations Ltd" under AGPL-3.0 "OR" a paid Element Commercial License. The contributing guide states contributors license their work to Element under a CLA. The LICENSE-COMMERCIAL file: "Licensees holding a valid commercial license ... To purchase ... contact our sales team". | VERIFIED | https://matrix.org/blog/2023/11/06/future-of-synapse-dendrite/ ; https://github.com/element-hq/synapse | 2026-12-09 |
| AGPL section 13 text: "if you modify the Program, your modified version must prominently offer all users interacting with it remotely through a computer network ... an opportunity to receive the Corresponding Source of your version." So: an unmodified Synapse run by us or a third party carries no source-offer duty to users; a modified one does, to everyone using it remotely. Our own code that merely talks to Synapse over its API is not its modification (my reading of the text, not legal advice). | VERIFIED (text); the reading is mine | https://raw.githubusercontent.com/element-hq/synapse/develop/LICENSE-AGPL-3.0 | 2026-12-09 |
| Mike is AGPL-3.0 (LICENSE read, first lines). | VERIFIED | the Mike repository, `LICENSE` | 2026-12-09 |
| Tuwunel, continuwuity, matrix-rust-sdk and its bindings (swift, wasm), matrix-js-sdk, vodozemac: Apache-2.0 (GitHub licence field). MAS, Sygnal, Element X apps: AGPL-3.0 plus commercial. Dendrite: AGPL or commercial. | VERIFIED | GitHub API per repo | 2026-12-09 |
| Foundation finances: 2026 budget $1.2 million; independence from Element at $1.6 million and fully funding the mission at $2.3 million (a conference-wrap-up slide, via search summary). Dec 2025: "still not independently sustainable yet"; 20 funding organisational members; Trust & Safety, Security, Spec and Advocacy "painfully underfunded"; paid matrix.org accounts being tried. Nov 2026 board: revenue "slightly under", cash healthy only "because of the Automattic Gold membership payment", "no new large Silver member", membership "flat compared to last year", Element loan "playing its role", and Element's in-kind support possibly continuing only "half of 2027, after which Element becomes a paid member". "Community MSCs can sit in one status for a long time with no clear route forward." | VERIFIED (two fetch summaries); the $ figures RELAYED (search summary of the wrap-up page, not opened) | https://matrix.org/blog/2025/12/24/matrix-holiday-special/ ; https://matrix.org/blog/2026/11/governing-board-report-2026h1/ ; https://matrix.org/blog/2026/10/30/conference-2026-wrap-up/ | 2026-12-09 |
| Element's commercial position: sells ESS Pro, Synapse Pro, TI-M (German health-sector messenger), a Community edition for "non-commercial"; sponsors and maintains matrix-rust-sdk and the Element X apps, Synapse, MAS, Sygnal. Element's CEO is the Matrix project lead. | VERIFIED (READMEs, talk abstract) | | |
| Spec control: spec changes go through MSCs and the Spec Core Team (Foundation); the board report calls MSC progress slow. Element's server and client code is where features land first (our own inference). | VERIFIED (quote); inference | | |

### Q9. Running cost and ops on two small servers of ours

Figures from primary sources: Synapse "At least 1GB of free RAM if you want to join large
public rooms" (a floor for big public rooms, not a target for a closed install);
Synapse Pro and ESS claims above are vendor claims about large and multi-tenant installs.
Tuwunel: no memory or disk figures on its page, README or config comments; the study relayed on
its page (A1: one Tuwunel process beat an 18-worker Synapse on `/sync`) is a speed claim.
Everything else a plan needs, CPU per user, disk growth per room per year, state-resolution cost
for small rooms, backup size: NOT FOUND in any primary source. Say so when estimating; a
measurement on the build VM would be needed.

Components for a Synapse install: Synapse (Python) + PostgreSQL + reverse proxy + MAS (+ its
PostgreSQL 13 or later and, per MAS, no transaction-mode pooler) + Sygnal + optional workers.
For Tuwunel or continuwuity: one process and a RocksDB directory; its OIDC server is built in
(config shown), Sygnal for push. Backups: Synapse's data is a PostgreSQL database plus a media
store plus signing key; Tuwunel's is a RocksDB directory plus media; I read no backup guidance
for either (NOT FOUND). Upgrades: Synapse ships roughly weekly (v1.167 in Dec 2026); an upgrade
note file is in the repo (`UPGRADE.rst`). A third party hosting their own home: Tuwunel is the
lighter install; Synapse plus MAS is the supported Element X shape.

### Q10. What adoption removes from, and adds to, the order of work

I give no schedule. The sketch's stations are README section 9.

| Station | Under adoption | Why |
| --- | --- | --- |
| R3 engine spike (PQ MLS group across web, iPhone, Android, Go) | Plain Matrix: replaced by "wait for or fund Matrix PQ", the spike disappears but so does the PQ requirement for now. Option (a): unchanged and larger, plus fitting MLS to Matrix ordering | #2491; Q1 |
| R4 protocol written with test vectors, conformance suite | Removed for the transport (the Matrix spec and Complement tests exist). Added for option (a): the MLS-in-event profile and its ordering rule | spec 1.19 |
| R5 identity (device keys, per-home key, home document) | Mostly replaced: Matrix devices, cross-signing, server keys, `.well-known`. Added: mapping Mike's accounts to Matrix users through OIDC (MAS or Tuwunel's built-in server); PQ not covered by Matrix cross-signing | #2492 |
| R6 one home: rooms, client, encryption, push | Server removed (run one). Client not removed: a custom client on matrix-rust-sdk or matrix-js-sdk (nothing in the SDK is a Mike UI). Push added: our own Sygnal and APNs key either way | Q3, Q4 |
| R7 safety minimum | Mostly removed as endpoints (report, ignore, lock, suspend, invite block, authenticated media). Still ours: terms, privacy policy, a person who reads reports, the app's UI | Q4 |
| R8 second home, federation | Removed as protocol work: federation, key discovery, signed requests, server ACLs. Added: operating two homeservers, `federation_domain_whitelist` or Tuwunel allow list, upgrade discipline | Q5 |
| R9 embeds | Unchanged (our artifact store and card). Link-in-message works as is. Edit-as-new-version works | Q6 |
| R10 organisation flow | Largely unchanged; Matrix spaces exist (not read) | |
| R11 App Store | Unchanged; also adds an AGPL client if forked from Element X (our own client avoids that) | Q8 |
| R12 shared computers | Unchanged: Matrix does nothing | Q6(c) |
| New under adoption | Run and upgrade a homeserver and (for Synapse) MAS and Sygnal on a security cadence the 2026 advisories show; moderation operations (policy lists, lock/suspend); the Olm/Megolm cryptography is Matrix's and not post-quantum; a PQ layer ours if option (a); client build on the SDK; learn and track 2.0 changes (sliding sync, OIDC) | |

## 3. NOT FOUND and UNVERIFIED

- Memory and disk figures for a small federated Synapse, Tuwunel or continuwuity: NOT FOUND (docs
  pages, READMEs, example config read).
- What Synapse Pro withholds from AGPL Synapse: NOT FOUND (vendor page silent).
- Whether matrix-sdk-ui's timeline shows unknown event types usefully; whether an SDK plug point
  for a second encryption layer exists: NOT FOUND.
- Conduit's current repository and release: NOT FOUND (guessed repository names returned nothing).
- BWI's MLS fork maturity (README not read) and MSC4256's text: NOT READ.
- The msgGX PQ-Olm talk and Matrix Conference 2026 recordings: RELAYED only.
- What the Element X notification extension does for encrypted push: NOT READ.
- Extensible events state, widgets and spaces: NOT READ.
- Whether a custom field on `m.room.message` is guaranteed to be preserved by servers: UNVERIFIED
  (common practice, spec sentence not located).
- The Foundation's $ figures: RELAYED through a search summary; board and holiday posts are the
  verified ones and give no dollar figures.
- CVE-2026-24471's affected servers: RELAYED, unconfirmed.
- Tuwunel and continuwuity room v12 and sliding sync coverage and known gaps: not independently
  checked beyond their own README claims.
- Whether the owner's "hybrid" is satisfied by PQXDH-only at set-up: a question for the PQ
  program.

## 4. Questions for the owner

1. Is day-one interop with ordinary Matrix users and servers a goal, or only our own homes
   interoperating? Options: (a) goal; (b) not a goal. Conservative default: (b), because
   interop with stock Matrix encryption conflicts with the hybrid-PQ rule today (Q1) and with
   the closed-federation stance (Q7).
2. If Matrix is adopted, may the first release ship with Matrix's classical Olm/Megolm, with the
   PQ upgrade waiting on Matrix, or must PQ be ours from day one? Options: ship classical and
   label it; own PQ layer (option a); do not ship until PQ. Conservative default: do not ship
   messaging to users until the PQ question is settled by the owner's own ruling (this is the
   PQ program's call).
3. Which server would we adopt if we adopt: Synapse (+MAS +Sygnal, AGPL, heavier, the supported
   Element X shape) or Tuwunel (Apache-2.0, single binary, a government funder, no stated
   figures)? Conservative default: Tuwunel for a first measured trial on the build VM, with
   Synapse as the fallback.
4. Federation: closed allowlist of our own homes, or open? Conservative default: allowlist, as H
   recommends.
5. Is native Swift/Kotlin code carrying the SDK acceptable under the rule that only voice is
   native? Options: Rust SDK in native shells (crypto and sync native); web SDK in the WebView
   (keys in a server-loaded page, the G objection); Exact binding to the Rust SDK. Conservative
   default: none chosen, because each breaks a rule; this needs the owner.

## 5. The strongest case for adopting Matrix

You are about to design, build and run a federated, end-to-end encrypted, App Store messaging
system for a product whose reason to exist is something else. The request is for plain,
human-only messaging with federation and moderation. That is exactly what Matrix is, and it has
been in production for years. The Foundation's own list of things "learned the hard way" is now
code: authenticated media, report endpoints for content, rooms and users, ignore lists enforced
by the server, lock and suspend, invite blocking, policy servers that stop an event before
delivery, server ACLs, a state-resolution fix shipped as room version 12. A new operator who
builds federation alone will meet the 2025 attack wave and the 2026 batch of advisories without
the benefit of the fixes: Synapse alone patched 13 advisories in 2026, a feed of problems a
home built from scratch discovers one at a time.

The server side is a choice, not a risk. There are two supported servers with different
shapes. Synapse is AGPL-3.0 and fits Mike's AGPL-3.0 licence without friction, ships weekly and
has a commercial support path. Tuwunel is Apache-2.0, a single Rust binary, deployed for the
Swiss government's citizens with full-time staff, and has its OIDC server built in, so Mike's
accounts can sign in without MAS. Either federates by default and can be turned into a private
federation of the two homes we run, or turned off, with named options. The reference client
library, matrix-rust-sdk, is Apache-2.0, "considered production ready", and is what Element X
is built on; matrix-sdk-ui supplies a timeline and room list, so the client is mostly UI.
Calling the SDK from a Swift or Kotlin shell is an engineering task, not a research one.

Push, the thing that stalls every messaging app, has a spec and a maintained gateway for APNs and
FCM, with `event_id_only` so a notification for an encrypted room need carry no content. The
embeds in our design are links in messages, which Matrix handles without any change; the
sketch's "no agent in the room" rule needs no Matrix feature at all; a private agent posts as
its person from the person's client. In the stations R3 to R8, the protocol document with test
vectors, the identity scheme, the home-to-home calls, the key per home, the freeze and move, and
the conformance suite are written. We would write a mapping from Mike's accounts to Matrix users and
a client.

Post-quantum is the soft spot and it is moving: on 2026-12-04 the core team wrote down every
place the spec needs a post-quantum fix, picked PQXDH for Olm, filed hybrid ML-DSA-65 server
signatures as MSC4597, and began implementation work. We arrive at the start of that work.
Even if it is slow, the hybrid requirement can be met without waiting: carry our own hybrid MLS
ciphertext in custom events (option a), using Matrix as ordered transport, federation, account,
media, push and moderation layer, and replace our layer with Matrix's own the day Matrix ships
one. The SDK accepts any event type and any JSON. Even the cost of option (a), no stock
reader, is the cost of any new protocol we would have built, and we still skip writing the
transport.

## 6. The strongest case against

The thing we most need from the encryption layer is the thing Matrix does not have. Stock
Matrix is classical: Olm uses X25519, Megolm and cross-signing use ed25519, server key backup
uses X25519, and the core team's own tracker, opened the same week the owner asked for a
post-quantum upgrade, says the key-agreement fix has been on hold for lack of money and an audit
(2026-06-04) and has no date. The ratchet, signatures, key backup, cross-signing and verification
are listed as further, separate changes, one of them needing a new room version and
"crypto agility" the project says it does not have. Its MLS work has been "Not Yet" since 2025,
its core MSC is a 2020 work in progress, its alternatives are two competing IETF drafts, the one
Matrix is expected to use "has more details to work out", and the Foundation names the
fragmentation as a risk.

The only way to meet our requirement now is option (a): our own MLS inside Matrix events. That
is the same cryptographic work as building our own protocol, plus the cost of Matrix. The DAG
gives no total order, so we would add a committer convention (the hub we already designed) or
adopt a research draft; Megolm on top is redundant; stock clients show nothing, so the
interoperability argument for adoption disappears; key backup, device verification and recovery
are written for Megolm, so we rebuild them; the SDK has no pluggable crypto, so the client is
ours. What remains of Matrix is the server, which is the part of our design that was always
smallest: one hub per room, a signed home-to-home call, a key per home.

The server is not free. Synapse is Python with PostgreSQL, and a modern install adds MAS, which
supports only Synapse and needs its own PostgreSQL, plus Sygnal, now maintained by one company
after the Foundation said it could not resource it. The lighter servers are funded by one
government or by donations; none states memory or disk, and Conduit's status could not be
confirmed. A security cadence follows: 11 advisories on one day in July 2026, most of them what a
remote server can do to ours. Federation with strangers, which is the point of Matrix, is the
abuse and incident surface; to avoid it we would run a private allowlist of two homes, which uses
a small part of Matrix and gets none of its network. The Foundation that stewards the spec has a
$1.2 million budget, flat membership, a loan from Element, security and spec work "painfully
underfunded", and Element's in-kind support set to shrink. The spec can change under us at that
pace; the licence of the main server is AGPL-3.0 with a CLA for Element's own commercial
sale; and the dominant client is Element's.

And the largest benefit claimed, "learned the hard way for free", does not land where our design
puts the risk. Our design has consent before contact, a hub per room, and no public directory,
which removes the public-room abuse that drove the 2025 fixes; the report, block and
suspend endpoints are small to write; push needs our own gateway and APNs key under any choice;
the client, the product, the embeds and shared computers remain ours. What we would save is mostly the
home-to-home protocol, and what we would take on is a second system's operations, a spec that
has not decided the question we care about, and a client built on a Swift package its own README
calls unstable.

## 7. Sources

Fetched or queried 2026-12-09 (primary unless marked):

- https://github.com/matrix-org/matrix-spec/issues/2491 (API: issue and comments)
- https://github.com/matrix-org/matrix-spec/issues/2492 ; /issues/2495
- https://github.com/matrix-org/matrix-spec-proposals/pull/4597 ; /issues/4243 ; /issues/4256 ; /pull/2883 ; /issues/2546
- https://github.com/matrix-org/vodozemac/pull/120 ; repo and releases
- https://arewemlsyet.com/
- https://gitlab.matrix.org/matrix-org/mls-ts/-/raw/decentralised2/decentralised.org
- https://www.uhoreg.ca/documents/fosdem-2026/__/dmls_vs_dmls.html
- https://cfp.2026.matrix.org/matrix-conference-2026/talk/7GYBAP/ ; /talk/8ZCYUQ/
- https://gitlab.opencode.de/bwi/bundesmessenger/mls/synapse-mls (header only)
- https://matrix.org/blog/2025/12/24/matrix-holiday-special/ ; /2026/11/governing-board-report-2026h1/ ; /2023/11/06/future-of-synapse-dendrite/
- Search results (RELAYED): conference wrap-up 2026-10-30 budget figures; Synapse CVE listings; Synapse Pro posts
- https://spec.matrix.org/v1.19/client-server-api/ (downloaded and searched locally) ; /latest/push-gateway-api/ ; /v1.19/application-service-api/
- https://element-hq.github.io/synapse/latest/usage/configuration/config_documentation.html ; /federate.html ; /setup/installation.html
- https://github.com/element-hq/synapse (README.rst, LICENSE-AGPL-3.0, LICENSE-COMMERCIAL, contributing guide, security advisories API)
- https://github.com/element-hq/matrix-authentication-service (README, docs/setup/{database,homeserver,sso}.md)
- https://github.com/element-hq/sygnal ; https://github.com/matrix-org/sygnal (archived)
- https://element.io/server-suite/synapse-pro
- https://github.com/matrix-construct/tuwunel (README, tuwunel-example.toml) ; https://github.com/continuwuity/continuwuity ; https://github.com/element-hq/dendrite (API)
- https://github.com/matrix-org/matrix-rust-sdk (README, bindings README) ; matrix-rust-components-swift ; matrix-rust-components-kotlin ; matrix-sdk-crypto-wasm ; matrix-js-sdk README ; element-hq/element-x-ios README
- https://docs.rs/matrix-sdk/latest/matrix_sdk/room/struct.Room.html ; https://docs.rs/matrix-sdk-crypto/latest/matrix_sdk_crypto/struct.OlmMachine.html
- https://areweoidcyet.com/ ; https://matrix.org/ecosystem/bridges/
- A1 section 2.6 and H Q3 (go-choir lane, read, not repeated); README sections 8 and 9
- the Mike repository: `LICENSE`, `mobile/capacitor.config.ts` (read only)
