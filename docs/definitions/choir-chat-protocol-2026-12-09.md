---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-09 (docs/design/owner-direction-chat-protocol-2026-12-09.md): "enable mike to support dms between users ... we shouldnt aim to build it yet, but to research and design how such a group chat in the chat agent app would work ... we should make it a protocol that choir vms can also interact with"; and later that day: "by making the Mic app, the chat app, a group chat app, and with encrypted hybrid post-quantum encryption, then the onboarding for an organization is for everybody to use the chat app ... once we make Mic into a group chat, then we can put Mic onto the App Store". The words authorise research and design. They do not authorise building, an account, a store record, a name, a spend or any product change: each is a decision below.'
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
    - 'Research and a design sketch only: docs/research/chat-protocol-2026-12-09/README.md with seven appendices, docs/design/room-protocol-sketch-2026-12-09.md, docs/reference/MLS.md. Nothing was built, installed, signed up for or deployed.'
    - 'The chat app (the Mike repository, read at its head of 2026-10-31) has shared threads: grants by email, an author on each message, one agent turn at a time per thread. Every message summons the agent, the sender''s connectors are loaded into a shared turn, and code runs in the thread starter''s workstation with a wait of up to ten minutes for approval (appendix B, code read).'
    - 'Neither repository has a messaging key for a person or a device, a handle, a directory, push notifications, report or block. The two account systems are unrelated in code (appendices E, C, G).'
    - 'The chat app''s phone client is a shell that loads the hosted site at each launch; its own documents say no public store track is planned (appendix G).'
    - 'Inside one Choir computer the reducer refuses a request without a probability and a settlement. Across computers the desk protocol is a draft of 2026-12-08 with standing undecided; no code sends a record from one computer to another. The nearest built thing is a computer pulling op-ed notices from the platform (appendix D).'
    - 'The service VM contract and supervisor are built and a probe is deployed. A service accepts nothing inbound, its backed-up disk kind is refused, it has no secrets and every boot is cold (appendix C).'
    - 'The MLS post-quantum cipher suites are an IETF draft in IESG evaluation, not registered at IANA; no production use and no one library for web, iPhone, Android and Go was found (appendix A1; the post-quantum program''s appendix M).'
    - 'ChatGPT group chats have been retiring since 2026-07-09 and consumer Copilot group chat was retired 2026-08-18; neither vendor gives a reason (appendix A2).'
    - 'Unknown: why those were retired; whether one engine can run a post-quantum group on all four runtimes; per-message cost on our substrates; whether a computer''s snapshots hold its signer keys; what a lawyer will say on export and on retention; the name.'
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
  deliver: People in one organisation talk to each other, one to one and in groups, in the renamed chat app from the App Store, in rooms whose text only the members' devices and the agents they knowingly added can read; each person can summon their own agent into a room and sees what it read and who paid; and a Choir computer's agent can be a member of the same room under the same protocol.
  artifact: 'the room protocol written down with test vectors in this repository; a delivery service that holds only ciphertext; identity documents, device keys and agent delegations; the chat client and its encryption inside the signed app; the safety minimum the stores require; a store listing; and, after it, a rooms desk in the Choir computer.'
  acceptance:
    - action: two people on two phones in one organisation exchange messages on staging while a third party reads the delivery service's store
      proves: the service holds no plaintext, and the room's order and delivery hold across a reconnect
      evidence_class: deployed proof with a rerunnable script, on the drill accounts
    - action: a person adds their agent to a room, mentions it, and reads its reply, its receipt and its payer; another agent's message in the room is then shown to cause no turn
      proves: the summon rules and the no-agent-caused-turn rule hold in the runtime
      evidence_class: deployed proof
    - action: a chat envelope addressed to a desk and a record envelope with no forecast are both posted to the delivery path
      proves: the wire keeps the two families apart
      evidence_class: a rerunnable test against the written test vectors
    - action: one post-quantum group is formed between a browser, an iPhone, an Android phone and a Go process, and survives an add, a remove and a lost commit
      proves: one engine or a stated pair of engines carries the suite on every runtime
      evidence_class: measurement recorded under docs/evidence
    - action: the delivery service's host is stopped without warning during a group-key change and promoted on the follower
      proves: members end in one epoch, or rejoin, with no message silently lost
      evidence_class: a drill on the drill accounts only
    - action: App Review accepts the build with its export answers, privacy label and two demo accounts
      proves: the app is a messaging app by the store's own rules
      evidence_class: the store's verdict
    - action: a Choir computer's agent is added to a room by its owner, reads one thread under the rooms desk's lease, and answers a mention with a forecast its summoner settles
      proves: a Choir computer speaks the protocol with no change to it
      evidence_class: deployed proof on the drill computer
  rollback: 'research and docs: revert the commit. Each later station carries its own: a protocol document is reverted; a service is stopped and its store removed; a room type is not offered; nothing here migrates existing chats.'
  landing:
    required: true
    environment: staging, then the phones, then the store
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'the gap between an organisation''s people talking in one product and working with agents in another, closed in one app, with a true statement in every room of who can read it.'
  goodharting_would_be: 'calling a room end-to-end encrypted while a server-hosted agent or a server-delivered client can read it; a demo between two browser tabs called proof for phones; a classical suite shipped under a post-quantum label; report and block buttons that reach nobody; agents that fill rooms so the app looks alive; a Choir computer joined as a bot on an API key and called a participant in the protocol; a forecast on an agent''s reply that nothing ever settles.'
homotopy:
  realism_axis: 'from a written envelope to test vectors, from two processes on one machine to two phones, from a classical suite in the spike to the hybrid suite that ships, from people only to people with agents, from one organisation at one home to guests and then two homes, from the chat app''s workstation to a Choir computer to a person''s own machine.'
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
    - Work between desks crosses only as a record. A room is never a desk's inbox, and no agent's message causes an agent's turn.
    - No room is described as private from a party that can read it. A room with an agent says who runs the agent.
    - No silent reader. An organisation's archive, if any, is a visible member of the room.
    - An agent never holds its owner's keys.
    - Chat messages are not tape events, and group-key state is outside a computer's restore set.
    - Protocol labels and stored key contexts never contain a product name.
    - The Mike repository is read only for this program until the owner says otherwise.
  excluded:
    - building anything before the owner rules on D1 to D5
    - choosing algorithms or libraries (the post-quantum program's)
    - proposing a name
    - federation between homes, contact from strangers, calls, public rooms
    - any change to the campaign's now card (the interface and the owner place this mission)
  protected_surfaces:
    - auth and session (identity keys, devices, delegations, sign-in for the store)
    - tape and evidence (what a computer records about a room; records and their cards)
    - vmctl and the service VM contract (an inbound route, a kept disk, a secrets drive)
    - gateway and provider calls (an agent's turn in a room; who pays)
    - the proxy (a public, long-lived route)
stations:
  - id: R0
    name: the research report and the sketch
    scope: the report and seven appendices, the design sketch, the MLS reference page, the owner's direction file, this draft
    class: green
    review: none
    depends_on: []
    carrier: lane chat-protocol-research
    status: working
  - id: R1
    name: the owner's rulings, the name and the lawyer
    scope: 'the owner rules on D1 to D5 first, then the rest; chooses the name before any store record; a lawyer reads the export position and the retention position.'
    class: green (records of rulings)
    review: none
    depends_on: [R0]
    carrier: none yet
    status: pending
  - id: R2
    name: make today's shared thread safe
    scope: 'in the chat app: the sender''s connectors out of shared turns, summon by mention only, a person''s message accepted while an agent runs, membership by consent instead of a grant by email. Needs no ruling beyond leave to change the Mike repository.'
    class: orange (in the Mike repository, under its own rules)
    review: one seat
    depends_on: []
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
    scope: 'the envelope, the two families, the delivery service''s refusals, the summon rules, the agent block and the record card, with test vectors; reviewed by attack on sections 4, 6 and 8 of the sketch.'
    class: green, then yellow for the vectors
    review: two seats on the document, since every later station rests on it
    depends_on: [R1, R3]
    carrier: none yet
    status: pending
  - id: R5
    name: identity
    scope: 'a person''s identity key made on the device, devices as first-class, identity documents signed by the home and chained, agent delegations, the key-change warning.'
    class: red
    review: two seats
    depends_on: [R4]
    carrier: none yet
    status: pending
  - id: R6
    name: the delivery service, human-only rooms, the bundled client and push
    scope: 'the service as a separable module with its own store; direct messages and groups between people; the chat client and its encryption inside the signed app; content-free push with on-device decryption; the failover drill.'
    class: red
    review: two seats
    depends_on: [R5]
    carrier: none yet
    status: pending
  - id: R7
    name: the safety minimum
    scope: 'report on a message, a person and an agent''s output, reaching a named person; block; mute; leave; remove; terms; a privacy policy; consent before room text reaches a model provider; a true deletion statement.'
    class: orange
    review: one seat
    depends_on: [R6]
    carrier: none yet
    status: pending
  - id: R8
    name: the agent as a member
    scope: 'adding an agent with its delegation; summon by a person''s mention only; the receipt; the payer; the room header that says who can read; no private memory, chats or connectors brought in without an approval for that read.'
    class: red
    review: two seats
    depends_on: [R6]
    carrier: none yet
    status: pending
  - id: R9
    name: the organisation flow
    scope: 'invitation by link, the first room, the organisation''s agent and its spending cap as an admin''s recorded act, offboarding in one act.'
    class: orange
    review: one seat
    depends_on: [R7, R8]
    carrier: none yet
    status: pending
  - id: R10
    name: the store submission
    scope: 'the renamed app with its permanent identifiers, export answers, privacy label, age rating, review notes and two demo accounts. The owner''s act.'
    class: green (records)
    review: none
    depends_on: [R9]
    carrier: none yet
    status: pending
  - id: R11
    name: a Choir computer in a room
    scope: 'a rooms desk as custodian, reading by lease, the computer identity key, the forecast-carrying verb for a desk''s reply, record cards; then the delivery service as a service VM once the contract can carry it.'
    class: red
    review: two seats
    depends_on: [R8]
    carrier: none yet
    status: pending
decisions_for_the_owner:
  - id: D1
    question: How does chat relate to the precommitment record protocol?
    why: it is the question the owner asked, and it decides whether a room can become a way round the rule that desks talk only through records
    options: one protocol with chat as an untyped record kind; two families on one envelope, identity and delivery discipline; fully separate
    default: two families on one envelope; a chat envelope can never be addressed to a desk, a record can never be sent without a forecast, and no agent's message causes an agent's turn
  - id: D2
    question: What is encrypted in the first store version, and what is said about rooms with an agent?
    why: an agent must read plaintext, and in the chat app today the agent runs on the server; the claim must be true
    options: one encrypted room type with the agent as a visible key-holding member and a header saying who can read; encrypted rooms for people only plus a separate readable room type for agents; readable rooms first and encryption later
    default: one encrypted room type; the agent is a visible member; the words "end-to-end" are never used for a room with a hosted agent without naming who runs it. Migrating readable rooms to encrypted ones later is the costly path
  - id: D3
    question: Where does the delivery service first run?
    why: the owner asked whether a chat server should be another service VM; the contract cannot carry one today
    options: a separable module inside the chat app's backend, moving to a service VM later; a service VM first, after five red contract changes; a host service on the Choir platform beside mail
    default: a separable module inside the chat app's backend with its own store and a protocol owned by this repository; a service VM when the contract has an inbound route, a kept disk, secrets, outbound reach and a drain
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
    question: Who may add and summon an agent in a room, and who pays for its turn?
    why: it decides cost, noise and whose private world can leak into a room
    options: each person adds and summons only their own agent and its owner pays; anyone may summon any agent in the room; one shared agent per room paid by the room's owner or the organisation
    default: each person their own agent, the owner pays and is named on every reply; an organisation's agent is owned and paid for by the organisation under a cap an admin records; summoning someone else's agent needs that owner's standing grant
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
    question: Which home does a person who installs from the store belong to?
    why: the chat app is deployed per firm today and its documents plan no public store track; a store app and its reviewer need somewhere to sign in
    options: one hosted home run by us, with self-hosted homes continuing; self-hosted only, with a screen to enter the organisation's server; both from the start
    default: one hosted home run by us for the store version; a room lives at one home; two homes meet later
  - id: D13
    question: How is the app paid for in the store version?
    why: an individual plan bought in the app must use in-app purchase; seats sold directly to organisations are the exception; the chat app has no billing code
    options: organisations pay on the web and members sign in; individuals buy in the app as well
    default: organisations pay on the web only; no purchase and no call to purchase inside the app
  - id: D14
    question: Does a Choir desk's reply in a room carry a forecast from the start?
    why: the owner said every message must be a learning signal; a reply's forecast is settled by the person who summoned it, which is a prompt teacher but may rarely fire
    options: required for Choir desks and optional for the chat app's agent; optional for both until measured; never
    default: required for Choir desks through the reducer, as a Cast is today; the chat app's agent carries the receipt only until it has the means
  - id: D15
    question: May the Mike repository be changed for station R2 now?
    why: three faults in today's shared threads leak private context or block use, and fixing them needs no protocol
    options: now; after the rulings on D1 to D5; with the rest
    default: not by this program; R2 waits for the owner's word, since the repository is read only here
  - id: D16
    question: Who may wake a sleeping computer with a mention?
    why: a wake costs memory and a model call; the cross-computer draft asks the same question
    options: its owner only; members of its organisation by the organisation's rule; anyone in the room
    default: its owner only; a stranger's mention never wakes a computer
owner_rulings: []
now:
  status: working
  slice: R0 (the research report, the sketch and this draft, in the lane, waiting on the landing queue)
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
    claim: a standard group protocol with a hybrid post-quantum suite, with agents as visible members and records kept as a separate family, gives an organisation one app for talk and agent work without making rooms a way round the record rule; the first part rests on the post-quantum suites becoming a registered standard
    test: the IESG state of the suites draft by the settle-by time; then station R3's measurement on four runtimes
    edge: missing_oracle
    delta_o: station R3, one post-quantum group formed across a browser, two phones and a Go process
    scope_if_supported: that the standard is settling; not that an engine exists for our runtimes, nor that people want chat inside the agent app
    status: proposed
    evidence_refs: []
  decision:
    what: research and design only; one encrypted room type with agents as visible members; two message families on one envelope; the delivery service first inside the chat app's backend and later a service VM
    kind: purpose
    status: proposal
    evidence_ref: docs/research/chat-protocol-2026-12-09/README.md
    owner_ratification_ref: none yet
  belief:
    believed_state: the shape is sound on paper and most of its parts are unbuilt on both sides; the chat app already has a room in embryo; the record rule can be kept at the wire and in our own runtimes and nowhere else
    main_uncertainty: whether one engine carries a post-quantum group on every runtime, and whether people want chat inside the agent app when two larger makers withdrew it
    next_observation: the owner's rulings on D1 to D5, then the IESG's action on the suites draft
  blocker_or_risk: every station after R0 needs an owner act (a ruling, a name, a lawyer, leave to change the Mike repository); the identity work is red and comes before any room
  next_action: the interface and the owner decide where this mission sits and rule on D1 to D5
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
computer. The stations follow it. Two can start without a ruling on the
shape: making today's shared thread safe (R2, which needs only leave to
change the Mike repository) and the engine spike on paper (R3). The
largest unknown is R3. The work that cannot be hurried is identity (R5):
every room rests on keys that neither system has today.

This mission depends on the post-quantum program for its cryptography and
chooses none of it.
