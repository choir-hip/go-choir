# S. The hybrid handshake on Matrix's crypto library, in its web build: an experiment that ran (the lead, 2026-12-09)

The second deciding experiment named in
[appendix R](appendix-r-rerank-and-experiment.md): does a hybrid
handshake fit Matrix's own crypto library, in the build a browser
runs, and does it carry a real room key between two federated homes.
It does, and it needed no change to the library at all. Run by the
lead in scratch in about one agent-hour. Both homeservers, the browser
and the page server were stopped afterwards and checked. Nothing was
deployed, no account was made, nothing was published, and the chat
app's repository was not touched. This is an experiment: the code has
had no review and no audit, and nothing here is a claim that it is
secure.

This page describes revision 1. The owner then ruled "Cheap groundwork
only"; revision 2 has a [specification](../../design/hybrid-olm-handshake-spec-2026-12-09.md),
an [analysis](appendix-t-handshake-analysis.md) and a
[run with vectors and a cross-test](appendix-u-handshake-groundwork-run.md),
and its key derivation and names differ from what is listed below.

## The answer

- **Size of the change to the crypto library: zero lines.** Release
  0.12.0 of the library (2026-12-02) added, behind its `low-level-api`
  feature, exactly the openings this needs: the account's identity
  secret and its one-time secrets for "a caller-run handshake (a Noise
  handshake, a hybrid post-quantum KEM)", and a session built on either
  side from a root key and a chain key agreed outside. The handshake is
  a separate crate that depends on the published library unchanged:
  164 lines for the handshake, 174 for the browser surface, 65 of
  tests. So there is no fork to keep.
- **Algorithm: standard ML-KEM-768 (FIPS 203) with X25519.** Nothing
  forced Kyber-1024. The KEM is the RustCrypto `ml-kem` crate, 0.3.7.
- **No classical fallback, shown.** The sender gives a room key only to
  a device that lists the hybrid algorithm. A stock client in the same
  room received no key and could not read the message.
- **The algorithm is recorded**: in the device's published list, in
  every key message, and inside the key derivation.
- **libsignal could not be the oracle for this.** Its JavaScript
  package makes only Kyber-1024 prekeys, and its key derivation and
  message format are its own, so no two transcripts can be compared
  bit for bit. The oracle used was the stock Matrix crypto build as
  the failing reader, and negative tests.
- **What stays to do is not in the crypto library** but in the layer
  above it that real clients use (the Matrix SDK's crypto crate), which
  this experiment went round by hand.

## What ran

**Set-up.** The two Synapse 1.143.0 homeservers of appendix R,
unchanged, federating over self-signed TLS on loopback. The handshake
crate, built for `wasm32-unknown-unknown` with Rust 1.99.1 and bound
with wasm-bindgen 0.2.130 for Node and for a browser: 510 KB of
WebAssembly, the Matrix library included. Three clients: Alice on the
first home, Bob and Carol on the second. Alice and Bob use the
handshake build. Carol is stock.

The same script ran three ways, with the same result each time:

1. under Node, with the Node binding;
2. in a browser page (headless Chromium 159), with the browser binding,
   the page talking to both homeservers itself;
3. under Node, with Carol's keys and decryption done by the published,
   unmodified Matrix crypto web build (`matrix-sdk-crypto-wasm` 19.1.0,
   which reports crypto version 0.20.0).

| Step | Seen |
| --- | --- |
| Alice and Bob each upload device keys listing `x.olm.v1.curve25519-mlkem768-aes-sha2`, one signed Olm one-time key and one signed ML-KEM-768 prekey | accepted; the server counts `"signed_curve25519":1, "x.mlkem768":1`; upload body 2,486 bytes |
| Carol uploads stock device keys (in run 3, from the stock build: 50 one-time keys, the two stock algorithms) | accepted |
| Alice creates a room with Matrix's encryption turned on and invites both; they join from the other home | joined |
| Alice queries both devices across the federation and checks the signature on each | verified |
| For Bob: Alice claims both prekeys across the federation, checks both signatures, runs the handshake, and sends a real Megolm session key in an `m.room_key` payload as a to-device message | sent: 4,457 bytes; ML-KEM ciphertext 1,088 bytes, public key 1,184 |
| For Carol | "device does not offer" the algorithm; no key sent |
| Alice sends a room message encrypted with that Megolm session, as an ordinary `m.room.encrypted` event | accepted by the home |
| Bob's own key message, given to the library's ordinary Olm path with Bob's own keys | fails: "The message that was used to establish the Session couldn't be decrypted" |
| Bob, hybrid path | session id equals Alice's; the Megolm session id matches the room event; the room message decrypts to what Alice wrote |
| Bob replies over the same session, across the federation | arrives as a normal (not pre-key) message; Alice decrypts it, so the ratchet turned |
| Carol, stock (run 3) | sees the room event; zero to-device events; given Bob's key message as well, the stock build returns an unable-to-decrypt record; `decryptRoomEvent` fails: "Can't find the room key to decrypt the event" |
| The same key message replayed at Bob | refused: the ML-KEM prekey is spent |

The crate's own tests, run natively, passed (4 of 4): the round trip
and a ratchet turn; stock Olm cannot open the first message; a changed
ML-KEM ciphertext or a wrong seed fails and does not burn the one-time
key; changing only the KEM secret changes the derived keys.

## The handshake, as built

Olm's three X25519 agreements (identity with one-time key, base key
with identity, base key with one-time key), plus one ML-KEM-768
encapsulation to the receiver's signed prekey. The four secrets go
through HKDF-SHA-256 in PQXDH's order, behind PQXDH's 32 bytes of
`0xFF`. The info string is the algorithm name followed by both identity
keys, the base key, the one-time key, and hashes of the ML-KEM public
key and ciphertext, so every public value of the exchange is bound into
the keys. The output is a root key and a chain key, handed to the
library, which runs its ordinary double ratchet from there with its
full 32-byte message authentication.

**Where it is not PQXDH, to be judged by the post-quantum program
before anything is built on it:**

- Prekeys are signed with the device's Ed25519 key, as Matrix signs
  one-time keys, not with XEdDSA under the identity key.
- There is no separate signed prekey beside the one-time key: Olm has
  three agreements where PQXDH has four.
- The ML-KEM ciphertext travels beside the pre-key message in the event
  (`x.kem`), not inside it: Olm's message format has no place for it.
  It is bound only through the key derivation.
- The ratchet after the handshake is classical, as in PQXDH. Megolm is
  symmetric and unchanged.
- No known-answer vectors were run against the ML-KEM crate, and
  whether that crate has been audited was not checked.

## What this proves, and what it does not

**Proves.** The handshake half of option 1 is a contained addition: no
fork of the crypto library, a browser build that works in a browser,
stock homeservers carrying two prekey kinds and the key message across
a federation, a real Megolm key and a real encrypted room event. And
the island is real: an unmodified Matrix crypto build in the same room
cannot read the message.

**Does not prove.**

- A real client. The Matrix SDK's crypto layer (the state machine that
  tracks devices, claims keys, shares room keys, stores sessions) was
  not used by Alice or Bob; the script did those steps by hand. That
  layer is where the work is. Read, not changed: 72,277 lines; it names
  the Olm algorithm in 30 lines of 11 files; sessions are created at
  two functions of one file; it pins the library at 0.11.2, one release
  before the openings used here.
- Two browsers. All three clients ran in one page, each speaking only
  to its own home.
- iPhone and Android builds; storage of sessions and ML-KEM seeds; a
  last-resort ML-KEM prekey for when the one-time ones run out, and
  whether a homeserver keeps one of an unknown kind; replenishing
  prekeys; that the two claimed prekeys came as a pair (they were two
  calls).
- Device verification, cross-signing, more than one device a person,
  key requests between devices, key backup (the ruling wants it off or
  replaced), push, load, a hostile server, any homeserver but Synapse.
- Experimental names (`x.…`) are not the form Matrix asks for unstable
  identifiers.

## Time, in agent-hours, revised

Two measured points now, each about one agent-hour, against a guess of
3 to 8 for this one. An audit, a lawyer and App Review are calendar
time and are not in these figures. This table replaces the first two
rows of appendix R's; its other rows stand.

| Work | Agent-hours |
| --- | --- |
| This experiment | about 1 (done) |
| The handshake made shippable: the change in the SDK's crypto layer (new algorithm, both prekey kinds uploaded, replenished and claimed, a last-resort ML-KEM prekey, classical Olm refused, key backup off, the algorithm stored with every session and room), known-answer vectors, the three platform builds, tests | 15 to 30, was 40 to 80 |
| The post-quantum program's reading of the departures listed above, and the changes it asks for | 2 to 6 |

What keeps the middle row from being smaller: it is a patch to a
72,000-line crate we do not own, carried until upstream ships its own
post-quantum Olm (the named exit), and the library release it needs is
newer than the one that crate pins.

## The handshake source

Kept so the run can be repeated; the scratch copy will not last. It
builds against the published `vodozemac` 0.12.0 with features
`low-level-api`, `wasm_js` and `experimental-session-config`, and
`ml-kem` 0.3.7 with `getrandom`. The browser surface, the tests and the
driving script are not reproduced; the table above says what they did.

```rust
//! A PQXDH-shaped hybrid handshake (X25519 3DH + ML-KEM-768, FIPS 203) that
//! seeds an ordinary Olm session, written OUTSIDE vodozemac on its
//! `low-level-api` feature. Experiment only: unreviewed, unaudited.

use std::collections::HashMap;

use hkdf::Hkdf;
use ml_kem::{
    kem::{Decapsulate, Encapsulate, FromSeed, KeyExport, TryKeyInit},
    EncapsulationKey768, MlKem768,
};
use sha2::{Digest, Sha256};
use vodozemac::{
    olm::{Account, OlmMessage, PreKeyMessage, Session, SessionConfig, SessionKeys},
    Curve25519PublicKey,
};

/// Recorded with every session and bound into the key derivation.
pub const ALGORITHM: &str = "x.olm.v1.curve25519-mlkem768-aes-sha2";
pub const KEM_KEY_ALGORITHM: &str = "x.mlkem768";

fn config() -> SessionConfig {
    SessionConfig::version_2()
}

#[allow(clippy::too_many_arguments)]
fn derive(
    dh1: &[u8; 32],
    dh2: &[u8; 32],
    dh3: &[u8; 32],
    kem_secret: &[u8],
    initiator_identity: &Curve25519PublicKey,
    responder_identity: &Curve25519PublicKey,
    base_key: &Curve25519PublicKey,
    one_time_key: &Curve25519PublicKey,
    kem_public: &[u8],
    kem_ciphertext: &[u8],
) -> ([u8; 32], [u8; 32]) {
    // PQXDH: SK = KDF(F || DH1 || DH2 || DH3 || SS), F = 32 bytes of 0xFF for X25519.
    let mut ikm = vec![0xFFu8; 32];
    ikm.extend_from_slice(dh1);
    ikm.extend_from_slice(dh2);
    ikm.extend_from_slice(dh3);
    ikm.extend_from_slice(kem_secret);
    // The info string names the algorithm and binds every public value of the handshake.
    let mut info = ALGORITHM.as_bytes().to_vec();
    info.push(0);
    info.extend_from_slice(initiator_identity.as_bytes());
    info.extend_from_slice(responder_identity.as_bytes());
    info.extend_from_slice(base_key.as_bytes());
    info.extend_from_slice(one_time_key.as_bytes());
    info.extend_from_slice(&Sha256::digest(kem_public));
    info.extend_from_slice(&Sha256::digest(kem_ciphertext));
    let hk = Hkdf::<Sha256>::new(Some(&[0u8; 32]), &ikm);
    let mut okm = [0u8; 64];
    hk.expand(&info, &mut okm).expect("64 bytes is a valid HKDF-SHA256 length");
    let (mut root, mut chain) = ([0u8; 32], [0u8; 32]);
    root.copy_from_slice(&okm[..32]);
    chain.copy_from_slice(&okm[32..]);
    (root, chain)
}

/// Returns the ML-KEM-768 encapsulation key for a 64-byte seed.
pub fn kem_public_from_seed(seed: &[u8; 64]) -> Vec<u8> {
    let (_dk, ek) = MlKem768::from_seed(&(*seed).into());
    ek.to_bytes().to_vec()
}

pub fn create_outbound(
    account: &Account,
    their_identity: Curve25519PublicKey,
    their_one_time_key: Curve25519PublicKey,
    their_kem_public: &[u8],
) -> Result<(Session, Vec<u8>), String> {
    let ek = EncapsulationKey768::new_from_slice(their_kem_public)
        .map_err(|_| "invalid ML-KEM-768 encapsulation key".to_owned())?;
    let base = vodozemac::Curve25519SecretKey::new();
    let base_public = Curve25519PublicKey::from(&base);
    let identity = account.curve25519_secret_key();
    let nc = || "non-contributory key".to_owned();
    let dh1 = identity.diffie_hellman(&their_one_time_key).ok_or_else(nc)?;
    let dh2 = base.diffie_hellman(&their_identity).ok_or_else(nc)?;
    let dh3 = base.diffie_hellman(&their_one_time_key).ok_or_else(nc)?;
    let (ct, ss) = ek.encapsulate();
    let (root, chain) = derive(
        dh1.as_bytes(),
        dh2.as_bytes(),
        dh3.as_bytes(),
        ss.as_slice(),
        &account.curve25519_key(),
        &their_identity,
        &base_public,
        &their_one_time_key,
        their_kem_public,
        ct.as_slice(),
    );
    let mut ratchet = [0u8; 32];
    getrandom::fill(&mut ratchet).map_err(|e| e.to_string())?;
    let keys = SessionKeys {
        identity_key: account.curve25519_key(),
        base_key: base_public,
        one_time_key: their_one_time_key,
    };
    let session = Session::from_root_key_material(config(), keys, &root, &chain, &ratchet);
    Ok((session, ct.to_vec()))
}

pub fn create_inbound(
    account: &mut Account,
    kem_seed: &[u8; 64],
    their_identity: Curve25519PublicKey,
    pre_key: &PreKeyMessage,
    kem_ciphertext: &[u8],
) -> Result<(Session, Vec<u8>), String> {
    if pre_key.identity_key() != their_identity {
        return Err("identity key mismatch".to_owned());
    }
    let one_time_public = pre_key.one_time_key();
    let nc = || "non-contributory key".to_owned();
    let (dh1, dh2, dh3) = {
        let one_time = account
            .find_one_time_key(&one_time_public)
            .ok_or_else(|| "unknown one-time key".to_owned())?;
        (
            one_time.diffie_hellman(&pre_key.identity_key()).ok_or_else(nc)?,
            account.curve25519_secret_key().diffie_hellman(&pre_key.base_key()).ok_or_else(nc)?,
            one_time.diffie_hellman(&pre_key.base_key()).ok_or_else(nc)?,
        )
    };
    let (dk, ek) = MlKem768::from_seed(&(*kem_seed).into());
    let ss = dk
        .decapsulate_slice(kem_ciphertext)
        .map_err(|_| "ML-KEM ciphertext has the wrong length".to_owned())?;
    let (root, chain) = derive(
        dh1.as_bytes(),
        dh2.as_bytes(),
        dh3.as_bytes(),
        ss.as_slice(),
        &pre_key.identity_key(),
        &account.curve25519_key(),
        &pre_key.base_key(),
        &one_time_public,
        ek.to_bytes().as_slice(),
        kem_ciphertext,
    );
    let mut session = Session::from_root_key_material_inbound(
        config(),
        pre_key.session_keys(),
        &root,
        &chain,
        pre_key.message().ratchet_key(),
    );
    let plaintext = session
        .decrypt(&OlmMessage::PreKey(pre_key.clone()))
        .map_err(|e| format!("hybrid session could not decrypt: {e}"))?;
    account.remove_one_time_key(one_time_public);
    Ok((session, plaintext))
}

```
