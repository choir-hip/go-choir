---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-09 (docs/design/owner-direction-postquantum-and-direct-messages-2026-12-09.md): "we need to upgrade encryption of everything to post-quantum. see the news from the last week on this. i think we should use a hybrid system? but idk what libraries we should use for this and how. what decisions to be made." The words authorise research and design. They do not authorise a build, an install, a key change, a configuration change on any host or any spending; each station after Q0 waits for the owner.'
review:
  reviewer: none (drafted by the research lead; not reviewed)
  frozen_ref: none
  verdict: none
  evidence_ref: none
start:
  captured_at: 2026-12-09T01:20Z
  source:
    canonical_ref: origin/main 9534fa118
    deploy_identity: unknown (not read; this program has changed nothing deployed)
  what_is_true_now:
    - 'Research only has been done: docs/research/postquantum-2026-12-09/README.md and its eight appendices, read from primary sources and from the code on 2026-12-09. Nothing was built, installed, deployed or changed on a host.'
    - 'Observed by the lead on 2026-12-09 with read-only commands: SSH from the developer Mac to both servers negotiates the hybrid key exchange mlkem768x25519-sha256; the public edge negotiates X25519MLKEM768 when a client offers it and still accepts a client offering only X25519; the edge certificate key is P-256 and the certificate-authority keys above it are P-384; the response headers show Caddy and no Cloudflare.'
    - 'Our Go services build no tls.Config and set no curve list, so at the pinned Go 1.26 every outbound TLS call offers the hybrid group. What each provider answers has not been observed.'
    - 'The WireGuard tunnel between the two servers has no preshared key; it has been up since 2026-12-05 and its configuration carries database replication and the relay (appendix B1).'
    - 'The custodian key escrow wraps each computer''s data key under a long-lived host X25519 key; realization key delivery uses the same construction (appendix B2).'
    - 'Every signature of our own is Ed25519 and no signed or sealed format of ours carries an algorithm identifier. Receipts have a version field that must equal 1 and a signer list inside the signed digest. One service''s signing seed is also used as an HMAC key (appendix B2).'
    - 'The tape is a SHA-256 hash chain, so one signature over a head commits to every earlier event. Guest and package releases are content-addressed and not signed by us.'
    - 'There is no post-quantum primitive in our own code, in go.mod or in the phone app. ML-KEM and hybrid HPKE are in the standard library at our pin; ML-DSA is in Go 1.27, which we do not pin.'
    - 'The news: an NSA advisory of 2026-12-02 (relayed) and a joint statement by two AI labs of 2026-12-05 (verified) that name no algorithm; the reading that 256-bit elliptic curves are weakened classically is unconfirmed (appendix A).'
    - 'Unknown: which key exchange each model provider answers; the SSH client on the CI runner; whether replication runs over the tunnel today; how much traffic was ever recorded; where Mike''s TLS ends; production key ages.'
  worktrees:
    - path: the primary checkout
      status: unknown
      class: user_wip
      owner: the owner
      touch: forbidden
      recovery: leave in place
    - path: .lane/trees/pq-research
      status: clean
      class: goal_candidate
      owner: the research lead of the session of 2026-12-09
      touch: goal_owned
      recovery: lane rm pq-research after it lands
    - path: every other lane under .lane/trees
      status: unknown
      class: other_agent_wip
      owner: other agents and the leads of other sessions
      touch: forbidden
      recovery: leave in place
finish:
  deliver: Every key exchange on a network path we configure is hybrid post-quantum and refuses or measures the classical one; everything Choir signs or seals itself names its algorithm and is protected by a post-quantum algorithm beside the classical one; the tape's history is anchored by post-quantum signatures; and the things that belong to vendors are a named list re-read each month.
  artifact: 'a rerunnable probe and its recorded outputs; the seam''s preshared key in place; version 2 of our signed and sealed formats with algorithm identifiers; the escrow wrap on hybrid HPKE; a post-quantum anchor record on the tape; the vendor watch list in the reference page; settled calibration claims for each landing.'
  acceptance:
    - action: an agent other than the probe's author runs the probe against staging and both servers
      proves: the negotiated key exchange at the edge, on each server's SSH, on the seam and to each provider endpoint is what the report says, or is not
      evidence_class: a rerunnable script's output, recorded under docs/evidence
    - action: on the drill account only, record the seam, then show a handshake without the preshared key is refused and replication and the relay still run with it
      proves: the seam's key exchange no longer rests on a curve alone
      evidence_class: deployed proof on staging
    - action: on the drill account only, re-wrap the data key under the hybrid wrap, restore the computer from the new wrap, and show the old wrap version is no longer written
      proves: the escrow is hybrid and recovery still works
      evidence_class: deployed proof on staging
    - action: a verifier that knows only the post-quantum keys checks an anchor over the drill computer's tape head and a tampered copy
      proves: history is committed under a post-quantum signature and tampering is caught
      evidence_class: a rerunnable Go test on a real exported tape, plus a deployed anchor record
    - action: an old guest release and a new one each verify receipts written by the new signer during the ring walk
      proves: algorithm identifiers arrived verifier first and no computer was cut off
      evidence_class: the ring walk's own guards and a deployed proof on the drill computer
  rollback: 'research and docs: revert the commit. Each later station carries its own: the preshared key is removed from both ends in one planned step; a certificate key type and an sshd list are one-line reverts with a second session held open; a format version is additive and verifiers keep reading version 1; the escrow keeps the old wrap until a restore from the new one has been seen.'
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'the share of what Choir exchanges, signs and seals that would still hold if 256-bit elliptic curves failed tomorrow, measured by the probe and by a count of formats with an algorithm identifier and a post-quantum signer, at a size cost we can state.'
  goodharting_would_be: 'calling a transport post-quantum because the library offers it without seeing what was negotiated; adding a post-quantum signature a verifier does not require, so it can be stripped; a dual signature on every record that multiplies the receipt table while history stays unanchored; a third-party library adopted to tick a box before the standard library has the algorithm; "everything is post-quantum" said while the certificate, passkeys and DKIM are classical; a migration that locks out a computer or a deploy key and is called secure.'
homotopy:
  realism_axis: 'from what a library offers to what a handshake negotiated; from the drill computer to the owner''s computers to the paper; from new records to history already signed; from our own formats to the ones vendors hold.'
boundaries:
  mutation_class: green for research and docs; yellow for the probe; orange for the certificate key type, the sshd key exchange list, the Go toolchain and SSH keys; red for the seam tunnel, key roles, signed and sealed formats, the escrow, tape anchors, the trust root and release signatures. No black; rotating every computer's data key would be black and is excluded.
  authority_sources:
    - the owner's words of 2026-12-09 in docs/design/owner-direction-postquantum-and-direct-messages-2026-12-09.md
    - CLAUDE.md (no switches; the reference-page rule; precommit, then score; adversarial drills on the drill account only; never edit tracked files on a host)
    - docs/choir-doctrine.md and docs/computer-ontology.md (signed receipts, content-addressed artifacts, one custodian per data kind)
    - docs/reference/POST-QUANTUM.md (the rules for these dependencies)
  must_preserve:
    - No host is changed, no key made or rotated and nothing installed without the owner's ruling for that station.
    - Hybrid, never a post-quantum algorithm alone, wherever we choose the algorithm; the standard library before any third-party cryptography; no cgo.
    - A verifier learns a new format before any signer writes it; no computer on an older release is cut off.
    - No off-by-default setting: a new format or key exchange ships on. Refusing a classical peer is a correctness refusal, decided by the owner per surface.
    - Old receipts are never edited; history is protected by new records over old heads.
    - The paper is production; proofs and drills run on the drill account.
    - No secret, key, host name or address in the repository.
  excluded:
    - rotating every computer's data key and re-sealing its data
    - disk encryption at rest (recorded as a finding; not a post-quantum question)
    - the chat protocol's design (the chat program; this program supplies appendix M)
    - any third-party cryptographic library while the standard library can do the job
    - any change to the campaign's now card (the interface and the owner place this mission)
  protected_surfaces:
    - tape and evidence (receipts, anchors, format versions)
    - auth and session (the access token, owner acts, credentials derived from a signing seed)
    - vmctl and deploy routing (the seam tunnel, site instructions, forwards)
    - checkpoint and route projection (the escrow and key delivery)
stations:
  - id: Q0
    name: the research report
    scope: the report and eight appendices, the reference page, the owner's direction file, this draft, one calibration claim
    class: green
    review: none
    depends_on: []
    carrier: lane pq-research
    status: working
  - id: Q1
    name: the owner's decisions
    scope: 'the owner rules on D1 to D14, at least D1 to D4. Target: 2026-12-12.'
    class: green (records of rulings)
    review: none
    depends_on: [Q0]
    carrier: none yet
    status: pending
  - id: Q2
    name: the probe
    scope: 'a rerunnable script that reads the negotiated key exchange at the edge, on each server''s SSH, to each configured provider endpoint from a Go 1.26 client, and whether the seam has a preshared key; run by an agent other than its author; output kept under docs/evidence (step E1). Target: 2026-12-16.'
    class: yellow
    review: none
    depends_on: []
    carrier: none yet
    status: pending
  - id: Q3
    name: the seam's preshared key
    scope: 'a 256-bit preshared key on the tunnel between the two servers, provisioned over SSH by an owner act, both ends in one planned step, with a rotation schedule (step E2). Target: 2026-12-19.'
    class: red (the seam carries tape appends and moves)
    review: two seats
    depends_on: [Q1, Q2]
    carrier: none yet
    status: pending
  - id: Q4
    name: the edge key and the SSH key exchange list
    scope: 'the edge certificate key to P-384; sshd accepting only hybrid key exchange after Q2 shows what the CI runner offers (steps E3, E4). Target: 2026-12-23.'
    class: orange
    review: one seat
    depends_on: [Q1, Q2]
    carrier: none yet
    status: pending
  - id: Q5
    name: Go 1.27
    scope: 'the toolchain bump as its own change, the whole suite on CI, the two reported issues about ML-DSA in TLS read first (step E5). Target: 2027-01-09.'
    class: orange
    review: one seat
    depends_on: [Q1]
    carrier: none yet
    status: pending
  - id: Q6
    name: key roles and algorithm identifiers
    scope: 'each key has one role (the signing seed stops being an HMAC key); version 2 of receipts, bearers, envelopes, seam signatures, the manifest attestation and the escrow wrap, each naming its algorithms; verifiers first, then the ring walk, then signers (steps E7, E8). A design note and a failure list before any code. Target: 2027-01-23.'
    class: red (tape and evidence; auth and session)
    review: two seats
    depends_on: [Q1]
    carrier: none yet
    status: pending
  - id: Q7
    name: the hybrid escrow
    scope: 'the escrow wrap and realization delivery on hybrid HPKE from the standard library; stored wraps re-wrapped; the host escrow key rotated; proved by a restore on the drill account (step E9). Target: 2027-01-30.'
    class: red
    review: two seats
    depends_on: [Q6]
    carrier: none yet
    status: pending
  - id: Q8
    name: post-quantum anchors on the tape
    scope: 'a periodic anchor record over the tape''s head signed with Ed25519, ML-DSA and a hash-based signature; a second holder (the witness machine, when it exists); a verifier that checks history from anchors alone (step E10). Needs the choice of a hash-based signature library, which the standard library lacks. Target: 2027-02-27.'
    class: red (tape and evidence)
    review: two seats
    depends_on: [Q5, Q6]
    carrier: none yet
    status: pending
  - id: Q9
    name: dual signatures on the live seams, the trust root and SSH keys
    scope: 'Ed25519 with ML-DSA, both required, on relay, forward, instruction, owner acts and the access token; a post-quantum key in the compiled-in trust root under the overlap policy; hybrid SSH host and user keys once both servers run OpenSSH 10.6 or later (steps E6, E11, E12). Target: 2027-03-31.'
    class: red
    review: two seats
    depends_on: [Q5, Q6]
    carrier: none yet
    status: pending
  - id: Q10
    name: signed releases
    scope: 'a release manifest signature for guest and package releases, born with three algorithms (step E13). New design. Target: after Q8.'
    class: red
    review: two seats
    depends_on: [Q8]
    carrier: none yet
    status: pending
  - id: Q11
    name: the vendor watch
    scope: 'the list in docs/reference/POST-QUANTUM.md of what vendors hold (the public certificate type, passkeys, DKIM, provider endpoints, the phone''s OS, the Nix cache, GitHub), re-read on the first of each month, with the news of appendix A; settles the claim on what the weakness is.'
    class: green
    review: none
    depends_on: [Q0]
    carrier: none yet
    status: pending
  - id: Q12
    name: Mike
    scope: 'the probe run against Mike''s transport; its export manifest signature given a second algorithm once Q6''s formats exist. The chat is the chat program''s.'
    class: orange
    review: one seat
    depends_on: [Q2, Q6]
    carrier: none yet
    status: pending
decisions_for_the_owner:
  - id: D1
    question: Which threat do we plan for, a future quantum computer or also the unconfirmed classical weakening of 256-bit curves?
    why: under the first, signatures can wait years; under the second they are urgent now
    options: the quantum computer only; the classical weakening as if true; both, ordered so nothing is wasted
    default: both; key exchange first, our own signatures not deferred; the news re-read monthly
  - id: D2
    question: Hybrid, pure post-quantum, or wait?
    why: the owner asked; every protocol we use ships hybrid first, and the NSA alone specifies pure
    options: hybrid; pure post-quantum; classical until vendors move
    default: hybrid wherever we choose the algorithm; two signatures both required; a hash-based third signature on long-lived roots, releases and anchors
  - id: D3
    question: Which strength?
    why: protocols ship ML-KEM-768; the NSA and the reviewers of the lattice papers say use the highest level
    options: 768 and ML-DSA-65 everywhere; the highest everywhere; split by lifetime
    default: split; transport takes what the protocol negotiates; rare long-lived things take the highest level; high-volume live signatures take ML-DSA-65; every format names its algorithm
  - id: D4
    question: A post-quantum signature on every record, or anchors over the tape's head?
    why: a dual signature is about 3.4 KB against 64 bytes and the receipt table is already about 28 GiB; an anchor also protects history already signed
    options: dual-sign every receipt; anchors; both
    default: anchors; per-record signatures gain an identifier and stay small
  - id: D5
    question: Where does ML-DSA come from?
    why: it is in Go 1.27 and not at our pin; the alternatives call themselves experimental or need cgo
    options: bump Go to 1.27; a standalone package with no tagged release; CIRCL; liboqs
    default: Go 1.27 as its own change; no third-party cryptography
  - id: D6
    question: How is the tunnel between the servers made post-quantum?
    why: it is the one recorded-traffic gap in our own configuration
    options: a static preshared key, rotated; Rosenpass; replace the tunnel
    default: a static preshared key now; Rosenpass not adopted (no third-party audit found)
  - id: D7
    question: Do we refuse classical-only peers?
    why: accepting them keeps a downgrade open; refusing them turns away old clients
    options: refuse on SSH and at the edge; SSH only; nowhere
    default: SSH yes, after the CI runner is checked; the edge no, and the share of classical handshakes is logged
  - id: D8
    question: Move the edge certificate key off P-256 now?
    why: it is the last 256-bit curve in our chain; one line
    options: now; wait for the new certificate type in 2027
    default: now
  - id: D9
    question: Raise the phone's minimum OS so its transport is post-quantum?
    why: the platforms' post-quantum TLS and primitives start at OS 26; our floor is iOS 18
    options: keep; raise for every app; raise for the chat app only
    default: raise for the chat app, keep for Autoradio and say so in its privacy text
  - id: D10
    question: After the escrow is hybrid, rotate every computer's data key?
    why: only that defeats a classical wrap already copied; it re-seals whole stores
    options: re-wrap and rotate the escrow key only; also rotate data keys
    default: re-wrap and rotate the escrow key only; data keys only on evidence a wrap left our hosts
  - id: D11
    question: Hybrid SSH host and user keys now or when the type is on by default on both servers?
    why: the type is experimental before OpenSSH 10.6 and keys made earlier must be made again
    options: now on the experimental type; at 10.6 on both
    default: at 10.6 on both, beside the Ed25519 keys, which go only after a deploy succeeds on the new ones
  - id: D12
    question: Do unsigned releases and unencrypted disks join this program?
    why: the inventory found both; neither is a quantum question
    options: both join; each is its own problem; leave them
    default: signed releases join (a new signature should be born hybrid); disk encryption is recorded as its own problem
  - id: D13
    question: When does Mike migrate?
    why: its formats are simpler and its chat is new design
    options: now with Choir; after Choir's formats settle; only the chat
    default: after Choir's formats settle; the probe covers its transport now
  - id: D14
    question: Which cryptography carries the chat? (decided in the chat program; the evidence is appendix M)
    why: no library covers a web view, Swift, Kotlin and pure Go with a post-quantum group suite; the suite is still a draft
    options: MLS with a hybrid suite and one Rust engine; Signal's library; a per-message hybrid HPKE design
    default: MLS with the hybrid suite, classical signatures until the post-quantum suites are registered; the cryptography inside the signed app; a lawyer on the export position before the App Store
owner_rulings: []
now:
  status: working
  slice: Q0 (the research report and this draft, in the lane, waiting on the landing queue)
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
    id: PQ-1
    calibration_claim: 20261209T0120Z-a-primary-source-names-elliptic-curves
    claim: the recorded-traffic exposure that is ours to close is two things (the seam tunnel and the escrow wrap), and everything else we exchange is already hybrid by the defaults of Go, OpenSSH and Caddy
    test: the probe of Q2, run by an agent other than its author, against staging, both servers and every configured provider endpoint
    edge: missing_oracle
    delta_o: the probe; today the edge and SSH were observed by hand and the outbound calls not at all
    scope_if_supported: key exchange on paths we configure, on the day probed; not signatures, not vendors, not traffic already recorded
    status: proposed
    evidence_refs: []
  decision:
    what: hybrid everywhere we choose; the standard library only; key exchange first, then our own formats with identifiers, then anchors over the tape; vendors watched
    kind: purpose
    status: proposal
    evidence_ref: docs/research/postquantum-2026-12-09/README.md
    owner_ratification_ref: none yet
  belief:
    believed_state: most transport is already hybrid for free; two things of ours are exposed to recording; every signature of ours is one classical algorithm with no way to name another
    main_uncertainty: whether 256-bit curves are weakened classically, and at what cost; nobody who knows has said
    next_observation: the owner's rulings on D1 to D4, then the probe's output
  blocker_or_risk: every station after Q2 changes a host, a key or a protected format and needs the owner's ruling; the December date for key exchange holds only if D1, D2 and D6 are ruled this week
  next_action: the interface and the owner decide where this mission sits and rule on D1 to D4
---

# Post-quantum cryptography for Choir and Mike (draft)

Standing: undecided | kind: wanted | settled-by: nothing

A draft for the owner to place and correct. It is not on the campaign's now
card. The research behind every line is
[the report](../research/postquantum-2026-12-09/README.md); the owner's
words are in
[the direction file](../design/owner-direction-postquantum-and-direct-messages-2026-12-09.md).

The order is by what an attacker can record today, then by what we sign,
then by what is someone else's. The two things that cannot be recovered
later are traffic recorded on the seam before Q3 and the weeks before the
owner's rulings (Q1). Everything else slips a week for a week.
