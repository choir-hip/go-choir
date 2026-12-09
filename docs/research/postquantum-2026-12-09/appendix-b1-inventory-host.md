# Appendix B1: cryptography inventory, host and infrastructure layer

Read 2026-12-09. Lane `pq-research`, repository read at that checkout.

> Lead's note, 2026-12-09: three rows marked unknown or unconfirmed here were settled by the lead's read-only checks the same day: the response headers show no Cloudflare in front; the edge negotiates X25519MLKEM768 when offered; SSH to both servers negotiates mlkem768x25519-sha256 (one server runs OpenSSH 10.3, not the pinned 10.5). The leaf certificate key is P-256 and the CA keys above it P-384.
Scope: nix modules, CI, scripts, host-side Go. Application crypto (auth,
sessions, passkeys, signed records, tape hashes, mobile, Mike) is the other
researcher's area. Overlaps are named in one line each in "Overlaps".

Marks: **verified** (primary source read today), **relayed**, **not found**.
Claims about our code carry file:line from this checkout. Where the repo does
not say, the cell reads "unknown from the repo".

Host names, addresses, domains and account ids are omitted: "the edge host"
(home, runs Caddy and the database), "the second host" (the site), "the
object store" (the S3 backup target).

Quantum column key: C = confidentiality of recorded traffic or data
(harvest-now-decrypt-later, urgent); A = authenticity only (forgeable once a
quantum computer exists, less urgent); S = symmetric or hash only.

## Summary table

| # | Mechanism | Where | Algorithms | Software and version | Key lifetime | Holder | Quantum exposure | Already PQ? |
|---|---|---|---|---|---|---|---|---|
| 1 | Public TLS at the edge | nix/choir-home.nix:734-819 (no `tls` directive, :639) | Caddy automatic HTTPS; suites, curves, min version not set in repo | Caddy 2.11.7 (nixpkgs pin, verified) | Cert per name, auto-renewed; new key per cert is CertMagic default (relayed from its README) | Edge host, Caddy | C (key exchange) and A (cert signature) | Likely hybrid X25519MLKEM768 for clients that offer it; not confirmed. See note 1 |
| 2 | ACME certificate issuance | nix/choir-home.nix:639 | CA signs; ACME account key and cert key type unknown from repo | Caddy | Renewed automatically | Edge host | A (cert key), CA side out of scope | n/a (CA PKI is classical) |
| 3 | Cloudflare in front | none | not found in nix, .github, scripts, cmd, internal | n/a | n/a | n/a | n/a | not found |
| 4 | WireGuard tunnel between the two hosts | nix/choir-site-seam.nix:439-478, nix/site-tunnel-rules.sh:217 | Noise_IKpsk2: Curve25519, ChaCha20-Poly1305, BLAKE2s; no preshared key set (zero PSK) | wireguard-tools 1.0.20260223 (verified); kernel module in-kernel 6.18 | Static key pair generated on host once, never rotated by code | Each host, root-only 0600 file | C (recorded tunnel traffic) | No |
| 5 | Relay signature over the tunnel | internal/siterelay/proto.go:49-51,185,217,279 | Ed25519 over canonical request, nonce, time; key id = SHA-256 of pubkey | Go stdlib | Site key made once at first boot (nix/choir-site.nix:874) | Site host (private), home (enrolled pub) | A only | No |
| 6 | Home instruction to a site | internal/vmctl/site_instruction.go:1-60 | Ed25519 signature, SHA-256 of body, 2 min validity, nonce | Go stdlib | Long-lived home instruction key | Home vmctl | A only | No |
| 7 | Signed forward to a site | internal/siteforward/forward.go:19,99-101,179 | Ed25519 | Go stdlib | Long-lived forwarding key | Home proxy | A only | No |
| 8 | Database replication over the tunnel | nix/postgresql.nix:48,66; nix/choir-site-seam.nix:672-675 | scram-sha-256 password; no `hostssl`, no `ssl` setting; relies on tunnel | PostgreSQL 17.11 (verified) | Replication password long-lived | Both hosts | C (inherits row 4) | No |
| 9 | Local PostgreSQL | nix/postgresql.nix:46-67 | Loopback TCP and unix socket; `password_encryption = scram-sha-256`; peer auth on socket | PostgreSQL 17.11 | App password generated once (`openssl rand -hex 32`, nix/postgresql.nix:114) | Edge host | S (SCRAM-SHA-256), nothing on the wire leaves the host | n/a |
| 10 | SSH server | nix/node-b.nix:303-315 | No `KexAlgorithms`, `Ciphers`, `HostKeyAlgorithms` set: package defaults; password auth off | OpenSSH 10.5p1 in pin (verified) | Host keys: ed25519 and rsa pinned in CI (.github/workflows/ci.yml:48-49) | Each host | C for kex, A for host and user keys | Default kex mlkem768x25519-sha256 since OpenSSH 10.0 (verified); not forced by repo |
| 11 | CI deploy SSH | nix/choir-host.nix:45,50; ci.yml:1495-1498,1612-1622 | Deploy key ed25519; forced command; pinned host keys, StrictHostKeyChecking=yes | OpenSSH on GitHub runner: unknown from repo | Key replaced 2026-12-02 (nix/choir-host.nix:46-50), old one removed after a deploy | GitHub environment secret; second key on host | A for key; C for session | Depends on runner ssh version; unknown |
| 12 | Root and builder SSH | nix/node-b.nix:317-318,89-100,929 | Root authorized key ed25519; builder key path set, type unknown; builder host key ed25519 | OpenSSH | Long-lived | Edge host root | A, C | as row 10 |
| 13 | Off-host backup SSH forward | scripts/off-host-backup.sh:439-442,854,965; nix/node-a-choir-backup-target.nix:181-209 | ed25519 keys (backup and prune); forwarding to loopback rest-server | OpenSSH | Generated once by owner act | Edge host secrets dir | C: SSH layer only | as row 10 |
| 14 | Off-host backup encryption (restic) | scripts/off-host-backup.sh:463,823; nix/node-b.nix:105-110 | restic repo version 2: AES-256-CTR plus Poly1305-AES, scrypt KDF, per restic design | restic 0.19.1 (pin, verified); rest-server 0.14.0 | Repo password long-lived since 2026-10-20; owner offline copy | Edge host and owner offline | S (AES-256, scrypt): fine | n/a (symmetric) |
| 15 | Rest-server transport | scripts/off-host-backup.sh:463 | `rest:http://127.0.0.1` inside the SSH forward; HTTP basic auth | rest-server 0.14.0 | Long-lived htpasswd | Both | C only through SSH (row 13) | as row 10 |
| 16 | Object-store backup (restic over S3) | nix/choir-site-s3-backup.nix:38-47; scripts/choir-s3-restic:19-40,92-142 | restic repo (version not stated); S3 over HTTPS, AWS signature: unknown from repo | restic 0.19.1 | Repo password and S3 credentials long-lived | Both hosts, root-only | S (restic) and C/A of S3 TLS | Nothing backed up yet (nix/choir-site-s3-backup.nix, "Station B2") |
| 17 | Snapshot vault | nix/snapshot-vault.nix; scripts/snapshot-vault.sh:139-140 | dm-crypt plain, aes-xts-plain64, 512-bit key from /dev/urandom, key never stored | cryptsetup | Ephemeral per boot | Kernel only | S: AES-256-XTS fine | Not imported anywhere (no match in nix/ or flake.nix outside the file) |
| 18 | Disk encryption at rest | nix/disks.nix:1-48 | none: btrfs on md RAID1, ext4 boot, swapfile on btrfs, no LUKS | n/a | n/a | n/a | Offline data exposed regardless; not a quantum issue | n/a |
| 19 | Host secrets at rest | nix/deploy-provider-creds.sh:31-39,128-136; nix/deploy-mail-creds.sh | Files mode 0600 under `/var/lib/go-choir/secrets`; copied over ssh/scp; no sops, no agenix, no age | n/a | Until rotated by hand | Edge host root | n/a | n/a |
| 20 | Host-internal service token | internal/hostauth/hostauth.go:1-40; nix/choir-site.nix:836 | 32 random bytes hex, SHA-256 compare, constant time | Go stdlib | Generated once | Host services | S | n/a |
| 21 | Guest to host transport | internal/vmmanager/manager.go:2289-2321 | Plain `http://` to host tap address, ports 8082-8087; no TLS, no vsock use; guest identified by tap source address plus per-VM bearer on credential disk | n/a | Per-VM token | Guest and host | C: none on the wire beyond the host (virtual link, same machine) | n/a |
| 22 | Guest egress proxy | internal/capsule/egress_tls.go:1-40; nix/autoputer-vm.nix:1126-1135 | CONNECT relay of opaque bytes; reads ClientHello SNI only; guests do their own TLS | n/a | n/a | n/a | C: depends on the client's TLS stack | Per client |
| 23 | Host to model and API providers | internal/gateway/anthropic_relay.go:70,157; jev.go:23,82 | Go net/http default `crypto/tls`; no custom tls.Config anywhere (see note 8) | Go toolchain go1.26.10 (go.mod:5) | Ephemeral per connection | Gateway | C for prompts and keys in flight | Yes by default: Go 1.24+ enables X25519MLKEM768 when CurvePreferences is nil (verified) |
| 24 | Mail provider | internal/maild/config.go:19; internal/maild/webhook.go:340-356 | HTTPS to provider API (default Go TLS); inbound webhook verified with HMAC-SHA256 (Svix scheme) | Go stdlib | Webhook secret long-lived | maild | C: Go TLS (PQ-hybrid default); S: HMAC-SHA256 fine | Outbound yes; provider side unknown |
| 25 | DKIM, SPF, DMARC | not in repo; provider is the sender | key type and size unknown from repo; maild reads the receiver's verdict strings (webhook.go:308) | n/a | n/a | Mail provider | A | unknown from the repo |
| 26 | Nix binary cache and store | nix/node-b.nix:876-901; flake.lock | No `trusted-public-keys` or `substituters` set: Nix defaults (cache.nixos.org, Ed25519 signatures); flake inputs pinned by narHash (SHA-256) | Nix: unknown from repo | Pin per flake.lock | Nix daemon | A (cache signature); S (SHA-256) | n/a |
| 27 | GitHub Actions pins and secrets | .github/workflows/ci.yml, flake-bump.yml | Actions pinned by 40-hex commit SHA; secrets for deploy key, bot token | n/a | Deploy key rotated 2026-12 | GitHub | A | n/a |
| 28 | Git commit signing | .github/workflows/dco.yml:25-74 | DCO sign-off only (text trailer); no cryptographic signing check found | n/a | n/a | n/a | n/a | n/a |
| 29 | Guest image and kernel integrity | nix/autoputer-vm.nix:78,181,291; internal/vmmanager/guest_release.go; flake.nix:62-65; nix/kernel-security-floor | Manifest SHA-256 digests; kernel 6.18, floor 6.18.57; no dm-verity, no Secure Boot, no module signing found | Kernel 6.18 (nixpkgs-kernel pin) | Per release | Host | S (SHA-256) | n/a |

## Pins used (flake.lock)

- `nixpkgs` rev fe13242281a67641c0102cdb1087f0ebe586c7df, lastModified
  1792094642 = 2026-10-15 20:04 UTC (flake.lock; date computed locally).
- `nixpkgs-kernel` rev 02c087f3fe673c9e317f206a627cb6b910336dbe,
  lastModified 1792502884 = 2026-10-20 13:28 UTC. Kernel line 6.18
  (flake.nix:65), floor 6.18.57 (nix/kernel-security-floor).
- Versions at that nixpkgs rev, read from raw nixpkgs files at that rev on
  2026-12-09, all **verified**: caddy 2.11.7
  (pkgs/by-name/ca/caddy/package.nix), openssh 10.5p1
  (pkgs/tools/networking/openssh/default.nix), restic 0.19.1
  (pkgs/by-name/re/restic/package.nix), restic-rest-server 0.14.0,
  postgresql 17.11 (pkgs/servers/sql/postgresql/17.nix), wireguard-tools
  1.0.20260223 (pkgs/by-name/wi/wireguard-tools/package.nix). URL base:
  https://raw.githubusercontent.com/NixOS/nixpkgs/fe13242281a67641c0102cdb1087f0ebe586c7df/
- go.mod:3 `go 1.26.2`; go.mod:5 `toolchain go1.26.10`. flake.nix:196
  comment: the locked nixpkgs ships Go >= 1.26.2.

## Notes per section

### 1. Edge TLS (rows 1 to 3)

Caddy is the sole public edge on ports 80 and 443 (nix/node-b.nix:16,
324-331). The two virtual hosts are declared in nix/choir-home.nix:734-819
with `reverse_proxy` to loopback upstreams and no `tls` block. The module
states it outright: "Caddy obtains and renews a certificate for each name
itself (automatic HTTPS, no tls directive)" (nix/choir-home.nix:639).
Consequences:

- No TLS versions, cipher suites, curves or key type are set in the repo.
  They are Caddy's defaults at 2.11.7. Caddy's default protocol minimum and
  curve list were not read today: unknown from the repo; settle by
  `caddy adapt` or a handshake probe (see Unknown section).
- Caddy docs say Let's Encrypt and ZeroSSL are enabled by default, HTTP and
  TLS-ALPN challenges on by default, DNS challenge needs configuration:
  https://caddyserver.com/docs/automatic-https, read 2026-12-09, **verified**.
  No DNS-challenge module or API token appears in nix/, so HTTP-01 or
  TLS-ALPN-01 is the only path the repo allows. Which CA issued is unknown
  from the repo.
- Certificate key type: the page above does not say. CertMagic README says
  "one-time private keys by default (new key for each cert)" (read
  2026-12-09, **verified**) but not the algorithm; ECDSA P-256 is from
  training data, **unverified**.
- A second site name only redirects permanently (nix/choir-home.nix:803-815);
  the docs mention legacy DNS held at Cloudflare (docs/platform-os-app-state.md:107,345),
  which is DNS authority, not a proxy. No `cf-connecting-ip` or other CDN
  header handling exists in the code (grep over cmd, internal, nix, scripts).
  So the repo shows Caddy terminating TLS directly; whether the DNS
  records are proxied is unknown from the repo.
- Post-quantum: Caddy 2.11.7 is a Go program; Go 1.24 release notes say
  X25519MLKEM768 "is now supported and is enabled by default when
  Config.CurvePreferences is nil" (https://go.dev/doc/go1.24, read
  2026-12-09, **verified**). Whether nixpkgs built Caddy with Go >= 1.24 and
  whether Caddy sets curve preferences by default is not read: **unverified**.
  Nothing in our repo disables it. Certificate signatures are classical
  regardless (A only).
- The edge also hands a forwarded-header contract to services
  (nix/choir-home.nix:640-646); not crypto.

### 2. The seam between the two hosts (rows 4 to 8)

Transport is WireGuard interface `wg-choir`, home and site each with a
private /30 address (nix/choir-site-seam.nix:474-478). Evidence:

- Key pair generated on the host with `wg genkey` at first boot, mode 0600
  in `/var/lib/go-choir/secrets/tunnel` (nix/choir-site-seam.nix:451-471).
  Never rotated by code: the generator only runs if the file is empty.
- Peer public key and endpoint are two operator-written files; the peer is
  set with `wg set ... allowed-ips <peer>/32 endpoint ... persistent-keepalive 25`
  (nix/site-tunnel-rules.sh:217). No `preshared-key` appears anywhere
  (grep for preshared and psk over nix, scripts and internal/siterelay:
  no match). WireGuard then uses an all-zero PSK; the protocol page says
  the optional PSK adds a symmetric layer that "may be useful for
  post-quantum resistance" but does not claim it is sufficient
  (https://www.wireguard.com/protocol/, read 2026-12-09, **verified**).
  Primitives: Curve25519, ChaCha20-Poly1305, BLAKE2s, construction string
  `Noise_IKpsk2_25519_ChaChaPoly_BLAKE2s` (same page, **verified**).
  Result: everything crossing the tunnel is harvest-now-decrypt-later
  exposed (C).
- Which WireGuard implementation: `networking.wireguard.interfaces`
  (kernel module) with wireguard-tools for setup. The kernel version is
  6.18.x; the module version is the kernel's. Unknown beyond that.
- On top of the tunnel the repo adds application authentication, because
  "the tunnel authenticates nothing by itself" (internal/vmctl/site_instruction.go:15-16):
  - Site to home, per call: Ed25519 over a canonical string including
    site, key, service, timestamp, nonce, guest, method and target; the
    body is not covered by design (internal/siterelay/proto.go:182-221,
    279). Key id is `ed25519:` plus SHA-256 of the public key (:128-132).
    Site key generated once with `openssl genpkey -algorithm ed25519`
    (nix/choir-site.nix:874-878), PEM PKCS8.
  - Home to site, instructions: Ed25519, includes SHA-256 of the body,
    2 minute lifetime, 30 s skew, nonce memory
    (internal/vmctl/site_instruction.go:23-52).
  - Home to a site for browser traffic: Ed25519 forward signature
    (internal/siteforward/forward.go:99-101,179).
  These are A only. Their payloads are not encrypted at the application
  layer; confidentiality is the tunnel's.
- Database streaming replication: the primary listens on the tunnel
  address, `host replication replicator <peer>/32 scram-sha-256`, no
  `hostssl` and no `ssl` parameter anywhere in nix/ (grep). So WAL
  (all control and graph data) crosses the tunnel in the clear of
  PostgreSQL TLS, protected only by WireGuard. Nix comments describe the
  standby as connecting out (nix/choir-site-seam.nix:44-50). Whether
  replication is running now: unknown from the repo (docs say the
  tunnel is deployed; docs/current-architecture.md:124).

### 3. SSH (rows 10 to 13)

- sshd: nix/node-b.nix:303-315 sets only `PermitRootLogin =
  "prohibit-password"`, password and keyboard-interactive off,
  `PrintLastLog = false`. No `KexAlgorithms`, `Ciphers`, `Macs` or
  `HostKeyAlgorithms`. So the algorithm sets are OpenSSH 10.5p1's defaults.
  OpenSSH 10.0 notes: "the hybrid post-quantum algorithm
  mlkem768x25519-sha256 is now used by default for key agreement"
  (https://www.openssh.org/txt/release-10.0, read 2026-12-09, **verified**).
  Whether 10.5p1 keeps it as default was not read: **unverified**; the
  10.0 text implies later versions keep it. Host key and user key
  signatures remain classical (A).
- Host keys: the CI pins two host public keys, one ed25519 and one RSA
  (.github/workflows/ci.yml:48-49). Which one a client picks is its
  preference. RSA key size is in the key blob; not stated here
  (public keys, not quoted).
- Authorized keys: the root key is ed25519 (nix/node-b.nix:318). The CI
  deploy keys are ed25519 and forced-command restricted to the
  `choir-deploy` user (nix/choir-host.nix:45,50,268-281); the replacement
  was added 2026-12-02 (nix/choir-host.nix:46-50). Private half is the
  GitHub environment secret `OVH_DEPLOY_SSH_KEY` (ci.yml:1495,1612,1669).
  CI uses `StrictHostKeyChecking=yes` and a pinned known_hosts file
  (ci.yml:1498,1621-1622). The site follow channel also uses an ed25519
  key (ci.yml:1762-1766; nix/choir-host.nix:386).
- Remote Nix builder on the second host: a root ssh key under a path on the
  edge host (nix/node-b.nix:89-100); key type unknown from the repo; the
  builder's host key in `programs.ssh.knownHosts` is ed25519
  (nix/node-b.nix:929).
- Backup SSH: keys generated with `ssh-keygen -t ed25519` by an owner-run
  script (scripts/off-host-backup.sh:854,965); the server side restricts
  them to port forwarding to one loopback port, no shell
  (nix/node-a-choir-backup-target.nix:181-209).

### 4. Other tunnels and overlays

WireGuard only. Searches for tailscale, headscale, zerotier, openvpn,
ipsec, strongswan in nix, scripts, .github: **not found** in code.

### 5. Guest to host (rows 21, 22)

- Firecracker guests reach host services over their tap link using plain
  HTTP: kernel arguments set `choir.gateway_url=http://<tap host>:8084`,
  vmctl 8083, maild 8087, platform 8086, proxy 8082
  (internal/vmmanager/manager.go:2289-2293, 2316-2321). vsock appears only
  as an unused field and a base port constant (manager.go:138-139,374-375,
  527), and internal/capsule/executor.go:41 says "no host daemon or vsock
  authority exists". No mTLS.
- Identity of a local guest is its tap source address, made unforgeable by
  a per-tap anti-spoof firewall rule (internal/guestident/guestident.go:
  12-17). A per-VM gateway bearer rides a root-only credential disk, not
  kernel arguments (manager.go:2250-2254). The link never leaves the
  machine, so recorded-traffic exposure does not arise outside the host;
  a host compromise defeats it either way.
- The model relay path inside the guest: capsule egress proxy serves a
  fake name and adds the computer's bearer, forwarding to the gateway
  (internal/capsule/egress_model_relay.go:1-30, secret compared constant
  time at :135).
- Egress proxy for guest internet access: HTTP CONNECT, bytes relayed
  opaque; only the first TLS record is read to bind SNI to the CONNECT
  name (internal/capsule/egress_tls.go:14-31). The mode is `observe`
  (nix/autoputer-vm.nix:1135). Guests terminate their own TLS, so their PQ
  status is each client library's.
- For relayed (second host) guests the plaintext HTTP hop crosses the
  WireGuard tunnel after the site relay signs it (row 4, 5).

### 6. PostgreSQL (rows 8, 9)

Loopback TCP plus unix socket; unix socket uses `peer`, TCP uses
`scram-sha-256` (nix/postgresql.nix:59,62-66); `password_encryption =
scram-sha-256` (:59). No `ssl`, `ssl_min_protocol_version` or `hostssl`
anywhere (grep over nix: only the replication line is network-facing,
nix/choir-site-seam.nix:672-675). Application password is `openssl rand
-hex 32`, written 0600 once (nix/postgresql.nix:114). SCRAM-SHA-256 is
a hash construction: S only.

### 7. Backups (rows 13 to 17)

- Daily off-host backup to the second host: restic encrypts on the edge
  host; the key (repository password) "exists only here and in the
  owner's offline copy" (nix/node-b.nix:105-108). Passwords and keys in
  `secretsDir` = `/var/lib/go-choir/secrets/off-host-backup` style path
  (names: restic-password, rest-password, ssh-key; nix/node-b.nix:125-127,
  207). Repository is initialised with `--repository-version 2`
  (scripts/off-host-backup.sh:823). Transport is restic REST over an SSH
  port forward to a loopback rest-server (off-host-backup.sh:463;
  nix/node-a-choir-backup-target.nix:42,181). Enabled when the host is
  home (nix/node-b.nix:146). Restic crypto (AES-256 in CTR with
  Poly1305-AES, scrypt KDF, per-repo master key) is from the restic design
  document and from training data: **not re-read today, unverified**; I
  did not fetch the restic design page. All symmetric, so key size 256-bit
  is adequate against Grover.
- The object-store repository (station B1): same restic, wrapper
  `choir-s3-restic`, three files `repository`, `s3-credentials`,
  `restic-password` in `/var/lib/go-choir/secrets/s3-backup`
  (nix/choir-site-s3-backup.nix:38; scripts/choir-s3-restic:19-40). Only a
  read probe exists; "Nothing is backed up to S3 yet" (docs/current-architecture.md:219).
  Repository version: not stated. The wrapper clears proxy and SSL env vars
  (scripts/choir-s3-restic:56-58). Transport to the object store is
  restic's S3 client over HTTPS (restic is a Go program; Go TLS default),
  so key exchange is PQ-hybrid-capable at Go >= 1.24 if restic 0.19.1 is
  built with such a Go (unverified).
- Snapshot vault (nix/snapshot-vault.nix; scripts/snapshot-vault.sh:
  139-140): dm-crypt plain mode, `aes-xts-plain64`, `--key-size 512`
  (two AES-256 keys), key read from /dev/urandom into the kernel at each
  boot and never written. Not imported anywhere ("NOT IMPORTED anywhere
  yet", nix/snapshot-vault.nix:2), so it is not in use.
- The "backup drive" document (docs/reference/BACKUP-DRIVE.md) was not read:
  it describes a workstation drive, outside host scope; not inventoried.

### 8. Secrets and disks at rest (rows 18, 19, 20)

- Disks: btrfs on md RAID1 with zstd, ext4 /boot, vfat EFI, a 4 GiB swap
  file on btrfs (nix/disks.nix:6-47). No LUKS or any dm-crypt on host
  disks (grep luks over nix: only the snapshot vault comment). Swap is
  plaintext. Not a quantum matter, but data on disk is unprotected against
  offline theft.
- Secrets provisioning: shell scripts copy env files and auth files with
  ssh and set mode 600 (nix/deploy-provider-creds.sh:31-39,128-136;
  nix/deploy-mail-creds.sh). Units read them via systemd `LoadCredential`
  (internal/hostauth/hostauth.go:11-14; nix/choir-site-s3-backup.nix:41).
  No sops, agenix or age in nix/ (grep). Generated-on-host secrets
  (token, tunnel key, site key) use `openssl rand -hex 32`, `wg genkey` and
  `openssl genpkey -algorithm ed25519`.
- Escrow KEK: `/var/lib/go-choir/secrets/key-escrow-kek`, same disk,
  excluded from backup (docs/current-architecture.md:217). Not
  independently read in code today.

### 9. Mail (rows 24, 25)

maild sends through the Resend HTTP API (internal/maild/config.go:19,
sendEmail path in auth_signin_mail.go:122) and receives inbound mail as
webhooks the proxy forwards (nix/choir-home.nix, route to 8087). The
webhook is authenticated by HMAC-SHA256 over `id.timestamp.payload`
(internal/maild/webhook.go:340-356): symmetric, fine. maild runs no SMTP
server or client of its own: grep for smtp and starttls in internal/maild
and cmd/maild found nothing. Therefore STARTTLS, MTA-STS, DKIM key type
and size, SPF and DMARC are the provider's and DNS's: **unknown from the
repo**. maild reads receiver-side `dmarc=pass`, `dkim=pass`, `spf=pass`
strings (webhook.go:308) only.

### 10. Outbound TLS from host Go services (row 23)

- go.mod: `go 1.26.2`, `toolchain go1.26.10`.
- Grep over cmd and internal (non-test) for `tls.`, `x509.`,
  `InsecureSkipVerify`, `MinVersion`, `CurvePreferences`, `CipherSuites`
  found no `tls.Config` and no `crypto/tls` import outside tests
  (internal/capsule/egress_tls_test.go is the only importer). The `x509.`
  hits are key parsing: PKCS8 and PKIX for Ed25519 keys
  (internal/siterelay/proto.go:141,159; internal/siteforward/forward.go:217;
  internal/vmctl/site_instruction.go:205,227; internal/owneract/owneract.go:
  356,392,406,414). No certificate pinning found.
- So every outbound HTTPS client uses Go defaults at Go 1.26.x, where the
  hybrid X25519MLKEM768 key exchange is on by default when CurvePreferences
  is nil (Go 1.24 notes, **verified**; the default persisting in 1.26 is
  not re-read: **unverified** but implied). The provider must accept it;
  the server side decides.
- Some services use custom transports without TLS settings
  (internal/gateway/anthropic_relay.go:157-158, `Proxy: nil`;
  jev.go:82 clones DefaultTransport).
- Endpoints named in the gateway code (providers and search APIs): the
  gateway source hard-codes provider API hostnames; not listed here.

### 11. CI and supply chain (rows 26 to 29)

- GitHub Actions are pinned by full commit SHA (ci.yml and other workflow
  `uses:` lines). Secrets used: the deploy SSH key, the host address,
  `GITHUB_TOKEN`, an optional patch bot token (flake-bump.yml:75).
  Types: an SSH private key, and tokens.
- The ripgrep download is verified with SHA-256 (ci.yml:486-492).
- Nix: the flake inputs are locked by narHash (SHA-256) and git rev
  (flake.lock). `nix.settings` sets only free-space and job counts
  (nix/node-b.nix:876-901); there is no `trusted-public-keys` or
  `substituters`, so the Nix defaults apply: cache.nixos.org, signatures
  Ed25519. Nix version unknown from the repo. No private binary cache,
  Cachix, or push key was found; `flakehub-push` runs in CI (ci.yml:1584).
- Commits: the DCO workflow checks a `Signed-off-by` trailer only
  (.github/workflows/dco.yml:25-74); no GPG, SSH or sigstore signature
  verification found. SBOM scripts exist (.github/scripts/*sbom*); not
  signing.
- Guest images: manifest hash (SHA-256) compared at boot and release
  (nix/autoputer-vm.nix:78,181). No dm-verity, Secure Boot, kernel module
  signing or IMA was found (grep). Kernel security floor is a version
  string (6.18.57) enforced as a nix assertion (flake.nix:62-72).
- Container or OCI image digests: none found in the host layer.

## Overlaps with the application researcher

- Auth, sessions and passkeys, tape hashing and signing: not covered here.
- Key escrow (internal/keyescrow/keyescrow.go:3-6: X25519 ephemeral ECDH,
  HKDF-SHA256, XChaCha20-Poly1305) and the owner-act and privacy keys are
  application keys on the host; one line each, not analysed.
- Webhook HMAC, `internal/hostauth` and sealed snapshot chunks are host
  adjacent; named, not analysed.

## Unknown from the repo, and the read-only check that would settle each

| Unknown | Check |
|---|---|
| Edge TLS minimum version, suites, curves actually negotiated | `openssl s_client -connect <edge>:443 -tls1_3 -groups X25519MLKEM768` from a client, read-only; or `caddy adapt` on the host |
| Which CA issued, cert key type and size | `openssl s_client ... | openssl x509 -noout -text` |
| Whether the edge sits behind Cloudflare's proxy | DNS lookup of the edge name (does it resolve to the host or to a CDN range); `curl -sI` and look for `cf-ray` |
| Caddy's Go version | `caddy version`, `go version -m $(which caddy)` on the host |
| sshd effective kex and host key set | `sshd -T | grep -iE 'kexalg|hostkey'` and `ssh -Q kex` on the host |
| RSA host key size, deploy keys' fine details | `ssh-keygen -lf` on the public keys |
| Builder key type | `ssh-keygen -lf /root/.ssh/<file>.pub` on the edge host |
| Whether WireGuard replication is live and the WG kernel module version | `wg show`, `modinfo wireguard`, `psql -c 'select * from pg_stat_replication'` |
| Restic repository version and KDF params for the live repos | `restic cat config` (version) and `restic key list` through the wrapper |
| Nix version and nix.conf substituters in force | `nix --version`, `nix show-config` on the host |
| Mail: DKIM key size, SPF, DMARC, MTA-STS, TLS-RPT | DNS TXT lookups for the sending domain and the DKIM selector (provider's dashboard shows the selector) |
| S3 TLS policy and signing | Read the object store endpoint's TLS settings; the repo only names an `s3:` string in a root-only file |
| GitHub runner OpenSSH version | CI log of `ssh -V` |

## Not found / unverified

- Cloudflare proxying: **not found** in nix, .github, scripts, cmd,
  internal (searched `cloudflare`, `cf-connecting`, `CF-Ray`). Only DNS
  authority is mentioned in docs.
- Tailscale and other overlays: **not found**.
- Any `tls.Config`, `CurvePreferences`, `MinVersion`, pinning: **not found**
  in non-test Go.
- sops, agenix, age, LUKS (apart from the unused snapshot vault),
  dm-verity, Secure Boot, module signing, signed commits, OCI digests,
  `trusted-public-keys`: **not found**.
- SMTP, MTA-STS, DKIM keys in the repo: **not found**.
- restic's cipher details, Caddy's default curves and key type, whether
  OpenSSH 10.5p1 keeps the ML-KEM default, and that Go 1.26 keeps the Go 1.24
  default: **unverified**; I did not fetch those pages.
- docs/reference/BACKUP-DRIVE.md and the full docs/system-map.md and
  docs/current-architecture.md were skimmed, not read in full.

## Sources

- https://go.dev/doc/go1.24 : X25519MLKEM768 default, read 2026-12-09, verified
- https://www.openssh.org/txt/release-10.0 : mlkem768x25519-sha256 default,
  read 2026-12-09, verified
- https://www.wireguard.com/protocol/ : primitives, optional PSK, read
  2026-12-09, verified
- https://caddyserver.com/docs/automatic-https : default CAs and
  challenges, read 2026-12-09, verified
- https://raw.githubusercontent.com/caddyserver/certmagic/master/README.md :
  per-cert keys, read 2026-12-09, verified (key algorithm not stated)
- nixpkgs at rev fe13242281a67641c0102cdb1087f0ebe586c7df, package files
  for caddy, openssh, restic, restic-rest-server, postgresql 17,
  wireguard-tools, read 2026-12-09, verified
