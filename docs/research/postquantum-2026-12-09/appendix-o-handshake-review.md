# Appendix O: a design review of the experimental hybrid handshake for Matrix

Read 2026-12-09. Written by the lead of the post-quantum program, who did
not write the code under review. Asked by the chat program through the
interface.

What was read: the chat program's write-up (lane `chat-protocol-research`
at `6163cf96e`,
`docs/research/chat-protocol-2026-12-09/appendix-s-hybrid-handshake-experiment.md`)
and the experiment's source (one Rust file of about 400 lines in scratch:
the handshake, a browser surface, four tests; its manifest pins
`vodozemac` 0.12.0 and `ml-kem` 0.3.7 with only the `getrandom` feature).
Primary sources read today, through a fetch tool that summarises: Signal's
PQXDH specification (revision 3), the `ml-kem` crate's README, its docs
page and its tests directory, and the abstract of the formal analysis of
PQXDH (Bhargavan, Jacomme, Kiefer and Schmidt, USENIX Security 2024).

What this is not: an audit. Nothing was run, no proof was attempted, the
Matrix library's new low-level entry points were not read, and one person's
reading of 164 lines finds what it finds and no more. The review is of the
design; a line-by-line review of the code comes with an audit.

## The verdict

**The design is sound in shape and is still an experiment.** None of the
three departures from PQXDH is a flaw; two are Matrix's own structure and
one is handled more strongly than PQXDH requires. It does not need to
match PQXDH exactly, and cannot. What it lacks is everything that makes a
handshake more than code that round-trips: a written specification, checks
that fail closed inside the library instead of in the caller's script, an
analysis of this variant, vectors, and an audited KEM.

## The construction, as written

The initiator computes three X25519 agreements in Olm's order (own
identity with the responder's one-time key; own fresh base key with the
responder's identity key; base key with one-time key), encapsulates to the
responder's ML-KEM-768 prekey, and derives 64 bytes with HKDF-SHA-256:
salt of 32 zero bytes; input `0xFF`x32, the three agreements, the KEM
secret; info of the algorithm name, a zero byte, both Curve25519 identity
keys, the base key, the one-time key, SHA-256 of the KEM public key and
SHA-256 of the KEM ciphertext. The halves seed an ordinary Olm session
(root key, chain key). The responder recomputes the KEM public key from
its own seed, derives the same, and accepts only if the first Olm message
decrypts; only then is the one-time key removed.

## The three departures

**1. Three agreements where PQXDH has four: sound; it is Olm.**
PQXDH's four are with a medium-lived signed prekey (three of them) and an
optional one-time prekey (the fourth). Olm has no medium-lived prekey: its
signed one-time key plays both parts, so the three agreements here are
PQXDH's first three with the one-time key in the signed prekey's place.
PQXDH's own formula drops the fourth when no one-time prekey is offered
(**verified**, section 3.3). Nothing is lost while one-time keys last.
What is lost when they run out is Olm's existing weakness, not a new one:
a fallback key is reused, so the first message can be replayed and forward
secrecy for it waits on the ratchet. PQXDH says the same of its own
no-one-time-key case (**verified**, section 4.2). The same now applies to
the ML-KEM prekey: a last-resort one must exist, signed, and the replay
rule for it must be written.

**2. Prekeys signed by the device's Ed25519 key, not by the identity key
with XEdDSA: sound, on one condition that the code does not yet enforce.**
Signal has one identity key, so it signs with it. A Matrix device has two
keys, and its signed device-key object binds them; one-time keys are
signed by the Ed25519 one. Signing the ML-KEM prekey the same way is the
right fit. The condition: the initiator must check, as one step that fails
closed, that the Ed25519 key which signed the ML-KEM prekey is the key in
the same verified device object as the Curve25519 identity key used in the
second agreement. Today `create_outbound` takes a bare public key and the
signature is checked by the driving script. And the signed bytes must name
what the key is: PQXDH requires the encodings of a curve key and a KEM key
to be disjoint (**verified**, section 2.1), so that a signature on one can
never be offered as a signature on the other. The lengths differ here (32
bytes against 1,184), so no confusion is practical, but the signed object
should carry the key algorithm, the user and the device. Authentication
stays classical, exactly as in PQXDH, which says of itself "Authentication
in PQXDH is not quantum-secure" (**verified**).

**3. The KEM ciphertext beside the message, bound only through the key
derivation: sound, and stronger than the specification asks.** A changed
or substituted ciphertext gives a different KEM secret (ML-KEM rejects
implicitly) and a different info string, so the derived keys differ and
the first message's authentication fails; the test for a flipped byte
shows it. Being inside or beside the message adds nothing once the hash of
the ciphertext is in the derivation. On re-encapsulation: PQXDH's section
4.12 describes an attacker re-using a KEM secret against another key and
says a KEM that puts its public key into the secret is not affected, and
that otherwise the public key goes into the first message's associated
data (**verified**; the specification says it of Kyber, and that ML-KEM
keeps the property and rejects implicitly is from the standard as the
lead recalls it, not re-read today). ML-KEM does bind its public key, and this design also
hashes the public key into the derivation, taken on the responder's side
from its own seed and not from the wire. That is the binding the formal
analysis found PQXDH's proof needed of the KEM (**verified**, abstract:
"an additional binding property"), supplied twice. Key-compromise
impersonation is unchanged from Olm and from PQXDH: someone holding the
responder's identity secret can pose to the responder as anyone; the KEM,
which anyone can encapsulate to, neither helps nor hurts.

## What else the reading found

- **What is bound, and what is not.** Both Curve25519 identity keys are in
  the derivation, which stock Olm does not do (the Olm specification as
  the lead recalls it; not re-read today). Not bound: the Ed25519
  device keys, the user and device identifiers, and the identifier of the
  ML-KEM prekey used. Adding them costs nothing and closes any question of
  a session being attributed to the wrong device.
- **Domain separation** is present (the algorithm name leads the info
  string; the salt and the `0xFF` prefix follow PQXDH, **verified**
  section 2.2). The name is a private `x.` name; the specification should
  fix it and its version.
- **The combiner.** Concatenating the secrets and extracting with HKDF,
  with the ciphertext and public key in the context, is the form PQXDH
  uses and the form the German and US guidance describe (appendix C,
  3.3). No objection.
- **Secrets are not wiped.** The crate's `zeroize` feature is off (the
  manifest enables only `getrandom`), and the input buffer, the output and
  the agreements are ordinary memory. The ML-KEM seeds sit in a plain map
  with no storage design: how they are kept, pickled and deleted after use
  is unwritten, and deletion after use is what gives the one-time prekey
  its meaning.
- **Downgrade.** With no classical fallback, a home that hides the hybrid
  algorithm or withholds prekeys can only stop a message, not weaken it.
  That holds only while the rule holds everywhere, including key
  re-requests and forwarded room keys, which the experiment did not
  exercise.
- **The ratchet after the handshake is classical**, as stated. Recorded
  traffic is protected because every later key descends from the hybrid
  root; recovery after a compromise is not post-quantum.
- **Whether an encapsulation key is validated on parsing** (the standard's
  input check) was not confirmed: the crate's constructor returns an
  error "if the key failed validation during decoding" (**verified**), but
  the check itself was not read.

## The ML-KEM crate

`ml-kem` 0.3.7, RustCrypto, Apache-2.0 or MIT, "as described in FIPS 203
(final)". Its README says: "The implementation contained in this crate has
never been independently audited!" and "USE AT YOUR OWN RISK!"
(**verified**, README and docs page). The README makes no constant-time
claim; the repository has a directory named for constant-time checking
whose contents were not read. No audit was found.

Vectors exist and were not run by the experiment. The crate's own tests
directory holds NIST's key-generation and encapsulation/decapsulation
vector files and test files named for the accumulated vectors and for
Wycheproof (**verified**, directory listing; not opened). Two independent
oracles are at hand: the Go standard library's `crypto/mlkem`, which was in
scope of the 2025 audit of Go's cryptography (appendix D) and which the Go
participant will need anyway, and a formally verified implementation
(libcrux, appendix M). A seed giving the same public key in both, and a
ciphertext from one opening in the other, is a day's test.

## Required changes, ranked

1. **A written specification of the handshake**, to the level of PQXDH's:
   keys and their lifetimes, exact signed bytes, the derivation, the
   messages, the last-resort prekey and replay, what is stored and when it
   is deleted. The code is then checked against the page, and the Go side
   is written from the page.
2. **Signature and binding checks inside the handshake's interface,
   failing closed**: a signed prekey object and a verified device object
   go in; a bare key cannot.
3. **Bind the rest**: Ed25519 device keys, user and device identifiers and
   the prekey identifier into the derivation; the key algorithm into the
   signed prekey.
4. **An analysis of this variant.** The published models of PQXDH are the
   starting point; the change is one signed prekey fewer and a second
   signing key. Until someone has done it, the claim is "shaped like a
   protocol that has proofs", not "proved".
5. **Vectors and a second implementation**: the standard's vectors run in
   our build; known-answer vectors for the whole handshake; the cross-test
   against Go's `crypto/mlkem`.
6. **The KEM's standing**: an audited or formally verified ML-KEM in place
   of, or checked against, an unaudited one; constant-time evidence for
   the build that ships, the browser build included.
7. **Secret hygiene and storage**: wiping on; the seeds' storage, backup
   exclusion and deletion specified.
8. **The cases the experiment skipped**: the last-resort prekey, exhausted
   one-time keys, re-requested and forwarded room keys, several devices, a
   failed first message.
9. **An independent audit** of the specification and the code, as the
   ruling in appendix N already requires before any product text says
   "post-quantum".

## What must be true before this is more than an experiment

Items 1 to 5 done and written down; item 6 answered; and item 9
commissioned with a named auditor. Before that it is evidence that the
approach fits Matrix's library without a fork, which it shows well, and
nothing more.

This does not change the ruling in [appendix N](appendix-n-matrix-hybrid.md):
acceptable only as an interim with a named exit. It strengthens one of its
premises (no fork of the crypto library is needed; standard ML-KEM-768 was
used) and leaves the others as they were (signatures, the key backup, the
audit, the work in the SDK's crypto layer).

## Not found / not read

- The Matrix library's 0.12.0 low-level entry points and what its authors
  say a caller must guarantee when using them.
- The body of the formal analysis paper (abstract only), so the
  re-encapsulation and key-confusion findings are cited from Signal's
  specification, which describes them.
- The crate's validation code, its constant-time checks, its vector files'
  contents, any advisory against it.
- Any published analysis of a three-agreement Olm handshake with a KEM.
- The experiment's driving script and browser surface beyond the handshake
  functions; the write-up's table says what they did.

## Sources

Read 2026-12-09.

- https://signal.org/docs/specifications/pqxdh/ (revision 3)
- https://www.usenix.org/conference/usenixsecurity24/presentation/bhargavan
- https://github.com/RustCrypto/KEMs/tree/master/ml-kem and its `tests`
  directory; https://docs.rs/ml-kem/0.3.7/ml_kem/
- The chat program's appendix S and the experiment's source, as named above.
