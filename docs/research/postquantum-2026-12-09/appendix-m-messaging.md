# Appendix M: hybrid post-quantum end-to-end messaging

Read 2026-12-09.

> Lead's note, 2026-12-09 (later): the chat program asked whether Matrix with a hybrid handshake carried by us meets the requirement. The answer is in [appendix N](appendix-n-matrix-hybrid.md): acceptable only as an interim with a named exit. The pick in section 8 stands as the stronger cryptography and as that exit.

> Lead's note, 2026-12-09: one row gives `crypto/mldsa` as available from Go 1.26; it is from Go 1.27 (appendix D, read from the release notes). Our pin is 1.26.

Scope: research for the chat protocol program. Group chat in the chat app
"Mike" (to be renamed), headed for the Apple App Store, with Choir computers
(Go, no cgo) as participants. Nothing here is built. Marks: **verified**
(read in the primary source today), **relayed** (a secondary source says so,
named), **not found**, **training** (from training data, unverified).

Method note: pages were read through a fetch tool that summarises the page
with a small model. Where a number matters (codepoints, versions, dates) it
is quoted from that summary of the primary page; two internal
inconsistencies in the summaries are flagged below. Re-read the primary page
before anything is built on a number.

## 0. What the Mike repository is (read-only, 2026-12-09)

- Web: Next.js 16 and React 19 in `frontend/` (`frontend/package.json`).
- Backend: Node and Express 5 in TypeScript, Postgres
  (`backend/package.json`; README says turns are stored in Postgres).
- Mobile: a Capacitor 8 shell (`mobile/package.json`, `@capacitor/ios`,
  `@capacitor/android`) with two local plugins `mobile/plugins/files` and
  `mobile/plugins/speech`, and a Swift Mac Catalyst text-to-speech package.
  The shell does not bundle the app: `mobile/capacitor.config.ts:21-24`
  sets `server.url` to the deployed server, and only that host renders.
- Desktop: Electron 44 (`desktop/package.json`).
- Word add-in: `word-addin/`.
- Licence: AGPL-3.0-only in every package.json, `LICENSE` is the AGPL text.
- The README says distribution of the mobile shell is enterprise-only, no
  public App Store track "and none is planned" (`mobile/README.md` lines
  3-5). The owner's new direction contradicts that; the README is stale
  against the direction.
- Shared threads exist today, with several people in one thread and a claim
  in the database so only one answer generates (README). The server reads
  all of it in the clear today.

Consequences for end-to-end encryption that follow from the stack:

1. A Capacitor shell that loads `server.url` runs code the server sends at
   every launch. End-to-end encryption whose JavaScript is served by the
   party you do not trust is weak: the operator can ship a build that leaks
   keys. Either the crypto and UI ship inside the signed app bundle (a
   static export, which the repo says is not possible today because the
   frontend uses server features, `mobile/capacitor.config.ts:9`), or the
   crypto lives in native code or in a signed WASM module bundled in the app
   and the web page is only a view. This is the largest design fact for the
   product and it is independent of which protocol is chosen. Mark: repo
   facts verified; the security inference is mine.
2. The backend is TypeScript. A TypeScript or WASM MLS library can run in
   the browser, the Capacitor webview, Electron and the Node backend with
   one code path.
3. AGPL-3.0 on Mike makes libsignal's AGPL-3.0 licence compatible in
   principle (see 1.5). It does not make the Choir repo compatible; Choir
   would be a separate work that links a participant.

## 1. Signal

### 1.1 PQXDH (verified)

Source: https://signal.org/docs/specifications/pqxdh/ read 2026-12-09.

- Revision 3, dated 2023-05-24, last updated 2024-01-23.
- Hybrid: the session key is `KDF(DH1 || DH2 || DH3 [|| DH4] || SS)`, X25519
  (or X448) Diffie-Hellman values plus one KEM secret. The spec requires an
  IND-CCA post-quantum KEM and gives CRYSTALS-Kyber-1024 as the example,
  referring to the draft FIPS 203. It does not use the name ML-KEM.
- Security claim: breaking the handshake needs both GapDH and Module-LWE.
- What it does not protect: mutual authentication still rests on discrete
  log. The spec says authentication "is not quantum-secure": an active
  quantum adversary could impersonate a party. Post-quantum deniable
  authentication is called an open problem. Deniability is claimed only in
  the classical setting. Harvest-now-decrypt-later is covered for
  passive quantum adversaries.

### 1.2 SPQR, the Triple Ratchet, ML-KEM Braid (verified)

Source: https://signal.org/blog/spqr/ (2 October 2025), read 2026-12-09.

- The Sparse Post-Quantum Ratchet runs next to the Double Ratchet; the two
  key streams are mixed by a KDF. Together they are the "Triple Ratchet".
  An attacker must break both the elliptic-curve exchange and ML-KEM.
- ML-KEM Braid is the incremental ML-KEM-768 exchange SPQR uses: encapsulation
  key and ciphertext are split into erasure-coded chunks sent along with
  ordinary messages.
- Rollout: slow, not complete as of the post. Sessions negotiate SPQR and
  may fall back; SPQR locks in after the first exchange. Signal plans to
  enforce it once every client supports it and archive older sessions.
- Formal work named: Eurocrypt 2025 (eprint 2025/078) for the erasure-code
  chunking and Triple Ratchet proof; a USENIX Security 2025 paper comparing
  six PQ ratchet designs (SPQR and Katana stood out); ProVerif models; the
  Rust code is translated to F* with hax in CI for panic-freedom and
  functional correctness; a USENIX Security 2024 analysis of PQXDH.
  Collaborators named: Cryspen, PQShield, AIST, NYU.
- Whether the rollout finished: **not found** (search for a dated 2026
  source returned only the October 2025 announcement and press copies).

### 1.3 Group messaging in Signal

Signal groups use pairwise sessions to deliver a sender key (Sender Keys)
and then one symmetric ratchet per sender. **Training, unverified**: I did
not read a Signal source on this today. Inference: a sender-key chain is a
symmetric hash ratchet; the post-quantum property of the group channel is
inherited from the pairwise sessions that distribute the sender key (PQXDH
and, once negotiated, SPQR), and there is no asymmetric post-compromise
recovery inside the sender-key chain. Treat as unverified until the Signal
docs are read.

### 1.4 libsignal (verified)

Source: https://github.com/signalapp/libsignal, releases API, read
2026-12-09.

- Rust core; Java, Swift and TypeScript (Node) libraries wrap it.
- Latest release v0.109.2, published 2026-12-08.
- Licence GNU AGPL-3.0, copyright Signal Messenger, LLC.
- "Use outside of Signal is unsupported"; "All APIs and implementations are
  subject to change without notice." (README).
- A browser or WASM build is not documented. A Dart wrapper advertises a
  web build and old pure-JS ports exist, but no official Signal WASM target
  was found (relayed, search 2026-12-09, no primary source).
- No Go implementation from Signal. Third-party Go ports of the classical
  protocol exist (training, unverified).

### 1.5 What AGPL-3.0 means (not legal advice; needs a lawyer)

- AGPL-3.0 is a strong copyleft: distributing an app that links libsignal
  means offering the corresponding source of the whole combined work under
  AGPL-3.0, and section 13 extends that to users who interact with it over
  a network. Apple's App Store terms and the AGPL have a history of
  conflict (training, unverified, not re-read today); an AGPL app can be
  published by its sole copyright holder, but a third party's AGPL code in
  the app needs the app itself to be AGPL-compatible and its source offered.
- Mike is already AGPL-3.0-only, so linking libsignal is licence-compatible
  in the narrow sense. A closed, or MIT, build of the renamed app would not
  be. A Choir computer (Go) would need its own AGPL-licensed participant, or
  a clean-room implementation of the specs, which are public.
- Signal gives no support for third-party use and no stability promise. This
  is the practical objection, more than the licence.

## 2. MLS (RFC 9420) and its post-quantum drafts

### 2.1 Base documents (verified)

- RFC 9420, July 2023, Proposed Standard. https://datatracker.ietf.org/doc/rfc9420/
- RFC 9750, "The Messaging Layer Security (MLS) Architecture", April 2025,
  Informational. https://datatracker.ietf.org/doc/rfc9750/ Roles: the
  Delivery Service stores KeyPackages and routes and may order messages; it
  can drop, delay or partition but cannot add itself to a group or learn the
  group key. The Authentication Service issues credentials binding identity
  to signature keys and validates them; a compromised AS can impersonate
  members. MLS makes no deniability claim. Run it over TLS or QUIC for
  metadata.
- IANA registry read 2026-12-09 (https://www.iana.org/assignments/mls/mls.xhtml):
  **no ML-KEM, X-Wing, hybrid or ML-DSA suite is registered yet.** The
  registered suites are RFC 9420 only (0x0001 to 0x0007, plus GREASE and
  private use 0xF000-0xFFFF).

### 2.2 draft-ietf-mls-pq-ciphersuites (verified, with a caveat)

Source: https://datatracker.ietf.org/doc/draft-ietf-mls-pq-ciphersuites/
and https://www.ietf.org/archive/id/draft-ietf-mls-pq-ciphersuites-08.html.

- Version -08 "ML-KEM and Hybrid Cipher Suites for Messaging Layer
  Security" (Mahy, Barnes), dated 18 November 2026, expires 22 May 2027.
- State: Standards Track, MLS WG, submitted to the IESG, a DISCUSS position
  open, on the 2026-12-17 telechat agenda, IANA review marked "Not OK",
  SECDIR and GENART incomplete. So: not an RFC today; the codepoints below
  are the draft's request and not yet registered.
- Suites (draft codepoints):

| Code | KEM | Signature | Kind |
| --- | --- | --- | --- |
| 0x0010 | ML-KEM-768 + X25519, AES-128-GCM | Ed25519 | hybrid |
| 0x0011 | ML-KEM-768 + X25519, AES-256-GCM | Ed25519 | hybrid |
| 0x0012 | ML-KEM-768 + P-256, AES-128-GCM | ECDSA P-256 | hybrid |
| 0x0013 | ML-KEM-768 + P-256, AES-256-GCM | ECDSA P-256 | hybrid |
| 0x0014 | ML-KEM-1024 + P-384 | ECDSA P-384 | hybrid |
| 0x0015 | ML-KEM-768 | Ed25519 | pure PQ KEM |
| 0x0016 | ML-KEM-768 | ECDSA P-256 | pure PQ KEM |
| 0x0017 | ML-KEM-1024 | ECDSA P-384 | pure PQ KEM |
| 0x0020 | ML-KEM-768 + X25519, ChaCha20-Poly1305 | ML-DSA-44 | hybrid KEM |
| 0x0021 | ML-KEM-768 | ML-DSA-65 | pure PQ |
| 0x0022 | ML-KEM-1024 | ML-DSA-87 | pure PQ |

- Caveat on the numbers: the page summaries I read were inconsistent about
  0x0015/0x0016 naming and about the 0x0021 security level; the draft's own
  text has an unresolved mapping table error (a duplicated KEM codepoint).
  Re-read the draft before coding. This is itself evidence the suite list
  can still move.
- What is hybrid: confidentiality (the KEM) in 0x0010-0x0014 and 0x0020.
  Authentication is a single signature, classical in the first eight
  suites ("authenticity against classical attacks only"), ML-DSA alone (not
  hybrid with Ed25519) in the last three. No suite here signs with both
  Ed25519 and ML-DSA.
- The hybrid KEM is the HPKE hybrid from the HPKE PQ draft, see 2.4.
- OpenMLS earlier used an unregistered X-Wing suite 0x004D from an expired
  draft (relayed: Cryspen post and the Dart `openmls` package docs, search
  2026-12-09).

### 2.3 draft-ietf-mls-combiner, amortized PQ MLS (verified)

Source: https://datatracker.ietf.org/doc/draft-ietf-mls-combiner/

- -02 "Amortized PQ MLS Combiner" (Tian, Hale, Mularczyk and others), latest
  revision 2025-10-22; the datatracker marks it **expired**, WG state
  "Revised I-D Needed - Issue raised by WGLC", intended Standards Track,
  tied to the WG milestone "Post Quantum security for MLS" due Dec 2026.
- Idea: run a traditional MLS group and a PQ MLS group in parallel; the PQ
  group's exporter secret seeds the traditional one; updates may be
  traditional-only ("PARTIAL") or hybrid ("FULL"), to amortize PQ cost.
  Paper: Greene and Hale, eprint 2025/1881 (read today): the approach is
  close to traditional MLS in cost for small groups.
- Another individual draft, draft-adyta-mls-pq-00 (October 2026), proposes
  a hybrid KEM in the ratchet tree with an asynchronous mode (relayed,
  search result; not read).

### 2.4 Supporting drafts (verified)

- X-Wing: draft-connolly-cfrg-xwing-kem-11, 2026-09-23, an individual
  Independent-Submission draft, not adopted by CFRG, not endorsed by the
  IETF. X25519 + ML-KEM-768; encapsulation key 1216 bytes, ciphertext 1120
  bytes, secret 32 bytes; not an authenticated KEM.
- HPKE PQ: draft-ietf-hpke-pq-05, 2026-07-06, WG Document, defines
  ML-KEM-512/768/1024 and hybrids MLKEM768-P256, MLKEM1024-P384 and
  MLKEM768-X25519 (requested codepoints 0x0050, 0x0051, 0x647a).
- MIMI: draft-ietf-mimi-protocol-07, 2026-11-02, Standards Track, MLS based
  (relayed: datatracker via search; WG last-call state not found).

### 2.5 Sizes

- Published measurement (verified, Cryspen/Pereq post, 11 April 2024,
  https://pereq.eu/blog/pq-openmls/ reached via the old cryspen.com URL):
  OpenMLS with X-Wing against X25519 only: KeyPackage 2,669 against 299
  bytes; Welcome 5,457 against 716; ratchet tree 4,007 against 408;
  self-update 3,954 against 495 (the post gives no separate Commit size,
  and no group size). KeyPackage creation 273.39 us against 138.24 us.
  ML-DSA is not in that measurement.
- Primitive sizes: X-Wing 1216/1120 verified above. ML-KEM-768 public key
  1184 and ciphertext 1088 bytes (relayed: Wikipedia via search).
  ML-DSA-44/65/87 public keys 1312/1952/2592 and signatures 2420/3309/4627
  bytes: **training, unverified**; Ed25519 32 and 64 bytes. A KeyPackage
  with an ML-DSA-65 credential key and signature, plus a leaf KEM key and a
  leaf signature, is therefore about 1952 + 3309 + 1216 plus overhead, near
  6.5 KB. This is my arithmetic, not a measurement.
- Commit cost: a TreeKEM Commit sends a path of encapsulations; with hybrid
  KEM each encapsulation adds about 1120 bytes of ciphertext against 32
  for X25519, so an update in a group of n members costs about log2(n)
  encapsulations plus the group-size-dependent sibling secrets. Measurement
  in the combiner paper (eprint 2025/1881) is the place to read curves.

### 2.6 Who deploys MLS and who deploys PQ MLS

| Deployment | MLS | PQ MLS | Mark |
| --- | --- | --- | --- |
| Discord DAVE (voice and video) | yes, MLS for group key exchange; every call E2EE by default since early March 2026; text not E2EE | not found | relayed (Discord blog via search); Trail of Bits reviewed |
| RCS Universal Profile 3.0, Google Messages and Apple iOS 26.5 | yes, MLS inside RCS, beta rollout from 2026-05-11, carrier dependent | not found | relayed (Google, Apple newsroom, EFF via search) |
| Wire | yes, core-crypto (Rust) | Wire markets PQ protection; no PQ suite in core-crypto found | relayed (Wire page via search); not found |
| Webex, Matrix, Cloudflare | not searched | not found | not found |
| XMTP | search listed an XMTP post on quantum privacy | not read | not found |

No product deploying a registered PQ MLS suite was found. That is
unsurprising: no suite is registered.

## 3. Other messengers, one line each

| System | PQ status | Mark and source |
| --- | --- | --- |
| Apple iMessage PQ3 | Kyber-1024 with P-256 ECDH at set-up, then a periodic PQ ratchet (Kyber-768 at launch, about every 50 messages and at least every 7 days) mixed with an ECDH ratchet; messages signed with ECDSA P-256, classical; Apple's level 3; Tamarin analysis (ETH Zurich) and game-based proofs (Waterloo); shipped with iOS 17.4 (Feb 2024). No 2026 update found. Pairwise per device, group chats not discussed. | verified https://security.apple.com/blog/imessage-pq3/ |
| Apple Contact Key Verification | key transparency for iMessage; devices check consistency proofs | relayed (search result, Apple page title) |
| Matrix Olm/Megolm, vodozemac | no PQ in the spec; maintainers said they would wait for MLS and a PQ draft; a Brazilian government effort wraps vodozemac with PQ and a 2026 paper evaluates Kyber hybrid in Matrix; vodozemac 0.12.0 (2026-12-02, Apache-2.0) | relayed (matrix-spec issue 975, SBRC 2026 via search); crates.io verified |
| WhatsApp | no official PQ announcement found; one vendor blog claims a move to PQXDH, unverified | not found / relayed (low quality) |
| Wire | MLS; PQ suite not found | not found |
| Threema | PQ with ML-KEM being explored with IBM Research (announced about Feb 2026), not in production; Ibex (2022) is classical ECDH | relayed (heise, netzwoche via search) |
| Session | Protocol V2 announced Dec 2025: ML-KEM-768 + X25519 via X-Wing, forward secrecy back; core crypto implemented, no release date | relayed (Session, Privacy Guides via search) |
| Tuta | TutaCrypt: X25519 + Kyber-1024 hybrid for mail since 2024-03-11; all accounts PQ by March 2026; authentication added later; spec v1.0 | relayed (Tuta blog, spec via search) |
| Proton | co-author of the OpenPGP PQC draft (ML-KEM-768+X25519, ML-DSA-65+Ed25519), now published as an RFC (number not read); Proton Mail's own deployment not found | relayed; not found |

## 4. Libraries

All versions from crates.io, npm, GitHub release APIs or pkg.go.dev read
today unless marked.

| Library | Version | Licence | Targets | PQ or hybrid | Audit and upkeep |
| --- | --- | --- | --- | --- | --- |
| OpenMLS (Rust) | 0.10.0-rc.2 (2026-12-08); 0.9.2, 0.8.3 on 2026-10-22 | MIT | Rust; `openmls-wasm` and a `js` feature, wasm32 built in CI, not tested; Dart wrapper | libcrux provider; X-Wing suite 0x004D (unregistered), more PQ suites in the Dart wrapper, "experimental" | no audit mentioned; maintained by Phoenix R&D and Cryspen-linked authors; 2,043 commits |
| mls-rs (AWS) | 0.58.0 (2026-11-18) | Apache-2.0 or MIT | Rust; WASM; providers OpenSSL, AWS-LC, RustCrypto, WebCrypto (experimental), CryptoKit; FFI and UniFFI crates in the repo | none found | "has not yet received a full security audit"; RFC 9420 conformance validated |
| MLSpp (Cisco, C++) | not read | not read | C++ | not read | not found |
| ts-mls (TypeScript) | 2.0.0 npm latest (publish date not read) | MIT | browser, Node 20+, serverless | README lists ML-KEM-512/768/1024, X-Wing hybrid, ML-DSA-44/65/87 suites, with Ed25519 or ML-DSA signatures | "has not undergone a formal security audit"; single-author project, 114 stars |
| Go: thomas-vilte/mls-go | v1.3.0 | MIT | pure Go, no cgo | not mentioned; suites 1, 2, 3 only | interop with mlspp 21/21, OpenMLS 12/12 subset; 33 stars; no audit stated |
| Go: emersion/go-mls (sourcehut, mirror BitravenS/go-mls) | v0.1.0 (June 2025) | MIT | pure Go | none found | young; page returned 502 today for details |
| cisco/go-mls | not verified | unknown | Go | unknown | an old tutorial mentions it; treat as stale |
| Wire core-crypto | v11.0.6 (2026-12-08) | GPL-3.0 | Rust; Swift (XCFramework), Kotlin (JVM, Android, KMP), TypeScript over WASM | PQ suite support not stated in the repo page | no audit mentioned |
| libsignal | v0.109.2 (2026-12-08) | AGPL-3.0 | Rust, Java, Swift, Node TypeScript; no official WASM | PQXDH and SPQR | "use outside Signal unsupported" |
| vodozemac | 0.12.0 (2026-12-02) | Apache-2.0 | Rust; bindings exist (not read) | none (Olm V2 experimental, unspecified) | audited in the past (training, unverified) |
| libcrux-ml-kem | 0.0.12 (2026-11-19) | Apache-2.0 | Rust, pre-1.0 | ML-KEM; verified-code claim not on the crate page, so unconfirmed today | a Dart wrapper doc says "pre-1.0 and not fully audited" (relayed) |
| Apple CryptoKit | iOS, macOS and others 26.0: `XWingMLKEM768X25519`, `MLDSA65` and so on | system | Swift | ML-KEM, ML-DSA, X-Wing as an HPKE KEM | OS-provided |
| Android | Android 17: ML-DSA-65 and -87 in Keystore via `KeyPairGenerator`; ML-KEM in KeyMint is "roadmap" | system | Kotlin and Java | ML-DSA yes; ML-KEM not in the platform | relayed (Google blog 2026-03-25 via search) |
| Bouncy Castle Java | ML-KEM, ML-DSA, SLH-DSA since 1.79 (Oct 2024); TLS hybrid since 1.81 | MIT-style (training) | JVM; Android build not checked | ML-KEM, ML-DSA, hybrid in JSSE | not read |
| Tink | not found | - | - | - | not found |
| WebCrypto | Chrome: ML-KEM-768/1024, ML-DSA-44/65/87 in origin trial and DevTrial, Chrome 150-154, flag `webcrypto-pqc`; WebKit position "neutral", no shipping found; Cloudflare Workers behind a flag | spec: WICG draft | browser | yes, but not shipping by default, not in Safari | relayed (Chromium blink-dev, Cloudflare changelog via search) |
| @noble/post-quantum | 0.8.0 (2026-12-08) | MIT | JS, browser, Node, Bun | ML-KEM (FIPS 203), ML-DSA (204), SLH-DSA (205), Falcon | "auditable and minimal"; audit status not read |
| Go standard library | go1.27.5 (2026-12-08); the lane builds with go 1.26.2, toolchain 1.26.10 (`go.mod:3-5`) | BSD | pure Go | `crypto/mlkem`; `crypto/hpke` with MLKEM768, MLKEM1024, MLKEM768X25519 (X-Wing), MLKEM768P256, MLKEM1024P384 (documented for 1.27.5; presence of the hybrid KEMs in 1.26 not confirmed); `crypto/mldsa` "available from 1.26.0" | FIPS 140 module work; no cgo |
| CIRCL (Cloudflare, Go) | v1.6.5 (2026-08-05, a newer one exists) | BSD-3-Clause | pure Go | `kem/mlkem`, `kem/xwing`, `kem/hybrid`, `sign/mldsa` | Cloudflare maintained; audit not read |

Open questions the table cannot settle: whether OpenMLS releases 0.10 carry
the draft's registered suites; whether mls-rs has any PQ suite on a branch.

## 5. Cross-platform matrix: one protocol, four kinds of participant

Participants: A web or Capacitor client (JavaScript, WebKit in WKWebView or
Chrome in Android WebView), B native Swift, C native Kotlin, D pure Go with
no cgo.

| Building block | A web/Capacitor | B Swift | C Kotlin | D Go |
| --- | --- | --- | --- | --- |
| ML-KEM-768 | noble-post-quantum or a WASM build; WebCrypto not in WebKit | CryptoKit (OS 26+) or a Rust library through XCFramework | Bouncy Castle, or Rust through JNI | `crypto/mlkem`, CIRCL |
| X-Wing / hybrid HPKE KEM | noble-post-quantum (not confirmed to have X-Wing) or ts-mls | CryptoKit X-Wing HPKE (OS 26+) | Bouncy Castle (not confirmed) or Rust | `crypto/hpke` MLKEM768X25519, CIRCL `kem/xwing` |
| ML-DSA | noble, WASM | CryptoKit MLDSA (26+) | Android 17 Keystore, Bouncy Castle | `crypto/mldsa` (1.26+), CIRCL |
| MLS engine | ts-mls (pure TS, PQ suites listed, unaudited); or a WASM build of OpenMLS | OpenMLS or mls-rs via Rust, or Wire core-crypto XCFramework | core-crypto Kotlin, mls-rs UniFFI | thomas-vilte/mls-go (no PQ suites), emersion/go-mls: **no Go MLS engine with a PQ suite found** |

Plain statements:

1. There is no single library today that runs in all four places with a PQ
   MLS suite. The Rust libraries (OpenMLS, mls-rs, core-crypto) cover B and
   C and, through WASM, A; Go (D) has MLS engines without PQ suites.
2. A pure TypeScript engine (ts-mls) covers A and the Node backend and, in
   principle, a Go-hosted JS runtime is not an option in no-cgo Go. It does
   not cover B or C as native, though it runs in a Capacitor webview.
3. A Go participant must either implement the MLS TreeKEM and key schedule
   itself (large, unaudited, and the registered suites are unfinished), or
   use a Go MLS engine and add the PQ HPKE KEM through `crypto/hpke`, which
   the Go standard library now offers, or run the Rust engine as a separate
   process or WASM module (WASM in Go without cgo is possible with a pure-Go
   runtime such as wazero, training, unverified). The last keeps one engine
   in every place and is the only way to get identical behaviour.
4. Sharing wire formats is easy only for primitives. MLS interoperability
   needs the same ciphersuite codepoints on both sides, and those are
   unregistered today (IANA read today).
5. HPKE with a hybrid KEM (X-Wing or MLKEM768-X25519) is available in all
   four places today without a Rust engine: CryptoKit (B), Go (D),
   noble-post-quantum (A, partly confirmed), Bouncy Castle or Tink (C, not
   confirmed). That is why a design built on HPKE plus signatures is the
   only one that is fully native in every runtime.

## 6. Design consequences for group chat with agents and hosted computers

These are my analysis; the sources are the ones above.

- A hosted agent is a member whose keys the host holds. Its host (the
  Choir computer's operator, and any cloud model provider that sees the
  decrypted turn) reads every message the agent reads. End-to-end then
  means: between the human devices and the agent's runtime, not to the
  model vendor. The product must say so in its interface and in the
  safety number or member list ("this member is a server-hosted agent").
  Mike's README advertises attested model lanes; a receipt for the lane
  is a separate attestation not covered by the messaging protocol.
- Agent identity: give every agent member its own credential and leaf key,
  rotate when the computer restores or forks (a fork is a sibling with its
  own identity per the project rules), and mark the credential type.
- Multi-device: MLS treats each device as a member (the `Add` of a new
  device is a Commit); a user's devices are linked by the application
  through the AS credential. Signal does the same with per-device
  sessions. Per-device cost scales group size.
- History for late joiners: MLS gives no access to past epochs by design;
  a Welcome starts at the join epoch. Giving history needs an explicit
  re-share by an existing member (including an agent). That is a product
  choice, not a protocol gap. Mike stores threads as trees in Postgres
  with search tools for the assistant (README), so server-side search over
  plaintext is incompatible with E2EE unless the agent is the one that reads
  and decrypts.
- Key backup: a restore path means a second copy of keys; the choices are a
  recovery key shown to the user, or an escrow member. Both weaken forward
  secrecy; no source here gives a PQ-specific answer. Not found.
- Key transparency and identity verification: Signal shipped "Automatic Key
  Verification" on 11 August 2026 with Cloudflare and Trail of Bits as
  auditors (verified, https://signal.org/blog/automatic-key-verification/);
  it needs the contact's phone number and does not mention PQ. WhatsApp has
  an Auditable Key Directory since 2023, audited by Cloudflare (relayed).
  Apple has Contact Key Verification (relayed). In MLS the AS is the trust
  anchor (RFC 9750) and a compromised AS can impersonate members. For this
  product the AS is the Mike server, so its signing of credentials needs
  its own transparency log or the safety-number path.
- Metadata: MLS hides content, not who is in a group, group size, epoch
  timing or the DS's ordering. Sealed-sender-like hiding is outside MLS
  (RFC 9750 recommends TLS or QUIC for metadata only). Agents add a
  visible pattern: a message to a hosted agent triggers server activity.
- What "hybrid" should mean for authentication today: the drafts treat the
  KEM as hybrid and signatures as one scheme or the other. Every
  deployment in section 3 keeps classical authentication (PQXDH says so
  explicitly; PQ3 uses ECDSA P-256; Tuta added authentication later). The
  defensible position for 2026: hybrid KEM now (it blocks harvest now
  decrypt later); classical signatures now; optional ML-DSA credentials
  for members that opt in, using suites 0x0020 to 0x0022 when registered;
  and a plan for a composite signature (Ed25519 and ML-DSA together),
  which no MLS draft I read defines. Cost: an ML-DSA-65 signature is about
  3.3 KB against 64 bytes (training, unverified), and MLS signs every
  handshake message and every application message, so it matters per
  message, which is why the combiner draft amortizes it.

## 7. Export compliance

Not legal advice. Everything marked "lawyer" must be checked by counsel
before the first submission.

### 7.1 Apple (verified)

- https://developer.apple.com/documentation/security/complying-with-encryption-export-regulations
  (data JSON, read today): uploading to TestFlight or the App Store counts as
  an export to the US; if the app "uses, accesses, contains, implements, or
  incorporates encryption", it is subject to US export rules. App Store
  Connect asks questions at every submission; the Info.plist key
  `ITSAppUsesNonExemptEncryption` answers them. Value NO if the app and
  its linked third-party libraries use no encryption or only exempt forms,
  YES otherwise. "Typically" encryption built into the OS (HTTPS through
  URLSession) is exempt from the upload of documentation; "proprietary
  encryption is not". The code `ITSEncryptionExportComplianceCode` holds
  the value Apple gives after reviewing documents.
- Aside on that page: an app that uses exempt encryption "might
  alternatively be required to submit a year-end self-classification
  report to the U.S. government"; one that uploads documents to Apple
  need not.
- Apple's table (https://developer.apple.com/help/app-store-connect/reference/app-information/export-compliance-documentation-for-encryption/):
  encryption limited to that in the Apple OS: no documentation; "an
  industry standard algorithm, not provided within the Apple operating
  system": upload the French encryption declaration; proprietary algorithms
  "not accepted by international standard bodies (such as IEEE, IETF, or
  ITU)": CCATS and the French declaration. The French form is required
  "only if you're distributing your app on the App Store in France".
- Consequence for us (my reading): an app that bundles its own ML-KEM,
  ML-DSA, MLS or libsignal code is not "limited to the OS", so it is in the
  second row at least: not exempt-by-OS. A CCATS is required only in the
  third row, and the algorithms here are published by NIST and the IETF, so
  they are standard. Whether the app can still answer NO is **lawyer**; the
  conservative answer is YES plus the documents Apple asks for.
- Apple says the developer is responsible for determining whether CCATS is
  required, and liable for a wrong exemption claim (Apple overview page).
- Apple's own pages do not say whether implementing a standard algorithm in
  your own code is exempt. Not found.

### 7.2 US BIS rules (partly verified, from eCFR text via the fetch tool)

- 740.17(b)(1): immediate authorization, no classification request, for
  items under 5A002.a, 5B002 and software 5D002 that are not in (b)(2) or
  (b)(3); a self-classification report covering the calendar year must
  reach BIS and the ENC Encryption Request Coordinator "no later than
  February 1 the following year", each product reported once (verified,
  https://www.ecfr.gov/current/title-15/part-740/section-740.17, read
  2026-12-09). (b)(3) requires a classification request, with a 30 day
  wait, for cryptographic libraries and toolkits that are not mass market,
  and for items with "non-standard cryptography". The rule's own text did
  not contain a standard-cryptography carve-out for the report.
- "Non-standard cryptography" is cryptography using proprietary or
  unpublished functionality, including algorithms no recognised standards
  body (IEEE, IETF, ISO) has adopted (verified, part 772). ML-KEM (NIST FIPS
  203), ML-DSA (FIPS 204), X25519 and MLS (RFC 9420) are published, so
  they are not non-standard by that test. Whether a draft, such as X-Wing,
  counts as standard when not yet an RFC is **lawyer**.
- 742.15(b): publicly available encryption source code is not subject to
  the EAR (5D002) provided the notification is made; the notification
  (email to BIS and the NSA address, with the location of the code)
  applies only to publicly available source code that provides or performs
  "non-standard cryptography" (verified, 742.15(b)(1) and (2), read
  2026-12-09). So an open-source chat app using only standard algorithms
  does not need the 742.15(b) email under the text read. Confirm with
  counsel, in particular for the mix of published source and the compiled
  App Store binary.
- Mass market 5D992: object code sold or given to the public is normally
  classified 5D992 after a self-classification under 740.17 and Note 4
  (training, unverified; not read today); the report in 740.17(e)(3) lists
  mass-market 5A992 and 5D992 items after self-classification (verified
  through the eCFR text via the tool). Whether the annual report is still
  required today: the eCFR text I read says yes by February 1; the BIS
  "how to file" page could not be read (page content did not come back).
  Mark: **lawyer**; treat as required until counsel says otherwise.
- CCATS for standard cryptography: the eCFR text does not require one for
  standard cryptography in a mass-market app; it requires one for
  non-standard cryptography and for libraries and toolkits. A chat app
  that ships a cryptographic library for others to use could be a library
  case. **lawyer**.

### 7.3 France and Google Play

- France: Apple's own page ties the French declaration to apps with
  industry-standard encryption not provided by the OS and to apps
  distributed in France; Apple's overview page names secure storage, secure
  communications and anti-virus as the controlled categories, and exempts
  banking and medical apps (verified Apple pages). The current ANSSI
  procedure (declaration form, simplified regime) could not be read: the
  ANSSI page fetch returned only a topic list. **Not found**; **lawyer**.
  The practical shortcut is to not distribute in France, or to file.
- Google Play: Google's export compliance page says an app "may be subject
  to US export laws", that "even if you've open sourced your application"
  it may still be subject, and that the US government treats a download
  from Google's servers by someone outside the US as an export (verified,
  https://support.google.com/googleplay/android-developer/answer/113770).
  A third-party blog says Play uses a one-time acknowledgement in the
  Declarations section and no questionnaire (relayed; not confirmed).

### 7.4 What a small US company shipping this must do (my summary)

1. Decide the answer to `ITSAppUsesNonExemptEncryption`; since the app ships
   its own implementation of standard algorithms, assume YES.
2. Self-classify the app (likely 5D992.c mass market, or 5D002 if it is
   treated as a toolkit), and file the annual self-classification report
   by 1 February for the calendar year if it falls under 740.17(b)(1),
   unless the documents are uploaded to Apple. **lawyer**
3. Upload Apple's documents (French declaration if distributing in France;
   no CCATS if the algorithms are standard).
4. No 742.15(b) email if the open-source code uses only standard
   cryptography, per the text read; **lawyer** to confirm.
5. The AGPL source offer and the export position interact: published source
   is the case 742.15(b) addresses.
6. Re-check if the product adds a non-standard or unpublished construction
   (a custom protocol, a draft not yet an RFC): that moves to the (b)(3)
   classification-request path.

## 8. Recommendation

The three viable choices:

### Option 1: MLS with a hybrid suite, one Rust engine everywhere, plus a Go participant

- Engine: OpenMLS or mls-rs compiled to WASM (web, Capacitor, Node), to a
  Swift XCFramework (iOS) and to Kotlin through JNI or UniFFI (Android);
  the Go computer links the same engine as a WASM module through a pure-Go
  runtime, or talks to a sidecar. Suite: ML-KEM-768 + X25519 now
  (draft 0x0010 or 0x0011), signatures Ed25519 for now, ML-DSA suites
  later.
- Costs: one engine, group semantics (add, remove, post-compromise
  security, multi-device) for free; large KeyPackages and Commits (about 9
  times the KeyPackage size in the Cryspen measurement); the Go side runs
  an engine through WASM, not native; OpenMLS and mls-rs are not audited
  and OpenMLS is at an RC; the engine's PQ suite is unfinished.
- Not standardised: the suites are a draft at IESG (telechat 2026-12-17,
  IANA not OK), codepoints not registered; the combiner is expired.

### Option 2: Signal-style pairwise sessions plus sender keys

- libsignal gives PQXDH and SPQR for free and is battle-tested, but it is
  AGPL, unsupported outside Signal, has no Go implementation and no
  official WASM, and has no group protocol with MLS's tree properties.
  A Go computer would have to reimplement it. Not recommended.

### Option 3: HPKE per message with X-Wing (a simple design)

- Each message sealed per recipient device with HPKE using an X-Wing or
  MLKEM768-X25519 KEM, signed with Ed25519, with a per-group symmetric
  chain. Available natively in CryptoKit, Go `crypto/hpke`, CIRCL and
  noble. Cost: no ratcheting means no forward secrecy or post-compromise
  security unless built, so the work is a custom protocol; X-Wing and the
  HPKE PQ draft are drafts; a custom protocol may count as non-standard
  cryptography for BIS (7.2). Fan-out cost grows with group size times
  1120 bytes per message.

### My pick

Option 1, with the engine as the one shared artifact, behind a thin
wrapper that keeps the suite and the signature scheme as parameters:

1. The owner asked for group chat with agents and multi-device. MLS is the
   standard that already encodes that, is an RFC, and is deployed by
   Discord and in RCS; the PQ part is a drafted suite swap, not a new
   design.
2. Ship the hybrid KEM now (X-Wing style, ML-KEM-768 + X25519) and keep
   Ed25519; switch to the registered codepoint and ML-DSA when IANA lists
   them. Do not hard-wire 0x004D or draft numbers into stored data; carry
   the suite id and a version in the application layer.
3. Treat the engine as unaudited: budget an external review of the engine
   build and the glue, and keep OpenMLS and mls-rs behind one interface so
   one can replace the other.
4. The decision that matters more than the choice is item 1 of section 0:
   the crypto must ship inside the signed app, not from `server.url`.
5. For the Go computer, start with a WASM sidecar of the same engine rather
   than the young pure-Go MLS libraries, and revisit when a Go library has
   PQ suites and an audit.

Risks of drafts changing: the suite list, codepoints and the combined
KEM mapping can still change before RFC; the DISCUSS and IANA findings are
open; X-Wing is not a CFRG-adopted document; HPKE PQ is a working-group
draft; the combiner is expired; MIMI is at -07. Mitigation: parameterise
the suite, keep the group-state format versioned, plan one forced group
re-key (a new epoch with a new suite) per draft change, and keep a
classical-only fallback out of the product (a downgrade path is itself a
risk).

## Not found / unverified

- Whether the Signal SPQR rollout finished; any 2026 Apple PQ3 update.
- Signal Sender Keys post-quantum properties (a Signal primary source was
  not read; section 1.3 is from training).
- Wire's post-quantum MLS (no source), Webex, Matrix and Cloudflare MLS
  deployment, MLSpp's version and licence, Tink's PQ status, Bouncy Castle
  on Android.
- Whether libcrux ML-KEM is formally verified today (crate page silent).
- Any audit of OpenMLS, ts-mls, mls-go, noble-post-quantum; a search for
  "audit" on their pages found none, for mls-rs, ts-mls and OpenMLS the
  README says none.
- ML-DSA parameter sizes (training); MLS Commit sizes with ML-KEM and
  ML-DSA (only the 2024 X-Wing measurement was found; combiner paper not
  read in full).
- BIS FAQ and "how to file" pages, the ANSSI declaration procedure, Google
  Play's current declaration flow, and the current dates and numbers of
  the OpenPGP PQC RFC. Mass-market and Note 4 wording (training).
- Go: which Go release added the hybrid HPKE KEMs; whether `crypto/hpke`
  is in 1.26 as used by the lane.
- Safari WebCrypto PQ status (only "neutral" position found).
- The fetch tool summarises; two summaries were inconsistent (MLS draft
  suite names). Re-read the datatracker text before coding.

## Sources

Read 2026-12-09:

- https://signal.org/docs/specifications/pqxdh/
- https://signal.org/blog/spqr/
- https://signal.org/blog/automatic-key-verification/
- https://github.com/signalapp/libsignal (and the releases API)
- https://datatracker.ietf.org/doc/draft-ietf-mls-pq-ciphersuites/
- https://www.ietf.org/archive/id/draft-ietf-mls-pq-ciphersuites-08.html
- https://datatracker.ietf.org/doc/draft-ietf-mls-combiner/
- https://datatracker.ietf.org/doc/draft-connolly-cfrg-xwing-kem/
- https://datatracker.ietf.org/doc/draft-ietf-hpke-pq/
- https://datatracker.ietf.org/doc/rfc9420/ and
  https://datatracker.ietf.org/doc/rfc9750/
- https://www.iana.org/assignments/mls/mls.xhtml
- https://eprint.iacr.org/2025/1881
- https://pereq.eu/blog/pq-openmls/ (formerly cryspen.com/post/pq-openmls)
- https://security.apple.com/blog/imessage-pq3/
- https://github.com/openmls/openmls, https://github.com/awslabs/mls-rs,
  https://github.com/LukaJCB/ts-mls, https://github.com/wireapp/core-crypto,
  https://github.com/thomas-vilte/mls-go
- https://crates.io/api/v1/crates/openmls, mls-rs, libcrux-ml-kem, vodozemac;
  https://registry.npmjs.org/ts-mls, @noble/post-quantum;
  https://api.github.com/repos/signalapp/libsignal/releases/latest,
  .../wireapp/core-crypto/releases/latest
- https://go.dev/doc/devel/release, https://pkg.go.dev/crypto/hpke,
  https://pkg.go.dev/crypto/mldsa, https://pkg.go.dev/github.com/cloudflare/circl
- https://developer.apple.com/tutorials/data/documentation/cryptokit/xwingmlkem768x25519.json
  and .../mldsa65.json
- https://developer.apple.com/documentation/security/complying-with-encryption-export-regulations
  (data JSON), https://developer.apple.com/help/app-store-connect/manage-app-information/overview-of-export-compliance,
  .../determine-and-upload-app-encryption-documentation,
  https://developer.apple.com/help/app-store-connect/reference/app-information/export-compliance-documentation-for-encryption/
- https://www.ecfr.gov/current/title-15/part-740/section-740.17,
  part-742 section 742.15, part-772
- https://support.google.com/googleplay/android-developer/answer/113770

Relayed (web search results only, 2026-12-09): Matrix spec issue 975 and
SBRC 2026; Threema and IBM (heise, netzwoche); Session V2 (getsession.org,
Privacy Guides); Tuta (tuta.com blog and spec); OpenPGP PQC draft
(datatracker); Discord DAVE (discord.com blog); RCS E2EE (Google blog,
Apple newsroom, EFF); Android ML-DSA (blog.google, 2026-03-25); WebCrypto
modern algorithms (WICG, Chromium blink-dev, Cloudflare); MIMI (datatracker);
WhatsApp and Apple key transparency (Cloudflare blog, WhatsApp whitepaper,
Apple security blog); Bouncy Castle (bouncycastle.org); Wikipedia ML-KEM
sizes.

Repo facts (read in `~/Dev/mike`, read-only): `README.md`,
`mobile/README.md`, `mobile/capacitor.config.ts`, the package.json files;
lane `go.mod`.
