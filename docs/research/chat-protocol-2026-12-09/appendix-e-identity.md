# E. Identity and addressing for a chat protocol (research and design, 2026-12-09)

One researcher's page for [the chat-protocol report](README.md), read-only, 2026-12-09. Kept as written apart from local paths; the lead's synthesis, and where it differs from this page, is in the report. Proposals here are the researcher's.


Researcher E. Nothing here is built. Paths under "go-choir" are in the read-only lane
`the research lane` (origin/main); paths under "mike" are in `the Mike repository`
(HEAD dated 2026-10-31; its docs say "state as of 2026-10-27"). No email, host, key or account
id is printed.

## 1. Answer in ten lines

1. Mike and Choir are two unrelated account systems today. Mike users are GoTrue accounts with a
   UUID and an email; Choir users are rows in `users` with a text id and an email. No code in
   either repo reads the other's accounts (grep both, section 2.4).
2. Neither system has a user handle, a user directory, a public profile, or any per-user messaging
   key. Mike shares by email address; Choir already gives every account a public address
   `NNN@<domain>` (a number, not a name), BUILT.
3. A device is not a first-class thing in either system. Both keep session rows; Choir stores a
   `device_info` string, Mike delegates sessions to GoTrue.
4. Choir already holds many Ed25519 keys (per-computer signers, host keys, an escrow X25519 key)
   but they sign receipts and instructions, not messages. The "computer identity key" that would
   be the computer's messaging identity is DESIGNED ONLY (an archived report, 2026-10-15); no code
   has it.
5. Choir has one per-user root key wrapped under the passkey PRF. It is BUILT but is not an E2EE
   key: the server generates the root and receives the PRF output at sign-in (section 2.2).
6. Proposal (default): one address grammar, `name@home`, for every principal; opaque stable ids
   underneath; the address resolves over HTTPS to a signed identity document (identity key,
   device certificates, inbox endpoint, key-package endpoint). Names are labels, ids are identity.
7. Proposal (default): an agent or desk is its own principal with its own key and a signed,
   scoped, revocable delegation from its owner. It is never a copy of the owner's keys.
8. Proposal (default): smallest verification is trust on first use plus the home as the
   authentication service plus loud key-change warnings; key transparency later (the IETF work is
   still draft). Federation and cross-deployment rooms are a later station; guests by link now.
9. Restore and fork are the hard problems for a Choir computer holding E2EE state: restoring an
   old disk rolls back ratchet state. Chat key state must sit outside the restore set.
10. Unknown: whether Secure Enclave or Android Keystore can hold post-quantum keys (handed to the
    PQ program, which has written nothing yet: its research directory is empty).

## 2. Findings, Part 1: what exists today

Status words: BUILT (code read), DEPLOYED (a doc with evidence says so), DESIGNED ONLY, UNVERIFIED.

### 2.1 Mike

| Fact | Status | Source |
| --- | --- | --- |
| A user is a GoTrue `auth.users` row (UUID). The app keeps `user_profiles` (`user_id` unique, `email`, `display_name`, `organisation`, and professional fields). No handle or username column. | BUILT | mike `backend/schema.sql:13-20` |
| Sign-in is email and password (min 8 characters, rate limited), OAuth start and exchange, optional SSO constrained by allowed email domains, password reset. TOTP MFA (`/auth/mfa/*`), with step-up on mutating routes. No passkeys: grep for passkey and webauthn in the backend finds none. | BUILT (docs read; route list not re-read in code) | mike `docs/authentication.md:5-25`; `backend/src/lib/ssoConfig.ts:14-29` |
| A session is a GoTrue session carried as an HttpOnly cookie; a Bearer token path exists "for older Word add-ins, load tests, API clients". A Word add-in gets its own session by an encrypted short-lived handoff ticket. A session is not modelled as a device. | BUILT | mike `backend/src/middleware/auth.ts:122-175`; `docs/authentication.md` |
| The mobile app is a Capacitor shell around the web app. Session token to live in Keychain/Keystore via a plugin that is "required before ship, not installed". The device talks only to the firm's server over the firm VPN. | DESIGNED ONLY (plugin not installed) | mike `mobile/README.md:73,360,378,606` |
| No per-user or per-device cryptographic keys for messaging. The only keys: a server Ed25519 key that signs project export manifests (public key fetched from a route, domain-separated), and the secrets vault (a browser seals a credential to a vault key whose fingerprint the web app pins at build time). | BUILT | mike `docs/tamper-evident-exports.md:25-60`; `docs/vault.md` (threat table) |
| Organisations: `organizations` (UUID, name, creator), `org_members` (user, role `admin` or `member`; DB trigger keeps at least one admin), `org_invitations` keyed by lowercased email, status, 14-day expiry. Membership is never granted directly: it appears only when the invited account accepts. SSO domains are a deployment env setting, not an org property. | BUILT | mike `backend/schema.sql:315-338,408-430`; `docs/organizations.md` |
| Sharing is by email. Project, chat and tabular grants are keyed by normalised email, so they "belong to whoever holds that address"; a trigger moves grants when an account's email changes, because a reassigned mailbox would otherwise inherit them. | BUILT | mike `backend/schema.sql:175-200` |
| A people lookup exists but only inside access scopes: a loader maps profiles by email and id for attribution; directory search is of projects and files, not of people. No user directory, no public profile. | BUILT | mike `backend/src/lib/userLookup.ts:1-60`; `backend/src/modules/projects/projects.routes.ts:79-90` |
| Audit log of activity, visible to the actor and to people with access to the project; org admins have no cryptographic powers because there are none. Deletion policy is a draft for legal review. | BUILT / DESIGNED ONLY | mike `docs/audit-log.md`; `docs/deletion-policy.md:1-8` |
| Mike is deployed per firm (AGPL, self-hosted, firm VPN). "Firm admins have no access" is the stated rule for vault secrets. | BUILT (docs) | mike `docs/vault.md` table; `mobile/README.md:73` |

### 2.2 go-choir

| Fact | Status | Source |
| --- | --- | --- |
| Account: `users(id TEXT, email UNIQUE)`. Passkeys in `credentials` (public key, sign count, `prf_capable`, `prf_salt`). Email sign-in (code or link), recovery mail, device-authorisation grants, API keys (hash, scopes, optional `computer_id`, revocable), refresh sessions with a `device_info` string, an account switcher. An address must be proved in the same ceremony as account creation. | BUILT; email sign-in marked DEPLOYED | go-choir `internal/auth/store.go:29-135,177-232`; `docs/design/email-sign-in-2026-10-31.md:1-5`; `docs/changes.md` (the 2026-11-24 entry) |
| Per-user ROOT key wrapped under the passkey PRF (`owner_root_key_wraps`, protector `passkey_prf`). On a PRF-capable sign-in the server generates the root if none exists, derives the wrap key from the PRF output it receives, seals the root, and can return it to the client. So the server sees both the PRF output and the root. This is a custody feature, not E2EE. Whether it is on in production: UNVERIFIED. | BUILT (code read); deployment UNVERIFIED | go-choir `internal/auth/handlers.go:1128-1214`; `internal/auth/store.go:982-1042`; `internal/keyescrow/keyescrow.go:1-40` |
| Public address: every account has a numbered address `NNN@<primary domain>`; ranges are fixed (users 1 to 9,999,999, then 110,000,000 up; tests apart; 000 is the owner). The sign-in email is never shown. The route is named for the "public address" so an account may later choose its own. | BUILT | go-choir `internal/maild/public_addresses.go:1-30`; `internal/maild/numbers.go:14-35` |
| Mail aliases have target types `user` and `reserved`; no computer or desk target. | BUILT | go-choir `internal/maild/numbers.go:170,301,398` |
| Computer identity: `computer-<hex>`, stable; the VM is replaceable; a fork is a new computer with a new identity (ontology). | BUILT / ontology | go-choir `docs/system-map.md` (parts); `docs/computer-ontology.md:74,227` |
| Computer keys in the guest: two Ed25519 signers (guest-core and verifier-control) with keys on the data disk under `/mnt/persistent/choir-signers/...`, each behind a unix socket as its own uid. The host pins the verifier key. A key generated over a recorded prior key is recorded as provenance. | BUILT | go-choir `nix/autoputer-vm.nix:697-701,773-776`; `internal/receiptsigner/signing.go:20-60,95-140` |
| Lost data disk regenerates the verifier key and locks the computer out of checkpoints until re-pinned; a re-pin route exists. Problem record said fix "not merged" on 2026-11-02; code for it (`proxy/verifier_repin.go`, provenance) is on main. | BUILT; deployment UNVERIFIED | go-choir `docs/problems/verifier-key-regenerated-locks-out-checkpoints-2026-11-02.md:1-40`; `internal/proxy/verifier_repin.go` |
| Guest-signed verdict (self-development ballot): the independent-reviewer seat is signed by the computer's guest-core key (management's Verify verdict); the other seat by a platform-control host key; the reducer needs both. The guest-core signer will sign exactly one ballot seat (kind `ConsensusBallot`, issuer `choir-management`). The guest's public key is the one it presents. | BUILT | go-choir `internal/platform/standing_consensus.go:1-22`; `internal/receiptsigner/receiptsigner.go:100-160` |
| Host keys: platform-control (Ed25519, corpusd; signs receipts, pins, mode receipts, published version manifests); home instruction and forwarding keys (Ed25519) to sites; a host escrow X25519 key, sealed at rest, wrapping each computer's data key (XChaCha20-Poly1305). Tape key "may be on every server" (owner, durable-hosts decision). | BUILT (escrow sealing "not deployed" per current-architecture); owner decision recorded | go-choir `internal/platform/signing.go:97-135`; `docs/reference/COLD-MOVE.md:74-102`; `docs/current-architecture.md:217`; `docs/definitions/choir-durable-hosts-2026-12-08.md:332-334` |
| Published objects: a version manifest is signed by the platform key, not by the author's key. A reader verifies the platform, not a person. | BUILT | go-choir `internal/platform/signing.go:97-135` |
| Desk identity: a desk is a name in `deskmanifest` (management, texture, research, engineering, conductor, mail and package desks); an agent id is `<desk>:<subject>`; recipient strings resolve through `ResolveAddress` or are refused. No key per desk. | BUILT | go-choir `internal/deskmanifest/manifest.go:1-50`; `internal/agentcore/address_resolver.go:174-200` |
| Proposed key model (2026-10-15): keys = boundaries. Owner: passkey. Host: one key per deciding service. Computer: one identity key plus certified realisation keys, escrowed, "never re-minted for an existing computer". Desks: principals but no keys until a desk is its own boundary (non-root runtime, per-desk signer, an outside verifier needing separation). Computer key must never authorise its own effects. Rotation by `key_rotated` event; revocation rows in `control_key_history`. | DESIGNED ONLY (archived report; the computer identity key is absent from code: search finds `ComputerKeyPinned` only in a comment) | go-choir `pre-2026-12-16 archive `reports/principal-identity-and-signed-acts-2026-10-15.md` (in git history):25-66,399-525,720-806`; `internal/platform/standing_consensus.go` |
| What happens to keys: planned restart and restore keep the data disk, so the signer keys persist; a lost disk regenerates realisation keys (above); a fork gets new keys (design). A restore to an older snapshot would restore an older signer state and any ratchet state kept on that disk: whether snapshots include `choir-signers` is UNVERIFIED. A host move (cold move) moves the data image, so keys travel with it by inference; the epoch fence stops the old copy writing the tape. | mixed | go-choir `docs/reference/COLD-MOVE.md`; report section 4 "Restore", "Lost disk", "Fork re-keying" |
| Passkeys in the phone app: only builds listed in `appids` may use the site's passkeys; PRF is read in web authentication. | BUILT | go-choir `internal/appids/appids.go:1-25` |

### 2.3 Hostauth, hostlink, guestident, mirrorgrant

These are transport and authority seams, not identities of people. `hostauth` is a host-internal
shared secret for service-to-service calls (`internal/hostauth/hostauth.go:1-30`); `hostlink` is a
retrying HTTP client for guest-to-host calls (`internal/hostlink/hostlink.go:1-20`); `guestident`
names a guest by the pair (site, address), believed only from the ingress's tunnel address
(`internal/guestident/guestident.go:1-40`); `mirrorgrant` is a per-computer package-mirror
switch (`internal/mirrorgrant/mirrorgrant.go:1-10`). None is an identity a chat protocol can use
as is. Relevant lesson: a guest's identity today is network-derived (its address), and the
archived report names exactly that as the defect to remove ("treats where a request came from as
who signed it", same file, line 69-78).

### 2.4 Are Mike accounts and Choir accounts related?

No, not in code. In mike, a grep for go-choir, choir.news and "choir computer" outside docs and
infra finds only infrastructure (the Node A host module for the builder VM) and reports; no auth
or profile code. In go-choir, mentions of Mike are in docs: "Mike stays, as a chat client of a
Choir computer" (`docs/big-picture.md:100`) is a decision, with no code behind it that I found.
The two systems share an owner and a host, not accounts. DESIGNED ONLY for any link.

### 2.5 The sibling PQ program

`the post-quantum research lane/docs/research/postquantum-2026-12-09/` exists and is empty; the only
file is the owner's words (`docs/design/owner-direction-postquantum-and-direct-messages-2026-12-09.md`,
39 lines), which says the report and goal file are not written. NOT FOUND: any PQ output.

## 3. Findings, Part 2: prior art (primary sources read 2026-12-09)

Format: claim | status | URL | quote.

| Claim | Status | URL | Load-bearing text |
| --- | --- | --- | --- |
| MLS makes identity an application matter. A credential ties identities to a signing key, and the AS validates it whenever a new credential enters a group. | VERIFIED | https://www.rfc-editor.org/rfc/rfc9420.html | "Each member of a group presents a credential that provides one or more identities for the member and associates them with the member's signing key." "Whenever a new credential is introduced in the group, it MUST be validated with the AS." "The application using MLS is responsible for specifying which identifiers it finds acceptable." |
| The AS is a trusted party; "MLS assumes a trusted AS but a largely untrusted DS". | VERIFIED | same | quoted |
| RFC 9750 (architecture, April 2025, Informational): AS "issue[s] credentials to clients that attest to bindings between identities and signature key pairs"; compromise "could allow an adversary to ... impersonate group members"; clients of one user need not share a key; with key transparency, issuance "would correspond to the insertion of a key in a KT log". | VERIFIED | https://www.rfc-editor.org/rfc/rfc9750.html | quoted. I read the first 100,000 of 123,986 characters. |
| Matrix: user id is `@localpart:domain`, the domain being the homeserver that allocated the account; max 255 bytes. Cross-signing has master, self-signing and user-signing keys; users upload them; spec v1.19. Verifying individual devices of other users is deprecated (changed v1.18) in favour of the master key. | VERIFIED | https://spec.matrix.org/latest/appendices/ and https://spec.matrix.org/latest/client-server-api/ | "Users within Matrix are uniquely identified by their Matrix user ID ... @localpart:domain". "Verifying individual devices of other users is deprecated." |
| Signal: usernames "aren't logins or handles", they are a way to connect without sharing a phone number; registration still needs a number. | RELAYED (search summary of Signal's 2024 post; direct post URL 404 on my guess) | https://signal.org/blog/phone-number-privacy-usernames/ | not read directly |
| Signal automatic key verification (posted 11 Aug 2026): built on key transparency, log audited by Cloudflare and Trail of Bits; your app verifies your own number and username data; verifying someone else needs their phone number, so a username-only contact cannot be verified; it "does not verify the identity of the user who controls a particular phone number or username". Safety numbers remain. | VERIFIED | https://signal.org/blog/automatic-key-verification/ | quoted |
| WhatsApp key transparency: an Auditable Key Directory (AKD), an append-only map of keys to accounts, open-source Rust; clients verify automatically; fully available on Android and iOS; Cloudflare audits (search summary; I did not read the Cloudflare page). | VERIFIED (Meta post); auditor RELAYED | https://engineering.fb.com/2023/04/13/security/whatsapp-key-transparency/ | "The AKD will enable WhatsApp clients to automatically validate that a user's encryption key is genuine." |
| Apple iMessage Contact Key Verification (2023-10-27): account-level ECDSA signing key "generated on the user's device and stored in iCloud Keychain"; a log-backed map as in CONIKS; developer previews at that date. Current availability not re-checked. | VERIFIED (2023 post) | https://security.apple.com/blog/imessage-contact-key-verification/ | quoted |
| IETF KEYTRANS: charter: standard for "verifying identity-to-public-key bindings in an authentication service" with users able to check "a globally consistent set of key bindings". Documents on 2026-12-09: protocol draft-ietf-keytrans-protocol-06 (WG document, 2026-11-02); architecture draft-ietf-keytrans-architecture-13 in the RFC Editor queue, blocked on author input (2026-12-03). The protocol draft is not an RFC. | VERIFIED | https://datatracker.ietf.org/wg/keytrans/about/ and /documents/ | table read |
| IETF MIMI: interop for E2EE messaging services on MLS; charter lists identifier naming and user discovery as milestones but I found no linked documents; new identity formats are out of scope. | VERIFIED (charter); documents NOT FOUND | https://datatracker.ietf.org/wg/mimi/about/ | "specify how identity building blocks, such as X.509 certificates or Verifiable Credentials, can provide cross-service identity" |
| atproto: `did:plc` and `did:web` are the supported DID methods; the DID document holds the signing key, the handle (in `alsoKnownAs`) and the server endpoint; `did:web` "offers no way to migrate or recover if control of that domain is lost". Handles are DNS names, resolved by DNS TXT or `/.well-known/atproto-did`, and "must be bi-directionally linked to a DID". | VERIFIED | https://atproto.com/specs/did ; https://atproto.com/specs/handle | quoted |
| Nostr: a user is a keypair; events carry `pubkey` and a Schnorr signature. NIP-05 maps `name@domain` to a key via a well-known file, and says it "is not intended to verify a user, but only to identify them"; "clients must always follow public keys, not NIP-05 addresses". Why this loses accounts (no recovery or rotation of the identity key) is my inference, not a quote. | VERIFIED (quotes); inference marked | https://github.com/nostr-protocol/nips/blob/master/01.md ; .../05.md | quoted |
| WebFinger (RFC 7033): discovery of information about a person from `acct:` or other URIs at `/.well-known/webfinger`, HTTPS required, must not expose personal data without authorisation. | VERIFIED | https://www.rfc-editor.org/rfc/rfc7033.html | quoted |
| Keybase: a proof is a signed statement tying an account to an external identity, checked by finding a matching signed post; an account's history is a sigchain of signed links each with a sequence number and previous hash, so the server cannot create or omit links. Page footer 2022; live status NOT VERIFIED. | VERIFIED (page); status NOT FOUND | https://book.keybase.io/docs/server | quoted |
| WebAuthn PRF extension: lets a relying party get outputs from a PRF tied to a credential. MDN browser-compat data (read from the data repository today): `create()` support Chrome 116, Firefox 139 (not macOS in 135-138), Safari 18; `get()` support Chrome 116, Firefox 139, Safari NOT listed as supported (bug open); webview_android false, webview_ios mirrors Safari. So a passkey can derive a secret, in a browser, on some platforms, but not inside an embedded web view. I did not test a device. | VERIFIED (data file); device behaviour UNVERIFIED | https://developer.mozilla.org/en-US/docs/Web/API/Web_Authentication_API/WebAuthn_extensions ; https://raw.githubusercontent.com/mdn/browser-compat-data/main/api/CredentialsContainer.json | the `get` Safari entry is `version_added: false`. The data may lag Safari reality. |
| A passkey cannot sign arbitrary messages as a messaging key through WebAuthn: it signs a challenge in an assertion that carries the origin. It can derive a symmetric secret through PRF. (Reasoned from the spec's two functions; the origin binding is stated in go-choir's own report, section S3.) | inference | MDN page above; go-choir report line 78-84 | |
| A2A: an AgentCard is "a JSON metadata document published by an A2A Server" describing identity, capabilities, skills, endpoint and auth; scheme types include API key, HTTP, OAuth 2.0, OpenID Connect, mutual TLS; there is a section on Agent Card signing; spec version 1.0.0. I did not read the signing text or the well-known path. | VERIFIED (version, nature); signing and path NOT READ | https://a2a-protocol.org/latest/specification/ | |

What the prior art says, in my words (inference): every deployed system separates a stable
identity id, a mutable human label, and per-device keys. The label-to-id link is checked from
both sides (atproto) or by a home authority (Matrix, MLS AS). Transparency logs are deployed by
the biggest vendors, but their protocol is still a draft at IETF; a small deployment should leave
a place for a log, not build one.

## 4. Part 3: the design (PROPOSAL)

### 4.1 One namespace or several

Options:
A. Several unrelated namespaces (an email for users, `computer-<hex>` for computers, `desk:subject`
   for agents, UUIDs for rooms), a directory joining them.
B. One grammar, `local@home`, for every principal, with a typed opaque id underneath.
C. Key as identity (Nostr): the address is the public key.

Default: B. A principal has a typed, stable, opaque id (`user`, `device`, `org`, `computer`,
`desk`, `agent`, `room`) that never changes and is never shown as a primary label. It also has
zero or more labels `local@home`, where `home` is the domain of the deployment that allocated it
(Matrix and atproto do this). The label is checked from both sides: the home's identity document
for `local@home` names the id, and the id's document names the label.

Concrete forms (illustrative):
- person: `ada@<home>`; today's Choir public address `NNN@<home>` is already a valid label, so
  Choir accounts need no new allocation to start.
- device: no address; a device is a leaf key listed in its owner's document.
- organisation: `org:<id>`, label `acme@<home>` optional; membership comes from the home's AS.
- computer: id `computer-<hex>`; label optional.
- agent (desk): `<desk>.<owner-label>`, for example `management.ada@<home>`, which the room shows
  as "management, agent of ada". The existing `<desk>:<subject>` agent id is the internal form.
- room: `room-<random>@<home-of-creator>`; the room has no key of its own except its MLS group.

What an address resolves to: a signed identity document fetched over HTTPS from a well-known
path on `home` (WebFinger-shaped discovery, RFC 7033). It holds: the id, the current identity
public key, the device list with certificates, the inbox endpoint, a key-package endpoint (MLS
KeyPackages), the hash of the previous document (a Keybase-style sigchain, so a transparency log
can be added later without a format change), and revocations. It does not hold the email, ever
(Mike's email-keyed grants show the cost: a reassigned mailbox inherits access, `schema.sql:175-183`).

Strongest objection: one grammar makes `management.ada@home` look like a person and invites
impersonation of people by agents. Answer: the id type is part of every credential and the room
UI renders agents differently; the objection is a reason to test rendering, not to split the
namespace. Second objection: DNS-backed homes make a small deployment depend on a domain and on
HTTPS availability (did:web's own spec says it cannot recover from domain loss). Answer: that is
true; a person who loses their home loses their address, which is no worse than Matrix.

### 4.2 Keys

| Principal | Key | Where it lives | Notes |
| --- | --- | --- | --- |
| User | one identity signing key | derived or wrapped on the user's devices; never on the server in clear | signs device certificates and delegations; Matrix master-key idea |
| Device | one leaf signing key plus MLS KeyPackages | phone: platform keystore; browser: wrapped by a passkey-PRF secret where the platform supports it; a computer: the guest's signer | an MLS member is a device (RFC 9420: no requirement that a user's clients share a key, per RFC 9750) |
| Organisation | none by default | the home's AS attests membership | optional org compliance principal, section 4.6 |
| Computer | the computer identity key of the 2026-10-15 design | guest signer, escrowed, outside the restore set | does not exist yet; see below |
| Desk or agent | its own leaf key, plus a delegation certificate | the guest runtime's signer | see below |
| Room | the MLS group | the members | no separate room key |

Agent: owner's device or its own principal? Options: (1) an agent is a device of its owner and
holds the owner's keys; (2) an agent is its own principal with its own key and a signed
delegation, visible as "agent of X", revocable. Default: (2).

Argument: the repo's own report found that a desk is accountable but not a separate trust
domain: confinement gives honest attribution, not keys, until the runtime is non-root and a
per-desk signer exists (report section 2.4). So in v1 the agent's leaf key is held by the
computer's runtime signer, and the credential says exactly that: id type `desk`, owner id,
computer id, the delegation (scope, room list or room-class, expiry), signed by the owner's
identity key, with the computer key certifying the leaf. A reader then sees "key held by X's
computer", not "management is independent". Choice (1) would give the agent every room the owner
has (an agent prompt-injected from a web page would read all of the owner's chats) and would make
revoking an agent mean rotating the owner's keys. The vault design in Mike already treats the
agent as someone who must use credentials without holding them (`docs/vault.md`), which fits (2).

Strongest objection to (2): every agent per room is an MLS member, so rooms with several desks
get large, and an offline computer means an offline member. Answer: a computer-level agent
(one leaf for the whole computer, desk named in the message) is an acceptable first cut; make the
delegation list the desks the leaf may speak for.

A Choir computer's key and survival (PROPOSAL, from the 2026-10-15 design):
- It is generated in the guest at genesis, pinned by a platform-signed receipt, escrowed under the
  host escrow key (as the data key already is), and never re-minted for an existing computer.
- Planned restart: nothing changes; the data disk stays.
- Restore to an earlier checkpoint: the chat state is the problem. An MLS or ratchet state restored
  from an old snapshot repeats keys already used. Rule: chat key state is not part of the product
  restore set; after a restore the computer leaves its groups and rejoins as a new leaf (an honest,
  visible "restored" event in the room). Whether the snapshot today includes the signer directory
  is UNVERIFIED and must be read before this is built.
- Move to another host: the data image moves with the key; the epoch fence already stops the old
  placement from writing. A memory snapshot resumed twice would duplicate state; the report says a
  one-shot snapshot rule is needed first.
- Fork: new computer, new keys, never copied (the ontology and the report already say so).
- Lost disk: the key returns from escrow; leaf keys are re-minted and re-certified (report section 4).
  Today's behaviour is a lockout until re-pin (problem record above).

Phone: iPhone and Android keep the identity and leaf keys in the platform keystore (Mike's mobile
README plans Keychain/Keystore for the session token only). Post-quantum keys: I did not verify,
and the PQ program has not written, whether Secure Enclave or Android Keystore can hold ML-KEM or
ML-DSA keys. The design assumes they cannot hold them directly: the platform key then wraps a
software PQ key stored in app storage. That is a question handed to the PQ program: "Which
hardware keystores can hold which post-quantum algorithms today, and what is the wrapping
fallback?" Also: PRF is not available in embedded web views per the MDN data above, which matters
for Mike's Capacitor shell; Choir's phone app is Exact with native voice only, so it may use
native passkey APIs (UNVERIFIED).

### 4.3 Verification

Options: trust on first use (TOFU); the home or organisation as authentication service; a key
transparency log; safety numbers or a QR code scan.

Default for the smallest version: TOFU plus the home as AS plus a visible, blocking key-change
notice. The home signs the identity document and device certificates for its users (the MLS
AS role; RFC 9750 warns compromise of the AS lets an attacker impersonate members, so the home's
signing key must be offline-certified and listed in the room's group context). A pinned prior
identity key that changes without a signed rotation from the old one raises a warning. Safety
numbers or a QR scan are a second step, and are offered only for rooms the user marks as
sensitive. A key transparency log is not built now: the IETF protocol draft is at version 06 and
not an RFC, though WhatsApp (AKD) and Apple run logs and Signal has just shipped one. The
sigchain in the identity document keeps the door open.

For organisations (Mike): the org admin role and invitation flow already exist
(`schema.sql:329-338,408-430`). Org-attested identity means: the org's home signs "this key belongs
to member M of org O" at invitation acceptance. This reuses the consent step Mike already
requires (membership appears only when the invitee accepts).

Strongest objection: TOFU plus a home-signed AS means the home can substitute keys silently,
which a lawyer will say is not end-to-end. Answer: true until a log or safety numbers exist;
say so in the product, and make the log the next station.

### 4.4 Outside people, guests, and two deployments

- Invited by link: a link carries a room-scoped invitation token; the guest gets a temporary
  principal `guest-<random>@<room-home>` with a leaf key made in the browser; the room shows
  "guest, invited by ada". Upgrade to an account keeps the leaf key's history by a signed
  statement. By email: an invitation sent to an address is only an introduction; the identity is
  the key the guest makes, never the email.
- Mike and Choir are separate account systems. Options: a shared identity service for both;
  federation by home-qualified names; no cross-home in v1. Default: reserve the grammar now,
  build single-home rooms plus guests first, and federate later by fetching the other home's
  identity document (the home is the only trusted party for its own people). A shared identity
  service is rejected: it makes one deployment's outage or compromise everyone's, and Mike's
  firms run on firm networks (`mobile/README.md:73`) and will not hand their directory to a
  third party. Strongest objection: a Choir computer talking to a Mike user then needs both homes
  to be reachable and to agree on names. Answer: yes; it is the same condition mail has.
- Choir computers speaking the protocol: a computer's address is its owner's label plus a type
  (`computer` leaf), so a Choir computer joins a Mike room as an agent principal of its owner,
  with the delegation. It does not become a member under its own bare name.

### 4.5 Account recovery against E2EE

- A user loses all devices. Options: lose history and rejoin as a new device (Signal-like);
  a user-held recovery code; server-held key backup wrapped by a passkey PRF (what Choir's root
  key already approximates, and which is not zero knowledge today); an organisation escrow.
- Default: rejoin as a new device after the home's sign-in (email code or passkey), with old
  messages unreadable unless the user holds a recovery code made at setup or another device is
  present. Do not reuse the existing server-generated root as the messaging key: the server sees
  it (section 2.2). A messaging root must be generated on the client.
- Org admin power (the legal product): admin roles exist, with the right to remove members and
  invite. Compliance need versus E2EE is a product choice, not a cryptographic one. Default: an
  admin cannot read silently. If an organisation requires archival, it is an explicit
  "compliance member" principal of the room, added by the group's rules, visible in the member
  list and in the credential, and removable only by leaving the room's policy; users see it
  before they write. Mike's own draft deletion policy already says some data must be
  undeletable and some deletable at once (`docs/deletion-policy.md:11-20`), which implies this
  must be per-room policy, not global.
- Deletion and keys: deleting a Choir account already purges keys, wraps and the account
  (`internal/auth/deletion_store.go:710`, plus the runner). For chat: deleting an account removes
  its leaves from groups and its identity document; messages already decrypted on others' devices
  remain theirs. Cryptographic erasure of a room's history needs the room to delete its epoch
  secrets, which is a room policy. Mike's deletion policy is a draft; I have not read its
  proposed section.

### 4.6 What must exist versus be built

| Thing | In Mike? | In Choir? | To build |
| --- | --- | --- | --- |
| Stable user id | yes (GoTrue UUID) | yes (`users.id`) | map both to a typed principal id |
| Human label (handle) | no (email only) | partial (numbered public address) | name allocation per home; labels checked both ways |
| User directory or search | no (project and file search only) | no | opt-in, privacy-bounded lookup; start with exact-address resolution only |
| Public profile | no | no | the identity document, minimal fields |
| Passkeys | no | yes | Mike would need a sign-in path that can supply a device key |
| Email sign-in | password and OAuth/SSO | yes | none |
| Device as first-class | no | no (a `device_info` string) | a device table with leaf keys and certificates |
| User identity key | no | server-generated root (not E2EE) | client-generated identity key |
| Organisation, roles, invitations | yes | no | home-signed membership attestation; Choir has no orgs |
| Computer identity key | n/a | designed only | build S4 of the 2026-10-15 report, outside restore set |
| Agent delegation certificate | no | no | signed, scoped, expiring, revocable |
| Key package service, inbox | no | no (maild is mail) | the protocol's own services (sibling pages) |
| Key transparency log | no | no | later station; keep sigchain format |
| Guest identities | sharing by email grants | no | link tokens and ephemeral leaves |
| Hardware key custody on the phone | planned, not installed | passkeys only | keystore wrapping; PQ answer from PQ program |

## 5. NOT FOUND / UNVERIFIED

- Any output of the PQ program (directory empty).
- Whether the owner-root passkey PRF wrap is live in production (code read only).
- Whether the signer directory is inside a snapshot or restore set (not read in the snapshot code).
- Whether a computer identity key exists in code under another name (search for the report's
  names found only a comment).
- Whether the verifier re-pin fix is deployed.
- Mike backend code for each route (I read docs, schema, the auth middleware and lookup helpers,
  not every module); Mike has passkey or device code under another name: grep found none.
- Signal's 2024 usernames post directly (search summary only, RELAYED); Cloudflare's WhatsApp
  auditing page (not opened); Apple CKV's current availability (the 2023 post only).
- MIMI identifier and user-discovery drafts: charter milestones exist, no document linked on the
  page I read.
- A2A Agent Card signing text and the well-known path.
- Safari PRF `get()` support: the data file says false; Safari's behaviour on a real device
  untested. Native app passkey PRF behaviour untested.
- Whether Secure Enclave or Keystore hold PQ keys.
- Keybase's present status.
- RFC 9750 and RFC 9420 and the Matrix spec were read in the first 100,000 characters only.

## 6. Questions for the owner

1. Address form. Options: `name@home` with opaque ids under it; opaque ids only; key as
   identity. Default: `name@home`, starting with today's numbered Choir addresses.
2. Agent identity. Options: agent as a device of its owner; own principal with delegation.
   Default: own principal with delegation, one leaf per computer in v1.
3. Org compliance. Options: no admin read ever; an explicit visible compliance member per room;
   hidden admin escrow. Default: no read, with the visible compliance member as the only
   exception, decided room by room.
4. Federation. Options: single home plus guests first; a shared identity service; federate now.
   Default: single home plus guests, reserve the grammar.
5. Verification. Options: TOFU plus home AS; add safety numbers; add a log. Default: TOFU plus
   home AS, safety numbers for sensitive rooms next, a log later.
6. Recovery. Options: rejoin without history; user recovery code; PRF-wrapped server backup.
   Default: rejoin without history, plus an optional user-held recovery code.
7. Restore. Chat key state outside the restore set, so a restored computer rejoins as a new
   leaf. Default: yes.

## 7. Sources

Fetched 2026-12-09 unless noted: rfc-editor.org RFC 9750, RFC 9420 (credentials), RFC 7033;
datatracker.ietf.org KEYTRANS (about, documents) and MIMI (about); spec.matrix.org client-server
API and appendices (v1.19); signal.org blog automatic-key-verification; engineering.fb.com
WhatsApp key transparency (2023-04-13); security.apple.com CKV (2023-10-27); atproto.com DID and
handle specs; github.com nostr-protocol NIP-01 and NIP-05; book.keybase.io docs/server; MDN
WebAuthn extensions page and raw browser-compat-data for `CredentialsContainer`;
a2a-protocol.org specification (first 100,000 characters); web search summaries for Signal
usernames, WhatsApp, and Apple CKV (RELAYED).

Repo files read: go-choir `CLAUDE.md`, `docs/system-map.md` (opening), `docs/current-architecture.md`
(greps), `docs/big-picture.md`, `docs/computer-ontology.md` (greps), `docs/definitions/choir-durable-hosts-2026-12-08.md`
(greps), `docs/reference/COLD-MOVE.md` (greps), `docs/design/email-sign-in-2026-10-31.md` (head),
`docs/problems/verifier-key-regenerated-locks-out-checkpoints-2026-11-02.md`,
`pre-2026-12-16 archive `reports/principal-identity-and-signed-acts-2026-10-15.md` (in git history)` (sections 0 head, 2, 4),
`internal/auth/store.go`, `internal/auth/handlers.go` (PRF region), `internal/keyescrow/*.go`
(heads), `internal/receiptsigner/*.go`, `internal/platform/standing_consensus.go` and `signing.go`,
`internal/maild/public_addresses.go` and `numbers.go`, `internal/deskmanifest/manifest.go`,
`internal/agentcore/address_resolver.go`, `internal/guestident`, `internal/hostauth`,
`internal/hostlink`, `internal/mirrorgrant`, `internal/appids` (heads), `nix/autoputer-vm.nix`
(greps); pq-research lane `docs/design/owner-direction-postquantum-and-direct-messages-2026-12-09.md`.
Mike (read only): `docs/authentication.md`, `account.md`, `organizations.md`, `projects.md`,
`audit-log.md`, `tamper-evident-exports.md`, `deletion-policy.md` (head), `vault.md` (head),
`mobile/README.md` (greps), `backend/schema.sql` (profiles, organisations, invitations, grants
trigger), `backend/src/middleware/auth.ts`, `backend/src/lib/userLookup.ts`, `ssoConfig.ts`,
`resourcePeople.ts` (head), `agentIdentity.ts` (head).
