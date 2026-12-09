# Appendix C: Post-quantum standards, protocol status, and the hybrid question

Read 2026-12-09.

> Lead's note, 2026-12-09: the SSH row's account of the hybrid key type (experimental in 10.3, enabled in 10.5) is wrong. The release notes say experimental and off by default from 10.4 as `ssh-mldsa44-ed25519@openssh.com`, enabled in 10.6 under the plain name; see docs/reference/POST-QUANTUM.md. The rest stands as written.

Marks: **verified** (read in the primary source today), **relayed** (a
secondary source says so; named), **not found**. Items marked "computed" are
arithmetic on verified numbers. Items marked "training" are from training
data and unverified.

The owner's question: "i think we should use a hybrid system?" The short
answer is in section 4. The evidence is in sections 1 to 3.

One disclosure. The largest news of the last ten days is research published
by Anthropic (the vendor of the model writing this appendix) on structured
lattices. I read the repository README directly and the other claims through
third parties (Trail of Bits, CIRG, ANSSI via press). Weigh section 1.9
accordingly.

## 1. Algorithm and policy status

### 1.1 NIST algorithms

| Item | Status today | Mark |
| --- | --- | --- |
| FIPS 203 ML-KEM | Final, 2024-08-13 | verified (CSRC project page) |
| FIPS 204 ML-DSA | Final, 2024-08-13 | verified |
| FIPS 205 SLH-DSA | Final, 2024-08-13 | verified |
| FIPS 206 FN-DSA | No public draft found. NIST said Sep 2025 the draft was "basically written, awaiting approval" (relayed). On 2026-09-28 the FIPS 206 team posted a "new plan" on pqc-forum: fixed-point arithmetic (32.32 keygen, 64.64 signing), one signing procedure, later SPs for variants. CSRC project page says only "in development" | pqc-forum post verified; "no draft" relayed by a tracker checked 2026-10-21; csrc.nist.gov/pubs/fips/206/ipd returned 404 |
| HQC (FIPS 207) | Selected 2025-03-11 (NIST IR 8545). Draft was planned about a year later, final 2027. No draft found | selection verified; "no draft" relayed |
| SP 800-208 (LMS, XMSS) | Final, Oct 2020. IR 8547 lists them with ML-DSA and SLH-DSA as PQ signatures | relayed (tracker); IR 8547 text lists them as PQ signature standards |
| SP 800-227 (KEM guidance) | Final, 2025-09-18 (draft 2025-01-07) | verified (CSRC page); contents not read |
| SP 800-230 (more SLH-DSA sets) | Initial public draft 2026-04-13, comments closed 2026-06-12. Six extra SLH-DSA sets capped at 2^24 signatures per key, not for general use | verified (CSRC news) |
| Additional signatures (on-ramp) | Round 3 announced 2026-05-14 (NIST IR 8610): MQOM, SDitH, MAYO, QR-UOV, SNOVA, UOV, SQIsign, FAEST. HAWK was a ninth and has been withdrawn. About two more years; 7th PQC conference planned for 2027 | verified (CSRC round-3 page, updated 2026-10-13); list and date relayed via pqc-forum search result |
| NIST IR 8547 | **Final, October 2026** (CSRC lists 10/27/26; the 2024-11-12 draft is obsoleted). Supports EO 14412 and OMB M-26-15 | verified (PDF read) |

### 1.2 NIST IR 8547 (final) in detail

All verified from the PDF text.

- ECDSA, EdDSA and RSA signatures (>= 112 bit classical strength for
  ECDSA/RSA, >= 128 for EdDSA): "Deprecated after 2030", "Disallowed after
  2035". The same for finite-field and elliptic-curve DH and MQV key
  establishment. The dates apply to use under NIST standards and guidelines.
- Organizations may keep using deprecated algorithms during 2030 to 2035.
  The window does not relax the federal deadline: high value assets and
  high impact systems must adopt PQC for key establishment by 2030-12-31
  and for signatures by 2031-12-31 (EO 14412, OMB M-26-15). TLS 1.3 support
  is required by 2030-01-02.
- Section 3.2 on hybrids: hybrids "add complexity", are "typically expected
  to be temporary measures that lead to a second transition", and NIST
  "leaves the decision to each specific application". NIST "will accommodate
  the use of a hybrid key-establishment mode and dual signatures in FIPS 140
  validation when suitably combined with a NIST-approved scheme".
- Generic composite key establishment is already allowed by SP 800-56C: the
  concatenation Z' = Z || T is a valid shared secret, even if T comes from
  an unapproved source; NIST will update 56C to allow T || Z and to accept
  FIPS 203 output as Z. SP 800-227 gives guidance on combiners. (I did not
  read SP 800-56C rev 2 or SP 800-227 themselves: IR 8547 is the source.)
- Dual signatures are defined as two or more signatures on a common message,
  all of which must verify. NIST warns their security properties "need to be
  carefully analyzed".

### 1.3 NSA CNSA 2.0

- The FAQ v2.1 (December 2024) is the latest NSA document found. ML-KEM-1024
  and ML-DSA-87 for all classification levels; LMS and XMSS for firmware and
  software signing. Position: NSA "will not require" hybrid products and has
  reservations about complexity and interim nature. **relayed** (Entrust
  summary, search snippets). The NSA PDFs returned HTTP 403 to my fetch
  tool and to curl, so the primary text was not read: **not verified**.
- New NSS acquisitions must be CNSA 2.0 compliant from 2027-01-01 (relayed:
  Quantum Computing Report on the NSA advisory).
- NSA advisory "Immediate Actions to Push Toward Post-Quantum", 2026-12-02:
  accelerate migration, prioritize CNSA 2.0, inventory; no new deadline.
  **relayed** (several outlets: Quantum Insider, eWeek, Network World);
  nsa.gov returned 403.

### 1.4 Europe and the UK

| Body | Position | Mark |
| --- | --- | --- |
| BSI TR-02102-1 version 2026-01 (2026-01-23) | Recommends PQ key agreement "only in hybrid" with a classical mechanism (explicit reason: PQ mechanisms "not yet trusted to the same extent", less studied for side channels and implementation security). Recommended combiners (Table 2.1): CatKDF, and KeyCombine. Classical-only key agreement recommended only until end of 2031; very high protection needs migrate by end of 2030. Classical signatures recommended until end of 2035, and "in future versions" only hybrid. Section 5.3.4: PQ signature "only in combination with a classic signature"; natural hybrid is concatenation, all must verify, use dedicated key material. Hash-based signatures (SLH-DSA, LMS/XMSS) "can in principle also be used alone". ML-KEM-768 and 1024; ML-DSA-65 and 87 hedged variant | **verified** (PDF read) |
| ANSSI | Hybridisation recommended in the transition, key exchange and authentication treated separately; not systematically for hash-based signatures; hybridisation mandatory only in the regulated scope; "avis" of 2026-12-04 on the Anthropic lattice papers keeps the 2030 target, recommends hybrid schemes, diversified mathematical foundations and crypto-agility | **relayed** (search summary of cyber.gouv.fr; Le Monde Informatique; Solutions Numeriques). The cyber.gouv.fr pages came back empty to my fetcher |
| EU coordinated roadmap (NIS Cooperation Group, June 2025) | Start by end of 2026; high-risk use cases by end of 2030; all by end of 2035 | relayed (search result, Commission page); hybrid position **not found** |
| Netherlands (AIVD, CWI, TNO PQC Migration Handbook, 2nd ed. Dec 2024) | Exists; hybrid recommendation text not read | **not found** (text not read) |
| UK NCSC | Timelines: 2028 discovery and plan, 2031 high-priority migration, 2035 complete. Recommends ML-KEM-768 and ML-DSA-65 for most uses; LMS/XMSS supplement. TLS blog 2026-10-15: recommends both hybrid and pure PQ TLS choices; hybrids most widely deployed; awaiting the final RFC for pure options; PQ authentication guidance still to come. Said on 2026-12-01 that the Anthropic research does not threaten ML-KEM/ML-DSA in practice (relayed) | timelines page and TLS blog **verified**; 2026-12-01 statement relayed |

### 1.5 Sizes (bytes)

| Algorithm | Public key | Secret key | Ciphertext / signature | Mark |
| --- | --- | --- | --- | --- |
| X25519 | 32 | 32 | 32 (peer share) | training (RFC 7748) |
| ML-KEM-512 | 800 | 1632 | 768 | verified (FIPS 203 Table 3) |
| ML-KEM-768 | 1184 | 2400 | 1088 | verified |
| ML-KEM-1024 | 1568 | 3168 | 1568 | verified |
| Ed25519 | 32 | 32 (seed) | 64 | training (RFC 8032) |
| ML-DSA-44 | 1312 | 2560 | 2420 | verified (FIPS 204 Table 2) |
| ML-DSA-65 | 1952 | 4032 | 3309 | verified |
| ML-DSA-87 | 2592 | 4896 | 4627 | verified |
| SLH-DSA-128s (smallest sig) | 32 | 64 (4n) | 7856 | verified (FIPS 205 Table 2; 4n from section text) |
| SLH-DSA-128f (fast signing) | 32 | 64 | 17088 | verified |
| SLH-DSA-192s / 192f | 48 | 96 | 16224 / 35664 | verified |
| SLH-DSA-256s / 256f | 64 | 128 | 29792 / 49856 | verified |
| FN-DSA-512 | 897 | 1281 (native) or 32 (seed form) | about 666 | pk 897 and seed 32 verified (draft-ietf-lamps-fn-dsa-certificates-00, expired draft); 1281 and 666 training (Falcon spec); FIPS 206 not published |
| FN-DSA-1024 | 1793 | | about 1280 | pk verified (same draft); signature training |

Hybrid sizes (computed by concatenation; real encodings add framing):

| Combination | What goes on the wire | Bytes |
| --- | --- | --- |
| X25519MLKEM768 (TLS) | client key share / server share | 1216 / 1120 (1184+32, 1088+32) |
| X-Wing (age, HPKE) | public key / ciphertext / secret seed | 1216 / 1120 / 32. The age spec confirms the 1120-byte encapsulated key (verified) |
| SecP256r1MLKEM768 | client share (65-byte point + 1184) | 1249. age's P-256 tag recipient states 1249 (verified) |
| SecP384r1MLKEM1024 | client share (97 + 1568) | 1665 |
| Ed25519 + ML-DSA-44 (`ssh-mldsa44-ed25519`) | public key / signature | 1344 / 2484 |
| Ed25519 + ML-DSA-65 | public key / signature | 1984 / 3373 |
| Ed25519 + ML-DSA-65 + SLH-DSA-128s | public key / signature | 2016 / 11229 |

Classical baseline for comparison: a hybrid key exchange adds about 1.1 KB
in each direction over X25519 alone; an Ed25519 signature is 64 bytes, so a
dual signature with ML-DSA-65 is about 52 times larger (3373 / 64).

### 1.6 Where stateful hash signatures fit

LMS/XMSS (SP 800-208) are approved and CNSA 2.0 requires them for firmware
and software signing; they need never-reused state. BSI says hash-based
signatures (stateful and stateless) can be used alone provided
implementation security is considered (verified, TR-02102-1 section
5.3.4). SLH-DSA is the stateless alternative at the cost of 7.8 KB or more
per signature (verified sizes above).

### 1.7 Why the long-term history matters

NIST's dates apply to NIST-governed use. Signatures made today with Ed25519
remain verifiable evidence of what was signed, but once a quantum computer
exists an attacker can forge new Ed25519 signatures on old data. Section
2.12 below covers how timestamping defends old records.

### 1.8 Go support today (our toolchain)

go.mod declares `go 1.26.2`, toolchain `go1.26.10`
(/Users/wiz/Dev/go-choir/.lane/trees/pq-research/go.mod:3,5). Go 1.26
notes (verified, go.dev/doc/go1.26): SecP256r1MLKEM768 and
SecP384r1MLKEM1024 enabled by default in crypto/tls; `crypto/hpke` with
post-quantum hybrid KEMs; `crypto/mlkem`. The Go 1.26 notes do not name
X25519MLKEM768 on that page (it has been the default since earlier
releases; not re-verified today). Go 1.27 (notes say it arrives August 2026;
whether the toolchain here has it is not checked) adds `crypto/mldsa`,
ML-DSA in `crypto/x509` and in TLS 1.3 signature schemes, and an opt-in
MLKEM1024 TLS group (verified, go.dev/doc/go1.27). Go 1.26 `crypto/x509`
has no PQ signature support (verified).

### 1.9 The December 2026 lattice research (new, bears on hybrid)

- 2026-11-30: Anthropic released four theoretical papers plus a Lean 4
  formalization (github.com/anthropics/formal-math, lattices). README
  (verified): Paper 1 gives "galactic quasi-polynomial quantum algorithms";
  the example theorem solves search Module-LWE in time
  2^(c * rank^8 * log2(n)^2) for large degree n and almost all matrices;
  "The results are asymptotic, and the algorithms are not practical for the
  parameter sets of ML-KEM and ML-DSA." Results found by an internal Claude
  model; the formalization was written by AI models; whether the Lean
  statements match the papers "is for the reader to judge".
- Trail of Bits (2026-12-01, verified as read): no practical attack; applies
  to power-of-two cyclotomic rings of very large degree; ML-KEM, ML-DSA and
  FN-DSA security analyses "could be affected" and strengths "should be
  reassessed"; RSA, ECC, AES, SHA-2 and code, multivariate or isogeny
  schemes not affected; advice "right now, do nothing", plan crypto
  agility. They state that NIST had not yet commented.
- CIRG statement 2026-11-30 (verified, cirg.org/statements/1/): continue the
  transition; choose the highest feasible security level; "use hybrids"
  combining different mathematical foundations; design for agility; NIST
  and others should standardise additional, diverse public-key schemes.
- ANSSI's director publicly called the result "very significant" and the
  assumption "weakened" for some structured lattices (relayed: Solutions
  Numeriques, 2026-12-01). The ANSSI avis of 2026-12-04 keeps the 2030
  target and recommends hybrids (relayed, see 1.4).
- Consequence: the lattice assumption (ML-KEM, ML-DSA, FN-DSA) is the
  single family that all three NIST lattice standards share. Hybrid with a
  classical curve protects against a classical break of lattices, not
  against a quantum computer; a second PQ family (hash-based signatures,
  code-based HQC KEM, unstructured-lattice FrodoKEM) is what hedges both.
  This is my inference, supported by the CIRG and postquantum.com
  statements (relayed) that hybrids only add diversity if the partner uses
  different mathematics.

## 2. Per-protocol status

| Protocol | Hybrid mechanism | Pure PQ mechanism | Standard status (draft version or RFC) | Deployed where |
| --- | --- | --- | --- | --- |
| TLS 1.3 key exchange | X25519MLKEM768 (0x11EC, recommended), SecP256r1MLKEM768 (0x11EB), SecP384r1MLKEM1024 (0x11ED): **RFC 10024**, Proposed Standard, Aug 2026. Framework: **RFC 9954** "Hybrid Key Exchange in TLS 1.3", Informational, Jul 2026 | ML-KEM-512/768/1024 groups: draft-ietf-tls-mlkem-11 (2026-09-17), Informational, "RFC Ed Queue", awaiting editor; no RFC number | verified (rfc-editor, datatracker) | Go crypto/tls default (1.26 notes); browsers (relayed by Chrome and NCSC pages); Cloudflare Radar share **not found** |
| TLS/X.509 authentication | Composite ML-DSA: **RFC 10073** (was draft-ietf-lamps-pq-composite-sigs-19), Proposed Standard, Nov 2026 | ML-DSA in X.509: **RFC 9881**, Oct 2025. SLH-DSA in X.509: **RFC 9909**, Dec 2025. FN-DSA certificates: draft-ietf-lamps-fn-dsa-certificates-00, expired | verified | Chrome: "no immediate plan" to add X.509 PQ certs to its root store; pursuing Merkle Tree Certificates (plants WG, draft-ietf-plants-merkle-tree-certs-09, 2026-12-02, WG document). Let's Encrypt: MTC staging late 2026, production 2027 (verified, its blog); Cloudflare MTC experiment with Chrome Beta 146 wound down Aug 2026, public CA targeted early 2027 (relayed: InfoQ). CA/B Forum PQ ballots: **not found** |
| SSH | `mlkem768x25519-sha256`: **RFC 10042** (Informational, Aug 2026). OpenSSH default since 10.0 (2025-04-09); `sntrup761x25519-sha512@openssh.com` default since 9.0 (2022-04-08); `mlkem768x25519-sha256` first available in 9.9 (2024-09-19) | none in OpenSSH | verified (OpenSSH release notes, latest 10.6p2 2026-11-05) | OpenSSH 10.1 client warning when a non-PQ kex is negotiated (`WarnWeakCrypto`), 10.5 adds it to sshd. PQ host and user keys: OpenSSH 10.3 experimental composite `mldsa44-ed25519`; 10.5 enabled `ssh-mldsa44-ed25519`; 10.6p2 allowed it as a CA algorithm (verified). No IETF draft for it found |
| WireGuard | None in base protocol. PSK slot (256-bit) fed from a PQ KEM exchanged elsewhere: Mullvad (ML-KEM and Classic McEliece, default on desktop since Jan 2025, relayed), Rosenpass (v0.2.3, no audit mentioned on release page; verified release page only), Tailscale v1.106 (2026-12-02) adds ephemeral ML-KEM-768 to the handshake with fallback to plain WireGuard (verified). Donenfeld announced work toward a WireGuard v2 on 2026-12-02 (relayed: Notebookcheck, TechRadar, Linuxiac) | no | No spec; no algorithm chosen (relayed) | Mullvad, Tailscale |
| age | Native `mlkem768x25519` recipient = X-Wing via HPKE (draft-ietf-hpke-pq-03 in the spec), `age1pq1...` recipients, `AGE-SECRET-KEY-PQ-1...`; age v1.3.0 introduced it; v1.4.0 (2026-12-01) makes `age-keygen` default to PQ. Also `mlkem768p256tag` (hardware) | None. Spec defines no pure ML-KEM recipient and advises against encrypting a file to both PQ and non-PQ recipients | C2SP age spec, verified | age v1.3.0 and later |
| HPKE | draft-ietf-hpke-pq-05 (2026-07-06, WG document, no RFC): MLKEM768-X25519, MLKEM768-P256, MLKEM1024-P384. X-Wing: draft-connolly-cfrg-xwing-kem-11 (2026-09-23, individual draft, no RFC). Generic combiners: draft-irtf-cfrg-hybrid-kems-12 (2026-07-06, IRTF, no formal standing) | ML-KEM-512/768/1024 in HPKE (same draft) | verified | Go `crypto/hpke` (1.26), age |
| Signal | PQXDH (initial) plus SPQR "Triple Ratchet": ML-KEM-768 "Braid" ratchet mixed with the Double Ratchet via KDF, so both must be broken. Announced 2025-10-02, rolling out slowly; plan to enforce later | no | Signal blog, verified | Signal. Apple iMessage PQ3 (2024-02-21): P-256 ECC plus Kyber-1024 initial, Kyber-768 rekey about every 50 messages or 7 days (verified, Apple security blog) |
| MLS (RFC 9420) | draft-ietf-mls-pq-ciphersuites-08 (2026-11-18): hybrid suites 0x0010 to 0x0014 and 0x0020 (ML-KEM + X25519/P-256/P-384 with Ed25519, P-256 or ML-DSA-44) | pure ML-KEM-768 suites 0x0015, 0x0016, 0x0021 (ML-DSA-65), pure ML-KEM-1024 0x0017, 0x0022 (ML-DSA-87) | Submitted to IESG, IESG Evaluation with a DISCUSS, on the 2026-12-17 telechat, intended Proposed Standard. Does not mention X-Wing. Amortized PQ MLS and combiner drafts **not found** | not found |
| WebAuthn, FIDO2, CTAP | none specified | ML-DSA-44/-65/-87 have COSE values -48/-49/-50 (RFC 9964). draft-vitap-ml-dsa-webauthn-04 (individual draft, Mar 2026). No FIDO-certified authenticator supports ML-DSA (Mozilla bug, citing FIDO MDS v276, relayed). 1Password supports ML-DSA passkeys since 8.12.44 (relayed) | draft only; CTAP and FIDO Alliance statements **not found** | no platform (Apple, Google, Microsoft) support found |
| DKIM and email | draft-buck-dkim-pq-dkim1-00 (informational, Nov 2026): add a PQ signature next to a traditional one (relayed). DKIM2: draft-ietf-dkim-dkim2-spec-09 (2026-11-01, WG document) defines pure ML-DSA-44 ("mldsa44", context "DKIM2") beside RSA and Ed25519 (verified) | ML-DSA-44 in DKIM2 | drafts | none. CMS ML-DSA is **RFC 9882** (Oct 2025, verified) for S/MIME. CMS ML-KEM draft: not found. OpenPGP: **RFC 9980** (Jun 2026, Proposed Standard): MUST ML-DSA-65+Ed25519 and ML-KEM-768+X25519, SHOULD the 87/X448 pair, MAY SLH-DSA; no pure ML-KEM, no pure ML-DSA (verified). MTA-to-MTA TLS rides on TLS |
| JOSE and COSE | JOSE composite: draft-ietf-jose-pq-composite-sigs (a draft, seen at -05 via search; relayed) | ML-DSA: **RFC 9964** "ML-DSA for JOSE and COSE", Proposed Standard, May 2026, with the new AKP key type (`kty` "AKP" / 7); `priv` is a 32-byte seed | verified (rfc-editor) | JWT: an ML-DSA JWS is about 3.3 KB to 4.6 KB base64-expanded by one third (computed) |
| Software signing | Sigstore: ML-DSA chosen over SLH-DSA for size; Red Hat talk proposes PQ signing of log checkpoints only and keeping artifact signatures classical; Go 1.26 required for ML-DSA tooling; Rekor/Fulcio `--client-signing-algorithms` (relayed: Sigstore blog 2025, Trail of Bits 2026-01-29, OpenSSF slides) | none | no default PQ rollout date found | Go module checksum database, Nix binary cache ed25519 signatures, TUF, minisign/signify: **not found** (no PQ plan located). OpenSSH SSH signatures: see SSH row |

### 2.12 Protecting already-signed history

The standard defence is renewal by hash-based timestamping, not re-signing.
RFC 4998 (Evidence Record Syntax, Aug 2007, verified): hashes of the data
objects are the leaves of a Merkle tree and only the root is timestamped;
before the timestamp's algorithm or certificate weakens, a new Archive
Timestamp covers the old timestamp ("Timestamp Renewal"); if the hash
itself weakens, objects are rehashed and timestamped under a new algorithm
("Hash-Tree Renewal"). Each new timestamp vouches for the previous one, so
proof of existence holds until the latest timestamp fails. The relevance to
a hash-chained log: a classical signature on an entry proves nothing after
quantum forgery is possible, but if the entry's hash was committed in a chain
that was anchored before that time in something whose integrity does not
rest on a quantum-breakable signature (a hash-based or PQ-signed
checkpoint, witnessed by others), the entry's existence and content at that
time is still provable. The anchor itself must be PQ-safe and renewed.
Sigstore's proposal to PQ-sign only transparency-log checkpoints is the
same shape (relayed). My own inference: the chain protects integrity of old
history; it does not make a classical signature on a new record safe.

## 3. The hybrid question

### 3.1 Where hybrid is the consensus

Key exchange. TLS (RFC 10024 is the standard-track mechanism; the pure
draft is Informational and not yet an RFC), SSH (RFC 10042, OpenSSH
default), Signal, iMessage PQ3, WireGuard schemes (Tailscale, Mullvad),
OpenPGP (RFC 9980 has no pure KEM), age (no pure recipient), HPKE and MLS
(hybrid suites first). Reasons recorded in primary sources:

- BSI: the new mechanisms are "not yet trusted to the same extent" and less
  studied for side-channel and implementation security (verified).
- NIST IR 8547: hybrids hedge "against a cryptographic or implementation
  flaw in one of the underlying component algorithms" (verified).
- Signal: the Double Ratchet is strong now; attackers must break both
  layers (verified).
- Implementation bugs happen: KyberSlash, secret-dependent division timings
  in Kyber implementations including the reference code, recovered keys in
  minutes to hours, patched, CHES 2025 best paper (relayed: IACR summary
  pages, eprint 2024/1049). Hybrid does not remove such a bug in the ML-KEM
  half but a break of only one half does not expose the session key.
- New in December 2026: the structured-lattice research (section 1.9).
- Cost is small: about 1.1 KB extra per handshake direction (computed).

### 3.2 Where pure PQ is recommended, and by whom

- NSA CNSA 2.0 (relayed): ML-KEM-1024 and ML-DSA-87, no hybrid required.
- NCSC (verified, Oct 2026): recommends both hybrid and pure TLS choices.
- Pure ML-KEM in TLS: draft-ietf-tls-mlkem-11, the working group chairs
  declared consensus and it is in the RFC Editor queue. D. J. Bernstein
  objected in the working group last call (ending 2025-11-26) and filed
  an IAB complaint on 2026-04-08 arguing there was no consensus and that
  TLS 1.3 mandates elliptic curves (relayed: IETF mail archive thread
  titles and snippets, LWN; I could not read the PDF of the complaint).
  His case, as relayed: hybrids hedge against failure of the new
  assumptions, while the cost is small.
- Pure signatures: OpenSSH uses a composite; DKIM2 uses pure ML-DSA-44
  (verified); MLS offers pure suites; Sigstore picks ML-DSA.
- Against hybrid or composite signatures: NIST says hybrids add
  complexity and are meant to be temporary (verified); NSA's reservations
  (relayed). BSI and ANSSI favour hybrid signatures; BSI is the only one
  whose text I read (verified).
- I found no NCSC statement on hybrid signatures as an interim measure.
  Not found.

### 3.3 Safe combiners

- NIST: concatenate then KDF, per SP 800-56C (Z || T); SP 800-227 covers
  combiners (verified via IR 8547).
- BSI recommends CatKDF and KeyCombine, and warns that context-dependent
  information must be included for the "secure if either is secure"
  property to actually hold (verified).
- TLS RFC 10024 and RFC 9954 concatenate shared secrets and feed the TLS
  key schedule (verified at abstract level; combiner text not read).
- X-Wing: a single named KEM combining ML-KEM-768 and X25519 whose
  security argument relies on the ML-KEM ciphertext hash binding, so no
  ciphertext is hashed in; draft-connolly-cfrg-xwing-kem-11, not an RFC.
  The proof is in the X-Wing paper (training, not re-read).
- draft-irtf-cfrg-hybrid-kems-12 defines four frameworks (UG, UK, CG, CK;
  universal versus C2PRI-assuming combiners) and has "no formal standing".

### 3.4 What a hybrid signature means in practice (RFC 9955, verified)

RFC 9955 "Hybrid Signature Spectrums" (Informational, Jul 2026) does not
use "composite" except to note RFC 9794 uses it for a scheme exposed as one
signature interface. It defines a non-separability spectrum:

1. none: plain concatenation, a component can be stripped undetectably;
2. weak non-separability: artifacts remain in the message or protocol after
   removal of a component;
3. strong non-separability: artifacts in the signature so a stripped
   component fails;
4. strong with simultaneous verification: success only if both verify.

Practical forms:

- Composite: one key, one signature, one OID, verifier cannot accept half
  (RFC 10073, OpenSSH `ssh-mldsa44-ed25519`, OpenPGP RFC 9980). Standard
  libraries do not yet verify them (Go 1.26 has none).
- Dual or parallel: two separate signatures on the same message, both must
  verify (NIST's "dual signature"; BSI's concatenation). Strippable unless
  the verifier or a signed envelope requires both.
- Nested: sign the other signature; gives sequential non-separability at
  cost of order dependence. (RFC 9955 coverage not read in detail.)

## 4. Plain answer for a small Go system

The system signs its own records and release artefacts and runs TLS and
SSH. The numbers are in 1.5. Choices below are my judgment from the
evidence above, not a source's recommendation.

**Key exchange (TLS, SSH, backups): yes, hybrid.**
- TLS: keep the Go default X25519MLKEM768 (RFC 10024). Do not choose a pure
  ML-KEM group. Cost: 1216 bytes up, 1120 down.
- SSH: OpenSSH 10.x default `mlkem768x25519-sha256` (RFC 10042). Keep it;
  the 10.1 and 10.5 warnings will show any peer that is not PQ.
- Files and backups: age native recipients (age v1.4.0) use X-Wing.
- Optional extra hedge: nothing in standard TLS or SSH offers a second PQ
  family today; accept that. Keep agility (algorithm names in every record
  format).

**Own signatures: dual, not pure, not composite, for now.**
- Records (high volume): Ed25519 plus ML-DSA-65, two detached signatures
  over the same canonical bytes, with the record format naming both
  algorithms and the verifier policy requiring both. Cost: 3373 bytes per
  signature (vs 64) and a 1984-byte key pair published once. Pure ML-DSA
  alone is not recommended: the December 2026 lattice research makes a
  single-assumption design unattractive, and BSI, ANSSI and the CIRG all
  point to hybrids.
- Release artefacts and the long-lived anchor key (rare, long-lived): add
  SLH-DSA-128s as a third signature, since its security rests only on the
  hash function and BSI says it may stand alone. Cost: about 7.9 KB extra
  (total about 11.2 KB, computed), SLH-DSA signing is slow but verification
  and rarity make this tolerable. Avoid LMS/XMSS state management unless a
  tool already handles it.
- Why dual and not composite: composite standards exist (RFC 10073,
  OpenPGP, OpenSSH) but Go's stdlib has none, so we would implement the
  combiner ourselves, which is where bugs hide. Two independent signatures
  with a strict both-must-verify policy is simple. Trade-off: strippability
  is a policy matter, so the format must say "both required" in signed
  bytes (RFC 9955 levels 2 or 3, my reading).
- Go: `crypto/mldsa` arrives in Go 1.27 (verified, release notes); our
  toolchain is 1.26 (go.mod:3,5). Before then, a third-party ML-DSA
  library or the build VM's newer toolchain would be required: not
  evaluated here.

**History:** chain the records (hash chain) and anchor checkpoints with a
PQ-safe method (SLH-DSA signature and several witnesses), renewing under
RFC 4998 style as algorithms age. This protects old classical signatures
better than any hybrid signature added later.

**What this does not buy:** hybrids with lattice parts do not protect
against a break of lattices by a quantum attacker; SLH-DSA covers
signatures, but there is no standardised non-lattice KEM yet (HQC is not
final; Classic McEliece is discouraged by BSI for new designs, relayed;
FrodoKEM is not NIST standard, BSI recommends it, verified in TR text).
Watch NIST's response to the December research.

## Not found / unverified

- FIPS 206 initial public draft: not found; NIST CSRC URLs for it returned
  404. FIPS 207 (HQC) draft: not found.
- NSA primary documents (FAQ, CNSA 2.0 algorithms, December 2026 advisory):
  fetch blocked (403); everything about them is relayed.
- ANSSI avis of 2026-12-04, ANSSI PQC FAQ, TLS 1.3 fiche: pages returned
  empty to my fetcher; relayed through press and search summaries.
- Dutch handbook's text on hybrids; EU roadmap's position on hybrids.
- Bernstein's IAB complaint PDF (fetch error) and the chairs' consensus
  call: read only through search snippets of the mail archive and LWN.
- Cloudflare Radar global PQ share (403 and no figure in search results).
- SP 800-227 and SP 800-56C rev 2 body text (I used IR 8547's description).
- Merkle Tree Certificates beyond datatracker header and press (not
  read in full); CA/B Forum PQ ballots, Chrome root program text beyond
  the February 2026 post: not found.
- PQXDH details, MLS amortized or combiner drafts, CMS ML-KEM draft.
- FIDO/CTAP specification text and platform support for ML-DSA
  passkeys; Apple, Google, Microsoft: not found.
- PQ plans for the Go module checksum database, Nix binary cache
  signatures, TUF, minisign, signify: not found.
- Rosenpass external audit: not found. WireGuard v2 announcement: primary
  mailing list post not read.
- X25519/Ed25519 sizes, Falcon native sizes, X-Wing security proof: training.
- Whether Go 1.27 is installed or usable in our build: not checked.
- Any effect of the lattice papers on NIST decisions: NIST had made no
  statement in the sources found.

## Sources

NIST and US government
- https://csrc.nist.gov/projects/post-quantum-cryptography/post-quantum-cryptography-standardization (read 2026-12-09)
- https://csrc.nist.gov/pubs/ir/8547/final and https://nvlpubs.nist.gov/nistpubs/ir/2026/NIST.IR.8547.pdf
- https://csrc.nist.gov/pubs/ir/8547/ipd
- https://csrc.nist.gov/pubs/sp/800/227/final
- https://csrc.nist.gov/news/2026/nist-releases-draft-sp-800-230
- https://csrc.nist.gov/Projects/pqc-dig-sig/round-3-additional-signatures
- https://nvlpubs.nist.gov/nistpubs/FIPS/NIST.FIPS.203.pdf, .204.pdf, .205.pdf
- https://groups.google.com/a/list.nist.gov/g/pqc-forum/c/7z-y5qp-W2Y/m/a11CmUsuBQAJ
- https://qdaycountdown.com/trackers/nist-post-quantum-standards/ (relayed)
- https://media.defense.gov/2022/Sep/07/2003071836/-1/-1/0/CSI_CNSA_2.0_FAQ_.PDF (blocked)
- https://www.entrust.com/blog/2024/05/nsa-announces-update-to-commercial-national-security-algorithm-suite-2-0-and-quantum-computing-faq (relayed)
- https://thequantuminsider.com/2026/12/02/nsa-faster-post-quantum-cryptography-migration/ (relayed)

Europe and UK
- https://www.bsi.bund.de/SharedDocs/Downloads/EN/BSI/Publications/TechGuidelines/TG02102/BSI-TR-02102-1.pdf (version 2026-01, read)
- https://www.lemondeinformatique.fr/cybersecurite-conformite/ia-et-cryptographie-l-anssi-maintient-le-cap-sur-2030 (relayed)
- https://www.solutions-numeriques.com/?p=251932 (relayed)
- https://cyber.gouv.fr/actualites/avis-de-lanssi-sur-avancees-permises-par-lia-et-leur-impact-sur-la-cryptographie/ (empty to fetcher)
- https://digital-strategy.ec.europa.eu/en/library/coordinated-implementation-roadmap-transition-post-quantum-cryptography (relayed)
- https://www.ncsc.gov.uk/guidance/pqc-migration-timelines
- https://www.ncsc.gov.uk/sites/default/files/2026-10/Post-quantum-updates-to-our-TLS-guidance.pdf

December 2026 lattice research
- https://github.com/anthropics/formal-math/blob/main/lattices/README.md
- https://cirg.org/statements/1/
- https://blog.trailofbits.com/2026/12/01/answering-your-questions-about-anthropics-lattice-cryptography-results/
- https://postquantum.com/post-quantum/anthropic-lattice-attack-ml-kem/ (relayed)

IETF
- https://www.rfc-editor.org/rfc/rfc10024 (TLS hybrid groups)
- https://datatracker.ietf.org/doc/draft-ietf-tls-hybrid-design/ (RFC 9954)
- https://datatracker.ietf.org/doc/draft-ietf-tls-mlkem/
- https://datatracker.ietf.org/doc/draft-ietf-lamps-pq-composite-sigs/ (RFC 10073)
- https://www.rfc-editor.org/rfc/rfc9881 and https://datatracker.ietf.org/doc/draft-ietf-lamps-x509-slhdsa/ (RFC 9909)
- https://datatracker.ietf.org/doc/html/draft-ietf-lamps-fn-dsa-certificates
- https://datatracker.ietf.org/doc/draft-ietf-plants-merkle-tree-certs/
- https://datatracker.ietf.org/doc/draft-ietf-sshm-mlkem-hybrid-kex/ (RFC 10042)
- https://datatracker.ietf.org/doc/draft-ietf-hpke-pq/
- https://datatracker.ietf.org/doc/draft-connolly-cfrg-xwing-kem/
- https://datatracker.ietf.org/doc/draft-irtf-cfrg-hybrid-kems/
- https://datatracker.ietf.org/doc/draft-ietf-mls-pq-ciphersuites/
- https://www.rfc-editor.org/rfc/rfc9964 (ML-DSA in JOSE and COSE)
- https://www.rfc-editor.org/rfc/rfc9980 (OpenPGP PQC)
- https://datatracker.ietf.org/doc/draft-ietf-lamps-cms-ml-dsa/ (RFC 9882)
- https://datatracker.ietf.org/doc/draft-ietf-dkim-dkim2-spec/
- https://www.rfc-editor.org/rfc/rfc9955 (hybrid signature spectrums)
- https://datatracker.ietf.org/doc/rfc4998/ (evidence record syntax)
- https://mailarchive.ietf.org/arch/msg/tls/8TeM11tngC_aME8bbfbMtbHM4fA/ and https://cr.yp.to/2026/20260408-non-hybrid.pdf (relayed)
- https://lwn.net/Articles/1048978/ (relayed)

Implementations and deployments
- https://www.openssh.org/releasenotes.html (read 2026-12-09)
- https://github.com/FiloSottile/age/releases and https://github.com/C2SP/C2SP/blob/main/age.md
- https://go.dev/doc/go1.26 and https://go.dev/doc/go1.27
- https://signal.org/blog/spqr/
- https://security.apple.com/blog/imessage-pq3/
- https://tailscale.com/blog/pqc-key-exchange
- https://github.com/rosenpass/rosenpass/releases
- https://mullvad.net/blog/quantum-resistant-tunnels-are-now-the-default-on-desktop (relayed)
- https://www.notebookcheck.com/WireGuard-Entwickler-untersucht-VPN-Protokoll-mit-Post-Quanten-Kryptografie.1467091.0.html (relayed)
- https://blog.google/security/cultivating-a-robust-and-efficient-quantum-safe-https/
- https://letsencrypt.org/2026/06/03/pq-certs.html
- https://blog.cloudflare.com/pq-ca-with-mtcs/ and InfoQ 2026/11 report (relayed)
- https://blog.sigstore.dev/post-quantum-2025/ and https://blog.trailofbits.com/2026/01/29/building-cryptographic-agility-into-sigstore/ (relayed)
- https://eprint.iacr.org/2024/1049 (KyberSlash, relayed)
- https://bugzilla.mozilla.org/show_bug.cgi?id=2064183 and https://1password.com/blog/post-quantum-passkeys (relayed)
