# A1: Prior art in end-to-end-encrypted and federated messaging (read 2026-12-09)

One researcher's page for [the chat-protocol report](README.md), read-only, 2026-12-09. Kept as written apart from local paths; the lead's synthesis, and where it differs from this page, is in the report. Proposals here are the researcher's.


Scope: the messaging-protocol layer only (MLS, Signal, Matrix, XMPP) and how an AI agent fits
as a room member. Algorithm and library surveys belong to the PQ program. The PQ program
directory (`the post-quantum research lane/docs/research/postquantum-2026-12-09`) was EMPTY when I
looked, so section 8 states what we need from it without relying on its output.

Status words: VERIFIED = read on the primary source today; RELAYED = a secondary source says so;
NOT FOUND = looked, did not find. Source dates are given where the source gives one. Several
fetches were summarised by a small model: where I could, I re-read the raw page with curl; those
are marked "raw". Everything else VERIFIED is the fetch tool's reading of the primary page.

## 1. Answer in ten lines

1. MLS (RFC 9420, RFC 9750 architecture) is the only standard group E2EE protocol with forward
   secrecy and post-compromise security that scales past tens of thousands of members. It needs a
   server that orders commits, and it does not do history, multi-device or metadata hiding.
2. MLS is deployed for real today: Wire (GA of MLS 2025-04, apps in production 2026-05), Discord
   (DAVE, audio and video only, mandatory since 2026-03-01), Webex (meetings only), and RCS between
   iPhone and Android (iOS 26.5, 2026-05-11, rollout began). Matrix has NOT shipped MLS.
3. MLS post-quantum is real but not finished: `draft-ietf-mls-pq-ciphersuites-08` is in IESG
   evaluation (telechat 2026-12-17, with a DISCUSS open). OpenMLS 0.10.0 (2026-11-23) has the PQ
   suites behind a feature flag, and broke interop with 0.9.x to follow the new drafts. No
   deployment of PQ MLS found.
4. Signal is post-quantum already in two places: PQXDH (session setup) and SPQR "Triple Ratchet"
   (announced 2025-10-02). Authentication is still classical. libsignal is AGPL-3.0 and "use
   outside of Signal is unsupported". Not a library we can adopt.
5. Matrix is spec v1.19 (2026-07-08), Olm/Megolm only, no PQ plan with a date (Matrix said in
   2025-09 it is "lower priority"). Servers: Synapse AGPL, Dendrite in maintenance mode,
   Tuwunel/continuwuity (Rust, Apache-2.0) the lightweight choice. A homeserver per user is
   possible in principle; I found no vendor figure for memory per idle small server.
6. XMPP's OMEMO (XEP-0384 v0.9.1, 2026-04-06) is still Experimental, classical, and the push
   spec XEP-0357 is formally Deferred. XMPP is cheap to run but is not where new group-E2EE work
   is happening.
7. THE TENSION is real and unsolved by cryptography: an agent that reads a room must hold keys
   or be fed plaintext. Every existing system picks one of three: (a) the agent is a member device
   with keys (Wire Apps, Matrix bots, signal-cli bots), host reads everything; (b) the client sends
   chosen messages to a hardware-attested enclave (WhatsApp Private Processing, Apple PCC, Google
   Private AI Compute), host promised not to read; (c) refuse (Signal's public position).
8. No existing protocol hides who talks to whom from the server in a group. The DS or homeserver
   always sees membership, timing and sizes.
9. Best adoption path on the evidence: MLS (OpenMLS, MIT, or mls-rs, Apache/MIT) with a
   hybrid ML-KEM suite behind our own ordering server, agents as ordinary MLS clients. This is a
   PROPOSAL, with the objection in section 6.
10. Not verified: any audit of OpenMLS or mls-rs PQ code, Signal server push payload, Matrix
    homeserver memory figures, ejabberd licence text.

## 2. Findings by question

### 2.1 MLS: guarantees, roles, limits (Q1)

| Claim | Status | Source | Read |
| --- | --- | --- | --- |
| RFC 9750 (MLS Architecture), Informational, April 2025 | VERIFIED | https://www.rfc-editor.org/rfc/rfc9750.html | 2026-12-09 |
| Forward secrecy and post-compromise security: after a compromised member does an update, later messages are protected again | VERIFIED | same | 2026-12-09 |
| Group size: "two clients to hundreds of thousands"; systems aim at tens of thousands | VERIFIED | same | 2026-12-09 |
| AS issues credentials binding identity to signature key; "highly trusted"; a compromised AS can let an adversary impersonate members | VERIFIED | same | 2026-12-09 |
| DS is a directory for key packages and routes messages; "even a malicious DS cannot add itself to groups or recover the group key"; DS can learn membership depending on deployment, block or delay commits, partition the group, and denial is hard to detect | VERIFIED | same | 2026-12-09 |
| Not in MLS: access control ("does not itself enforce any access control on group operations"); history for new members ("will not gain access to the history"); multi-device (each device is a separate client); metadata (assumes a secure transport; unencrypted group operations expose membership) | VERIFIED | same | 2026-12-09 |
| Ordering: messages mostly need no order, but the group must agree on ONE commit per epoch. So a deployment needs something that picks the winning commit | VERIFIED (RFC 9750 text, my reading of "single Commit per epoch") | same | 2026-12-09 |
| RFC 9420 (MLS Protocol), Proposed Standard, 2023-07 | VERIFIED | https://datatracker.ietf.org/wg/mls/documents/ | 2026-12-09 |

Note: only the first 100,000 of 124,000 characters of RFC 9750 were read; the last 24,000
(security considerations tail) were not.

What this means for us (inference): the DS is the piece we would run. It can be our own simple
service (ordering, key-package directory, storage of ciphertext). MLS gives no federation by
itself: `draft-ietf-mls-federation-03` is expired (2023-09-09).

### 2.2 MLS deployments (Q1)

| Who | What is deployed | Status | Source | Date of source |
| --- | --- | --- | --- | --- |
| Wire | MLS for all Wire products; "As of the GA of MLS, all Wire Cloud users and teams will be enabled"; tested to 2,000 members x 8 devices; no PQ mention | VERIFIED | https://wire.com/en/blog/wire-mls-is-now-generally-available | 2025-04-01 (post gives GA date 24 April 2025 with a typo) |
| Wire Apps (bots) | "SDK Apps live in production"; apps depend on MLS; paid teams only | VERIFIED | https://wire.com/en/blog/sdk-apps-live-in-production | 2026-05-05 |
| Wire core-crypto | GPL-3.0, v11.0.6 released 2026-12-08 | VERIFIED (GitHub API) | https://github.com/wireapp/core-crypto | 2026-12-09 |
| Discord DAVE | MLS for audio and video calls in DMs, group DMs, voice channels, Go Live; clients without DAVE blocked from 2026-03-01; text not covered; stage channels excluded | VERIFIED | https://discord.com/blog/bringing-dave-to-all-discord-platforms | 2025-09-02 |
| Discord DAVE detail | Ciphersuite 2 (P-256, AES-128-GCM); the voice gateway is the DS and sees epoch, members, handshake messages (sent as PublicMessage), join/leave, duration; no PQ | VERIFIED | https://github.com/discord/dave-protocol/blob/main/protocol.md | read 2026-12-09 |
| Webex | MLS used for "Zero Trust" E2EE for Webex Meetings, certificate identities; messaging not covered | VERIFIED (Webex blog) | https://blog.webex.com/hybrid-work/scalable-end-to-end-security-in-webex/ | 2023-07-17, updated 2024-09-18 (old) |
| GSMA RCS Universal Profile 3.0 | E2EE "based on the Messaging Layer Security (MLS) protocol" | VERIFIED | https://www.gsma.com/newsroom/article/rcs-encryption-a-leap-towards-secure-and-interoperable-messaging | 2025-03-14 |
| iOS 26.5 + Google Messages | E2EE RCS between iPhone and Android "now beginning to roll out"; operators must enable it first; GSMA page does not itself say MLS | VERIFIED | https://www.gsma.com/newsroom/?p=25794 | 2026-05-11 |
| Matrix | MLS NOT shipped. "arewemlsyet" says "Not Yet", last updated 2025-06-20; Element Web proof of concept does not persist state; MSC2883 preliminary | VERIFIED | https://arewemlsyet.com/ | page dated 2025-06-20 |
| Others | Not searched: Cisco/others' products beyond Webex, Google Messages group chat E2EE detail | NOT FOUND | | |

### 2.3 MLS open implementations (Q1)

All GitHub facts from the GitHub API and repository files, read 2026-12-09.

| Library | Language | Licence | Latest release | Audit | PQ |
| --- | --- | --- | --- | --- | --- |
| OpenMLS | Rust | MIT | CHANGELOG lists 0.10.0 (2026-11-23); GitHub "latest release" object shows openmls-v0.9.0 (2026-08-25), so the 0.10.0 release object may be missing | NOT FOUND in README, book index or openmls.tech | CHANGELOG 0.10.0: PQ suites behind feature `draft-ietf-mls-pq-ciphersuites`, use ML-KEM and X-Wing (`MLKEM768-X25519`) HPKE KEMs per `draft-ietf-hpke-pq`; "Groups using any ML-KEM or X-Wing ciphersuite cannot interoperate with OpenMLS 0.9.x or earlier". Experimental X-Wing suite first added 0.6.0 (2024-07), libcrux provider only. README still lists only the 3 classical suites. Maintained by Phoenix R&D and Cryspen (openmls.tech). |
| mls-rs (AWS Labs) | Rust | Apache-2.0 OR MIT | latest tag 0.58.0 (no GitHub release objects) | "has not had a full third-party security audit" (README) | NOT FOUND in README |
| MLSpp (Cisco) | C++ | BSD-2-Clause | tag v0.1.0 only; last push 2026-09-21 | NOT FOUND | NOT FOUND |
| Wire core-crypto | Rust, bindings | GPL-3.0 (copyleft: a constraint) | v11.0.6 2026-12-08 | NOT FOUND | NOT FOUND |
| Others on the WG list | Kotlin, Go (go-mls, mls-go), TypeScript (ts-mls), Java (BouncyCastle), Python, Ruby | various, not checked | | | |

The WG list is https://raw.githubusercontent.com/mlswg/mls-implementations/main/implementation_list.md.
Only the MLS WG pages (not each library's repo) were read for the non-Rust entries.

### 2.4 MLS post-quantum status (Q1)

| Item | Status | Source | Date |
| --- | --- | --- | --- |
| `draft-ietf-mls-pq-ciphersuites-08`, "ML-KEM and Hybrid Cipher Suites for MLS" (Mahy, Barnes). Proposed Standard, in IESG Evaluation, telechat 2026-12-17, a DISCUSS position open, IANA "Not OK", SECDIR and GENART reviews incomplete at read time. Rev 08 dated 2026-11-18, expires 2027-05-22 | VERIFIED | https://datatracker.ietf.org/doc/draft-ietf-mls-pq-ciphersuites/ | 2026-12-09 |
| Suites defined (IANA table): 0x0010 `MLKEM768X25519_AES128GCM_SHA256` with Ed25519; 0x0012/0x0013 ML-KEM-768+P-256 with ECDSA P-256; 0x0014 ML-KEM-1024+P-384; 0x0015-0x0017 pure ML-KEM with classical signatures; 0x0020 `MLKEM768X25519_CHACHA20POLY1305_SHA384` with ML-DSA-44; 0x0021 pure ML-KEM-768 with ML-DSA-65; 0x0022 pure ML-KEM-1024 with ML-DSA-87. The fetch tool noted the section 2 list and IANA table do not map one to one, so the names may still change | VERIFIED | same | 2026-12-09 |
| `draft-ietf-mls-combiner-02` "Amortized PQ MLS Combiner": expired, "Waiting for WG Chair Go-Ahead", WGLC issue raised; an exporter secret of a PQ MLS session seeds PQ guarantees into a classical session. Milestone "Post Quantum security for MLS" Dec 2026 | VERIFIED | https://datatracker.ietf.org/doc/draft-ietf-mls-combiner/ | 2026-12-09 (rev 02 dated 2025-10-22) |
| `draft-adyta-mls-pq-00`: individual draft, intended Experimental, hybrid KEM per ratchet-tree node; example for 1,000 members and ML-KEM-768: about 22.2 KiB per rotation commit vs about 1.3 KiB classical; async mode cuts overhead from about 18x to about 1.5x. Not endorsed by IETF | VERIFIED | https://datatracker.ietf.org/doc/draft-adyta-mls-pq/ | 2026-10-26 |
| `draft-ietf-hpke-pq-05`: ML-KEM-512/768/1024, MLKEM768-P256, MLKEM768-X25519, MLKEM1024-P384; WG document, not yet IESG | VERIFIED | https://datatracker.ietf.org/doc/draft-ietf-hpke-pq/ | rev dated 2026-07-06 |
| `draft-connolly-cfrg-xwing-kem-11`: X-Wing = X25519 + ML-KEM-768, SHA3-256 combiner; public key 1216 bytes, ciphertext 1120 bytes; individual submission, no IETF standing | VERIFIED | https://datatracker.ietf.org/doc/draft-connolly-cfrg-xwing-kem/ | 2026-09-23 |
| Pereq (formerly Cryspen) on PQ group messaging: TreeKEM sender does about log N encapsulations; PQ keys are large; "no concrete benchmark numbers" in the post | VERIFIED | https://pereq.eu/blog/pq-mls/ | 2024-04-10 (old) |
| A deployment of a PQ MLS ciphersuite in production | NOT FOUND (I searched Wire, Discord, Webex pages above; none mention PQ) | | |

Signature note: the hybrid suites 0x0010 to 0x0014 keep CLASSICAL signatures (Ed25519, ECDSA).
Only 0x0020 to 0x0022 sign with ML-DSA. So "hybrid" key agreement protects against
harvest-now-decrypt-later for message confidentiality, but identity and commit authentication
remain classical in most listed suites.

### 2.5 Signal (Q2)

| Claim | Status | Source | Date |
| --- | --- | --- | --- |
| Specs published: XEdDSA/VXEdDSA, X3DH, PQXDH, Double Ratchet, Sesame, ML-KEM Braid. The page lists no SPQR/Triple Ratchet spec page | VERIFIED | https://signal.org/docs/ | 2026-12-09 |
| PQXDH: Revision 3, 2023-05-24 (updated 2024-01-23). KEM is a parameter (example Kyber-1024). "Authentication in PQXDH is not quantum-secure." "not designed to provide protection against active quantum attackers." | VERIFIED | https://signal.org/docs/specifications/pqxdh/ | 2026-12-09 |
| ML-KEM Braid spec: Revision 1, 2025-02-21 (updated 2025-09-26), Rolfe Schmidt. Sparse continuous key agreement; ML-KEM messages are chunked and erasure-coded across messages; about 74 messages per epoch with 32-byte chunks and ML-KEM-768 | VERIFIED | https://signal.org/docs/specifications/mlkembraid/ | 2026-12-09 |
| SPQR / Triple Ratchet announced 2025-10-02: SPQR combined with the Double Ratchet, keys mixed through a KDF; ML-KEM-768; gradual rollout; downgrade only on first message; Signal plans to enforce SPQR on all sessions later. The post does not mention group chats | VERIFIED | https://signal.org/blog/spqr/ | 2025-10-02 |
| libsignal source contains `triple_ratchet.rs`, `pqxdh.rs`, `kem/`, `sender_keys.rs`, `group_cipher.rs`, `sealed_sender.rs`, and crates `keytrans`, `usernames`, `zkgroup` | VERIFIED (directory listing via GitHub API) | https://github.com/signalapp/libsignal | 2026-12-09 |
| libsignal licence AGPL-3.0; "Use outside of Signal is unsupported"; bridge APIs "may change without notice"; latest v0.109.2 (2026-12-08) | VERIFIED | https://github.com/signalapp/libsignal (README, API) | 2026-12-09 |
| Signal-Server: AGPL-3.0, public | VERIFIED (GitHub API) | https://github.com/signalapp/Signal-Server | 2026-12-09 |
| Sealed sender: sender identity inside the envelope; server still sees the recipient and a delivery token; IP and timing correlation "ongoing development" | VERIFIED | https://signal.org/blog/sealed-sender/ | 2018-10-29 (old) |
| Private groups: group state stored on the server as ciphertext under a GroupMasterKey; anonymous credentials; server "can't read names, memberships, or identities" but enforces access rules. The post does not mention sender keys; sender-key group transport exists only as code in libsignal (above) | VERIFIED | https://signal.org/blog/signal-private-group-system/ | 2019-12-09 (Technology Preview; may have changed) |
| Usernames: not stored in plaintext; if given a plaintext username the server can link it to the account | VERIFIED | https://signal.org/blog/phone-number-privacy-usernames/ | 2024-02-20 |
| Key transparency ("Automatic Key Verification"): built on key transparency; Cloudflare and Trail of Bits are third-party auditors; needs the contact's phone number; does not prove who controls the number | VERIFIED | https://signal.org/blog/automatic-key-verification/ | 2026-08-11 |
| Secure backups: opt-in, daily, "Only you can decrypt your backup archive", 64-char recovery key never sent to Signal; paid tier 1.99 USD/month | VERIFIED | https://signal.org/blog/introducing-secure-backups/ | 2025-09-08 |
| What Signal server holds: Signal's own page says messages, calls, contacts, groups, profile and stickers are E2EE and "cannot turn over information that we never had access to"; the page does not list what is produced | VERIFIED | https://signal.org/bigbrother/ | latest entry 2026-11-03 |
| Signal bots: no official bot API found; the ecosystem uses unofficial signal-cli as a linked device | RELAYED (search results, not opened) | search 2026-12-09 | |

What AGPL means for embedding (inference, not legal advice): linking libsignal into a
network service or an app makes the combined work subject to AGPL, which requires offering the
source of that service to its users. Our repo is public, so source offer is not itself the
problem, but Signal says it does not support use outside Signal and the API can break. So
adopt the PUBLISHED SPECS (PQXDH, ML-KEM Braid, Double Ratchet), not the library.

### 2.6 Matrix (Q3)

| Claim | Status | Source | Date |
| --- | --- | --- | --- |
| Spec v1.19 current; release date 2026-07-08; adds encrypted history sharing "as per MSC4268", `mutual_rooms` endpoint | VERIFIED | https://spec.matrix.org/latest/ and /v1.19/changelog/v1.19/ | 2026-07-08 |
| Matrix 2.0 launched 2024-10-29 as Simplified Sliding Sync (MSC4186), native OIDC (MSC3861), MatrixRTC (MSC4143); sliding sync built into Synapse. matrix.org's own OIDC migration status not confirmed | RELAYED (search snippet of matrix.org blog titles; blog page not opened) | https://matrix.org/blog/2024/10/29/matrix-2.0-is-here/ | 2024-10-29 |
| Sliding sync extension MSCs (receipts, account data, E2EE, to-device) in Final Comment Period | RELAYED (This Week in Matrix 2026-10-16, not opened) | https://matrix.org/blog/2026/10/16/this-week-in-matrix-2026-10-16/ | 2026-10-16 |
| Encryption today: Olm (pairwise) and Megolm (group sender-key ratchet), with cross-signing, server-side key backup, key export. Vodozemac (Rust) 0.12.0 released 2026-12-02, Apache-2.0 | VERIFIED (spec contents, GitHub API) | https://spec.matrix.org/v1.19/client-server-api/ ; https://github.com/matrix-org/vodozemac | 2026-12-09 |
| MLS for Matrix: "Not Yet" (2025-06-20); core difficulty is no central linear ordering of epochs ("decentralised MLS") | VERIFIED (page) | https://arewemlsyet.com/ | 2025-06-20 |
| Matrix PQ: issue #975 "Quantum-resistant crypto": 2023-09-21 "we haven't looked much at post-quantum encryption for Olm/Megolm"; 2025-09-03 "PQC is on the plan for the Crypto team at Matrix, though it's lower priority than other work"; 2026-12-04 closed as duplicate of #2491. I did not read #2491 | VERIFIED | https://github.com/matrix-org/matrix-spec/issues/975 | 2026-12-04 |
| PQ wrappers for Olm exist in research and a conference talk (Brazilian work) | RELAYED (search results only) | search 2026-12-09 | |
| Licence history: Element told the Foundation it would fork Synapse and Dendrite; future contributions under AGPLv3 with a CLA; previously Apache-2.0 | VERIFIED | https://matrix.org/blog/2023/11/06/future-of-synapse-dendrite/ | 2023-11-06 |
| Server list: stable = continuwuity (Rust, Apache-2.0), Synapse Pro (Element Commercial), Tuwunel (Rust, Apache-2.0), Synapse (AGPL or Element Commercial); beta = Conduit, Zendrite, Dendrite | VERIFIED | https://matrix.org/ecosystem/servers/ | 2026-12-09 |
| Synapse: v1.167.0 released 2026-12-08, AGPL-3.0 (GitHub API). Install doc: "At least 1GB of free RAM if you want to join large public rooms"; SQLite "should not be used in a production server"; no storage or CPU figures; no small-deployment guidance | VERIFIED | https://element-hq.github.io/synapse/latest/setup/installation.html | 2026-12-09 |
| Dendrite (Element): "maintenance mode", only security fixes; no support for MSC4186 or MSC3861, which "limits use with Element X"; AGPL or paid commercial. The old Foundation repo `matrix-org/dendrite` is archived (v0.13.8, 2024-09) | VERIFIED | https://github.com/element-hq/dendrite | 2026-12-09 |
| Tuwunel v2.1.0 (2026-11-26), Apache-2.0, Rust, RocksDB, "primarily sponsored by the government of Switzerland"; page gives NO memory or disk figures; a study (relayed on its page) says one Tuwunel process beat an 18-worker Synapse on `/sync` in three configurations | VERIFIED (page claims) | https://github.com/matrix-construct/tuwunel ; https://matrix-construct.github.io/tuwunel/ | 2026-12-09 |
| Element Server Suite: Community plan free, AGPL, "1-100 users", "Non-professional deployments and evaluations"; Enterprise per seat, no price shown; Sovereign per deployment; no hosted Matrix offer on that page | VERIFIED (fetch summary; not raw) | https://element.io/pricing | 2026-12-09 |
| Room version 12 state resolution is a modified v2 algorithm (iterative auth checks, conflicted state subgraph). The spec page does not discuss cost | VERIFIED | https://spec.matrix.org/v1.19/rooms/v12/ | 2026-12-09 |
| Appservices: spec v1.17+ lets appservices "create and delete devices to manage the encryption for their users", masquerade as a `device_id`, and skip UIA for device deletion and cross-signing upload. The spec has no section saying bots may use E2EE generally | VERIFIED | https://spec.matrix.org/v1.19/application-service-api/ | 2026-12-09 |
| Matrix Rust SDK: each client is a `Device`; room keys are stored encrypted locally; default store supports one device; access token tied to one device ID | VERIFIED | https://matrix-org.github.io/matrix-rust-sdk/matrix_sdk/encryption/index.html | 2026-12-09 |

Why federation is costly (inference from the above): every homeserver in a room keeps a copy of
the room's event DAG and runs state resolution on conflicts; a joining server downloads room
state. Synapse documents 1 GB of RAM just to join big public rooms. The spec pages I read do not
give a cost figure for state resolution (NOT FOUND).

Is one homeserver per user realistic? UNVERIFIED for memory. I found no vendor number for an
idle small homeserver. Tuwunel states no figures. Evidence for: Rust single-binary servers exist
and are stable (Tuwunel, continuwuity). Evidence against: Dendrite is in maintenance mode, Synapse
asks 1 GB for large rooms, ESS Community is capped at 100 users, and per-user federation means
every user's server must exchange events and keys with every room's other servers. A measurement
would need a build VM and is out of scope here (no installs).

### 2.7 XMPP (Q4)

| Claim | Status | Source | Date |
| --- | --- | --- | --- |
| OMEMO XEP-0384 v0.9.1, status Experimental, last updated 2026-04-06; namespace `urn:xmpp:omemo:2`; X3DH + Double Ratchet, AES-256-CBC with HMAC-SHA-256; groups via MUC (non-anonymous, members-only); a future revision "might use MIX"; no PQ | VERIFIED (raw status + fetch) | https://xmpp.org/extensions/xep-0384.html | 2026-04-06 |
| MIX XEP-0369 v0.14.6, Experimental, last updated 2020-12-01 | VERIFIED (raw) | https://xmpp.org/extensions/xep-0369.html | 2020-12-01 |
| MAM XEP-0313 v1.1.3, Stable, 2025-04-09; defines no E2EE mechanism; server stores the stanza as received | VERIFIED | https://xmpp.org/extensions/xep-0313.html | 2025-04-09 |
| Push XEP-0357 v0.4.1, status Deferred, last updated 2020-02-11, warning "not recommended for production systems"; payload may carry `last-message-sender` and `last-message-body`; privacy note says bodies go through third parties | VERIFIED (raw status) | https://xmpp.org/extensions/xep-0357.html | 2020-02-11 |
| Prosody: MIT/X11, 13.0.8 released 2026-11-25; "efficient with system resources" | VERIFIED | https://prosody.im/ | 2026-11-25 |
| ejabberd 26.09 released 2026-09-30; GitHub licence field NOASSERTION (licence text not read) | VERIFIED version; licence UNVERIFIED | https://github.com/processone/ejabberd | 2026-12-09 |
| Snikket server repo: Apache-2.0, active push 2026-12-08 | VERIFIED (GitHub API) | https://github.com/snikket-im/snikket-server | 2026-12-09 |
| Whether anyone builds NEW products on XMPP | NOT FOUND (only Snikket seen; I did not survey) | | |
| Cost to run: no figure found for either server | NOT FOUND | | |

Read: the ecosystem still works and the base RFCs are stable, but the E2EE group story
(OMEMO in MUC) is Experimental and classical, and the key mobile-push spec is formally Deferred.

### 2.8 What the server can read, history, multi-device, search, push (Q5)

| | MLS (as in Wire/DAVE/RCS) | Signal | Matrix (Olm/Megolm) | XMPP OMEMO |
| --- | --- | --- | --- | --- |
| Server reads content | No | No | No (encrypted rooms) | No (OMEMO payloads) |
| Server sees membership | Depends: RFC 9750 says the DS can learn it; DAVE's gateway sees members, epochs, join and leave | Group state is encrypted on the server; recipient visible per delivery (sealed sender removes sender only) | Yes: room state and membership events are visible to servers (spec: image packs and unencrypted state are server-visible; no encrypted state events defined) | Yes (MUC is non-anonymous, server-side rooms) |
| Server sees timing, size | Yes (inference) | Yes (inference); IP and timing "ongoing development" | Yes | Yes |
| History for new joiners | None in MLS; application's job (RFC 9750) | Secure backups (user-held key); device link history transfer NOT READ (Signal support page returned 403) | Key backup and, new in v1.19, encrypted history sharing (MSC4268) | MAM stores stanzas; no E2EE history story in XEP-0313 |
| Multi-device | Each device is a client in the group (RFC 9750); Wire "8 devices" per user | Linked devices (not read today) | Per-device keys, cross-signing | Per-device OMEMO keys |
| Search under E2EE | Not defined; must be client-side (inference) | Client-side (inference) | Spec has server-side `/search`, which cannot see ciphertext content (inference); Seshat is an indexer library; I could not confirm it is the client-side E2EE index. UNVERIFIED | Not defined |
| Push on iOS | See below | Payload contents NOT FOUND (not opened) | Spec: `event_id_only` format lets the homeserver populate only `event_id`, `room_id`, `counts`, `devices` | XEP-0357 payload may carry sender and body (privacy note says limit it) |

Push under E2EE on iOS (VERIFIED, Apple docs, read raw 2026-12-09):
- A Notification Service Extension can "Decrypt data sent in an encrypted format". It runs only
  for remote notifications that show an alert and carry `mutable-content` set to 1.
- It has "only about 30 seconds"; if it fails, the system shows the original notification.
- The APNs JSON payload is limited to 4 KB (4096 bytes), 5 KB for VoIP.
  (https://developer.apple.com/documentation/usernotifications and
  .../sending-notification-requests-to-apns)
- Consequence (inference): the push can carry a small ciphertext or just an id; the extension
  fetches and decrypts the rest. An X-Wing ciphertext (1120 bytes) would fit once, but a
  PQ Welcome or large commit would not. Android push (FCM) limits were NOT READ.

### 2.9 THE TENSION: agents in E2EE rooms (Q6)

An agent that reads a room must see plaintext. Existing systems, from primary sources:

| System | How the agent is treated | What its host can read | Source | Date |
| --- | --- | --- | --- | --- |
| Wire Apps | An App is a participant in the MLS conversation; "run inside the same end-to-end encryption envelope as every other conversation"; paid teams, per-conversation enable. The example handler receives `wireMessage.text`, so the App receives decrypted text (the page's own wording does not say so; that is the fetch reader's inference from the code sample) | The App's host reads everything the App is shown; the Wire server reads nothing | https://wire.com/en/blog/sdk-apps-live-in-production | 2026-05-05 |
| Matrix bots and appservices | Bot is a normal user with its own device keys (Rust SDK: `Device`, keys in a local encrypted store); spec lets appservices create devices | The bot's host reads every message of every encrypted room the bot is in, and holds the room keys | spec v1.19 appservice API; Rust SDK page | 2026-12-09 |
| Signal | No official bot API found; unofficial signal-cli as linked device. Signal's president says integrating an app with agents "would undermine the privacy of your messages" and that agent data is processed "probably in the clear" (SXSW) | n/a: a linked-device bot reads all that account's messages | https://techcrunch.com/2025/03/07/signal-president-meredith-whittaker-calls-out-agentic-ai-as-having-profound-security-and-privacy-issues (secondary report of a talk) | 2025-03-07. Later items (Fortune 2025-11-27, Bloomberg 2026-01-20) RELAYED via search only |
| WhatsApp + Meta AI | Meta AI is invoked in a chat with @Meta AI; Private Processing runs in a confidential VM (TEE); request encrypted from the device to the TEE with an ephemeral key; remote attestation against a third-party ledger; stateless; OHTTP hides the IP; Meta says it plans to publish binaries and a whitepaper | Meta states it "should not be able" to read; this is a promise backed by attestation, not a mathematical guarantee. Messages sent to Meta AI as a chat member are not described by that post | https://engineering.fb.com/2025/04/29/security/whatsapp-private-processing-ai-tools/ | 2025-04-29 (plans "in the coming weeks"; later status NOT FOUND) |
| WhatsApp "Advanced Chat Privacy" | A per-chat switch that blocks AI features and export; by default any member can toggle it; off by default | n/a | EFF article via search | RELAYED, 2025-09 |
| Apple Private Cloud Compute | Stateless processing, "technically enforceable" guarantees, non-targetability, published software images and a transparency log | Apple says user data leaves no trace; not an E2EE chat agent | https://security.apple.com/blog/private-cloud-compute/ | 2024-06-10 |
| Google Private AI Compute | Gemini in a "hardware-secured sealed cloud environment" (Titanium Intelligence Enclaves), remote attestation; "remains accessible only to you and no one else, not even Google" | vendor claim; technical brief not read | https://blog.google/technology/ai/google-private-ai-compute/ | 2025-11-11 |
| Discord, Webex, RCS | No agent role found | | | |

The three honest options for us (PROPOSAL):
- A. Agent as a member device (Wire/Matrix model). Simple, auditable: the agent's host reads
  what the room says. If the agent runs on the same machine as a user's computer (a Choir
  computer), "the host reads it" means the user's own computer. This is the model that matches
  our product (the automatic computer is the user's own).
- B. Agent in an attested enclave, member key lives inside it (Private Processing model). Stronger
  but we would depend on a TEE vendor and on attestation we have not studied. Not needed for a
  first design.
- C. Refuse E2EE for agent rooms and say so (server-readable rooms). Honest and simplest for a
  public agent room.

Strongest objection to A: a prompt-injected or compromised agent leaks every room it is in.
Signal's president makes this argument. Mitigation is policy (agent joins only rooms where users
accept it, shown as a member in the roster), not crypto.

## 3. NOT FOUND / UNVERIFIED

- A PQ MLS ciphersuite in production anywhere: NOT FOUND.
- Any security audit of OpenMLS: not found on README, `openmls.tech`; mls-rs states none. I
  recall earlier audits but UNVERIFIED today.
- OpenMLS 0.10.0 GitHub release object: CHANGELOG lists it but the API's "latest" is 0.9.0.
- Signal server push payload contents; Signal device-link history transfer (support page 403);
  Signal group transport via sender keys at Signal today (code exists, no spec read).
- Signal agent statements after 2025-03: secondary only.
- Matrix: homeserver memory/disk per small server; state-resolution cost figures; Matrix
  Foundation/Element licence changes after 2023-11; Element Matrix hosting prices (Enterprise
  price hidden); #2491 (PQ duplicate) contents; matrix.org's own OIDC migration; MSC4268 text.
- Matrix client-side E2EE search (Seshat) confirmation.
- XMPP: cost to run; ejabberd licence text; any new product besides Snikket; MIX deployment.
- Android FCM payload limit for E2EE push.
- GSMA RCS UP 3.0 MLS spec contents (group chat E2EE yes/no).
- Wire ciphersuite and what Wire's server sees (the page returned no detail).
- Apple PCC and Google PAIC technical papers (only blog pages read).
- Whether RFC 9750 tail (last 24,000 characters) says anything on PQ.

## 4. Questions for the owner

1. Agent trust model for rooms. Options: A agent as member device (host reads), B enclave,
   C server-readable agent rooms. Default: A, with the agent visible as a member and added only
   by explicit room action; record that its host reads the room.
2. Is E2EE required for DMs between users in phase 1, or may phase 1 be server-readable
   (like Slack) with E2EE specified but later? Default: design for MLS from day one, ship
   server-readable only if the user chooses an agent-in-room feature that needs it.
3. Federation: between Mike and Choir computers only, or open to outside servers? Default:
   closed, our own DS; MLS has no finished federation draft (expired 2023-09).
4. Acceptable to adopt a copyleft-free stack only (OpenMLS MIT, mls-rs Apache/MIT) and avoid
   libsignal (AGPL) and core-crypto (GPL)? Default: yes.

## 5. Sources

Fetched 2026-12-09 unless noted. Pages opened with WebFetch (summarised) unless "raw".
- https://www.rfc-editor.org/rfc/rfc9750.html (first 100k of 124k chars)
- https://datatracker.ietf.org/wg/mls/documents/
- https://datatracker.ietf.org/doc/draft-ietf-mls-pq-ciphersuites/
- https://datatracker.ietf.org/doc/draft-ietf-mls-combiner/
- https://datatracker.ietf.org/doc/draft-adyta-mls-pq/
- https://datatracker.ietf.org/doc/draft-ietf-hpke-pq/ (first 100k of 171k)
- https://datatracker.ietf.org/doc/draft-connolly-cfrg-xwing-kem/
- https://github.com/openmls/openmls (README, CHANGELOG raw); https://openmls.tech/
- https://github.com/awslabs/mls-rs ; https://github.com/cisco/mlspp (API only)
- https://raw.githubusercontent.com/mlswg/mls-implementations/main/implementation_list.md
- GitHub API repo/release/tag metadata for: openmls, mls-rs, mlspp, vodozemac, synapse, dendrite
  (element-hq and matrix-org), tuwunel, matrix-rust-sdk, matrix-authentication-service, libsignal,
  Signal-Server, core-crypto, dave-protocol, ejabberd, snikket-server
- https://wire.com/en/blog/wire-mls-is-now-generally-available ;
  https://wire.com/en/blog/sdk-apps-live-in-production ; https://docs.wire.com/latest/understand/mls.html
- https://discord.com/blog/bringing-dave-to-all-discord-platforms ;
  https://github.com/discord/dave-protocol (+ protocol.md)
- https://blog.webex.com/hybrid-work/scalable-end-to-end-security-in-webex/
- https://www.gsma.com/newsroom/article/rcs-encryption-a-leap-towards-secure-and-interoperable-messaging ;
  https://www.gsma.com/newsroom/?p=25794
- https://pereq.eu/blog/pq-mls/
- https://signal.org/docs/ ; /docs/specifications/pqxdh/ ; /docs/specifications/mlkembraid/ ;
  /blog/spqr/ ; /blog/sealed-sender/ ; /blog/signal-private-group-system/ ;
  /blog/phone-number-privacy-usernames/ ; /blog/automatic-key-verification/ ;
  /blog/introducing-secure-backups/ ; /bigbrother/
- https://raw.githubusercontent.com/signalapp/libsignal/main/README.md ; directory listing of
  `rust/` and `rust/protocol/src` via GitHub API
- https://techcrunch.com/2025/03/07/signal-president-meredith-whittaker-calls-out-agentic-ai-as-having-profound-security-and-privacy-issues
- https://spec.matrix.org/latest/ ; /v1.19/changelog/v1.19/ ; /v1.19/rooms/v12/ ;
  /v1.19/application-service-api/ ; /v1.19/push-gateway-api/ ; /v1.19/client-server-api/ (raw, grepped)
- https://matrix.org/blog/ ; https://matrix.org/ecosystem/servers/ ;
  https://matrix.org/blog/2023/11/06/future-of-synapse-dendrite/ ; https://arewemlsyet.com/
- https://github.com/matrix-org/matrix-spec/issues/975 ; https://github.com/element-hq/dendrite ;
  https://github.com/matrix-construct/tuwunel ; https://matrix-construct.github.io/tuwunel/ ;
  https://github.com/matrix-org/seshat ; https://element.io/pricing ;
  https://element-hq.github.io/synapse/latest/setup/installation.html ;
  https://matrix-org.github.io/matrix-rust-sdk/matrix_sdk/encryption/index.html
- https://xmpp.org/extensions/xep-0384.html ; xep-0369 ; xep-0357 ; xep-0313 (raw status);
  https://prosody.im/ ; https://prosody.im/doc/modules/mod_mam ;
  https://www.process-one.net/blog/
- https://engineering.fb.com/2025/04/29/security/whatsapp-private-processing-ai-tools/ ;
  https://security.apple.com/blog/private-cloud-compute/ ;
  https://blog.google/technology/ai/google-private-ai-compute/
- Apple developer JSON for notification service extension and APNs payload (raw)
- Web searches (results RELAYED only): Signal key transparency, Whittaker agent statements,
  Signal usernames/groups, GSMA/Apple RCS, Webex MLS, Wire Apps, Signal bots, Matrix 2.0,
  Matrix MLS/PQ, WhatsApp Private Processing/EFF.
- Repo files: `the repository/CLAUDE.md` (policy). Not read: docs/system-map.md,
  the pq-research directory (empty).

## 6. Tables (protocol comparison, Q7)

| Protocol | What it gets right | Cost to run and to adopt | Licence constraints | PQ status today | Fit for "agent is a room member" |
| --- | --- | --- | --- | --- | --- |
| MLS (RFC 9420/9750) | FS and PCS for groups to tens of thousands; standard; deployed (Wire, DAVE, RCS) | Own a DS and AS (small); client library; must build history, multi-device, search, push | OpenMLS MIT; mls-rs Apache-2.0 or MIT; MLSpp BSD-2; core-crypto GPL-3.0 | PQ suites draft in IESG (telechat 2026-12-17); OpenMLS 0.10.0 feature flag; no PQ deployment found | Good: agent is an ordinary client; Wire Apps does exactly this |
| Signal protocol | Mature PQ session setup (PQXDH) and PQ ratchet (SPQR, 2025-10); sealed sender; key transparency | Cannot embed libsignal cleanly; server is Signal's | libsignal and Signal-Server AGPL-3.0; "use outside of Signal is unsupported" | PQXDH rev 3; SPQR announced 2025-10-02; auth classical | Poor: no bot API, public position against agents |
| Matrix | Federation; rich ecosystem; encrypted history sharing in v1.19; appservice device management | Synapse heavy (1 GB for big rooms); Tuwunel light; ESS Community capped at 100 users, Enterprise price hidden | Synapse AGPL (or commercial); Tuwunel/continuwuity Apache-2.0; vodozemac Apache-2.0 | None; "lower priority" (2025-09); MLS "Not Yet" | Workable: bots are devices with keys, but E2EE bot setup is fiddly |
| XMPP + OMEMO | Cheap servers; stable base protocol | Prosody and ejabberd light (no figures found) | Prosody MIT; ejabberd licence not read | None | Possible but OMEMO group chat is Experimental and push is Deferred |
| Enclave-hosted agent (WhatsApp PP, PCC, PAIC) | Agent reads plaintext without the operator seeing it, if attestation holds | Needs TEE hardware, attestation infrastructure, vendor trust | n/a | not examined | Only way to give a server-side agent plaintext while claiming operator blindness |

## 7. What we need from the PQ program (Q8)

Precise requests, each with why:

1. A single recommended hybrid KEM for key agreement, in MLS terms. The MLS draft's hybrid
   suites use ML-KEM-768 + X25519 (0x0010/0x0011/0x0020) or + P-256. State whether to pick
   0x0010 (Ed25519 signatures) or 0x0020 (ML-DSA-44) and why.
2. A signature choice for (a) identity credentials and (b) commit/message signing. Only suites
   0x0020 to 0x0022 sign with ML-DSA; others stay classical. We need the ML-DSA public key and
   signature sizes (not read here) because key packages, every commit and every welcome carry
   them, and a push payload is capped at 4096 bytes (APNs, verified).
3. Whether a hybrid signature (classical + ML-DSA) is required for identity, given MLS has no
   composite-signature suite in the list I read (all suites carry one signature scheme).
4. Library check: which MLS library has a ciphersuite with ML-KEM or X-Wing AND ships a Go,
   Swift or Kotlin binding or a build for iOS and Android. OpenMLS 0.10.0 has the PQ suites
   behind a feature flag and CI-builds aarch64-apple-ios and Android targets (README: "built
   but not tested"). mls-rs README does not mention ML-KEM. For Go, the WG list shows `go-mls`
   (in progress) and `mls-go`; whether either does PQ is NOT FOUND.
5. Whether to wait for IESG: draft is at IESG with an open DISCUSS and IANA "Not OK"; code
   points may change. Decide whether to track the draft or pin a code point privately.
6. Size and cost on the mobile push path: confirm that a ratchet-tree update with a hybrid KEM
   is delivered by fetch, not in the push payload. Quote the group-size cost: the Adyta draft
   estimates 22.2 KiB per rotation commit for 1,000 members vs 1.3 KiB classical.
7. A view on the combiner (`draft-ietf-mls-combiner-02`, expired) as an alternative: classical
   MLS with PQ seeded from a smaller PQ group, cheaper per commit but not an adopted standard.
8. Signal-style two-party PQ for DMs if we do not use MLS for 1:1: PQXDH and ML-KEM Braid are
   published specs; ask whether to reuse the specs with our own implementation.
9. HPKE-PQ status: `draft-ietf-hpke-pq-05` defines the KEM names that MLS refers to; ask for a
   statement of which Go/Swift/Kotlin crypto library implements MLKEM768-X25519 (X-Wing).
