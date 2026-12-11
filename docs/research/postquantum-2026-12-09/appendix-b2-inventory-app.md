# Appendix B2: cryptography in the application layer, the mobile app and Mike

Read 2026-12-09.

> Lead's note, 2026-12-09: the Go 1.26 TLS default this appendix leaves unverified is verified in appendix D (hybrid on by default; no setting of ours turns it off).

Scope: the code of the lane (`pq-research`, branch of main) under `cmd/`,
`internal/`, `nix/` (policy files only), `mobile/` and `frontend/`; and,
lighter, the Mike repository, read only. Host and infrastructure (edge TLS,
SSH, WireGuard, Postgres TLS, backups, disk, mail, CI) are appendix B1.
Overlaps with B1 are noted in one line where they occur.

Marks. Every statement about our code carries a file:line read in the lane
today. Statements about what a quantum computer does to an algorithm are
general knowledge, marked **from training data, unverified**; the primary
sources for them belong to the other appendices. No key material, host
names, addresses, emails or account ids appear here. Two public keys are
compiled into the repository (see section 3); only their locations are
given.

Short legend for the quantum column: C = confidentiality of data recorded
today (harvest now, decrypt later: urgent); A = authenticity, forgeable only
once a quantum computer exists (less urgent, but matters for signed records
kept for years); S = symmetric or hash only (size check).

## 0. Findings that matter most

1. There is no post-quantum primitive anywhere in our code, in go.mod, or in
   the mobile app (grep for ML-KEM, ML-DSA, SLH-DSA, Kyber, Dilithium,
   circl, X-Wing over `cmd`, `internal`, `nix`, `mobile`, `frontend/src`,
   `go.mod`: no use; the hits are unrelated words in test fixtures).
2. The one place where recorded data is exposed to harvest-now-decrypt-later
   by our own public-key crypto is the **custodian key escrow**:
   `internal/keyescrow/keyescrow.go:83` wraps each computer's 32-byte data
   key (DEK) under a long-lived host X25519 public key. Whoever records a
   wrap record and later breaks X25519 recovers the DEK, and the DEK opens
   every private artifact, chunk and snapshot of that computer. The escrow
   public key is, by design, not secret
   (`internal/platform/key_escrow_http.go:66`), so Shor alone yields the
   escrow private key; the at-rest KEK under which the host seals that
   private key (XChaCha20-Poly1305, `internal/keyescrow/sealed.go:51`) does
   not help against this attack.
3. The same X25519 construction delivers the DEK to a new realization of a
   computer (`internal/platform/key_delivery.go:173-178`, recipient key made
   in `internal/autoputer/key_delivery.go:36`): an ephemeral recipient key,
   so a recorded delivery is also exposed to harvest-now-decrypt-later, but
   its only secret is the DEK that the stored wrap already exposes.
4. Everything else that protects data at rest is symmetric with 256-bit
   keys (XChaCha20-Poly1305, HKDF-SHA256, HMAC-SHA256): sound against a
   quantum attacker by size (Grover halves the key, 2^128 remains; from
   training data, unverified).
5. All our own signatures are Ed25519 (JWT EdDSA included), 64-byte, with no
   algorithm identifier in the signed or wire format. The verifier
   hard-codes the algorithm: `len(sig) != ed25519.SignatureSize` and
   `ed25519.Verify` (`internal/computerevent/receipt.go:216,223`), and the
   key resolver interface returns `ed25519.PublicKey`
   (`internal/computerevent/receipt.go`, `KeyResolver`). Algorithm agility
   exists only as a version field plus a multi-signer container; see
   section 3.
6. History is anchored two ways: a SHA-256 hash chain of events
   (`internal/computerevent/reducer.go:79`) and one Ed25519 receipt per
   appended event (`internal/platform/computer_events.go:320`). A forged
   platform-control signature forges a whole chain; the repository itself
   says so (`internal/bundle/trust.go`, comment on `TrustedKey`). Receipts
   cannot be given a second signature after the fact, because
   `required_signers` is inside the signed payload
   (`internal/computerevent/receipt.go`, `values`, before
   `includeAttestations`). Re-attestation must be a new receipt over the
   old head, not an edit of old receipts. Because the chain is hashed, one
   new post-quantum signature over a head commits to all earlier events.
7. The "security epoch" is a monotone integer in a JSON file
   (`nix/guest-release-policy.json`: `security_epoch`), baked into
   `release.json` and checked by a script
   (`scripts/check-guest-security-epoch`). It is not a signed record. The
   "whole-store witness" is a per-table SHA-256 plus a schema hash
   (`internal/selfdevprotocol/witness_v3.go:5-9`); the witness machine
   (`witness/`) holds no signing key (`docs/current-architecture.md:222`).
   Package and release records are content-addressed by SHA-256 and not
   signed by us (section 3.7).
8. Passkeys (go-webauthn v0.16.4) accept every default COSE algorithm,
   including ES256, RS256 and EdDSA; attestation is "none"
   (`internal/auth/register_proof.go:339`). The authenticator's key pair is
   what a quantum attacker would forge; no post-quantum passkey exists in
   this stack. Browser and platform support is outside the code.
9. Ephemeral and short-lived tokens (5-minute JWT, 30-minute capability,
   15-minute credential envelope, 2-minute site instruction, 5-minute
   owner-act receipt) are forgeable only by a live quantum attacker:
   authenticity only, no history problem.
10. Mobile: the API key is a bearer in the Keychain; mail is sealed
    AES-256-GCM under a Keychain key; downloaded models are checked by
    SHA-256 pins; no certificate pinning; Android Keystore code does not
    exist yet. Nothing there uses public-key crypto of our own.
11. Mike signs project export manifests with Ed25519 and carries an
    `algorithm` field, a `key_id` and the public key in the signature
    object (`backend/src/lib/manifestSigning.ts:45-52`); it verifies Intel
    TDX quotes (ECDSA P-256) and Ed25519 receipts from attested model
    gateways. Its user authentication is GoTrue (HS256 JWTs by
    configuration).

## 1. Summary table

Library column: Go standard library unless named. `x/crypto` is
golang.org/x/crypto v0.57.0 (go.mod:24).

| # | Mechanism | Where | Algorithm and sizes | Key lifetime, holder | Quantum |
|---|---|---|---|---|---|
| 1 | Receipts (EventHead, Pin, Lifecycle, Mode, VerifierCertificate, OwnerAct, Ballot ...) | `internal/computerevent/receipt.go:53-100,173-230` | Ed25519 over `"choir-receipt-v1\0" || SHA-256(canonical JSON)` | corpusd platform-control key (host); guest-core and verifier-control keys (guest); proxy owner-act key | A. Old receipts stay on tapes "for good" (`event_receipt.go:21-24`): forged-history risk |
| 2 | Event chain | `computerevent/event.go:144-165`, `reducer.go:71-79` | SHA-256, 32 bytes, untruncated; `previous_head` links | none | S. Hash only |
| 3 | Platform-control key (corpusd) | `internal/platform/signing.go:47-90`; trust root `computerevent/appender.go:1873-1874` | Ed25519, raw 64-byte private key file mode 0600; key id = first 16 hex of SHA-256 (64 bits) | long-lived, no rotation implemented ("out of scope", `signing.go:25`); host | A, high value |
| 4 | Verifier-control key and its pin | `receiptsigner/signing.go:129-185`, `selfdevprotocol/verifier_key.go:79-100`, `platform/verifier_key_pin.go:53-235` | Ed25519; id = domain + 8 bytes of SHA-256 (64 bits) | guest key, regenerated if its disk is lost; host pins first use, owner re-pins | A |
| 5 | Owner-act receipt | `internal/owneract/owneract.go:117,48` | Ed25519 (PKCS#8 PEM private, SPKI PEM public); TTL 5 min; 128-bit nonce | proxy holds private (systemd credential), corpusd holds public | A, live only |
| 6 | Computer capability bearer | `internal/platform/event_capability.go:18-60,82-101` | `b64url(canonical JSON).b64url(Ed25519 sig)`; TTL 30 min | corpusd signs, guest presents | A, live only |
| 7 | Credential envelope and bearer derivation | `platform/credential_envelope.go:22-24,395-411,456-463` | Ed25519 over canonical JSON; TTL 15 min; bearer and nonce = HMAC-SHA256 keyed by the Ed25519 seed | corpusd | A live; note seed reuse |
| 8 | Site relay request signature | `internal/siterelay/proto.go:185-194,213-231,262-282` | Ed25519 over length-prefixed fields incl. method and target; body not covered (`proto.go:176-182`); skew-bounded timestamp; 128-bit nonce | site key (site), enrolled key id at home | A, live only |
| 9 | Signed forward, home to site | `internal/siteforward/forward.go:54,89-111,150-180` | Ed25519, context `choir-site-forward/v1` | home proxy forwarding key | A, live only |
| 10 | Site instruction | `internal/vmctl/site_instruction.go:45-48,90-155` | Ed25519 over JSON with SHA-256 body digest; lifetime 2 min | home vmctl key; site holds public | A, live only |
| 11 | Authority receipts (checkpoint, route, platform update, host build) | `internal/selfdevprotocol/control.go:358-390` | Ed25519, signer domain `platform-control`, base64 std | corpusd | A, kept |
| 12 | Version manifest attestation | `internal/platform/signing.go:21-134`, call `platform/service.go:527` | Ed25519 over `{"schema":"...v1","manifest_hash":sha256}` JSON | the corpusd platform key; public key published beside each signature | A, kept for years; no verifier call found in non-test code |
| 13 | Capsule capability | `internal/capsule/capability.go:11-90`, key `capsule/executor.go:342` | Ed25519 over JSON; key generated per guest boot | guest-core process memory | A, live only |
| 14 | Outcome and review bundles, bundle trust set | `internal/bundle/trust.go`, `internal/trust/reputation.go:229-260` | Ed25519 receipts; trust set of public keys from files plus the compiled root | importing host | A, kept |
| 15 | Custodian escrow wrap | `internal/keyescrow/keyescrow.go:83-125,234-240` | X25519 ephemeral ECDH, HKDF-SHA256 (info `choir/keyescrow/v1/custodian/xchacha`), XChaCha20-Poly1305, AAD = computer id; DEK 32 bytes | escrow key long-lived, host (corpusd) | **C: urgent** |
| 16 | Realization key delivery | `platform/key_delivery.go:47,173-178`, `autoputer/key_delivery.go:31-83` | same construction, recipient key ephemeral in guest memory | per delivery | **C** (DEK) |
| 17 | Escrow private key at rest | `keyescrow/sealed.go:51,114-200` | XChaCha20-Poly1305, 32-byte KEK, AAD purpose and fingerprint | KEK a systemd credential, excluded from backup | S |
| 18 | Private artifact encryption | `computerevent/privacy.go:326,372` | XChaCha20-Poly1305, 32-byte DEK, metadata is AAD, zstd before sealing | per computer, in guest; wrapped by 15 | S |
| 19 | File and snapshot chunk sealing | `internal/filecas/filecas.go:200-310`, `internal/snapshot/snapshot.go:85` | HKDF-SHA256 per use; synthetic 24-byte nonce = truncated HMAC-SHA256 of plaintext; XChaCha20-Poly1305; CAS digest SHA-256 of sealed bytes; 4 MiB chunks | from the DEK | S. Deterministic nonce leaks equality of chunks |
| 20 | Derived secrets and file digests | `computerevent/privacy.go:151-165`, `filecas.go:222-232` | HMAC-SHA256 with domain labels, 32 bytes | from the DEK | S |
| 21 | Passkey PRF wrap of owner root key | `keyescrow/keyescrow.go:183-190`, `auth/handlers.go:1163-1217` | HKDF-SHA256 of authenticator PRF secret, XChaCha20-Poly1305 | authenticator | S (the PRF is the authenticator's HMAC) |
| 22 | Access token | `internal/auth/handlers.go:374-384,1509-1515` | JWT, EdDSA (Ed25519), TTL 5 min (`config.go:122`) | auth service key file | A, live only |
| 23 | Refresh session | `auth/handlers.go:406-407`, `config.go:125` | UUIDv4 (122 random bits), stored as SHA-256; TTL 720 h | database | S |
| 24 | API key | `auth/store.go:1344-1358` | `choir_sk_` + 32 random bytes, stored as SHA-256 | database holds hash | S |
| 25 | WebAuthn | `cmd/auth/main.go:47`, `auth/register_proof.go:338-340` | library default algorithms: ES256, ES384, ES512, RS256/384/512, PS256/384/512, EdDSA; attestation none | authenticators; public keys in auth DB | A |
| 26 | Email sign-in code and link token | `auth/email_signin.go:156-191,325-340` | 8 decimal digits, HMAC-SHA256 keyed (key at least 32 bytes, `config.go:102`); link token 32 random bytes | auth service | S |
| 27 | Demo account password | `auth/demo_account.go:24,187` | argon2id, 32-byte output | file | S |
| 28 | Key-escrow transparency log | `platform/key_escrow.go:354-376` | SHA-256 over previous hash and payload, linear | host DB | S |
| 29 | Witness v3, snapshot page digest | `selfdevprotocol/witness_v3.go:5-9`, `snapshot/snapshot.go:237-260` | SHA-256 per table; SHA-256 page digest with domain prefix | none | S |
| 30 | Package release id, bundle and tape content addressing | `pkgrelease/record.go:59,209`, `tapestore/format.go:14,209` | SHA-256 of canonical record; tapestore also CRC32C (not cryptographic) | none | S |
| 31 | Takes listener key | `platform/takes.go:255-259` | HMAC-SHA256 keyed by the Ed25519 private key bytes | corpusd | S; key reuse |
| 32 | Mobile secrets and mail | section 6 | Keychain generic password; AES-256-GCM | device | S |

## 2. Dependencies that are cryptographic (go.mod, read today)

| Module | Version | Use |
|---|---|---|
| Go toolchain | go 1.26.2, toolchain go1.26.10 (go.mod:3-5) | crypto/ed25519, crypto/rand, crypto/sha256, crypto/hmac, crypto/subtle, crypto/x509 (PEM parsing only) |
| golang.org/x/crypto | v0.57.0 (go.mod:24) | chacha20poly1305 (5 files), curve25519 (3), hkdf (2), argon2 (1), blake2b (2, pkgmirror verification), ssh (3: parse OpenSSH key and authorized key) |
| github.com/go-webauthn/webauthn | v0.16.4 (go.mod:13) | passkeys |
| github.com/go-webauthn/x | v0.2.3 indirect (go.mod:43) | with the above |
| github.com/golang-jwt/jwt/v5 | v5.3.1 (go.mod:14) | access token, EdDSA only enforced (`handlers.go:1509`) |
| github.com/google/go-tpm | v0.9.8 indirect (go.mod:48) | pulled by go-webauthn (TPM attestation formats); not used by us |
| filippo.io/edwards25519 | v1.1.1 indirect (go.mod:34) | pulled by a dependency |
| github.com/google/uuid | v1.6.0 (go.mod:15) | UUIDv7 ids, UUIDv4 refresh token |

Not present: circl, age, hpke, any ML-KEM or ML-DSA module, any JOSE or
COSE library other than go-webauthn's, bcrypt, scrypt, pbkdf2. The repo
vendors its modules (`vendor/`). `crypto/tls` is not imported by any
non-test code under `cmd` or `internal` (grep), and no `CurvePreferences`
is set; outbound HTTPS from our Go services therefore uses the Go standard
library defaults. Whether Go 1.26's defaults include a hybrid ML-KEM key
exchange: from training data, unverified (Go 1.24 introduced it; read the
Go release notes before relying on this). Edge TLS is B1.

## 3. Our own signed formats and their agility

This is the section the design work needs. For each format: how the
algorithm is identified, whether a version exists, whether a second
signature can be carried, and how the verifier's public key is distributed
or pinned.

### 3.1 The receipt (`computerevent.Receipt`)

Fields (`receipt.go:32-41`): `receipt_version` (int, must equal 1,
`receipt.go:17,177`), `receipt_kind`, `receipt_id` (UUIDv7), `issuer`,
`issued_at`, `required_signers` (list of {signer_domain, key_id}),
`canonical_payload_sha256` (hex SHA-256), `signature_set` (list of
{signer_domain, key_id, signature}), plus per-kind fields.

- Signed bytes: `"choir-receipt-v1\0" || SHA-256(canonical payload)`
  (`receipt.go:19,193-200`). The payload is RFC 8785 canonical JSON of
  everything except `canonical_payload_sha256` and `signature_set`; so
  `required_signers` is signed, the signatures are not.
- Algorithm identifier: none. The digest is named in a field name
  (`canonical_payload_sha256`); the signature algorithm is implied by the
  verifier (`receipt.go:216,223`, `KeyResolver` returns `ed25519.PublicKey`).
- Multi-signature: yes in structure. Verification requires every listed
  required signer to verify (`receipt.go:204-228`), which is an AND: a
  hybrid (Ed25519 and a post-quantum signature) can be expressed as two
  required signers, if the verifier and the resolver learn the second
  algorithm. Today they cannot: the signature is length-checked to 64
  bytes and the resolver type is Ed25519.
- Cannot add a signature to an existing receipt: `required_signers` is in
  the digest. A new algorithm for old history needs a new receipt kind
  that commits to the old receipt's digest or to a head.
- Versioning: `receipt_version` exactly 1; a version-2 receipt is refused
  by current verifiers (`receipt.go:177`). Many receipt kinds additionally
  fix their kind-field set: "every guest release verifies it with an exact
  count at replay, so a receipt with one more field stops every computer
  that holds it from booting" (`event_receipt.go:7-12`); a variant with two
  extra fields exists "signed and on tapes for good"
  (`event_receipt.go:21-26`). So an old guest release refuses new shapes.
  Staged rollout: new verifiers first (accept both), then new signers.
- Key distribution: by id to key, never from the receipt. The host store
  `control_key_history` (domain, computer, key_id to public key, status,
  activation and invalidation sequence and time, replacement id; resolver
  `platform/control_keys.go:33-60`) is the trust anchor for event
  receipts; a compiled-in, repository-reviewed platform-control trust key
  and its key id are in `computerevent/appender.go:1873-1874` ("Rotation
  requires a reviewed overlap policy before either value changes",
  `appender.go:1871-1872`); the bundle importer takes that pinned key plus
  operator-supplied trust files, refusing a key whose id does not match
  its hash (`bundle/trust.go`, header comment). The key id is a 64-bit
  prefix of SHA-256 (`platform/signing.go:84`,
  `selfdevprotocol/verifier_key.go:79-82`, `receiptsigner/signing.go`), so
  an id is a label, not a binding; the pin compares key bytes
  (`verifier_key_pin.go:83`). Rotation exists as revoke-with-replacement
  and cutoffs (`control_keys.go:107-120`, `bundle/trust.go`); a compromised
  key is removed outright because "no cutoff contains it".

### 3.2 The verifier key pin and re-pin

- The host pins one `verifier-control` key per computer in
  `control_key_history`; a checkpoint signed by another key is refused
  (`selfdevprotocol/verifier_key.go:15-24`, constant
  `CheckpointRefusalVerifierKeyNotPinned`). First use pins when the host
  holds the computer's genesis (state `unpinned`,
  `verifier_key.go:36-41`; `verifier_key_pin.go:53-92`).
- Re-pin: the owner's act, `RepinVerifierKey` (`verifier_key_pin.go:98`),
  requires an owner-act receipt (kind `computer.verifier.repin`,
  `owneract.go`, `ActVerifierRepin`) whose subject binds the new key id,
  public key, the key it replaces and a reason
  (`verifier_key.go:104-112`); corpusd then signs a `VerifierKeyPinned`
  receipt (`verifier_key_pin.go:181`) that the guest records on its tape.
  A prior revoked key can be re-activated (opens a new window). The
  preflight is read-only (`verifier_key_pin.go:53`).
- The host's re-pin therefore depends on two Ed25519 layers: the proxy's
  owner-act key (5-minute receipts) and the corpusd receipt.
- Guest key custody: raw Ed25519 private key file, mode 0600, owner-checked
  (`receiptsigner/signing.go:178-200`); a key generated over a lost disk is
  recorded in a provenance file and the host's pin decides
  (`signing.go:34-42`).
- This is a trust-on-first-use pin plus owner-authorised replacement; no
  algorithm field in the pin row (`public_key` blob must be 32 bytes,
  `control_keys.go:76`, `:139`).

### 3.3 Short-lived bearer formats

- Computer capability: `b64url(JSON).b64url(sig)`; the JSON has
  `version: 1` (required, `event_capability.go:41`), scopes, expiry,
  `revocation_epoch`, nonce; signature must be 64 bytes
  (`event_capability.go:98`); domain prefix
  `choir-computer-capability-v1\0` (`event_capability.go:21`). Verifier key:
  one public key held by the verifier object (`event_capability.go:80-83`).
  TTL 30 minutes (`:18`), so no history problem. Algorithm change = a
  version bump plus new verifier code; DisallowUnknownFields is on
  (`:109`-ish decoder), so old verifiers refuse new fields.
- Credential envelope: `version: 1`, inline `signing_public_key` and
  `signing_key_id` (`credential_envelope.go:35-47`) but verified against the
  key the service already holds, not the inline one
  (`credential_envelope.go:74-95`); TTL cap 15 minutes (`:24`).
  The guest's bearer and nonce are `HMAC-SHA256(Ed25519 seed, label ||
  request commitment)` (`credential_envelope.go:397-399,456-463`): the
  signing key's seed is also a PRF key. Changing the signing algorithm
  changes the seed and so every derived bearer; the two roles should be
  separated in a design.
- Access JWT: `alg` EdDSA enforced (`handlers.go:1509`); public key read
  from a file by the proxy (`internal/proxy/config.go:40,268-290`), which
  parses an OpenSSH-format key. No `kid`.
- Owner-act receipt: a receipt (3.1) with fixed signer domain
  `host-owner-act`, key id from SHA-256 prefix, `Verifier` pins exactly one
  key (`owneract.go:229-243`); TTL 5 minutes; rotation = new key id.

### 3.4 Site seam signatures

- Relay to ingress: signed string starts with the literal
  `choir-home-relay-v2` (`siterelay/proto.go:187`), length-prefixed fields,
  signature in a header; the key itself rides in a header (`HeaderKey`) and
  home checks that its id equals the id enrolled for that site
  (`siterelay/ingress.go:135`). The id is `"ed25519:" + hex(SHA-256(pub))`,
  full 256 bits and carrying an algorithm label (`proto.go:130-133`): the
  only identifier in our own formats that names its algorithm. Enrolment
  stores that id (`placement/enroll.go:22-30`). The body is not covered
  and a test pins that as the stated design (`proto.go:176-182`).
- Home to site: `choir-site-forward/v1` context string
  (`siteforward/forward.go:54`); optional key-id header; Ed25519.
- Instruction: JSON `{op, method, uri, computer, epoch, site, issued_at,
  expires_at, nonce, body_sha256}` signed raw; site holds home's public key
  as a PKIX PEM file (`vmctl/site_instruction.go:216-230`); nonces held only
  in memory, with a NotBefore at the site's start to stop replay after a
  restart (`site_instruction.go:120-131`). No version field in the JSON.
- All three are authenticity-only, live-only. The tunnel under them
  (WireGuard) is B1.

### 3.5 Version manifest attestation

`signing.go:21-134`: payload `{"schema":"choir.platform.version_manifest_
attestation.v1","manifest_hash":...}` signed Ed25519; the public key is
"published beside each version's signature" (`signing.go:24-26`), so a
reader who trusts the published key trusts the platform's claim; the key
id is a 64-bit prefix; "rotation is out of scope for this slice". Signing
happens at `platform/service.go:527`. `VerifyManifestSignature` has no
caller in non-test code (grep over `cmd`, `internal`, `frontend/src`,
`mobile`): the verification is available but unused in the application
today. This format keeps published records for years, so it is the clearest
case where a forged old signature would matter once the key is public.

### 3.6 Escrow wrap

`WrappedKey` JSON (`keyescrow.go:55-67`): `version` 1 (checked in
`OpenDEK`, which refuses any other version or protector,
`keyescrow.go:~125`), `protector`
("custodian", "passkey_prf", "offline_capsule" constants), `computer_id`,
`ephemeral_pub` (checked `len == 32`), `nonce`, `ciphertext`, `key_digest`.
No KEM identifier; the ephemeral public key slot is a 32-byte X25519
point, and a KEM ciphertext (ML-KEM-768 ciphertext is 1088 bytes: from
training data, unverified) would not fit that check. A second protector or a
`WrapVersion 2` is the agility path; `ParseWrappedKey` uses
DisallowUnknownFields (`keyescrow.go:~158`). The `protector` field is the
nearest thing to an algorithm identifier. Escrow public key distribution:
the guest asks the host over the guest link and does not pin it
(`autoputer/key_escrow.go:129-141`, handler `key_escrow_http.go:66`).
Every delivery is also appended to the transparency log (28).

### 3.7 Releases, packages and epochs (what is signed, what is not)

- Guest release policy: `nix/guest-release-policy.json` holds
  `security_epoch` (128 today), `guest_abi`, `guest_abi_min`; rules in
  `nix/guest-release-policy.md`; enforced by
  `scripts/check-guest-security-epoch` (commit-range check, trailers).
  Written into `release.json` by `flake.nix:765-808`, with a `floor_digest`.
  No signature. Integrity is the git history and the CI deploy path.
- Package releases: id is "the sha256 of its canonical record"
  (`pkgrelease/record.go:59,209`); blobs by sha256 and length
  (`record.go:100-131`); `apppackage` behaviour surface by sha256
  (`apppackage/surface.go:263,294`). The owner publishes a release by an
  owner-act receipt (`owneract.ActPackagePublish`), so the signature of a
  release is the 5-minute receipt of the proxy key bound to the release id
  in its subject; the release record itself carries no signature.
- Guest closure import: `internal/updater/closure.go:40-49` documents that
  the NAR export format is accepted unsigned (signature flag must be 0) and
  that authenticity comes from the store path's own hash and a binding to
  the release manifest. Nix substituter keys are B1.
- Bundle authenticity (`docs/design/bundle-authenticity-2026-10-31.md`):
  built as `internal/bundle` and `cmd/choir-bundle`; trust set as in 3.1;
  `docs/current-architecture.md:275` says it is on main and that "whether it
  runs today was not checked"; I did not check either.
- Mac device key release (`docs/design/mac-device-key-release-2026-11-01.md`):
  design only; the status line reads "design v3 ... the build is tier 2". No
  code under `cmd` or `internal` names a device key for this. The built
  analogue is the realization delivery (16).
- Derived key marks (`docs/design/derived-key-marks-2026-11-01.md`): built
  (`internal/objectgraph/derived_key_marks.go`) but it is a SHA-256
  fingerprint of a family definition (`:49`), not a signature or a MAC.
- Disclosure gate (`internal/disclosure/rules.go`): zero crypto references.
- Snapshot sealing: "sealed" is XChaCha20-Poly1305 under a key derived by
  HKDF-SHA256 from the computer's DEK, with a deterministic nonce, per 4 MiB
  chunk (`snapshot.go:85`, `filecas.go:200-310`); the manifest of chunk
  digests is itself the private payload of the `snapshot_recorded` event,
  sealed by the same cipher (`snapshot.go:27-31`). The holder of the DEK is
  the guest; the host holds the escrow wrap and the sealed chunks.

### 3.8 Algorithm agility, one line each

| Format | Version field | Algorithm id | Second signature possible | Old records |
|---|---|---|---|---|
| Receipt | yes, int 1 | no | yes by structure (AND), not by code | immutable, fixed sets |
| Capability bearer | yes, 1 | no | no | live only |
| Credential envelope | yes, 1 | no | no | live only |
| JWT | n/a | `alg` header, EdDSA enforced | no | live only |
| Relay, forward | label `-v2` / `/v1` in signed string | key id carries `ed25519:` (relay) | no | live only |
| Instruction | none | no | no | live only |
| Manifest attestation | schema string `.v1` in payload | no | no | kept for years |
| Escrow wrap | yes, 1; `protector` | no | n/a | kept for years |
| Private artifact envelope | yes, 1 | cipher implied by media type | n/a | kept for years |
| Mike manifest signature | context `-v1` | yes: `algorithm: "ed25519"` | no | kept |

## 4. Hashes and commitments

| Object | Hash | Size | Truncation | Where |
|---|---|---|---|---|
| Event head and event digest | SHA-256 of canonical JSON | 256 | none | `computerevent/event.go:160-165`, `reducer.go:79` |
| Receipt payload | SHA-256 | 256 | none | `receipt.go:81,195` |
| Request, payload, state commitments | SHA-256 hex, validated by `IsSHA256` | 256 | none | `event.go:233-240`, `request.go:18,35` |
| Artifact reference | `artifact:sha256:` + 64 hex | 256 | none | `artifact_ref.go:10-20` |
| Tape store content address | SHA-256; segment digests; record CRC32C is an error check only | 256 | none | `tapestore/format.go:14,132,209,222-272` |
| Chunk CAS digest | SHA-256 of sealed bytes | 256 | none | `filecas.go:261,270` |
| Chunk nonce | HMAC-SHA256 truncated to 192 bits | 192 | yes, by design | `filecas.go:235-250` |
| Manifest root | SHA-256 | 256 | none | `filecas.go:180` |
| Snapshot page digest | SHA-256 with domain prefix | 256 | none | `snapshot.go:237-260` |
| Witness v3 | SHA-256 per table, plus schema hash | 256 | none | `witness_v3.go:5-9`, `computerversion/row_sorter.go:28,89,135` |
| Escrow transparency log | SHA-256 chain | 256 | none | `key_escrow.go:371-376` |
| Key ids | SHA-256 prefix | 64 bits (16 hex or 8 bytes) | yes | `platform/signing.go:84`, `verifier_key.go:79-82`, `owneract.go:117-120`, `appender.go:1885` |
| Site key id | SHA-256 | 256 | none | `siterelay/proto.go:130-133` |
| Take id | SHA-256 prefix | 64 bits | yes (identifier only) | `platform/takes.go:243-246` |
| Mail file name, mine reference (mobile) | SHA-256 prefixes | 128 bits, 32 bits | yes (names only) | `mobile/AutoradioLab/mail-store.ts:40`, `notebook.ts:77` |
| Package mirror checks | sha512, sha256, blake2b-256; sha1 accepted for old npm versions | 160 to 512 | none | `pkgmirror/server.go:329-340`, `npm.go:92-100` |
| Git object hash | SHA-1 | 160 | none | `capsule/source_snapshot.go:413` (git format, not ours) |

Notes. No Merkle tree exists in our Go code (grep: no match for a Merkle
structure in `cmd`, `internal`); chains are linear. No MD5 use except the
standard-library Go source map in `internal/gomodule/stdlib.go`, which is
data about Go modules. SHA-1 appears only for mirrored package checks and
git object ids. A 64-bit key id is below the 128-bit norm; since the
verifier loads the key by id and compares bytes at pin time, an id
collision matters only where an attacker can insert a key row, which needs
an owner act or platform authority. Quantum bounds (from training data,
unverified): Grover on a preimage of 256 bits leaves 2^128; collision finding
on SHA-256 is about 2^128 classically and not cheaper quantumly in
practice; 64-bit ids fall to a 2^32 Grover or 2^32 birthday search, so do
not use them as security anchors.

## 5. Symmetric encryption, KDFs, randomness, authentication

- Ciphers in use: XChaCha20-Poly1305 (`x/crypto/chacha20poly1305` `NewX`,
  256-bit key, 192-bit nonce, 128-bit tag): `computerevent/privacy.go`,
  `filecas.go`, `keyescrow/*.go`. `crypto/cipher`, `crypto/aes` are not
  imported by non-test Go code except `filecas.go` importing `cipher.AEAD`.
  No AES in Go code. AES-256-GCM appears on the phone and in Mike.
- KDFs: HKDF-SHA256 (`keyescrow.go:236`, `filecas.go:227,241,297`); argon2id
  (`auth/demo_account.go:187`, one demo credential file); no bcrypt, scrypt
  or PBKDF2.
- HMAC: SHA-256 for derived secrets, nonces, email address and code hashes
  (`auth/email_signin.go:156-162`), webhook verification (`maild/webhook.go:
  344-352`), operator tokens compared as SHA-256 digests with constant-time
  compare (`platform/key_escrow_http.go:320`, `packages_platform.go:129`),
  handle signatures in the Yaegi kernel (`yaegikernel/handles.go:142`).
- Key reuse worth recording: the corpusd Ed25519 private key (or seed) is
  also an HMAC key in two places (`platform/takes.go:257`,
  `platform/credential_envelope.go:397`).
- Randomness: security values use `crypto/rand` throughout
  (`receiptsigner/signing.go:150`, `keyescrow.go:~50`, `siterelay/proto.go:
  newNonce`, `auth/*`). `math/rand` appears in seven non-test files, all for
  retry jitter, sampling or index seeks (`agentcore/source_base_fetch.go:88`,
  `dbx/retry.go:21`, `actor/dispatcher.go:246`, `store/header_body_split.go:
  1297`, `platform/vector_import.go:385` (a seeded sample whose seed is from
  `crypto/rand`)); `gomodule/stdlib.go` and `trustharness/stats.go` are
  data and statistics. No problem found.
- Sessions: access token is a 5-minute EdDSA JWT with claims
  `sub, email, iat, exp, scope, am, ev` (`handlers.go:374-384`); refresh
  token is a UUIDv4 stored as SHA-256 (`handlers.go:406-420`), session 720 h
  (`config.go:125`); an email-method session is capped at 7 days; cookies
  HttpOnly, SameSite=Lax, Secure by config (`handlers.go:448-471`). No
  explicit CSRF token was found in `internal/auth` or the proxy handlers
  (SameSite=Lax and origin handling only; not fully traced: see section 8).
- API keys: `choir_sk_` plus 32 random bytes base64url (256 bits), stored
  as SHA-256 hex, with scopes, optional computer binding and expiry
  (`auth/store.go:1349-1358,1373-1403`). Device codes: `DeviceCodePrefix` +
  32 random bytes; user codes drawn from an alphabet with `rand.Int`
  (`auth/device_login.go:124-146`).
- Email sign-in: 8-digit code (about 26.6 bits) guarded by HMAC and attempt
  limits (`email_signin.go:187-193`, `rate_limit.go`); the link token is 32
  random bytes (`email_signin.go:325-340`).
- WebAuthn: go-webauthn default credential parameters list ES256, ES384,
  ES512, RS256, RS384, RS512, PS256, PS384, PS512 and EdDSA
  (`vendor/github.com/go-webauthn/webauthn/webauthn/
  registration_credential_parameters.go:10-50`); attestation conveyance is
  `none`; user verification required for login in the app and deletion
  ceremonies (`auth/app_ceremony.go:237`, `deletion_handlers.go:227`).
  A PRF extension is requested for PRF-capable credentials
  (`handlers.go:711-725`); the PRF secret wraps the owner root key (21).
- The gateway: provider credentials are host-side; guests hold only
  gateway-issued tokens whose hashes persist (`gateway/config.go:3-15,44`);
  I found no encryption of provider credentials in the Go code, and read no
  credential files. Custody is B1.

## 6. Mobile (mobile/) and web frontend

- iOS, Keychain: the sign-in key (bearer API key `choir_sk_`), its id and
  the computer id are Exact secrets stored as Keychain generic passwords,
  `kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly`
  (`mobile/AutoradioKit/Sources/AutoradioKit/Choir/ChoirClient.swift:77-100`;
  Exact store described `mobile/AutoradioLab/api.ts:54-58`). No Secure
  Enclave or biometric access control found.
- iOS mail seal: AES-256-GCM through CryptoKit, 256-bit random key in its
  own Keychain item, never returned to shared code, AAD = kind and id
  (`AutoradioKit/Sources/AutoradioKit/Choir/MailSeal.swift:4-52`); shared
  code calls it through an app-module op (`mailSeal`, `mailOpen`).
- Exact shared code has `crypto.subtle` digests and ECDSA, and "refuses
  AES" (`AutoradioLab/mail-seal.ts:3`); it uses SHA-256 only
  (`mail-seal.ts:12`, `api.ts:325`, `takes.ts:259`). There is also a
  hand-written pure-TypeScript SHA-256 (`AutoradioLab/notebook.ts:54-60`)
  used for a short reference; not a security boundary.
- Models: SHA-256 pins per file and length checks; download refused on
  mismatch (`AutoradioKit/Sources/AutoradioKit/ModelPins.swift:122`,
  `ModelStore.swift:283`, Android `exact-package/android/
  ModelDownloadManager.kt:71-92,164`). The pin list ships in the app
  binary, so authenticity is the app's own code signature (store
  signing), not a separate signature on models. Bundled models under
  100 MB (`docs/current-architecture.md:191`).
- Passkeys: the system passkey UI through `@exact/passkeys`, same relying
  party as the web (`AutoradioLab/passkey-ceremony.ts:1-12`); no app-held
  asymmetric key.
- Certificate pinning: none found in Swift or Kotlin (grep for pinning,
  `SecTrust`, `URLSessionDelegate`, `CertificatePinner`, network security
  config). TLS is whatever the platform does (client side of B1's edge).
- Android: no Keystore code. `docs/reference/AUTORADIO-ANDROID-PARITY.md`
  lists sign-in, mail cipher and wipe as "blocked", "No Android mail
  cipher", "Android Keystore" owed. Kotlin does SHA-256 for model pins.
- Anything signed on the phone: nothing of ours. The phone verifies
  nothing signed by us beyond TLS and the SHA-256 model pins.
- Web frontend: `crypto.subtle.digest('SHA-256')` verifies package digests
  before load (`frontend/src/lib/apps/packages.ts:386-387`);
  `crypto.getRandomValues` for a binding and an auth nonce
  (`frontend/public/desktop-bridge.html:143`, `frontend/src/lib/auth.js:93`).
  No `crypto.subtle` sign, encrypt or import. No `integrity=` (SRI)
  attributes in `frontend/index.html` (grep).

## 7. Mike (read only, `~/Dev/mike`)

What it is: "an open-source AI agent for knowledge work: research,
analysis, writing and documents", self-hostable, used from the web, Word, an
iPhone or a Mac, against models the operator chooses, including private
and hardware-attested ones; a fork of an open-source legal AI platform
(README.md:1-25). Backend is TypeScript on Postgres 17 with GoTrue for auth
(`docker-compose.yml:13,34`); there is a Capacitor mobile app, a Swift
computer helper and a Rust helper (`computer-helper-rs`). Last commit read:
`66b5b7f0`.

| Area | Mechanism | Where | Algorithm and sizes | Library | Quantum |
|---|---|---|---|---|---|
| Sign-in and sessions | GoTrue (Supabase auth server), email, Google OAuth, SAML, TOTP MFA | `docker-compose.yml:32-62`, `docs/authentication.md:3-24` | JWT secret symmetric by configuration (`GOTRUE_JWT_SECRET`, expiry 3600 s); the backend validates a token by asking GoTrue (`backend/src/middleware/auth.ts:140`, `getUser`) rather than verifying a signature locally | `supabase/gotrue:v2.189.0`, `@supabase/auth-js ^2.117.2` | S for the JWT; the algorithm is GoTrue's (not read) |
| Browser session | HttpOnly cookie, chunked past 3180 chars, SameSite lax (none for the Word add-in, partitioned) | `backend/src/lib/authSession.ts:22-82` | n/a | `cookie` | n/a |
| Add-in handoff | single-use ticket: 32 random bytes, stored as SHA-256; session sealed AES-256-GCM with key from scrypt of a secret, AAD binds user, ticket hash, request and origin | `backend/src/lib/authHandoff.ts:28-35,58-62,116,127` | AES-256-GCM, 96-bit random IV, scrypt 32-byte key | Node `crypto` | S |
| Download tokens | HMAC-SHA256 signed URL tokens, constant-time compare | `backend/src/lib/downloadTokens.ts:37-62` | HMAC-SHA256 | Node `crypto` | S |
| Device tokens (computers) | 32 random bytes with prefix, stored as SHA-256 | `backend/src/modules/computers/computers.devices.ts:51,97` | SHA-256 | Node `crypto` | S |
| Connector credentials at rest | encrypted with `MCP_CONNECTORS_ENCRYPTION_SECRET` | `backend/src/lib/mcp/client.ts:29-89`; `docs/connectors.md:103` | AES-256-GCM | Node `crypto` | S |
| OAuth state and PKCE | 24 or 32 random bytes, SHA-256 challenge | `backend/src/lib/integrations/googleWorkspaceAuth.ts:233-251`, `lib/mcp/oauth.ts:521` | SHA-256 | Node `crypto` | S |
| Signing | project export manifests signed Ed25519, optional; raw 32-byte seed in `MANIFEST_SIGNING_KEY`; context `mike-project-manifest-v1`; signature object has `algorithm`, `key_id`, `public_key`, `value`; manifest digest named `{algorithm:"sha256"}` | `backend/src/lib/manifestSigning.ts:3-20,36-66,195` | Ed25519, SHA-256 | Node `crypto` | A; agility present |
| Hardware attestation of model gateways | verifies Intel TDX DCAP quote v4 (ECDSA P-256), chain to a pinned Intel SGX root by SHA-256 fingerprint, QE identity; replays measured events with SHA-384; checks a pinned compose; pins the gateway TLS connection by SPKI SHA-256 | `backend/src/lib/llm/attestation/tdx.ts:1-30,69`, `aci.ts:103-111,161,172,204-233,345` | ECDSA P-256, SHA-256, SHA-384; TLS SPKI pins | Node `crypto` `X509Certificate` | A for the quote chain (Intel's keys); C of the traffic depends on the TLS to the gateway (not read) |
| Attestation receipts | Ed25519 signature over RFC 8785 JSON of a receipt, 64 bytes, key looked up by `key_id` from the attested keyset; `api_version: "aci/1"` | `backend/src/lib/llm/attestation/aci.ts:301-320` | Ed25519 | Node `crypto` | A |
| TLS termination | by the operator's proxy at both public origins; production startup enforces HTTPS and secure cookies | `docs/deployment.md:200-236` | not in the repo's compose | n/a | C: B1-style question |
| Database encryption | none in the repo's compose (stock `postgres:17.6` image); no `sslmode` in backend source (grep); deletion policy discusses per-chat keys only as an option | `docker-compose.yml:13`, `docs/deletion-policy.md:60,79` | n/a | n/a | n/a |
| End-to-end encryption | none found | grep over backend and docs | n/a | n/a | n/a |
| Password hashing | inside GoTrue (not in Mike's code); minimum length 10 | `docker-compose.yml:55` | not read | GoTrue | S |
| Mobile keystore | no Keychain or Keystore code of Mike's own found in `mobile/ios/App/App`, `mobile/android/app/src`, `mobile/plugins` or `computer-helper/Sources`; the speech plugin pins model files by SHA-256 (`mobile/plugins/speech/ios/Sources/MikeSpeechPlugin/VoiceModels.swift:8,263-268`) | | SHA-256 | CryptoKit | S |
| Rust helper | `computer-helper-rs/Cargo.lock` carries rustls 0.23.46, rustls-webpki 0.103.16, ring 0.17.14 | `Cargo.lock:1007-1058` | TLS client | rustls, ring | C and A depend on rustls defaults (not read) |

Mike's own code has no post-quantum primitive (searched docs, goals,
research_notes, reports for post-quantum, ML-KEM, Kyber: no match).
Mike's manifest signature is the one signed format that already names its
algorithm; it is a possible model for ours. No secret values were read or
printed; the compose file's demo values were not recorded here.

## 8. Unknown from the code

- Production key lifetimes and rotation history: not in the code. The
  platform-control and escrow keys are provisioned files; whether any has
  ever been rotated in production is unknown. The code says rotation of the
  platform key is not implemented in the signing file
  (`signing.go:25`) while `control_keys.go` supports revoke and replace.
- Where escrow wrap records are stored and whether they enter the backup:
  `keyescrow.go:63` says the platform store persists them; table and backup
  scope not read (backup scope is B1).
- Whether bundle authenticity (`cmd/choir-bundle`, `internal/bundle`)
  is run in production: `docs/current-architecture.md:275` says it was not
  checked; I did not check.
- What Go 1.26 does by default for TLS key exchange on our outbound
  connections (no code sets it); primary source needed (Go release notes).
- Whether the proxy sends or checks any CSRF token beyond SameSite: not
  traced beyond `handlers.go:448-471` and a grep of the proxy.
- go-webauthn's behaviour on a COSE algorithm outside its list (a future
  post-quantum COSE identifier): not read.
- The algorithm GoTrue uses to sign its JWTs in the deployed Mike (only
  the configured shared secret is visible); how Mike's backend authenticates
  to GoTrue beyond `getUser`.
- The gateway's TLS to model providers and Mike's TLS to model lanes.

## 9. Not found

- Any use of ecdsa, rsa, ecdh, AES, crypto/tls or crypto/x509 for TLS in our
  Go code (x509 is used only to read PKCS#8 and PKIX PEM key files:
  `owneract.go`, `siterelay/proto.go:135-160`, `vmctl/site_instruction.go:
  195-230`, `siteforward/forward.go`).
- age, nacl, secretbox, sealed boxes, HPKE, COSE or JOSE of our own,
  minisign, cosign, sigstore, paseto: not present (grep over cmd,
  internal, nix, scripts; the only signing tool strings in scripts are
  openssl key generation hints and CI workflow text).
- A signed epoch record, a signed release manifest or a signed package
  release: not found; see 3.7. The witness host signs nothing.
- Android Keystore, Android certificate pinning, iOS certificate pinning:
  not found.
- Merkle trees in our code: not found.
- SRI hashes in the web front end: not found.
- A verifier call for `VerifyManifestSignature` in non-test code: not found.

## Sources

All sources are files of the lane or of the Mike checkout, read 2026-12-09
(**verified**), cited inline by path and line. Quantum-attack statements
marked "from training data, unverified" have no source here; B-series and
C-series appendices should supply NIST and vendor primary sources.
