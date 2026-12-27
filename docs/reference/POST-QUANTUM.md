# Post-quantum cryptography: what we rely on and what we would call

Reference page (convention: [README.md](README.md)). Read 2026-12-09 by a
research program; nothing here is built. The report is
[../research/postquantum-2026-12-09/README.md](../research/postquantum-2026-12-09/README.md);
the detail is in its appendices C and D. Code lines drift.

Marks: **verified** (primary source opened by the author of this page on
2026-12-09, through a fetch tool that summarises with a small model, so a
quoted line is from a summary); **verified-appendix** (verified by the
appendix author the same day, not re-opened here); **relayed-unverified**.

## 1. Go standard library

Our pin: `go 1.26.2`, `toolchain go1.27.5` (go.mod:3,5; **verified**,
read in the lane 2026-12-27). The toolchain is Go 1.27.5, so `crypto/mldsa`
and the ML-DSA support in `crypto/x509` and `crypto/tls` are **available to
us**; the language floor remains `go 1.26.2`.

| Package or setting | Since | Fact | Mark |
|---|---|---|---|
| `crypto/mlkem` | 1.24 | ML-KEM-768 and ML-KEM-1024 (FIPS 203) | **verified** go.dev/doc/go1.24 |
| `crypto/tls` `X25519MLKEM768` | 1.24 | on by default when `Config.CurvePreferences` is nil; `GODEBUG=tlsmlkem=0` reverts it | **verified** go1.24 |
| `CurvePreferences` order | 1.24 | order is ignored; the contents only decide which exchanges are enabled when the field is populated | **verified** go1.24 |
| `SecP256r1MLKEM768`, `SecP384r1MLKEM1024` | 1.26 | on by default; "disabled by setting Config.CurvePreferences or with the `tlssecpmlkem=0` GODEBUG setting" | **verified** go1.26 |
| `MLKEM1024` group | 1.27 | supported, only when added to `CurvePreferences` | **verified** go1.27 |
| `tlsmlkem=0` / `tlssecpmlkem=0` | 1.27 | now apply only to the default set; hybrids may be enabled explicitly in `CurvePreferences` despite them | **verified** go1.27 |
| `tlskyber` | 1.23, removed 1.24 | the old Kyber draft setting; not to be used | **verified** go1.27 |
| `crypto/hpke` | 1.26 | RFC 9180 "including support for post-quantum hybrid KEMs" | **verified** go1.26 |
| `crypto/mldsa` | 1.27 | FIPS 204 | **verified** go1.27 |
| `crypto/x509`, `crypto/tls` ML-DSA | 1.27 | x509 handles ML-DSA keys and signatures; TLS 1.3 gets `tls.MLDSA44`, `MLDSA65`, `MLDSA87` signature schemes | **verified** go1.27 |

Not stated by the 1.26 notes: the default order of the three hybrid groups
(it lives in `crypto/tls`). The 1.26 page does not name `X25519MLKEM768`.

**crypto/hpke** (pkg.go.dev at go1.27.5, **verified**; the page gives no
"since" per function, so the per-KEM release is **not found**). KEM
constructors, all `func X() KEM`: `MLKEM768`, `MLKEM1024`,
`MLKEM768X25519` (X-Wing), `MLKEM768P256`, `MLKEM1024P384`; classical:
`DHKEM(curve ecdh.Curve)`; lookup `NewKEM(id uint16)`. Key wrappers:
`NewHybridPrivateKey`, `NewHybridPublicKey`, `NewMLKEMPrivateKey`,
`NewMLKEMPublicKey`, `NewDHKEMPrivateKey`, `NewDHKEMPublicKey`. No
exported constants. KDFs, AEADs: appendix D section 2 (verified-appendix).

**crypto/mldsa** (pkg.go.dev at go1.27.5, **verified**). Parameter sets
`MLDSA44()`, `MLDSA65()`, `MLDSA87()` (type `Parameters`). Shape:
`GenerateKey(params)`, `NewPrivateKey(params, seed)`,
`NewPublicKey(params, encoding)`; `*PrivateKey` implements `crypto.Signer`;
`Sign` (hedged), `SignDeterministic`, `Verify(pk, msg, sig, opts)`.
Seeds: yes, 32 bytes, and `PrivateKey.Bytes()` returns the seed. Context
strings: `Options{Context string}`, at most 255 bytes, must match at verify.
External-mu: yes, `opts.HashFunc()` returning `crypto.MLDSAMu` means the
message is a pre-computed mu (RFC 9881); no other prehash mode is listed.
Unavailable under FIPS module v1.0.0, available with v1.26.0 or later.

**FIPS 140-3 module** (go.dev/doc/security/fips140, **verified**): v1.0.0,
CMVP #5247, CAVP A6650, in Go 1.24.8, 1.25.2, 1.26; v1.26.0, CMVP #5581,
CAVP A8028, in Go 1.26.12, 1.27.5, 1.28. v1.26.0 "Implemented ML-DSA"; the
page does not mention ML-KEM (the Go blog post of 2025-07-15 says the ML-KEM
exchange is validated: **verified-appendix**). Select with
`GOFIPS140=v1.26.0`. Our toolchain 1.27.5 carries v1.26.0; the 1.26 line
first carries it in 1.26.12.

### Sizes (bytes)

| Algorithm | Public key | Ciphertext or signature | Mark |
|---|---|---|---|
| ML-KEM-768 | 1184 | 1088 | **verified-appendix** (FIPS 203) |
| ML-KEM-1024 | 1568 | 1568 | **verified-appendix** |
| ML-DSA-44 | 1312 | 2420 | **verified** (pkg.go.dev) |
| ML-DSA-65 | 1952 | 3309 | **verified** (pkg.go.dev) |
| ML-DSA-87 | 2592 | 4627 | **verified** (pkg.go.dev) |
| SLH-DSA-128s | 32 | 7856 | **verified-appendix** (FIPS 205); no Go stdlib support, no Go proposal found |
| X-Wing (ML-KEM-768 + X25519) | 1216 | 1120 | computed by concatenation, confirmed by the age spec (appendix C) |

## 2. OpenSSH

All from openssh.org/releasenotes.html, read 2026-12-09 (**verified**; the
page is very long and only the first 100000 characters, which cover 10.0 to
10.6p2, were read).

- `mlkem768x25519-sha256` is the default key agreement since 10.0
  (2025-04-09).
- 10.1 (2025-10-06) added the warning when a non-post-quantum key agreement
  is negotiated, controlled by the `ssh_config` option `WarnWeakCrypto`,
  default on. 10.6 (2026-10-06) added `WarnWeakCrypto` to `sshd_config`,
  default on, logging when a client uses a non-post-quantum agreement.
- Hybrid signature: first appeared in **10.4** (2026-07-06) as "experimental
  support for a composite post-quantum signature scheme that combines ML-DSA
  44 and Ed25519", "not enabled by default", key made by `ssh-keygen -t
  mldsa44-ed25519`. The notes do not call it compile-time gated and do not
  print its 10.4 wire name; the 10.6 notes say the experimental form used
  the `@openssh.com` vendor suffix.
- **10.6** enabled `ssh-mldsa44-ed25519` (no suffix), "no longer uses the
  `@openssh.com` vendor extension suffix", and says keys from the
  experimental support must be regenerated or removed. 10.6p2 (2026-11-05)
  allowed it as a CA signature algorithm. The notes do not say whether it is
  in the default algorithm lists in 10.6.
- 10.3 (2026-04-02) and 10.5 (2026-08-11) have no matching item.

**Verified: observed with `ssh -v` and `ssh -Q key` on 2026-12-09** (by the
lead): the Mac's client (OpenSSH 10.5) negotiates `mlkem768x25519-sha256`
with both servers; one server runs 10.5 and one 10.3; `ssh -Q key` on 10.5
lists `ssh-mldsa44-ed25519@openssh.com` and its certificate form; 10.3
lists neither. This agrees with the notes: the suffixed name is the
experimental 10.4 form, present in 10.5 and not yet renamed. It disagrees
with appendix C (section 2, SSH row: "10.3 experimental ... 10.5 enabled")
and agrees with appendix D section 6 (10.4 experimental, 10.6 enabled).
Consequence: any key made on 10.4 or 10.5 must be regenerated for 10.6.

## 3. age

We do not use age today (no match in nix/ or go.mod; verified-appendix).

- v1.3.0 (2025-12-27, **verified**, GitHub API): native post-quantum
  recipients "based on HPKE with a hybrid ML-KEM-768 KEM"; recipients
  `age1pq1...`, identities `AGE-SECRET-KEY-PQ-1...`, `age-keygen -pq`; older
  clients use the optional plugin `age-plugin-pq`. That the hybrid partner is
  X25519 (the `mlkem768x25519` identifier, X-Wing) is **verified-appendix**
  from the C2SP spec, not re-read.
- v1.4.0 (2026-12-01, **verified**): "`age-keygen` now defaults to
  post-quantum keys. `age` now warns on any use of legacy non-PQ keys."
  Hardware-tag recipients `age1tag1...`, `age1tagpq1...` now make
  `p256tagv2` and `mlkem768p256tagv2` stanzas.
- The CHANGELOG.md path returned 404; the release bodies were used instead.

## 4. WireGuard and Rosenpass

WireGuard has no post-quantum handshake. The protocol page
(wireguard.com/protocol, **verified**) says only: "If an additional layer
of symmetric-key crypto is required (for, say, post-quantum resistance),
WireGuard also supports an optional pre-shared key that is mixed into the
public key cryptography"; with none, the value is 32 zero bytes. The page
does not say how the key is distributed. So the preshared key is symmetric,
must be shared out of band, and protects a recorded handshake only as long
as it stays secret. This is the measure for our host seam
(nix/choir-site-seam.nix:474-500); adding it touches the seam (red class).

Rosenpass: nixpkgs rev in our flake carries 0.2.3 (**verified-appendix**).
It feeds WireGuard a fresh preshared key about every two minutes; its
README names symbolic analysis and a cryptographic proof still in progress;
no third-party audit found (**verified-appendix**). **Not recommended yet.**

## 5. Not recommended

- **Cloudflare CIRCL.** Its README: "We recommend to take caution before
  using this library in a production application since part of its content is
  experimental" (**verified**). Not a dependency of ours; no audit found.
- **liboqs.** README: "WE DO NOT CURRENTLY RECOMMEND RELYING ON THIS LIBRARY
  IN A PRODUCTION ENVIRONMENT OR TO PROTECT ANY SENSITIVE DATA" (**verified**).
  A C library (compiler, CMake, Ninja), so Go use means cgo, which we do not
  use.
- **A pure ML-KEM TLS group.** `draft-ietf-tls-mlkem` is Informational, in the
  RFC Editor queue, contested by one working-group member; the standard-track
  mechanism is the hybrid, RFC 10024 (relayed-unverified here; appendix C
  verified it at the RFC Editor and datatracker). Go offers none by default
  anyway.

## How we call it

Today: nowhere in our own code. We rely on defaults, which stay on only
because of these facts (grep of the lane, 2026-12-09, **verified**):

- No non-test Go file under `cmd/` or `internal/` builds a `tls.Config`,
  sets `CurvePreferences`, or sets `GODEBUG` tlsmlkem, tlssecpmlkem or
  `//go:debug`. A vendored dependency could still set its own.
- No `KexAlgorithms` string in `nix/` or `flake.nix`.
- No `curves` string in `nix/` or `flake.nix`; the Caddy config states
  "automatic HTTPS, no tls directive" (nix/choir-home.nix:639).
- Caddy's own default list is explicit and starts with `x25519mlkem768`
  (verified-appendix, Caddy v2.11.7), so an explicit `curves` line that
  omits it would turn the hybrid off.
- `x/crypto/ssh` v0.57.0 is vendored and lists `mlkem768x25519-sha256` first
  (vendor/golang.org/x/crypto/ssh/common.go:61-62; verified-appendix); we
  only parse keys with it (internal/proxy/config.go:17, internal/auth/keys.go:8).

## The rules we follow

1. Hybrid for key exchange; never a pure post-quantum group.
2. The standard library before any third-party cryptography.
3. No cgo.
4. Every new signed or sealed format carries an algorithm identifier.
5. Do not set `CurvePreferences`, `KexAlgorithms` or Caddy `curves` without
   re-reading this page.
6. A figure is re-read at the primary source before a change relies on it.

## Mistakes already made

None yet. Two researcher disagreements this page settles:

- OpenSSH hybrid signature: appendix C says experimental in 10.3 and enabled
  in 10.5; appendix D says experimental in 10.4 and enabled in 10.6. The
  release notes and the `ssh -Q key` observation both support D. Appendix C
  section 2 (SSH row) is wrong.
- Whether `crypto/mldsa` is usable at 1.26: appendices agree it is not; it
  first ships in 1.27.

## Sources, with fetch dates

All fetched 2026-12-09; Go pin and 1.27.5 facts re-read 2026-12-27.

- https://go.dev/dl/?mode=json (go1.27.5 source hash, 2026-12-27)
- https://go.dev/doc/go1.24 ; /doc/go1.26 ; /doc/go1.27
- https://go.dev/doc/security/fips140
- https://pkg.go.dev/crypto/mldsa ; https://pkg.go.dev/crypto/hpke (go1.27.5)
- https://www.openssh.org/releasenotes.html (first 100000 characters)
- https://api.github.com/repos/FiloSottile/age/releases ;
  https://github.com/FiloSottile/age/releases/tag/v1.3.0
- https://www.wireguard.com/protocol/
- https://github.com/cloudflare/circl ;
  https://github.com/open-quantum-safe/liboqs
- Appendices C and D of the research report (secondary to this page).
