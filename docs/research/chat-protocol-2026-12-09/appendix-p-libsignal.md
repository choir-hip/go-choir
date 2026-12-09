# M: libsignal as the core? (read 2026-12-09)

One researcher's page for [the chat-protocol report](README.md), read-only, 2026-12-09, written in about ten minutes at the owner's pace. Kept as written apart from local paths; the lead's synthesis is in [appendix R](appendix-r-rerank-and-experiment.md). Proposals here are the researcher's.

Format: claim | status | URL | date read (all 2026-12-09). Raw files from github raw were read on `main`; "main" was libsignal v0.109.2 (tag/release page shows 2026-12-08).

## 1. Answer in ten lines

1. The owner's belief is mostly right: libsignal is post-quantum for key agreement AND for the ongoing ratchet (PQXDH + SPQR "Triple Ratchet"). Not for signatures or identity keys.
2. Identity and prekey signatures are still classical (XEdDSA on Curve25519). Authentication is not post-quantum. PQXDH spec says so in plain words.
3. The KEM is Kyber-1024 in the code (`KeyType::Kyber1024`); the PQXDH spec is revision 3 (2024-01-23) and names CRYSTALS-Kyber-1024. An ML-KEM-1024 feature exists in code with a comment that it "may still change". The SPQR post uses ML-KEM 768.
4. Licence is AGPL-3.0-only, README says "Use outside of Signal is unsupported", with no additional permission found. Our public repos help with source offer, but linking in a store app and the "network use" clause need a lawyer.
5. Groups are sender keys over pairwise sessions, up to 1,000 members. No tree-based post-compromise security like MLS; group content keys are only as PQ as the pairwise session that carries them (the app does the carrying, libsignal only builds the messages).
6. No official browser/WASM build found. Official: Rust, Java/Android, Swift, Node (TypeScript). Go: only a cgo wrapper in the mautrix bridge (static library), no pure Go.
7. Signal is deliberately not federated; there is no server, directory, or delivery in libsignal for third parties. We would supply all of that.
8. Replacing Olm with libsignal under Matrix: nobody has done or proposed it that I found. Matrix's own route is vodozemac PR #120 (Kyber, draft since 2024-01-30, "still on hold", 2026-06-04, waiting on funding and an audit).
9. Practical post-quantum path for Matrix: finish a vodozemac-style PQXDH (or port the spec; Signal put PQXDH in the public domain per a Matrix thread, RELAYED) rather than link libsignal.
10. Unknown: whether SPQR is usable by third parties (it is AGPL-3.0-only in its own crate and pulled by libsignal), and any lawyer's view of AGPL for our case.

## 2. Findings by question

### Q1 Post-quantum state

| Claim | Status | Source |
|---|---|---|
| PQXDH announced 19 Sep 2023, "first step"; hybrid: X25519 plus Kyber, "any attacker must break both" | VERIFIED | https://signal.org/blog/pqxdh/ |
| PQXDH spec Revision 3, 2023-05-24, last updated 2024-01-23; KEM is CRYSTALS-KYBER-1024 | VERIFIED | https://signal.org/docs/specifications/pqxdh/ |
| Spec still relies on discrete log "for mutual authentication in this revision"; prekey signatures are XEdDSA (curve); spec warns that PQ ring/designated-verifier signatures are not available, "We urge the community to work" on it | VERIFIED | same |
| Spec: formally analysed symbolically in ProVerif and computationally in CryptoVerif (authors in spec refs 12,13) | VERIFIED | same |
| SPQR announced 02 Oct 2025 by Signal (Graeme Connell, Rolfe Schmidt): mixed with Double Ratchet as "Triple Ratchet"; "eventually all of your conversations will move to this new protocol" | VERIFIED | https://signal.org/blog/spqr/ |
| SPQR used ML-KEM 768 (EK 1184 bytes, CT 1088 bytes), erasure-code chunking so each message carries a chunk; formal verification with Cryspen: ProVerif models plus F* extraction of the Rust | VERIFIED | same |
| libsignal code includes SPQR: `spqr = { git = ".../SparsePostQuantumRatchet.git", tag = "v1.7.0" }` in workspace; `ratchet.rs` calls `spqr::initial_state`; message version 4 is current, 3 is "PRE_KYBER" | VERIFIED (code read) | Cargo.toml, rust/protocol/src/ratchet.rs, protocol.rs on raw.githubusercontent.com/signalapp/libsignal/main |
| SPQR crate licence `AGPL-3.0-only` | VERIFIED | raw.githubusercontent.com/signalapp/SparsePostQuantumRatchet/main/Cargo.toml |
| Kyber in libsignal: `KeyType::Kyber1024` ("NIST standardized Kyber1024 and Kyber768 KEMs"); optional `mlkem1024` feature with comment "ML-KEM matches the NIST standard version of Kyber. It may still change"; uses libcrux-ml-kem 0.0.10 | VERIFIED (code read) | rust/protocol/src/kem.rs, rust/protocol/Cargo.toml |
| Independent audit of libsignal as a whole | NOT FOUND (not searched beyond the pages above) | |

### Q2 Groups

| Claim | Status | Source |
|---|---|---|
| libsignal exposes sender keys: `group_encrypt`, `group_decrypt`, `create_sender_key_distribution_message`, `process_sender_key_distribution_message`; `SenderKeyDistributionMessage` is a protocol struct; `MAX_SENDER_KEY_STATES = 5` | VERIFIED (code) | rust/protocol/src/group_cipher.rs, protocol.rs, consts.rs |
| zkgroup, zkcredential, poksho crates for "zero-knowledge groups", based on "The Signal Private Group System" (Chase, Perrin, Zaverucha) | VERIFIED | libsignal README |
| Group size 1,000 | RELAYED (search snippet of Signal support, direct fetch returned 403; EFF SSD also says it) | https://support.signal.org/hc/articles/360007319331 |
| SKDM rides pairwise sessions | INFERENCE: the SKDM is an ordinary message the app sends through the pairwise session, which uses PQXDH and Triple Ratchet. libsignal does not send it for you. I did not find a Signal doc stating it. |  |

Comparison with MLS (my analysis, not a Signal claim): sender keys give forward secrecy per sender chain but healing after compromise only occurs when a sender rotates and redistributes its key to all members pairwise; membership change means every member re-sends a new sender key to everyone changed (O(n) pairwise messages per sender after a removal). MLS gives group-wide post-compromise security with O(log n) updates. The sender-key chain itself is a hash ratchet only: no asymmetric ratchet, so the SPQR benefit does not reach group message chains, only the key-distribution hop.

### Q3 Multi-device, sealed sender, key transparency

| Claim | Status | Source |
|---|---|---|
| Sealed sender in libsignal: `sealed_sender_encrypt`, `sealed_sender_multi_recipient_encrypt`, `sealed_sender_decrypt` | VERIFIED (code) | rust/protocol/src/sealed_sender.rs |
| Multi-device: addresses carry a device id (`ProtocolAddress`); each device has its own pairwise sessions (fan-out) | INFERENCE from code names only; no Signal doc read |  |
| Key transparency shipped as "Automatic Key Verification", blog 11 Aug 2026 (Katherine Yen); Cloudflare and Trail of Bits as auditors (RELAYED by search summaries); libsignal workspace includes `rust/keytrans` | VERIFIED (blog, Cargo.toml) | https://signal.org/blog/automatic-key-verification/ |

### Q4 Licence

- `LICENSE` is the full GNU AGPL v3 text (19 Nov 2007); README ends: "Licensed under the GNU AGPLv3"; Cargo files carry `SPDX-License-Identifier: AGPL-3.0-only`. VERIFIED, raw.githubusercontent.com/signalapp/libsignal/main/{LICENSE,README.md,rust/protocol/Cargo.toml}.
- README: "Use outside of Signal is unsupported... All APIs and implementations are subject to change without notice." VERIFIED.
- Additional permission or App Store exception: NOT FOUND in LICENSE or README. A CLA is required for contributions (README).
- What the AGPL text says (not legal advice): (a) a distributed app that links libsignal is a covered work; the whole combined work must be offered under AGPL with source ("Corresponding Source") to everyone who receives it. Whether App Store terms are compatible is the known open question for GPL-family licences; the licence text has no exception, and a lawyer decides. (b) Section 13: if you modify the program and users interact with it remotely over a network, you must offer them the source of your modified version. A server that merely runs unmodified libsignal still carries the general AGPL conditions for conveyed copies. Our public repos make source offer easy, but the offer must cover the combined work, so every linked module must be AGPL-compatible. Our existing AGPL-3.0 repo is compatible; a non-AGPL (for example MIT or Apache) repo that links libsignal becomes AGPL as a whole when distributed.

### Q5 Bindings

| Claim | Status | Source |
|---|---|---|
| Implemented in Rust; wrappers in Java, Swift, TypeScript; JNI/C/Node bridges unstable | VERIFIED | README |
| Java packages `org.signal:libsignal-client/-server/-android` on Signal's own Maven repo | VERIFIED | README |
| Swift Package `LibSignalClient`, pin "exact: X.Y.Z" | VERIFIED | swift/README.md |
| Node package `@signalapp/libsignal-client` version 0.109.2 | VERIFIED | node/package.json |
| Latest release v0.109.2, 2026-12-08 | VERIFIED | https://github.com/signalapp/libsignal/releases |
| Official WASM/browser build | NOT FOUND (README mentions none; no wasm in node package.json) |  |
| Go: no official. mautrix-signal embeds `pkg/libsignalgo` = "Go bindings for libsignal", built from `libsignal_ffi.a` static library; so cgo, not pure Go | VERIFIED | https://github.com/mautrix/signal (pkg/libsignalgo/README.md), AGPL licence on that repo |
| Pure-Go PQXDH port | NOT FOUND |  |

### Q6 Use outside Signal

- mautrix-signal links libsignal (cgo) to bridge Matrix to the Signal service; it is a client of Signal's own network and itself AGPL. VERIFIED (repo files above).
- Federation: Signal's founder wrote in 2016 "I no longer believe that it is possible to build a competitive federated messenger at all" and "One of the controversial things we did with Signal early on was to build it as an unfederated service." VERIFIED, https://signal.org/blog/the-ecosystem-is-moving/ (dated 10 May 2016, old).
- Other products linking libsignal for their own network, WhatsApp's own code, Session's fork: NOT FOUND (not searched in depth; beeper/libsignal fork appeared in search results only).
- We would supply: server, prekey directory (including Kyber last-resort prekeys), delivery queue, device lists, group state, federation, identity, abuse control. libsignal ships crates for Signal's own services (zkgroup, attest for SGX/HSM, usernames) that are not a deployable server.

### Q7 libsignal sessions under Matrix room keys

- Nobody found who has done or proposed replacing Olm by libsignal. Searched via web search; GitHub code search needs auth, so matrix-spec-proposals repo was not grepped. NOT FOUND (partial).
- matrix-spec issue #975: thread says Olm could probably get a PQXDH version; "Signal released PQXDH into the public domain"; PQXDH covers encryption only, signatures stay classical (RELAYED via search summary; I did not open the issue). https://github.com/matrix-org/matrix-spec/issues/975
- vodozemac PR #120 "Add support for PQXDH" by poljar, opened 2024-01-30, draft; uses Kyber (Argyle-Software implementation); lacks AEAD choice, protobuf encoding, fallback key, fuzzing, libolm pickling; 2026-06-04: "No updates, still on hold"; plan "basically waiting on funding" and "ideally incorporate an independent audit". VERIFIED https://github.com/matrix-org/vodozemac/pull/120. It does not mention libsignal or licence. Why Matrix does not use libsignal: no statement found. NOT FOUND (my inference: AGPL plus "unsupported", plus a Rust-native Matrix SDK that already has vodozemac under Apache).
- Design sketch (PROPOSAL): Matrix Olm carries Megolm room keys as `m.room_key` to-device events. libsignal sessions could carry the same payload (the Olm to-device envelope is just an AEAD channel with prekeys). That would make Megolm session keys PQ-protected in transit, but Megolm content encryption stays symmetric (post-quantum fine), identity (Ed25519/Curve25519 device keys and cross-signing) stays classical. Strongest objection: it forks the Matrix device-key and prekey format, so non-us clients cannot interoperate, and we inherit AGPL for the client.

## 3. NOT FOUND / UNVERIFIED

- Browser/WASM official build; pure-Go PQXDH/Triple Ratchet.
- Statement that SKDMs ride PQ sessions in Signal's apps (inferred).
- Signal's own docs on multi-device (not read).
- Third-party libsignal products other than mautrix-signal.
- Any Matrix MSC naming libsignal or PQXDH other than issue #975 (not opened) and vodozemac #120.
- Signal group size 1,000 first-hand (support page 403).
- Independent audit of libsignal.
- Any additional permission or App Store note from Signal.

## 4. Questions for the owner

1. Is an AGPL-3.0 client and server acceptable for the whole chat stack? Options: yes (libsignal usable), no. Default: no; do not link libsignal until a lawyer reviews.
2. Is post-quantum authentication (signatures) required, or only harvest-now-decrypt-later protection? Default: only the latter, as Signal does.

## 5. Strongest case for libsignal as our core

It is the only deployed, formally analysed, post-quantum messaging ratchet: PQXDH (ProVerif and CryptoVerif analysed) plus SPQR with ML-KEM and F*/ProVerif verification, run by billions of users and kept current (release 2026-12-08). Matrix has no equivalent: its PQXDH work has been on hold since 2024 for lack of funding. libsignal also brings sealed sender, zkgroup private groups, and key transparency (shipped Aug 2026), and official Swift, Kotlin and TypeScript bindings cover the phone app and Node. With an AGPL stack already in our repos, the licence cost may be near zero for us, and we would get PQ pairwise channels today, not after a funded audit of a Rust crate. We could still keep Matrix rooms and Megolm for transport, replacing only the Olm layer.

## 6. Strongest case against

Signal says use outside Signal is "unsupported" and APIs "subject to change without notice"; the repo bundles Signal-specific services we do not need; the licence is AGPL-3.0-only with no found exception, which is a real risk for store distribution and for any non-AGPL module. There is no browser build, and Go support is cgo with a hand-built static library, bad for a Go-first stack. libsignal is built for a central server: no federation, no directory, no delivery, and Signal's founder argued federation cannot work. Group security is sender-key based, weaker than MLS in post-compromise security, and the SPQR gain does not reach group message chains. Signatures stay classical, so authentication is not post-quantum either way. Replacing Olm forks Matrix interop; no one has done it, and Matrix itself is moving toward its own audited PQXDH or MLS. A spec-level port of PQXDH (public domain, RELAYED) in our own code avoids the licence but costs an audit.

## 7. Sources read (2026-12-09)

signal.org/docs/specifications/pqxdh/; signal.org/blog/pqxdh/; signal.org/blog/spqr/; signal.org/blog/automatic-key-verification/; signal.org/blog/the-ecosystem-is-moving/; raw.githubusercontent.com/signalapp/libsignal/main: README.md, LICENSE, Cargo.toml, node/package.json, swift/README.md, rust/protocol/{Cargo.toml, src/kem.rs, group_cipher.rs, sealed_sender.rs, session.rs, ratchet.rs, protocol.rs, consts.rs}; signalapp/SparsePostQuantumRatchet Cargo.toml; github.com/signalapp/libsignal/releases; github.com/matrix-org/vodozemac/pull/120; raw.githubusercontent.com/mautrix/signal go.mod, README, pkg/libsignalgo/README.md; web search summaries (RELAYED): matrix-spec issue 975, support.signal.org groups, key transparency coverage. Not read: repo docs listed in common rules, appendix-i/a1 in the lane (skipped for speed).
