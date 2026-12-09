# Appendix F: decisions for the owner

Read 2026-12-09. Each has its options and a conservative default: what the
program does if the owner says nothing. A default never authorises a build;
it says which way the design leans. The same list is in the draft goal file
as D1 to D14. Steps E1 to E13 are in [appendix E](appendix-e-plan.md).

## The four that decide the rest

**D1. Which threat do we plan for?**
The public record supports a future quantum computer (T1). A classical
weakening of 256-bit curves (T2) is the reading of serious people and is
unconfirmed. [A]
- Options: T1 only (signatures can wait years); T2 as if true (signatures
  are urgent now); both, ordered so that nothing done for T2 is wasted
  under T1.
- Default: **both.** Key exchange first because it is free and closes the
  recorded-traffic exposure under either; then our own signatures, not
  deferred. Re-read the news monthly; the claim file settles on it.

**D2. Hybrid?** (the owner: "i think we should use a hybrid system?")
- Options: hybrid; pure post-quantum; stay classical until vendors move.
- Default: **yes, hybrid, everywhere we choose the algorithm.** Key
  exchange: a curve with ML-KEM, never ML-KEM alone. Our own signatures:
  two signatures, Ed25519 with ML-DSA, both required. Long-lived roots,
  release signatures and tape anchors: a third, hash-based signature
  (SLH-DSA), because the last two weeks weakened confidence in curves and,
  slightly, in lattices, and a hash-based signature rests on neither.
  Pure post-quantum is what the NSA specifies for national security
  systems; every other body read, and every protocol we use, ships hybrid
  first. [C, section 3]

**D3. Which strength?**
What the protocols ship is ML-KEM-768 with X25519. The NSA and the review
group's statement on the lattice papers say use the highest level
(ML-KEM-1024, ML-DSA-87). [A; C, 1.3, 1.9]
- Options: 768 and ML-DSA-65 everywhere; the highest level everywhere;
  split by how long the thing lives.
- Default: **split.** Transport takes what the protocol negotiates (768).
  Things that are rare and long-lived and whose size does not matter (the
  escrow wrap, the trust root, release signatures, tape anchors) take the
  highest level the standard library offers, with P-384 as the classical
  half where a choice exists. High-volume live signatures take ML-DSA-65.
  Every format names its algorithm, so a level can be raised later.

**D4. A post-quantum signature on every record, or anchors over the
chain?**
- Options: dual-sign every receipt (about 3.4 KB each against 64 bytes, on
  a table that is already about 28 GiB); keep per-record Ed25519 and sign
  the tape's head periodically with post-quantum signatures; both.
- Default: **anchors.** One signature over a head commits to all earlier
  events, and it is the only measure that also protects history already
  signed. Per-record signatures gain an algorithm identifier and stay
  small. [C, 2.12; B2, finding 6]

## Libraries and versions

**D5. Where does ML-DSA come from?**
- Options: bump Go to 1.27 (standard library `crypto/mldsa`); a standalone
  package by the same maintainer, which has no tagged release; Cloudflare
  CIRCL, which calls itself experimental; liboqs, which needs cgo and
  says it is not for production. [D]
- Default: **Go 1.27, as its own change, and no third-party cryptography.**
  ML-KEM and hybrid HPKE are already in the standard library at our pinned
  Go, so the escrow step does not wait on the bump.

**D6. The seam tunnel.**
- Options: a static preshared key, rotated on a schedule; Rosenpass (a
  fresh key every two minutes; no third-party audit found, runs as root);
  replace the tunnel with something that negotiates a hybrid itself.
- Default: **a static preshared key now**; Rosenpass and a replacement are
  not adopted. [B1, row 4; D, section 13]

## Refusing the old

**D7. Do we refuse classical-only peers?**
- Options: refuse on SSH and at the edge; refuse on SSH only; refuse
  nowhere and measure.
- Default: **SSH yes** (we control every client; checked against the CI
  runner first), **the edge no** (a browser or a reader's old phone that
  cannot offer hybrid would be turned away from a public newspaper); log
  the share of classical handshakes so the cost of refusing is known.

**D8. The edge certificate key to P-384 now?**
- Options: now; wait for the new certificate type in 2027.
- Default: **now.** One line; reversible.

**D9. The phone's minimum OS.**
Post-quantum TLS and Apple's post-quantum primitives start at OS 26; the
app's floor is iOS 18 and Android's is unset. The app is not launched. [D]
- Options: keep the floors; raise them for every app; raise them only for
  the chat app, whose promise is hybrid post-quantum encryption.
- Default: **raise for the chat app, keep for Autoradio**, and say in
  Autoradio's privacy text that the transport is post-quantum only on a
  current OS.

## History and old keys

**D10. After the escrow wrap is hybrid, do we rotate the data keys?**
- Options: re-wrap and rotate the host escrow key only; also rotate every
  computer's data key and re-seal its data (the only thing that defeats a
  copied classical wrap; a large, risky change on a 50 GiB store).
- Default: **re-wrap and rotate the escrow key only**; rotate data keys
  only on evidence that a wrap left our hosts.

**D11. Hybrid SSH host and user keys now, or when the key type is the
default on both hosts?**
- Default: **added beside the Ed25519 keys once both hosts run a release
  that carries the type**; the Ed25519 keys are removed only after a
  deploy has been seen to succeed on the new ones.

## Things the inventory found that are not post-quantum questions

**D12. Releases are not signed by us, and the disks are not encrypted.**
Guest and package releases are content-addressed with no signature of
ours; the hosts' disks and swap are plain. Neither is a quantum problem.
[B1, row 18; B2, 3.7]
- Options: fold both into this program; record them as their own problems;
  leave them.
- Default: **signed releases join this program (E13), because a new
  signature should be born hybrid; disk encryption is recorded as its own
  problem and left out.**

## Mike and messaging

**D13. Mike's own migration.**
- Options: now, in step with Choir; after Choir's formats settle; only
  the chat.
- Default: **after Choir's formats settle**, reusing them; the probe (E1)
  covers Mike's transport now.

**D14. The chat's cryptography** (decided in the chat program; listed here
because this program supplies the evidence). [M]
- Options: MLS with a hybrid suite, one Rust engine built for the web
  view, Swift and Kotlin, with the Go computer running the same engine
  beside it; Signal's library (AGPL, unsupported outside Signal, no Go);
  a simple per-message hybrid HPKE design (native everywhere, but a custom
  protocol with no forward secrecy unless built).
- Default: **MLS with the hybrid suite, signatures classical until the
  post-quantum suites are registered**, and three conditions whatever the
  protocol: the cryptography ships inside the signed app, not from the
  server at launch (today the mobile shell loads its code from the server);
  a hosted agent's keys are held by its host, and the product says so; a
  lawyer reads the export position before the App Store submission.
  The suite's draft is at the IESG with an open objection and no registered
  code points, so stored data carries a suite identifier and a version.
