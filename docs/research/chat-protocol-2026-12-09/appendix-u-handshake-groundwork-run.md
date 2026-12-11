# U. The handshake's groundwork: what was built to the specification, the vectors, the cross-test, and the ML-KEM options (the lead, 2026-12-09)

The owner's ruling on the hybrid handshake was "Cheap groundwork only":
the post-quantum program's items 1 to 5 from its review (its appendix
O), and no app work. This page reports items 2, 3 and 5 (what was
built and run) and names the options for an audited or verified
ML-KEM. Item 1 is [the specification](../../design/hybrid-olm-handshake-spec-2026-12-09.md);
item 4 is [appendix T](appendix-t-handshake-analysis.md).

All code is in scratch; none is in the repository, the chat app's
repository, or anywhere public. Every build ran behind the shared
heavy lock. The two homeservers, the browser and the page server were
stopped afterwards and checked. Nothing was deployed, no account was
made, nothing was spent. The work is unreviewed and unaudited, and the
same person wrote the specification, both implementations and the
tests.

## What was built

| Piece | Size | What it is |
| --- | --- | --- |
| The handshake, revision 2 | 429 lines of Rust | written to the specification, on the published Matrix crypto library 0.12.0 (no change to it) and the RustCrypto `ml-kem` crate 0.3.7 |
| Its browser surface | 252 lines | the same build for a browser: 692 KB of WebAssembly |
| Known-answer support and a vector tool | 135 lines | every value of the key derivation from raw secrets |
| Tests | 391 lines | properties, and the standard's vectors |
| A second implementation of the key derivation | 251 lines of Go | written from the specification page on Go's standard library only (`crypto/ecdh`, `crypto/mlkem`, `crypto/hkdf`), Go 1.26.10 |

**Item 2, checks inside the handshake.** The interface takes the
signed device object, the signed Curve25519 key and the signed ML-KEM
prekey whole; the types that carry keys into the handshake can only be
made by the functions that check them. There is no entry that takes a
bare key. The driving script now fetches objects and passes them on,
and checks nothing itself.

**Item 3, what is bound.** Both parties' user ids, device ids,
Curve25519 and Ed25519 keys, the base key, the one-time key, the
prekey's algorithm, id and kind, and hashes of the ML-KEM key and
ciphertext are in the key derivation, length-prefixed. The signed
prekey names its algorithm, user, device and id.

Also done, beyond the five items because it was the same code: a
last-resort ML-KEM prekey with a replay record (the review's item 8 in
part), and zeroing of the derivation's secrets with the KEM crate's
zeroing turned on (item 7 in part). Storage is still in memory.

## What ran

**Properties (native build), 8 tests, all passed:**

- a round trip, the same session id on both sides, and a turn of the
  ratchet; the one-time ML-KEM seed is gone after use;
- the library's ordinary Olm path cannot open the first message;
- a device object is refused for another user, another device, a
  changed key, a missing signature, or when it does not list the
  algorithm;
- a prekey is refused when signed by another key, when its algorithm,
  user, device or id differs, when its `fallback` is not a boolean,
  when its key is a byte short, when a signed Curve25519 key is offered
  in its place, and when a correctly signed key fails the standard's
  modulus check;
- on the responder: a changed ciphertext, a short ciphertext, an
  unknown prekey id, the initiator under another device id or another
  user id, another initiator's keys, and the responder under another
  device id are each refused, none spends a key, and the true message
  still opens afterwards;
- replay is refused with one-time prekeys and, through the record,
  with the fallback key and last-resort prekey together; a second,
  different exchange under the same reusable keys is accepted once; a
  disagreement about the prekey's kind fails; retiring the prekey
  removes it;
- changing any one bound value, or any one of the four secrets, or
  moving a boundary between two strings, changes the derived keys;
- canonical signing bytes for one nested example.

**The standard's ML-KEM-768 vectors**, fetched 2026-12-09 from NIST's
ACVP server repository (at `c719d09ba78c`) and from Wycheproof (at
`c0cfeee06548`):

| Vectors | Native build | The WebAssembly build (run under Node) | Go `crypto/mlkem` |
| --- | --- | --- | --- |
| NIST key generation (25) | 25 | 25 | 25 (the key only) |
| NIST encapsulation (25) | 25 | 25 | 25 |
| NIST decapsulation, with modified ciphertexts (10) | 10 | 10 | not run: needs an expanded key, which Go does not accept |
| NIST encapsulation key check (10) | 10 | 10 | 10 |
| NIST decapsulation key check (10) | 10 | 10 | not run, same reason |
| Wycheproof ML-KEM-768, four files (575) | 397 valid matched, 178 invalid refused | the same | 566 of 575: 394 valid matched, 172 invalid refused; the 9 expanded-key vectors not run |

No vector failed in any of the three. The vectors were not run in a
browser page, only in the browser's build under Node.

**The cross-test.** The Rust tool wrote eight handshake vectors from
fixed inputs; the Go implementation recomputed all eight and matched
every value (public keys, the three agreements, the ML-KEM ciphertext
and secret by their hashes and value, the 372-byte context, the root
and chain keys). The Go implementation wrote eight from random inputs;
the native Rust build and the WebAssembly build each recomputed all
eight and matched. So a ciphertext made by either library opens in the
other, and the two derivations agree byte for byte. One vector is
printed in the specification.

**End to end, on the two federated homeservers of appendices R and S**,
three times (Node; headless Chromium 159 with the browser build; Node
with the published, unmodified Matrix crypto build as the stock
client):

| Step | Seen |
| --- | --- |
| Each hybrid device uploads a one-time and a reusable key of both kinds | accepted; body about 4,760 bytes |
| Alice shares a real Megolm key with Bob across the federation | key message 2,872 bytes; Bob's session id equals Alice's; the room message decrypts |
| Seven altered inputs at Alice, with the very objects just fetched | each refused, by name: wrong user, bad device signature, algorithm not offered, wrong prekey id, bad prekey signature, a Curve25519 key in the prekey's place, a key signed by someone else |
| Two altered inputs at Bob | refused: wrong device, identity mismatch |
| The stock device | "algorithm not offered", no key sent; the stock build cannot decrypt the room event |
| Bob's ML-KEM prekeys held | 2 before, 1 after: the one-time one is erased |
| Replay of the first key message | refused |
| A second sharing, with Bob's one-time keys spent | the homeserver served the Curve25519 fallback key and the last-resort ML-KEM prekey, an algorithm it does not know; the session reports that it used a last-resort prekey; Bob accepts |
| Replay of that message, both keys reusable | refused by the record |

New fact for the design: a stock Synapse stores and serves a
last-resort key of an unknown algorithm from `fallback_keys`.

## An audited or verified ML-KEM-768 for Rust and the browser

From a researcher's reading of primary sources on 2026-12-09
(repository files, advisories, FIPS 203); nothing was built. The short
answer: **no Rust ML-KEM is both independently audited and shown to
build for a browser.**

| Option | What stands behind it | For the browser build | Against |
| --- | --- | --- | --- |
| `libcrux-ml-kem` 0.0.12 (Cryspen; Apache-2.0; pure Rust) | formal proofs with hax and F\* for the portable and AVX2 arithmetic and serialisation; Signal's libsignal depends on it | its own CI builds it for `wasm32-unknown-unknown` (read, not run by us) | the proofs are partial by its own status table (the generic encryption layer and every NEON row are unproved); an advisory of December 2025 gave silently wrong shared secrets on the ARM path phones use, fixed in 0.0.4; no third-party audit found; a critic's claims of specification and proof errors, not verified by us |
| RustCrypto `ml-kem` 0.3.7 (Apache-2.0 or MIT; pure Rust) | none: "has never been independently audited"; no advisory against it; the widest use | its own CI builds the target; it is what the experiment uses, and it ran every vector above in that build | no audit, no proofs, no constant-time evidence |
| `fips203` 0.5.0 (Apache-2.0 or MIT; pure Rust, no unsafe) | author's source review and timing measurements; ships the standard's vectors | a browser demo in its repository | unaudited; small user base |
| mlkem-native 2.1.0 (C and assembly; three permissive licences) | the strongest proofs: the ARM and x86 assembly proved correct and constant-time in HOL Light, the C proved memory- and type-safe with CBMC; AWS-LC and liboqs ship it | no evidence found; needs a C toolchain for the browser target and our own bindings | in a browser only the portable C would run, which is proved safe, not correct; no official Rust crate |
| `aws-lc-rs` 1.19.0 (C underneath) | AWS-LC's FIPS 140-3 validation covers ML-KEM (relayed, certificate not opened); a validation is not a source audit | not documented for the browser target | no key generation from a seed in its Rust interface |
| `pqcrypto-mlkem` | none | not checked | unmaintained, and an advisory of November 2026 says it skips the standard's input checks: do not use |
| Go `crypto/mlkem` | in scope of Trail of Bits' audit of Go's cryptography (2025; report not read by us) | not a Rust option | it is the oracle used above, and what a Go participant would use |

**What none of them gives:** constant time inside a browser's
WebAssembly engine, where the machine code is the browser's and not
anything a project inspected; an audit of our handshake; a proof that
every platform's output matches, which only testing shows.

**Realistic choices**, for the post-quantum program to rule on:

1. Keep RustCrypto `ml-kem`, and add `libcrux-ml-kem` and `fips203` as
   test-only second and third implementations, with Go as the oracle,
   run on the browser build and on both phones' ARM builds. This is
   the cheap one, and differential tests are what would have caught
   the ARM advisory.
2. Ship `libcrux-ml-kem` on its portable path, with the same
   differential tests. Proofs, partial, over the code that runs.
3. mlkem-native through our own bindings on phones, where its proved
   assembly runs, and a pure-Rust crate in the browser: two
   implementations to keep, the strongest proofs where the keys live
   longest.

## What stays undone

Of the review's list: item 6 is answered above but not decided; item 7
(storage of seeds and of the replay record, exclusion from backup) is
specified and not built; item 8's remaining cases (re-requested and
forwarded room keys, several devices, a failed first message in a real
client) need the SDK's crypto layer, which is app work and out of this
ruling; item 9 (an independent audit) is not commissioned. The
analysis papers were read as abstracts only.

## The second design review

The post-quantum program reviewed the specification (its appendix P,
lane `pq-research`): "no flaw found in the handshake itself (sections 2
to 9); five blocking changes to the page, all where the handshake
meets the client". The five are now in the specification as revision
2.1: which stored session may open a message; acceptance as one
durable, locked step; goal 1 reworded and the device store's condition
stated; the list of stock features the no-fallback rule turns off,
with a room algorithm name; and numbers for lifetimes, the replay
record and replenishment. None changes the derivation, so the names,
the code and the vectors above stand. What it left open is in the
specification's section 16. Its ruling on the KEM, provisional: the
first of the three choices above. Its standing: with those changes
"the page is fit to hand to an auditor"; its interim-only ruling is
unchanged. It was a reading, not an audit, and it ran nothing.

## The handshake source, revision 2

Kept so the work can be repeated; the scratch copy will not last. It
builds against `vodozemac` 0.12.0 (features `low-level-api`, `wasm_js`,
`experimental-session-config`), `ml-kem` 0.3.7 (`getrandom`,
`zeroize`), `hkdf` 0.13, `sha2` 0.11, `serde_json` 1 and `zeroize` 1.
The browser surface, the known-answer helpers, the tests and the Go
program are not reproduced.

```rust
//! Hybrid Olm session set-up: Olm's three X25519 agreements plus one
//! ML-KEM-768 (FIPS 203) encapsulation, seeding an ordinary Olm session.
//! Revision 2 of the experiment, written to the specification page
//! (docs/design/hybrid-olm-handshake-spec-2026-12-09.md). It sits OUTSIDE
//! vodozemac, on its `low-level-api` feature. Unreviewed, unaudited.


use std::collections::{HashMap, HashSet};
use std::fmt;

use hkdf::Hkdf;
use ml_kem::{
    kem::{Decapsulate, FromSeed, KeyExport, TryKeyInit},
    EncapsulationKey768, MlKem768,
};
use serde_json::Value;
use sha2::{Digest, Sha256};
use vodozemac::{
    olm::{Account, OlmMessage, PreKeyMessage, Session, SessionConfig, SessionKeys},
    Curve25519PublicKey, Curve25519SecretKey, Ed25519PublicKey, Ed25519Signature,
};
use zeroize::Zeroize;

/// The session algorithm: named in the device's list, in every key message,
/// in every stored session, and (through LABEL) in the key derivation.
pub const ALGORITHM: &str = "x.olm-mlkem768.v2";
/// The key algorithm of an ML-KEM-768 prekey.
pub const KEM_KEY_ALGORITHM: &str = "x.mlkem768";
/// Domain separation label of the key derivation.
pub const LABEL: &str = "x.olm-mlkem768.v2 root and chain";
pub const KEM_PUBLIC_LEN: usize = 1184;
pub const KEM_CIPHERTEXT_LEN: usize = 1088;

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Error {
    Malformed(&'static str),
    WrongUser,
    WrongDevice,
    AlgorithmNotOffered,
    BadSignature(&'static str),
    PrekeyFieldMismatch(&'static str),
    InvalidKemKey,
    NonContributory,
    IdentityMismatch,
    UnknownOneTimeKey,
    UnknownKemPrekey,
    BadKemCiphertextLength,
    Replay,
    FirstMessage,
    Random,
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{self:?}")
    }
}
impl std::error::Error for Error {}

// ---- signed objects ----------------------------------------------------------

/// Matrix canonical JSON of an object without `signatures` and `unsigned`.
pub fn signing_bytes(object: &Value) -> Result<String, Error> {
    fn write(v: &Value, out: &mut String) {
        match v {
            Value::Object(m) => {
                let mut keys: Vec<&String> = m.keys().collect();
                keys.sort();
                out.push('{');
                for (i, k) in keys.iter().enumerate() {
                    if i > 0 {
                        out.push(',');
                    }
                    out.push_str(&Value::String((*k).clone()).to_string());
                    out.push(':');
                    write(&m[*k], out);
                }
                out.push('}');
            }
            Value::Array(a) => {
                out.push('[');
                for (i, x) in a.iter().enumerate() {
                    if i > 0 {
                        out.push(',');
                    }
                    write(x, out);
                }
                out.push(']');
            }
            other => out.push_str(&other.to_string()),
        }
    }
    let mut copy = object.as_object().ok_or(Error::Malformed("not an object"))?.clone();
    copy.remove("signatures");
    copy.remove("unsigned");
    let mut out = String::new();
    write(&Value::Object(copy), &mut out);
    Ok(out)
}

fn str_field<'a>(v: &'a Value, name: &str) -> Result<&'a str, Error> {
    v.get(name).and_then(Value::as_str).ok_or(Error::Malformed("a required string field is missing"))
}

fn check_signature(object: &Value, user_id: &str, device_id: &str, key: &Ed25519PublicKey, what: &'static str) -> Result<(), Error> {
    let sig = object
        .get("signatures")
        .and_then(|s| s.get(user_id))
        .and_then(|s| s.get(format!("ed25519:{device_id}")))
        .and_then(Value::as_str)
        .ok_or(Error::BadSignature(what))?;
    let sig = Ed25519Signature::from_base64(sig).map_err(|_| Error::BadSignature(what))?;
    key.verify(signing_bytes(object)?.as_bytes(), &sig).map_err(|_| Error::BadSignature(what))
}

/// A device whose signed device-keys object is coherent: it names the user
/// and device the caller expects, offers this algorithm, and is signed by the
/// Ed25519 key it carries. Whether that Ed25519 key is TRUSTED (cross-signing,
/// verification) is the caller's device store's business; the caller passes
/// only objects from that store. No constructor takes bare keys.
#[derive(Debug, Clone)]
pub struct VerifiedDevice {
    user_id: String,
    device_id: String,
    curve25519: Curve25519PublicKey,
    ed25519: Ed25519PublicKey,
}

impl VerifiedDevice {
    pub fn from_signed_json(json: &str, expected_user: &str, expected_device: &str) -> Result<Self, Error> {
        let v: Value = serde_json::from_str(json).map_err(|_| Error::Malformed("device keys"))?;
        if str_field(&v, "user_id")? != expected_user {
            return Err(Error::WrongUser);
        }
        if str_field(&v, "device_id")? != expected_device {
            return Err(Error::WrongDevice);
        }
        let offered = v.get("algorithms").and_then(Value::as_array).ok_or(Error::Malformed("algorithms"))?;
        if !offered.iter().any(|a| a.as_str() == Some(ALGORITHM)) {
            return Err(Error::AlgorithmNotOffered);
        }
        let keys = v.get("keys").ok_or(Error::Malformed("keys"))?;
        let ed = Ed25519PublicKey::from_base64(str_field(keys, &format!("ed25519:{expected_device}"))?)
            .map_err(|_| Error::Malformed("ed25519 key"))?;
        let curve = Curve25519PublicKey::from_base64(str_field(keys, &format!("curve25519:{expected_device}"))?)
            .map_err(|_| Error::Malformed("curve25519 key"))?;
        check_signature(&v, expected_user, expected_device, &ed, "device keys")?;
        Ok(Self { user_id: expected_user.to_owned(), device_id: expected_device.to_owned(), curve25519: curve, ed25519: ed })
    }
    pub fn curve25519(&self) -> Curve25519PublicKey {
        self.curve25519
    }
}

/// A Curve25519 one-time (or fallback) key whose signature by the device's
/// Ed25519 key has been checked.
pub struct CurveOneTimeKey(Curve25519PublicKey);

impl CurveOneTimeKey {
    pub fn from_signed_json(json: &str, device: &VerifiedDevice) -> Result<Self, Error> {
        let v: Value = serde_json::from_str(json).map_err(|_| Error::Malformed("one-time key"))?;
        check_signature(&v, &device.user_id, &device.device_id, &device.ed25519, "one-time key")?;
        Ok(Self(Curve25519PublicKey::from_base64(str_field(&v, "key")?).map_err(|_| Error::Malformed("one-time key"))?))
    }
}

/// An ML-KEM-768 prekey whose signed object names its own key algorithm,
/// user, device and key id, is signed by the same device's Ed25519 key, and
/// whose key passed the FIPS 203 section 7.2 input check.
pub struct KemPrekey {
    key_id: String,
    public: Vec<u8>,
    key: EncapsulationKey768,
    last_resort: bool,
}

impl KemPrekey {
    pub fn from_signed_json(json: &str, key_id: &str, device: &VerifiedDevice) -> Result<Self, Error> {
        let v: Value = serde_json::from_str(json).map_err(|_| Error::Malformed("kem prekey"))?;
        check_signature(&v, &device.user_id, &device.device_id, &device.ed25519, "kem prekey")?;
        if str_field(&v, "algorithm")? != KEM_KEY_ALGORITHM {
            return Err(Error::PrekeyFieldMismatch("algorithm"));
        }
        if str_field(&v, "user_id")? != device.user_id {
            return Err(Error::PrekeyFieldMismatch("user_id"));
        }
        if str_field(&v, "device_id")? != device.device_id {
            return Err(Error::PrekeyFieldMismatch("device_id"));
        }
        if str_field(&v, "key_id")? != key_id {
            return Err(Error::PrekeyFieldMismatch("key_id"));
        }
        let last_resort = match v.get("fallback") {
            None => false,
            Some(Value::Bool(b)) => *b,
            Some(_) => return Err(Error::Malformed("fallback")),
        };
        let public = vodozemac::base64_decode(str_field(&v, "key")?).map_err(|_| Error::Malformed("kem key"))?;
        if public.len() != KEM_PUBLIC_LEN {
            return Err(Error::InvalidKemKey);
        }
        let key = EncapsulationKey768::new_from_slice(&public).map_err(|_| Error::InvalidKemKey)?;
        Ok(Self { key_id: key_id.to_owned(), public, key, last_resort })
    }
    pub fn is_last_resort(&self) -> bool {
        self.last_resort
    }
}

// ---- key schedule ------------------------------------------------------------

/// One side of the exchange, as bound into the key derivation.
pub struct Party<'a> {
    pub user_id: &'a str,
    pub device_id: &'a str,
    pub curve25519: &'a [u8; 32],
    pub ed25519: &'a [u8; 32],
}

fn lp(out: &mut Vec<u8>, bytes: &[u8]) {
    out.extend_from_slice(&(bytes.len() as u16).to_be_bytes());
    out.extend_from_slice(bytes);
}

/// The HKDF `info`: every public value of the exchange, each variable-length
/// field behind a two-byte big-endian length.
#[allow(clippy::too_many_arguments)]
pub fn context(
    initiator: &Party<'_>,
    responder: &Party<'_>,
    base_key: &[u8; 32],
    one_time_key: &[u8; 32],
    kem_key_id: &str,
    kem_last_resort: bool,
    kem_public: &[u8],
    kem_ciphertext: &[u8],
) -> Vec<u8> {
    let mut c = Vec::with_capacity(512);
    lp(&mut c, LABEL.as_bytes());
    for p in [initiator, responder] {
        lp(&mut c, p.user_id.as_bytes());
        lp(&mut c, p.device_id.as_bytes());
        c.extend_from_slice(p.curve25519);
        c.extend_from_slice(p.ed25519);
    }
    c.extend_from_slice(base_key);
    c.extend_from_slice(one_time_key);
    lp(&mut c, KEM_KEY_ALGORITHM.as_bytes());
    lp(&mut c, kem_key_id.as_bytes());
    c.push(u8::from(kem_last_resort));
    c.extend_from_slice(&Sha256::digest(kem_public));
    c.extend_from_slice(&Sha256::digest(kem_ciphertext));
    c
}

/// (root key, chain key) = HKDF-SHA-256(salt = 32 zero bytes,
/// ikm = 0xFF x 32 || DH1 || DH2 || DH3 || SS, info = context, 64 bytes).
pub fn schedule(dh1: &[u8; 32], dh2: &[u8; 32], dh3: &[u8; 32], kem_secret: &[u8], context: &[u8]) -> ([u8; 32], [u8; 32]) {
    let mut ikm = vec![0xFFu8; 32];
    ikm.extend_from_slice(dh1);
    ikm.extend_from_slice(dh2);
    ikm.extend_from_slice(dh3);
    ikm.extend_from_slice(kem_secret);
    let hk = Hkdf::<Sha256>::new(Some(&[0u8; 32]), &ikm);
    let mut okm = [0u8; 64];
    hk.expand(context, &mut okm).expect("64 bytes is a valid HKDF-SHA256 length");
    let (mut root, mut chain) = ([0u8; 32], [0u8; 32]);
    root.copy_from_slice(&okm[..32]);
    chain.copy_from_slice(&okm[32..]);
    ikm.zeroize();
    okm.zeroize();
    (root, chain)
}

// ---- the two sides -----------------------------------------------------------

pub struct Outbound {
    pub session: Session,
    pub kem_key_id: String,
    pub kem_ciphertext: Vec<u8>,
    pub last_resort: bool,
}

/// The initiator. Only checked objects go in.
pub fn create_outbound(
    account: &Account,
    local_user: &str,
    local_device: &str,
    device: &VerifiedDevice,
    one_time_key: &CurveOneTimeKey,
    kem: &KemPrekey,
) -> Result<Outbound, Error> {
    let base = Curve25519SecretKey::new();
    let base_public = Curve25519PublicKey::from(&base);
    let identity = account.curve25519_secret_key();
    let dh1 = identity.diffie_hellman(&one_time_key.0).ok_or(Error::NonContributory)?;
    let dh2 = base.diffie_hellman(&device.curve25519).ok_or(Error::NonContributory)?;
    let dh3 = base.diffie_hellman(&one_time_key.0).ok_or(Error::NonContributory)?;
    let mut m = [0u8; 32];
    getrandom::fill(&mut m).map_err(|_| Error::Random)?;
    let (ct, mut ss) = kem.key.encapsulate_deterministic(&m.into());
    m.zeroize();
    let ctx = context(
        &Party { user_id: local_user, device_id: local_device, curve25519: account.curve25519_key().as_bytes(), ed25519: account.ed25519_key().as_bytes() },
        &Party { user_id: &device.user_id, device_id: &device.device_id, curve25519: device.curve25519.as_bytes(), ed25519: device.ed25519.as_bytes() },
        base_public.as_bytes(),
        one_time_key.0.as_bytes(),
        &kem.key_id,
        kem.last_resort,
        &kem.public,
        ct.as_slice(),
    );
    let (mut root, mut chain) = schedule(dh1.as_bytes(), dh2.as_bytes(), dh3.as_bytes(), ss.as_slice(), &ctx);
    ss.zeroize();
    let mut ratchet = [0u8; 32];
    getrandom::fill(&mut ratchet).map_err(|_| Error::Random)?;
    let keys = SessionKeys { identity_key: account.curve25519_key(), base_key: base_public, one_time_key: one_time_key.0 };
    let session = Session::from_root_key_material(SessionConfig::version_2(), keys, &root, &chain, &ratchet);
    root.zeroize();
    chain.zeroize();
    ratchet.zeroize();
    Ok(Outbound { session, kem_key_id: kem.key_id.clone(), kem_ciphertext: ct.to_vec(), last_resort: kem.last_resort })
}

struct KemSecret {
    seed: [u8; 64],
    public: Vec<u8>,
    last_resort: bool,
}

/// The responder's ML-KEM prekey secrets (64-byte seeds, never the expanded
/// key) and, for last-resort prekeys, the exchanges already accepted.
#[derive(Default)]
pub struct KemStore {
    secrets: HashMap<String, KemSecret>,
    seen: HashMap<String, HashSet<[u8; 32]>>,
    counter: u64,
}

impl KemStore {
    /// Makes a prekey; returns (key id, public key).
    pub fn generate(&mut self, last_resort: bool) -> Result<(String, Vec<u8>), Error> {
        let mut seed = [0u8; 64];
        getrandom::fill(&mut seed).map_err(|_| Error::Random)?;
        self.counter += 1;
        let key_id = vodozemac::base64_encode(self.counter.to_be_bytes());
        let (_dk, ek) = MlKem768::from_seed(&seed.into());
        let public = ek.to_bytes().to_vec();
        self.secrets.insert(key_id.clone(), KemSecret { seed, public: public.clone(), last_resort });
        Ok((key_id, public))
    }
    /// Deletes a prekey (used when a last-resort prekey is retired).
    pub fn remove(&mut self, key_id: &str) {
        if let Some(mut s) = self.secrets.remove(key_id) {
            s.seed.zeroize();
        }
        self.seen.remove(key_id);
    }
    pub fn len(&self) -> usize {
        self.secrets.len()
    }
    pub fn is_empty(&self) -> bool {
        self.secrets.is_empty()
    }
}

/// The responder. Nothing is changed unless the first message decrypts.
#[allow(clippy::too_many_arguments)]
pub fn create_inbound(
    account: &mut Account,
    local_user: &str,
    local_device: &str,
    store: &mut KemStore,
    initiator: &VerifiedDevice,
    pre_key: &PreKeyMessage,
    kem_key_id: &str,
    kem_ciphertext: &[u8],
) -> Result<(Session, Vec<u8>), Error> {
    if pre_key.identity_key() != initiator.curve25519 {
        return Err(Error::IdentityMismatch);
    }
    if kem_ciphertext.len() != KEM_CIPHERTEXT_LEN {
        return Err(Error::BadKemCiphertextLength);
    }
    let secret = store.secrets.get(kem_key_id).ok_or(Error::UnknownKemPrekey)?;
    let mut tag = [0u8; 32];
    tag.copy_from_slice(&Sha256::new().chain_update(pre_key.base_key().as_bytes()).chain_update(kem_ciphertext).finalize());
    if store.seen.get(kem_key_id).is_some_and(|s| s.contains(&tag)) {
        return Err(Error::Replay);
    }
    let one_time_public = pre_key.one_time_key();
    let (dh1, dh2, dh3) = {
        let one_time = account.find_one_time_key(&one_time_public).ok_or(Error::UnknownOneTimeKey)?;
        (
            one_time.diffie_hellman(&pre_key.identity_key()).ok_or(Error::NonContributory)?,
            account.curve25519_secret_key().diffie_hellman(&pre_key.base_key()).ok_or(Error::NonContributory)?,
            one_time.diffie_hellman(&pre_key.base_key()).ok_or(Error::NonContributory)?,
        )
    };
    let (dk, _ek) = MlKem768::from_seed(&secret.seed.into());
    let mut ss = dk.decapsulate_slice(kem_ciphertext).map_err(|_| Error::BadKemCiphertextLength)?;
    let ctx = context(
        &Party { user_id: &initiator.user_id, device_id: &initiator.device_id, curve25519: initiator.curve25519.as_bytes(), ed25519: initiator.ed25519.as_bytes() },
        &Party { user_id: local_user, device_id: local_device, curve25519: account.curve25519_key().as_bytes(), ed25519: account.ed25519_key().as_bytes() },
        pre_key.base_key().as_bytes(),
        one_time_public.as_bytes(),
        kem_key_id,
        secret.last_resort,
        &secret.public,
        kem_ciphertext,
    );
    let (mut root, mut chain) = schedule(dh1.as_bytes(), dh2.as_bytes(), dh3.as_bytes(), ss.as_slice(), &ctx);
    ss.zeroize();
    let mut session = Session::from_root_key_material_inbound(SessionConfig::version_2(), pre_key.session_keys(), &root, &chain, pre_key.message().ratchet_key());
    root.zeroize();
    chain.zeroize();
    let plaintext = session.decrypt(&OlmMessage::PreKey(pre_key.clone())).map_err(|_| Error::FirstMessage)?;
    // Accepted. Only now is anything spent or recorded.
    account.remove_one_time_key(one_time_public);
    if secret.last_resort {
        store.seen.entry(kem_key_id.to_owned()).or_default().insert(tag);
    } else {
        store.remove(kem_key_id);
    }
    Ok((session, plaintext))
}

```
