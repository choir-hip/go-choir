# A hybrid session set-up for Olm: X25519 with ML-KEM-768 (specification, revision 2, 2026-12-09)

Standing: undecided | kind: wanted | settled-by: the post-quantum program's second design review of this page, then an independent audit of this page and of code written to it

This page specifies how two Matrix devices agree the first keys of an
Olm session using three X25519 agreements and one ML-KEM-768
encapsulation, so that a recorded exchange stays secret from an
attacker who later has a quantum computer. It is written to be checked
by an auditor and to be implemented a second time from the page alone.

**What this is and is not.** It is the specification the post-quantum
program asked for in its review of the first experiment (its appendix
O, items 1 to 3). Experimental code written to this page exists in
scratch and its tests ran ([appendix U](../research/chat-protocol-2026-12-09/appendix-u-handshake-groundwork-run.md));
nothing here is built into a product, reviewed line by line, or
audited. The argument for the design, and what is only assumed, is in
[appendix T](../research/chat-protocol-2026-12-09/appendix-t-handshake-analysis.md).
The words MUST, MUST NOT and MAY are used as in RFC 2119.

Revision 1 was the first experiment
([appendix S](../research/chat-protocol-2026-12-09/appendix-s-hybrid-handshake-experiment.md)).
Revision 2 differs in the key derivation, so the two do not
interoperate and carry different names.

## 1. Goals

1. **Secrecy against a recorded exchange.** The session's first keys
   are secret unless the attacker can break both X25519 and ML-KEM-768.
2. **Nothing weaker than Olm.** Against an attacker without a quantum
   computer, every property of Olm's own set-up is kept.
3. **Fail closed.** No input reaches a secret computation before every
   check on it has passed; no failure leaves a half-made session or
   spends a key; there is no path to a session without ML-KEM.
4. **Everything named is bound.** Who is talking, with which keys,
   under which algorithm and which prekey, is fixed into the keys.

Not goals. Authentication is classical (Ed25519 and X25519): an
attacker with a quantum computer at the time of the exchange can
impersonate a device. The ratchet after the set-up is Olm's, classical;
recovery after a compromise is not post-quantum. Megolm is unchanged.
Whether a device's Ed25519 key belongs to the person it claims is
decided before this protocol, by the client's device store
(cross-signing, verification), and is an input here.

## 2. Primitives, notation, identifiers

| Name | Meaning |
| --- | --- |
| `X25519(k, P)` | RFC 7748. An all-zero result MUST be rejected |
| ML-KEM-768 | FIPS 203 (August 2024). Encapsulation key 1,184 bytes, ciphertext 1,088 bytes, shared secret 32 bytes, key-generation seed 64 bytes (`d ‖ z`) |
| `HKDF` | RFC 5869 with SHA-256 |
| `SHA256` | FIPS 180-4 |
| Ed25519 | RFC 8032, as Matrix signs JSON |
| `‖` | concatenation of byte strings |
| `LP(x)` | the length of `x` in bytes as two bytes, big-endian, then `x`. `x` MUST be shorter than 65,536 bytes |
| base64 | unpadded standard base64, as in Matrix |
| canonical JSON | Matrix canonical JSON (appendices of the Matrix specification) |

| Identifier | Value | Where it appears |
| --- | --- | --- |
| session algorithm | `x.olm-mlkem768.v2` | the device's `algorithms` list; `algorithm` of every key message; every stored session |
| prekey algorithm | `x.mlkem768` | the name of an ML-KEM prekey in upload and claim; inside the signed prekey; in the key derivation |
| derivation label | `x.olm-mlkem768.v2 root and chain` (32 bytes of ASCII) | first field of the key derivation's `info` |
| room cipher | `m.megolm.v1.aes-sha2` | unchanged |

These are experimental names. Names for use outside an experiment are
to be assigned in the form Matrix asks for unstable identifiers, and
any change to sections 4, 6, 7 or 8 takes a new session algorithm and a
new label. The Olm session that results uses Olm's message version 4
(the full 32-byte HMAC-SHA-256 tag), never version 3 (the tag truncated
to 8 bytes).

## 3. Keys

Each device holds:

| Key | Kind | Life | Published as |
| --- | --- | --- | --- |
| `IK` identity key | X25519 | the device's life | `curve25519:<device id>` in the device object |
| `SK` signing key | Ed25519 | the device's life | `ed25519:<device id>` in the device object |
| `OTK` one-time keys | X25519 | one exchange | `signed_curve25519:<id>` in `one_time_keys`, as Matrix today |
| `FBK` fallback key | X25519 | until replaced | `signed_curve25519:<id>` in `fallback_keys`, as Matrix today |
| `PQOTK` one-time ML-KEM prekeys | ML-KEM-768 | one exchange | `x.mlkem768:<id>` in `one_time_keys` |
| `PQLR` last-resort ML-KEM prekey | ML-KEM-768 | until replaced | `x.mlkem768:<id>` in `fallback_keys`, with `"fallback": true` |

The initiator also makes, for one exchange: a base key `EK` (X25519),
the 32 bytes of encapsulation randomness, and Olm's first ratchet key.

An ML-KEM prekey's secret is its 64-byte seed. An implementation MUST
generate the seed from the system's cryptographic random source, MUST
store the seed and never an expanded decapsulation key, and MUST NOT
import a decapsulation key from anywhere else. A prekey id is a string
of at most 64 bytes, unique among the device's ML-KEM prekeys for the
device's life.

## 4. Signed objects

All three are JSON objects signed as Matrix signs JSON: the signature
is Ed25519 over the canonical JSON of the object with its `signatures`
and `unsigned` members removed, and is stored at
`signatures[<user id>]["ed25519:<device id>"]` in base64.

**4.1 Device object.** Matrix's `device_keys`, unchanged, signed by the
device's own `SK`. Its `algorithms` list contains
`x.olm-mlkem768.v2`.

**4.2 Curve25519 one-time key and fallback key.** Matrix's
`signed_curve25519` object, unchanged: `{"key": <base64>}` and, for a
fallback key, `"fallback": true`; signed by `SK`.

**4.3 ML-KEM prekey.** A new object, signed by `SK`:

```json
{
  "algorithm": "x.mlkem768",
  "user_id": "<the device's user id>",
  "device_id": "<the device's id>",
  "key_id": "<the prekey id>",
  "key": "<base64 of the 1,184-byte encapsulation key>",
  "fallback": true
}
```

`fallback` is present, and true, only on a last-resort prekey. The
object is published under the name `x.mlkem768:<key_id>`. Because the
signed bytes name the algorithm, the user, the device and the id, a
signature made for one purpose cannot be offered for another: a signed
Curve25519 key has no `algorithm` member and fails 6.3, and a prekey
signed for one device or id fails for any other.

## 5. Publishing and claiming

A device uploads its objects with Matrix's key upload: one-time
Curve25519 keys and one-time ML-KEM prekeys in `one_time_keys`, the
Curve25519 fallback key and the last-resort ML-KEM prekey in
`fallback_keys`. It keeps a supply of both one-time kinds and replaces
both reusable keys periodically and soon after either has been used.

An initiator claims one `signed_curve25519` key and one `x.mlkem768`
prekey for the target device with Matrix's key claim. A home that has
run out of one-time keys of a kind returns the device's reusable key of
that kind, as Matrix does for fallback keys today.

The home is not trusted for any of this. It can refuse, withhold or
repeat keys; by section 6 it cannot substitute them.

## 6. The initiator

Inputs: the initiator's own user id, device id, `IK_A` and `SK_A`; the
target's user id `U_B` and device id `D_B`; the target's device object
taken from the initiator's device store; the claimed Curve25519 object;
the claimed ML-KEM prekey object and the id `kid` it was returned
under.

An implementation's interface MUST take these objects whole. It MUST
NOT offer a way to start this handshake from bare public keys.

The initiator performs these steps in order and stops at the first
that fails, with no session and nothing sent:

1. The device object's `user_id` equals `U_B` and its `device_id`
   equals `D_B`.
2. Its `algorithms` contains `x.olm-mlkem768.v2`. If not, the device
   cannot be sent to: there is no fallback (section 12).
3. `SK_B` is its `keys["ed25519:" + D_B]` and `IK_B` its
   `keys["curve25519:" + D_B]`; both decode as keys.
4. The device object's signature by `SK_B` verifies.
5. The Curve25519 object's signature by the same `SK_B` verifies;
   `OTK_B` is its `key`.
6. The ML-KEM prekey object's signature by the same `SK_B` verifies.
7. Its `algorithm` is `x.mlkem768`; its `user_id` is `U_B`; its
   `device_id` is `D_B`; its `key_id` is `kid`; `fallback`, if present,
   is a boolean. `LR` is 1 if `fallback` is true, else 0.
8. Its `key` decodes to exactly 1,184 bytes, `PQPK_B`, and passes the
   encapsulation-key check of FIPS 203 section 7.2 (the modulus
   check).
9. Generate `EK_A`. Compute `DH1 = X25519(IK_A, OTK_B)`,
   `DH2 = X25519(EK_A, IK_B)`, `DH3 = X25519(EK_A, OTK_B)`; none is
   all-zero.
10. `(CT, SS) = ML-KEM-768.Encaps(PQPK_B)` with fresh randomness.
11. Derive the root key and chain key (section 7) with the initiator as
    party A and the target as party B.
12. Start an Olm session as its creator from that root key and chain
    key with a fresh ratchet key, with session keys
    (`IK_A`, `EK_A`, `OTK_B`), and erase `DH1`, `DH2`, `DH3`, `SS`, the
    encapsulation randomness and the derivation's input and output.

Steps 1 to 4 say the object is coherent, not that `SK_B` is the right
key for the person: the caller MUST pass only a device object its
device store holds for `(U_B, D_B)`, and the store's own rules decide
whether that device may be sent to at all.

## 7. The key derivation

```
ikm  = 0xFF × 32 ‖ DH1 ‖ DH2 ‖ DH3 ‖ SS
salt = 0x00 × 32
info = LP("x.olm-mlkem768.v2 root and chain")
     ‖ LP(U_A) ‖ LP(D_A) ‖ IK_A ‖ SK_A
     ‖ LP(U_B) ‖ LP(D_B) ‖ IK_B ‖ SK_B
     ‖ EK_A ‖ OTK_B
     ‖ LP("x.mlkem768") ‖ LP(kid) ‖ LR
     ‖ SHA256(PQPK_B) ‖ SHA256(CT)

out  = HKDF(salt, ikm, info, 64 bytes)
root key  = out[0:32]
chain key = out[32:64]
```

`U_A`, `D_A`, `U_B`, `D_B` and `kid` are the UTF-8 bytes of the
strings. `IK`, `SK`, `EK_A` and `OTK_B` are the 32-byte public keys.
`LR` is one byte, 0 or 1. Party A is always the initiator. Every field
is either of fixed length or behind `LP`, so two different lists of
values never give the same `info`.

The root key and chain key take the places of the two halves of Olm's
`HKDF(0, S, "OLM_ROOT", 64)`. Everything after is Olm, unchanged.

## 8. What is sent

The first message, and every message until the initiator has decrypted
a reply, is an Olm pre-key message (Olm's own format, carrying `OTK_B`,
`EK_A`, `IK_A` and the inner message), sent as a to-device event of
type `m.room.encrypted` with content:

```json
{
  "algorithm": "x.olm-mlkem768.v2",
  "sender_key": "<IK_A, base64>",
  "ciphertext": { "<IK_B, base64>": { "type": 0, "body": "<pre-key message, base64>" } },
  "x.kem": { "key_id": "<kid>", "ciphertext": "<CT, base64>" }
}
```

`x.kem` accompanies every pre-key message of the session and is absent
from normal messages (`"type": 1`). Neither `kid` nor `CT` is covered
by Olm's message tag; both are fixed by the key derivation, so changing
either makes the first message fail (section 10).

The plaintext of every message is Matrix's Olm payload, with its
`sender`, `recipient`, `recipient_keys.ed25519` and `keys.ed25519`
members, and the receiver MUST check them as Matrix requires today.
They now repeat what the derivation already binds.

## 9. The responder

Inputs: the responder's own user id, device id, account and ML-KEM
prekey store; the event's sender `U_A`; its `sender_key`; the pre-key
message; `kid` and `CT` from `x.kem`.

If the content's `algorithm` is not `x.olm-mlkem768.v2`, or `x.kem` is
missing on a pre-key message, this protocol does not apply and no
session is made by it. If the pre-key message belongs to a session the
responder already holds (same session id), it is decrypted by that
session and this section is not run.

Otherwise, in order, stopping at the first failure with no session and
nothing changed:

1. Find in the device store the device of user `U_A` whose Curve25519
   key is `sender_key`, and run steps 1 to 4 of section 6 on its device
   object (with `U_A` and its device id `D_A`).
2. The pre-key message's identity key equals that device's `IK_A`.
3. `CT` is exactly 1,088 bytes.
4. The store holds a prekey secret with id `kid`. `LR` is 1 if that
   prekey was made as a last-resort prekey, else 0: the responder's
   own record decides, not the message.
5. If the store's replay record for `kid` contains
   `SHA256(EK_A ‖ CT)`, refuse (section 11).
6. The account holds the secret of the pre-key message's one-time key
   `OTK_B` (a one-time key, or the current or previous fallback key).
7. `DH1 = X25519(OTK_B, IK_A)`, `DH2 = X25519(IK_B, EK_A)`,
   `DH3 = X25519(OTK_B, EK_A)`; none is all-zero.
8. `SS = ML-KEM-768.Decaps(seed(kid), CT)`. `PQPK_B` is recomputed from
   the seed; it is never taken from the message.
9. Derive the root key and chain key (section 7).
10. Build the receiving Olm session from them, the session keys of the
    pre-key message and its ratchet key, and decrypt the inner message.
    If its tag does not verify, fail.
11. Only now: delete the one-time key `OTK_B` if it was a one-time key;
    if `LR` is 0, erase the prekey secret `kid`; if `LR` is 1, add
    `SHA256(EK_A ‖ CT)` to the replay record for `kid`. Erase the
    secrets as in 6.12. Store the session with its record (section 13).

## 10. Failure

| Failure | Where | Result |
| --- | --- | --- |
| Device object names another user or device | 6.1 | refused, nothing sent |
| Device does not list the algorithm | 6.2 | refused; no classical session is made in its place |
| Any signature fails, or is by another key | 6.4 to 6.6 | refused |
| Prekey object's algorithm, user, device or id differs | 6.7 | refused |
| Encapsulation key of the wrong length or failing the modulus check | 6.8 | refused |
| An all-zero X25519 result | 6.9, 9.7 | refused |
| Pre-key message's identity key is not the device's | 9.2 | refused, nothing spent |
| `CT` of the wrong length; unknown `kid`; unknown one-time key | 9.3, 9.4, 9.6 | refused, nothing spent |
| `CT`, `kid`, or any bound value altered; a wrong party on either side | 9.10 | the tag fails; refused, nothing spent |
| A repeat of an accepted first message | 9.4, 9.5, 9.6 | refused |

ML-KEM decapsulation does not report failure (FIPS 203 rejects
implicitly, returning a pseudorandom secret), so an altered `CT`
surfaces only at 9.10; an implementation MUST NOT branch on anything
that distinguishes the two cases before that step. A responder MUST NOT
answer a failed first message in a way that tells the sender which
step failed. Refusing never falls back to another algorithm. A sender
who cannot reach a device with this protocol MAY tell it so in the
clear with Matrix's `m.room_key.withheld`.

## 11. Replay, and the last-resort prekey

With a one-time Curve25519 key or a one-time ML-KEM prekey, a first
message can be accepted once: step 9.11 deletes what 9.4 or 9.6 needs.

When the home has run out of both kinds, the initiator is given the
fallback key and the last-resort prekey, and both stay with the
responder. Then:

- **Replay record.** The responder MUST keep, for each last-resort
  prekey it holds, the set of `SHA256(EK_A ‖ CT)` of the exchanges it
  has accepted under it, and refuse a repeat (9.5). The record lives
  and dies with the prekey's secret. It MUST be stored with the same
  durability as the account: a device restored from an older copy of
  its store loses the record and can be replayed to.
- **Retirement.** A last-resort prekey MUST be replaced when it has
  been used and otherwise periodically; the device keeps the previous
  one for a bounded time for exchanges already in flight, then erases
  its seed and its record. A device holds at most two.
- **What is weaker meanwhile.** While a last-resort prekey lives, its
  seed can decapsulate every exchange made under it. An attacker who
  later takes the seed from the device and can also break X25519 reads
  those first keys. A one-time prekey's seed is gone after one use.
  This is the same exposure PQXDH states for its last-resort prekey.
- **The flag is bound.** `LR` is in the derivation from the signed
  object on one side and the responder's own record on the other, so
  the two cannot disagree about which kind was used.

## 12. No classical fallback

A device that implements this protocol:

- MUST NOT send a room key, or any other secret, in an
  `m.olm.v1.curve25519-aes-sha2` session, and MUST NOT accept one from
  such a session;
- MUST apply the same rule wherever a room key travels between
  devices: the first sharing, a re-request, and a forwarded key;
- MUST NOT upload room keys to a server-side key backup protected only
  by a classical key agreement.

A home that hides the algorithm from a device list, or withholds
prekeys, can therefore stop a message and cannot weaken it. A stock
Matrix client in the same room receives no key and cannot read the
room.

## 13. What is stored, and when it is erased

| Thing | Stored | Erased |
| --- | --- | --- |
| One-time ML-KEM prekey: id, 64-byte seed | with the Olm account, under the same at-rest encryption; never in a backup that leaves the device | at 9.11 of the exchange that uses it |
| Last-resort ML-KEM prekey: id, seed, replay record | the same | on retirement (section 11) |
| Encapsulation randomness, `SS`, `DH1` to `DH3`, the derivation's input and output | never | before the handshake function returns, success or failure |
| The session | Olm's own pickle, plus a record: session algorithm, `kid`, `LR`, the peer's user id, device id, `IK` and `SK` | with the session |

A session's record lets a client show, and an auditor check, under
which algorithm every stored session was made. A stored session with no
record is not a session of this protocol.

## 14. Test vectors

Implementations are checked three ways, all of which were run
([appendix U](../research/chat-protocol-2026-12-09/appendix-u-handshake-groundwork-run.md)):
the standard's ML-KEM-768 vectors against the KEM in the build that
ships; vectors for sections 6 to 9 computed from raw secrets; and a
second implementation written from this page. A vector gives, in hex
except the ids, every secret input and every derived value:

```text
# inputs
initiator_user_id = @alice1:a.example
initiator_device_id = ADEVICE1
responder_user_id = @bob1:b.example
responder_device_id = BDEVICE1
initiator_identity_secret = 06a6e6b6cf8a87c7560284d77d1b6159b27eb5323913fbd37d61781f6b01d405
initiator_ed25519_public = d5039cbb4c05c402a5e57322b2abb5c9a5144d4e96ab43fef609c51fb61297c7
responder_identity_secret = 1c2a29cadf5c6d4c4a12b16bbeb8d02473020efbcddab453bd5a9b8246e0ab54
responder_ed25519_public = 9cd56bb1a3f6f49d7619e74f15b4af9805a589338df9dd1d759f81352a10a531
base_secret = 20f4475b6f1b6cec915a4efcd4645f473f84cd6e2e0d2369b4a240f7cc6c791f
one_time_secret = 40c0bc4eb7c05d416ab6ba66e4b10e6048b89112eef8af5e784b8a6b2009143f
kem_seed =
  024f959868bef9c8c1c4548f91bcf044b04d08b4c0686ce5e949a00bedb044ac
  e4bc4bbd098c5853a59e3fc13f3b7bcd34f8a75dbff7b01fbea70f07dedb477b
kem_m = 0e44b125df3326b68b4f6fe1337eff324e24fd15b32aad554ee56591fdf10271
kem_key_id = AAAAAAAAAA1
kem_last_resort = true
# derived
initiator_identity_public = 636f1db668c9a78a39aa94d5015e1b22bab6b94be5d76a02c9b0829983366b48
responder_identity_public = 53f38d5fac314b7b2676385c5d9dbe3505d0ea4f8693205cec7d93274aa0d218
base_public = cedcdab14441534ea1487cb4d75556665483e6b3988c3a8208994e88fdfafb06
one_time_public = 4b75966cfcaf49fabdb86703a78bff06d8ca288ad5ce45d26cf42f0387cdfc40
kem_public_sha256 = f2a5299edeb6cc34b340a169e5e40272cda8c9f30d242a35714e0478fe2cb4aa
kem_ciphertext_sha256 = 7b7ddceed11c64495a2469ae05825d6cf9179307d2f4f1a0128a5f1ee2206f85
kem_shared_secret = 118e6a57f4069db82b1bedbf4ddc2289cb10b31ba5386a8e4ddae3ee749038f8
dh1 = 361a1016bd30d781f26d4954146176008127009f8d1fde46fda49bacaf3a325f
dh2 = 799599a433412d25d56f165c2bc9e7d87207707e2c4e1f3a7469bfe4b6eeac2d
dh3 = 2be27acf3628023f4825ae17c86766bb484ce7748587290351047a2ce0200500
context =
  0020782e6f6c6d2d6d6c6b656d3736382e763220726f6f7420616e6420636861
  696e001140616c696365313a612e6578616d706c650008414445564943453163
  6f1db668c9a78a39aa94d5015e1b22bab6b94be5d76a02c9b0829983366b48d5
  039cbb4c05c402a5e57322b2abb5c9a5144d4e96ab43fef609c51fb61297c700
  0f40626f62313a622e6578616d706c650008424445564943453153f38d5fac31
  4b7b2676385c5d9dbe3505d0ea4f8693205cec7d93274aa0d2189cd56bb1a3f6
  f49d7619e74f15b4af9805a589338df9dd1d759f81352a10a531cedcdab14441
  534ea1487cb4d75556665483e6b3988c3a8208994e88fdfafb064b75966cfcaf
  49fabdb86703a78bff06d8ca288ad5ce45d26cf42f0387cdfc40000a782e6d6c
  6b656d373638000b414141414141414141413101f2a5299edeb6cc34b340a169
  e5e40272cda8c9f30d242a35714e0478fe2cb4aa7b7ddceed11c64495a2469ae
  05825d6cf9179307d2f4f1a0128a5f1ee2206f85
root_key = 75968317f31640b6ac7de75304ac1bdf20f1293f22c11f254502646348aa444c
chain_key = 8c3694d6f09ac2e05ee4b3d1fe101e4cb9ec778f2b37e8faeac978b384b77ffd
```

`kem_m` is the 32 bytes of encapsulation randomness (`m` of FIPS 203's
`ML-KEM.Encaps_internal`); `kem_seed` is `d ‖ z`. The `*_ed25519_public`
values in vectors are arbitrary 32-byte strings: the derivation treats
them as bytes. The Rust and the Go implementation each produced eight
such vectors and each recomputed the other's.

## 15. Where the experiment's code is short of this page

- Section 13's session record and the durable storage of seeds and of
  the replay record are specified here and not built: the experiment
  keeps them in memory.
- Section 12's rules for re-requested and forwarded room keys and for
  key backup are not exercised: the experiment shares a room key once.
- Retirement of a last-resort prekey after a bounded time is a
  function to call, with no timer.
- Erasure uses the libraries' zeroing where they offer it; the X25519
  results are zeroed by the library on drop and were not inspected.
- The device store and its trust decision are outside the experiment:
  its script passes objects it fetched and the handshake checks their
  coherence.
