# Appendix D: Libraries, and what is already post-quantum in our pins

Read 2026-12-09. Research only; nothing was built, evaluated or installed.
Marks: **verified** (read in the primary source today), **relayed** (a
secondary source says so), **not found**. Our code is cited as file:line in
the lane `.lane/trees/pq-research` (HEAD 9534fa11837e).

## 0. Our pins (read from the lane)

| Item | Pin | Where |
| --- | --- | --- |
| Go language | `go 1.26.2` | go.mod:3 |
| Go toolchain | `toolchain go1.26.10` | go.mod:5 |
| Go toolchain in nix | 1.26.10, built by an override of nixpkgs `go_1_26` when nixpkgs is older | flake.nix:74-100 (`choirGoRelease`) |
| golang.org/x/crypto | v0.57.0 (vendored) | go.mod:24, vendor/modules.txt:1075 |
| filippo.io/edwards25519 | v1.1.1, indirect, the only filippo.io module | go.mod:34, go.sum:1-2 |
| cloudflare/circl | not in go.mod, go.sum or vendor/ | grep of the three |
| pgx | v5.7.5 | go.mod:17 |
| go-webauthn | v0.16.4 | go.mod:13 |
| nixpkgs | rev fe13242281a67641c0102cdb1087f0ebe586c7df | flake.lock |
| nixpkgs-kernel | rev 02c087f3fe67 (kernel and Firecracker only) | flake.lock |
| iOS minimum | iOS 18.0 (Swift package `.iOS(.v18)`, `.macOS(.v15)`) | mobile/AutoradioKit/Package.swift:9; mobile/AutoradioLab/app.json (`minimumOS` "18.0", macOS "15.0") |
| Android minimum | not set (`"android": {}`) | mobile/AutoradioLab/app.json:32 |

Facts about our Go code that decide most of the "free" answers:

- No Go file outside tests builds a `tls.Config`, sets `CurvePreferences`,
  or sets `GODEBUG`/`//go:debug` (grep of cmd, internal, vmctl, maild,
  corpusd, witness, nix, scripts: only X25519 uses are `curve25519.X25519`
  in internal/keyescrow/keyescrow.go:94,137,257 and
  internal/platform/key_escrow_http.go:50). So every Go TLS client and
  server uses the library defaults. (Hand-run grep today; a vendored
  dependency could still set its own config.)
- x/crypto/ssh is imported only to parse keys
  (internal/proxy/config.go:17, :282; internal/auth/keys.go:8, :23), not to
  open SSH connections.
- PostgreSQL connections use `sslmode=disable` on a unix socket and on
  loopback (internal/platform/config.go:16-17; nix/choir-home.nix:343-344).
  The replication peer link runs over a WireGuard tunnel
  (nix/choir-site-seam.nix:474, :660-686). `password_encryption =
  "scram-sha-256"` (nix/postgresql.nix, settings block).
- Caddy is the public edge when `choirHome.edge = "caddy"`
  (nix/choir-host.nix:294-298); the doc string says "automatic HTTPS, no tls
  directive" (nix/choir-home.nix:639). No `curves` or `protocols` string
  appears in nix/ or flake.nix (grep).
- restic is on the system path (nix/choir-site-tools.nix:43) and wraps an S3
  repository (nix/choir-site-s3-backup.nix:1-50). pgBackRest, age, sops,
  agenix: no match in nix/ (grep). Whether Cloudflare fronts the public
  names: not determinable from the repo (docs/platform-os-app-state.md:107
  only calls one domain "legacy DNS" needing Cloudflare authority).

## 1. Tables

### 1.1 Recommendation table (Go, no cgo)

| Need | First choice | Fallback | Why |
| --- | --- | --- | --- |
| KEM (ML-KEM-768/1024) | stdlib `crypto/mlkem` (Go 1.24+; ours 1.26.10) | none needed | in stdlib, ML-KEM in the Trail of Bits scope, in the FIPS module |
| Hybrid KEM | stdlib `crypto/hpke` hybrid KEMs (`MLKEM768X25519` = X-Wing, `MLKEM768P256`, `MLKEM1024P384`), Go 1.26+; or build X-Wing from `crypto/mlkem` + `crypto/ecdh` | `filippo.io/mlkem768/xwing`; CIRCL `kem/xwing` | stdlib first; the other two are non-stdlib code |
| Signatures, ML-DSA | `crypto/mldsa` + `crypto/x509` + `crypto/tls`: Go 1.27 (we are on 1.26) | `filippo.io/mldsa` (drop-in, standalone on older Go; no tagged release) | stdlib needs a Go bump; the standalone is the same code by the same maintainer |
| Hash-based signatures (SLH-DSA) | no stdlib; no Go proposal found | CIRCL `sign/slhdsa`; Trail of Bits `go-slh-dsa` | unaudited either way; only if a need exists |
| HPKE | stdlib `crypto/hpke` (Go 1.26+) | CIRCL `hpke` (no PQ KEM in HPKE confirmed) | stdlib has the PQ KEMs |
| File encryption | `filippo.io/age` v1.4.0 (PQ default) | `crypto/hpke` by hand | age v1.3.0 added the PQ recipient |
| SSH | OpenSSH 10.5p1 (nixpkgs) already negotiates ML-KEM hybrid; `x/crypto/ssh` too | none needed for kex | signatures: OpenSSH has `ssh-mldsa44-ed25519` only from 10.6 (not in our nixpkgs) |

### 1.2 "Already post-quantum with no work, provided X"

| Surface | Provided that | How to check on the host |
| --- | --- | --- |
| Go clients and servers (TLS) | built with Go 1.24+ (ours 1.26.10); `Config.CurvePreferences` nil; no `GODEBUG` tlsmlkem=0 or tlssecpmlkem=0; peer offers X25519MLKEM768 | the grep above found none; vendored libraries to be checked; a handshake capture shows the negotiated group |
| Caddy to browsers | browser is Chrome/Edge 131+, Firefox 132+, Safari 26+; Caddy built with Go 1.24+ (nixpkgs Caddy 2.11.7, go.mod `go 1.26.0`) | `curl --curves X25519MLKEM768` with an OpenSSL 3.5+ client against the edge |
| Caddy to our services | loopback HTTP: no TLS | n/a |
| OpenSSH 10.5p1 server and client | both ends offer `mlkem768x25519-sha256`; no `KexAlgorithms` line restricting it | `sshd -T`, `ssh -Q kex`, `ssh -vv` |
| macOS ssh as client | macOS 26 (Apple says "quantum-secure key exchange is available in macOS 26") | `ssh -V`, `ssh -vv` (the lead runs this) |
| restic to S3 | restic 0.19.1 built with Go 1.24+ (nixpkgs go 1.26.8) and the S3 endpoint negotiating a PQ group | endpoint behaviour for S3 is relayed, not proved (section 8) |
| age file encryption | only if we use PQ recipients; we use age nowhere (grep) | n/a |
| Cloudflare edge to visitors | the names are proxied through Cloudflare over TLS 1.3 | not determinable from the repo |
| iPhone app transport | OS is iOS 26+ and the app uses URLSession or Network.framework | our floor is iOS 18, so only on iOS 26+ devices |
| WireGuard seam | nothing: classical Curve25519 | see section 12 |
| PostgreSQL | nothing: no TLS used | see section 8 |

## 2. Go (item 1)

Our `go 1.26.2` and `toolchain go1.26.10` (go.mod:3,5) are verified. Today's
Go is 1.27.5 and 1.26.12 (go.dev/doc/devel/release, 2026-12-09, verified).

| Release | Post-quantum change | Source (verified) |
| --- | --- | --- |
| 1.23 (Aug 2024) | `X25519Kyber768Draft00` on by default when `CurvePreferences` is nil; `tlskyber=0` reverts | go.dev/doc/go1.23 |
| 1.24 (Feb 2025) | `crypto/mlkem` added (ML-KEM-768, -1024). `X25519MLKEM768` on by default when `CurvePreferences` is nil; `tlsmlkem=0` reverts; Kyber draft removed. FIPS 140-3 mode introduced. `CurvePreferences` order now ignored; "the contents are only used to determine which key exchanges to enable when the field is populated" | go.dev/doc/go1.24 |
| 1.25 (Aug 2025) | FIPS mode now allows X25519MLKEM768 | go.dev/doc/go1.25 |
| 1.26 (Feb 2026) | `crypto/hpke` added (RFC 9180, "including support for post-quantum hybrid KEMs"). `SecP256r1MLKEM768` and `SecP384r1MLKEM1024` on by default; disabled by setting `CurvePreferences` or `tlssecpmlkem=0`. `crypto/mlkem/mlkemtest`. ML-KEM about 18% faster. FIPS module v1.26.0 selectable | go.dev/doc/go1.26 |
| 1.27 (2026-08-19) | `crypto/mldsa` (FIPS 204) added; `crypto/x509` supports ML-DSA keys and signatures; `crypto/tls` supports ML-DSA in TLS 1.3 (`MLDSA44/65/87`); `MLKEM1024` kex supported when added to `CurvePreferences`; hybrid groups can be enabled in `CurvePreferences` even under `tlsmlkem=0` | go.dev/doc/go1.27 |

What this means at our pin (1.26): by default our Go TLS offers X25519MLKEM768,
SecP256r1MLKEM768 and SecP384r1MLKEM1024 (verified from the notes; the
default order is inside crypto/tls and not printed in the notes). Setting
`CurvePreferences` is the only thing in our code that could turn it off
(1.24 note: the list then defines the allowed set); we set none.

crypto/mldsa: public in 1.27, not in 1.26. Proposal golang/go#77626 opened
2026-02-15 by FiloSottile, accepted, closed 2026-05-19, milestone Go1.27
(verified, github.com/golang/go/issues/77626). Companion x509/tls proposal
#78888 accepted 2026-05-06, pure ML-DSA only (RFC 9881,
draft-ietf-tls-mldsa-02), composite excluded (verified). Open follow-ups:
#83343 composite ML-DSA (RFC 10073), #79533 MuHash, #80272, #81795 (verified
listing). In 1.27 TLS advertising ML-DSA caused middlebox trouble: #81199
(GODEBUG to stop advertising it) and #82536 closed 2026-10-29 (relayed from
the issue list titles only; I did not read the threads). The package is
unavailable under FIPS module v1.0.0 and available with v1.26.0+ (verified,
pkg.go.dev/crypto/mldsa at go1.27.5). Sizes: pk 1312/1952/2592 bytes,
signatures 2420/3309/4627 bytes (verified, same page).

crypto/hpke (verified, pkg.go.dev/crypto/hpke at go1.27.5): KEMs DHKEM(P-256,
P-384, P-521, X25519), `MLKEM768`, `MLKEM1024`, `MLKEM768X25519` (X-Wing),
`MLKEM768P256`, `MLKEM1024P384` (from draft-ietf-hpke-pq); KDFs HKDF-SHA256/
384/512, SHAKE128/256; AEADs AES-128/256-GCM, ChaCha20-Poly1305, export-only.
The page does not say which release added which KEM; 1.26 notes say only
"including support for post-quantum hybrid KEMs".

SLH-DSA in Go: not found. Search found no golang/go proposal for SLH-DSA or
`crypto/slhdsa` (two web searches plus a proposal-label listing). Third-party
libraries exist (CIRCL, Trail of Bits `go-slh-dsa`, KarpelesLab/slhdsa).

FIPS 140-3 Go Cryptographic Module (verified, go.dev/doc/security/fips140):
v1.0.0 (frozen from Go 1.24, in Go 1.24.8, 1.25.2, 1.26) is CMVP certificate
#5247 and CAVP A6650; v1.26.0 (frozen early 2026, in Go 1.26.12, 1.27.5,
1.28) is CMVP certificate #5581 and CAVP A8028. The page says v1.26.0 added
ML-DSA. It does not list ML-KEM; the Go blog (go.dev/blog/fips140, dated
2025-07-15, verified) says the ML-KEM key exchange (FIPS 203) is validated,
so crypto/tls can do FIPS-compliant X25519MLKEM768. NIST lists #5581 Active,
sunset 2031-11-12, and #5247 sunset 2031-04-26 (relayed: search snippet of
csrc.nist.gov; not opened). Build with `GOFIPS140=v1.26.0`; runtime
`GODEBUG=fips140=on`. Note: the cert covers the frozen module only on the
patch releases named, and our toolchain 1.26.10 predates 1.26.12.

x/crypto: ours v0.57.0 (2026-09-08); latest v0.60.0 (2026-12-04), which adds
composite ML-DSA-44+Ed25519 SSH key types (verified, pkg.go.dev versions
tab). `ssh.KeyExchangeMLKEM768X25519` ("mlkem768x25519-sha256") is first in
both `supportedKexAlgos` and `defaultKexAlgos` in our vendored copy
(vendor/golang.org/x/crypto/ssh/common.go:61-62,87,99; implementation
vendor/golang.org/x/crypto/ssh/mlkem.go; comment "supported from Go 1.24").
pkg.go.dev lists the exported constant as added in v0.39.0 (2025-06-05)
(verified); whether the algorithm existed earlier unexported: not found.
Open proposal #83733 (ssh-mldsa87-p384 composite, 2026-12-05) and #82315
(composite algorithms, closed 2026-12-04, final comment period) (verified
listings). Relevance to us: none today, we only parse keys.

Filippo's standalone packages: `filippo.io/mlkem768` is "upstreamed in the
standard library in Go 1.24" and "as of Go 1.26 it is just a wrapper" for
`crypto/mlkem`; its `xwing` subpackage remains (verified, GitHub README).
`filippo.io/mldsa`: "a drop-in replacement" for `crypto/mldsa`; wrapper on
Go 1.27+ with module v1.26+, standalone on older Go; has `mldsa/x509`;
BSD-3-Clause; no releases listed, 19 commits; no audit or constant-time
statement on the page (verified). `filippo.io/hpke`: README not readable
today; repo has `pq.go`, `hpke-pq.md`, BSD-3-Clause, no releases (verified
listing only); relation to `crypto/hpke`: not found.

Maintenance and audit: Geomys (Valsorda, McCarney) co-maintains Go crypto
with the Go team and led the FIPS module (go.dev/blog/fips140, verified).
Trail of Bits audited Go's core crypto in March 2025 (post dated 2025-05-19):
ECDH, **ML-KEM**, ECDSA, RSA, Ed25519, AES modes, SHA-1/2/3, HKDF, PBKDF2,
HMAC, RNG, bigint, curves; TLS and X.509 out of scope; six findings (one low,
five informational); paid by Google; three engineers for a month (verified,
go.dev/blog/tob-crypto-audit). ML-DSA is not in that scope (the post does not
mention it). Whether a later audit covered `crypto/mldsa`: not found.
Go release history shows no security fix naming mlkem, mldsa or hpke; mlkem
appears only in bug-fix notes of 1.26.9 and 1.27.2 (verified, go.dev/doc/
devel/release).

## 3. Cloudflare CIRCL (item 2)

Not a dependency of ours (no match in go.mod, go.sum, vendor/). Latest
release v1.6.5, published 2026-08-05 (verified, GitHub API). Releases
(verified, GitHub release page; the page shows no years, the inference of
2025/2026 is mine): v1.4.0 ML-KEM (FIPS 203); v1.5.0 ML-DSA and the
X25519MLKEM768 TLS hybrid; v1.6.0 X-Wing; v1.6.2 SLH-DSA; v1.6.1, v1.6.3-5
hardening fixes.

Schemes in README (verified): ML-KEM 512/768/1024, X-Wing, Kyber, FrodoKEM,
CSIDH; ML-DSA 44/65/87, SLH-DSA (twelve parameter sets), Dilithium, Ed25519,
Ed448; HPKE (RFC 9180). Licence BSD-3-Clause. Disclaimer, verbatim: "This
library is offered as-is, and without a guarantee. We recommend to take
caution before using this library in a production application since part of
its content is experimental." Constant time: "Not every package in CIRCL is
constant time"; non-constant-time packages named: group/, oprf/, blindsign/
partially blind RSA, secretsharing/, tss/rsa/, zk/dl, zk/dleq, ecc/p384.
Audit of CIRCL: not found (I did not search for one beyond the README and
advisory list). Advisories (verified): GHSA-q9hv-hpm4-hj6x (secp384r1
CombinedMult, low, 2026-02-24); GHSA-2x5j-vhc8-9cwm (FourQ, low, 2025-06-10);
GHSA-9763-4f94-gfch (Kyber timing side channel "kyberslash2", high,
2024-01-08); GHSA-2q89-485c-9j2x (improper random reading, moderate,
2023-05-10). v1.6.1 notes: reject low-order points in X25519 hybrid KEMs.

## 4. liboqs, oqs-provider, OpenSSL, BoringSSL, AWS-LC (item 3)

- liboqs 0.16.0, 2026-07-09 (verified, GitHub API); fixes five issues (an
  uninitialised pointer, an XMSS out-of-bounds read, a CROSS underflow, a
  wrong `secure_clean` size, a FrodoKEM `ct_select` barrier). Licence MIT.
  README disclaimer, verbatim: "WE DO NOT CURRENTLY RECOMMEND RELYING ON THIS
  LIBRARY IN A PRODUCTION ENVIRONMENT OR TO PROTECT ANY SENSITIVE DATA." It
  also says it "has not received the level of auditing and analysis" needed
  for high-security use. Tiers: ML-KEM (mlkem-native) tier 1; ML-DSA
  (mldsa-native) tier 2; SLH-DSA (slhdsa-c) tier 3 "best effort"; HQC tier 2
  (verified). Constant-time status is per variant in ALGORITHMS.md (not
  read).
- Audit: Trail of Bits review dated April 2025, about five weeks, three
  findings (one low, two informational) (relayed: search snippet of
  trailofbits.com/library/open-quantum-safe-liboqs; the OQS security policy
  says "2024" and "portions" only). Scope is partial. No mlkem-native audit
  found.
- Go bindings (liboqs-go) need cgo: not read today; our repo has no cgo per
  CLAUDE.md. oqs-provider: not read today; not found. Neither is needed if
  OpenSSL 3.5+ is used.
- OpenSSL in our nixpkgs rev: `openssl = openssl_3_5` at 3.5.8
  (pkgs/top-level/all-packages.nix:6280; pkgs/development/libraries/openssl/
  default.nix:414-416; `openssl_3_6` is 3.6.5, same file :443-445) (verified
  at rev fe13242). OpenSSL 3.5.0 (2025-04-08): "Support for PQC algorithms
  (ML-KEM, ML-DSA and SLH-DSA)"; "default TLS keyshares have been changed to
  offer X25519MLKEM768 and X25519"; default groups "include and prefer
  hybrid PQC KEM groups" (verified, NEWS.md at openssl-3.5.8). LTS status
  not stated in NEWS.md.
- BoringSSL: Cloudflare lists "supported", no default version (relayed).
  AWS-LC: README does not state PQ status or FIPS certificate numbers; it
  points to PQREADME and FIPS.md (verified, not read further). AWS says
  AWS-LC "was the first open-source cryptographic module to include ML-KEM in
  its FIPS validation" (verified, aws.amazon.com/security/post-quantum-
  cryptography). AWS-LC licence: not confirmed (README suggests Apache-2.0).

## 5. age (item 4)

Not used by us: no `age`, `sops` or `agenix` match in nix/ or go.mod
(grep). nixpkgs rev ships age 1.3.2 (pkgs/by-name/ag/age/package.nix:21,
verified at rev). Upstream (verified, GitHub release API):

- v1.3.0, 2025-12-27, "post-quantum (and more)!": native post-quantum
  recipients "based on HPKE with a hybrid ML-KEM-768 KEM" (plus X25519 per
  the identifier `mlkem768x25519`; the page does not spell it out). Recipient
  prefix `age1pq1...`, identity `AGE-SECRET-KEY-PQ-1...`, `age-keygen -pq`;
  older clients need the plugin `age-plugin-pq`. The example header was 1627
  bytes; recipient size not stated. Spec at C2SP; test vectors by CCTV.
- v1.3.2, 2026-08-29: archives include age-plugin-pq, -tag, -tagpq.
- v1.4.0, 2026-12-01, "post-quantum by default": `age-keygen` generates PQ
  keys by default; `age` warns on legacy X25519 keys; hardware-plugin
  recipients `age1tag1...`/`age1tagpq1...` now produce `p256tagv2` and
  `mlkem768p256tagv2` stanzas; plugins must update; legacy-key Go functions
  deprecated, `ParsePostQuantumRecipients` added. Rationale quoted: files
  under legacy keys "could become retroactively decryptable".

Because age's PQ recipients are built on HPKE, the Go stdlib `crypto/hpke`
(1.26+) is the same building block. Audit of the PQ recipient: not found.
Licence: BSD-3-Clause is my memory, not verified today.

## 6. OpenSSH (item 5)

nixpkgs rev: `openssh` = 10.5p1 (pkgs/tools/networking/openssh/default.nix:
15-17; `openssh_hpn` 10.5p1, `openssh_gssapi` 10.4p1) (verified at rev).
Release notes (verified, openssh.org/releasenotes.html and /pq.html):

| Version | Date | PQ note |
| --- | --- | --- |
| 9.0 | 2022 | `sntrup761x25519-sha512` default |
| 9.9 | 2025 | `mlkem768x25519-sha256` added |
| 10.0 | 2025-04-09 | `mlkem768x25519-sha256` default |
| 10.1 | 2025-10-06 | warning when a non-PQ kex is negotiated; XMSS support removed |
| 10.4 | 2026-07-06 | experimental composite ML-DSA-44 + Ed25519 signature, not on by default |
| 10.5 | 2026-08-11 | no PQ change (requires ECC in libcrypto) |
| 10.6 | 2026-10-06 | `ssh-mldsa44-ed25519` enabled; sshd `WarnWeakCrypto` on by default |
| 10.6p2 | 2026-11-05 | the hybrid allowed as a CA signature algorithm |

So at our 10.5p1: key exchange is PQ by default; host and user keys are
still classical (ML-DSA hybrid arrives in 10.6, which our rev lacks).
`WarnWeakCrypto` exists in ssh_config from 10.1. What could turn it off: an
explicit `KexAlgorithms` line without `mlkem768x25519-sha256` (nix: no such
setting found in nix/ by grep of `openssh`; services.openssh settings were
not otherwise audited here). macOS: Apple's security guide says "Quantum-
secure key exchange is available in macOS 26" (verified, support.apple.com/
guide/security/secc7c82e533/web); the bundled ssh version is not stated;
the lead will run the check.

## 7. Caddy (item 6)

nixpkgs rev: Caddy 2.11.7 (pkgs/by-name/ca/caddy/package.nix:18), built with
`buildGoModule` = `buildGo126Module` (all-packages.nix:6780-6788) from
nixpkgs `go_1_26` = 1.26.8 (pkgs/development/compilers/go/1.26.nix; verified
at rev). Our own `choirGo` override does not obviously apply to Caddy
(flake.nix:74-100 applies to "every Choir Go build"; whether Caddy is built
with it: not verified). Caddy v2.11.7 go.mod says `go 1.26.0` (verified).

Source (verified, modules/caddytls/values.go at v2.11.7): `defaultCurves` =
`X25519MLKEM768`, `X25519`, `CurveP256` (and the list is cut after, I read
lines 105-116); `SupportedCurves` names `x25519mlkem768`, `x25519`,
`secp256r1`, `secp384r1`, `secp521r1`. connpolicy.go:940-941 applies
`defaultCurves` when no curves are set. Docs (verified, caddyserver.com/docs/
caddyfile/directives/tls): `curves` lists the EC groups, "keep the defaults";
`protocols` default min TLS 1.2, max 1.3. Because Caddy sets an explicit
list, Go's own default of SecP256r1MLKEM768 and SecP384r1MLKEM1024 does not
apply to the Caddy server; X25519MLKEM768 does. An explicit `curves` in our
Caddyfile that omitted `x25519mlkem768` would turn PQ off; `protocols tls1.2
tls1.2` would also (TLS 1.3 required). We set neither (nix/choir-home.nix:639;
grep).

## 8. Cloudflare (item 7)

All verified from developers.cloudflare.com, read today:

- Visitor edge: "all websites and APIs served through Cloudflare over TLS
  1.3 support post-quantum hybrid key agreement" since October 2022; groups
  X25519MLKEM768 (0x11ec) recommended, X25519Kyber768Draft00 (0x6399)
  obsolete. Plan restrictions: not stated.
- To origin: setting "Automatic key exchange", "on for all existing zones
  and on by default for new zones"; prefers PQ if the origin supports it;
  uses X25519MLKEM768, X25519 stays advertised; a HelloRetryRequest from the
  origin costs one round trip. Go or Caddy origin: not mentioned (Caddy and
  Go 1.24+ offer the group, section 7).
- Tunnel: "uses post-quantum key agreement on the TLS connection between
  cloudflared and Cloudflare's network"; PQ signatures not used there.
- Signatures: ML-DSA is deployed for Cloudflare-to-origin authentication
  only; visitor-to-edge PQ authentication "under development".
- Merkle Tree Certificates (relayed: search summary of Cloudflare blog,
  InfoQ 2026-11, Chrome security blog 2026-02-27; posts not opened): the MTC
  experiment ran with Chrome; Chrome says Phase 2 Q1 2027 (bootstrap), Phase
  3 Q3 2027 (CQRS, a root store that only supports MTCs); no plan to add PQ
  X.509 to the current root store; Cloudflare targets PQ by 2029.
- Share of PQ traffic (Radar): not found. radar.cloudflare.com returned HTTP
  403 and the API likewise.

## 9. PostgreSQL, backups, AWS (item 8)

- nixpkgs rev: PostgreSQL 17.11 (pkgs/servers/sql/postgresql/17.nix:2),
  linked against `openssl` = 3.5.8 (generic.nix `openssl`; all-packages.nix:
  6280) (verified at rev). PG 17 docs (verified): `ssl_ecdh_curve`, one value,
  default `prime256v1`; no `ssl_groups`. PG 18 renamed it `ssl_groups`
  ("colon-separated list"), default `X25519:prime256v1`. So on 17 TLS
  key exchange is classical P-256 by configuration even though OpenSSL 3.5
  defaults to a hybrid; whether `prime256v1` really overrides the hybrid
  default in 3.5.8: inferred, not tested. Moot for us: no PostgreSQL TLS is
  used (section 0). SCRAM-SHA-256 is a password protocol over the channel;
  its security against a quantum adversary: not researched here.
- pgBackRest (nixpkgs 2.58.0; not used by us): `repo-cipher-type` is `none`
  (default) or `aes-256-cbc`, encryption always client side, passphrase
  `repo-cipher-pass`; TLS floor 1.2; cipher suites default to OpenSSL's
  (verified, pgbackrest.org/configuration.html).
- restic (nixpkgs 0.19.1, nix/choir-site-tools.nix:43): "AES-256 in counter
  mode and authenticated using Poly1305-AES"; scrypt KDF; 64-byte derived
  key, 32 bytes AES-256 and 32 bytes MAC (16+16) (verified, restic design
  doc). Symmetric, so Grover only (256-bit key leaves 128-bit margin);
  password strength is what matters; transport is Go TLS (Go 1.26.8 in
  nixpkgs), PQ if the S3 endpoint accepts it.
- AWS (verified, aws.amazon.com/security/post-quantum-cryptography, read
  today): hybrid ML-KEM TLS on KMS, ACM, Secrets Manager non-FIPS endpoints
  (2025-04-07), and "CloudFront, IAM, KMS, S3 have implemented" hybrid key
  establishment (no date); "Updated endpoints will automatically prefer
  post-quantum key exchange where supported by a client"; no SDK is named.
  KMS ML-DSA (ML_DSA_44/65/87) GA 2025-06-13; Private CA ML-DSA: the page
  says 2025-11-17, the what's-new URL and a search summary say 2025-11-10
  (verified page; date disagrees). SSE-S3 and SSE-KMS are symmetric AES-256
  (from AWS docs not opened today: from training data, unverified).

## 10. Apple, Android (item 9)

- Apple (verified, support.apple.com/guide/security/secc7c82e533/web):
  URLSession and Network framework quantum-secure TLS on by default in iOS
  26, macOS 26 (and the other 26 releases); "only when they connect to
  supporting servers". CryptoKit: ML-KEM 768 and 1024, ML-DSA 65 and 87 in
  the 26 releases. iMessage PQ3 in iOS 17.4. Secure Enclave PQ keys, iCloud
  Keychain, passkeys, App Attest, X-Wing: not stated on that page; not found
  (a search found no Secure Enclave ML-KEM/ML-DSA statement). Apple's
  developer page for `MLKEM768` returned only a title (not read).
  Our floor is iOS 18 (Package.swift:9), so below the 26 line: PQ TLS and
  CryptoKit PQ exist only on iOS 26+ devices.
- Android (verified, blog.google, 2026-03-25): Android 17 updates Keystore to
  support ML-DSA natively, ML-DSA-65 and -87 through `KeyPairGenerator`;
  Verified Boot moving to ML-DSA; KeyMint PQ encapsulation is future. Conscrypt
  or BoringSSL X25519MLKEM768 and its Android version: not found; Tink and
  Jetpack: not found. Cloudflare's table lists only Firefox 145+ on Android
  (relayed). Our Android minimum SDK is unset (app.json:32).

## 11. Browsers (item 10)

Cloudflare's support table (relayed, developers.cloudflare.com/ssl/
post-quantum-cryptography/pqc-support, read today) gives default
X25519MLKEM768 in Chrome 131+, Edge 131+, Firefox desktop 132+ (Android
145+), Safari 26+, iOS 26 / macOS 26, Go 1.24+, OpenSSL 3.5+, Java 27+
(JEP 527), rustls 0.23.27+. WebCrypto (relayed, search summary): Chrome
"Intent to Experiment" 2026-06-17 for ML-KEM, ML-DSA, X-Wing; WICG draft
"Modern Algorithms in the Web Cryptography API"; Cloudflare Workers shipped
a subset behind a flag on 2026-09-28; no shipped-version confirmation for
Chrome, Firefox or Safari found. PQ WebAuthn status: not found. RFC 10024
(PQ/T hybrid key agreement for TLS 1.3, August 2026, Proposed Standard)
exists (relayed: search result titles).

## 12. Rust (item 11)

rustls (verified, GitHub releases): 0.23.48 (3 Dec, year not shown) prefers
X25519MLKEM768 "regardless of crate features"; ML-DSA enabled by default in
the aws-lc-rs provider from 0.23.44. Cloudflare's table says 0.23.27+
(conflicts in detail; the release page is the primary source). RustCrypto
`ml-kem` and `ml-dsa`: "has never been independently audited! USE AT YOUR
OWN RISK!", Apache-2.0 or MIT, no constant-time claim in the README (both
verified). aws-lc-rs: not read today.

## 13. Rosenpass, WireGuard (item 12)

nixpkgs rev: rosenpass 0.2.3 (pkgs/by-name/ro/rosenpass/package.nix:15),
wireguard-tools 1.0.20260223 (pkgs/by-name/wi/wireguard-tools/package.nix:17)
(verified at rev). We run WireGuard for the host seam (nix/choir-site-seam.nix:
474-500, key generation with `wg genkey` at :463) and do not run Rosenpass
(grep). Rosenpass (verified, README): feeds WireGuard a fresh PSK every two
minutes; symbolic ProVerif analysis, a cryptographic proof "being worked on";
no third-party audit mentioned; no production disclaimer beyond "a small
risk of critical security issues"; `rp` runs as root. The WireGuard PSK
route is the only PQ path for a WireGuard link; adding it is the one change
here that touches the seam (red class).

## Not found / unverified

- Cloudflare Radar global PQ share (403); Cloudflare MTC blog text itself
  (relayed only).
- Whether Cloudflare fronts our public names; whether our Caddy is built
  with `choirGo` or nixpkgs 1.26.8.
- SLH-DSA proposal in golang/go (none found); `filippo.io/hpke` README and its
  relation to `crypto/hpke`; audit of `crypto/mldsa`; audit of CIRCL;
  mlkem-native audit.
- Whether any vendored dependency sets its own `tls.Config` curves (only our
  own code grepped).
- Android Conscrypt X25519MLKEM768 version; Tink/Jetpack PQ; Secure Enclave
  PQ keys; passkey and iCloud Keychain algorithms; App Attest.
- WebAuthn PQ; shipped versions of WebCrypto PQ in Chrome, Firefox, Safari.
- liboqs-go, oqs-provider pages; BoringSSL default version; AWS-LC licence.
- Exact CMVP pages (relayed from search snippets only); ssh mlkem
  implementation release before v0.39.0.
- age licence; S3 endpoint negotiation with Go clients (not tested);
  SSE-S3/KMS algorithms (training data).
- Trail of Bits audit report PDFs themselves (summaries only).

## Sources (all read 2026-12-09)

- https://go.dev/doc/go1.23 , go1.24 , go1.25 , go1.26 , go1.27
- https://go.dev/doc/devel/release
- https://go.dev/doc/security/fips140 ; https://go.dev/blog/fips140
- https://go.dev/blog/tob-crypto-audit
- https://pkg.go.dev/crypto/mldsa ; https://pkg.go.dev/crypto/hpke ;
  https://pkg.go.dev/golang.org/x/crypto/ssh?tab=versions
- https://github.com/golang/go/issues/77626 , /78888 , plus issue list
  searches (mldsa, proposals)
- https://github.com/FiloSottile/mldsa , /mlkem768 , /hpke
- https://github.com/cloudflare/circl (README, releases, advisories, API)
- https://github.com/open-quantum-safe/liboqs (README, API release)
- https://blog.trailofbits.com/2025/11/14/how-we-avoided-side-channels-in-
  our-new-post-quantum-go-cryptography-libraries/
- https://api.github.com/repos/FiloSottile/age/releases (v1.3.0, v1.4.0)
- https://www.openssh.org/releasenotes.html ; https://www.openssh.org/pq.html
- https://raw.githubusercontent.com/caddyserver/caddy/v2.11.7/modules/
  caddytls/values.go , connpolicy.go , go.mod ;
  https://caddyserver.com/docs/caddyfile/directives/tls
- https://raw.githubusercontent.com/NixOS/nixpkgs/
  fe13242281a67641c0102cdb1087f0ebe586c7df/ (caddy, openssh, openssl,
  postgresql 17, restic, pgbackrest, age, rosenpass, wireguard-tools, go,
  all-packages.nix)
- https://developers.cloudflare.com/ssl/post-quantum-cryptography/ ,
  /pqc-to-origin/ , /pqc-support/
- https://www.postgresql.org/docs/17/runtime-config-connection.html ; /18/
- https://pgbackrest.org/configuration.html ;
  https://restic.readthedocs.io/en/stable/100_references.html
- https://aws.amazon.com/security/post-quantum-cryptography/
- https://support.apple.com/guide/security/secc7c82e533/web
- https://blog.google/security/security-for-the-quantum-era-implementing-
  post-quantum-cryptography-in-android/
- https://raw.githubusercontent.com/openssl/openssl/openssl-3.5.8/NEWS.md
- https://github.com/rustls/rustls/releases ; RustCrypto/KEMs ml-kem ;
  RustCrypto/signatures ml-dsa ; https://github.com/rosenpass/rosenpass ;
  https://github.com/aws/aws-lc
- Relayed via search: Trail of Bits liboqs review, Chrome MTC plan,
  WebCrypto Intent to Experiment, NIST CMVP certificate pages.
