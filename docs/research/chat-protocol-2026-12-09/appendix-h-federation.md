# H: Federation for the room protocol (researcher H, read 2026-12-09)

One researcher's page for [the chat-protocol report](README.md), read-only, 2026-12-09. Kept as written apart from local paths; the lead's synthesis, and where it differs from this page, is in the report. Proposals here are the researcher's. It was written against the sketch's first version, before the owner's words on human-only rooms and embeds.

Read-only research for the chat-protocol program. Nothing is built. The owner's requirement
(2026-12-09): "it should be built to be federated... so anyone can host a server and the servers
can interoperate." Builds on the room sketch (`docs/design/room-protocol-sketch-2026-12-09.md`)
and appendix A1 and E of the report; A1's survey of Matrix, Signal and the rest is not repeated.
Status words: VERIFIED = primary page or document opened today; RELAYED = a secondary says so;
NOT FOUND = looked, not there. Proposals are marked PROPOSAL.

## 1. Answer in ten lines

1. MIMI is the only standards effort aimed exactly at our shape: MLS rooms, one hub provider per
   room, follower providers, HTTPS between providers. It is still a set of individual working-group
   drafts: protocol is at revision 07 (2026-11-02), the architecture at 03, room policy at 04,
   content at 10. No draft is in working-group last call or with the IESG; the charter milestone to
   forward four documents to the IESG was dated 2025-03-31 and is missed by 20 months.
2. MIMI's own text lists what it does not yet have: knock and invite flows, a concrete identifier
   syntax, provider authentication, a threat model ("TODO: Add MIMI threat model"), an abuse-reason
   taxonomy, and a migration mechanism (a 6-page draft with TODOs). Anti-spam work is out of scope in
   the charter. I found one open-source provider (mimid, an author's own draft says so) and one Rust
   library; no interop report. Wire and Phoenix R&D are not shown to have implemented it (NOT FOUND).
3. Verdict on MIMI: a sound MAP, not a finished base. Copy its shape (hub per room, well-known
   directory, consent before key packages are released, franking, a report-to-hub call). Do not claim
   conformance and do not wait for it. Write our own small profile that tracks draft-07 and keep the
   endpoint names close so we can converge.
4. MLS needs one ordering point per group. RFC 9750 says "the group must agree on a single MLS Commit
   message that ends each epoch". The expired federation draft says the delivery services must agree
   which one orders, and suggests electing one. Decentralised MLS (dMLS) is an individual draft that
   expired 2026-04-23 and itself says it is "still not as safe" as vanilla MLS.
5. Recommendation: option (a), one owning home per room (the hub), with a signed, member-approved
   move of the room to another home as the only escape. A down or hostile hub can stop, delay, drop
   and see metadata; it cannot read content or forge a member's commit.
6. Matrix shows what open federation costs: state-resolution CVEs in 2025 (room version 12), a
   2025 wave of illegal images sent to public rooms while attackers also overloaded servers with
   federation traffic, a regretted public room directory, and then a pile of tools (server ACLs,
   policy lists, policy servers, invite blocking, account suspension, authenticated media).
7. Every federation that stayed open ended with the same minimum: authenticated server identity,
   per-recipient consent or blocking, a way to block a whole server, and reports that reach whoever
   can act on the sender. Email added reputation limits; XMPP's weak dialback authentication is a
   cautionary tale.
8. A new fact that changes server authentication: public CAs are dropping the TLS client-auth usage,
   so "mutual TLS with a public certificate", which MIMI draft-07 requires, no longer works. Let's
   Encrypt's last profile that offered it was retired on 2026-07-08. Use signed HTTP requests (RFC
   9421) with a key the home publishes, as Matrix and Mastodon do.
9. The smallest federated first version is two homes we run, interoperating, with consent, hub
   ownership, franked reports and a home-to-home block. Third parties come in after, by a written
   peer record (allowlist) or open from day one: both laid out in section 6. Our repo rule "no
   allowlist that gates a feature" collides with an allowlist; the owner decides.
10. Unknown: whether MIMI converges on anything we could adopt wholesale in the next year; how a
    hostile open federation behaves against a small operator; how users discover each other (the
    MIMI user-discovery draft is only a requirements document and was adopted but is expired).

## 2. Findings

### Q1. MIMI

**1.1 Working group and drafts.** Source for the list: https://datatracker.ietf.org/wg/mimi/documents/
(read 2026-12-09); revision dates also checked against the datatracker API event list.

| Draft | Rev | Date | State today | Status |
| --- | --- | --- | --- | --- |
| draft-ietf-mimi-arch | 03 | 2026-07-06 | WG Document; I-D Exists; Expires 7 Jan 2027 | VERIFIED |
| draft-ietf-mimi-protocol | 07 | 2026-11-02 | WG Document; I-D Exists; no shepherd, no AD; Standards Track in the header, intended status field empty | VERIFIED |
| draft-ietf-mimi-content | 10 | 2026-11-02 | WG Document; I-D Exists | VERIFIED |
| draft-ietf-mimi-room-policy | 04 | 2026-07-06 | WG Document; I-D Exists | VERIFIED |
| draft-interop-mimi-discovery-requirements | 03 | 2025-06-20 | EXPIRED; "Adopted by a WG" (a repo `draft-ietf-mimi-user-discovery-reqs` was pushed 2026-12-08, per the GitHub API; not a datatracker revision) | VERIFIED (listing); repo RELAYED |
| draft-atwood-mimi-provider-auth | 00 | 2026-11-15 | individual, not adopted | VERIFIED |
| draft-barnes-mimi-identity-arch | 04 | 2026-11-01 | individual, Informational | VERIFIED |
| draft-kohbrok-mimi-portability | 06 | 2026-06-29 | individual; every revision since 01 is "Version bump to prevent expiration" | VERIFIED |
| draft-mahy-mimi-hub-retracted-messages | 00 | 2026-07-02 | individual | VERIFIED |
| others (mahy-identity 05, message-status 02, msgid-aad 03, credential-preauth 00, av-metadata 02, robert-attachments 06) | | 2026-06 to 11 | individual | VERIFIED (listing) |

No metadata-privacy draft by that name exists; "minimal metadata rooms" is section 6 of the protocol
draft itself.

Charter and milestones | VERIFIED | https://datatracker.ietf.org/wg/mimi/about/ | 2026-12-09. Charter text:
"minimal set of mechanisms required to make modern Internet messaging services interoperable"; "Anti-spam
work, MLS extensions, new identity formats, and SIP/WebRTC extensions are out of scope." Milestone "2025-03-31
Forward to IESG: messaging content format..., identifier naming conventions, MIMI protocol, and room policy";
"2025-11-30 Forward the user discovery mechanism specification to IESG". The page marks only the content-format
adoption done. The protocol draft's datatracker event list (API, 2026-12-09) shows only revisions 00 to 07, no
state change toward last call or the IESG | VERIFIED.

Early review: HTTP directorate review of an early revision, "On the right track" (Mark Nottingham) | VERIFIED
| https://datatracker.ietf.org/doc/draft-ietf-mimi-protocol/ | 2026-12-09.

**1.2 Implementations.** NOT FOUND in the working-group drafts (no draft carries an implementation-status section
except the provider-auth draft). The provider-auth draft says: "mimid (Review Commit, LLC): an open-source MIMI
provider" that implements HTTP message signing with keys from trust lists; the DNS-key, PKIX and DANE mechanisms
"are being implemented" | VERIFIED (it is the author's own claim) | https://www.ietf.org/archive/id/draft-atwood-mimi-provider-auth-00.txt.
A GitHub search returned `runneglobal/interop` ("MIMI/MLS interoperability - Rust library + reference hub implementing
the IETF MIMI drafts", Apache-2.0, last push 2026-07-09) | RELAYED (repo description only; not opened). Wire and
Phoenix R&D: Phoenix R&D (K. Kohbrok, R. Robert) and the Matrix.org Foundation (M. Hodgson, T. Ralston) are
co-authors of the protocol draft | VERIFIED; that either has shipped an implementation: NOT FOUND (a web search found
no interop demo or report; one wiki-style page says pilot interop is expected "once drafts stabilise", RELAYED and weak).
The Matrix Foundation presented "Linearized Matrix for MIMI" at IETF 116/117 (slide titles in search results; slide text
not readable) | RELAYED.

**1.3 The design, from draft-ietf-mimi-protocol-07 and arch-03** (read 2026-12-09, https://www.ietf.org/archive/id/draft-ietf-mimi-protocol-07.txt).

| Question | What the draft says | Status |
| --- | --- | --- |
| Hub and followers | "Each MIMI protocol room is hosted at a single provider (the 'hub' provider), but allows users from different providers to become participants in the room. The hub provider is responsible for ordering and distributing messages, enforcing policy, and authorizing messages." Followers "facilitate interactions between their clients and the hub server" and do "last mile" delivery. | VERIFIED |
| Commit ordering | A client's commit goes to its own provider, which POSTs `/update/{roomId}` to the hub; the hub checks policy and validity, answers 200, then POSTs `/notify` to every follower and fans out. The draft does not say how two commits for one epoch are resolved beyond "The hub ... controls how the room's state evolves". Leaving is a three-step: proposals cached by the hub, forced into "the next time a client attempts to commit". | VERIFIED (flow); tie-break rule NOT FOUND in text read |
| Key packages across providers | `POST /keyMaterial/{targetUser}` to the target's provider; "KeyPackages ... MUST be sent via the hub provider of whatever room they will be used in" so the hub can route the Welcome. The hub records which provider each KeyPackageRef came from. The request carries a signature by the requester and, when the target has only granted consent for one room, the room id. | VERIFIED |
| Provider authentication | "The TLS connection ... MUST be mutually authenticated. The certificates ... MUST authenticate the source and target provider domains." Source named in a `From: mimi@a.example` header, which the draft itself flags as a poor fit. Draft-07's own "Known Gaps" list includes authentication of users to providers. | VERIFIED |
| Users across providers | MIMI URIs: `mimi://a.example/u/alice`; first path segment gives the type (`u` user, `d` client, `r` room, `g` group). Section 1.1: "we define a notional syntax for identifiers, but a more concrete one should be defined." A user "handle" is a separate external name. | VERIFIED |
| What the hub sees | The room state: base policy, participant list, room metadata. "The room state is visible to the hub and with it the room's participant list, giving the hub access to a significant amount of user metadata." Optional minimal-metadata rooms replace identifiers with pseudonyms, the real identity encrypted to members. The hub "is trusted to correctly enforce the room's policy". | VERIFIED |
| What a follower sees | Ciphertext of its own users' traffic, and handshake `PublicMessage`s ("the servers facilitating the exchange cannot read messages ... or falsify room state changes, even though they can read the room state change messages"). Franked messages hide the sender's identity from followers: "Outsiders (including follower providers) never learn the content of the message, nor the sender." | VERIFIED (quotes); "follower sees every handshake" is my inference from the quote |
| Moving a room | Architecture: "A room is hosted by a single hub server at a given time." A 6-page individual draft describes migrating an MLS group to another delivery service; it states the group id cannot change, and has TODOs ("Describe what keys are used for the signatures"). Its stated motive: "the operator of a Delivery Service no longer wants to operate it, or ... the users ... want to switch". | VERIFIED (text); mechanism unfinished |
| Consent | Section 5.7 and 8: providers send `requestConsent` and `updateConsent` directly to each other ("the two providers must have a direct peering relationship"), operations request, cancel, grant, revoke, scoped to a user pair and optionally one room. KeyPackages are released only with consent. "the requester should not know if the target user received or viewed the request"; a provider that does not want to reveal an unknown user answers 202 anyway. Both a connection model and per-room consent are supported. | VERIFIED |
| Abuse reporting and franking | Section 5.4.1: the hub puts a "frank" on a message without reading it; "A receiver that decrypts the message can use a valid frank to prove it was received by the Hub and that the content was sent by a specific sender." Derived from Meta's secret-conversations design, with the franking tag bound inside the encrypted message and a hub signature so followers cannot alter it. Section 5.9: `POST /reportAbuse/{roomId}` to "the hub provider" only; carries reporter (optional), alleged abuser, reason, note, up to a few messages with their franks; no response body; the reason code type is empty ("TODO: Find a standard taxonomy"). Section 9.1 "Franking" security text: "TBD". Room policy has a `canReportAbuse` permission. A separate individual draft adds hub-to-participants retraction because "the MIMI Protocol defines a way to signal potentially abusive messages to a provider, but provides no way for the provider to signal that an abusive message ... should be retracted." | VERIFIED |
| Discovery | `GET /.well-known/mimi-protocol-directory` returns a JSON map of endpoint URLs (keyMaterial, update, notify, submitMessage, groupInfo, requestConsent, updateConsent, identifierQuery, reportAbuse, proxyDownload). `identifierQuery` finds a user's internal address on a provider, with profile-controlled findability (not searchable at all is allowed). | VERIFIED |
| Files | Direct download, hub proxy, or Oblivious HTTP. | VERIFIED |

**1.4 What MIMI leaves out** (all VERIFIED in the draft text): authorization policy details (delegated to room-policy); knock and
invite flows; concrete identifiers; user authentication across providers; a threat model; the reason taxonomy for abuse;
spam handling in general (charter: out of scope); how followers stay served when the hub is gone; version fields ("TODO:
Determine the what needs to be included in the protocol. MIMI version, e2e protocol version"); how server keys of external signers are
provisioned ("TODO ... how are their keys provisioned as external signers?").

**1.5 Provider authentication is moving under MIMI's feet.** The individual draft
draft-atwood-mimi-provider-auth-00 (2026-11-15) says: "The public Web PKI has stopped issuing such certificates", and proposes
HTTP Message Signatures (RFC 9421) over each request with a key published in DNS, plus optional DANE, private-CA and trust-list
mechanisms. I checked the load-bearing fact: Let's Encrypt "will no longer include the 'TLS Client Authentication' Extended Key
Usage (EKU)"; default profile drops it 2026-02-11, the opt-in `tlsclient` profile "is retired" 2026-07-08 | VERIFIED |
https://letsencrypt.org/2025/05/14/ending-tls-client-authentication | 2026-12-09. The Chrome root-program dates the draft cites
(subscriber certificates "issued on or after 15 March 2027 may assert only id-kp-serverAuth") are RELAYED from that draft, not opened.
Consequence: draft-07's mandatory mutual TLS has no working public-CA source today. MIMI's own authentication is therefore the
least settled part.

**1.6 Verdict.** Too unfinished to adopt as the wire protocol. Sound as architecture. The hub-and-follower shape is the same
choice the Matrix Foundation made in its own linearised proposal (a Matrix author is on the draft); that is evidence the shape is
survivable, not evidence the draft is ready.

### Q2. MLS and federation generally

| Fact | Status | Source |
| --- | --- | --- |
| RFC 9750 section 6.10: "While this document does not specify all necessary mechanisms required for federation, multiple MLS implementations can interoperate to form federated systems if they use compatible authentication mechanisms, cipher suites, application content, and infrastructure functionalities." | VERIFIED | https://www.rfc-editor.org/rfc/rfc9750.txt, 2026-12-09 |
| Section 5.2: "the members of the group must agree on the order in which changes are applied. Concretely, the group must agree on a single MLS Commit message that ends each epoch". Strongly consistent DS: "The Delivery Service is trusted to break ties". Eventually consistent DS: clients "keep a copy of the previous group state" and reconcile by a deterministic tie-break, and such copies "must be deleted within a reasonable amount of time to ensure ... forward secrecy". "Most DSs will use the strongly consistent paradigm". | VERIFIED | same |
| A malicious DS "could also reorder messages or provide an inconsistent view to different users"; a DS "can cause a partition in the group by partitioning key exchange messages; this can be detected only by out-of-band comparison (e.g. ... epoch_authenticator value)". | VERIFIED | same |
| draft-ietf-mls-federation-03 (2023-09-09) expired 2024-03-12: "it is important that all of them agree on which one is responsible for ordering handshake messages of a specific group at any given time"; the delivery services "can elect a dedicated Delivery Service to be responsible for ordering handshake messages for a certain period of time." Not adopted forward. | VERIFIED | https://www.ietf.org/archive/id/draft-ietf-mls-federation-03.txt; datatracker API |
| draft-kohbrok-mls-dmls-03 (2025-10-20), individual, Informational, expired 2026-04-23: "In decentralized settings without a central authoritative entity to enforce ordering, group members will likely have to retain key material so they can process Commits out-of-order. Retaining key material, however, significantly reduces the FS"; DMLS "is thus safer ... it is still not as safe as the use of vanilla MLS", and forks "should be short-lived". Based on the academic FREEK protocol. A second individual draft, draft-xue-distributed-mls-02, also expired 2026-04-23. | VERIFIED | https://www.ietf.org/archive/id/draft-kohbrok-mls-dmls-03.txt; datatracker API |
| Matrix's reason for a single ordering point in MIMI work: only the slide title was readable (PDF encoded). The Matrix DAG's cost is documented in Q3. | NOT FOUND (primary statement) | |

What goes wrong without one ordering point: two members commit on epoch N at once; some members apply one, some the other; the
group forks into two groups with different keys that cannot read each other, and the only repair is to retain old secrets (hurting
forward secrecy, per RFC 9750 and dMLS) or to rejoin.

**Options for cross-home commit ordering** (PROPOSAL framing; costs from the sources above plus inference):

| Option | How | Cost | Verdict |
| --- | --- | --- | --- |
| (a) one owning home per room (the hub) | the owner of the room orders handshake and fan-out; others forward | the owner is a single point of failure and sees full membership and timing; policy enforcement is trusted to it; a room cannot outlive its hub without a move | recommended |
| (b) consensus between homes | the homes of a room elect or run Raft/Paxos-style agreement per room | RFC 9750 says nothing on this; the expired federation draft only suggests election; needs liveness rules, a leader change protocol, and every home online to elect; a malicious home in the quorum can stall; unbuilt anywhere I found. Cost is high for rooms of 2 to 20 people | not now |
| (c) decentralised MLS | no orderer; clients retain punctured old state and reconcile forks | weaker forward secrecy, long forks possible, expired draft, no deployment found | not now |

### Q3. What Matrix learned

All VERIFIED from matrix.org pages read 2026-12-09 unless marked.

| Fact | Source |
| --- | --- |
| Project Hydra (2025-08-14): CVE-2025-49090, "State Resolution before v2.1 could cause state resets" (a room's state reverting), exploitable by "a malicious participating homeserver"; CVE-2025-54315, rooms before version 12 "did not cryptographically enforce a single creation event". Room version 12 bundles: creator privilege (MSC4289), room id = hash of the create event (MSC4291), State Resolution v2.1 (MSC4297). Affects "only servers federating with untrusted or malicious servers, such as the public Matrix network"; rated high, "state corruption, not data exposure". The post says counterintuitively resets can happen "even when there is no specific event" that removes permissions. (Matrix's own word for complexity is not in the post; the room-version churn is shown by the fact that fixing the security flaw needed a new room version.) | https://matrix.org/blog/2025/08/project-hydra-improving-state-res/ |
| Attack wave (2025-04-11): "a rash of attacks on public Matrix rooms, where attackers send floods of illegal imagery, designed to shock and appall." "The attackers are overloading homeservers with malicious federation traffic to slow down our ability to redact messages." Admins whose servers hosted the media must "find and quarantine the media, redact the events and remove the user". Foundation says it will use it "to drive some step changes to how moderation works in Matrix." | https://matrix.org/blog/2025/04/11/this-week-in-matrix-2025-04-11/ |
| Safety post (2025-02): Foundation lists reporting to your homeserver, admin endpoints "to lock, suspend and deactivate users", keyword review of room names, Mjolnir, Cloudflare CSAM detection and IWF lists on unencrypted content, and authenticated media which "stops abuse of Matrix as a content distribution network". On its own room directory: it lets "any user to advertise public chatrooms without needing admin approval"; the Foundation "deeply regret[s]" this and will move to a curated directory. This is the one primary "what we would do differently". | https://matrix.org/blog/2025/02/building-a-safer-matrix/ |
| Policy servers (2025-04): rooms opt in; participating servers "check events with a given policy server before they are sent to their clients"; the Foundation offers one, others expected; designed to layer with Draupnir, Mjolnir, Meowlnir. policyserv v1 released as open source 2025-12 (via search result summary, page not opened). | https://matrix.org/blog/2025/04/introducing-policy-servers/ ; https://matrix.org/blog/2025/12/policyserv/ (RELAYED) |
| Matrix v1.18 (2026-03-26): "Add invite blocking, as per MSC4380", "boiled the feature down to ... a single on/off toggle for invites"; "Add administrator endpoints to lock and suspend server-local users"; unified report endpoints (MSC4277) that "may respond with HTTP 200 regardless of the reported subject's existence"; policy server refusing to sign means the event "will not be delivered". The richer per-server and per-user invite filter (MSC4155) stayed a proposal. | https://matrix.org/blog/2026/03/26/matrix-v1.18-release/ |
| Server authentication in Matrix: "Every HTTP request made by a homeserver is authenticated using public key digital signatures" (`Authorization: X-Matrix`); "Each homeserver publishes its public keys under /_matrix/key/v2/server"; notary servers may relay keys; discovery by `/.well-known/matrix/server` then SRV. Server ACLs (`m.room.server_acl`) exist (only a mention was read). | https://spec.matrix.org/latest/server-server-api/ |
| Distributed moderation: Draupnir subscribes communities to shared ban lists (search summary; FOSDEM 2026 talk exists). | RELAYED |
| Cost of joining large rooms and metadata to every server: covered by appendix A1 (cited there at line 167 and 175); not re-read. | see A1 |

What this gives us: the 2025 incidents hit the PUBLIC, DISCOVERABLE rooms of an OPEN network where anyone could send to anyone. A
federation where nothing is joinable without consent, with no public directory, closes most of that surface by construction. The
state-resolution trouble came from a DAG with no single orderer; the hub model avoids it by paying in availability. A statement by the
Foundation of what it would do differently overall: only the room-directory regret was found (NOT FOUND for a broader retrospective).

### Q4. Other federations, briefly

| System | How servers authenticate each other | Minimum abuse defences that emerged | Status and source |
| --- | --- | --- | --- |
| XMPP | Server Dialback (XEP-0220): the receiver "calls back" the authoritative server for the claimed domain via DNS; abstract: "does not provide strong authentication and is subject to DNS poisoning attacks". RFC 6120 (2011): "most deployed servers still use the Server Dialback protocol ... to provide weak identity verification"; the stronger route is SASL EXTERNAL with certificates, which depends on client certificates (the same problem as MIMI today; RFC 6120's SASL EXTERNAL text itself not read). | XEP-0191 blocking plus XEP-0377 spam reporting attached to a block: "Proposed", version 0.4.1 (2026-02-25), "does not define a general-purpose reporting mechanism" and leaves "such actions ... outside the scope". | VERIFIED; https://xmpp.org/extensions/xep-0220.html (v1.1.1, 2015-03-12), /xep-0377.html, rfc-editor.org/rfc/rfc6120 (first 100,000 characters only) |
| Email | SPF, DKIM, DMARC (domain-level, DNS-published keys and policy). I did not open the RFCs. Gmail's page, as a primary statement of the minimum today: since 2024-02-01 all senders need SPF or DKIM, valid reverse DNS, TLS, and spam rate "below 0.3%"; senders over 5,000 a day to Gmail need SPF, DKIM, DMARC, aligned From, one-click unsubscribe. | Reputation by domain and IP, rate and complaint thresholds, a receiver's right to refuse a whole sender. Lesson: authentication of the sender's domain is the base; reputation sits on top. | VERIFIED (Google page) https://support.google.com/a/answer/81126; SPF/DKIM/DMARC themselves NOT READ today |
| ActivityPub (Mastodon) | HTTP Signatures (draft-cavage, still required) and RFC 9421 (validation default in 4.5.0); the actor's key is fetched from the actor document; "secure mode" makes GET requests signed too; requests older than 12 hours rejected. | Domain blocks at three levels (reject media, limit, suspend); blocklist import/export as a CSV "to share it with other administrators"; no central shared list in the Mastodon docs read. | VERIFIED https://docs.joinmastodon.org/spec/security/ ; /admin/moderation/ |
| AT Protocol | Not server-to-server federation of messages; accounts are DIDs with signing keys. Moderation is labelers: services with their own DID and a `#atproto_label` key, publishing signed labels; the client chooses which labelers to follow ("atproto-accept-labelers"); labels "signal a judgment but [do not] prove it". | Composable moderation by choice of labeler. | VERIFIED https://atproto.com/specs/label |
| Nostr | A user is a key; relays are not federated peers. NIP-56 report events (kind 1984): "It is not recommended that relays perform automatic moderation using reports, as they can be easily gamed." | Relay-level policy and client-side filtering; no server identity layer. | VERIFIED https://github.com/nostr-protocol/nips/blob/master/56.md |
| WhatsApp and Messenger under the EU DMA | Third-party clients prove "ownership of the third-party user-visible identifier" with a signed token, checked by OpenID with a JWT, public keys periodically fetched from the third-party server; Noise handshake to WhatsApp servers; the third party's servers do user authentication and push. Signal protocol is preferred; another is allowed only if it "offers the same security guarantees as Signal". Providers sign an agreement first (an allowlist by contract). Opt-in is by an Enlistment API. Optional proxy mode "exposes all the chat metadata to the proxy server" and costs WhatsApp its "connection level signals that are important for keeping users safe from spam and scams". | User-level: turning third-party chats on or off, choosing "who can add them to a third-party group", block and report "in the same way they can other WhatsApp users". Third-party group chats began rolling out 2026-12-04 with one partner live. The post names no specific anti-spam requirement on providers. | VERIFIED https://engineering.fb.com/2024/03/06/security/whatsapp-messenger-messaging-interoperability-eu/ (2024-03-06) ; https://about.fb.com/news/2026/12/messaging-interoperability-whatsapp-brings-group-messaging-to-third-party-chats-in-europe/ (2026-12-04). The September 2024 reference offer text itself: NOT OPENED (search only). |

Pattern: (1) every server proves a domain by a key it publishes under that domain, signed requests beat certificates now that client-auth
certificates are going; (2) every open network grew a way to block a whole server; (3) the strongest consent controls (WhatsApp's "who
can add me") came from the operator with the most to lose; (4) reputation and complaint thresholds (email) need volume to mean anything.

## 3. PROPOSAL: federation for our design

Premise kept from the sketch: a room is an MLS group; a home names principals (`name@home`), signs identity documents and runs the
ordering and delivery service. The change: the "delivery service" becomes the room's HUB role, held by one home per room, and every home
also plays FOLLOWER for its own people. Vocabulary follows MIMI so the two can converge.

### (i) Identity and home-to-home trust

- Address `name@home`; `home` is a domain. Resolution: HTTPS GET `https://home/.well-known/choir-home` returns the home document: endpoint
  directory (like MIMI's `mimi-protocol-directory`), the home's current signing key and its previous key (signed by it), protocol versions.
- Identity document for a person (from the sketch): id, identity key, devices, key-package endpoint, inbox, revocations, previous-hash. Signed by
  the home. Fetched by label, checked both ways.
- Server authentication: each request carries an RFC 9421 HTTP message signature by the sending home's key, naming the sender and the target
  home. The receiver fetches the sender's `/.well-known/choir-home` over normal server TLS (so DNS plus Web PKI vouch for first contact: trust on
  first contact, as Matrix does with `/_matrix/key/v2/server`), pins the key, and accepts a rotation only when signed by the pinned key. Add DNS key
  publication and notary relays later (the MIMI provider-auth draft's route). Do not use mutual TLS with public certificates: not obtainable after
  2026-07-08 (Let's Encrypt, section 1.5).
- Key packages across homes: a home serves a person's key packages only after consent (below), and "claims" are single-use, routed through the
  room's hub as in MIMI so the hub can route the Welcome.
- Strongest objection: first contact trusts DNS plus Web PKI; a hijacked domain can speak as that home. Answer: that only lets the attacker
  impersonate the home to peers (and its identity documents); MLS members still pin identity keys and see a key-change warning; a transparency log
  is the next step, as the sketch already says.

### (ii) Ordering: option (a), hub per room

- The hub is the home of the room's creator unless the room's policy names another. Followers submit handshake and application messages to the
  hub; the hub assigns `seq`, picks one commit per epoch, stamps (the sketch's envelope already has this), and fans out. This is the sketch's delivery
  service with the follower hop added.
- Hub down: the room freezes for commits and new messages; followers keep serving history already delivered and queue clients' submissions for
  retry by `id`. Nothing is lost that was acknowledged.
- Hub malicious: it can drop, delay, reorder application messages (per-sender generation counters expose loss), withhold or delay commits, partition
  members by epoch (RFC 9750: detectable only by comparing `epoch_authenticator`), censor a home, and see the participant list and timing. It cannot
  read content or forge a member's signature. Clients can detect partition by periodic epoch-authenticator check inside the room (cheap; PROPOSAL).
- Moving a room: PROPOSAL, two paths. Planned: hub signs a migration statement, the new hub imports group state; any member's client verifies the
  statement (MIMI's portability draft shape; the MLS group id stays, so room ids are `room-<random>@<creator-home>` forever and name the original home
  only as a label, with the current hub recorded in signed room state). Unplanned (hub gone or hostile): an admin member creates a NEW room at a
  chosen hub and re-adds members, who must accept; the old room is marked superseded by a signed member message. This loses MLS group continuity (history
  stays on devices) and is visible. Say so to the owner: a hub is a real owner of a room.
- Strongest objection: this makes the creating home a feudal lord of every room it creates; rooms between friends on two homes die if the creator's
  home dies. Answer: that is the price of one orderer; MIMI chose the same; the move path bounds it. Option (b) is the later research item if the
  owner wants rooms that survive any single home.

### (iii) What each home sees

| Home role | Sees | Does not see |
| --- | --- | --- |
| Hub | participant list (labels and homes), every envelope's outer fields, sender per envelope (it binds `from`; optionally hidden by franking-style tags), timing, sizes, `wake` lists, group state | content, room name and topic (held in group state, per sketch) |
| Follower | its own members' ciphertext and the handshake messages it must route (so adds and removes of everyone), and who of its own people is in which room | other homes' members' membership beyond what handshake messages reveal; content |
| Neither | other homes' push tokens, contacts, other rooms | |

MIMI's minimal-metadata rooms (pseudonymous participant list) exist and are an option for later; not in the first version.

### (iv) Consent

- Connection request: home-to-home `POST requestConsent` carrying only the requester's label and identity-document reference, plus a scope (any room or
  one room). No text. The target's home stores it; the target sees "name@home wants to connect" with the identity document's display name. 202 whether or
  not the user exists, and no signal on whether it was seen (MIMI's privacy rule, VERIFIED).
- Without a grant: no key packages, no add, no message. A grant allows adds and direct rooms; a revoke ends it; the sender's side is not told.
- Bounds on strangers (allowed by our rule): per-origin-home cap on pending requests per day and per target user; requests from homes never seen before go
  to a separate "new homes" list rather than the main inbox; per-user and per-home block and allow lists; a room can only be joined by accept.
- Strongest objection: a connection request is still a way to put a name and display name in front of someone. Answer: it carries no content; the home can
  decline to show display names from unknown homes; it is MIMI's choice and WhatsApp's (users choose who may add them).

### (v) Abuse under end-to-end encryption in a federation

- Franking: copy MIMI 5.4.1: sender puts a franking tag inside the encrypted body; the hub signs a server frank without reading; the recipient who
  reports sends the decrypted message plus frank. Bound to the room and sender; hub signature stops followers altering it. MIMI's security section on it
  is "TBD" and it is Meta's design modified, so have the construction reviewed (red class) before building.
- Report route (PROPOSAL; MIMI sends reports to the hub only): the reporter's client sends the report to the reporter's own home (App Store 1.2 and Play
  want an in-app report with a timely human response, appendix G); that home forwards it, with the franked evidence, to (1) the hub and (2) the sender's
  home, since only the sender's home can suspend an account. Each acts under its own policy. The reporter is not told more than "received".
- Home-level tools: block a home (refuse its requests, drop its fan-out, remove its people from rooms we hub), as Mastodon's limit and suspend and Matrix's
  server ACLs; shared lists of problem homes as a signed, subscribable policy list (Matrix's Draupnir, AT labelers) that each home chooses to follow; none
  is automatic. Rooms we hub can carry a room-level ACL of homes.
- Account tools: lock and suspend a local user (Matrix 1.18 added them as standard endpoints).
- Public discovery: none. No directory of rooms (Matrix's regretted directory).
- Strongest objection: franking proves the hub received those bytes from that sender; it does not prove context, and a malicious reporter can only
  report what they were sent, so the weak point is the hub and home being honest. A sender's home can also simply ignore reports. Answer: that is why
  home-level blocking exists; abuse handling in a federation is reputational, as in email.

### (vi) Smallest federated first version

Two homes we run (for example the chat app's deployment and the Choir platform's auth service, the sketch's two named homes), interoperating:

1. Home document at a well-known path; signed identity documents; signed requests between the two homes with pinned keys.
2. Consent calls both ways, key-package claims, hub-per-room, one cross-home room and one cross-home direct room, with a home that goes down to prove the
   freeze and the move.
3. Franked reports routed reporter-home to hub to sender-home; a home block that actually blocks.
4. A written conformance suite so a third party can test (test vectors from the sketch).

Third-party homes, two ways (owner decides; note CLAUDE.md "No switches ... no allowlist that gates a feature"; a peer allowlist is a policy record, a
bound on what strangers can cause, not a flag, but it does gate who can federate, so I flag it):

| | Peer allowlist first (recorded peer policy per home) | Open from day one |
| --- | --- | --- |
| Who can federate | homes the operators record by hand after a conformance run | any home that passes signature and consent rules |
| Abuse exposure | small and known; each peer is a person we can call | Matrix 2025 style: anyone may speak to your homeserver |
| Work | a peer record and a contact for each peer | home reputation tooling, request rate bounds, subscribed blocklists before launch |
| Fits "anyone can host" | only after admission; the words "anyone can" are then a process | literally true |
| Fits our rules | a recorded policy; needs an owner reading | uses only bounds on strangers |
| Escape | admit more peers | block individual homes |

My recommendation: ship the two-home version open to any home that can sign a valid request, but with the stranger bounds on in the code (no consent
means no contact; a new-home request lane; per-home daily caps), because consent already removes the surface that hurt Matrix. If the owner prefers a
slower opening, the allowlist version is the same code plus a peer record.

### (vii) What a third party must run so "anyone can host a home" is true

| Part | Endpoint or service | Notes |
| --- | --- | --- |
| Home document | `GET /.well-known/choir-home` | current and previous signing key, endpoint map, versions |
| Identity documents | `GET /people/{name}` (signed) | label resolution, both-ways check |
| Key packages | `POST /keypackages/{person}` (claim; single-use), plus device upload by own clients | needs the consent check |
| Consent | `POST /consent/request`, `/consent/update` | request, cancel, grant, revoke; 202 policy |
| Room hub | `POST /rooms/{id}/submit`, `/update`, `/groupinfo`; fan-out `POST /notify` to followers | only for rooms it hubs |
| Follower | receive `/notify`, deliver to own clients, push wake-ups | |
| Abuse | `POST /report` (from own clients), `POST /report/forward`; policy list endpoint | franking verification |
| Own client API | auth, sync from cursor, device management | private to the home |
| Operator | a domain with TLS, a signing key kept safe, a store sized to undelivered ciphertext, a person who reads reports | |
| Optional | files via hub proxy or home blob store; transparency log; policy-list publishing | |

A third party can implement this against a spec and test vectors; it does not need our code. That is true only after the spec and conformance suite
exist (they do not).

## 4. NOT FOUND / UNVERIFIED

- Any working-group last call, IESG state or implementation report for MIMI protocol: NOT FOUND (datatracker events show only revisions).
- Wire's or Phoenix R&D's shipped MIMI implementation: NOT FOUND.
- Tie-break rule for two simultaneous commits at a MIMI hub: not found in the text read.
- Matrix's own primary reasoning for linear ordering: NOT FOUND (slides unreadable). A broader Matrix retrospective: NOT FOUND beyond the directory regret.
- Matrix invite-spam wave details and the policy-server December 2025 post: RELAYED by search summaries only; the April 2025 and v1.18 pages were opened.
- Chrome root-program dates: RELAYED via the MIMI provider-auth draft.
- SPF, DKIM, DMARC RFC text; RFC 6120 sections 13.x; Matrix server ACL section; WhatsApp reference-offer document; the Meta franking whitepaper: not opened today.
- XMPP and Mastodon real spam incidents: not researched.
- Cost of joining large rooms: left to appendix A1.

## 5. Questions for the owner

1. Ordering. Options: (a) one owning home per room; (b) consensus; (c) decentralised MLS. Default: (a), with a visible, member-approved move.
2. Third-party homes at first. Options: open to any signed, consenting home; recorded peer allowlist; two own homes only until reviewed. Default: our two homes first,
   then open with the stranger bounds on (a bound, not a switch). The allowlist is a policy record you can choose.
3. MIMI. Options: wait for it; adopt it as drafted; follow its shape with our own small profile. Default: our profile, endpoint names close to MIMI.
4. Room persistence. Is it acceptable that a room dies when its hub home dies unless members re-create it? Default: yes in the first version, the planned move
   works, the unplanned move is a new room.
5. Public discovery. Are public rooms or a directory wanted? Default: no, rooms are invite or consent only.
6. Reports. Who reads a report from a user of another home on our side? Default: the reporter's home owns first response and forwards.

## 6. Summary table

| Federation design | Ordering authority | What servers see | Abuse tools | Maturity | Fit for us |
| --- | --- | --- | --- | --- | --- |
| MIMI (hub and follower over MLS) | the room's hub provider | hub: participant list, timing, all fan-out; follower: its own users' traffic and handshakes | consent calls, franking, hub report call; charter excludes anti-spam | WG drafts at 03 to 10, no last call, one small provider, no interop report | shape yes, wire format not yet |
| Our proposal (MIMI-shaped profile, signed requests) | hub home per room, member-approved move | as above | consent first, franked reports routed via both homes, home blocks and policy lists | designed only | what I recommend |
| Consensus between homes (MLS option b) | elected leader per room | all homes see full handshake | none specific | nothing deployed found | later |
| Decentralised MLS (dMLS) | none; clients reconcile forks | all members' servers | none | expired individual drafts | no |
| Matrix | DAG with state resolution across all homes | every home in a room holds the room; metadata to all | server ACLs, policy lists, policy servers, invite blocking, suspension, authenticated media | large deployment; security fixes in 2025 | learn from, do not copy |
| XMPP | none (per-room by the hosting server) | per-hosting server | weak server auth (dialback); blocking; proposed spam reporting | old, wide, spam-ridden | lesson on weak server auth |
| Email | none | all relays | SPF, DKIM, DMARC, reputation | universal | lesson on reputation |
| ActivityPub | per-instance | each instance | signed requests, domain blocks, blocklists | large | lesson on blocking |
| AT Protocol | none (not messages) | labelers see labels | labelers chosen by client | large | idea for policy lists |
| Nostr | none | relays | reports, client filtering | large | not a model |
| WhatsApp DMA interop | WhatsApp's servers | WhatsApp sees connection signals; proxy sees all metadata | contract, opt-in, who-can-add controls | first group chats 2026-12-04 | confirms consent and signed identity |

## 7. Sources

Fetched 2026-12-09 unless noted. Datatracker: wg/mimi/documents and /about; doc/draft-ietf-mimi-protocol; API doc and event lists for protocol,
arch, content, room-policy, mls-federation, dmls, distributed-mls. IETF archive texts: draft-ietf-mimi-protocol-07, -arch-03, -room-policy-04, -content-10 (grep
only), draft-atwood-mimi-provider-auth-00, draft-barnes-mimi-identity-arch-04 (grep), draft-kohbrok-mimi-portability-06, draft-mahy-mimi-hub-retracted-messages-00,
draft-ietf-mls-federation-03, draft-kohbrok-mls-dmls-03. RFC 9750 text. Matrix: blog Hydra 2025-08-14, building-a-safer-matrix 2025-02, introducing-policy-servers
2025-04, this-week-in-matrix 2025-04-11, v1.18 release 2026-03-26, spec server-server-api (first 100,000 characters). XMPP: XEP-0220, XEP-0377, RFC 6120 (first
100,000 chars). Letsencrypt.org 2025-05-14 post. Google Workspace sender page. Mastodon docs security and moderation. atproto label spec. Nostr NIP-56. Meta
engineering post 2024-03-06 and Meta newsroom 2026-12-04. GitHub API searches (org ietf-wg-mimi repos; one repo search). Web searches listed as RELAYED in
the text. Repo files read: docs/design/room-protocol-sketch-2026-12-09.md; docs/research/chat-protocol-2026-12-09/appendix-a1, appendix-e (grep), appendix-g
(grep); CLAUDE.md.
