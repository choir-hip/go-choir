# Appendix N: can Matrix carry hybrid post-quantum encryption?

Read 2026-12-09.

Scope: research for the chat protocol program (group chat for a chat app,
web and Capacitor now, native later; Go participants on our side; App
Store; the owner requires "encrypted hybrid post-quantum encryption"). A
sibling program now recommends adopting Matrix for the human room layer.
This page checks whether Matrix can carry hybrid post-quantum protection
inside itself. Nothing here is built; no code was run.

Marks: **verified** (read in the primary source today), **relayed** (a
secondary source, named), **inference** (mine, from verified facts),
**not found**. Method note: pages were read through a fetch tool that
summarises a page with a small model; a number that matters is flagged
and should be re-read raw before anything is built on it. The sibling's
pages are cited as relayed: `git show
origin/lane/chat-protocol-research:docs/research/chat-protocol-2026-12-09/
appendix-j-adopt-matrix.md` (call it J), `appendix-i-build-or-adopt.md`
(I). Our own: appendix M (messaging, pick: MLS with a hybrid suite) and
appendix A (news: the unconfirmed "256-bit curves weakened classically"
reading).

## The claim, checked first

Claim: stock Matrix encryption (Olm/Megolm in vodozemac) is classical; its
post-quantum key-agreement change is an open draft, on hold since
2026-06-04 for lack of funding and an audit, and uses pre-standard Kyber.

Verdict: **true in substance, but with two corrections.**

1. There is **no MSC** for post-quantum Olm. Nothing was found under the
   MSC process for it. The vehicles are spec-repository issues and one
   code PR: matrix-spec issue #2491 (tracker), #2492 "Quantum-resistant
   key agreement in Olm", #2495 "Quantum-resistant root key advancement
   in Olm", and vodozemac PR #120 "Add support for PQXDH". The only
   post-quantum MSC found is MSC4597 (server signing keys, not Olm).
2. The "on hold" status is dated: poljar wrote on 2026-06-04 on PR #120
   "no updates and the work is on hold ... a vague plan but it depends on
   funding ... ideally include an independent audit" (fetch summary of
   the page; the sibling quotes the same words). It has since moved:
   on 2026-12-04 issue #2492 was opened by a core developer (richvdh)
   saying "implementation work has started" at PR #120 and that it
   "needs cleanup and specification". So the claim "on hold" is stale
   for the spec side (a tracked issue, Backlog) and true for the code
   (PR still a draft, last code commits dated 2023-12-25).

Details of PR #120 (**verified**, https://github.com/matrix-org/vodozemac/pull/120,
2026-12-09): draft; opened 2024-01-30 by poljar; five commits all pushed
2023-12-25; KEM is "Kyber", linked to the Argyle-Software/kyber
implementation; no parameter set (768 or 1024), no mention of ML-KEM or
of FIPS 203 on the page. So "pre-standard Kyber" is **verified** as to
the implementation's name; whether it is the round-3 or the FIPS 203
variant is **not found**. Open tasks, all unchecked: pick an AEAD ("this
PR does not use an AEAD"), Protobuf encoding of the new message types,
Kyber fallback key support, fuzzing, libolm pickling. No audit, no spec.

## Table: where public-key cryptography sits in Matrix E2EE

"Exposure": R = recorded ciphertext decryptable later (harvest now,
decrypt later); F = forgery or impersonation (needs the break to exist at
attack time). Sources for each row are in the sections below and in
Sources. "MSC?" lists what was found today.

| Place | Classical today | Exposure | What must change | Component | MSC / issue |
| --- | --- | --- | --- | --- | --- |
| Olm session setup: 3DH, X25519 identity key, one-time keys, fallback keys | yes | R: the prekey message and, with a root-key compromise, all later Olm traffic, which carries Megolm keys and backup keys | PQXDH-style: add an ML-KEM encapsulation key as a new one-time and fallback key type; new pre-key message fields; AEAD; new algorithm name | spec, vodozemac, SDK crypto crates, js-sdk via WASM, homeserver (probably pass-through, see Q1) | #2492; PR #120 (draft) |
| Olm double ratchet DH steps (X25519 ratchet keys) | yes | R only if the root key is later compromised; PCS | PQ ratchet (Signal's SPQR style) for post-quantum post-compromise security | spec, vodozemac | #2495 ("less urgent", "something similar to SPQR") |
| Megolm confidentiality (AES-256-CBC, HMAC-SHA-256, hash ratchet) | symmetric | none directly; inherits Olm's exposure through key delivery | nothing, if room keys travel over PQ Olm | none | none needed |
| Megolm per-message Ed25519 signature | yes | F (authenticity within the room) | replace or double-sign with ML-DSA; message size grows | spec, vodozemac, SDKs | listed in #2491; no MSC found |
| Device keys: Ed25519 signing key, Curve25519 identity key | yes | F (impersonate a device); Curve25519 part R via Olm | PQ device keys signed by cross-signing keys | spec, homeserver storage of keys, SDKs | named in #2492 comment; no MSC found |
| Signed one-time keys (`signed_curve25519`) | yes | F, R as Olm | sign PQ one-time keys; larger uploads | spec, server limits, SDKs | within #2492 |
| Cross-signing: master, self-signing, user-signing keys, all Ed25519 | yes | F (the root of the trust chain) | PQ or hybrid cross-signing | spec, SDKs, every client UI | #2491 lists it; #2492 says "it isn't" PQ; no MSC |
| SAS verification (ephemeral X25519, `curve25519-hkdf-sha256`) | yes | F (a quantum or classical break during verification; not R) | new key-agreement option | spec, vodozemac (SAS lives there), SDKs | #2491 lists it; no MSC |
| QR verification (shared secret from QR, Ed25519 keys) | mostly symmetric plus Ed25519 | F | follows cross-signing | spec, SDKs | none |
| Key backup `m.megolm_backup.v1.curve25519-aes-sha2` (ECDH to a Curve25519 backup key) | yes | R, severe: the backup sits on the server for years | new backup algorithm (KEM, or the symmetric backup tulir asked to revive) | spec, SDKs, server (stores opaque JSON) | #2491; MSC4048 (open since 2023, "does not address quantum resistance") |
| Secret storage 4S (`m.secret_storage.v1.aes-hmac-sha2`) | symmetric | none | nothing | none | none |
| Dehydrated devices (Olm account in server storage, key held in 4S; Curve25519 device keys) | yes via Olm keys | R as Olm | follows Olm | spec, SDKs, Synapse | MSC3814 (draft, unmerged) |
| To-device messages (Olm-encrypted) | yes via Olm | R | follows Olm | as Olm | #2492 |
| Room key sharing, forwarding, bundles | yes via Olm | R, F (impersonation fixes after 2022) | follows Olm and device keys | SDKs | none separate |
| QR login channel (X25519, now HPKE) | yes | R of the login secrets, short-lived | HPKE with a PQ KEM | spec, SDKs | MSC4108 (open, "proposed FCP"), MSC4388 |
| Federation request signing, event signatures, policy-server and notary signatures (Ed25519 server keys) | yes | F (forge events or requests) | add ML-DSA-65 beside Ed25519, new room version | homeserver, spec | MSC4597 (open, review) |
| Identity server keys (third-party invites) | yes | F | not specified | spec, identity servers | none |
| TLS between homeservers and to clients | per deployment | R | hybrid key exchange X25519MLKEM768 | server stack | #696 "somewhat out of scope" |

All rows from the #2491 survey are **verified**; the "what must change"
column is mine except where an issue or MSC is named.

## Q1. Can a deployment carry hybrid post-quantum protection inside Matrix, soundly?

### 1.1 What the sources say about stock Matrix

- #2491 (opened 2026-12-04 by richvdh, state Open, Backlog, two
  sub-issues, **verified**) lists every asymmetric use: Olm key
  agreement (#2492); server key backup (ECDH X25519); the QR login
  channel (X25519, MSC4388 and MSC4108); TLS; federation server
  signatures (request auth, event signing, policy server, notary);
  identity server keys; device authentication; user identities and
  cross-signing; Megolm message authentication; SAS (ephemeral X25519);
  root key advancement in Olm (#2495, added 2026-12-07). Symmetric
  algorithms (AES, SHA, ChaCha20, Poly1305) are called sufficiently safe.
- The same thread, 2026-12-04: richvdh writes that "it remains unclear
  exactly what is broken", speculates a classical attack on the
  elliptic-curve discrete log and says "we do not see a need for
  panic" (as summarised by the fetch tool and quoted in J, relayed).
  A commenter wants crypto agility "without room upgrades". No
  decision, no date, no funding statement is in the thread.
- matrix.org has no standalone 2025 or 2026 blog post on post-quantum
  work (a search returned none; **not found**). The December 2025
  holiday special lists "progressing Post Quantum encryption (with or
  without MLS)" and "progressing MLS as an alternative to Olm/Megolm" as
  unfinished work, no timeline, and says protocol-core work is "painfully
  underfunded" (**verified**, fetch summary,
  https://matrix.org/blog/2025/12/24/matrix-holiday-special/).
- A Brazilian government team (msg gov, Federal University of Ceara)
  built "a post-quantum cryptography extension for the vodozemac library"
  extending key agreement and the Double Ratchet, naming ML-KEM and "Brazil's
  state-mandated cryptography", "while preserving compatibility"; talk
  2026-10-22 (**verified**, abstract only). Their SBRC 2026 paper
  (DOI 10.5753/sbrc.2026.19881) reports hybrid CRYSTALS-Kyber costs of
  +548% bandwidth at setup and +252% for key rotations, CPU 16 to 100 ms
  (**verified**, abstract only). Whether upstreamed, which variant, and
  interop with stock clients: **not found**. This is the only
  working hybrid Olm work found, and it is a fork.
- Cloudflare's January 2026 proof-of-concept homeserver says the
  transport is X25519MLKEM768 and that the application layer "uses
  classical Curve25519 cryptography" (**verified**, fetch summary,
  https://blog.cloudflare.com/serverless-matrix-homeserver-workers/).
  Transport-only post-quantum is what exists in production.

### 1.2 Olm session establishment

Facts (**verified**, Olm spec, raw `docs/olm.md`, 2026-12-09, fetch
summary): X3DH-style triple DH over Curve25519 identity keys and
one-time keys; HKDF-SHA-256 with info "OLM_ROOT"; root advance
`HKDF(R, ECDH(T_prev, T_new), "OLM_RATCHET")`; chain advance by
HMAC-SHA-256; AES-256-CBC with HMAC-SHA-256 truncated to 8 bytes per
message; pre-key messages (version 0x03; fields one-time key, base key,
identity key, embedded message) sent until the peer replies. Matrix
spec (E2EE module raw source): algorithm `m.olm.v1.curve25519-aes-sha2`;
one-time keys use algorithm `signed_curve25519`; "servers must ensure
each one-time key is claimed only once"; fallback keys (v1.2) are not
consumed and returned when one-time keys run out; clients keep at most
two fallback private keys.

Does the server need changes? Evidence: Synapse `e2e_keys.py` (develop,
read raw today, **verified** by fetch summary) does not check algorithm
names against an allowlist. Upload splits `algorithm:key_id` and stores
it; claim iterates over whatever `algorithm: count` the client asks for;
a cap of 500 one-time keys per algorithm per device and 5 per claim
request apply to any name. **Inference:** a new KEM key type with a new
algorithm string would be stored and claimed by Synapse unchanged;
size limits (event and request size, the 500 count at about 1.2 KB per
ML-KEM-768 encapsulation key, which is a figure from FIPS 203 from
training data, unverified) may matter. Other homeservers: **not found**.
The client-visible `/sync` field `device_one_time_keys_count` is per
algorithm, so counts work per new type (spec text relayed by the fetch
summary; exact schema not re-read).

Pre-key message format: a new version byte or new fields are needed to
carry the KEM ciphertext; PR #120 has "Protobuf encoding of new message
types" as an unchecked task, so the format is not designed. A new
algorithm name (successor to `m.olm.v1...`) is needed so a device
advertises PQ capability; PR #120 has no such name. Also needed, per
#2492's own comment: PQ device keys "signed with the cross-signing
keys", and the question of whether existing devices may add keys
(#2442 linked).

Is a PQ initial handshake enough? What Signal's PQXDH gave before SPQR
(**verified** in appendix M from the PQXDH spec and the SPQR post, read
2026-12-09): protection of the session key against harvest now, decrypt
later by a passive quantum adversary; authentication stayed
discrete-log, so an active quantum adversary could impersonate; the
Double Ratchet's ongoing DH ratchet stayed classical, so there was no
post-quantum post-compromise security until SPQR (2 October 2025).
Matrix's own plan matches: #2492 (handshake) is the urgent half and
#2495 (ratchet) "much less urgent". So a handshake-only change is
enough for harvest-now-decrypt-later of Olm traffic and is not post-
quantum post-compromise secure. Note the weaker point in Matrix: the
Megolm room keys are the valuable plaintext inside Olm, and they are
delivered long-lived, so an Olm session whose key was recorded and later
broken reveals years of room keys. With a PQ handshake that is closed.

An analysis note (**verified**, abstract of arXiv 2408.12743v2, 2024-12):
Olm/Megolm is comparable to Signal with Sender Keys "if Olm pre-keys are
signed", and has "provably worse post-compromise security" if not. A PQ
variant should sign the PQ pre-key; Matrix signs one-time keys
(`signed_curve25519`), fallback keys likewise.

### 1.3 Megolm

Facts (**verified**, Megolm spec raw `docs/megolm.md`, fetch summary):
per session a counter, an Ed25519 keypair and a four-part 256-bit hash
ratchet (HMAC-SHA-256 with one-byte tags; parts re-seeded every 2^8,
2^16, 2^24 steps; advance by any amount in at most 1020 hashes);
AES-256-CBC with PKCS#7; keys from HKDF-SHA-256 info "MEGOLM_KEYS";
HMAC-SHA-256 truncated to 8 bytes; a 64-byte Ed25519 signature over the
message. Session data is "signed and sent over a secure peer-to-peer
channel such as Olm". The spec states partial forward secrecy only (a
holder of a ratchet value can decrypt every later message), "By itself,
Megolm does not possess" backward secrecy, nothing recovers security
after a compromise except a new session, replay is possible, an
unknown-key-share attack is possible, transcript consistency is an open
problem, and the recommended session lifetime is a TODO.

Rotation defaults (**verified**, schema `m.room.encryption.yaml`, raw):
`rotation_period_ms` recommended 604800000 (a week),
`rotation_period_msgs` recommended 100; the spec text also requires
rotation when a member or device that may hold the keys leaves, and
(v1.19) when history visibility changes the `shared_history` flag. The
schema's only allowed `algorithm` value is `m.megolm.v1.aes-sha2`.

So: confidentiality of Megolm ciphertext is symmetric, hence
post-quantum safe against Shor, provided the room keys arrive over a
post-quantum channel (PQ Olm) and the key backup and forwarding paths
are also PQ. Grover halves 256-bit symmetric strength, still ample
(**inference**, standard). The per-message Ed25519 signature protects
authenticity within the group only; a forger needs the break at attack
time, not recorded-ciphertext time. Under the unconfirmed classical
weakening of 256-bit curves (appendix A) the signature key is a session
key delivered over Olm, so an attacker who breaks Ed25519 could forge
messages as any session holder but could not read them (**inference**).

### 1.4 Everything else, row by row

- **Device keys and cross-signing.** Ed25519 (spec, verified). Master,
  user-signing and self-signing keys, uploaded at `/keys/device_signing/
  upload`; secret names `m.cross_signing.master` and siblings. Exposure
  is forgery, and it is the trust root: whoever breaks the master key
  can add devices and be believed. #2492 states "whether cross-signing
  itself is PQ safe (it isn't ...)". No MSC found for PQ cross-signing.
  The 2022 attacks (below) show verification UX is where Matrix has been
  broken in practice, so a PQ key swap would also change that UX.
- **SAS.** `m.sas.v1`, key agreement `curve25519-hkdf-sha256`, MAC
  `hkdf-hmac-sha256.v2`, decimal and emoji short strings (spec, verified).
  The string is derived from an ephemeral ECDH; a quantum or classical
  break at verification time lets a man in the middle pass. Exposure F;
  needs a KEM-based or hybrid method. No MSC.
- **Key backup.** `m.megolm_backup.v1.curve25519-aes-sha2`: ECDH, HKDF
  (80 bytes), AES-CBC-256, truncated HMAC (spec, verified). The server
  holds backups of room keys for years: the largest harvest target in
  Matrix, because a backup break discloses past room keys without any
  Olm break. MSC4048 "Authenticated key backup" (open, last activity
  2025-03-07, **verified**) keeps the Curve25519 design and adds a MAC.
  The #2491 thread (tulir, 2026-12-04) asks to revive a symmetric
  backup; no proposal found. Note the 2022 attack list included an
  IND-CCA break because the AES-CTR IV is not covered by the MAC in
  secret storage, backup and attachments, fix deferred
  (**verified**, Nebuchadnezzar site).
- **Secret storage.** Symmetric (`m.secret_storage.v1.aes-hmac-sha2`);
  the key is a recovery key; no public-key step; unaffected.
- **Dehydrated devices.** MSC3814 draft, unmerged, last activity
  2026-11-24; Synapse implements it behind unstable names. The device's
  Olm keys are classical; follows Olm.
- **Room key sharing and forwarding.** `m.room_key_request`,
  `m.forwarded_room_key`, `m.room_key_bundle`; carried over Olm
  (spec, verified); follows Olm and device keys.
- **QR login.** MSC4108 (open, "proposed FCP" labels, a commit
  2026-12-01) moved from ECIES to HPKE; the page does not name X25519.
  Short-lived secrets; R-exposure is brief.
- **Federation and events.** MSC4597 "Post-Quantum Hybrid Server Signing
  Keys" (by kegsay, open since 2026-12-04, last activity 2026-12-08,
  "tracking for review", labels needs-implementation, requires-room-
  version, **verified**): pure ML-DSA-65 in addition to Ed25519, a
  separate key and signature each, verification requires all
  signatures; `X-Matrix` header gains `mldsa_key`; existing rooms stay
  Ed25519 until a new room version. Review objections: a ML-DSA-65
  signature is about 3.3 KB (tulir says about 7.8 KB; unreconciled, so
  **not verified**) against the 64 KiB event limit; some want ML-DSA-87
  (CNSA 2.0); one reviewer says Ed25519 should be avoided in any hybrid;
  gamesguru requested changes. Not decided. TLS between servers is
  deployment (#696).
- **Event hash and DAG.** The room DAG uses SHA-256 content hashes and
  signed PDUs; hashes are symmetric. No separate issue found.

### 1.5 Size of the work

A PQ Olm is not a fork of vodozemac alone. Pieces (**inference** from the
components named by sources):

1. vodozemac: PQ account keys, pre-key message, session state, AEAD,
   pickling; later a PQ ratchet. PR #120 is a starting point, draft.
2. A written spec (Olm spec in the olm repo, and the Matrix spec's E2EE
   module) so other implementations can interoperate.
3. matrix-sdk-crypto (Rust state machine that sits on vodozemac and
   "standalone, no network I/O"): key upload and claim, trust of PQ
   device keys, to-device encryption, the negotiation and fallback.
4. Bindings: matrix-sdk-crypto-wasm (Apache-2.0; README says binding of
   matrix-sdk-crypto, HPKE bindings for MSC4388; used by matrix-js-sdk
   for E2EE per J and the js-sdk README), uniffi bindings
   (`matrix-sdk-crypto-ffi`, Kotlin README; Swift via
   matrix-rust-components-swift per J).
5. Clients: any UI that shows verification, device lists or key backup;
   cross-signing and SAS changes surface here.
6. Homeserver: probably nothing for one-time keys (Synapse
   pass-through) but a new room version for signatures (MSC4597).
7. Key backup, cross-signing, SAS: each its own design and, in Matrix, its
   own MSC; none exist.

Go without cgo: the mautrix-go repository has `crypto/goolm`, a
README titled "go-olm", "a fork of DerLukas's goolm, a pure Go
implementation of libolm", MIT per the README (**verified**, fetch
summary, https://github.com/mautrix/go/tree/main/crypto/goolm). It
implements libolm, not vodozemac, and the page gives no audit, status
or version. Any audit: **not found**. A Go participant that needs
PQ Olm would have to write that too.

### 1.6 Audits and cost

- Least Authority audited vodozemac, report dated 30 March 2022, blog
  2022-05-16: 10 valid concerns, 8 addressed during the audit, 2
  deferred; the matrix-sdk-crypto library was not in scope; gematik
  "shared the cost of funding the audit"; **cost not stated**
  (**verified**: blog, search result for the report PDF). The vodozemac
  README today says the crate "has received one security audit" by Least
  Authority, "no significant findings" (**verified**). No later
  vodozemac audit found. The README link to the vodozemac article
  points to an unrelated host; flagged by the fetch tool, not
  investigated.
- A 2022 post said a matrix-sdk-crypto audit was planned; a completed
  one: **not found**. Recent advisories in that crate: RUSTSEC-2025-0041
  (sender validation, fixed 0.11.1), CVE-2026-45056 (sender-binding gaps
  in to-device and room-key attribution, fixed 0.16.1) (**relayed**,
  search results; advisories not opened).
- PR #120 itself says a PQ change "would ideally incorporate an
  independent audit" and is "waiting on funding" (verified above).
- Published audit prices for ratchet libraries (Least Authority, NCC
  Group, Trail of Bits, Cure53, Cryspen): **not found**. Sovereign Tech
  Fund funding of Matrix crypto: **not found** (one search).

## Q2. What is lost by a private hybrid variant

Facts first.

- The spec schema allows exactly one room algorithm,
  `m.megolm.v1.aes-sha2` (**verified**). A room whose `m.room.encryption`
  names another algorithm is outside the spec.
- What a stock client does with an unknown algorithm or an Olm message
  it cannot parse: **not found** in the spec text read; the sibling
  (J) says "Element X, Element Web and others show a custom event type
  as unknown or hidden" and says it did not run a client. **Inference:**
  events show as undecryptable, or the client refuses to treat the room
  as encrypted.
- Federation relays ciphertext: Synapse accepts any `algorithm:key_id`
  (above), and **inference** says the server does not inspect event
  content for `m.room.encrypted`; so the event level of federation keeps
  working for a custom algorithm. I did not read a homeserver path that
  validates `m.room.encryption` content; **not found**.

What follows (**inference**):

- A private hybrid algorithm makes stock Element and other stock
  clients unable to read those rooms. Membership, redaction and other
  state events stay readable, so people can be in a room where they can
  read nothing.
- We would keep paying Matrix's costs (J, relayed: Synapse had 13
  security advisories in 2026 up to 2026-07-28; the Foundation budget is
  small; state resolution; running a homeserver) and get none of the
  stock-client benefit for encrypted rooms: an island for encrypted
  rooms inside a federation we do not use.
- A fork of vodozemac plus the SDK crypto crate plus both bindings is
  ours to merge forward. matrix-sdk-crypto changed security-relevant
  behaviour in 2025 and 2026 (the two advisories above), so the merge
  load is not trivial. The sibling's own check: no pluggable crypto layer
  in `matrix-sdk-crypto` was found (J, relayed, "not found").
- If upstream ships PQ Olm later, sessions would need migration: new
  algorithm name, new keys, re-verification of any PQ device keys, a new
  room version if signatures change (MSC4597). Our private format and the
  upstream one would differ unless we track upstream's spec; the
  upstream spec does not exist yet (PR #120 is draft, #2492 needs
  "specification"). So a private variant now commits us to being
  incompatible with a future upstream until we port.
- The PQ work by the Brazilian team was done the same way (a vodozemac
  extension "preserving compatibility"); how, and whether it is
  upstreamed: **not found**.

## Q3. Compared with MLS with a hybrid ciphersuite on our own hub

Status re-checked today.

- draft-ietf-mls-pq-ciphersuites: revision 08, 2026-11-18 (Mahy,
  Barnes); WG "Submitted to IESG for Publication"; IESG state "IESG
  Evaluation", has a DISCUSS, on the 2026-12-17 telechat agenda; IANA
  state "IANA - Not OK" (review), expert review "Reviews assigned"
  (**verified**, https://datatracker.ietf.org/doc/draft-ietf-mls-pq-
  ciphersuites/). Suites listed: 0x0010 `MLS_128_MLKEM768X25519_
  AES128GCM_SHA256_Ed25519` through 0x0017, and 0x0020
  `MLS_128_MLKEM768X25519_CHACHA20POLY1305_SHA384_MLDSA44`, 0x0021 and
  0x0022 with ML-DSA-65 and 87. The draft is not an RFC and codepoints
  are not yet final; that the fetch summary flags a naming oddity for
  0x0021 (ML-KEM-768 at "192") is unreconciled.
- OpenMLS (github.com/openmls/openmls, MIT): README lists three classical
  suites, no PQ suite, no audit statement, maintained by Phoenix R&D and
  CE Labs; the Releases panel was empty in the fetch; appendix M has
  0.10.0-rc.2 (2026-12-08) from the crates registry (relayed from M).
  An X-Wing suite 0x004D from an expired draft is mentioned in M.
- mls-rs (AWS): "validated for conformance to RFC 9420 but has not yet
  received a full security audit by a 3rd party"; Apache-2.0 or MIT; no
  PQ suite on the page (**verified**).
- Audit of any MLS implementation with a PQ suite: **not found**.

Comparison (rows of the question; Matrix facts above, MLS facts from
appendix M and RFC 9420 as read there, MLS rows are relayed from M
unless noted):

| Property | Matrix Olm/Megolm | MLS with hybrid suite on our hub |
| --- | --- | --- |
| Forward secrecy | Olm yes; Megolm partial: a held ratchet value reads all later messages (verified, spec) | per epoch; ratchet tree |
| Post-compromise security | Olm via DH ratchet; Megolm none until the sender rotates; spec default rotation about 100 messages or a week (verified); formal result: comparable to Signal with Sender Keys if pre-keys signed, worse if not (verified, arXiv abstract) | on every commit by a member; tree updates, as M states |
| Group size and cost | O(1) per message; key distribution is pairwise Olm to every device, so O(devices) per rotation; the Brazilian paper measures cost growing quadratically with rotation (verified abstract); BWI says Olm/Megolm "struggled with very large rooms at government scale" (relayed from J) | O(log n) per commit; larger handshake messages with PQ suites (sizes in M) |
| Authentication | Ed25519 per device; cross-signing; per-message Ed25519 signature | credentials in the group; Ed25519 in suites 0x0010 to 0x0017 (classical), ML-DSA only in 0x0020 to 0x0022 |
| Deniability | Olm has none stated; the spec page does not discuss it (verified); Megolm messages are signed by the session key | MLS messages signed in the group; not deniable by default (training, unverified) |
| Maturity | years in production, government use, published attacks and fixes (below) | RFC 9420; deployed in Discord, RCS, Webex, Wire (M, relayed); PQ suites unregistered, draft at IESG evaluation |
| Audits | vodozemac: one audit 2022; SDK crypto: none found | OpenMLS and mls-rs: none; Wire core-crypto audit: **not checked** here |
| Multi-device | device-based, cross-signing; mature | each device a leaf; fine in MLS; our hub handles ordering |
| History for late joiners | Megolm room keys shareable, backup; room-key bundles in v1.19 | no history by default; export by application |
| Server needs | stores keys, relays to-device, runs the room DAG | one ordering hub per group (the design in M); DS for key packages |
| Future quantum computer | Olm handshake and backup break; Megolm symmetric parts hold; all signatures break | hybrid KEM holds; signatures break unless ML-DSA suites are used |
| Classical weakening of 256-bit curves (appendix A, unconfirmed) | X25519 handshake and Ed25519 trust chain exposed now; Matrix's own tracker says "do not panic" | X25519 half exposed, ML-KEM half holds; Ed25519 credentials exposed unless ML-DSA suite is chosen |

Under both threats the shape is the same: encryption is saved by a hybrid
KEM and symmetric ciphers, authenticity needs a post-quantum signature in
both. Matrix has the extra long-lived exposure of key backup and
cross-signing; MLS keeps keys in the group, with no server-held backup.

Published attacks on Matrix (**verified**, Nebuchadnezzar site, the
authors' summary): Albrecht, Celi, Dowling, Jones, disclosed
2022-09-28; six attacks including a homeserver adding devices (not fixed
at disclosure, mitigated), SAS key and device identifier confusion,
unverified forwarded key shares, a protocol confusion in matrix-js-sdk,
and an IND-CCA break from an unauthenticated IV (fix deferred). The
paper calls the design "organic" growth, says Megolm was not formally
analysed, and notes the spec lets receivers keep old ratchet copies.
Later: Albrecht, Dowling, Jones, "Device-Oriented Group Messaging"
(ePrint 2023/1300, IEEE S&P 2024): the first computational analysis;
confidentiality and authentication hold "only if" group membership is
authenticated, and shared state conflicts with forward and post-
compromise security (**verified**, abstract). Ginesin and Nita-Rotaru,
"The Matrix Reloaded" (arXiv 2408.12743, v2 2024-12-07, ProVerif;
preprint, no venue on the page). 2025 or 2026 analyses of vodozemac:
**not found**; no analysis of any PQ variant found.

## Q4. A middle path

### 4.1 MLS as Matrix's encryption layer

- arewemlsyet.com: "Not Yet", last updated 2025-06-20; done: trial
  implementations, a matrix-dmls library, external commits, historical
  decryption; in progress: Element Web proof of concept that does not
  persist state; not started: integrating decentralised MLS into the Rust
  crypto crate, other bindings, full client support (**verified**).
- MSC2883 "[WIP] Matrix-flavoured MLS" (uhoreg): open since 2020-11-27,
  draft, label `needs-implementation`, so it cannot enter FCP; last
  comment 2026-06-02 (**verified**). Welcome messages as to-device
  events, credentials as user and device ID.
- MSC4256 "RFC 9420 MLS mode Matrix" (dklimpel): open since 2025-01-24;
  server and client by BWI on a German public-sector GitLab; encrypted
  events with only `algorithm` and `ciphertext`; reviewers raised
  commit conflicts during netsplits, offline "powers" servers and no
  redactions; comments in 2025 and until 2026-11-24; status unresolved
  (**verified**, fetch summary; dates in the page were out of order).
- Decentralised MLS: two IETF individual drafts both called DMLS (a
  FOSDEM 2026 talk by an Element crypto engineer, relayed via J).
  Element's CEO's talk 2026-10-21 says its Project Tachyon "uses
  Decentralised MLS for device membership" (relayed via J).
- Statement on timeline: none found on matrix.org; the holiday special
  puts MLS on the unfinished list without a date (**verified**). Whether
  Matrix's MLS carries PQ: the holiday special says "with or without MLS"
  for PQ; an MLS PQ suite for Matrix is **not found**.

So MLS as the Matrix layer is research, a government fork and an open
MSC, not a product; and even if shipped, PQ would depend on the
unregistered MLS PQ suites above plus an engine that supports them.

### 4.2 Wrapping: our hybrid layer inside ordinary Megolm events

Sound? Yes as a design, with limits (**inference**):

- Confidentiality: an inner hybrid layer (for example MLS with a hybrid
  suite, or HPKE per recipient with X-Wing, M option 3) keeps message
  content safe against a quantum or classically weakened outer layer,
  because the inner key never travels over Olm. The outer Megolm layer
  then adds stock-client interoperability for membership and metadata
  only, and content is unreadable to stock clients anyway.
- It does not protect authenticity: Megolm's Ed25519 and the room
  state signatures remain the outer check; the inner layer needs its own
  credentials. It does not protect metadata (room, sender, timing).
- The inner key distribution is the real protocol and has to be built
  and audited. What Matrix still contributes: federation, room DAG,
  push, moderation, and its costs. J's reading (relayed) is that this
  throws away the main thing Matrix offers: content readable in stock
  clients. SDK facts supporting feasibility (relayed from J, docs.rs
  pages, not re-read): `Room::send_raw` takes any event type and JSON,
  `encrypt_room_event_raw` takes any type string.
- Ordering: MLS needs one commit order per group; Matrix gives a DAG;
  Matrix's own work answers this by changing MLS (epoch graph), per
  the decentralised MLS design notes (J, relayed). A hub or designated
  committer in the room removes the problem.

## Summary of findings (facts, not a ruling)

1. Stock Matrix E2EE is classical in every asymmetric component.
   Matrix's own tracker (#2491, opened 2026-12-04) says so and lists
   them; no PQ Olm is released, specified or scheduled.
2. The post-quantum Olm change is spec issue #2492 plus vodozemac PR
   #120, not an MSC. PR #120 is a draft from 2023-12-25 commits, uses
   "Kyber" from Argyle-Software/kyber (variant unstated), was declared
   on hold on 2026-06-04 pending funding and an audit, and is now
   referenced as "work has started". The only PQ MSC is MSC4597
   (server signatures, ML-DSA-65 plus Ed25519, new room version).
3. Megolm's content layer is symmetric and so post-quantum if room keys
   arrive over PQ Olm; its Ed25519 signature, cross-signing, device keys,
   SAS and server signatures need new designs, mostly with no MSC.
   Key backup is the largest recorded-ciphertext exposure beyond Olm
   and has no PQ design; MSC4048 does not address it.
4. Megolm rotation defaults are recommendations (100 messages, one
   week), partial forward secrecy, no post-compromise security within a
   session (spec). Formal analyses (2023 to 2024) say comparable to
   Signal with Sender Keys when pre-keys are signed.
5. Synapse's key upload and claim paths do not check algorithm names
   (read in source), so a new KEM key type likely needs no server
   change. The client-side work spans vodozemac, matrix-sdk-crypto,
   the WASM and uniffi bindings, and clients.
6. Cost of a private hybrid fork: stock clients cannot read those rooms;
   the fork must track upstream; future upstream PQ would force
   migration. One working hybrid fork exists (a Brazilian government
   project), not upstreamed as far as found.
7. Audit: one vodozemac audit (Least Authority, 2022, gematik co-funded,
   price unstated); matrix-sdk-crypto audit not found; OpenMLS and mls-rs
   unaudited; MLS PQ suites are at the IESG evaluation stage and not yet
   an RFC.
8. MLS in Matrix is MSC2883 (draft since 2020), MSC4256 (BWI fork),
   arewemlsyet ("Not Yet"); no announced timeline. An inner hybrid layer
   inside Megolm events is feasible and moves the real protocol into
   our own code.

## The lead's ruling

Asked by the chat program through the interface, 2026-12-09: is hybrid
key agreement carried inside Matrix by us acceptable as "encrypted hybrid
post-quantum encryption"? The ruling is the lead's judgment on the facts
above; it is not a source's.

**Acceptable only as an interim, with a named exit.**

Why it is acceptable at all. The exposure that cannot be repaired later is
recorded ciphertext. In Matrix the message layer (Megolm) is symmetric, so
a hybrid handshake in Olm, which is what delivers the room keys, closes
that exposure. That is the same claim Signal made between PQXDH and its
post-quantum ratchet, and the same claim our own MLS pick in appendix M
makes: hybrid key agreement, classical authentication. On maturity the two
paths are level: the Matrix change is an unmerged draft on a pre-standard
KEM with no specification, and the MLS hybrid suites are an unregistered
draft with no audited engine that lists them.

Why it is only an interim. Three things MLS has, or has a drafted path to,
and Matrix does not:

1. **Recovery after a compromise.** MLS re-keys the group on every
   commit. Megolm keeps a room key until the sender rotates it, and the
   Olm ratchet after the hybrid handshake stays classical (the upstream
   issue for it is marked less urgent).
2. **A path for signatures.** Under the unconfirmed reading that 256-bit
   curves are weak now, Matrix's whole trust chain (device keys,
   cross-signing, the per-message signature, verification) is Ed25519 and
   X25519 with no proposal to change it; the MLS draft has ML-DSA suites.
3. **A design that is ours to diverge from.** Upstream said on 2026-12-04
   that work has started. A private variant written now will differ from
   what upstream specifies, and every session moves again when it does.

The conditions, all of them:

- ML-KEM-768 as standardised (FIPS 203) with X25519, in the shape of
  Signal's published PQXDH, the post-quantum pre-keys signed. Not the
  draft's Kyber crate.
- No classical fallback in our rooms. A device that cannot do the hybrid
  handshake does not get the room key. This makes our encrypted rooms
  unreadable to stock clients: for encrypted content we are an island
  that still pays Matrix's costs. If reaching stock Matrix users in
  encrypted rooms is the reason to adopt Matrix, this path removes the
  reason, and the owner should know that before choosing it.
- The server-side key backup that encrypts to a Curve25519 key is off, or
  replaced by a symmetric one: otherwise every room key sits on the home
  under a classical public key and the handshake bought nothing.
- An independent audit of the changed library and its glue before any
  product text says "post-quantum". Until then the text says what is true:
  key agreement is hybrid and unaudited; authentication is classical.
- Every stored session and room records which algorithm made it.

The exit, named: move to upstream Matrix's own post-quantum Olm once it
is specified and audited, carrying no private change; or to MLS inside
Matrix if that lands first. If by 2027-06-30 upstream has neither a
specification nor a funded audit, and ours has no audit either, the
question reopens and the default becomes MLS on our own hub.

What would change the ruling.

- To acceptable without the word interim: upstream merges a hybrid
  ML-KEM handshake with a specification and an audit, and has an accepted
  proposal for post-quantum device and cross-signing keys.
- To not acceptable: a primary source confirms the classical weakening of
  Curve25519 (claim 20261209T0120Z-a-primary-source-names-elliptic-curves),
  since Matrix then has no drafted answer for its signatures and MLS does;
  or no auditor will take the changed library at a price the owner
  accepts; or the measured setup cost (one team reports about six and a
  half times the bandwidth at session setup) breaks the phone app.

The pick in appendix M (MLS with a hybrid suite on one engine) stands as
the stronger cryptography and as the exit. It is no longer the only
acceptable first version.

## Not found / unverified

- Any MSC for post-quantum Olm or PQXDH-style key agreement in Matrix
  (searched the spec and proposals repos via the issue pages and
  vodozemac PR; only issues #2491, #2492, #2495 and PR #120).
- Which Kyber variant PR #120 uses; its security parameters; any spec text.
- The msg gov extension's source, variant, upstream status, and its
  interop behaviour; the full SBRC paper (only the abstract was read).
- The exact spec text for behaviour on an unknown `m.room.encryption`
  algorithm or unknown Olm algorithm; what Element does; whether other
  homeservers pass unknown algorithms (only Synapse source read).
- Homeserver limits on key upload and event size against ML-KEM sizes.
- ML-DSA-65 signature size as quoted in the MSC4597 review (3.3 KB from
  standards versus 7.8 KB in a comment); not reconciled.
- Audit prices for ratchet libraries; Sovereign Tech Fund funding of
  Matrix crypto; any completed matrix-sdk-crypto audit; any audit of
  goolm; any 2025 or 2026 formal analysis of vodozemac.
- vodozemac release list (the releases API returned 403; 0.12.0 appears
  in the README and in J, 2026-12-02, relayed); WASM and Swift package
  details (read from the sibling).
- MLS audits for Wire core-crypto, Discord, and others; deniability of
  MLS (training, not re-read today).
- The Matrix.org spec's E2EE page in rendered form was too large for the
  fetch tool; the module's raw source file was read instead, and its
  text was cut off before the dehydrated-devices and unknown-algorithm
  sections.
- The primary pages were read through a summarising fetch; every
  quote above is from that summary and should be re-read raw.

## Sources

All read 2026-12-09.

- https://github.com/matrix-org/matrix-spec/issues/2491
- https://github.com/matrix-org/matrix-spec/issues/2492
- https://github.com/matrix-org/vodozemac/pull/120
- https://github.com/matrix-org/vodozemac
- https://github.com/matrix-org/matrix-spec-proposals/pull/4597
- https://github.com/matrix-org/matrix-spec-proposals/pull/2883
- https://github.com/matrix-org/matrix-spec-proposals/issues/4256
- https://github.com/matrix-org/matrix-spec-proposals/pull/4048
- https://github.com/matrix-org/matrix-spec-proposals/pull/3814
- https://github.com/matrix-org/matrix-spec-proposals/pull/4108
- https://raw.githubusercontent.com/matrix-org/matrix-spec/main/content/client-server-api/modules/end_to_end_encryption.md
- https://raw.githubusercontent.com/matrix-org/matrix-spec/main/data/event-schemas/schema/m.room.encryption.yaml
- https://gitlab.matrix.org/matrix-org/olm/-/raw/master/docs/olm.md
- https://gitlab.matrix.org/matrix-org/olm/-/raw/master/docs/megolm.md
- https://raw.githubusercontent.com/element-hq/synapse/develop/synapse/handlers/e2e_keys.py
- https://matrix.org/blog/2025/12/24/matrix-holiday-special/
- https://matrix.org/blog/2022/05/16/independent-public-audit-of-vodozemac-a-native-rust-reference-implementation-of-matrix-end-to-end-encryption/
- https://leastauthority.com/static/publications/LeastAuthority-Matrix_vodozemac_Final_Audit_Report.pdf (seen in a search result only)
- https://nebuchadnezzar-megolm.github.io/
- https://eprint.iacr.org/2023/1300
- https://arxiv.org/abs/2408.12743
- https://cfp.2026.matrix.org/matrix-conference-2026/talk/TZ8ZYX/
- https://sol.sbc.org.br/index.php/sbrc/article/download/42377/42144/
- https://blog.cloudflare.com/serverless-matrix-homeserver-workers/
- https://github.com/mautrix/go/tree/main/crypto/goolm
- https://github.com/matrix-org/matrix-rust-sdk-crypto-wasm
- https://github.com/matrix-org/matrix-rust-sdk/tree/main/bindings/matrix-sdk-crypto-ffi
- https://arewemlsyet.com/
- https://datatracker.ietf.org/doc/draft-ietf-mls-pq-ciphersuites/
- https://github.com/openmls/openmls
- https://github.com/awslabs/mls-rs
- Search results for advisories: https://rustsec.org/packages/matrix-sdk-crypto.html
- Sibling pages (relayed): appendix-j-adopt-matrix.md and appendix-i-build-or-adopt.md on origin/lane/chat-protocol-research; our appendix-m-messaging.md and appendix-a-news.md.
