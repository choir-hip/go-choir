# Post-quantum cryptography for Choir and Mike: the news, the inventory, the answer on hybrid, and a plan (research, 2026-12-09)

Read-only research under [the owner's direction of 2026-12-09](../../design/owner-direction-postquantum-and-direct-messages-2026-12-09.md).
Nothing was built, installed, signed up for, deployed or changed on any
host. Six researchers each read primary sources or our own code on
2026-12-09 and wrote one appendix; this page is the lead's synthesis. A
claim about the outside world is **verified** (read that day in the primary
source), **relayed** (a secondary source says so) or **not found**; the URL
for each is in the appendix named in brackets. **Observed** means the lead
saw it on 2026-12-09 with a read-only command. The pages were read through
a fetch tool that summarises, so a quotation is short and a figure a change
would rely on is re-read first. The draft goal file is
[choir-postquantum-2026-12-09.md](../../definitions/choir-postquantum-2026-12-09.md);
the dependencies have a reference page,
[POST-QUANTUM.md](../../reference/POST-QUANTUM.md).

Appendices: [A the news](appendix-a-news.md),
[B1 inventory: hosts](appendix-b1-inventory-host.md),
[B2 inventory: application, phone, Mike](appendix-b2-inventory-app.md),
[C standards and hybrid](appendix-c-standards-hybrid.md),
[D libraries](appendix-d-libraries.md),
[E the plan](appendix-e-plan.md),
[F decisions](appendix-f-decisions.md),
[M messaging](appendix-m-messaging.md),
[N Matrix and hybrid](appendix-n-matrix-hybrid.md),
[O review of the experimental handshake](appendix-o-handshake-review.md),
[P review of its specification](appendix-p-handshake-spec-review.md).

## The answer

1. **The news is not a quantum computer.** On 2026-12-02 the NSA told
   national security systems to move to post-quantum cryptography
   "immediately", citing undisclosed discoveries by AI labs. On 2026-12-05
   Anthropic and OpenAI said each had found "weaknesses in some of the
   cryptography" that protects the internet, not affecting NIST's
   post-quantum standards, and named nothing. Press and several
   cryptographers read it as a classical weakening of 256-bit elliptic
   curves. That reading is **unconfirmed**. [A]
2. **It changes the order of work.** Before, signatures could wait for a
   quantum computer. If the reading holds, our Ed25519 signatures and any
   classical-only key exchange are weaker now. The plan is ordered so it is
   right under either. [E]
3. **Yes, hybrid.** A curve with ML-KEM for key exchange; two signatures,
   Ed25519 with ML-DSA, for what we sign; a third, hash-based signature on
   the few long-lived roots. It is what every protocol we use ships, and
   the last two weeks are the argument for it: one family's trouble does
   not expose us. [C]
4. **Much of the transport is already hybrid, for free.** SSH to both
   servers and TLS at the public edge negotiate hybrid key exchange today
   (**observed**). Our Go services offer it on every outbound call. [D]
5. **Three things of our own are not:** the tunnel between the two servers
   (no preshared key), the wrap that escrows each computer's data key
   (X25519), and every signature we make (Ed25519, with no algorithm
   identifier in any format). [B1][B2]
6. **Libraries: the Go standard library, and nothing else.** ML-KEM and
   hybrid HPKE are in our pinned Go 1.26; ML-DSA needs Go 1.27. CIRCL and
   liboqs call themselves experimental. [D]
7. **"Everything" has three honest parts:** every key exchange we configure
   (weeks); everything we sign or seal ourselves (a quarter); and what
   belongs to vendors (the public certificate, passkeys, DKIM, providers,
   the phone's OS), which we can name and watch but not move. [E]

## 1. The news

| Date | What | Mark |
| --- | --- | --- |
| 2026-11-30 | Anthropic publishes four papers: a quantum algorithm against structured lattices, found with an unreleased model. Reviewers (a 21-member review group, Trail of Bits, Scott Aaronson): theoretical, far from the sizes ML-KEM and ML-DSA use; keep migrating; use hybrids | verified (repository page and the reviews; the papers were not read) |
| 2026-12-02 | NSA advisory, "Immediate Actions to Push Toward Post-Quantum". Its inventory list flags every curve but P-384 and P-521, and EdDSA; permits hybrid key exchange; no new deadline | relayed (the NSA pages returned 403; four press accounts agree) |
| 2026-12-02 | Joint statement by NSA, CISA and the national cyber director: the findings "do not present an immediate and widespread threat" | verified |
| 2026-12-02 | Filippo Valsorda: P-256, X25519 and Ed25519 are "likely broken or significantly weaker than we thought", by a classical attack. His inference; he stood by it on 12-04 | verified (re-read by the lead) |
| 2026-12-03 | Chrome will stop trusting certificate-authority keys on P-256 from 2027-03-15; Mozilla assumes a classical advance "within reach of well-resourced states"; Cloudflare moves its fully-post-quantum date from 2029 to the end of 2027 | verified (Chrome re-read by the lead) |
| 2026-12-05 | Anthropic and OpenAI joint statement: weaknesses found independently, in the mathematics; not NIST's post-quantum standards; not an immediate public threat; their own systems move by mid-2027 | verified (re-read by the lead) |
| 2026-12-07/08 | New York Times, anonymous sources: it is elliptic-curve cryptography; sources differ on whether a quantum computer is needed | relayed |

Against the reading: a former NSA cybersecurity director says elliptic
curves are "still solid" and the advisory is "a strategic call to arms",
and others point out that P-256 left the NSA's list years ago, so its
absence proves little (**relayed**). No quantum factoring or
discrete-logarithm demonstration, and no new resource estimate, appeared in
the window. Every cost figure in circulation for the weakness is rumour.

The lead is about 85% sure this cluster is "the news from the last week".
What was found, nobody has said. [A]

**What it changes.** Recorded key exchange was already the urgent part; it
still is, and hybrid closes it under either threat. The change is to
signatures: they were a later problem and may now be a present one for an
attacker with a state's budget. One of the six researchers ran on a model
made by Anthropic, which is a party to this news, as did the lead; the
appendices cite the pages so a reader can check.

## 2. What we use, and where it stands

From the code and the host configuration. [B1][B2]

| Where | Today | Recorded-traffic risk | Forgery risk |
| --- | --- | --- | --- |
| Public TLS (Caddy, no settings of ours; no Cloudflare in front, **observed**) | hybrid when the client offers it (**observed**); leaf key P-256, CA keys P-384 | closed for current browsers | the certificate chain is classical: vendors |
| SSH (defaults) | hybrid key exchange on both servers (**observed**); host and user keys Ed25519 | closed | open: Ed25519 keys |
| The tunnel between the servers (WireGuard) | Curve25519, **no preshared key**; carries database replication and the relay | **open** since 2026-12-05 | n/a |
| Outbound TLS from Go services | offers hybrid (Go 1.26 default, no custom configuration) | closed where the provider answers hybrid: not observed | providers' certificates: vendors |
| Guest to host | plain HTTP with a bearer token on a virtual link inside one machine | not on a network | n/a |
| Key escrow and key delivery | each computer's data key wrapped to a long-lived X25519 key | **open** to anyone holding a copy of a wrap | n/a |
| Receipts, bearers, relay, forward, instruction, owner acts, access token | Ed25519; **no algorithm identifier in any format**; one seed doubles as an HMAC key | n/a | open |
| The tape, content addresses, snapshot sealing, token hashes | SHA-256, XChaCha20-Poly1305, HMAC-SHA256, 256-bit keys | sound by size | sound by size |
| Releases, packages, the security epoch | content-addressed, **not signed by us** | n/a | a gap, not a regression |
| Passkeys | whatever the platform makes (P-256 in practice) | n/a | vendors |
| Backups (restic) | AES-256, over the hybrid SSH session | closed | n/a |
| Disks, swap | not encrypted | not a quantum question | n/a |
| Mail | the vendor's HTTPS API; DKIM is the vendor's | our side offers hybrid | vendors |
| Phone | bearer in the Keychain, AES-256-GCM for mail, SHA-256 model pins; platform TLS is post-quantum only from OS 26; our floor is iOS 18 | open on older OS | n/a |
| Mike | symmetric sign-in tokens; Ed25519 export manifests **with** an algorithm field; verifies Intel attestation (P-256); no end-to-end encryption | its TLS front was not read | open: Ed25519 |

There is no post-quantum primitive in our own code, in `go.mod` or in the
phone app: what is post-quantum today came with Go, OpenSSH and Caddy.

## 3. Hybrid: the answer

**Where hybrid is the consensus: key exchange.** TLS (RFC 10024,
X25519MLKEM768), SSH (RFC 10042), Signal, iMessage, OpenPGP, age, HPKE and
MLS all ship a curve with ML-KEM first. The reasons in the primary texts:
the new mathematics is younger, implementations have had real bugs, and
the cost is about 1.1 KB a handshake. Germany's BSI recommends
post-quantum key agreement only in hybrid. [C, 3.1]

**Where pure is recommended:** by the NSA, for national security systems
(ML-KEM-1024, ML-DSA-87), though its December advisory permits hybrid key
exchange (**relayed**). A pure ML-KEM option for TLS is in the RFC editor's
queue over a recorded objection. NIST allows hybrids and calls them
"typically expected to be temporary". [C, 3.2]

**Signatures are less settled.** A "composite" (one key, one signature,
both inside) is now an RFC for certificates and is what OpenSSH's hybrid
key type is; Go's standard library verifies none. Two separate signatures,
both required, are simpler to build correctly and are what the BSI and
NIST call a dual signature. [C, 3.4]

**For us:**

| Use | Choice | Size |
| --- | --- | --- |
| Key exchange (TLS, SSH) | what the protocol ships: X25519 with ML-KEM-768 | about 1.2 KB each way |
| Sealing a key to a host (the escrow) | hybrid HPKE from the standard library | about 1.1 KB a wrap |
| Live signatures | Ed25519 and ML-DSA-65, both required, the requirement inside the signed bytes | about 3.4 KB against 64 bytes |
| Roots, releases, tape anchors | those two and SLH-DSA (hash-based) | about 11 KB; rare |
| History | a post-quantum anchor over the tape's head, not a signature per record | kilobytes a day |

A hybrid is only as good as its stronger half, so it does not protect
against lattices failing to a quantum computer; the hash-based third
signature covers that for signatures, and there is no standardised
non-lattice key exchange yet to do the same (HQC is not final). [C, 4]

## 4. Libraries

| Need | Use | Status at our pins |
| --- | --- | --- |
| ML-KEM | `crypto/mlkem` | in Go since 1.24; we pin 1.26; audited in 2025 |
| Hybrid key exchange in TLS | `crypto/tls` defaults | on, as long as nobody sets a curve list |
| Hybrid sealing | `crypto/hpke` | in Go since 1.26 |
| ML-DSA | `crypto/mldsa` | **Go 1.27**; not at our pin; no audit found |
| Hash-based signatures | none in the standard library | third-party only; a decision when E10 is designed |
| File encryption, if we ever need it | age 1.4 (post-quantum recipients by default) | not used today |
| SSH | OpenSSH 10.x | hybrid key exchange by default; the hybrid key type is on by default only from 10.6, and our servers run 10.3 and 10.5 (**observed**) |
| The tunnel | WireGuard's preshared key | supported; not set |

Not recommended: CIRCL ("experimental" by its own words), liboqs (needs
cgo, which we do not have, and says it is not for production), Rosenpass
(no third-party audit found), any pure post-quantum group. [D]

## 5. Messaging (for the chat program)

The first product use of this work is group chat in the chat app "with
encrypted hybrid post-quantum encryption", then the App Store. [M] is
written for that program. In short:

- **State of the art.** Signal's key agreement and ratchet are hybrid
  (PQXDH, then a post-quantum ratchet with ML-KEM-768); Apple's PQ3 is
  hybrid. In both, authentication is still classical. MLS (RFC 9420) has
  hybrid suites in a draft that is at the IESG with an open objection and
  no registered code points (telechat 2026-12-17). No deployment of
  post-quantum MLS was found.
- **No single library covers a web view, Swift, Kotlin and pure Go with a
  post-quantum MLS suite.** The Rust engines reach the first three; Go has
  MLS libraries without post-quantum suites. A hybrid HPKE primitive is
  the one thing native everywhere. Signal's library is AGPL and
  unsupported outside Signal.
- **The researcher's pick:** MLS with the hybrid suite, one Rust engine in
  every client, the Go computer running the same engine beside it,
  Ed25519 signatures until the post-quantum suites are registered, and a
  suite identifier in everything stored. Neither Rust engine is audited.
- **Three conditions whatever the protocol.** The mobile shell loads its
  code from the server at launch, so the cryptography must move into the
  signed app or "end-to-end" means nothing. A hosted agent's keys are held
  by its host. The app ships its own implementation of standard
  algorithms, which Apple's own table treats as not exempt; the filings
  need a lawyer.

- **If the chat adopts Matrix instead** (the chat program's revised
  recommendation): stock Matrix encryption is classical. A hybrid
  handshake carried by us in Matrix's key-agreement layer closes the
  recorded-traffic exposure, because the message layer is symmetric. The
  lead's ruling in [N] is: acceptable only as an interim with a named
  exit, on five conditions (standard ML-KEM, no classical fallback, no
  classical key backup on the server, an audit before the product says
  "post-quantum", an algorithm recorded on everything stored). It makes
  our encrypted rooms unreadable to stock Matrix clients.
- **The chat program then ran such a handshake** on Matrix's unchanged
  crypto library with standard ML-KEM-768. The lead's design review is
  [O]: sound in shape, its three departures from PQXDH are not flaws, and
  it is still an experiment until it has a written specification, checks
  that fail closed, an analysis, vectors, an audited KEM and an audit.
- **The handshake then got a specification**, a second implementation in
  Go and vectors. The second review is [P]: no flaw found in the handshake
  itself; five changes to the page before an auditor reads it, all where
  the handshake meets the client (which stored session a message goes to,
  what "accepted" means on disk, what the device store must have
  established, what refusing the classical path turns off, and numbers
  for "bounded").

## 6. The plan

Thirteen steps in [appendix E](appendix-e-plan.md), in three groups.

- **Free or nearly:** a rerunnable probe of what is really negotiated
  (yellow); a preshared key on the tunnel (red); the certificate key off
  P-256 (orange); SSH accepting only hybrid key exchange (orange); Go 1.27
  (orange); hybrid SSH keys (orange).
- **Design:** separate the key roles; an algorithm identifier in every
  format, verifiers first; the escrow to hybrid HPKE; a post-quantum
  anchor on the tape; dual signatures on the live seams; a post-quantum
  key in the compiled-in trust root; signed releases. All red.
- **Vendors:** the public certificate, passkeys, DKIM, providers'
  endpoints, the phone's OS.

Proposed dates: key exchange by 2026-12-31; formats, Go and the escrow by
2027-01-31; anchors and dual signatures by 2027-03-31.

What cannot be fixed: traffic already recorded under a classical exchange,
and any copy of a classical escrow wrap that has left the host.

## 7. Decisions for the owner

Fourteen in [appendix F](appendix-f-decisions.md). The four that decide the
rest, with the defaults taken if the owner says nothing:

1. **Which threat?** Plan for both the quantum computer and the unconfirmed
   classical weakening; signatures are not deferred.
2. **Hybrid?** Yes, everywhere we choose the algorithm; a hash-based third
   signature on long-lived roots.
3. **Which strength?** What the protocol ships for transport; the highest
   level for rare, long-lived things.
4. **A signature per record, or anchors?** Anchors over the tape's head.

## 8. Where the researchers disagreed, and what settled it

- Whether Cloudflare fronts the site: unknown from the repository; the
  response headers show Caddy and no Cloudflare header (**observed**).
- Whether OpenSSH 10.5 keeps the hybrid default: it negotiated it
  (**observed**).
- In which release the hybrid SSH key type arrived: [C] says experimental
  in 10.3 and enabled in 10.5; [D] says enabled in 10.6. The release notes,
  re-read for the reference page, say experimental and off by default from
  10.4 under the name `ssh-mldsa44-ed25519@openssh.com`, enabled in 10.6
  under the plain name, and that a key made on 10.4 or 10.5 must be made
  again for 10.6. A 10.5 client and server list the suffixed name; a 10.3
  server lists nothing (**observed**). [D] is followed: neither of our
  servers runs a release where the type is on.
- Whether Go 1.26 has `crypto/mldsa`: [M] says so in one row; [D] read the
  release notes and says 1.27. [D] is followed.

## 9. Not found, and not read

- The NSA advisory itself, the New York Times article, the lattice papers,
  and what the weakness is.
- Which key exchange each model provider answers our Go client with; the
  key exchange on the CI runner's SSH; whether the seam has carried
  replication yet; how much traffic was ever recorded.
- DKIM, SPF and DMARC records; where Mike's TLS ends; production key ages
  and rotation history.
- Post-quantum plans for passkeys, the Go checksum database, the Nix cache
  and GitHub; any audit of `crypto/mldsa`, CIRCL or Rosenpass; the share of
  post-quantum traffic (the page returned 403).
- The two issues filed against ML-DSA in TLS in Go 1.27.
- Legal advice of any kind: the export section of [M] is a reading of
  public pages, not counsel.
- Not read by the lead: the appendices' full text beyond their summaries,
  tables and conclusions, and `docs/choir-doctrine.md` and
  `docs/computer-ontology.md` beyond a search for the cryptographic terms.
