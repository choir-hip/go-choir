# L: the AT Protocol (atproto) as a full candidate (read 2026-12-09)

One researcher's page for [the chat-protocol report](README.md), read-only, 2026-12-09. Kept as written apart from local paths; the lead's synthesis, and where it differs from this page, is in [appendix I](appendix-i-build-or-adopt.md). Proposals here are the researcher's.

Researcher L. Reading only. Primary sources fetched 2026-12-09 (today); where a
fact comes from a search summary or a page I could not open it is marked RELAYED.
Format of claims: claim | status | URL | date. All dates are 2026-12-09 unless a
source date is given. I do not conclude build versus adopt.

A caution on method. Several pages were read through a fetch tool that returns a
model-written summary of the page, not the page. Where I wanted a quotation I
re-fetched the raw text with curl (spec text on atproto.com, raw files on
raw.githubusercontent.com). Where only a summary exists I say "summary". The
GitHub API rate limit ran out partway through, so some repository facts
(release lists for indigo, Kotlin and Swift SDK repos) are missing; see section 3.

## 1. Answer in ten lines

1. atproto is public by default and always was. A new layer, "spaces", for
   non-public data went to public beta on 2026-12-01, eight days ago. The spec
   says it provides "access control, not confidentiality" and "is not end-to-end
   encrypted": the PDS and authorised apps can read space data. E2EE is "a
   separate concern that may be layered on top by an application".
2. There is no E2EE messaging in atproto itself. The one E2EE messenger on atproto
   identity that is shipping is Germ DM (MLS-based, a hybrid post-quantum
   combiner since 2026-07-29, iOS and Android). Its messages do not travel
   through atproto servers; atproto supplies the handle, the DID and a place to
   publish a key. The Germ app's source is not in its public repositories as far
   as I could see; its protocol libraries are MIT.
3. Bluesky's own DMs and (since 2026-06-11) group chats are a centralised service
   (`chat.bsky.*`, proxied to one chat service), not E2EE. Bluesky's encrypted
   option is Germ. I found no first-party plan for native E2EE DMs.
4. Post-quantum: Bluesky's post of 2026-12-04 is a direction with no dates:
   add ML-DSA next to ECDSA, then phase ECDSA out; "no known attack today".
   Today every identity, commit and OAuth key is P-256 or K-256 ECDSA. So a
   `name@home` built on atproto identity would have classical-only identity keys.
5. Identity is strong and real: `did:plc` (rotation keys, user may hold one, 72
   hour recovery) and `did:web`; handles are DNS names checked both ways; account
   migration between hosts exists and works with a hostile old host only if the
   user holds their own rotation key. `did:plc` still rests on one directory;
   an independent Swiss association was formed (2026-08) but I found no source
   that the operation has been handed over.
6. Anyone can host a PDS: the official image is MIT/Apache, asks 1 GB RAM, 1
   CPU, 20 GB for 1 to 20 users. Over 1,300 PDS hosts enabled spaces within 24
   hours (Bluesky's own count). But a new PDS is rate-limited by the main relay
   "until you've established a track record", and a PDS is not a messaging hub.
7. An artifact as a public record addressed by `at://` works today, but record
   history is not kept: the spec says deletion leaves no trace and a multi-version
   mechanism "may be implemented" later. A pinned version needs your own scheme.
   A permissioned artifact would be a record in a space, but spaces are readable
   by the host and apps, not key-in-the-link private.
8. SDKs: TypeScript official and fresh (`@atproto/api` 0.33.3, 2026-12-08, MIT);
   Go official in indigo (OAuth client, identity, repo, syntax; "under active
   development ... may break"); Swift and Kotlin are community libraries, not
   official. Moderation: Ozone (MIT/Apache) plus labelers; none of it reaches
   inside E2EE messages.
9. Governance: reference code dual MIT/Apache-2.0; Bluesky owns the "ATPROTOCOL"
   trademark (2026-07-15) and says it will transfer it to an independent body;
   an IETF working group "atp" exists (2026-04) but covers repo, sync and the
   `at:` URI, not PLC, OAuth, Lexicon or private data. One company still runs
   the main relay, the main AppView and (until a handover is shown) PLC.
10. Unknown: any published plan or date for E2EE, MLS or post-quantum identity
    in the protocol; any published number of independent PDS hosts that serve
    people (as opposed to 1,300 that enabled a flag); any push-notification story.

## 2. Findings by question

### Q1. Identity layer

| Claim | Status | URL | Date |
| --- | --- | --- | --- |
| Only two DID methods: `did:plc` ("a self-authenticating DID method developed specifically for use with atproto") and `did:web`. `did:web` "does not provide a mechanism for migration or recovering from loss of control of the domain name"; path-based DIDs not supported. | VERIFIED (page text via fetch summary with quotes) | https://atproto.com/specs/did | 12-09 |
| DID document carries: handle as `at://` in `alsoKnownAs` (checked both ways), a signing key under `verificationMethod` id `#atproto`, a PDS endpoint `#atproto_pds`. New: a `#atproto_kem` key "used for spaces"; "the secp256k1 ... curve system is not supported for `#atproto_kem`". Keys are Multikey, P-256 or K-256. | VERIFIED | https://atproto.com/specs/did ; https://raw.githubusercontent.com/bluesky-social/proposals/main/0016-permissioned-data/README.md | 12-09 |
| `did:plc`: control rests in 1 to 5 rotation keys, secp256k1 and P-256 only; operations are signed, each references the previous by hash, and are sent "to a central directory server". A higher-priority rotation key can rewrite history inside "a 72hr window". `verificationMethods` may be any `did:key`, at most 10 per DID. Operation size limit "7500 bytes" DAG-CBOR. Signatures ECDSA-SHA256 low-S. "Some trust is required in the PLC server" (denial of service, serving the wrong fork). | VERIFIED (summary with quotes) | https://web.plc.directory/spec/v0.1/did-plc | 12-09 |
| PLC governance: 2025-09-19 Bluesky announced support for "a Swiss association" to operate the directory, "Forming. Initial board members ... still being finalized"; "We do not expect this organization to be the final governance structure". Later: a community post says "The PLC Association is set up" and "It is a Swiss Association" (dated 2026-08-28 and 2026-08-29 in the page). Who operates plc.directory today: the 2025 post says Bluesky; I found no first-party statement that operation has moved. | VERIFIED (association exists, forum post); handover NOT FOUND | https://atproto.com/blog/plc-directory-org ; https://discourse.atmosphere.community/t/plc-directory-structure/1179 | 12-09 |
| PLC read replicas (2026-02-18): a self-hostable copy that audits the primary ("witness"); needs roughly 150 GB disk; still syncs from the primary, so does not remove dependence on plc.directory, only softens an outage. | VERIFIED (summary) | https://atproto.com/blog/plc-replicas | 12-09 |
| Handles: DNS names, resolved by TXT `_atproto.<handle>` ("did=...") or `https://<handle>/.well-known/atproto-did`; "the handle must resolve to the DID", so the DID document must link back; mutable; failing handles show `handle.invalid`. | VERIFIED | https://atproto.com/specs/handle | 12-09 |
| Migration: new PDS account, import repo (CAR) and blobs, then identity update. For `did:plc` the old PDS signs the PLC operation by default. Moves: public repo, public blobs, preferences. Not: "some state may live in external services, such as centralized chat implementations". An uncooperative old host can block the PLC signature, repo export, blob export and preferences; the guide recommends the user add their own rotation key; a `did:web` or self-controlled identity can do an "adversarial migration". | VERIFIED (summary) | https://atproto.com/guides/account-migration | 12-09 |
| OAuth profile: OAuth 2.1 code grant only; PKCE S256 mandatory; PAR mandatory; DPoP mandatory (server nonces rotate at least every 5 minutes); `client_id` is an HTTPS URL to a metadata document; public clients last about two weeks, confidential clients up to 180 days; native apps may use a reverse-domain custom scheme; `ES256` mandatory; scope `atproto` required; `transition:chat.bsky` exists as a legacy scope "planned for deprecation". | VERIFIED (summary) | https://atproto.com/specs/oauth | 12-09 |
| Post-quantum: "introduce ML-DSA alongside ECDSA and then phase out the latter"; ECDSA is used for repo commits, PLC operations, OAuth credentials, service auth tokens and space credentials; ML-KEM would replace ECDH for space secrets; "will require ecosystem-wide coordination and rollout over months", no timeline; waiting on the IETF working group; rotation keys not discussed; "no known attack on atproto today"; "no protocol-layer ciphertext" so not exposed to store-now-decrypt-later. Post dated 2026-12-04. | VERIFIED (summary, paraphrase of a very new post) | https://atproto.com/blog/post-quantum-atproto | 12-09 |
| The spaces KEM key "is not post-quantum secure. A future version may swap in a post-quantum KEM such as ML-KEM." | VERIFIED (raw text) | spaces proposal URL above, line "KEM key" | 12-09 |

Design question: could `name@home` simply BE an atproto identity (handle + DID),
with messaging keys in the DID document or a record? (PROPOSAL, mine.)

What it would give:
- A stable id that survives host change (`did:plc`), a human name checked from both
  sides with no registry (DNS), a migration procedure, and OAuth/client tooling in
  TypeScript and Go. This is close to the sketch's "name@home over an id that never
  changes", except that the sketch has the home sign identity documents; in atproto
  the user's rotation keys, not the host, are the root, if the user adds one.
- An existing user base's handles (see criterion vi).

What it would cost:
- Dependence on one directory (PLC) for every identity operation, or on DNS and a
  permanent domain for `did:web` (loses the id with the domain).
- The identity is public by default: the DID document, the handle, the PDS URL are
  public, and so is the whole public repo of the account unless the app keeps
  nothing in it.
- All keys are classical ECDSA today. Rotation keys cannot be anything but K-256
  or P-256 (spec text above). So a hybrid post-quantum requirement on the identity
  signature cannot be met inside atproto until its own migration lands, and the
  migration has no date.
- A size consequence, my inference from the sizes of the standard algorithms and
  not read today: PLC operations are capped at 7500 bytes and allow at most 10
  `verificationMethods`; ML-DSA public keys are on the order of 2 KB each and
  hybrid KEM keys on the order of 1 KB, so putting post-quantum messaging keys
  in the DID document would eat a large part of the 7500-byte budget. UNVERIFIED
  (sizes from FIPS 203/204, not re-read).
- Anything you add to the DID document other than the defined keys is not
  understood by other atproto software, and a PLC change is a public, permanent
  log entry (the spec stores accepted operations permanently).

Has anyone published messaging keys this way? Yes, but not in the DID document.
Germ binds the DID to an "Anchor Key" by publishing the key "in the AT Protocol
profile text" (the bio), and stores a `com.germnetwork.keypackage` record holding an
MLS KeyPackage plus a signature by the Anchor Key over the DID in the user's PDS.
The page says Germ rejected a custom PDS record for the binding because other
AppViews would not show it. VERIFIED (summary), https://www.germnetwork.com/blog/integrating-germ-atproto
(dated 2025-07-28 in the blog list; may be out of date). The A1/A2 pages found
the same fact for Germ; I did not repeat their other checks.

### Q2. The PDS as a home

| Claim | Status | URL | Date |
| --- | --- | --- | --- |
| Official PDS repo: "container images and documentation designed to assist technical people with hosting a Bluesky PDS". Requirements: public IPv4, public DNS name, ports 80 and 443. Recommendation table: Ubuntu 24.04, 1 GB RAM, 1 CPU core, 20 GB SSD, amd64 or arm64, "Number of users 1-20". A wildcard DNS record "is required when allowing users to create new accounts". Invites required by default (`PDS_INVITE_REQUIRED` true); blob upload limit default 300 MB in the image; PLC URL defaults to `https://plc.directory`; crawlers default `https://bsky.network`. Caddy handles TLS. | VERIFIED (raw README) | https://raw.githubusercontent.com/bluesky-social/pds/main/README.md | 12-09 |
| README federation checklist: federated handles, feeds, relays, app views, "Federated data (PDS hosting)", labeling. Pushed 2026-12-08. | VERIFIED (raw README; GitHub API) | same | 12-09 |
| Going to production: "Relays limit new signups on new PDSes until you've established a track record"; the relay "has default event rate-limits for each PDS host"; no approval process described; advises to "reach out to Relay administrators proactively if you are expecting a large number of new signups"; thousands of users need "additional 'hardening'". | VERIFIED (summary with quotes) | https://atproto.com/guides/going-to-production | 12-09 |
| Relay software: README says the relay reference implementation is for "the entire global network"; has `RELAY_TRUSTED_DOMAINS` (hosts that "get larger quotas by default") and a "new-hosts-per-day" limit. | VERIFIED (raw README) | https://raw.githubusercontent.com/bluesky-social/indigo/main/cmd/relay/README.md | 12-09 |
| Relays are optional: "Relays are not a necessary part of the specification"; operators named: microcosm, Blacksky, Upcloud, Bluesky PBC, firehose.network; "A full network relay isn't particularly expensive to operate" but bandwidth is the main cost. App Views are separate and several can exist per lexicon. | VERIFIED (summary) | https://atproto.com/guides/the-at-stack | 12-09 |
| Count of PDS hosts: "Over 1,300 PDS hosts have spaces support enabled within 24 hours of the release!" (2026-12-01). This counts hosts that turned a flag on, not people served. A count of independent PDS hosts per person: NOT FOUND. | VERIFIED (raw page text) for the sentence | https://atproto.com/blog/the-spaces-public-beta-is-now-live | 12-09 |
| Go: indigo has relay, tap, rainbow, hepa services and Go packages (`atproto/identity`, `atproto/repo`, `atproto/auth/oauth`, `atproto/atcrypto`, `api/chat` with generated `chat.bsky.*` types). It has no PDS. Warning on the page: "All the packages in this repository are under active development. Features and software interfaces have not stabilized and may break or be removed." | VERIFIED (raw README) | https://raw.githubusercontent.com/bluesky-social/indigo/main/README.md | 12-09 |
| Go PDS: `haileyok/cocoon`, "An ATProtocol PDS (Personal Data Server) written in Go with a SQLite block and blob store", MIT, Spaces "labeled alpha", no server-wide rate limiter, 299 commits, no releases. Early stage by its own caveats. | VERIFIED (summary) | https://github.com/haileyok/cocoon | 12-09 |
| Cost in money to run one PDS: NOT FOUND in a project source (the project states machine size only). | NOT FOUND | the PDS README and atproto.com guides | 12-09 |

What a PDS is not: it is a repository store with an OAuth server and a
sync stream. It is not a message hub, has no push, and no per-recipient
mailbox. Those would be new code (see Q10).

### Q3. Private data and the roadmap

| Claim | Status | URL | Date |
| --- | --- | --- | --- |
| Roadmap (2026-03-24): "We are referring to this as 'permissioned data', meaning non-public data with explicit access control." "Permissioned data will probably be a major focus for the Bluesky protocol team through the summer." "We expect there to be significant implementation and experimentation work before details are finalized." Also account management in the reference PDS. No mention of E2EE, DMs or anything for 2027. | VERIFIED (summary with quotes) | https://atproto.com/blog/2026-spring-roadmap | 12-09 |
| Spaces alpha: 2026-08-20. Public beta: 2026-12-01, "The public beta of atproto spaces is now live"; "It is a brand new protocol"; the launch "ends the design and initial development phase"; next steps general only; no E2EE mention; "family and friend-sized group chats" named only as a use case. | VERIFIED (summary) | https://atproto.com/blog/the-spaces-public-beta-is-now-live ; https://atproto.com/blog (index) | 12-09 |
| Spaces proposal 0016 (beta): "intended for production use but has seen limited deployment. Details may still change". Serves "Personal data ... Gated content ... Socially shared ... Groups: private forums, communities, group chats". "Atproto spaces provide access control, not confidentiality. They are not end-to-end encrypted ... Services (both PDSes and authorized applications) can read the data they handle ... E2EE is a separate concern that may be layered on top by an application and is out of scope in this proposal." | VERIFIED (raw text) | https://raw.githubusercontent.com/bluesky-social/proposals/main/0016-permissioned-data/README.md | 12-09 |
| Mechanics: a space is `(authority DID, type NSID, skey)`; each member's records sit in a "space repo" on the member's own PDS; one record belongs to one space; the authority issues bearer-like credentials bound to the syncing app's key (HTTP message signatures, `ecdsa-p256-sha256`); records addressed `at:space/{spaceDid}/{type}/{skey}/{authorDid}/{collection}/{rkey}`; commit authenticity is an HMAC and a set hash, not a signature (so a space repo is not transferable proof); "Spaces have to sync without a Relay"; the operation log is "a transport optimization ... a repo host may compact or drop it"; migration copies space repos but "deleted space tombstones" and "credential revocations" are not carried over. | VERIFIED (raw text) | same | 12-09 |
| Membership: binary read/write list held by the authority's PDS, hidden by default ("visible only to the authority") but "members that have written to the space can still be enumerated through the writer set". | VERIFIED (raw text) | same | 12-09 |
| Atmospheric Groups: "An atmospheric group is a DID with a bunch of permissioned spaces under it"; a "community effort", a proposal; group chat and encryption "not covered". | VERIFIED (summary) | https://atproto.com/blog/atmospheric-groups-intro | 12-09 |
| E2EE proposals (none from Bluesky): ATProtocol-Community `atmessaging-proto`, draft MLS spec for E2EE direct and group messaging, CC0-1.0, 4 commits, 14 stars, no implementations, goals include "Decentralized MLS Delivery and Authentication Service"; from an E2EE working group "formed at the March 2025 AtmosphereConf". `pipobscure/p2p-atproto-dm`: "Draft 3", 2026-09-19, Pear/Holepunch transport, no license stated, no working implementation. Blacksky discussion rsky #70 (OpenMLS over Iroh gossip; discussion about 638 days old per a search summary, RELAYED). Post-quantum plans in any of these: NOT FOUND. | VERIFIED (repo pages) except rsky RELAYED | https://github.com/ATProtocol-Community/atmessaging-proto ; https://github.com/pipobscure/p2p-atproto-dm | 12-09 |
| Roadmap for 2027: NOT FOUND. Searched atproto.com blog index (65 posts, newest 2026-12-04), the spring roadmap, the spaces beta post. | NOT FOUND | | 12-09 |

### Q4. Direct messages today

| Claim | Status | URL | Date |
| --- | --- | --- | --- |
| Lexicons: `chat.bsky.convo.*` (listConvos, sendMessage, sendMessageBatch, addReaction, lockConvo, getLog, ...), `chat.bsky.group.*` (createGroup, addMembers, createJoinLink, approveJoinRequest ...), `chat.bsky.moderation.*` (getMessageContext, getConvo, subscribeModEvents, updateActorAccess ...), `chat.bsky.actor.deleteAccount`, `chat.bsky.actor.exportAccountData`. Group description: "Bluesky currently supports up to 100 total members". Errors include `NewAccountCannotCreateGroup`, `NotFollowedBySender`, `UserForbidsGroups`. | VERIFIED (raw indigo directory listing and raw lexicon JSON) | https://raw.githubusercontent.com/bluesky-social/indigo/main/lexicons/chat/bsky/group/createGroup.json | 12-09 |
| Hosting: requests go through the user's PDS "proxied to the single central chat service" with service DID `did:web:api.bsky.chat`. | RELAYED (a search summary of docs.bsky.app; the docs pages redirected and I could not open them) | search result for docs.bsky.app chat pages | 12-09 |
| Not E2EE: the lexicon has `chat.bsky.moderation.getMessageContext` (moderators read messages around a reported one) and `subscribeModEvents`; the OAuth page lists a `transition:chat.bsky` scope. No encryption field exists in `createGroup` or `sendMessage` as I read them. A first-party statement "DMs are not E2EE": NOT FOUND (A2 also could not find one). | inference from lexicons; statement NOT FOUND | the same lexicons | 12-09 |
| Group chats launched 2026-06-11 in app version 1.124, "up to 50 people" (TechCrunch); the lexicon says 100: the two disagree, probably the app limit differs from the schema text. TechCrunch: Bluesky "only more recently began offering encrypted chats, and only by integrating the third-party messaging service Germ." Doesn't say whether group chats are encrypted. | TechCrunch page VERIFIED as a statement by a news site; Bluesky's own announcement NOT FOUND | https://techcrunch.com/2026/06/11/bluesky-launches-group-chats-as-company-shifts-focus-to-community-features/ | 12-09 |
| Bluesky blog 2026 index (21 posts, Jan 19 to Oct 30): none on DMs, group chats, E2EE or Germ. | VERIFIED | https://bsky.social/about/blog | 12-09 |
| Plan for E2EE or MLS DMs from Bluesky: NOT FOUND. A search summary says Bluesky "said at the May 2024 launch that it hoped to support end-to-end encryption later" (RELAYED, secondary). | NOT FOUND (first party) | | 12-09 |

### Q5. E2EE messengers on atproto identity

Germ DM (https://www.germnetwork.com/blog, post list read 2026-12-09):

| Claim | Status | Source | Date |
| --- | --- | --- | --- |
| Uses from atproto: handle resolved to DID; a key package record in the PDS; the Anchor Key published in the bio. Does not carry messages over atproto. | VERIFIED (summary) | /blog/integrating-germ-atproto | 2025-07-28 post |
| Protocol: MLS (DM 2.1 "on Messaging Layer Security", 2024-10-10), now a distributed pairwise construction ("TwoMLS", "Send Group" per participant, IETF draft `draft-xue-distributed-mls`), over Germ's "Autonomous Communicator Protocol". First round goes through a Germ inbox; later messages by ACP mailboxes over HTTPS. "Germ's servers don't know our users' DID's or their social graph." | VERIFIED (summary) | same | 2025-07 |
| Post-quantum: "Germ is Now Quantum Secure" 2026-07-29. The page describes a hybrid: an "APQ MLS Combiner" adding a PQ MLS group beside the classical one; PQ ratchet; PQ re-keying. "Not yet PQ: Authentication of messages and identities", "planned in concert with atproto". "We will deprecate non-PQC connections this year." The page itself contradicts itself on Android (a bracket says fully quantum secure across iOS and Android as of December 2026; the body says iOS 26 and later). | VERIFIED (summary); contradiction noted | /blog/germ-is-now-quantum-secure | 2026-07-29 |
| Bluesky integration: 2026-02-12 "Germ DM for AT Protocol is Live!": Bluesky profile buttons start E2EE DMs; Germ "Bluesky's first connected E2EE messenger". Android launch 2026-11-18, "encrypted DMs across Bluesky, Blacksky, and Mu.Social". | VERIFIED (blog list) | https://www.germnetwork.com/blog | 12-09 |
| Group chats in Germ: not mentioned in any post I could see. | NOT FOUND | blog list | 12-09 |
| Open source: the GitHub org `germ-network` has MIT repos: `autonomous-comm-protocol` (pushed 2026-12-01), `DistributedMLS` (MIT), `TwoMLSPQ`, `mls-rs-uniffi`, `lexicon`, Swift atproto clients (`AtprotoOAuth`, `AtprotoClient`, `ATResolve` BSD-3). The Germ app itself does not appear in the repo list I read before the rate limit. "Open source appears only in the Cypherpunk Fellowship post" (summary). Funding: "pre-seed funding from K5 Global, Mozilla Ventures" (2024-10-28). | VERIFIED (GitHub API repo list read before limit); app licence NOT FOUND | https://github.com/germ-network | 12-09 |

Reusable by us? The protocol repos are MIT and Swift/Rust based; our stack is
TypeScript and Go with no cgo, so the pieces we could use are the specifications
(the AC protocol, `draft-xue-distributed-mls`), not the code. The scheme gives 1:1 conversations; I found no
Germ group story. So Germ is evidence that a DID can anchor an MLS identity, not
a reusable room system.

Others:
- Roomy (Muni Town): "an ATProto-based chat app"; the search summary says direct
  messages are encrypted but the data sits in a place "anybody in the world can
  download", the PDS "doesn't let Roomy store private data", groups planned with
  Keyhive; Roomy spaces are not atproto repos. RELAYED (search summary; I did
  not open the Roomy repo page, undated).
- Colibri Social: "chat, voice and video" Discord alternative on atproto; alpha
  March 2026; messages "stored on your PDS" in public (search summary, HN
  comments say everything is effectively public). RELAYED.
- `atmessaging-proto` and `p2p-atproto-dm`: drafts, see Q3.
- MLS-over-atproto deployed beyond Germ: NOT FOUND.

### Q6. Embeds as records

| Claim | Status | URL | Date |
| --- | --- | --- | --- |
| A record lives at `at://<did-or-handle>/<collection>/<rkey>`; the URI "has no version or CID", "AT URIs are not content-addressed"; "best practice is to use a CID hash in addition to the AT URI". | VERIFIED (summary with quotes) | https://atproto.com/specs/at-uri-scheme | 12-09 |
| `com.atproto.repo.strongRef` = `{uri, cid}`, "A URI with a content-hash fingerprint". `getRecord` takes an optional `cid`: "The CID of the version of the record. If not specified, then return the most recent version." | VERIFIED (raw lexicon JSON) | raw atproto lexicons `com/atproto/repo/strongRef.json`, `getRecord.json` | 12-09 |
| History: the repo spec says only "Record deletion is supported without leaving a trace or 'tombstone' of previous contents" and, under possible future changes, "An optional in-repo mechanism for storing multiple versions of the same record (by path) may be implemented." The commit `rev` is "a logical clock". The 2023-08-24 post is titled "Updates to Repository Sync Semantics: Replaces repo history with a logical clock". No text I read promises that a host serves an old record CID after an update. So: a pinned `strongRef` is a checksum that detects change; whether the old bytes can be fetched is not promised. (Inference from the above, marked.) | VERIFIED (quotes); the "not promised" is inference | https://atproto.com/specs/repository ; https://atproto.com/blog (index) | 12-09 |
| Size: repository "intended to store up to single-digit millions records"; no record size limit stated; blob limit is the server's ("Servers may have their own generic limits"); the official PDS image defaults to 300 MB per blob (README) while the code's built-in default I read is 5 MiB, so an operator sets it. | VERIFIED | https://atproto.com/specs/blob ; PDS README ; raw `packages/pds/src/config/config.ts` | 12-09 |
| Records are public: the account's repo is broadcast and crawled. Blobs become public "once a record referencing it is successfully created". | VERIFIED | https://atproto.com/specs/blob | 12-09 |
| A web link for an `at://` URI: the spec "does not describe how a browser or other non-atproto client resolves `at://` links" and mentions no web gateway. A non-atproto client therefore sees an unlinkable string, unless the embed also carries an https link (our sketch already does). | VERIFIED (spec silent) | at-uri page | 12-09 |

Design reading (PROPOSAL): an artifact version could be one record per version
(own rkey), with the manifest a record that lists `strongRef`s. That gives public
versioning, with history we keep ourselves. It cannot hold "private by default, key
in the link": a record is public. The permissioned variant is a record in a space:
only members and apps with a credential read it, but the host and every authorised
app can read it (it is "access control, not confidentiality"), so a link carrying
a secret key does not fit. An encrypted blob stored as a public blob with the key
in the link does fit the sketch's model, but then atproto contributes only
storage and a public address of the ciphertext, which the sketch's home can do
itself. Strongest objection: this makes artifact existence, author and timing
public.

### Q7. Moderation and labelling

| Claim | Status | URL | Date |
| --- | --- | --- | --- |
| Labels: "Self-authenticating string annotations on accounts or content"; any labeler service with its own DID; signed with the labeler's `#atproto_label` key; clients choose labelers with the `atproto-accept-labelers` header; `!takedown` and `!suspend` protocol-level values. | VERIFIED (summary) | https://atproto.com/specs/label | 12-09 |
| Ozone: labeling service and web interface for triage, takedowns, labels, moderator emails; self-hostable with Docker; dual MIT and Apache-2.0, and a Bluesky "software patent non-aggression pledge" (page text, summary). Ozone got a report-based workflow with queues (2026-05-11 post title). | VERIFIED (summary) | https://github.com/bluesky-social/ozone ; https://atproto.com/blog (index) | 12-09 |
| Spaces: public labelers "don't work inside spaces", labels are records bound to the space; group moderation roles "apply labels", "read reports", "resolve reports"; "the group host provides the moderation interface ... a mini-Ozone". | VERIFIED (summary) | https://atproto.com/blog/moderation-in-spaces | 2026-11-20 |
| Private messaging: nothing in the specs gives a labeler or Ozone access to messages. For Bluesky's DMs moderators have `chat.bsky.moderation.getMessageContext` (the central service reads them). For E2EE messages no labeler can see content; a report would need the reporter to supply it (our sketch's "frank" is the design for that). | lexicon evidence VERIFIED; the reasoning is inference | indigo lexicons | 12-09 |
| `hepa`: auto-moderation bot for Ozone (indigo README). | VERIFIED | indigo README | 12-09 |

What a small operator gets free: Ozone and `hepa` for public data, and the PDS
account admin tools. For a human-only messaging product it gets none of the
messaging safety work (consent before contact, report with proof, block, mute), which
is exactly what the sketch's R7 lists.

### Q8. SDKs

| SDK | Version, date, licence | Status | URL |
| --- | --- | --- | --- |
| `@atproto/api` (TypeScript) | 0.33.3, 2026-12-08, MIT | VERIFIED (npm registry JSON) | https://registry.npmjs.org/@atproto/api |
| `@atproto/oauth-client` | 0.10.2, 2026-12-07, MIT | VERIFIED | npm registry |
| `@atproto/oauth-client-browser` | 0.5.22, 2026-12-07, MIT; `-node` 0.5.25 | VERIFIED | npm registry |
| `@atproto/lex` | 0.8.2, 2026-12-07, MIT; a rebuilt TS SDK on it is "in preview" (2026-08-13); "progress toward lex SDK 1.0" (2026-05-21 title) | VERIFIED | npm; https://atproto.com/blog/introducing-bluesky-protocol-services |
| Go: indigo | no GitHub release found (tags are `tap-v0.1.x`); repo pushed 2026-12-08; OAuth client `atproto/auth/oauth`; licence MIT or Apache-2.0 at the user's choice; warning that packages "may break" | VERIFIED (README, raw LICENSE-DUAL); release dates NOT FOUND (API rate limit) | indigo README |
| Swift | no official SDK found. Community: Germ's MIT repos (`AtprotoOAuth`, pushed 2026-12-01; `AtprotoClient`; `ATResolve` BSD-3), a fork of `ATProtoKit` (MIT, pushed 2025-04-21) | VERIFIED for Germ repos (GitHub listing); ATProtoKit upstream NOT checked (its GitHub URL I guessed returned 404) | https://github.com/germ-network |
| Kotlin | no official SDK found; `kikin81/atproto-kotlin` (Kotlin Multiplatform, OAuth with DPoP, MIT, 5.0.0 mentioned) and `uakihir0/kbsky` | RELAYED (search summary only); versions and dates NOT checked | search results |
| Chat: only via `chat.bsky.*` generated types in indigo and `@atproto/api`; the lexicons are Bluesky-specific. | VERIFIED (indigo listing) | |

For Mike (Capacitor): `@atproto/oauth-client-browser` would run in a web view;
whether its DPoP and redirect-scheme flow works inside a Capacitor shell on iOS
and Android is UNVERIFIED (I did not read Capacitor-specific material).

### Q9. Licence and governance

| Claim | Status | URL | Date |
| --- | --- | --- | --- |
| Reference code: `atproto` "Dual MIT/Apache-2.0", copyright Bluesky Social PBC and contributors; `pds` "dual-licensed under MIT and Apache 2.0 ... The motivation ... is the additional software patent assurance provided by Apache 2.0"; `indigo` same; Ozone same. | VERIFIED (raw LICENSE and README text) | raw GitHub files | 12-09 |
| Trademark: Bluesky owns "ATPROTOCOL" (post 2026-07-15), "primarily a defensive measure", no plan to charge; ownership to move "to an appropriate, independent protocol governance organization in the future". | VERIFIED (summary) | https://atproto.com/blog/at-protocol-trademark | 12-09 |
| IETF: 2025-09-23, two drafts posted (`draft-holmgren-at-repository`, `draft-newbold-at-architecture`), BOF at IETF 124; the datatracker now lists working group "Authenticated Transfer (atp)" in the ART area, chairs Mallory Knodel and Shuping Peng, charter `charter-ietf-atp-01`, scope: repository data structure, record encoding, sync protocol, the `at:` URI, resolution-system interface requirements. The 2026-04-02 post "Kicking off the ATP Working Group at the IETF". Milestones listed without dates. Excluded for now by the 2025 post: Lexicon, OAuth profile, auth scopes, PLC, handle system. Private state: "will not affect how new AT features, such as private state, are designed". | VERIFIED (summary of datatracker and posts) | https://datatracker.ietf.org/group/atp/about/ ; https://atproto.com/blog/taking-at-to-the-ietf | 12-09 |
| Patents: Ozone page names a Bluesky "software patent non-aggression pledge"; Apache-2.0 patent grant on code. A standalone pledge for the protocol itself: NOT FOUND (IETF post has no IPR statement). | partly VERIFIED | | 12-09 |
| Concentration: the PLC directory has been operated by Bluesky (2025-09 post); the main relay `bsky.network` (moved to `relay1.us-west.bsky.network` on 2026-01-27); the main AppView; the chat service; the trademark. Others exist: relays by microcosm, Blacksky, Upcloud and firehose.network; Hubble mirror grant (2026-03-20); Eurosky, Blacksky, Northsky PDS operators. A CEO change: Toni Schneider named CEO 2026-07-10 (blog list). Series B "$100M" 2026-03-19 (title). | VERIFIED (titles and posts) | https://bsky.social/about/blog ; https://atproto.com/blog/relay-rollout | 12-09 |

## 3. NOT FOUND and UNVERIFIED

- Any first-party plan or date for native E2EE DMs, MLS, or post-quantum
  identity keys beyond the 2026-12-04 direction post. (Looked: atproto.com blog
  index and posts, bsky.social/about/blog 2026 titles, roadmap posts.)
- Any 2027 roadmap. Any statement of which date ML-DSA lands.
- Whether `did:plc` rotation keys will gain a post-quantum type: the post does not say.
- Whether plc.directory is operated by the PLC association yet (association
  exists; handover not shown).
- Whether a host serves an old record CID after an update (not promised in the
  specs I read); the maximum size of one record.
- A number of independent PDS hosts serving real accounts. The 1,300 figure is
  hosts that enabled spaces.
- Cost in money of a PDS (only machine size is stated). Cost of a PLC replica: 150 GB disk (stated).
- Push notification, in any atproto spec or SDK: NOT FOUND (I did not search for one other than reading the spec index).
- The Germ app licence; Germ group chats; Germ's current transport (the integration post is 2025-07).
- Release dates for indigo, Swift and Kotlin SDKs (GitHub rate limit exhausted
  around the middle of the work). `ATProtoKit` upstream not opened.
- Bluesky's own chat-launch announcement and any first-party "DMs are not E2EE" statement.
- Spaces spec on atproto.com (`/specs/space` says it "has not yet been updated with the full specification"; the proposal is the reference).
- That `@atproto/oauth-client-browser` works in a Capacitor web view.
- Not read: the Open Social Groups vision post, the `devex goals` series, the Jetstream-for-spaces and space-sync posts, the full `indigo` CHANGELOG, `rsky`, `millipds`, Eurosky and Northsky pages, the `at://` handling in the Bluesky app, Lexicon spec, `sync` spec, key-transparency use anywhere in atproto.

## 4. Section 10: the mixed design examined

Mixed design (PROPOSAL): atproto for identity and artifacts; MLS (own hub) or
Matrix for rooms.

What each side contributes:
- atproto: DID plus handle, migration, OAuth, TypeScript and Go libraries, a
  public store for artifact manifests and ciphertext blobs with `at://` addresses,
  an existing user base.
- Messaging layer: encrypted rooms, ordering, delivery, push, the safety
  minimum. None of that exists in atproto.

The seam. A credential in MLS binds an identity to a signature key (RFC 9420, as quoted
in the A-pages). The binding to a DID has one deployed precedent, Germ: the DID
is bound to an Anchor Key by publishing the key in the profile bio, plus a key
package record, plus a signature over the DID; sessions use per-session agent keys.
Matrix binding to a DID: I found no deployed system and did not look in the Matrix
sources (another researcher covers Matrix). What a binding needs: (1) the MLS
credential carries the DID and a signature by a key the DID document or the
user's PDS publishes, or (2) as in Germ, the other direction, a key published in a
record that the DID controls. Either way the binding is classical ECDSA today, so
the identity proof would be classical even if the MLS ciphersuite is hybrid
post-quantum; Germ says exactly this about its own authentication ("planned in concert
with atproto").

What breaks:
- Two account systems to host (the PDS and the messaging hub) unless the hub
  is built to accept atproto OAuth/DPoP logins: then the hub is a relying party,
  not an identity provider.
- A public identity graph: handle, DID document, PDS endpoint, and any key
  package record are public; metadata about who is a Mike user would be public.
- Post-quantum gap in identity (above).
- Dependence on plc.directory for every identity change.
- Federation is two things: PDS federation (data) plus hub federation (messages).
  The first does not give the second: a PDS does not route messages.
- Chat history, DMs and spaces do not move with an account migration (guide).

Smallest version (PROPOSAL): keep `name@home` as the sketch has it, but let a
person optionally publish a signed claim "my DID is X" and let the home accept an
atproto handle as a verified alias checked both ways (DNS plus a signed record),
as Germ does. Nothing else from atproto is in the critical path; embeds stay
at the home. The strongest objection: this adds atproto's public-identity surface
for little, since the sketch's identity documents already do the two-way check.

## 5. The eight criteria for atproto

(i) E2EE and PQ. None in the protocol: public data is plaintext by design,
spaces are explicitly "not end-to-end encrypted" and E2EE is left to apps.
Post-quantum is a direction (ML-DSA beside ECDSA, ML-KEM for space secrets) with
no dates, waiting on an IETF working group that has not taken PLC or OAuth into scope.
We could add a hybrid layer ourselves, as Germ did (a hybrid combiner above MLS),
but the identity and authentication remain ECDSA.

(ii) Federation maturity and abuse. The strongest part: public federation of
data is deployed at large scale (relays, many PDS operators, 1,300 hosts on
spaces day one), the reference PDS is easy to run, and the abuse model is written
(relay limits on new PDSes, labelers, takedown). It is federation of public data,
not of messages. Costs: new PDSes are limited until a track record; moderation
needs an operator; blocks are public.

(iii) Free toward an App Store messaging app. TypeScript OAuth and API clients
(fresh, MIT), Go identity/OAuth packages, an official PDS with account
management, `chat.bsky.actor.deleteAccount` and account export lexicons in the
Bluesky chat service (not reusable as ours), Ozone for reports on public
content. Not found: push, per-recipient mailbox, delivery, E2EE, a report flow
for private content, official Swift or Kotlin SDKs.

(iv) Our three additions. Embeds as links: an `at://` record would work as a
public manifest with a plain https companion link, but private-by-default and
key-in-link do not fit; the sketch's home-held blob does. A person's private
agent acting for them: atproto OAuth gives scoped tokens for apps ("scopes"
under the permissions spec; transitional scopes noted), but I did not read the
permissions spec, so how an agent principal with an expiring, revocable
delegation maps is UNVERIFIED. Shared computers: an organisation can be a DID
(a space authority "may be ... a shared identity", groups are "a DID with
permissioned spaces"), the nearest match to a team resource; leases are not
atproto.

(v) Running cost and ops. One small PDS is 1 vCPU, 1 GB, 20 GB, one VPS, Caddy,
wildcard DNS and SMTP, for 1 to 20 users (project's own table). Two servers or one VM is
within that. A relay is optional; a PLC replica costs 150 GB. The messaging hub
and push remain a separate service we would run in any case.

(vi) Day-one interop. Asset: handles and DIDs of the existing network, a Bluesky
login, Germ users reachable by handle. Abuse surface: openness to public
spam and impersonation (handle claims), and the app would show Bluesky users'
public identity data. Bluesky's own chat is not interoperable: it is a central
service, and Germ messages do not go through atproto. So interop for messaging on
day one is only through a specific partner (Germ), not through the protocol.

(vii) Licence and governance. Code is MIT/Apache-2.0 with a patent grant, so
licence risk is low. Governance risk: one company runs the relay, AppView, chat and
(until a handover is shown) PLC; trademark held by it; the IETF group covers
repo and sync only; spaces were designed at Bluesky and are a "brand new
protocol" with details that "may still change".

(viii) Work removed from and added to the sketch's order (README section 9). No schedule.
Could remove or shrink: R5 (identity documents and the home key) if we adopt DID and
handles; the identity half of R8 (a second home needs a federation of identities,
which `did:plc` and PDS migration supply). Does not remove: R3 (post-quantum MLS
spike), R6 (the hub, push, encryption), R7 (safety), R9 (embeds, private) and R12
(shared computers). Adds: running and tracking a PDS and PLC dependence; mapping
atproto OAuth scopes to our delegation; a Swift and Kotlin atproto client (none official);
an identity-binding scheme between DID and MLS credentials; a plan for the post-quantum
migration we do not control; a position on spaces churn while the beta settles; legal
review of making identity public.

## 6. The strongest case for atproto (whole or mixed)

If the owner wants "anyone can host and the servers can interoperate" with the
least invented identity machinery, atproto is the only candidate with working,
open, federated identity at scale: `did:plc` plus DNS handles checked both ways,
account migration that works even against a hostile host if the user holds a
rotation key, an OAuth profile with DPoP, MIT and Apache code including a Go
identity and OAuth client and a 1 GB PDS that over 1,300 hosts run. It is
moving toward non-public data: spaces entered public beta on 2026-12-01 with the
authority, credential and migration machinery written, a KEM key slot in the DID
document, and an explicit statement that E2EE "may be layered on top by an
application". The post-quantum direction was published on 2026-12-04 and
the protocol team says it will coordinate with an IETF working group, so identity
keys would be upgraded by the ecosystem rather than by us. Germ is existence proof
that an MLS messenger can use a DID as its user name and a PDS record as its key
directory, reaching Bluesky and other atproto users by handle without a new
account, with a post-quantum hybrid, on iOS and Android. A mixed design would let
the sketch drop its own identity-document service and inherit tooling, and would
give the product an existing graph of people to message on day one. The code
licensing is plain, and the trademark holder says it will hand the mark to an
independent body.

## 7. The strongest case against

Everything in atproto that is deployed and mature is public. The spaces layer
that is not public is eight days into its beta, says in its own text that it is
"access control, not confidentiality", and lets the PDS operator and any
authorised app read the data. There is no E2EE, no MLS, no message routing, no
push and no mailbox in the protocol; Bluesky's own DMs and group chats are one
central service that its moderators can read into, and its official encrypted
option is a third-party app whose messages travel on that company's own mailboxes,
not on atproto. The identity layer would be the only part we use, and it is the part
with the least fit to the requirement: all keys, including every did:plc rotation
key, are classical ECDSA, the post-quantum plan has no date and has not named
rotation keys or PLC operations' size budget (7500 bytes), and the requirement
for a hybrid post-quantum design therefore cannot be met on the identity side by
anything we do. The identity is public (handle, DID document, PDS URL, and
any key record), `did:plc` depends on one directory whose handover to an
independent body I could not confirm, and the people best placed to move the
protocol are one company that holds the relay, AppView, chat service and trademark. The
IETF working group excludes PLC, OAuth, Lexicon and private data. Hosting a PDS
for a private messenger gives us a repository store that does not carry
messages, so the hub, push, safety minimum and encrypted embeds are still ours
to build, plus a second system to run, a public identity graph to explain to App
Store reviewers and users, no official Swift or Kotlin SDK, and a Go PDS (`cocoon`)
that calls its own spaces support alpha. The mixed design therefore adds an
account system and a dependency to the sketch while removing only the identity
documents work.

## 8. Questions for the owner (options, conservative default)

1. Must a person's identity be private (not discoverable from public data)?
   Options: (a) private by default as in the sketch; (b) public handle and DID
   allowed. Default: (a), with an optional "link my atproto handle" claim later.
2. If atproto identity is adopted, may the post-quantum requirement apply only to
   messages (hybrid MLS) while identity signatures stay classical until atproto
   migrates? Options: yes, with a stated end date; no. Default: no, keep the sketch's
   own identity documents, which we can make post-quantum on our schedule.
3. Do you want day-one reach to Bluesky and Germ users enough to carry an extra
   account system? Default: no for the first version; reconsider when spaces leave beta.

## 9. Sources read (all 2026-12-09 unless noted)

Fetched (web): atproto.com/specs, /specs/did, /specs/handle, /specs/label, /specs/oauth, /specs/repository,
/specs/blob, /specs/space, /specs/at-uri-scheme, /guides/spaces, /guides/account-migration,
/guides/going-to-production, /guides/the-at-stack, /blog (index), /blog/post-quantum-atproto,
/blog/the-spaces-public-beta-is-now-live, /blog/2026-spring-roadmap, /blog/plc-directory-org,
/blog/plc-replicas, /blog/taking-at-to-the-ietf, /blog/at-protocol-trademark, /blog/relay-rollout,
/blog/moderation-in-spaces, /blog/atmospheric-groups-intro, /blog/introducing-bluesky-protocol-services;
web.plc.directory/spec/v0.1/did-plc; datatracker.ietf.org/group/atp/about/; discourse.atmosphere.community/t/plc-directory-structure/1179;
bsky.social/about/blog and /01-26-2026-whats-next-at-bluesky; techcrunch.com 2026-06-11 article;
germnetwork.com/blog (list), /blog/integrating-germ-atproto, /blog/germ-is-now-quantum-secure, /blog/android-is-live;
github.com/ATProtocol-Community/atmessaging-proto, pipobscure/p2p-atproto-dm, haileyok/cocoon, bluesky-social/ozone;
registry.npmjs.org/@atproto/{api,oauth-client,oauth-client-browser,oauth-client-node,lex}.
Fetched (raw files): bluesky-social/proposals 0016-permissioned-data README (99 KB, read the first
14 KB in full and grep through the rest); bluesky-social/pds README and licence text; indigo README, LICENSE-DUAL,
cmd/relay/README, lexicons chat/bsky group, convo, moderation; atproto LICENSE.txt, lexicons repo strongRef/getRecord/createRecord,
packages/pds config.ts; germ-network org repo list (GitHub API); GitHub API listings for atproto and indigo.
Searches (summaries, RELAYED): Bluesky DM E2EE plan; chat.bsky group lexicon and proxy; PLC organisation; Roomy; Colibri;
Kotlin SDKs; E2EE over atproto spaces. A2 and E pages from the lane were read only through grep for atproto.
Design context: docs/design/room-protocol-sketch-2026-12-09.md (first 9 KB), README sections 6 and 9, appendix-e line 120.
