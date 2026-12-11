---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-09 (docs/design/owner-direction-chat-protocol-2026-12-09.md): "enable mike to support dms between users ... we shouldnt aim to build it yet, but to research and design how such a group chat in the chat agent app would work ... we should make it a protocol that choir vms can also interact with"; and later that day: "by making the Mic app, the chat app, a group chat app, and with encrypted hybrid post-quantum encryption, then the onboarding for an organization is for everybody to use the chat app ... once we make Mic into a group chat, then we can put Mic onto the App Store"; and after the first report: "it should be built to be federated... so anyone can host a server and the servers can interoperate" and "perhaps you totally separate human dms from agent threads, so agents dont directly respond in the human dm space, but do generate transcluded artifacts which link to their threads"; "basically, human dms are addressable data services that agents can send requests to"; "by making the chat human only, with ai generated content as embedded content, you maintain the ux api of messaging"; "in an org, compute can be shared ... each of their private agents would have a handle into the shared resource". The words authorise research and design. They do not authorise building, an account, a store record, a name, a spend or any product change: each is a decision below.'
review:
  reviewer: none (drafted by the research lead; not reviewed)
  frozen_ref: none
  verdict: none
  evidence_ref: none
start:
  captured_at: 2026-12-09T01:22Z
  source:
    canonical_ref: origin/main 9534fa118
    deploy_identity: unknown (not read; this program has changed nothing deployed)
  what_is_true_now:
    - 'Research and a design sketch only: docs/research/chat-protocol-2026-12-09/README.md with fifteen appendices, docs/design/room-protocol-sketch-2026-12-09.md (second version: federated; human-only rooms, embeds as links, shared computers), docs/reference/MLS.md. Nothing was built, installed, signed up for or deployed.'
    - 'The chat app (the Mike repository, read at its head of 2026-10-31) has shared threads: grants by email, an author on each message, one agent turn at a time per thread. Every message summons the agent, the sender''s connectors are loaded into a shared turn, and code runs in the thread starter''s workstation with a wait of up to ten minutes for approval (appendix B, code read).'
    - 'Neither repository has a messaging key for a person or a device, a handle, a directory, push notifications, report or block. The two account systems are unrelated in code (appendices E, C, G).'
    - 'The chat app''s phone client is a shell that loads the hosted site at each launch; its own documents say no public store track is planned (appendix G).'
    - 'Inside one Choir computer the reducer refuses a request without a probability and a settlement. Across computers the desk protocol is a draft of 2026-12-08 with standing undecided; no code sends a record from one computer to another. The nearest built thing is a computer pulling op-ed notices from the platform (appendix D).'
    - 'The service VM contract and supervisor are built and a probe is deployed. A service accepts nothing inbound, its backed-up disk kind is refused, it has no secrets and every boot is cold (appendix C).'
    - 'The MLS post-quantum cipher suites are an IETF draft in IESG evaluation, not registered at IANA; no production use and no one library for web, iPhone, Android and Go was found (appendix A1; the post-quantum program''s appendix M).'
    - 'No federation standard for MLS rooms is finished. The IETF''s MIMI protocol draft is at revision 07 (2026-11-02), not in last call, and requires mutual TLS with public certificates, which Let''s Encrypt stopped issuing on 2026-07-08. No product that keeps agents out of people''s rooms and shows their work as embeds people post was found shipped. The chat app has no shared workstation, and no lease held by an agent from another machine exists in Choir (appendix H; the sketch''s sections 8 and 13).'
    - 'Matrix is deployed, federated, human messaging with mature servers and a production client library, and is classical: its post-quantum key-agreement change is an open draft on hold since 2026-06-04 for lack of funding and an audit. The AT Protocol has no encryption, message routing or push. Air is an open (AGPL) MLS messenger with a home server by the maintainers of OpenMLS, which says of itself that it is early (appendices I to L). libsignal has hybrid key agreement and a post-quantum ratchet, is AGPL-3.0-only and has no browser build. On 2026-12-09, in scratch, two stock Synapse homeservers federated a prekey of an unknown post-quantum algorithm and carried a room key under a libsignal PQXDH session between them, unchanged; Matrix''s own crypto library was not touched (appendix R).'
    - 'ChatGPT group chats have been retiring since 2026-07-09 and consumer Copilot group chat was retired 2026-08-18; neither vendor gives a reason (appendix A2).'
    - 'Unknown: why those were retired; whether one engine can run a post-quantum group on all four runtimes; per-message cost on our substrates; whether a computer''s snapshots hold its signer keys; what a lawyer will say on export, on retention and on a member showing others'' messages to a model provider; whether people want embeds from agents any more than they wanted an agent''s text; whether a workstation that is not a Choir computer can have a custodian; how an open federation behaves against a small operator; the name.'
  worktrees:
    - path: the primary checkout
      status: unknown
      class: user_wip
      owner: the owner
      touch: forbidden
      recovery: leave in place
    - path: .lane/trees/chat-protocol-research
      status: clean
      class: goal_candidate
      owner: the research lead of the session of 2026-12-09
      touch: goal_owned
      recovery: lane rm chat-protocol-research after it lands
    - path: every other lane under .lane/trees, and the Mike repository
      status: unknown
      class: other_agent_wip
      owner: other agents, the leads of other sessions and the owner
      touch: forbidden
      recovery: leave in place
finish:
  deliver: People talk to each other, one to one and in groups, in the renamed chat app from the App Store, in rooms that hold people only and whose text only their devices can read, across any two homes that speak the protocol; each person works with their own agent in a private thread, and its work appears in a room as an embed, a link in that person's message to a versioned artifact, which any other client shows as a plain link; and a team shares computers, a Choir computer among them, into which each member's private agent holds a leased handle and in which agents coordinate by precommitment records.
  artifact: 'the protocol written down with test vectors and a conformance suite in this repository; a home program that holds only ciphertext, run by us as two federating homes; identity and home documents, device keys and agent delegations; the chat client and its encryption inside the signed app; the safety minimum the stores require; an artifact store with versions; a store listing; and, after it, shared computers with handles, claims and a ledger.'
  acceptance:
    - action: two people on two phones, one at each of the two homes we run, accept each other and exchange messages on staging while a third party reads both homes' stores; a request with no consent and a request with a bad home signature are both sent
      proves: the homes hold no plaintext, the room's order and delivery hold across homes and a reconnect, and neither an unaccepted person nor an unproved home gets through
      evidence_class: deployed proof with a rerunnable script, on the drill accounts
    - action: a person shows a question from a room to their agent, approves what it prepared, and the reply appears with an embed; they have it changed and approve version 2; a second member, who replied to version 1, opens the thread link with and without a grant; a client at the second home that knows nothing of artifacts shows the same message; an envelope signed by an agent is posted to the room
      proves: the room is told of the showing, nothing is posted without the person's approval, the change shows as changed without notifying and the reply stays on version 1, the thread does not open without its owner's grant, the other client shows a plain link, and the hub refuses an agent
      evidence_class: deployed proof
    - action: two members' private agents, each holding a handle into one shared computer, claim the same scope; then each finishes work in its own capsule and offers it; an admin revokes one handle
      proves: one claim is refused with the holder named, shared state changes only through its custodian, each claim is settled by a check neither agent can write, the team's ledger shows all of it and neither member's private thread, and a revoked handle stops working
      evidence_class: deployed proof on the drill accounts
    - action: a second implementation of a home, or the conformance suite run by someone who did not write the home program, passes against the written test vectors
      proves: the protocol is a specification another party can host, not our code
      evidence_class: a rerunnable test against the written test vectors
    - action: one post-quantum group is formed between a browser, an iPhone, an Android phone and a Go process, and survives an add, a remove and a lost commit
      proves: one engine or a stated pair of engines carries the suite on every runtime
      evidence_class: measurement recorded under docs/evidence
    - action: a room's hub home is stopped without warning during a group-key change and promoted on its follower server; then a room is moved to the other home
      proves: members end in one epoch, or rejoin, with no message silently lost, and a room can leave its hub
      evidence_class: a drill on the drill accounts only
    - action: App Review accepts the build with its export answers, privacy label and two demo accounts
      proves: the app is a messaging app by the store's own rules
      evidence_class: the store's verdict
    - action: a Choir computer's owner embeds in a room a report their computer made, and a Choir computer owned by an organisation serves as the shared computer of the test above
      proves: a Choir computer speaks the protocol with no change to it
      evidence_class: deployed proof on the drill computer
  rollback: 'research and docs: revert the commit. Each later station carries its own: a protocol document is reverted; a service is stopped and its store removed; a room type is not offered; nothing here migrates existing chats.'
  landing:
    required: true
    environment: staging, then the phones, then the store
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'the gap between an organisation''s people talking in one product and working with agents in another, closed in one app that any organisation can also host for itself, with rooms people can still read because agents'' work arrives as embeds people chose to post, people''s words that no machine but their devices can read, and shared computers whose every claim and cost the team can see.'
  goodharting_would_be: 'calling a room end-to-end encrypted while a server-delivered client can read it; calling the protocol federated when only our own code can host it; showing others'' words to an agent with no notice to the room; an embed that notifies, grows or posts itself until it is an agent talking by another name; an embed that changes with no sign to its readers; a messaging extension another home must implement to carry a room; a handle that writes shared state directly; a shared agent under another name; claims nobody settles; a demo between two browser tabs called proof for phones; a classical suite shipped under a post-quantum label; report and block buttons that reach nobody; agents that fill rooms so the app looks alive; a Choir computer joined as a bot on an API key and called a participant in the protocol.'
homotopy:
  realism_axis: 'from a written envelope to test vectors, from two processes on one machine to two phones, from a classical suite in the spike to the hybrid suite that ships, from rooms of people to embeds and then shared computers, from one home to two homes we run to homes others run, from the chat app''s workstation to a Choir computer to a person''s own machine.'
boundaries:
  mutation_class: green for research, the sketch and the protocol document; yellow for test vectors and spikes; orange for the safety minimum and the organisation flow; red for identity and keys, the delivery service, auth and session, anything on the tape, the proxy and the service VM contract. No black.
  authority_sources:
    - the owner's words of 2026-12-09 in docs/design/owner-direction-chat-protocol-2026-12-09.md
    - the owner's words of 2026-12-08 in docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md ("every message must be a learning signal"; "this is how users agents would interact as well")
    - CLAUDE.md (desks talk only through precommitment records; one custodian per data kind; no switches; no limits on our own model calls, with bounds on what strangers can cause allowed; a grant that spends the owner's money is an owner act on the tape)
    - docs/learning-engine.md (rule 1, you do not mark your own work; rule 2, nothing is held about you that you cannot read)
    - docs/choir-doctrine.md
  must_preserve:
    - No account, store record, bundle identifier, domain, name, spend or sign-up by any agent; each is the owner's act.
    - The chat is human only and stays a plain messaging protocol. No agent is a member of a room, reads it or sends to it. A home needs to understand nothing about agents or artifacts to carry a room.
    - AI-made content enters a room only as a link in a person's message, posted by that person's act. A changed embed never notifies and never changes without a sign its readers can see. Nobody can summon another person's agent.
    - A person's agent thread is private to them; a link to an artifact never opens the thread behind it.
    - There is no shared agent. A handle into a shared computer is a lease with a scope, an end and a budget; it never writes shared state except through that state's custodian; what a shared computer spends is under a cap an admin records.
    - An agent reads other people's words only because its own person showed them, which the room is told. Nothing is described as private from a party that can read it.
    - Nobody at another home reaches a person before that person accepts. A home proves itself by a key it publishes.
    - The protocol is hostable by a third party from the written specification; nothing in it depends on our code or our homes.
    - No silent reader. An organisation's archive, if any, is a visible member of the room.
    - An agent never holds its owner's keys.
    - Chat messages are not tape events, and group-key state is outside a computer's restore set.
    - Protocol labels and stored key contexts never contain a product name.
    - The Mike repository is read only for this program until the owner says otherwise.
  excluded:
    - building anything before the owner rules on D1, D2, D12, D17 and D5
    - choosing algorithms or libraries (the post-quantum program's); in particular, deciding that hybrid key agreement inside Matrix meets the post-quantum requirement
    - proposing a name
    - an agent as a member of a people's room; any way for an agent to send to a room; a shared or organisation agent; a public directory of rooms or people; calls; public rooms
    - any change to the campaign's now card (the interface and the owner place this mission)
  protected_surfaces:
    - auth and session (identity keys, devices, delegations, sign-in for the store)
    - tape and evidence (what a computer records about a room; records and their cards)
    - vmctl and the service VM contract (an inbound route, a kept disk, a secrets drive)
    - gateway and provider calls (an agent's turn on an accepted request; who pays; standing grants)
    - the proxy (a public, long-lived route)
stations:
  - id: R0
    name: the research report and the sketch
    scope: the report and fifteen appendices, the design sketch in its second version, the MLS reference page, the owner's direction file, this draft
    class: green
    review: none
    depends_on: []
    carrier: lane chat-protocol-research
    status: working
  - id: R1
    name: the owner's rulings, the name and the lawyer
    scope: 'the owner rules on D1, D2, D12, D17 and D5 first, then the rest; chooses the name before any store record; a lawyer reads the export position, the retention position, and a member showing others'' messages to a model provider.'
    class: green (records of rulings)
    review: none
    depends_on: [R0]
    carrier: none yet
    status: pending
  - id: R2
    name: stop today's shared thread leaking
    scope: 'in the chat app: the sender''s connectors out of shared turns. Today''s shared threads are otherwise left as they are and not grown. Needs leave to change the Mike repository.'
    class: orange (in the Mike repository, under its own rules)
    review: one seat
    depends_on: []
    carrier: none yet
    status: pending
  - id: R2a
    name: the deciding experiment
    scope: 'appendix R. Done once in scratch on 2026-12-09: two stock homeservers federating, a post-quantum prekey and a room key carried between them under a libsignal session. Done too (appendix S): a hybrid handshake (ML-KEM-768 with X25519) on Matrix''s published crypto library with no change to it, in its web build, carrying a real room key, with a stock client shut out. Then, by the owner''s ruling "Cheap groundwork only": a specification, fail-closed checks, bound identifiers, an analysis, the standard''s vectors and a Go cross-test (appendices T and U); no app work. Next, hours each, when the owner asks: the same inside the SDK''s crypto layer; then the client library inside the signed app, content-free push, report and block. It settles D24 and reshapes R3 to R8.'
    class: yellow
    review: none
    depends_on: [R1]
    carrier: none yet
    status: pending
  - id: R3
    name: the engine spike
    scope: 'on paper first, then measured: one post-quantum MLS group across a browser, an iPhone, an Android phone and a no-cgo Go process, with the post-quantum program''s pick; sizes of key packages, welcomes and commits; what a lost commit does. The largest unknown.'
    class: yellow
    review: none
    depends_on: [R1]
    carrier: none yet
    status: pending
  - id: R4
    name: the protocol written down
    scope: 'the envelope, the two families, the hub''s refusals, the home document and the signed calls between homes, consent, the frank and the report, the link form of an embed and its hint, the artifact manifest and versions, with test vectors and a conformance suite; reviewed by attack on sections 5, 6, 8 and 12 of the sketch.'
    class: green, then yellow for the vectors
    review: two seats on the document, since every later station rests on it
    depends_on: [R1, R3]
    carrier: none yet
    status: pending
  - id: R5
    name: identity
    scope: 'a person''s identity key made on the device, devices as first-class, identity documents signed by the home and chained, a signing key per home and its home document, the key-change warning.'
    class: red
    review: two seats
    depends_on: [R4]
    carrier: none yet
    status: pending
  - id: R6
    name: one home, rooms of people, the bundled client and push
    scope: 'the home program as a separable module with its own store; direct messages and groups between people; the chat client and its encryption inside the signed app; content-free push with on-device decryption; the failover drill.'
    class: red
    review: two seats
    depends_on: [R5]
    carrier: none yet
    status: pending
  - id: R7
    name: the safety minimum
    scope: 'consent before contact; report on a message, a person and an embed, with the frank, reaching a named person; block of a person and of a home; mute; leave; remove; terms; a privacy policy; consent before a person''s text reaches a model provider; the room policy on quoting; a true deletion statement.'
    class: orange
    review: one seat
    depends_on: [R6]
    carrier: none yet
    status: pending
  - id: R8
    name: the second home
    scope: 'the same program run beside the Choir platform''s auth service; signed requests, hub and follower, key packages on consent, reports forwarded to both homes, the freeze when a hub is down and the move of a room. The proof that the protocol is federated and the first test of the convergence.'
    class: red
    review: two seats
    depends_on: [R6, R7]
    carrier: none yet
    status: pending
  - id: R9
    name: embeds
    scope: 'the artifact store at a home: manifest, immutable encrypted versions, the author''s approval on each; the link, living and pinned; the card; the changed sign, replies fixed to a version, history; the message edit that announces a version; the plain-link fallback and the browser page; the grant that opens a thread; showing messages to one''s agent with the room told.'
    class: orange
    review: one seat
    depends_on: [R6]
    carrier: none yet
    status: pending
  - id: R10
    name: the organisation flow
    scope: 'invitation by link, the first room, each member''s own agent thread, offboarding in one act. No organisation agent.'
    class: orange
    review: one seat
    depends_on: [R7, R9]
    carrier: none yet
    status: pending
  - id: R11
    name: the store submission
    scope: 'the renamed app with its permanent identifiers, export answers, privacy label, age rating, review notes and two demo accounts. The owner''s act.'
    class: green (records)
    review: none
    depends_on: [R10]
    carrier: none yet
    status: pending
  - id: R12
    name: shared computers
    scope: 'an organisation-owned computer; the handle as a lease held by a member''s private agent from another machine; claims with forecasts and exclusive write leases; work in capsules and adoption through the custodian; settlement by a check; the team''s ledger; caps and revocation. Waits on the owner''s verdict on the cross-computer desk protocol draft of 2026-12-08.'
    class: red
    review: two seats
    depends_on: [R8, R9]
    carrier: none yet
    status: pending
  - id: R13
    name: homes run by others
    scope: 'the bounds on what a stranger''s home can cause; lists of blocked homes; the published specification and conformance suite; then the home as a service VM once the contract can carry it.'
    class: red
    review: two seats
    depends_on: [R8]
    carrier: none yet
    status: pending
decisions_for_the_owner:
  - id: D1
    question: How does chat relate to the precommitment record protocol?
    why: it is the question the owner asked, and it decides whether a room can become a way round the rule that desks talk only through records
    options: one protocol with chat as an untyped record kind; two families on one envelope in one room; plain messaging for people, with records only between an agent and its person and between agents and a shared computer's custodians, joined by one identity and address grammar; fully separate with separate identities
    default: plain messaging for people, no record in a room; records where agents act; one identity and address grammar for people, rooms, artifacts, agents and desks
  - id: D2
    question: What may an agent do in a people's room?
    why: 'the owner: "by making the chat human only, with ai generated content as embedded content, you maintain the ux api of messaging ... (its just a link after all), so users have the same power as the @tag to agents has, it is just distributed into their private agents"; it also decides whether people''s words can be end-to-end encrypted in fact and what another home must implement'
    options: 'nothing: the chat is human only, each person asks their own agent privately, and its work appears as an embed (a link) in that person''s message after their approval; an agent as a visible key-holding member of the room, summoned by mention, writing prose; both room types'
    default: 'human only with embeds. What is lost is the agent as a participant: it does not follow the talk, cannot be asked in front of everyone or by anyone but its person'
  - id: D3
    question: Where does a home first run?
    why: the owner asked whether a chat server should be another service VM; the contract cannot carry one today
    options: a separable program inside the chat app's backend and beside the Choir platform's auth service, moving to a service VM later; a service VM first, after five red contract changes
    default: a separable program run twice, with its own store and a protocol owned by this repository; a service VM when the contract has an inbound route, a kept disk, secrets, outbound reach and a drain
  - id: D4
    question: May the phone chat client and its encryption ship inside the signed app, replacing the hosted-site shell for chat?
    why: a client whose code the server sends at launch cannot be trusted with keys, and the same shell is the main store-review risk
    options: bundle the chat client and encryption in the existing shell; build the phone client in Exact as the Choir phone app is; keep the shell as it is
    default: bundle the chat client and encryption inside the signed app, in the toolkit the chat app has today; move to Exact when the chat app becomes a Choir front end
  - id: D5
    question: The name, and when it is set
    why: the owner says the app must be renamed, name to be determined; the iPhone bundle identifier and Android application id are permanent once a store record exists, and the pinned server name, URL scheme and sign-in registrations are costly after launch; the name is in about 950 files, 65 environment variables and the Mike repository's own name
    options: set the name before any store record, identifier or associated domain is made; ship under the present identifiers and rename the display name only
    default: no store record, bundle identifier, application id, associated domain or push topic is created until the owner has set the name; protocol labels are name-neutral from the first line; this program proposes no name
  - id: D6
    question: What does an organisation share, who administers it and who pays?
    why: 'the owner: "compute can be shared, so teams can manage a vm or multiple as a shared resource. each of their private agents would have a handle into the shared resource, and can cooperatively coorganize"; several agents in one machine must not step on each other'
    options: 'shared computers with a leased handle per member''s private agent, changes only through each data kind''s custodian, claims with forecasts, a ledger open to the team; shared computers with direct write access for every member''s agent; a shared organisation agent'
    default: shared computers and no shared agent; the handle is a lease with a scope, an end and a compute budget, issued under a team rule an admin records and revocable; a handle never writes shared state directly; the organisation pays for its shared computers under a recorded cap, each member's plan pays for their own agent's thinking; the team sees handles, claims, outcomes and spend, and nobody sees another member's private thread
  - id: D7
    question: What can an organisation's admin read?
    why: the chat app serves legal work, where retention and holds are asked for; encryption and a silent archive cannot both be true
    options: membership only; a visible compliance member in rooms the organisation owns; a hidden escrow key
    default: membership only in the first version, with rooms not sold as record keeping; a visible compliance member later, decided with a lawyer; never a hidden key
  - id: D8
    question: Does a new member or a new device see earlier messages?
    why: the protocol gives none, and people used to shared channels expect it
    options: none, with forwarding by hand; an existing member's device shares history on request; the delivery service keeps history readable to an escrow member
    default: none in the first version, stated in the room when someone joins
  - id: D9
    question: Must signatures be post-quantum from the first version?
    why: most hybrid suites in the draft keep classical signatures, and the post-quantum program reports an unconfirmed weakening of 256-bit elliptic curves
    options: hybrid key agreement with classical signatures now; a suite that signs with ML-DSA; wait for the draft to be approved
    default: the post-quantum program's ruling; until it rules, the suite is a parameter carried with every group and no classical-only fallback exists in the product
  - id: D10
    question: Addresses and agent identity
    why: neither system has a handle or a messaging key, and the convergence needs an agent that can move from a workstation to a Choir computer without becoming someone else
    options: name@home over typed ids with the agent as its own principal under a signed delegation; opaque ids and a directory; the key as the identity; the agent as a device of its owner
    default: name@home over typed ids, starting from the numbered public addresses Choir accounts already have; the agent is its own principal and never holds its owner's keys
  - id: D11
    question: How are keys verified?
    why: the home vouches for keys and could substitute one
    options: trust on first use with the home's attestation and a key-change warning; add a manual check for sensitive rooms; a transparency log
    default: trust on first use, the home's attestation and a warning that blocks the next send; a manual check next; a log later, with the document format ready for it
  - id: D12
    question: Which homes exist, and who may run one?
    why: 'the owner: "it should be built to be federated... so anyone can host a server and the servers can interoperate"; a store app and its reviewer still need somewhere to sign in'
    options: we run one home for the store app and the protocol is federated from the first version, proved by two homes we run; the same with third-party homes admitted by a recorded list of peers; open at once to any home that can sign a valid request
    default: we run one home for people who install from the store; the protocol is federated from the first version and proved between two homes we run (the chat app's and the Choir platform's); homes run by others come next, open to any home that signs validly, with bounds on what a stranger's home can cause and no list of admitted peers, since the operating contract refuses an allowlist that gates a feature
  - id: D13
    question: How is the app paid for in the store version?
    why: an individual plan bought in the app must use in-app purchase; seats sold directly to organisations are the exception; the chat app has no billing code
    options: organisations pay on the web and members sign in; individuals buy in the app as well
    default: organisations pay on the web only; no purchase and no call to purchase inside the app
  - id: D14
    question: Who settles a claim or a request between agents in a shared computer?
    why: the owner said every message must be a learning signal; the requester's agent made the forecast and the other side did the work, so neither may mark it
    options: the requesting person's act of accepting or rejecting the delivery; a platform fact where one exists, else the person; a third party both name
    default: a platform fact where one exists (a check the shared computer runs, its custodian's acceptance), else the requesting person's act; a lapsed claim frees its scope and is shown as lapsed
  - id: D15
    question: May the Mike repository be changed for station R2 now?
    why: three faults in today's shared threads leak private context or block use, and fixing them needs no protocol
    options: now; after the rulings on D1 to D5; with the rest
    default: not by this program; R2 waits for the owner's word, since the repository is read only here
  - id: D16
    question: Who may wake a sleeping shared computer?
    why: a wake costs memory and a model call; the cross-computer draft asks the same question
    options: its admins only; any agent holding a handle in force; anyone
    default: an agent holding a handle in force, within the cap; a person's own computer is woken only by its owner; a stranger never wakes a computer
  - id: D17
    question: Who orders a room that has members at several homes?
    why: MLS needs one commit per epoch; whoever orders a room sees its metadata and can freeze it
    options: one home, the room's hub, with a signed move to another home; agreement between the homes; no orderer (decentralised MLS)
    default: one hub per room, the home where it was made; a planned move by signed hand-over; if the hub dies unplanned, the members make a new room. A room does not outlive its hub by itself in the first version
  - id: D18
    question: Do we adopt the IETF's MIMI drafts?
    why: MIMI is the only standard aimed at federated MLS rooms and is unfinished; its server authentication cannot be obtained from public certificate authorities since 2026
    options: wait for it; adopt it as drafted; follow its shape and names with our own small profile; ignore it
    default: our own profile following its shape (hub and followers, consent, franking, a well-known directory), with homes signing requests under a published key; no claim of conformance
  - id: D19
    question: May a member show a room's messages to their own agent?
    why: it is the one way people's words leave an end-to-end encrypted room for a model provider; no protocol can prevent a member copying text
    options: 'allowed, with a plain line in the room when others'' words are included; set per room at creation and shown in its header; never in clients we write'
    default: allowed unless the room's stated rule forbids it, with the room told each time others' words are included; no standing feed of a room to any agent; a lawyer reads it against the stores' rules on sharing personal data with third-party AI
  - id: D20
    question: Does an embed follow its artifact's latest version, and who publishes a version?
    why: 'the owner speaks of "new/changed embedded content"; a living embed lets content change in front of people who already read or agreed with it'
    options: 'living by default with a visible changed sign, replies fixed to the version they answered and history kept, pinned by the author''s choice; pinned by default with an update offered; living with no sign'
    default: living by default, never silent and never notifying; pinned when the author chooses; each version is published by its author's approval, unless the author marks one artifact as updating without review and its card says so; no agent posts a new embed without its person's approval in the first version
  - id: D23
    question: Who may open an embedded artifact?
    why: a link can be forwarded; restricting it tells the author's home who reads
    options: 'whoever holds the link, whose secret part no server sees; only people the author names; only members of the room it was posted in'
    default: whoever holds the link, with an end-artifact act for the author and a restricted mode by the author's choice; the thread behind an artifact never opens by the link, only by its owner's grant to a named person
  - id: D21
    question: Is there any public discovery of people or rooms?
    why: Matrix's foundation says it regrets its open room directory; abuse in 2025 struck public, discoverable rooms
    options: none, contact only by a known address and an accepted request; a directory inside an organisation only; a public directory
    default: none in public; an organisation's directory for its own members
  - id: D22
    question: Who answers a report about a person at another home?
    why: the stores require a timely human response; only the sender's home can suspend the sender
    options: the reporter's home answers and forwards to the hub and the sender's home; the hub only, as MIMI has it
    default: the reporter's home answers its own person and forwards to both; a home may block another home
  - id: D24
    question: Do we build the room layer or adopt one already built?
    why: 'the owner: "should we just use a messaging system already built like matrix?" and "or atproto?"; with agents out of the room the chat layer is plain federated messaging, which existing systems already are; the one thing they lack is post-quantum encryption'
    options: 'stock Matrix homeservers with room keys carried by a PQXDH-shaped hybrid handshake written into Matrix''s crypto library; the same with libsignal sessions carrying the room keys (no web client; AGPL-only); stock Matrix now, classical, with post-quantum to follow; Matrix as transport with our own MLS inside; our own hub on MLS libraries, studying Air; libsignal on our own federated hub; the AT Protocol for identity beside any'
    default: 'stock Matrix homeservers with the hybrid handshake in Matrix''s crypto library, under the post-quantum program''s ruling: an interim, ML-KEM-768, no classical fallback (so our encrypted rooms are readable only by our clients), server key backup off, an audit before any post-quantum claim, MLS as the exit, reopened 2027-06-30. If the handshake cannot be contained in that library, build our own hub (stations R3 to R8 as written). No AT Protocol in the first version; D17 and D18 then apply only to the build path'
owner_rulings:
  - 'on': '2026-12-10'
    decision: 'D15: the Mike repository may be changed'
    said: 'yes on 1 and 3. for 2: name, defer rename'
    read_as: 'the interface asked three things: (1) leave to change the Mike repository, (2) the name, (3) whether Matrix plus our own handshake is still the direction. "yes on 1" is leave to change the Mike repository for this work, under that repository''s own rules. Station R2 no longer waits on it. The owner had said just before: "basically, i dont want to do work on choir proper right now... but on mike".'
  - 'on': '2026-12-10'
    decision: 'D24: stock Matrix homeservers with our own hybrid handshake is the direction'
    said: 'yes on 1 and 3. for 2: name, defer rename'
    read_as: '"yes on 3" confirms D24''s default as the direction. It is not read as lifting the post-quantum program''s conditions (an interim, no classical fallback, an audit before any post-quantum claim, MLS as the exit), nor as a ruling on D1, D2, D12 or D17, which keep their defaults.'
  - 'on': '2026-12-10'
    decision: 'D5: the rename is deferred'
    said: 'yes on 1 and 3. for 2: name, defer rename'
    read_as: 'no rename now ("ok, no rename now", the same exchange). D5''s default stands: no store record, bundle identifier, application id, associated domain or push topic is made until the owner sets the name, and protocol labels stay name-neutral.'
now:
  status: working
  slice: R0 landed on main on 2026-12-10 (the report, the sketch, the handshake specification and this draft); the work moves to the Mike repository, which holds a handoff page
  source_ref: origin/main 9534fa118
  deploy_identity: unknown
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: CP-1
    calibration_claim: 20261209T0122Z-mls-pq-ciphersuites-approved-by-the-iesg
    claim: a standard group protocol with a hybrid post-quantum suite, federated by one hub per room, with agents kept out of people's rooms and their work shown as embeds people post, gives an organisation one app for talk and agent work without making rooms a way round the record rule; the first part rests on the post-quantum suites becoming a registered standard
    test: the IESG state of the suites draft by the settle-by time; then station R3's measurement on four runtimes
    edge: missing_oracle
    delta_o: station R3, one post-quantum group formed across a browser, two phones and a Go process
    scope_if_supported: that the standard is settling; not that an engine exists for our runtimes, nor that people want chat inside the agent app
    status: proposed
    evidence_refs: []
  decision:
    what: research and design only; stock Matrix homeservers as the room layer with room keys carried by a hybrid handshake of our own in Matrix's crypto library, as an interim under the post-quantum program's ruling; if that cannot be contained, else a federated protocol of our own with one hub per room; human-only rooms on a plain messaging protocol, private agent threads, embeds as links to versioned artifacts, and shared computers with leased handles instead of a shared agent; the home program first run by us twice and later a service VM
    kind: purpose
    status: proposal
    evidence_ref: docs/research/chat-protocol-2026-12-09/README.md
    owner_ratification_ref: none yet
  belief:
    believed_state: the shape is sound on paper and most of its parts are unbuilt on both sides; human-only rooms keep the messaging protocol plain and the room readable and leave no way round the record rule through a room; the model is untried by anyone found, and shared computers are its least grounded part
    main_uncertainty: whether one engine carries a post-quantum group on every runtime, and whether people will attend to an agent's embeds when they would not attend to its text, which is a guess about why two larger makers withdrew chat with an agent in it
    next_observation: the owner's ruling on D24, knowing that its default makes our encrypted rooms an island; the post-quantum program's second review of the handshake specification (docs/design/hybrid-olm-handshake-spec-2026-12-09.md); then the owner's rulings on D1, D2, D12, D17 and D5, then the IESG's action on the suites draft
  blocker_or_risk: every station after R0 needs an owner act (a ruling, a name, a lawyer, leave to change the Mike repository); the identity work is red and comes before any room
  next_action: 'in the Mike repository, under its rules: station R2 (the sender''s connectors out of shared turns), then R2a, the deciding experiment in the SDK''s crypto layer; D1, D2, D12 and D17 keep their defaults until the owner rules; this file is still a draft and has not been reviewed'
---

# Rooms in the chat-agent app, as a protocol Choir computers also speak (draft)

Standing: undecided | kind: wanted | settled-by: nothing

A draft for the owner to place and correct. It is not on the campaign's now
card. The research behind every line is
[the report](../research/chat-protocol-2026-12-09/README.md); the shape is
drawn in [the design sketch](../design/room-protocol-sketch-2026-12-09.md);
the owner's words are in
[the direction file](../design/owner-direction-chat-protocol-2026-12-09.md).

The owner's order is group chat with hybrid post-quantum encryption, then
the rename and the App Store, then the workstation becoming a Choir
computer; and, since the first report, a federated protocol with agents
kept out of people's rooms and with their work shown as embeds. The stations follow it. Two can start without
a ruling on the shape: taking the sender's connectors out of today's
shared turns (R2, which needs only leave to change the Mike repository)
and the engine spike on paper (R3). The largest unknown is whether to build the room layer at all (D24,
settled by R2a); if we build, it is R3. The work
that cannot be hurried is identity (R5): every room rests on keys that
neither system has today. The store submission (R11) puts no agent on the wire;
shared computers (R12) come after it and wait on the owner's verdict on
the cross-computer desk protocol.

This mission depends on the post-quantum program for its cryptography and
chooses none of it.
