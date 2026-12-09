# K: adopt something other than Matrix, and the honest cost of building (researcher K, read 2026-12-09)

One researcher's page for [the chat-protocol report](README.md), read-only, 2026-12-09. Kept as written apart from local paths; the lead's synthesis, and where it differs from this page, is in [appendix I](appendix-i-build-or-adopt.md). Proposals here are the researcher's.

Research only. Nothing is built. This page does not choose between build and adopt; the lead does.
Matrix is covered by another researcher. Appendix A1 (MLS libraries, Signal, XMPP basics) and appendix H
(MIMI, federation) are not repeated; where they hold a fact I only point to them. The post-quantum
program's page (appendix M, branch origin/lane/pq-research) was read and is not redone.

Evidence words, as the common rules set them: VERIFIED = read on the primary source today (quote given);
RELAYED = a secondary says so (named); NOT FOUND = looked, said where. "Raw" = the file or page body was
read directly with curl; "fetch" = a small model summarised the page for me, so a number there should be
re-read before anything is built on it. A claim about our own code does not occur on this page.
PROPOSAL and INFERENCE are marked as such.

## 1. Answer in ten lines

1. No candidate other than Matrix gives all of what the owner now asks for: federated, end-to-end encrypted
   groups, hybrid post-quantum, iPhone + Android + web, adoptable under a licence an App Store product can live with.
   Each misses at least two. The nearest in shape is Air (Phoenix R&D): MLS on OpenMLS, a Rust home server with
   Postgres and S3, APNs/FCM settings, a `<id>@<domain>` user id, a server-to-server message type, and an
   implementation of the amortized post-quantum MLS combiner. It is AGPL-3.0 throughout, has no web client, and
   I found no evidence that its federation is switched on in production (section 2.4).
2. XMPP is the only candidate with deployed, years-old federation and day-one interop with existing users and
   servers. Its encryption for groups (OMEMO in MUC) is classical, XEP-0384 is still "Experimental", I found no
   XEP for MLS or post-quantum in the 523-row XEP list, and iOS push needs a special Apple entitlement and a
   non-standard app server (sections 2.1 and 2.2).
3. Wire has MLS in production and a federation API, but its own README says "Federation is on our long term
   roadmap", its docs say federation is "work in progress", no post-quantum was found, and core-crypto (the
   reusable library) is GPL-3.0 and is a wrapper over OpenMLS (section 2.3).
4. Delta Chat / chatmail is federated by construction (it is email) and cheap to host (1 GB RAM per the relay docs),
   but today has no forward secrecy ("Delta Chat today doesn't support Perfect Forward Secrecy"), no
   post-quantum keys yet, a group model where "everyone can delete any member or add new ones", and relays that
   see sender, recipient and date (section 2.5).
5. XMTP is MLS with SDKs for iOS, Android, browser and Node, MIT, and a deployable backend, with a post-quantum
   Welcome change announced for 2026. Its identity is a wallet key, its network is a fee-paying node network, and
   what federation means there is not the owner's meaning (section 2.6). Germ is 1:1 only. SimpleX is, by its own
   words, not federated. Nextcloud Talk, Mattermost and Zulip are not end-to-end encrypted in group chat.
6. The libraries we would build on: OpenMLS (MIT) has hybrid and post-quantum suites behind a feature flag whose
   code points changed in the unreleased tree and which broke interop with 0.9.x; its SRLabs audit is dated
   2026-05-27 and covered the classical code (the blog does not say PQ was in scope). mls-rs (Apache-2.0 or MIT)
   has no PQ suite merged, only open pull requests, and no third-party audit. Neither ships Swift or Kotlin
   bindings of its own that I could confirm; OpenMLS has a WASM crate, mls-rs has an FFI crate.
7. The MIMI "implementation" appendix H only saw by description is `runneglobal/interop`: Apache-2.0, 4 commits by
   one author, 1 star, created 2026-07-09, a library plus a "reference hub" whose own README says it does no
   MIMI message fan-out, has no `update`, `groupInfo`, `reportAbuse` or asset route, accepts only ciphersuite
   0x0001, and keeps the real server closed. It is a test fixture, not a hub we could run (section 3.1).
8. Whoever builds writes a home server, four client glue layers, push, multi-device, new-device history, search,
   a notification decrypt path, reports, a spec and a conformance suite. Section 3.2 lists each with the adopted
   system that ships it ready-made, if any. Almost nothing ships in all of: federated, PQ, web.
9. What the self-built messengers learned the hard way, from primary sources, is short: forks are real enough that
   OpenMLS ships fork-resolution helpers; Wire saw "heavy loading on our cloud back-end servers" as devices moved to
   MLS; Element lost history for users because backed-up keys were encrypted with the wrong key; iOS extensions have a
   hard time budget and filtering them needs an Apple entitlement (section 3.3).
10. Not known: whether any listed system's federation works between independent operators at scale today; whether
    Air turns its post-quantum code on; any PQ MLS deployment outside Air's code; resource figures for Prosody,
    ejabberd, Wire, Air and XMTP servers on a small VM; GPL/AGPL against App Store terms (needs a lawyer).

## 2. Findings by candidate (Part A)

For each candidate the six requested points are numbered (1) encryption and PQ, (2) federation, (3) app
ecosystem, (4) servers, (5) day-one interop, (6) licence and governance.

### 2.1 XMPP: servers, group chat, encryption

**Standards state (VERIFIED, raw, the XEP index https://xmpp.org/extensions/, read 2026-12-09):**

| Fact | Status |
| --- | --- |
| XEP-0045 Multi-User Chat: Stable, last updated 2026-11-12 | VERIFIED |
| XEP-0369 MIX core: Experimental, last updated 2020-12-01; the MIX companion XEPs 0403 to 0408 are Deferred or Experimental, latest 2022 | VERIFIED |
| XEP-0384 OMEMO: Experimental, 2026-04-06 | VERIFIED |
| XEP-0420 Stanza Content Encryption: Experimental, 2026-06-23 | VERIFIED |
| XEP-0357 Push Notifications: Deferred, 2020-02-11 | VERIFIED |
| XEP-0377 Blocking Command Reports: Proposed, 2026-02-25 | VERIFIED |
| XEP-0425 Moderated Message Retraction: Experimental, 2026-11-13 | VERIFIED |
| Any XEP whose title names MLS, "Messaging Layer Security", "quantum" or PQ: none among the 523 rows | NOT FOUND (title match only; I did not search XEP bodies) |
| XEP-0510 End-to-End Encrypted Contacts Metadata: Experimental, 2026-02-10 | VERIFIED |

A web search for post-quantum OMEMO or MLS-over-XMPP found no XEP proposal; the only relevant
item is an XMPP Council log of 2026-06-01 (https://logs.xmpp.org/council/2026-06-01) where a participant says that
changing OMEMO's cryptography "would be a different thing / new XEP" (RELAYED, search summary, log not opened).

(1) Group E2EE today: OMEMO (X3DH plus Double Ratchet, per A1) used over a non-anonymous, members-only MUC. Server sees
membership (A1 section 2.7). PQ: none found; we could add a hybrid layer ourselves only by writing our own XEP and
getting clients to implement it, which means losing every existing client; or by wrapping payloads in our own
envelope (loses interop with OMEMO clients but keeps transport). INFERENCE.

(2) Federation: real, deployed for over two decades; the cost of openness is on record. Prosody's own post (2020-09-22):
"spammers really started to take things more seriously on XMPP"; paid spamming services such as XSender (2017);
anti-spam XEPs (XEP-0159, 2006) saw "slow to non-existent" adoption
(https://blog.prosody.im/simple-anti-spam-tips/, fetch, VERIFIED). Current defences: XEP-0377 (client reports spam
with a block; Proposed, last call ended 2026-04-14 per search result, RELAYED); the community real-time block list
xmppbl.org, served over pubsub with nodes `muc_bans_sha256` and `spam_source_domains`, "run by a number of community
members" (https://xmppbl.org, fetch, VERIFIED); Prosody's advice to keep registration closed and use mod_firewall
with the JabberSPAM blocklist (the Prosody post). Size of the lists: NOT FOUND (page links to statistics, no figure
shown).

(3) App ecosystem. Push on iOS in practice (VERIFIED, raw,
https://github.com/monal-im/Monal/blob/develop/push_filtering_entitlement.md): Monal's own request to Apple for the
notification-filtering entitlement says "The federated xmpp servers often don't send the right amount of pushes which
can result in more pushes than the server has messages to offer", that many features "can not be implemented (without
heavily disturbing the user) if we are forced to show a visible notification each time we get a push notification",
that "In the past Monal used VOIP pushes ... but since iOS 13 this sadly isn't possible anymore", and that the
extension runs "every minute or maybe even slightly more often" for active users. Monal uses a push app server of its
own (mod_push_appserver) and the client-state-indication XEP-0352 so the server pushes only when needed. So XEP-0357
works only as a protocol sketch; each iOS client brings an app server and an Apple entitlement. Whether Apple granted it
is not stated in that file; Monal is in the App Store (its README links it).

Client libraries (dates from commit and release Atom feeds, raw, 2026-12-09):

| Library | Platform | Licence | Last commit / release | Note |
| --- | --- | --- | --- | --- |
| Smack | Java, Android | "Most of Smack is governed by the Apache License 2.0" (fetch) | last commit 2026-11-16; last release entry 2024-04-02 | has smack-omemo directories; maturity not stated |
| XMPPFramework | Swift/ObjC | BSD-3-Clause (fetch) | last commit 2021-02-07; last release 2020-12-31 | stale; its page says "Additional help is needed" |
| tigase/martin | Swift | not read | last commit 2026-09-14 | not read further |
| Monal (app, not library) | iOS, macOS | LICENSE file is BSD 2-Clause (raw); GitHub reports NOASSERTION | last commit 2026-12-05 | app code is not a packaged SDK |
| Snikket iOS / Android apps | iOS, Android | GPL-3.0 (GitHub API) | iOS 2026-10-13, Android 2026-05-28 | app, not SDK |
| xmpp.js | JS | ISC (API) | last push 2026-09-03 | |
| Converse.js | browser | MPL-2.0 (fetch) | last commit 2026-12-07; release 14.0.1 2026-10-17 | page says OMEMO via libomemo.js, XEP-0384 "Complete" |
| Conversations (Android) | Android | not read | not read | repository not opened |

No general-purpose maintained Swift XMPP library with OMEMO was confirmed: XMPPFramework is stale, tigase/martin was
only seen as a repository with a 2026-09 commit. UNVERIFIED beyond that.

(4) Servers. Prosody: MIT/X11, 13.0.8, 2026-11-25 (A1); no clustering page exists at prosody.im/doc/clustering (404
on a guessed URL; clustering support itself NOT FOUND). ejabberd: 26.09 released 2026-09-30; licence is GPL-2.0 with a
linking exception for OpenSSL (README and COPYING, raw, VERIFIED; this closes A1's "licence UNVERIFIED"); it supports
clustering ("The purpose of ejabberd clustering is to be able to use several servers for a single or small group of
large domains", via Erlang distribution and Mnesia; docs, fetch). Snikket ("Your own messaging server in a box"):
server repository Apache-2.0 (API); its FAQ says "Expect to fit 10-15 users comfortably in as little as 128MB RAM"
and recommends at least 1 GB for comfortable operation (https://snikket.org/faq/, fetch, VERIFIED). Resource figures
for Prosody and ejabberd on a small VM: NOT FOUND. Snikket's page says apps exist for Android and iOS, "We have
plans for a web client when resources allow", i.e. no Snikket web client today (fetch).

(5) Day-one interop: yes in the strongest sense: any user of any XMPP server could be messaged, with the
mismatches that come with it. The E2EE feature set differs per client, and "non-Snikket services may not support all
the features that the app requires" (Snikket FAQ).

(6) Licence and governance: a standards foundation (XSF) with a council; servers are MIT, Apache or GPL-2.0;
clients mixed. Main risk for us: group E2EE and PQ would be our own extension on an ecosystem that did not take the
MLS route.

### 2.2 XMPP, our fit in one paragraph

An XMPP choice means: adopt Prosody, ejabberd or Snikket as the home; write our own XEP for E2EE groups (MLS or
OMEMO plus our hybrid layer); write iOS and Android push app servers; write or maintain iOS client code (no live
Swift library found); and apply for Apple's NSE filtering entitlement. Existing XMPP users would see our rooms only if
our encryption were interoperable with theirs, which a custom hybrid layer is not. INFERENCE.

### 2.3 Wire

| Claim | Status | Source | Read |
| --- | --- | --- | --- |
| core-crypto is GPL-3.0; v11.0.6 published 2026-12-08; 53 stars; its Cargo description is "Abstraction over OpenMLS with persistent keystore" | VERIFIED | https://github.com/wireapp/core-crypto (API, Cargo.toml raw) | 2026-12-09 |
| Bindings: C, iOS and Android over UniFFI (Swift, Kotlin), JS/TS over WebAssembly (wasm-bindgen); storage SQLCipher natively, IndexedDB in WASM, and the page says that WASM encryption "isn't validated nor audited so paper cuts expected" | VERIFIED (fetch) | https://wireapp.github.io/core-crypto/ARCHITECTURE.html | 2026-12-09 |
| Wire server: AGPL-3.0; services include galley, brig, gundeck ("Push Notification Hub"), cannon, cargohold | VERIFIED (API, README raw) | https://github.com/wireapp/wire-server | 2026-12-09 |
| Wire server README: "Federation is on our long term roadmap" | VERIFIED (raw); the README may be older than the code | same | 2026-12-09 |
| Wire docs: "The Federation development is work in progress"; domain-based discovery; admins can list backends or allow any | VERIFIED (fetch) | https://docs.wire.com/latest/understand/federation/index.html | 2026-12-09 |
| Federation API includes MLS calls (send-mls-message, send-mls-commit-bundle, mls-welcome); mutual TLS and DNS SRV | RELAYED (search summary of docs pages) | https://docs.wire.com/understand/federation/api.html | 2026-12-09 |
| Apps: wire-ios and wire-android GPL-3.0; wire-web-packages GPL-3.0 | VERIFIED (API) | github.com/wireapp/... | 2026-12-09 |
| Trademark: "No license is granted to the Wire trademark and its associated logos" | VERIFIED (raw README) | core-crypto and wire-server READMEs | 2026-12-09 |
| Post-quantum in Wire or core-crypto | NOT FOUND (core-crypto README, architecture page, search) | | 2026-12-09 |
| MLS rollout: "we have observed instances of heavy loading on our cloud back-end servers as users and devices transition to MLS" | VERIFIED (fetch) | https://wire.com/en/blog/redefining-secure-collaboration-with-mls (2025-04-30) | 2026-12-09 |
| Self-hosting requirements | NOT FOUND (docs install page not read) | | |

(1) E2EE groups: MLS, in production (A1 section 2.2: GA 2025-04). PQ: none; adding a hybrid layer inside core-crypto means
using the OpenMLS PQ flag underneath (core-crypto sits on OpenMLS); that is a fork of a GPL library or waiting.
(2) Federation: real code, a published API, a documented model; maturity unknown. It is the only candidate with
MLS plus a server-to-server API in an open repository, but I could not confirm federated MLS conversations between
independent operators in production. (3) SDKs: yes for Swift, Kotlin and TypeScript through core-crypto. Push: gundeck
and cannon exist in the server. Moderation tools: not read. (4) Server: a multi-service stack
(galley, brig, gundeck, cannon, cargohold, spar, proxy per the README); size NOT FOUND. (5) Day-one interop: with
Wire users only if our home federates with theirs and speaks their conversation model; Wire is a team product
("paid teams" for Apps, per A1). (6) Licence: GPL-3.0 and AGPL-3.0 reaches the client and the library; a branded
third-party client is permitted by the licence if it is itself GPL (and complies with the trademark clause), a
condition our app must satisfy. Whether the App Store accepts a GPL app we do not own the copyright of: NOT verified
today (needs a lawyer); Wire's own iOS app is GPL-3.0 and shipped by its owner.

### 2.4 Air (Phoenix R&D): an MLS messenger with a homeserver, AGPL

This is the "phnx" the brief names. The repository `phnx-im/phnx` returns 404; the project is `phnx-im/air`.

| Claim | Status | Source | Read |
| --- | --- | --- | --- |
| Repo `phnx-im/air`: 92 stars, pushed 2026-12-08, no GitHub licence field; README: "All code in this repository is licensed under AGPL-3.0"; tag v0.27.0 dated 2026-12-07 ("build 1600") | VERIFIED (API, raw) | https://github.com/phnx-im/air | 2026-12-09 |
| README: Air "doesn't collect sensitive information like your phone number or email address, and doesn't retain metadata, like who you talk to and when"; "It's still early days"; "not yet full-featured and not all advanced security measures have been implemented" | VERIFIED (raw) | README | 2026-12-09 |
| Platforms listed on air.ms: Android, iOS, Linux, Mac; no web client mentioned | VERIFIED (fetch) | https://air.ms | 2026-12-09 |
| Client is a Flutter app (`app/`) with a Rust core (`coreclient`, `applogic`); `app/README.md`: "A GUI client for OpenMLS" | VERIFIED (raw) | repo | 2026-12-09 |
| Server: Rust workspace crates `server`, `backend`; compose file starts Postgres 18.7 and an S3-compatible store (MinIO fork); backend settings have optional `apns` and `fcm` blocks ("If this isn't present, the provider will not send push notifications"), a `domain` ("Users on this server will have ids of the form `<id>@<domain>`"), external object storage | VERIFIED (raw) | compose.yaml, backend/src/settings.rs | 2026-12-09 |
| Server to server: `backend/src/messages/qs_qs.rs` defines `QsToQsMessage { sender: Fqdn, recipient: Fqdn, payload }` with the comment `// TODO: Signature`; `qs/network_provider.rs` defines `deliver(bytes, destination: Fqdn)`; `backend/src/lib.rs` says it "Implements the local and the federation part of the protocol logic on the server side" | VERIFIED (raw, code read) | repo | 2026-12-09 |
| Whether any two independent Air servers federate in production | NOT FOUND | | |
| Post-quantum: crate `apqmls` "Implementation of the MLS Combiner (draft-ietf-mls-combiner-02)", built on OpenMLS, AGPL-3.0-or-later, with "confidentiality and authentication" mode (PQ signatures) and "confidentiality-only" mode; used by `coreclient`, `backend` and `common`; the DS has `ds/apq.rs` for "APQ external commits"; DB migrations `apq_key_package` (backend, 2026-04-30) and `pq_group` (client, 2026-04-29); a UI golden image named `member_selection_list_apq` | VERIFIED (raw, code read) | repo | 2026-12-09 |
| Whether the shipped app turns APQ on, and with which PQ suite | NOT FOUND | | |
| Independent audit: of OpenMLS, by SRLabs, sponsored by Sovereign Tech Agency; post dated 2026-05-27; 8 findings, 1 High; "Fixes shipped in openmls versions 8.1 and 7.3" (the fetch tool's wording; likely 0.8.1 and 0.7.3, which match release tags of 2026-02-13); the post does not list ciphersuites; report at blog.openmls.tech/SRL-OpenMLS_security_assurance_assessment.pdf (not opened) | VERIFIED (fetch of the blog post) | https://blog.phnx.im/openmls-independent-security-audit/ | 2026-12-09 |
| Admission control: registration gate, invitation codes, push-admission challenge, Privacy Pass, rate limiter modules in the backend | VERIFIED (module and file names, headers read) | `backend/src/auth_service/admission.rs`, `privacy_pass.rs`, `rate_limiter/mod.rs` | 2026-12-09 |
| Help articles titled: how to report spam, block a contact, delete your Air account, link a device | VERIFIED (titles only) | https://air.ms/help | 2026-12-09 |
| App Store listing exists (title "Air - Private Messenger") | RELAYED (search result title) | https://apps.apple.com/us/app/id6749467927 | 2026-12-09 |
| CHANGELOG.md stops at 0.15.0 (2026-04-29) though tags reach 0.27.0 | VERIFIED (raw) | CHANGELOG.md | 2026-12-09 |

(1) E2EE groups: MLS. PQ: the combiner runs a classical group and a post-quantum group in parallel and mixes them; the
draft behind it is expired (A1) and was waiting on WG chair go-ahead with a WGLC issue; so the wire format is Air's reading
of draft-02. (2) Federation: partial code, signature missing, not shown deployed. (3) SDK: no SDK is published; the
reusable parts are Rust crates in an AGPL workspace; Flutter is not a runtime we run (we use Exact on phones, per the
repository rules; I did not check how Exact would call a Rust crate). (4) Server: Rust binary plus Postgres plus object
store; "small enough for one small VM" NOT FOUND (no sizing statement). (5) Day-one interop: with Air users only, and
only if federation works. (6) Licence: AGPL-3.0 everywhere including the combiner; a company (Phoenix R&D GmbH, EU) is the
single copyright holder (SPDX headers read), and the OpenMLS maintainers overlap with it (A1). Governance risk: one small company.

### 2.5 Delta Chat and chatmail

| Claim | Status | Source | Read |
| --- | --- | --- | --- |
| Core: `chatmail/core`, Rust, MPL-2.0 (Cargo.toml), v2.69.0 released 2026-11-09, last push 2026-12-08; README: "integrated by many chat bots and higher level applications", `deltachat-rpc-server` binaries with "a stdio-based high-level JSON-RPC API" | VERIFIED (raw) | https://github.com/chatmail/core | 2026-12-09 |
| Encryption: OpenPGP via rPGP, Autocrypt and SecureJoin; "ephemeral Peer-to-Peer networking using Iroh" for multi-device; a "P2P group membership protocol without requiring server state" | VERIFIED (raw README) | same | 2026-12-09 |
| Apps: Android GPL-3.0, desktop GPL-3.0 (API); iOS repository licence field NOASSERTION (not read further) | VERIFIED / NOT FOUND | github.com/deltachat/* | 2026-12-09 |
| Forward secrecy: "Delta Chat today doesn't support Perfect Forward Secrecy (PFS)"; planned with Autocrypt v2, "scheduled for full implementation in 2026" (page date not shown) | VERIFIED (fetch) | https://delta.chat/en/help | 2026-12-09 |
| PQ: rPGP dependency declared with feature `pqc` (`pgp = { version = "0.21.1", features = ["pqc"] }`); changelog 2.50.0 (2026-05-22): "Enable PQC (Post-Quantum Cryptography) support for OpenPGP. We do not generate PQC keys yet, this step is needed for forward compatibility." No later entry found by keyword | VERIFIED (raw) | Cargo.toml, CHANGELOG.md | 2026-12-09 |
| LWN report: Delta Chat "has all the building blocks for PQC support in place, and intends to roll it out in production later this year" (year not read) | RELAYED (search snippet) | https://lwn.net/Articles/1072870/ | 2026-12-09 |
| Groups: "everyone can delete any member or add new ones"; "more than 150 is not recommended"; "all group metadata is end-to-end encrypted and stored on end-user devices, only" | VERIFIED (fetch) | https://delta.chat/en/help | 2026-12-09 |
| Group membership model: last-writer-wins set with timestamps; limitations listed: partitioning into disjoint islands, a removed device that missed its removal "can keep posting", clock dependence, self re-adding by a former member, and it "assumes no malicious devices" | VERIFIED (fetch) | https://github.com/chatmail/models/tree/main/group-membership | 2026-12-09 |
| Relay: Debian 12, "1GB RAM, one CPU, and perhaps 10GB storage for a few thousand active chatmail addresses"; a domain you control | VERIFIED (fetch) | https://chatmail.at/doc/relay/getting_started.html | 2026-12-09 |
| Relay design: "No spam or IP reputation checks, federating depends on established IETF standards"; messages auto-deleted; relay operators see "message date, sender and receiver addresses"; relays "interoperate well with classic email servers" but "some relays may be blocked by large email providers" | VERIFIED (raw README, fetch FAQ) | github.com/chatmail/relay; chatmail.at/doc/relay/faq.html | 2026-12-09 |
| Relay repository: MIT | VERIFIED (API) | github.com/chatmail/relay | 2026-12-09 |
| Push: README claims "privacy-preserving Push Notifications for Apple, Google, and Huawei"; mechanism not read | VERIFIED claim only | relay README | 2026-12-09 |
| Moderation, report and block, account deletion in the app | NOT FOUND (not read) | | |
| Attack analysis of Delta Chat 2024: five new attacks on rPGP and cross-protocol interactions | RELAYED (search snippet, eprint 2024/918) | https://eprint.iacr.org/2024/918.pdf | 2026-12-09 |

Honest group semantics: a group is a set of email addresses; there is no ordered log, no admin role, no consent
step beyond SecureJoin QR verification, no forward secrecy yet, and the relay sees who writes to whom and when.
A message to a group of n is encrypted to n keys (OpenPGP recipients; INFERENCE from "email" design, not read in
code). For our needs (consent before contact, hub owns a room, franked reports) it supplies none of the
mechanisms. What it does supply is a mature, shipping federated transport with 1 GB relays and a Rust core with
JSON-RPC bindings that third-party bots already use. (6) The core is MPL-2.0, which is friendly to a branded client;
apps are GPL. Main risk: the room model and the encryption would be replaced, leaving only the transport.

### 2.6 XMTP, Germ, Marmot/White Noise, SimpleX, Session and the rest

| System | Group E2EE | PQ | Federation (the owner's sense: anyone hosts, servers interoperate) | SDKs / apps | Licence | Verdict and source |
| --- | --- | --- | --- | --- | --- | --- |
| XMTP | MLS; "Conversation members can manage membership and permissions without the server operator seeing either" | Blog (2025-07-10): "As of today, XMTP is now a fully quantum-resistant" protocol, but the body says the Welcome change is expected "in the coming weeks", signatures, commits and proposals stay classical, and "In 2026, we will begin allowing developers to enable post-quantum clients and to create groups that enforce post-quantum encryption", not default; README (v8.0.0-rc4) says XMTP "provides protection against harvest now, decrypt later" | Node network; "Phase 2 requires node operators to stake XMTP tokens" and developers pay fees from "USDC-funded payer wallets" (RELAYED, search summary of xmtp.org/decentralization; page 404 on direct fetch); the repo ships "a ready to deploy messaging backend" and a guide to "Migrate to a self-hosted backend" | Swift (SPM, CocoaPods), Kotlin (Maven `org.xmtp:android`), browser and Node TypeScript, React Native; v8.0.0-rc4 | MIT (libxmtp, fetch) | Closest in SDK completeness; identity is wallet keys with an "identity registry" ledger, powers Coinbase, World and Zora apps (README). Whether our own backend could interoperate with the public network: NOT FOUND (docs page too long, tail unread). Sources: https://github.com/xmtp/libxmtp (raw README), https://blog.xmtp.org/xmtp-and-the-future-of-privacy-in-a-quantum-world/ (fetch) |
| Germ DM | MLS; the shipped build is 1:1: "We shipped a 1:1 implementation of Distributed MLS" | not mentioned | not addressed; runs on AT Protocol identities; "Germ's servers handle the initial Reply delivery" | iOS (2023), Android launched about 2026-11-18 | not found; "much of the technology is open sourced" (TechCrunch, RELAYED) | Not a reusable stack for our purposes: 1:1 only, licence not found. https://grouper-leopard-yl5z.squarespace.com/blog/integrating-germ-atproto (fetch); https://theregister.com/security/2026/11/20/germ-network-infects-android-but-in-a-good-way/5311186 (fetch) |
| Marmot / White Noise | MLS over Nostr relays ("Marmot pairs MLS encryption with Nostr's relay network") | not read | Nostr relays, not homeservers; no ordering authority (INFERENCE) | White Noise app, Pika (iOS, Android, desktop); Rust MDK; repo last commit 2026-12-09 (Atom) | not read | RELAYED only (search summary): audits by Least Authority of the protocol (summary dated 2025-11-07), MDK (2026-03-20), whitenoise-rs (2026-04-01). Not a candidate for a homeserver model. https://leastauthority.com/white-noise-marmot-protocol-review-summary-report/ |
| SimpleX | Double ratchet per pairwise connection; groups are built from those (README says the encryption is "in each conversation between two users (or group members)") | FAQ: yes; "adding quantum resistance to Signal double ratchet" (README, 2024-03-14) | README: "Unlike federated networks, the server nodes do not have records of the users, do not communicate with each other" | apps for iOS, Android, desktop; a TypeScript SDK and a bots API are listed | AGPL-3.0 (LICENSE, raw) | Not federated in the owner's sense, by its own statement; no user directory. https://github.com/simplex-chat/simplex-chat (raw README) |
| Session | not read | RELAYED in appendix M: Protocol V2 announced 2025-12 with ML-KEM-768 plus X25519, no release date | not read | not read | not read | Not read today beyond appendix M. |
| Nextcloud Talk | chat not E2EE: community thread says no; calls E2EE on web and desktop | n/a | federated chat exists; Hub 8 blog says federated users cannot be moderators, send attachments or make video calls (older post) | mobile apps exist | AGPL | Rejected on E2EE. RELAYED (search summaries only; the readthedocs and blog pages I tried returned 404). |
| Mattermost | not E2EE (server-readable) | n/a | "Connected workspaces" (shared channels) between servers; Enterprise v10.2 or later per docs summary | mobile apps | mixed | Rejected on E2EE. RELAYED (search summary only; page 404 on direct fetch). |
| Zulip | no E2EE for messages (E2EE is only for mobile push, Zulip 12.0 per a news item dated 2026-04-30) | n/a | no federation documented (third-party comparison) | mobile apps | Apache-2.0 (not read) | Rejected on E2EE and federation. RELAYED. |
| Jami, Briar, Cwtch, Threema, Mastodon-style E2EE, Bluesky DMs | not read | | | | | NOT READ. Bluesky's own DMs are not E2EE (RELAYED, search summary). |
| Haven (messenger behind `runneglobal/interop`) | product site shows only a tagline; client and crypto core "opening soon" (README) | not read | declares MIMI interop in its library | not read | product AGPL-3.0, interop layer Apache-2.0 (README) | See section 3.1. |
| Germ, Haven, Wire, Air, Delta Chat as "reusable shipping stack" | Only Wire (core-crypto, GPL) and Air (Rust crates, AGPL) expose MLS-based Rust cores with a home server in the same repository | | | | | Brief: Air is the only one with an open home server plus an open client. |

Governance risk note: XMTP is a token-incentivised network run by a company; Haven and Germ are small companies; Marmot is a Nostr community project;
Air and Wire are single-company projects; XMPP and MLS/MIMI are standards bodies (XSF, IETF). INFERENCE from the pages above, no external governance source read.

## 3. Part B: the build baseline, costed in lists

"Build" means: adopt MLS (and where they exist MIMI) libraries, write the hub and the homes ourselves. No schedule
is guessed here. Lists only, so the lead can estimate.

### 3.1 The libraries we would stand on, today

| Library | Version and date | Licence | PQ | Audit | Bindings | Could it be the hub or home? |
| --- | --- | --- | --- | --- | --- | --- |
| OpenMLS (Rust) | CHANGELOG lists 0.10.0 on 2026-11-23; GitHub "latest release" is openmls-v0.9.0, 2026-08-25; main Cargo.toml says `0.10.0-rc.1`; appendix M saw `0.10.0-rc.2` on 2026-12-08. The release state is inconsistent between four sources (VERIFIED, raw and API). | MIT | Feature `draft-ietf-mls-pq-ciphersuites`; the unreleased tree changes code points to the draft-08 values 0x0010 to 0x0017 and 0x0020 to 0x0022 and says "their code points may still change as the IETF draft changes. Peers on the old code points don't interoperate with this version, and key packages and group state created with the old code points can't be used with it." 0.10.0 also changed HPKE key derivation: "Groups using any ML-KEM or X-Wing ciphersuite cannot interoperate with OpenMLS 0.9.x or earlier." README still lists only 3 classical suites. VERIFIED (raw CHANGELOG). | SRLabs audit, post dated 2026-05-27, 8 findings, 1 High, 7 fixed and 1 Low in progress (fetch); scope of ciphersuites not stated; PQ code stated to arrive "with the PQ ciphersuites draft", i.e. likely unaudited. | Workspace has `openmls-wasm` and a `js` feature; README: iOS and Android targets are "built on CI" but "unsupported" (not tested); Swift and Kotlin bindings: NOT FOUND in the workspace; a Dart wrapper exists (appendix M). | No: it is a library (group state machine, storage traits, provider traits). It has an `interop_client` crate and a `fork-resolution` feature. It is the engine inside Air and core-crypto. |
| mls-rs (AWS Labs) | tag 0.58.0 at 2026-11-18 (Atom), commits on 2026-11-18 | Apache-2.0 or MIT | `mls-rs-core` defines private-use ML-KEM suites 65001 to 65003 and 65100 (ML-KEM-768 + X25519); open issues #416, #418, #420, #422, #410 add HPKE PQ KEMs, MLKEM768-X25519, ML-DSA and the 0x0020 suite; none merged as far as the issue list shows (VERIFIED, API and raw) | README: "has not yet received a full security audit by a 3rd party" | `mls-rs-ffi` crate present (UniFFI per appendix M), WebCrypto provider "Experimental", CryptoKit provider (iOS) present; Rust Crypto provider only covers suites 1 to 3 | No: library only. |
| Wire core-crypto | v11.0.6, 2026-12-08 | GPL-3.0 | none found | none found | Swift (iOS), Kotlin (Android, JVM, KMP), TypeScript (WASM): the only MLS stack with all three, production-tested | No: a client-side wrapper over OpenMLS with persistent storage, which is the client glue (section 3.2 item 6) ready-made, under GPL. |
| MIMI: `runneglobal/interop` | created 2026-07-09, last push 2026-07-09, 4 commits (initial release 2026-07-08, three doc commits) by one author "Haven", 1 star | Apache-2.0 | none: ciphersuite 0x0001 only ("DIV-2") | none stated | Rust library plus `mimi-hub` daemon (SQLite, mTLS) | No. Its README: "We open the protocol library; we keep the service that operates it private." The hub README says: `update` "has a wire codec ... but no live route: this reference hub has no processing path for a real MLS Commit or Proposal at all"; `groupInfo` out of scope; "`reportAbuse` (5.9) and asset download (5.10) have no v1 handler"; message fan-out to a participant list "is not" implemented; the JSON lane is not the draft's wire format. DIVERGENCES.md: no external-commit join, 0x0001 only, no assets. It also carries MLS Virtual Clients code, which is a separate draft. VERIFIED (raw). Useful as test vectors for submitMessage, keyMaterial and consent framing and as a cross-check against OpenMLS main (`docs/vc-01-vector-report.md`); not a home. |
| `mimid` (Review Commit, LLC), named in the provider-auth draft | | | | | | NOT FOUND: web search for the repository returned nothing; appendix H also found only the draft's own sentence. |
| Phoenix R&D Air server (`airserver`, `airbackend`) | v0.27.0, 2026-12-07 | AGPL-3.0 | APQ combiner (section 2.4) | OpenMLS audited; Air's own code: not found | none: app is Flutter; Rust crates are not packaged for reuse | The nearest thing to an adoptable home server: DS, QS and AS roles, Postgres, S3, push settings, per-domain user ids, admission control. It is not MIMI (its own protocol: protobuf and gRPC are in the workspace, `protos/`), its S2S message is unsigned in the file I read, and a fork means owning AGPL code. |

Plain statement on "could one of these be the hub we would otherwise write": only Air's backend is that kind of thing,
and it would have to be forked and extended, not just used. Libraries are pieces of the client.

### 3.2 What must be written and operated if we build, and what an adopted system ships ready-made

Items follow the owner's design (human-only rooms, federated, E2EE with hybrid PQ, iPhone + Android + web).
"Ready-made" means the item exists in running code in that system. It does not mean it fits our design.

| # | Item | Needs to exist | Ready-made in |
| --- | --- | --- | --- |
| 1 | Home server: accounts, identity documents, per-person key-package store, single-use claims, last-resort key packages | yes | Air (`qs/key_package.rs`, `apq_key_package` table); Wire (brig); XMPP servers have accounts but no MLS key packages |
| 2 | Hub function: order commits per room, enforce room policy, fan out, store ciphertext for offline members | yes | Air (DS); MIMI draft describes it; `runneglobal/interop` implements policy and consent checks but not message fan-out or commit processing |
| 3 | Follower function and server-to-server transport with server authentication | yes | Air (QS-to-QS message, unsigned in the file read); Wire (federation API with mTLS and SRV, per docs summary); XMPP (s2s, years old, with weak authentication history per appendix H); chatmail (SMTP with TLS and DKIM) |
| 4 | Consent / contact approval before key packages are released | yes | MIMI draft (`requestConsent`); `mimi-hub` has a JSON implementation of the semantics; no deployed system found |
| 5 | Report and block pipeline, franking, server-to-server block, spam defences | yes | XMPP (XEP-0377 plus xmppbl.org plus mod_firewall); Air has report and block help pages and rate-limit and admission modules; MIMI draft has `reportAbuse` and franking text (reason taxonomy "TODO"); Delta Chat: none server-side by design |
| 6 | Client crypto glue on Swift, Kotlin, WASM and Go (our computers): storage, key lifecycle, epoch handling, message envelope | yes, four runtimes | core-crypto (Swift, Kotlin, TS; GPL); XMTP SDKs (Swift, Kotlin, TS; MIT; tied to XMTP's identity and network); openmls-wasm; Go: no MLS engine with PQ suites found (appendix M) |
| 7 | Multi-device: add and remove a device as a leaf, device list in identity document, cross-device read state | yes | Wire (8 devices per account, per page); Delta Chat (Iroh P2P transfer, "completely independent" devices afterward); Air (linked device help articles); libraries leave it to the application (A1) |
| 8 | History for a new device or joiner (Welcome starts at join epoch) | yes | Delta Chat (backup transfer); Matrix has encrypted history sharing (other researcher); Signal secure backups (A1); none found for MLS stacks in reading today |
| 9 | Search under E2EE (client-side index) | yes | not found in any candidate |
| 10 | Push: APNs and FCM senders, token registry, payload design under the 4 KB APNs limit (A1) | yes | Air (settings and admission challenge); Wire (gundeck, cannon); chatmail relay (claimed); Monal's push app server for XMPP |
| 11 | iOS notification service extension that decrypts within its time budget and a shared store with the main app | yes | Monal (works with an Apple filtering entitlement); Wire iOS; Air; code not read for any |
| 12 | Blob store for attachments with encrypted blobs, quotas, deletion | yes | Air (S3 and `upload_quota.rs`); Wire (cargohold); XMTP remote attachments |
| 13 | Moderation tools for operators: block a server, suspend an account, policy lists, rate limits, abuse queue | yes | Prosody modules (XMPP); Air (`rate_limiter`, `registration_gate`); nothing found for a federated MLS home beyond that |
| 14 | Account deletion and data export | yes | Air (help article title); others not read |
| 15 | Hybrid PQ ciphersuite and its signature story across all four runtimes | yes | OpenMLS (flag, unstable code points); Air (combiner, AGPL); XMTP (Welcome-only, planned); no deployed registered PQ MLS suite found (appendix M) |
| 16 | Specification, test vectors, conformance suite, interop test with at least a second implementation | yes | MLS has WG test vectors; MIMI has no conformance suite found; `runneglobal/interop` has a vector report against OpenMLS |
| 17 | Transparency or key-verification for identities (the AS is the trust anchor, A1) | decide | Signal and Apple have it; none of the adopt candidates here ships it (not read for Air or Wire) |
| 18 | Operating a home: backups, upgrades, deploy, observability | yes | any adoption inherits the operator's burden too |

### 3.3 What self-built encrypted messengers learned the hard way (primary sources only)

| Lesson | What the source says | Status | Source |
| --- | --- | --- | --- |
| Forks happen | OpenMLS ships `fork-resolution`: "If members of a group merge different commits, the group state is called forked ... should not happen in normal operation" but can through bugs; forked members "can't decrypt each other's messages". Repair is readd or reboot; reboot makes the app supply new key packages, a new group id and new extensions. The page suggests each member send, encrypted for the old epoch, "a hash of the commit it merged" so everyone learns which commits were merged; treating every undecryptable message as a fork gives false positives. | VERIFIED (fetch) | https://book.openmls.tech/user_manual/fork-resolution.html |
| One ordering point is what prevents forks | RFC 9750 requires one Commit per epoch; the strongly consistent DS "is trusted to break ties" (A1, H) | VERIFIED (quoted in H) | appendix H Q2 |
| Moving all users to MLS loads servers | "we have observed instances of heavy loading on our cloud back-end servers as users and devices transition to MLS" | VERIFIED (fetch) | https://wire.com/en/blog/redefining-secure-collaboration-with-mls |
| Multi-device and backup key bugs lose history | Element X: users saw historical messages as undecryptable after login; filed 2024-03-12, closed 2024-05-20; root cause (2024-06-11): "backed-up keys were encrypted with the secret key instead of the public key"; earlier symptoms were misleading error text (padding, then MAC); a client was also found using two backup keys for one backup version | VERIFIED (fetch) | https://github.com/element-hq/element-meta/issues/2338 |
| Undecryptable messages are a main failure class of an encrypted messenger | Matrix conference talk "Unable to decrypt this message" lists causes (to-device delivery, one-time key upload and claim) | RELAYED (search summary only; the slide PDF fetch returned an unrelated page) | search result for the 2024 talk |
| iOS push under E2EE is a bounded environment | Apple: a notification service extension has about 30 seconds and the payload is capped at 4 KB (A1, VERIFIED raw). Forum reports: a 24 MB memory cap, termination during startup, `os_log` as the only practical debug path, and unanswered entitlement requests for weeks (developers' own posts) | RELAYED (forum threads, search summary) | https://developer.apple.com/forums/thread/807554 ; /thread/829203 |
| Federated push gets noisy | Monal: federated servers "often don't send the right amount of pushes" | VERIFIED (raw) | push_filtering_entitlement.md |
| MLS PQ suites move under implementers | OpenMLS changed PQ code points and HPKE key derivation across 0.9 to 0.10 and says they may change again | VERIFIED (raw) | OpenMLS CHANGELOG |
| Group membership in a serverless model fails by partition and stale members | chatmail's own model document lists partition into islands, removed device keeps posting, clock dependence | VERIFIED (fetch) | github.com/chatmail/models/tree/main/group-membership |
| Post-mortems on MLS key-package exhaustion, last-resort packages, welcome loss on a hub | NOT FOUND | | |
| Wire engineering post-mortems on epoch conflicts | NOT FOUND (search returned marketing and docs pages only) | | |

## 4. Comparison table

"Interop" = could existing users of that network talk to ours on day one. "PQ" = post-quantum. Cells
cite section 2 or 3; "n/r" = not read.

| Candidate | Group E2EE today | PQ today / roadmap | Federation maturity | Mobile + web SDK | Push | Moderation | Server size | Licence | Day-one interop | Main risk |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| XMPP (Prosody / ejabberd / Snikket) | OMEMO in non-anonymous MUC, Experimental, classical | none found; no MLS or PQ XEP in the list | deployed 20+ years; spam history real (Prosody 2020) | JS (xmpp.js ISC, Converse MPL-2.0), Android (Smack Apache-2.0), iOS: XMPPFramework stale, apps only (Monal BSD-2, Snikket GPL-3) | XEP-0357 Deferred; iOS needs Apple filtering entitlement and own app server | XEP-0377 Proposed, xmppbl.org, mod_firewall | Snikket: 10-15 users in 128 MB, 1 GB recommended; Prosody/ejabberd figures not found | Prosody MIT, ejabberd GPL-2 + OpenSSL exception, Snikket server Apache-2.0 | yes, any XMPP user (E2EE features differ) | group E2EE and PQ would be our own XEP on a stack that is not moving to MLS |
| Wire | MLS, production since 2025-04 | none found | API and docs exist, "work in progress"; README "long term roadmap" | core-crypto Swift, Kotlin, TS-WASM | gundeck, cannon | not read | multi-service server; size not found | GPL-3.0 (core-crypto, apps), AGPL-3.0 (server); trademark reserved | Wire users only if federation works | GPL for everything we link; federation unproven; team product |
| Delta Chat / chatmail | OpenPGP, no forward secrecy today | rPGP `pqc` feature on, "do not generate PQC keys yet" (2026-05-22); Autocrypt v2 planned 2026 | email federation, deployed; relays "No spam or IP reputation checks"; big providers may block | Rust core MPL-2.0 with JSON-RPC; apps GPL-3.0; no web app found | relay README claims private push for Apple and Google | none server-side; group: "everyone can delete any member" | relay: 1 GB, 1 CPU, 10 GB for a few thousand addresses | core MPL-2.0, relay MIT, apps GPL-3.0 | yes, Delta Chat users; chatmail relays interoperate with email | no forward secrecy, no admin roles, relay sees sender, receiver, date |
| Air (Phoenix R&D) | MLS on OpenMLS | APQ combiner implemented (draft-02, expired draft); enabled in shipping app: not found | S2S code present, signature TODO; production federation not found | Flutter app, no web, no published SDK | APNs, FCM in server settings | admission gate, Privacy Pass, rate limiter, report-spam help article | Rust + Postgres + S3; size not stated | AGPL-3.0, single company | Air users only | AGPL fork, small company, no web client, unverified federation |
| XMTP | MLS | Welcome PQ announced 2025-07, "In 2026 ... begin allowing developers to enable"; sigs classical | node network with token staking and payer fees (relayed); a deployable backend exists | Swift, Kotlin, TS browser and Node, React Native; v8.0.0-rc4 | not read | not read | not read | MIT | users of apps on XMTP, wallet-keyed | identity and network model are not ours; whether a private backend interoperates is not found |
| SimpleX | double ratchet pairwise; groups from pairs | yes (README, 2024-03) | not federated by its own statement | apps; TS SDK, bots API | not read | not read | self-host SMP and XFTP servers | AGPL-3.0 | no | not federated, AGPL |
| Germ | MLS 1:1 only | not mentioned | not addressed | iOS, Android apps | not read | not read | not read | not found | Bluesky handles | 1:1 only |
| Marmot / White Noise | MLS over Nostr | n/r | relays, no ordering authority (inference) | White Noise, Pika apps; Rust MDK | n/r | n/r | n/r | n/r | Nostr users | relayed only; no home model |
| Nextcloud Talk, Mattermost, Zulip | not E2EE for chat | n/a | Talk and Mattermost federate unencrypted | apps | yes | yes | heavier suites | AGPL / mixed | their users | fails the E2EE requirement |
| Build on MLS libraries (OpenMLS or mls-rs; Air's backend for study) | MLS via our own hub | OpenMLS PQ flag, code points unstable, interop breaks per release; mls-rs none merged; IETF draft in IESG evaluation (A1) | ours, from zero; MIMI drafts not in last call (H) | WASM only for OpenMLS; Swift and Kotlin bindings to be built or taken from core-crypto (GPL) | ours | ours | ours; Air proves Rust + Postgres + S3 | MIT or Apache for the libraries | none on day one (nobody else speaks it) | whole product surface in section 3.2 is ours; PQ suites unaudited |

## 5. The strongest non-Matrix adopt case (advocate)

Adopt Air's backend and the OpenMLS lineage, and go to the owner with this. The hard part of the owner's list is not the
cryptography but a federated, MLS-ordered home with push, admission control, attachments and a client that
survives iOS. Air has it as one open-source workspace today: a Rust server with Postgres and an S3 store, APNs and FCM
blocks in its settings, a per-domain `<id>@<domain>` user model, a server-to-server message type, key-package tables
for classical and post-quantum groups, admission and rate-limit modules, and a combiner implementation of the
post-quantum draft the IETF working group has been carrying since 2025. It sits on OpenMLS, which an independent
firm audited this year. It is built by the same small team that maintains OpenMLS and co-authors the MIMI protocol
draft, so a fork stays close to where the standard is heading (INFERENCE). Its AGPL licence
matches the licence of the product we would put it beside, and the repository is public anyway; the license
obligation is publishing source, which is already our rule. Starting from it saves the items in section 3.2 numbered
1, 2, 3, 5, 10, 12, 13 and part of 15, which are the ones that take longest to get right, and gives us a working
reference to test our own interop against. If the owner prefers a federated network that already exists, XMPP gives
day-one interop with every server that exists, a closed-registration, invite-only operating model that Snikket
packages for a 128 MB VM, and a decade of spam lessons written down, and we would add MLS in the stanza payload.

What this case does not answer: whether Air's federation is real, whether its PQ is on, how a Flutter and Rust
client becomes an Exact client, how we get a web client, and whether one company stays alive.

## 6. The strongest case that every candidate here is worse than building (advocate)

Each system above fails on at least two of the owner's non-negotiables, and all of the adopt paths put us on a
foreign roadmap. XMPP: the encryption is Experimental and classical, no group MLS or PQ work exists, iOS push needs a
special Apple entitlement and our own app server, there is no maintained Swift library, and open federation has a
long record of spam that the community still fights with a volunteer blocklist. Wire: federation is "work in
progress" in its own docs, no PQ, GPL on the library we would have to link, and a team product. Delta Chat: no
forward secrecy, no ordering, everyone can remove anyone, and the relay sees who talks to whom. XMTP: our identity
and ordering would be wallets and a fee network. SimpleX says it is not federated. Germ is 1:1. Nextcloud, Mattermost
and Zulip are not end-to-end encrypted. Air has no web client, AGPL, one small company, and a server-to-server message
with a `TODO: Signature`; its PQ is a combiner of an expired draft in AGPL code, while the standard path (single-group
hybrid suites) is what the IESG has on its agenda and OpenMLS already implements behind a flag. The one open MIMI
"implementation" is a four-commit test fixture whose README says the working server is not published. Meanwhile
the thing we would write is not large in the places that matter to us: a home that orders commits and relays
ciphertext, a person-and-device identity document, consent, and reports, over libraries (OpenMLS, MIT) that are
audited for the classical suites and have PQ suites coming. We would own the protocol shape (embeds as links, no agent
verb), avoid GPL and AGPL entirely, control the single-VM footprint, and put the hybrid post-quantum requirement
exactly where the owner wants it. What building costs is on the lists above: nobody else speaks it on day one, the PQ
suite is unstable and unaudited, and we would learn forks, push and multi-device in production just as Wire and Element did.

## 7. NOT FOUND and UNVERIFIED

- Any open home server that implements MIMI end to end (hub with commit processing, fan-out, consent, report): NOT FOUND. `mimid`: NOT FOUND.
- Any production deployment of a registered or draft PQ MLS suite other than what Air's code contains: NOT FOUND; whether Air enables it: NOT FOUND.
- Whether any two independent Air servers, or any two Wire backends, federate MLS conversations in production: NOT FOUND.
- Server resource figures for Prosody, ejabberd, Wire, Air, XMTP backend on a small VM: NOT FOUND. Only Snikket (128 MB for 10-15 users; 1 GB recommended) and chatmail relay (1 GB, 1 CPU, 10 GB for a few thousand addresses) state figures.
- Prosody clustering: NOT FOUND (guessed URL 404).
- Swift/Kotlin bindings of OpenMLS: NOT FOUND in the workspace; of mls-rs: an FFI crate exists, packaging not read.
- Wire server self-hosting requirements, moderation tools, and PQ: NOT FOUND / not read.
- XMTP: a private backend's relationship to the public network, push, moderation, PQ now: tail of docs unread (two pages exceeded 100,000 characters).
- Delta Chat: iOS app licence (GitHub field NOASSERTION), push mechanism, report and block, account deletion: not read. Date of the help page statement on forward secrecy: not shown.
- Nextcloud Talk, Mattermost, Zulip: only search summaries; target pages 404 on direct fetch. Session, Jami, Briar, Threema, Mastodon-style E2EE, Bluesky protocol work: not read today.
- XEP bodies: I searched titles of XEPs, not text, for MLS and post-quantum.
- GPL and AGPL against App Store terms for code whose copyright we do not own: NOT verified; needs a lawyer. (Wire, Air and Monal ship their own copyleft-licensed apps on the App Store, per their README links; that shows the owner can, not that a third party may.)
- OpenMLS audit report PDF itself not opened; whether it covered the PQ code is therefore not known; the blog implies not.
- GitHub API was rate-limited late in the session; dates for some repositories come from public Atom feeds (commit date only).

## 8. Questions for the owner

1. Is a fork of an AGPL home server (Air) acceptable as the starting point, if it saves the long items in section 3.2? Options: (a) yes, fork and contribute upstream; (b) read it as a design reference only and write ours under MIT or Apache; (c) no AGPL or GPL code in the chat layer. Conservative default: (b).
2. Must existing users of another network reach ours on day one (XMPP users, email users), or is "federated" among our own servers and anyone running our protocol enough? Default: the second; no candidate here gives both E2EE with PQ and day-one interop.
3. Is a web client with the same crypto required in the first release? Air has none; core-crypto and openmls-wasm have WASM. Default: yes, as the brief says "web".
4. Is the repository rule against off-by-default switches to apply to a PQ suite whose code points can still change? Default: ship the hybrid suite on, version the suite id, accept re-keying on a code point change (the OpenMLS changelog says old state "can't be used").

## 9. Sources

URLs fetched today (2026-12-09 unless noted). Raw = read file body with curl; fetch = summarised by the fetch tool; API = GitHub API fields; Atom = public feed.

Repository files and feeds (raw): github.com/runneglobal/interop (README.md, DIVERGENCES.md, mimi-hub/README.md, commits page via fetch); phnx-im/air (README.md, CHANGELOG.md, SECURITY.md, Cargo.toml, compose.yaml, app/README.md, apqmls/README.md, apqmls/src/lib.rs, backend/src/lib.rs, backend/src/settings.rs, backend/src/messages/qs_qs.rs, backend/src/qs/network_provider.rs, backend/src/ds/apq.rs, backend/src/auth_service/admission.rs, backend/migrations/20260430095552_apq.up.sql, coreclient/migrations/20260429174031_apq.sql, git tree and tag via API); openmls/openmls (README.md, CHANGELOG.md, Cargo.toml); awslabs/mls-rs (README, mls-rs/README.md, mls-rs-core/src/crypto/cipher_suite.rs, issue list via API, Atom); wireapp/core-crypto (README.md, crypto/Cargo.toml, release API); wireapp/wire-server (README.md, API); chatmail/core (README.md, CHANGELOG.md, Cargo.toml, LICENSE); chatmail/relay (README.md, API); monal-im/Monal (ReadMe.md, push_filtering_entitlement.md, LICENSE); processone/ejabberd (README.md, COPYING); xmtp/libxmtp (README.md); simplex-chat/simplex-chat (README.md, LICENSE), simplexmq (LICENSE); commit Atom feeds for Smack, XMPPFramework, converse.js, tigase/martin, Monal, snikket-ios, ejabberd, libxmtp, mdk, nextcloud/spreed, simplex-chat.

Pages (fetch): https://xmpp.org/extensions/ (raw, saved and parsed); https://blog.prosody.im/simple-anti-spam-tips/; https://xmppbl.org; https://snikket.org/service/; https://snikket.org/faq/; https://docs.ejabberd.im/admin/guide/clustering/; https://prosody.im/download/ (raw); https://github.com/igniterealtime/Smack; https://github.com/robbiehanson/XMPPFramework; https://github.com/conversejs/converse.js; https://docs.wire.com/latest/understand/federation/index.html; https://wireapp.github.io/core-crypto/ARCHITECTURE.html; https://wire.com/en/blog/redefining-secure-collaboration-with-mls; https://air.ms; https://air.ms/help; https://blog.phnx.im/openmls-independent-security-audit/; https://book.openmls.tech/user_manual/fork-resolution.html; https://delta.chat/en/help; https://github.com/chatmail/models/tree/main/group-membership; https://chatmail.at/doc/relay/ , /getting_started.html , /faq.html; https://blog.xmtp.org/xmtp-and-the-future-of-privacy-in-a-quantum-world/; https://xmtp.org/protocol/security and /get-started/run-the-backend/ (both truncated, nothing relied on); https://simplex.chat/faq/; https://github.com/xmtp/libxmtp; https://github.com/element-hq/element-meta/issues/2338; https://datatracker.ietf.org/wg/mimi/documents/; https://grouper-leopard-yl5z.squarespace.com/blog/integrating-germ-atproto; https://theregister.com/security/2026/11/20/germ-network-infects-android-but-in-a-good-way/5311186; https://havenmessenger.com (tagline only).

Fetches that returned 404 or nothing useful: docs.wire.com roadmap page (moved), prosody.im/doc/clustering, snikket.org/service/help/setup/requirements/, xmtp.org/decentralization, nextcloud-talk.readthedocs.io federation page, docs.mattermost.com shared-channels page, nextcloud blog, the Matrix 2024 talk slide PDF (returned an unrelated page), wireapp.github.io core-crypto cc-book overview.

Web searches (queries about the systems only): Air post-quantum and self-hosting; Phoenix blog APQ; Wire federation MLS; Wire PQ; XMPP MLS or post-quantum XEP; XMPP spam defences 2026; Delta Chat PQ; Germ DM; Marmot White Noise; XMTP PQ; mimid; Wire MLS lessons; Matrix UTD lessons; iOS NSE E2EE problems; Nextcloud Talk federation; Mattermost shared channels; Zulip E2EE. Their results are cited as RELAYED where used.

In-repo files read: docs/research/chat-protocol-2026-12-09/appendix-a1-encrypted-messaging.md, appendix-h-federation.md (parts), docs/design/room-protocol-sketch-2026-12-09.md (first section and section tables), and from branch origin/lane/pq-research docs/research/postquantum-2026-12-09/appendix-m-messaging.md. Owner words read: S/orch-dm/OWNER-WORDS.md.
