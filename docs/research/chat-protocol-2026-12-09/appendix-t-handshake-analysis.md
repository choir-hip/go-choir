# T. The hybrid handshake against PQXDH and Olm: what is argued, what is assumed (the lead, 2026-12-09)

The post-quantum program's review of the first experiment (its appendix
O, item 4) asked for an analysis of this variant. This is a short one.
It is an argument by comparison with two protocols that have been
studied, written by the person who wrote the experiment's code. It is
not a proof, not a formal model, and not an independent review. The
protocol is in
[the specification](../../design/hybrid-olm-handshake-spec-2026-12-09.md);
section numbers below are its own.

Each claim is marked **argued** (a reason is given here that a reader
can check), **inherited** (it is a property of Olm, of X25519, of
ML-KEM or of HKDF, taken from their own specifications or analyses),
or **assumed** (nobody has shown it for this protocol).

## The two facts the reviewer had from recollection, re-read

Both were re-read from the standards on 2026-12-09 by a researcher who
quoted them; the quotations are below, and the lead read the Rust
crate's check itself.

**1. ML-KEM puts the encapsulation key into the shared secret, and
rejects implicitly.** FIPS 203 (final, August 2024), Algorithm 17
`ML-KEM.Encaps_internal`, line 1: `(K, r) ← G(m ‖ H(ek))`, with the
text "H is applied to ek, and the result is concatenated with m and
then hashed using G." Algorithm 18 `ML-KEM.Decaps_internal`, lines 7 to
10: `K̄ ← J(z ‖ c)` and "if c ≠ c′ then K′ ← K̄", with the text "the
algorithm performs an 'implicit rejection'" and "returning the value of
the flag as an output in any form is not permitted." So the fact holds.
Two things the recollection did not carry:

- On success the secret depends on `m` and the key, and **not directly
  on the ciphertext**. The ciphertext is bound to the secret only for
  an honest key holder.
- Section 7.2 requires the encapsulation key to be checked before use
  (length, then the modulus check), and says the check "does not
  guarantee that ek is a properly produced output of ML-KEM.KeyGen".
  Section 7.3's ciphertext check is a length check only.

The published results on binding (read as abstracts and an IETF draft
only; the papers' bodies could not be fetched): ML-KEM binds the secret
to the key and to the ciphertext when the attacker cannot manipulate
the decapsulation key, and does not when the attacker can supply a
malformed expanded decapsulation key (Schmieg, ePrint 2024/523,
abstract; the CFRG draft on ML-KEM security considerations, which adds
"This is not a threat to normal uses of ML-KEM as a key exchange").

**2. Stock Olm puts no public value into its key derivation.** Olm's
specification: `S = ECDH(I_A, E_B) ‖ ECDH(E_A, I_B) ‖ ECDH(E_A, E_B)`
and `R_0 ‖ C_{0,0} = HKDF(0, S, "OLM_ROOT", 64)`. The salt is zero, the
info is a constant, the input is the three agreements. So the fact
holds. The specification then says: "To avoid unknown key-share
attacks, the application must include identifying data for the sending
and receiving user in the plain-text of (at least) the pre-key
messages." Olm leaves identity binding to the application; Matrix does
it in the payload.

A third thing was read that bears on the design: **PQXDH does not put
public values into its derivation either.** Its info is a constant
string of parameter names; the two identity keys go into the associated
data of the first message, and "If pqkem does not incorporate PQPK_B
into the ciphertext, Alice must also append EncodeKEM(PQPK_B) to AD"
(section 3.3, with 4.12). This protocol reaches the same end by
another route (the derivation), because Olm's message tag covers only
the message bytes and has no associated data to extend.

## What differs from each parent

| | Olm | PQXDH | This protocol |
| --- | --- | --- | --- |
| X25519 agreements | 3: identity with one-time key, base with identity, base with one-time key | 3 with a medium-lived signed prekey, a 4th with a one-time prekey if there is one | Olm's 3 |
| KEM | none | one encapsulation to a signed one-time or last-resort prekey | the same, ML-KEM-768 |
| Who signs prekeys | the device's Ed25519 key | the identity key, with XEdDSA | the device's Ed25519 key |
| Derivation input | the agreements | `0xFF`×32, the agreements, the KEM secret | PQXDH's |
| Derivation info | `"OLM_ROOT"` | a constant naming the parameters | a label, both parties' user ids, device ids, both keys of each, the base key, the one-time key, the prekey algorithm, id and kind, hashes of the KEM key and ciphertext |
| Identity binding | in the payload, by the application | identity keys in the first message's associated data | in the derivation, and still in the payload |
| KEM key binding | none | by the KEM itself, or in associated data | by the KEM itself and in the derivation |
| First message | Olm | an AEAD of the caller's choice | Olm, full 32-byte tag |

## The claims

**C1. A recorded exchange stays secret unless both X25519 and
ML-KEM-768 fall. Argued, on inherited parts.** The derivation's input
holds the three agreements and the KEM secret; HKDF's extraction gives
a uniform key if any one part is unknown to the attacker and the hash
behaves as a random oracle, or under the standard dual-PRF style
assumption on HMAC that analyses of this combiner use. That is the
argument of PQXDH's combiner, which this copies byte for byte in its
input. **Assumed:** that HKDF-SHA-256 is a sound combiner when the
unknown part is the last 32 bytes of a 160-byte input. PQXDH makes the
same assumption; its formal analysis (Bhargavan, Jacomme, Kiefer and
Schmidt, USENIX Security 2024) was read by the reviewer as an abstract
only, and not at all by the lead.

**C2. Against a classical attacker it is no weaker than Olm. Argued.**
The three agreements are Olm's, computed the same way; they enter the
derivation whole. Adding an input and an info string to HKDF cannot
make the output easier to compute for someone who lacks the
agreements. Everything after the derivation is Olm's code, unchanged.
What changed around it: the message tag is the full 32 bytes where
stock Matrix truncates to 8, which only strengthens.

**C3. One signed prekey fewer than PQXDH loses nothing while one-time
keys last. Argued, by the reviewer and checked here.** PQXDH's fourth
agreement exists because its first three use a medium-lived key. Olm's
three use a one-time key throughout, so they already have what the
fourth adds. When one-time keys run out, Olm uses a fallback key that
is reused, which is PQXDH without its fourth agreement. **Inherited:**
the weakness of that case (C7).

**C4. A second signing key is sound if the device object is trusted.
Argued.** PQXDH has one key that both signs and agrees. A Matrix
device has two, bound by the device object that the Ed25519 key signs
over the Curve25519 key. Steps 6.1 to 6.6 require one Ed25519 key to
have signed the device object, the Curve25519 one-time key and the
ML-KEM prekey; an attacker who cannot forge under that key cannot
supply any of the three. **Assumed, and outside the protocol:** that
the Ed25519 key in the initiator's device store is the peer's. That is
Matrix's device verification, the same assumption every Olm session
makes today. **Not claimed:** authentication against a quantum
attacker; Ed25519 and X25519 are classical, as PQXDH says of itself.

**C5. A prekey signature cannot be reused for another purpose.
Argued.** The signed bytes of an ML-KEM prekey name its algorithm, its
user, its device and its id (4.3), and the initiator checks all four
(6.7). A signed Curve25519 key has no `algorithm` member and is
refused. The reverse, an ML-KEM object offered as a Curve25519 key,
fails because its `key` is not 32 bytes. Tests exercise each. PQXDH
asks for disjoint encodings of the two key kinds; here the kinds are
separated by a named member inside the signed bytes. **Assumed:** that
no other Matrix feature has the device sign an attacker-chosen JSON
object that could be shaped like 4.3. Matrix devices do sign other
JSON (their own keys, cross-signing); none carries an attacker-chosen
`algorithm` and 1,184-byte `key`, as far as was read, and this was not
checked exhaustively.

**C6. Both sides must agree on who they are, on every key, on the
prekey and on its kind, or the first message fails. Argued.** Section
7's info holds each of those values, of fixed length or
length-prefixed, so different values give a different info. With a
different info HKDF's output is unrelated, and Olm's tag on the first
message fails (9.10). Tests change each value in turn. This closes
three things at once: the unknown key-share that Olm leaves to the
application; attribution of a session to another device that has the
same Curve25519 key; and the re-encapsulation attack of PQXDH's
section 4.12, since the hash of the responder's ML-KEM key is bound
and the responder computes it from its own seed. **Assumed:** SHA-256
is collision resistant, for the two hashed fields.

**C7. A first message is accepted once. Argued for one-time keys;
argued under a storage condition for the last-resort case.** With a
one-time key of either kind, acceptance deletes a secret that a second
acceptance needs (9.11). With both reusable keys, the responder's
replay record refuses the same base key and ciphertext (9.5); a tested
property. **Condition:** the record must be as durable as the keys. A
device restored from an old copy of its store forgets it. Stock Matrix
has no such record and says of fallback keys that sessions "could be
vulnerable to replay attacks"; PQXDH says of its own case "it may be
replayed to Bob and he will accept it". So this is stronger than both
while the condition holds, and equal to them when it does not.

**C8. The ciphertext beside the message cannot be changed. Argued.**
Changing it changes its hash in the info (C6), and in any case changes
the decapsulated secret, which by implicit rejection becomes a value
the attacker cannot predict. Either alone makes the tag fail. The
binding does not rest on ML-KEM binding its own ciphertext, which on
the success path it does not do directly (fact 1).

**C9. The KEM's known binding gap does not apply. Argued.** The gap
needs a malformed expanded decapsulation key. Section 3 has the
responder generate a 64-byte seed and store only that; there is no
import. A responder attacking its own session is not a case anyone
needs protected. And C6 binds the key and ciphertext outside the KEM
regardless.

**C10. A home cannot weaken a session, only stop it. Argued, for the
handshake; assumed for the rest of the client.** Every key the home
serves is signed and checked; the algorithm is taken from the signed
device object; a device without it is refused (6.2). **Assumed:** that
the client applies section 12 everywhere a room key moves
(re-requests, forwarded keys, backup). The experiment shares a key
once and does not exercise those paths.

**C11. Forward secrecy of the first keys. Inherited, with one new
term.** As in Olm, the one-time Curve25519 secret is deleted on use.
The new term is the ML-KEM seed: one-time seeds are erased on use; a
last-resort seed lives until retired and can decapsulate every
exchange made under it (section 11), the exposure PQXDH states for its
own last-resort prekey.

**C12. Key-compromise impersonation is unchanged. Inherited.** Someone
holding the responder's identity secret can pose to the responder as
anyone, in Olm and in PQXDH; a KEM that anyone can encapsulate to does
not change it.

## Not claimed, and not done

- No symbolic or computational model of this protocol exists. The
  nearest are the published models of PQXDH, which differ in the
  number of agreements, the signer and where values are bound; nobody
  has adapted them.
- Deniability was not considered. Olm's is weak in practice in Matrix
  because devices sign so much; binding the Ed25519 keys into the
  derivation adds no signature and was not analysed further.
- Side channels: the ML-KEM implementation is unaudited and nothing is
  known about its timing inside a browser's WebAssembly engine
  ([appendix U](appendix-u-handshake-groundwork-run.md)).
- Canonical JSON is a parsing surface in front of every signature
  check. The experiment's canonicaliser is small and was tested on one
  example; differences between implementations of canonical JSON are a
  known class of Matrix bug and were not studied.
- The analysis papers on PQXDH and on KEM binding were read as
  abstracts only.
- The same person wrote the specification, the code, the second
  implementation and this page.
