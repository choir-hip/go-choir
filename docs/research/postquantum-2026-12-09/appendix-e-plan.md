# Appendix E: the plan, ordered by risk and cost

Read 2026-12-09. The lead's synthesis of appendices A to D and M. Nothing

> Lead's note, 2026-12-09: E6 as first written waited on the key type's status; settled: it is on by default only from OpenSSH 10.6, so E6 needs both servers on 10.6 or later, and keys made earlier are made again.
here is built. A fact about our code or hosts cites the appendix that read
it; "observed" means the lead saw it on 2026-12-09 with a read-only command.

## 1. Two threats, not one

The plan is ordered for both, because the public record does not yet say
which holds.

- **T1, the quantum computer (later).** A machine that runs Shor breaks
  RSA and every elliptic curve. Key exchange recorded today is opened then
  (harvest now, decrypt later). A signature is forged only once the machine
  exists. Published estimates for a 256-bit curve run from about 10,000 to
  500,000 physical qubits on hardware nobody has built. [A, item 5]
- **T2, a classical weakening of 256-bit curves (possibly now, for a
  state).** The reading by Valsorda, Mozilla and press reports of the NSA
  advisory of 2026-12-02 and of the two labs' statement of 2026-12-05.
  **Unconfirmed**: no primary source names the algorithm or the cost. If it
  holds, X25519, P-256 and Ed25519 are weaker than believed without any
  quantum computer, and a signature is no longer "later". [A, items 2, 3]

What each threat does to a hybrid: a hybrid key exchange (X25519 with
ML-KEM-768) stays safe under T1 and T2 as long as ML-KEM stands. A dual
signature (Ed25519 with ML-DSA) stays unforgeable as long as ML-DSA stands.
The lattice papers of 2026-11-30 are a theoretical quantum result that
reviewers say does not touch the deployed parameter sizes; they are the
reason a long-lived root should also carry a hash-based signature, which
rests on neither curves nor lattices. [A, item 1; C, 1.9 and section 4]

## 2. What is already post-quantum, with no work

| Surface | State | Evidence |
| --- | --- | --- |
| SSH from the developer Mac to both servers | hybrid key exchange `mlkem768x25519-sha256` negotiated | **observed** (`ssh -v`), both servers |
| Public TLS at the edge | hybrid `X25519MLKEM768` negotiated when the client offers it; a client offering only X25519 is still accepted | **observed** (`openssl s_client -groups`, OpenSSL 4.1) |
| Outbound TLS from our Go services (model providers, the mail vendor, Jev) | offers the hybrid group by default: Go 1.26, and no `tls.Config` or `CurvePreferences` in non-test code | [D, section 2; B1, row 23]. What each provider answers is **not observed** |
| restic to the second server | inside that SSH session; the repository cipher is symmetric (AES-256) | [B1, rows 13 to 15] |
| Everything symmetric and hashed | 256-bit keys and SHA-256 throughout: the tape's chain, content addresses, snapshot sealing (XChaCha20-Poly1305), HMACs, stored token hashes | [B2, sections 4, 5]. One size note: TLS at the edge chose `TLS_AES_128_GCM_SHA256` in the observed handshake |

Not post-quantum, and inside our own control:

| Surface | State | Evidence |
| --- | --- | --- |
| The WireGuard tunnel between the two servers | Curve25519 only, no preshared key; carries database replication (no TLS of its own) and the relay | [B1, rows 4, 8]. The tunnel has been up since 2026-12-05 (`docs/current-architecture.md`, the home seam row) |
| The custodian key escrow and realization key delivery | each computer's data key wrapped under a long-lived host X25519 key | [B2, findings 2, 3] |
| Every signature of our own | Ed25519, with no algorithm identifier in any signed format | [B2, finding 5, section 3.8] |
| SSH host and user keys | Ed25519 (and one RSA host key) | **observed**; [B1, rows 10 to 13] |
| The edge certificate's own key | ECDSA P-256 (the CA keys above it are P-384) | **observed** |

Outside our control: the public certificate authority, passkeys, DKIM at
the mail vendor, each provider's TLS endpoint, GitHub, the Nix binary cache,
Apple's and Google's platforms.

## 3. The steps

Classes are the contract's. "Seats" is the review the class requires.
Nothing below is authorised by this document; each is a station of the
draft goal file and waits for the owner.

### Free or nearly free (configuration, version, proof)

| Step | What | Class | Why this order |
| --- | --- | --- | --- |
| E1 | **A probe that proves the table in section 2**, rerunnable: the negotiated group at the edge, the key exchange on each server's SSH, the group each configured provider endpoint answers a Go 1.26 client with, whether the seam has a preshared key. Run by an agent other than its author. | yellow | Everything after it is measured against it. It also turns "offers hybrid" into "negotiates hybrid" for the outbound calls, which nobody has seen. |
| E2 | **A preshared key on the seam tunnel.** WireGuard's own post-quantum measure: a 256-bit symmetric key mixed into the handshake, provisioned to both hosts over the (hybrid) SSH channel, rotated on a schedule. A mismatch cuts the seam, so the change is applied to both ends in one planned step with the old configuration kept for rollback. | red (the seam carries tape appends through the relay and the moves of computers): two seats | The only harvest-now-decrypt-later gap that is in our own configuration and on a public network path. Four days of traffic are exposed so far. |
| E3 | **The edge certificate key off P-256** (Caddy `key_type p384`). | orange, one seat | One line. Chrome's 2027-03-15 date does not hit us (the CA keys in our chain are P-384), but the leaf is the last 256-bit curve in the chain. |
| E4 | **sshd accepts only hybrid key exchange** (`mlkem768x25519-sha256`, `sntrup761x25519-sha512`), after E1 shows what the CI runner's client offers. | orange with a lockout risk: one seat, and a second session held open during the change | Removes the classical fallback where we control every client. |
| E5 | **Go 1.27** (toolchain bump). Brings `crypto/mldsa`, and ML-DSA in `crypto/x509` and `crypto/tls`. Two issues about ML-DSA in TLS and middleboxes were filed against 1.27 and were **not read**. | orange, one seat, the whole suite on CI | Every signature step below needs ML-DSA from the standard library; the alternatives are third-party code that calls itself experimental. [D, sections 2, 3] |
| E6 | **The second server to an OpenSSH that has the hybrid key type** (it runs 10.3; the other runs 10.5), then hybrid `ssh-mldsa44-ed25519` host and user keys added beside the Ed25519 ones. | orange | Under T2 the Ed25519 host and deploy keys are the way in. Waits on the reference page settling the key type's exact status per release. |

### Needs design (our own formats)

| Step | What | Class | Notes |
| --- | --- | --- | --- |
| E7 | **Separate the key roles first.** The store service's Ed25519 seed also derives bearer tokens by HMAC and is used as an HMAC key elsewhere. Give each role its own key before any algorithm changes. | red (credentials every guest holds) | Otherwise changing the signature algorithm changes every derived bearer. [B2, finding 7] |
| E8 | **An algorithm identifier in every signed and sealed format of ours**: receipts (version 2), capability bearers, credential envelopes, relay, forward and instruction signatures, the manifest attestation, the escrow wrap. Verifiers learn the new shape before any signer writes it: old guest releases refuse an unknown receipt shape, so the order is verifier, ring walk, then signer. | red (tape and evidence), two seats | No behaviour change in what is signed with what; this is the agility everything later depends on. Mike's export manifest already carries one. [B2, 3.8] |
| E9 | **The escrow wrap and realization delivery to a hybrid KEM** from the standard library's `crypto/hpke` (available at our pinned Go). A new wrap version; every stored wrap re-wrapped; the host escrow key rotated. | red, two seats | The one place our own public-key encryption protects stored data. A wrap is stored, not sent on a public path, so the exposure needs a copy of the host's data first; it is behind E2 for that reason. Wraps already copied into backups stay classical: see section 5. |
| E10 | **A post-quantum anchor on the tape, not a post-quantum signature per record.** The tape is a SHA-256 chain, so one signature over a head commits to every earlier event. A periodic anchor record signs the head with Ed25519, ML-DSA and a hash-based signature (SLH-DSA), and the witness machine (defined, not deployed) is the natural second holder. Per-append receipts stay Ed25519, with an identifier (E8). | red (tape and evidence), two seats | A dual signature is about 3.4 KB against 64 bytes; the receipt table is already about 28 GiB. An anchor per interval costs kilobytes a day; a dual signature per append would multiply the table. It is also the only thing that protects history already signed. [C, 2.12 and section 4; system map section 3] |
| E11 | **Dual signatures (Ed25519 with ML-DSA) on the live seams**: relay, forward, instruction, the owner-act receipt, the access token. Both must verify; the requirement is in the signed bytes. | red (auth and session; vmctl) | Live-only signatures: forgery needs an attacker present at the time. Under T2 that is now; under T1 it is later. |
| E12 | **The compiled-in platform trust root gains a post-quantum key**, under the "reviewed overlap policy" the code already demands for rotation, and the verifier key pin learns a second key. | red, two seats | The root of every receipt. Hash-based signature here, since it is rare and long-lived. |
| E13 | **Signed releases.** Guest releases, package releases and the security epoch are content-addressed and not signed by us today. A release manifest signature (three algorithms, as E10) is new design, not a migration. | red | Not a post-quantum regression: it is a gap the inventory found. Listed so "everything" is honest. [B2, 3.7] |

### Waits on vendors

| What | Waits on | What we can do meanwhile |
| --- | --- | --- |
| The public certificate chain | Merkle Tree Certificates: Chrome "very early next year", Let's Encrypt and Cloudflare in 2027 [A, item 4] | E3; keep Caddy current so the new certificate type arrives with an update |
| Passkeys | No post-quantum WebAuthn algorithm in any platform found [C; D]. A passkey today is almost always P-256 | Nothing in our code. Short sessions; no weaker fallback added |
| DKIM and mail transport | The mail vendor; a DKIM successor draft with ML-DSA exists [C] | Nothing; mail leaves through the vendor's HTTPS API, which our side offers hybrid to |
| Each model provider's TLS endpoint | The provider | E1 measures it; a provider that answers classical-only is named in the report |
| The phone's TLS | Apple: post-quantum TLS starts at OS 26; our floor is iOS 18. Android: unset floor [D, section 10] | A decision on the floor (F) |
| GitHub, the Nix binary cache, the App Store, Intel's attestation keys (Mike) | each vendor | Named; nothing to do |

## 4. Mike

Lighter inventory [B2, section 7; M, section 0]: sign-in tokens are
symmetric (HS256), which a quantum computer does not break at that size;
export manifests are signed with Ed25519 and already carry an algorithm
field; it verifies Intel TDX quotes (P-256, Intel's choice) and Ed25519
receipts from attested gateways; no end-to-end encryption, no database
encryption, no post-quantum primitive. Where its TLS ends was not read.

Its steps follow Choir's: the transport is whatever fronts it (to be
probed as in E1); its manifest signature takes a second algorithm the way
E11 does, more easily, because the field is already there. Its largest
post-quantum item is not a migration at all: it is the group chat, which is
new design and is appendix M and the chat program's report.

## 5. What cannot be fixed

- **Traffic already recorded under classical-only key exchange.** For the
  seam that is from 2026-12-05 to the day E2 lands. For anything that ever
  ran before its hybrid default (an older Go, an older OpenSSH, a client
  that did not offer hybrid) it is whatever was recorded then; no log says
  how much.
- **Copies of classical escrow wraps already outside the host** (the backup
  on the second server). Re-wrapping does not reach a copy. Only rotating
  each computer's data key and re-sealing its data would, which is a far
  larger change; the default in F is not to do it without evidence of a
  breach.
- **Signatures by other parties** over things we keep (a CA's, a vendor's).

## 6. What "everything" can honestly mean, by date

These are proposals for the owner, not commitments; each depends on a
ruling in F.

- **By 2026-12-31:** every key exchange on a network path we configure is
  hybrid, proved by the probe (E1 to E4). That is the whole of
  harvest-now-decrypt-later that is ours to close.
- **By 2027-01-31:** Go 1.27 (E5); key roles separated and algorithm
  identifiers in every format (E7, E8); the escrow hybrid (E9).
- **By 2027-03-31:** the tape anchored with post-quantum signatures (E10),
  dual signatures on the live seams and the trust root (E11, E12), hybrid
  SSH keys (E6).
- **Not by any date of ours:** the public certificate, passkeys, DKIM,
  providers' endpoints, the phone on an OS older than 26.

So "everything" in the owner's sentence is, honestly: every key exchange we
configure by the end of December; everything we sign or seal ourselves by
the end of March; and a named list of five things that are someone else's
to move, re-read each month.
