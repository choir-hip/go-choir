---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-08 (docs/design/owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md): "I think the point is that between those three servers, we should be able to be resilient to downtime and, durable with respect to user data"; "I wonder if the concept of home can just be gotten rid of entirely or really minimized. Because the point is definitely not to be like moving the tape back and forth between machines, per se"; "another idea is that maybe we dont need a full third server, but a micro aws box for routing plus s3 for cold storage???"; "This seems like a workable architecture"; "this is kind of a solved problem. There''s multiple established open source methods for replicating SQLite."'
review:
  reviewer: none (drafted; it is reviewed before it authorises red work beyond what the owner's own words already cover)
  frozen_ref: none
  verdict: none
  evidence_ref: none
start:
  captured_at: 2026-12-08T04:50Z
  source:
    canonical_ref: origin/main ae96e596f
    deploy_identity: the paper's guest on 2a7d6aadf (read 2026-12-08 04:26Z); home's and the site's host services unknown
  what_is_true_now:
    - 'Two servers run computers: Node B is home (sign-in, the proxy, the tape, PostgreSQL, the model gateway, mail) and Node A is a site. If Node B is lost everything stops. Nothing fails over by itself.'
    - 'On main: the page a signed-in person gets when their computer is down (cd6537810) and the streaming snapshot (2a7d6aadf). Under 2a7d6aadf the paper took its first snapshot since 2026-11-26 at 04:42Z on 2026-12-08: 87.9 GB of store in 11 minutes 15 seconds, 20,968 chunks of which 17,918 were uploaded, and it kept publishing while the capture ran.'
    - 'In lanes, reviewed and not landed: site-cut-ac (a site ends a start that was cut, so the computer comes back with no operator; claim 20261208T0445Z, open), snapshot-alarm (an alarm on how current each computer''s snapshot is, and a fix to the alert sweep), notice-behind (the public page really renders behind the notice).'
    - 'Approved by the owner and in place: a private, versioned S3 bucket whose server key can delete objects but not old versions (kept 30 days); an identity for the servers that reaches that bucket only; a restic repository initialised in it, its password held by the owner and on the servers; a small NixOS machine rented outside both servers as the witness, bare.'
    - 'Node A had no restic when the owner ruled the servers alike. Whether any backup has yet been written to the S3 repository: unknown.'
    - 'Measured on 2026-12-08, Litestream 0.5.19 against our store settings (one writer, WAL, synchronous FULL, 300 transactions a second, a 4.56 GiB database, a file replica): a clean stop leaves an identical replica; a hard kill of writer and replicator loses 0 to about 350 transactions, about 1.2 seconds, with no gaps; each explicit TRUNCATE or RESTART checkpoint of ours stalled the writer for the full 30 second busy timeout beside it, and the store issues such checkpoints in four places; the first snapshot stages a full compressed copy on local disk, so it does not fit the paper''s store on the paper''s volume.'
    - 'No established tool found gives a synchronous acknowledgement while the application keeps opening its own SQLite file (survey of 2026-12-07 and 08: Litestream is asynchronous, LiteFS''s synchronous mode is only planned, rqlite and dqlite replace the file with a server or a C library).'
    - 'Retired by the owner''s direction and removed from main by station R1 (lane r1-remove-shipping, not yet pushed when this was written): the subvolume shipping code (internal/stateship, cmd/stateship), the handoff file and switch model (internal/handoff, internal/homeswitch, cmd/choir-handoff) and their gates; no host imported them. In lanes and retired: the state-move program (lane state-move) and the site form for the planned switch of home (branch home-role-site-form). The planned switch of home was never run.'
    - The design is docs/design/hosts-as-peers-2026-12-08.md, revision 3, Standing undecided. It still names a third server and a hand-built log for sign-in and mail; the owner's later words replace both.
    - 'Tape segments on home, measured 2026-12-08: 141.6 GiB, the paper 114.7 of them. Capture bodies 53.2 GiB and content objects 52.7 GiB are pools keyed by content hash.'
    - 'Unknown: the round trip between the two servers; how many places in the sign-in and mail code commit a transaction; whether Litestream holds beside a computer''s store under real desk load; the witness''s size and what it costs a month; which of the multi-host mission''s lanes in motion on 2026-12-07 (train 3, the paper''s publication probe) have since landed.'
  worktrees:
    - path: the primary checkout
      status: unknown
      class: user_wip
      owner: the owner
      touch: forbidden
      recovery: leave in place
    - path: .lane/trees/next-stage-goals
      status: clean
      class: goal_candidate
      owner: the author of this file
      touch: goal_owned
      recovery: lane rm next-stage-goals after it lands
    - path: .lane/trees/site-cut-ac, .lane/trees/snapshot-alarm, .lane/trees/notice-behind
      status: clean
      class: goal_candidate
      owner: the lead of the session of 2026-12-08
      touch: read_only
      recovery: each lands through scripts/land or is dropped by its own decision
    - path: lane state-move and branch home-role-site-form
      status: unknown
      class: goal_candidate
      owner: the lead of the session of 2026-12-07
      touch: read_only
      recovery: kept until station R1 removes what is on main, then lane rm; nothing in them is deleted before R1's review
    - path: every other lane under .lane/trees
      status: unknown
      class: other_agent_wip
      owner: other agents and the lead of other sessions
      touch: forbidden
      recovery: leave in place
finish:
  deliver: Either server can be lost and every person's computer, sign-in and mail come back on the other by a rehearsed act, with no user data lost beyond a stated and measured window of seconds, and with a third copy of everything in object storage that has been restored from.
  artifact: 'on main and deployed: restic backups of every computer''s snapshot plus tail and of the nightly backup in S3 from both servers; the witness''s NixOS definition running a prober, a witness and a receiver; one unit replicated to a follower under a signed epoch, with a promote command; the retired shipping code gone; and a drill report for a restore from S3 and for a lost server.'
  acceptance:
    - action: on the drill computer placed on the site, restart the site's controller while the computer's start is in flight, and read the computer's state two minutes later
      proves: a computer whose start is cut comes back with no operator act
      evidence_class: deployed proof on staging, drill account only; claim 20261208T0445Z
    - action: hold back a snapshot on the drill computer past the alarm's bound and read the alert the owner would receive; then let it take one and read the alert close
      proves: a computer whose snapshot has fallen behind is seen by someone within the bound
      evidence_class: deployed proof on staging, drill account only
    - action: run restic check against the S3 repository from each server, and read the newest snapshot per computer against that computer's tape head
      proves: both servers write the same backups to the third place, and each computer's copy there is within the stated bound of its head
      evidence_class: 'deployed proof on staging: the check''s output and a table of computer, snapshot head, tape head'
    - action: with nothing read from either server's disks but the credentials, restore the drill computer from S3 onto the other server and read a page digest and the tape head
      proves: a computer can be rebuilt from the third place alone, and how long it takes
      evidence_class: deployed proof on staging, timed, with a rerunnable drill script
    - action: from the witness, read both servers' health and the lag of the replicated unit; stop one server's service and read the witness's alert
      proves: a machine outside both servers sees a lost server and a stale copy, and carries no Choir service
      evidence_class: 'deployed proof: the witness''s log and the alert'
    - action: with a probe writing to the replicated unit once a second, cut the writer's server off, promote the follower with a signed epoch, and read the probe's count on the new writer; then bring the old writer back and read its refusal
      proves: a lost server is survived by one person's act in minutes, what was lost is counted in seconds, and the old writer cannot write under the old epoch
      evidence_class: deployed proof on staging, drill account only, in a window the owner agrees; a rerunnable drill script
    - action: search main for the shipping package, the state-move verbs and the switch plan's citers, and read the deploy after their removal
      proves: the retired mechanism is gone and nothing still points at it
      evidence_class: the search output, the CI run and the deploy
  rollback: 'each station is its own landing and reverts alone. Backups to S3 are additive: stopping them deletes nothing, and the nightly backup to the other server stays until the restore drill passes. Replication is additive until a promotion; a promotion is undone by promoting back. The removal of the shipping code is a revert. Nothing in S3 and no image, backup or database is deleted without the owner.'
  landing:
    required: true
    environment: staging
    required_receipts:
      - pushed_commit
      - ci
      - deploy
      - deployed_acceptance
value:
  better_means: 'what a person loses, and for how long they are without their computer, when one server is lost goes down: today the loss of home stops everything, the only copy outside it is a nightly backup on the other server, and the paper could not have been rebuilt at all before 04:42Z on 2026-12-08'
  goodharting_would_be: a bucket full of backups nobody has restored from; a follower nobody has promoted; a drill on an empty or idle computer called proof for a busy one; a loss window quoted from the tool's page and not counted by a probe; a witness that also carries traffic or runs Choir services; the shipping code left in place because nothing calls it; a third copy that one taken-over server can destroy
homotopy:
  realism_axis: 'the size and liveness of what is copied and promoted: the drill computer before the owner''s, an ordinary computer before sign-in and mail, a planned promotion before an unplanned one, the paper last and only after its store is small; the same epoch record and the same restic repository at every step'
boundaries:
  mutation_class: red for most stations (vmctl, auth and session, tape and evidence, host configuration that carries sign-in and mail data, deploy routing); green for the design revision; black for deleting any image, backup, bucket object version or database, for any change at the DNS, and for spending on machines, each of which is the owner's act
  authority_sources:
    - the owner's words in authority and owner_rulings, kept in docs/design/owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md
    - docs/design/hosts-as-peers-2026-12-08.md as evidence, not authority, until the owner accepts its revision 4
    - docs/computer-ontology.md, read before any change to VM, snapshot or persistent-state behaviour
    - 'CLAUDE.md: Restarts, Delivery, Review, Safety and hygiene'
  must_preserve:
    - exactly one writer of a unit at an epoch; a stale epoch is refused at the gateway, the publish route and mail
    - 'nothing promotes by itself: a person promotes, and the witness only watches and witnesses'
    - no acknowledged tape append is lost by a backup, a restore or a planned promotion
    - SQLite files stay SQLite; nothing is hand-built that an established tool does
    - a crash restart never resumes work; a planned restart resumes once with a marker
    - the servers are configured alike; a difference between them carries a stated reason
    - no secret, token, host name, address, account id or bucket name in this repository or in output
    - adversarial drills run on the drill account only, never on the paper or the owner's computers
  excluded:
    - a third full server, until people use the capacity (owner, 2026-12-08)
    - replicating the paper's store before it is small (docs/definitions/choir-autopaper-at-scale-2026-12-08.md, station N9, which was F1 before 2026-12-08); until then the paper is covered by snapshot plus tail in S3
    - 'automatic promotion of a writer (nothing promotes by itself); the one automatic act is the witness''s flip of the public name to a server holding a valid signed epoch record (W-DNS)'
    - any change to the phone app
  protected_surfaces:
    - vmctl, the snapshot producer and the restore path
    - auth and session; the mail store
    - the tape, its head receipts and the key that signs them
    - the store's open and checkpoint path
    - host configuration in nix/ and the deploy job
    - the S3 repository and its credentials
stations:
  - id: A1
    name: a site ends a cut start
    scope: the site ends the process of a start that was cut and starts the computer again, so a deploy or a controller restart cannot leave a computer down; landed, then drilled on the drill computer
    class: red
    review: two seats, done in the lane; re-review only after a blocking finding
    depends_on: []
    carrier: lane site-cut-ac (b0f267bad), reviewed, not landed; claim 20261208T0445Z
    status: working
  - id: A2
    name: the snapshot currency alarm
    scope: an alarm when a computer's newest verified snapshot falls behind its bound, with the fix to the alert sweep; landed, then drilled by holding a snapshot back on the drill computer
    class: red
    review: two seats, done in the lane
    depends_on: []
    carrier: lane snapshot-alarm (f8f1e13b0), reviewed, not landed
    status: working
  - id: A3
    name: the public page behind the notice
    scope: a signed-in person whose computer is down sees the public page rendered behind the notice, with every look bounded
    class: orange
    review: one seat, done in the lane
    depends_on: []
    carrier: lane notice-behind (0af136555), reviewed, not landed
    status: working
  - id: S1
    name: podcast transcription as the first real service VM
    scope: 'the service VM kind proved on staging first (scripts/proofs/service-vm.sh and the remaining stations of its build plan); then the podcast worker (lane podcast-service, 9f98ffb10: two units, the operator key apart from the decoders) packaged as a guest module and run by the service VM kind on Node A, transcribing new episodes and posting timed transcripts with its current engine; proved by Autoradio again having podcast segments for new episodes. Beside it, word timings added to tstt (Parakeet TDT/CTC frame alignment; upstream in tstt''s style, MIT, or a thin fork) and measured against our parakeet.cpp word timings on two real episodes; then a recommendation on the worker''s engine, with no switch until the numbers and the timings hold; and the investigation of the owner''s ruling of 2026-12-08 ~23:10Z on a new transcription model (owner_rulings, "a new transcription model")'
    class: red (vmctl, guest launch, a credential to post transcripts)
    review: two seats
    depends_on: []
    carrier: lane podcast-service (9f98ffb10); the service VM kind on main, not proved on staging
    status: working
  - id: A4
    name: a refresh cut by a site restart binds itself
    scope: 'when home''s bind after a refresh in place (or a restart) fails because the site''s controller restarted, the computer runs on the site with no address bound and nothing retries (docs/problems/a-refresh-cut-by-a-site-restart-leaves-the-computer-unbound-2026-12-08.md); the site watch binds a running, placed, unbound computer on its next look, as the restart in place already does by hand'
    class: red (vmctl)
    review: two seats
    depends_on: []
    carrier: lane a4-bind-cut-refresh
    status: working
  - id: B0
    name: the same tools on both servers
    scope: 'the operator toolset (jq, python3, sqlite3, restic, lsof and the rest) moves out of nix/node-b.nix into a module that both servers import through nix/choir-site.nix (Node A''s private configuration imports choir-site.nix, its pins and its seam, and not nix/choir-host.nix); what stays on Node B alone carries a one-line reason; an eval test shows the same set on each server in each role'
    class: orange (host packages on both servers)
    review: one seat
    depends_on: []
    carrier: lane host-tools-alike
    status: working
  - id: B1
    name: restic on both servers, alike
    scope: the restic package, the repository settings and the backup unit are one module both servers import; Node A gains what Node B has; a nix evaluation of both systems shows the same unit
    class: red (host configuration)
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: B2
    name: every computer and the nightly backup to S3
    scope: each computer's newest verified snapshot plus the tape tail after it, and the nightly backup of the databases, keys and small files, are written to the S3 repository by restic from the server that holds them; a table of computer, snapshot head and tape head is readable by an operator route
    class: red
    review: two seats
    depends_on:
      - B1
    carrier: none yet
    status: pending
  - id: B3
    name: a restore drill from S3
    scope: the drill computer rebuilt on the other server from S3 alone, timed, by a script that can be run again; then a restic check on a schedule whose failure raises the alert of A2
    class: red
    review: two seats
    depends_on:
      - B2
      - A2
    carrier: none yet
    status: pending
  - id: C1
    name: the witness's definition
    scope: 'a small NixOS definition for the rented machine: a prober of both servers'' health, a witness that records what it saw when a promotion is asked for, and a receiver for the third copy of the sign-in and mail data; no Choir service, no traffic, no key that signs'
    class: red (it holds sign-in and mail data)
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: D1
    name: hosts as peers, revision 4
    scope: 'the design revised to the owner''s later words: a witness plus S3 in place of a third server; Litestream in place of the hand-built log, with the measured loss window stated and what it means for effects (model calls, publishes, mail) decided; which unit is replicated first; the epoch record and who signs it kept from revision 3. Then both design seats and the owner''s verdict on its decisions'
    class: green
    review: two design seats
    depends_on: []
    carrier: lane hap-rev7 (design revision 7, in progress; the rulings D1 to D9 of 2026-12-08 ~23:00Z are its input)
    status: working
  - id: E1
    name: the store issues no explicit checkpoint
    scope: the four places that issue a TRUNCATE, RESTART or FULL checkpoint (the open path, the telemetry partition, the header and body split, the replay durability check) are changed so that a replicator may own checkpointing, with the durability each one was there for proved another way
    class: red (the store's durability)
    review: two seats
    depends_on:
      - D1
    carrier: none yet; superseded pending design revision 7 (D5b moved sign-in and mail into PostgreSQL, so Litestream is not needed for them; kept, not deleted, until revision 7 says what the stores that stay SQLite need)
    status: superseded
  - id: R1
    name: the shipping code is removed
    scope: internal/stateship, cmd/stateship and their routes leave main; the state-move program's lane and the site-form branch are dropped; every document and comment that cites them is repaired or redirected in the same change (standing question 3)
    class: red where it touches vmctl or deploy routing, orange otherwise
    review: two seats
    depends_on: []
    carrier: none yet
    status: landed
  - id: N1
    name: a server keeps itself clean
    scope: 'release retention on each server, the images a move left behind listed by an operator command, and an alert when a server fails to follow a deploy: the unbuilt parts of stations N1 and N2 of the multi-host mission'
    class: red
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: U1
    name: the first unit with a follower and a signed epoch
    scope: 'the unit revision 4 names (default: the drill computer''s store, then sign-in and mail) replicated to the other server by Litestream, with a third copy at the witness or in S3; a signed epoch record that the gateway, the publish route and mail refuse when stale; a promote command with its refusals; a lag that is alerted on'
    class: red
    review: two seats, with the Security-Effect trailers where a guest path is touched
    depends_on:
      - D1
      - E1
      - C1
    carrier: none yet; superseded pending design revision 7 (its Litestream replication of sign-in and mail is replaced by P1 and P2; the signed epoch, the promote command and the stale-epoch refusals are kept for revision 7 to place)
    status: superseded
  - id: U2
    name: a lost server, drilled
    scope: with the write probe running, the writer's server is cut off, the follower promoted, the loss counted, the old writer's refusal read; first planned, then unplanned, on the drill account in a window the owner agrees
    class: red
    review: none beyond U1's; the drill is the proof
    depends_on:
      - U1
      - B3
    carrier: none yet
    status: pending
  - id: T1
    name: deploys one server at a time (later)
    scope: 'a deploy refreshes one server''s computers while the other serves: station R1 of the multi-host mission, taken up after a promotion is rehearsed'
    class: red
    review: two seats
    depends_on:
      - U2
    carrier: none yet
    status: pending
  - id: P1
    name: a PostgreSQL 17 standby on Node A and a WAL archive to S3
    scope: 'a streaming standby of home''s PostgreSQL 17 (control and graph, about 51 GB together; read 2026-12-08 as wal_level=replica, archive_mode=off, no standby, synchronous_commit=on) on Node A, and a WAL archive to S3 (pgBackRest or WAL-G) for point-in-time restore; per-transaction synchronous commit for spend, mail sends and owner acts only; an outbox with idempotency keys for outward effects; the old primary rejoins as a standby under the epoch fence. Owner, D8: "Start now, in parallel"'
    class: red
    review: two seats
    depends_on: []
    carrier: builder started
    status: working
    proof: the standby streaming with a measured replication lag, and a point-in-time restore of a scratch database from S3
  - id: P2
    name: sign-in and mail state into PostgreSQL
    scope: 'sign-in and mail state moves from SQLite into PostgreSQL so the survivor has it through the streaming standby, with no restore and no S3 read (owner, D5b). Each store is its own station with two seats; no data is deleted; the old SQLite stores are kept until a proved cutover. Stations authored when revision 7 names them'
    class: red (auth and session; the mail store)
    review: two seats for each of its stations
    depends_on:
      - P1
      - D1
    carrier: none yet (waits for P1 and design revision 7)
    status: pending
  - id: E2
    name: service VMs as the elastic class under users' computers
    scope: 'Owner direction of 2026-12-09 (not the highest priority; it displaces none of P1, the tstt worker, the site lanes or the runner): service VMs (the podcast worker, the builder, later others on a general compute platform that will gain nodes and become more homogeneous) use what users'' computers leave idle and give it back. Users'' computers keep priority and their latency. Today each site has a fixed service budget of 4096 MiB (the serviceBudget default of nix/choir-site.nix, set at station S4, 393ab35b6 of 2026-12-06, from the build plan''s review finding 2, "a static per-site budget": a judgement, not a measurement), charged only by service VMs (memory plus 64 MiB of VMM overhead; the probe 320 and the worker 3136 today), plus a MemAvailable floor of 4096 MiB at each start. docs/design/resource-fabric-2026-10-31.md section 3.2 already says leaves burst on the host with CPU oversubscribed and admission per owner; it does not cover service VMs. CPU and memory are separate problems. CPU can be lent today by weight: more vCPUs at a low CPUWeight and IOWeight on the service VM''s unit, the weights question 6 found missing on home''s nix daemon and corpusd. Memory cannot be lent without a balloon, a resize or a restart. The smallest honest step: the host publishes a grant (the worker''s job count, from the host''s measured idle), the worker reads it between episodes and runs that many jobs; the VM is sized for the largest grant, and memory is taken back by pausing jobs when the grant falls, not by shrinking the VM. What must be measured first: how idle each host is by hour (CPU, MemAvailable, and the computers active; today''s reads show three of six computers active in a day), so the grant follows a real curve and not a guess'
    class: orange (host scheduling and service admission); red where it touches vmctl admission
    review: two seats when built
    depends_on:
      - S1
    carrier: none yet (named and scoped, not started)
    status: pending
  - id: W-DNS
    name: the witness flips the public name on a valid epoch record
    scope: 'the witness flips choir.news to the server that holds a valid signed epoch record, verifying with the public key; it holds no signing key and no data. It holds a Cloudflare credential scoped to that one record, read at run time from a file on the witness, never in the repository. Built after the witness is installed and live. Owner, D4: "Install and build auto-DNS now"'
    class: red (deploy routing; the public name)
    review: two seats
    depends_on:
      - W-INSTALL
      - C1
    carrier: none yet
    status: pending
  - id: W-INSTALL
    name: the witness install, an operator script run by the lead
    scope: 'the install of the witness on the rented machine as an operator script that the lead runs (the instance exists; the steps of its WITNESS.md are unrun at 2026-12-08 ~23:00Z). Owner, D4 and D9: install now; the witness is a watcher with no data and no signing key'
    class: red (a machine outside both servers)
    review: two seats
    depends_on: []
    carrier: builder started
    status: working
  - id: M1
    name: a person's own machine as a host (later)
    scope: a Mac, Windows or Linux machine as one more realization of its owner's computer, writer or follower, with credits for hours served; named here so it is not lost, authored as its own file when U2 is proved
    class: red
    review: two seats
    depends_on:
      - U2
    carrier: none yet
    status: pending
decisions_for_the_owner:
  - id: D1
    question: Is a loss of about a second of writes on a hard kill acceptable for sign-in and mail?
    why: 'Litestream is asynchronous: the measured window is 0 to about 1.2 seconds. Nothing established acknowledges synchronously while the application keeps its own SQLite file.'
    options: accept the window, stated and counted by a probe; hold mail sends, publishes and spending until the replica confirms (built on Litestream's library, which its authors call unstable); move sign-in and mail behind a consensus server
    default: accept the stated window and build no gate; revision 4 says so in plain words and U2 counts it
    status: decided
    ruling: "owner_rulings, 2026-12-08 ~23:00Z (D1): accept the window once measured on the real servers; no gate. History kept: the options and default above were revisions 4 to 6's"
  - id: D2
    question: While one of the two servers is down, which acts need the owner's override?
    why: The survivor's writes have no second copy until the other returns.
    options: mail and spending wait and the paper's publishing gets a standing override recorded once; everything continues; everything that leaves a computer waits
    default: mail and spending wait; the paper's publishing gets a standing override, recorded once (the design's default)
    status: decided
    ruling: "owner_rulings, 2026-12-08 ~23:00Z (D2): replicate PostgreSQL by a streaming standby; residual default kept for an S3 restore only"
  - id: D3
    question: Who holds the key that signs an epoch record?
    why: It decides who can promote, and what a stolen server can do.
    options: the identity unit's writer and the owner, with a root key offline that certifies it; the offline root signs every promotion; the witness holds it
    default: the identity unit's writer and the owner; the root stays offline (the design's default)
    status: decided
    ruling: "owner_rulings, 2026-12-08 ~23:00Z (D3): home server and owner"
  - id: D4
    question: How does the public name follow a promotion?
    why: Readers and phones reach one name; a change at the DNS is the owner's act.
    options: health-checked DNS under one name; a floating address
    default: health-checked DNS, one name; nothing is changed at the DNS without the owner
    status: decided
    ruling: "owner_rulings, 2026-12-08 ~23:00Z (D4): install the witness now and build the automatic flip"
  - id: D5
    question: Is the cold store's password kept on both servers, or split so no single server can read every computer's history?
    why: Anyone who takes over a server can read what is in S3.
    options: keep; split now
    default: keep until an organisation's scope exists, then split (the design's default)
    status: decided
    ruling: "owner_rulings, 2026-12-08 ~23:00Z (D5a: keep on both until organisations; D5b: write-only for servers, sign-in and mail into PostgreSQL)"
  - id: D6
    question: What window may the unplanned-loss drill use, and on what?
    why: Cutting a real server off takes down whatever it writes for the minutes a promotion takes.
    options: the drill account only, on a night the owner names; a real server on a named night; never on the live system
    default: the drill account only; no real server is cut off until the owner names a window
    status: decided
    ruling: "owner_rulings, 2026-12-08 ~23:00Z (D6): synthetic, then the drill account"
  - id: D7
    question: When may the nightly backup repository on the other server be deleted?
    why: It is the only copy outside home until S3 has been restored from; deleting it is irreversible.
    options: after B3 passes; keep both for good
    default: keep it; ask again when B3 has passed twice
    status: decided
    ruling: "owner_rulings, 2026-12-08 ~23:00Z (D7): delete after the first proved restore"
  - id: D8
    question: Is the Postgres standby accepted now and when does it start?
    why: Home's PostgreSQL has no standby and no WAL archive today.
    options: accept now and build next; start now in parallel; wait for revision 7
    default: accept now, build next
    status: decided
    ruling: "owner_rulings, 2026-12-08 ~23:00Z (D8, both steps): first accept now and build next, then start now in parallel (station P1)"
  - id: D9
    question: What does the witness do?
    why: It decides what a taken-over witness could do.
    options: watcher with no data; a receiver of a third copy; a router
    default: watcher with no data
    status: decided
    ruling: "owner_rulings, 2026-12-08 ~23:00Z (D9): watcher, no data, with D4's addition that it also flips DNS on a verified record and holds no signing key"
owner_rulings:
  - 'on': '2026-12-08'
    decision: 'the goal: resilient to downtime, durable for user data; people''s own machines later'
    said: We're going to, I think, by the end of the week or so, get a third server. And I think the point is that between those three servers, we should be able to be resilient to downtime and, durable with respect to user data. And then we're going to add on with the Mac, Windows, and Linux hosts, so users can replicate their VMs on their own PC. And we'll even give users credits, basically, for using their PC as their VM, keeping that on 24/7 and such.
    read_as: the finish of this mission; people's own machines are station M1 (named P1 until the owner's rulings of 2026-12-08 ~23:00Z gave P1 to the Postgres standby), later. The third server was replaced the same day by the witness and S3 (below).
  - 'on': '2026-12-08'
    decision: home is removed or minimized; the tape does not travel; the paper is special
    said: But yeah, I wonder if the concept of home can just be gotten rid of entirely or really minimized. Because the point is definitely not to be like moving the tape back and forth between machines, per se. Like, we should be keeping the VMs as slim as possible, and you know, we can have like a backup of the tape as needed and also on the user's own machine if they enable that. And we need to recognize the specialness of the paper.
    read_as: the planned switch of home, the one-time move of home's state and the subvolume shipping that served them stop (the direction file, 'What stops and what continues'); station R1 removes their code. The lead reads 'retired' from these words and from that section; the owner did not use the word.
  - 'on': '2026-12-08'
    decision: sign-in and mail stay SQLite
    said: it sounds better to keep the SQLite files as SQLite rather than moving them to Postgres.
    read_as: station H1 of the multi-host mission is not built
  - 'on': '2026-12-08'
    decision: keys, receipts, a personal writer, cold storage
    said: Yes, sign and key may live on every host. Yes, receipts may be compacted or re-derived. Yes, a personal machine may be a writer. I don't know what the fork rule means exactly, so let's look into what you mean by that. The nightly off-host backup is the cold tier, but you know what we should do is, I think we can just back up the computer to S3. We can use AWS CLI for that.
    read_as: the tape key may be on every server; a computer's backup goes to S3. The owner named the AWS CLI; the lead uses restic over the same bucket, which the owner then saw initialised and whose password the owner saved (below). If the owner meant the AWS CLI and nothing else, B2 changes tool and nothing else.
  - 'on': '2026-12-08'
    decision: agent time; the full tape is cold storage
    said: This is not weeks of work. You have to remember we're in agent time, not human time. once we design what needs to be done, it's really hours to actually implement it. The hard part is figuring out the right design. In terms of rebuilding the paper from tape, don't we have checkpoints? Like the full tape is just meant as like a cold storage. Really, the right architecture is not to have that on node A and node B, whatever.
    read_as: effort is stated in agent-hours; a computer's working copy is a snapshot plus the tail after it
  - 'on': '2026-12-08'
    decision: the servers are configured alike
    said: Node A should have the same configuration as Node B
    read_as: 'station B1; restic on Node A is the first case. And, of the backup password: "I saved the key in my password manager."'
  - 'on': '2026-12-08'
    decision: a small witness and S3 in place of a third server
    said: another idea is that maybe we dont need a full third server, but a micro aws box for routing plus s3 for cold storage???
    read_as: 'then: "This seems like a workable architecture. And yeah, to the extent that memory and CPU become the bottleneck, that would mean that we have many active concurrent users. And then that''s a good problem... very happy to scale up infrastructure as we get more users." And on its size: "maybe not the absolute smallest, but a little bit of room to grow so that we''re not in a pinch immediately." The owner said ''for routing''; the lead''s reading in the direction file is that the witness does not carry traffic, and station C1 follows that reading until the owner says otherwise.'
  - 'on': '2026-12-08'
    decision: established SQLite replication
    said: this is kind of a solved problem. There's multiple established open source methods for replicating SQLite.
    read_as: 'Litestream is tried first (the experiment of 2026-12-08); the hand-built log of revision 3 is dropped in revision 4. Not read as accepting a loss window: that is decision D1.'
  - 'on': '2026-12-08'
    decision: podcast transcription is key and comes with this mission, on the service VM
    said: 'where are we with the podcast transcription service? thats key. ... also, found this great low-resource transcriber. should be very useful https://github.com/spelabs-ai/tstt ... yes, transcription requires the service vm working. and yeah, we should see about getting word timings with tstt'
    read_as: 'station S1, among builders ahead of B, C and D: the service VM proved on staging, then the podcast worker in it with its current engine; tstt''s word timings measured beside it, a switch of engine only on the numbers. It follows docs/big-picture.md (the podcast transcription service is the first of the app work because it is infrastructure) and the ruling of 2026-12-06: "We just need to accelerate running arbitrary VMs in the Choir platform on Node A and Node B. I don''t want a special case. We just need to build the general case." The owner earlier: "right now we''re actually not playing podcasts in auto radio, but I need to get the podcast segments working back".'
  - 'on': '2026-12-08'
    decision: both servers carry the operator's tools
    said: node a should have all appropriate tools in its nixos config ... both nodes should be
    read_as: 'station B0. Read with the ruling "Node A should have the same configuration as Node B": what both servers carry is reachable from nix/choir-site.nix, which Node A''s private configuration imports; it does not import nix/choir-host.nix (read on the host 2026-12-08), so station B1 imports its module from choir-site.nix too'
  - 'on': '2026-12-08'
    decision: a drill may interrupt other accounts' computers for a few minutes
    said: A few minutes Interruption to computers are fine.
    read_as: 'the interface''s reading, recorded as a reading: a drill that restarts a host service on Node A may interrupt other accounts'' computers on that host for a few minutes; it is not leave for a longer outage, for risk to data, or for drills on the paper or the owner''s computers. Before it, no drill that restarts a host service or acts host-wide runs while another account''s computer is on that host unless the owner agrees (interface rule, 2026-12-08).'
  - 'on': '2026-12-08'
    decision: 'the rulings of ~23:00Z, taken by interview through the coordinator (the owner chose among options the coordinator wrote; typed words are quoted verbatim)'
    said: '[the interview: the owner selected among written options, and typed words where an entry quotes them]'
    read_as: 'the entries below, D1 to D9 and the rest, each with the question and the option chosen'
  - 'on': '2026-12-08'
    decision: 'D1: the loss window'
    question: 'Is a loss of about a second of writes on a hard kill acceptable?'
    chose: 'Accept, after measuring'
    said: '[the option the owner selected in the interview] Accept, after measuring'
    read_as: 'accept the window once measured on the real servers; build no gate; ask again if the real numbers are worse. Taken ~23:00Z by interview through the coordinator.'
  - 'on': '2026-12-08'
    decision: 'D2: acts after a restore'
    question: 'Which acts wait for the owner after a loss?'
    chose: 'a streaming standby, a WAL archive and an outbox (the coordinator''s patterns; no option chosen from a list)'
    said: 'hmm, we need to accelerate replication of postgres, no? its not that big a disk... hmm, this is complex. what patterns should we implement?'
    read_as: 'the coordinator answered: a streaming standby on Node A; a WAL archive to S3 (pgBackRest or WAL-G) for point-in-time restore; per-transaction synchronous commit for spend, mail sends and owner acts only; an outbox with idempotency keys for outward effects; the epoch fence, the old primary rejoining as a standby. Reading: after a failover to the standby nothing waits for the owner; "mail and spending wait" applies only to a restore from S3, where both copies are lost. Residual, not yet an explicit ruling: the default (mail and spending wait) is kept for the S3-restore case.'
  - 'on': '2026-12-08'
    decision: 'D3: who signs a promotion'
    question: 'Who holds the key that signs an epoch record?'
    chose: 'Home server and owner (not owner alone)'
    said: '[the option the owner selected in the interview] Home server and owner (not owner alone)'
    read_as: 'the sign-in unit''s writer and the owner can sign; the root stays offline. This reverses the default of design revisions 5 and 6 and returns to the mission file''s.'
  - 'on': '2026-12-08'
    decision: 'D4: the public name'
    question: 'How does the public name follow a promotion?'
    chose: 'Install and build auto-DNS now'
    said: 'we have a server running on aws since yesterday. that does the health check. and it should automate this, right?'
    read_as: 'install the witness on the AWS box now and build the automatic DNS flip: the witness flips choir.news only to a server holding a valid signed epoch record (it verifies with the public key and holds no signing key). It holds a Cloudflare credential scoped to that one record, said in the design. Fact: the instance exists but the witness is not yet installed (the steps of WITNESS.md are unrun). Stations W-INSTALL and W-DNS.'
  - 'on': '2026-12-08'
    decision: 'D5a: the restic password'
    question: 'Is the cold store''s password kept on both servers?'
    chose: 'Keep on both until organisations'
    said: '[the option the owner selected in the interview] Keep on both until organisations'
  - 'on': '2026-12-08'
    decision: 'D5b: replica reads'
    question: 'May a server read the replica?'
    chose: 'Write-only for servers; then, shown that write-only blocks automatic failover of sign-in and mail under Litestream, Move sign-in and mail into Postgres'
    said: '[the option the owner selected in the interview] Write-only for servers; then, shown that write-only blocks automatic failover of sign-in and mail under Litestream, Move sign-in and mail into Postgres'
    read_as: 'the survivor has sign-in and mail through the streaming standby: no restore, no S3 read; Litestream is not needed for them. Stations P1 and P2; E1 and U1 superseded pending revision 7. This supersedes the ruling ''sign-in and mail stay SQLite'' above for these two stores.'
  - 'on': '2026-12-08'
    decision: 'D6: the loss drill'
    question: 'What may the unplanned-loss drill use?'
    chose: 'Synthetic, then drill account'
    said: '[the option the owner selected in the interview] Synthetic, then drill account'
    read_as: 'no real server is cut until the owner names a night.'
  - 'on': '2026-12-08'
    decision: 'D7: the old nightly repository on the other server'
    question: 'When may it be deleted?'
    chose: 'Delete after the first proved restore'
    said: '[the option the owner selected in the interview] Delete after the first proved restore'
    read_as: 'one proved S3 restore is the bar; still an owner-confirmed delete when the time comes.'
  - 'on': '2026-12-08'
    decision: 'D8: the Postgres standby'
    question: 'Is the standby accepted and when does it start?'
    chose: 'Accept now, build next; then, on the follow-up, Start now, in parallel'
    said: '[the option the owner selected in the interview] Accept now, build next; then, on the follow-up, Start now, in parallel'
    read_as: 'station P1, builder started.'
  - 'on': '2026-12-08'
    decision: 'D9: the witness'
    question: 'What does the witness do?'
    chose: 'Watcher, no data'
    said: '[the option the owner selected in the interview] Watcher, no data'
    read_as: 'with D4''s addition: it also flips DNS on a verified record; it still holds no data and no signing key.'
  - 'on': '2026-12-08'
    decision: 'tstt upstream'
    question: 'Does the word-timings work in tstt go upstream?'
    chose: 'Offer upstream once it works'
    said: '[the option the owner selected in the interview] Offer upstream once it works'
    read_as: 'a pull request after it passes on two real episodes; ask the owner before it is opened, since it is outward-facing.'
  - 'on': '2026-12-08'
    decision: 'the build VM'
    question: 'What carries builds?'
    chose: 'CI now; builder as a service VM later'
    said: '[the option the owner selected in the interview] CI now; builder as a service VM later'
  - 'on': '2026-12-08'
    decision: 'the Opus orchestrator'
    question: 'Does the Opus orchestrator need replacing?'
    chose: 'keep running'
    said: 'i think the opus orchestrator is on autocompact. so it should be fine to keep running'
  - 'on': '2026-12-08'
    decision: a new transcription model is worth investigating, for x86 and for iOS
    said: 'another new model emerged. its not as small but is said to be fast. i wonder if there is a quant that would be good for x86: [the HF quantized-models listing for CohereLabs/cohere-transcribe-2.0-nano, and the model page]. worth investigating. also plan to bring this to ios since it is new sota'
    read_as: 'an investigation inside S1: one worker, read-only plus a Mac benchmark, lane cohere-transcribe. It finds which x86 runtime and quant runs best on Node A (AVX2, no GPU), the accuracy on podcast audio, the licences pinned, and an iOS plan. No engine switch; it does not delay the service VM path, which ships with parakeet.cpp.'
  - 'on': '2026-12-08'
    decision: 'BV: the builder as a service VM, moved up from later'
    said: 'this machine is often cpu pegged. we should be using service vms on nodes a and b to offload some compute'
    read_as: 'station BV, high priority, in parallel with S1 (it shares R7, W1, W2). An investigator writes one page first. It replaces the old choir-agents VM, which is not revived. Until BV runs, at most one heavy local job at a time on the Mac, behind ~/.cache/choir-heavy.lock.'
  - 'on': '2026-12-08'
    decision: 'BV goes through the choir CLI'
    said: 'should be doable with the choir cli'
    read_as: 'a Mac-side agent hands compute to the servers through the choir CLI, not ssh to a host: either a run on a cloud computer today, or a small `choir service ...` family over the S7a service operator routes. The investigator answers both.'
  - 'on': '2026-12-09'
    decision: 'the lander skips its local gates when the lane run already proved the landed commit'
    question: 'May the lander skip its own local gates when the lane CI run is green on exactly the commit being landed?'
    said: 'yes, skip local gates when feasible.'
    read_as: 'skip only when the lane run for that head SHA is completed and green, the head fast-forwards origin/main at the push (if main moved: rebase, push the lane, wait for the new run), and the run''s Landing Gates job ran. A docs-like change still runs the local docs checks. Otherwise the local gates run behind ~/.cache/choir-heavy.lock. Each landing logs its path. CLAUDE.md Review carries the line.'
  - 'on': '2026-12-09'
    decision: 'R13: computers on Node A self-develop, identically; the servers converge'
    question: 'owner question 6 of docs/design/the-paper-on-a-site-2026-12-07.md: may a computer on a site run self-development and package work?'
    said: 'Yes, computers on Node A should be able to do self-development. It should be totally identical. I know that there''s some differences, but we should be converging towards Node A and Node B are identical.'
    read_as: 'question 6 is answered yes. A computer''s abilities must not depend on which server carries it; a difference between the servers is a debt to remove, not a rule to encode. The list node_differences below is driven to empty. First step: a one-page design choosing whether a computer''s own host runs its self-development build or home does through the relay, with CPU and IO weight on builds and a per-owner submit bound. Until that lands, the placement-refusal stopgap (lane site-selfdev-refusal) stops the futile runs, and it clears itself as soon as the route answers.'
node_differences:
  # Ways Node A and Node B differ today (owner ruling R13, 2026-12-09: "we should be converging towards
  # Node A and Node B are identical"). Each row names its station. The list is driven to empty; a row
  # leaves only when the difference is gone, not when it is explained.
  - what: 'self-development on a site: the relay does not carry the host build (/internal/computers/selfdev-builds), so a computer on Node A cannot build a candidate; it retried at every deploy until the stopgap'
    station: 'SD1, the self-development build for a site computer (design pending, two seats); stopgap: lane site-selfdev-refusal'
  - what: 'the capsule mirrors (ports 8088 and 8089: Go modules, npm, PyPI, crates, git) are not relayed, so a capsule on Node A cannot fetch dependencies'
    station: SD1
  - what: 'package work on a site (the paper-on-a-site design, rows 47 and 49) stays closed: building and applying a package change needs the host build and the mirrors. Publishing a release already applied reads the computer through the signed forward since 2026-12-10 (docs/changes/2026-12-10-owner-publishing-from-a-site.md, not deployed)'
    station: SD1
  - what: 'the owner''s acts that read a computer still resolve URL-only (urlOnly, internal/proxy/handlers.go) and answer 503 computer_on_another_site for a computer on a site: the self-development reads and acts and package updates (internal/proxy/self_development.go, SD1''s), the lifecycle acts (computer_lifecycle.go: restore, replace-workspace, rematerialize, bootstrap-chain), producer reports (computer_producer_reports.go), the operator''s computer reads (platform_operator_computers.go) and the diagnostic never-wake read (handlers.go). Each moves to ownedComputerPlacement and a site-aware client, as the publish, proposal, package release, verifier repin and expand paths did on 2026-12-10; the site''s forward already passes the computer binding they need'
    station: 'A4 for the lifecycle and operator reads; SD1 for self-development'
  - what: 'no host alert sweep on Node A: the alert units (scripts/node-b-host-alerts) run on home only'
    station: N1
  - what: 'service VM ceilings and site budgets are declared per site in nix/choir-site.nix, and the builder''s larger budget is declared for Node A only'
    station: 'S1 and BV (the site budgets). Landed in 573f306f8 (nix/choir-site-profile.nix; docs/design/heterogeneous-hosts-and-edge-2026-12-10.md): a site''s budget is derived from the hardware it states, so the row closes for a site once its configuration states its hardware'
  - what: 'home''s registry keeps a stale row (state hibernated) for a computer placed on Node A, and home''s ring walk tries to wake it locally every 20 minutes ("not placed on this host"). Still so on 2026-12-10: ringObservations (internal/vmctl/ring_walk_handler.go) reads every interactive ownership row with no placement check, so a computer on a site is observed as inactive, and observeRing (ring_walk.go, the R0 wake) asks ringWake to start it here, which the placement gate (placement_gate.go) refuses; the walk retries on its backoff. The fix is for the walk to observe a computer on a site through the site watch''s look (or leave it out of the local wake), not to drop the row: the row is still what the session lookup reads (the 2026-12-10 owner routes no longer read its state for a computer on a site)'
    station: 'A4 (bind and refresh on a site)'
  - what: 'a relayed guest reaches only the routes in internal/siterelay/routes.go; several proxy and platform routes a computer at home reaches are closed to a computer on a site (the routes.go header lists them)'
    station: 'SD1 for the self-development rows; the rest are audited row by row by the route parity test (internal/siterelay/routes_parity_test.go) and each one named closed is a row here until opened or shown unneeded. Audited 2026-12-10: every route the guest packages call is relayed except the SD1 rows (selfdev-builds, the three computer-version self-development routes, the mirrors) and the host diagnostic platform-updates/offer, which no guest sends'
  - what: 'account deletion of a computer on a site is unverified (the paper-on-a-site design, question 7)'
    station: 'A4 (a drill on the drill account)'
  - what: 'home holds the control plane and data the site lacks (PostgreSQL primary, corpusd, the gateway, mail, sign-in); a site relays to it'
    station: 'P1, P2, C1 and D1 (the standby, state into PostgreSQL, promotion)'
now:
  status: working
  slice: 'train 1 is landing (A3, B1, A4, land-run-by-sha, the proof-script fixes); S6 landed 7bb14086d and its probe service is running on Node A; in builders: P1 (the Postgres standby), design revision 7 (lane hap-rev7) and the witness install script; the transcription stations R7, W1, W2, W3, W4 and the podcast module are in review or build; the site-watch content-digest fix is in review, and until it lands every deploy restarts every Node A computer'
  source_ref: origin/main 7bb14086d
  deploy_identity: staging serves 7bb14086d6
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: DH-1
    calibration_claim: to be entered before execution
    claim: established parts (restic to S3, Litestream once the store's explicit checkpoints are gone, a small witness, a signed epoch record) are enough for two servers to survive the loss of either with at most seconds of acknowledged writes lost, and nothing has to be hand-built to copy a database
    test: 'U2''s drill: a probe writes once a second to the replicated unit, the writer''s server is cut off, the follower is promoted, and the probe''s count on the new writer is read against what was acknowledged'
    edge: resource
    delta_o: run the drill against a store grown to the largest ordinary computer's size under a scripted desk load, since the experiment that supports the claim used 4.56 GiB, a synthetic writer and a file replica
    scope_if_supported: ordinary computers and the sign-in and mail files on the two present servers; says nothing about the paper's store until it is small, nor about a person's own machine
    status: proposed
    evidence_refs: []
  decision:
    what: restic and S3 for the cold copy; Litestream for the hot one; a witness and no third server; no automatic promotion
    kind: architecture
    status: proposal
    evidence_ref: docs/design/hosts-as-peers-2026-12-08.md revision 3, to be replaced by revision 4 (station D1)
    owner_ratification_ref: the owner's words of 2026-12-08 in owner_rulings cover the witness, S3 and an established replicator; the choice of Litestream, the loss window and the first unit are the lead's and unratified
  belief:
    believed_state: two servers, home on Node B; the paper has a snapshot four minutes old at capture and an eleven-day gap behind it; three reviewed lanes wait to land; the bucket, the restic repository and the witness machine exist and carry nothing yet as far as is known; the shipping code is on main and unused by any plan
    main_uncertainty: whether Litestream beside a real computer's store, with our checkpoints removed, keeps the writer's latency and the store's durability; and what a second of lost writes means for an act that already left the computer
    next_observation: the drill of A1 on staging; the first restic snapshot of the drill computer in S3 and its restore, timed
  blocker_or_risk: until B3 passes, the only copy of home outside home is a nightly backup on the other server, and the S3 repository is unproved
  next_action: 'land train 1 and run its drills; finish design revision 7 (lane hap-rev7) and place P2 under it; prove P1 (standby streaming with measured lag, and a point-in-time restore of a scratch database from S3); the lead runs the witness install, then W-DNS is built'
---

# Durable hosts: a lost server loses no one's data

Standing: undecided | kind: wanted | settled-by: nothing

This mission replaces [multi-host](choir-multi-host-2026-12-06.md), which the
owner's direction of 2026-12-08 superseded: the goal is no longer "Node A
becomes home" but two servers, a witness and object storage that together
survive the loss of either server. The owner's words are in
[the direction](../design/owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md);
the design is [hosts as peers](../design/hosts-as-peers-2026-12-08.md),
which station D1 revises.

## Order and what runs in parallel

- **Now, in parallel:** A1, A2, A3 land (each already reviewed); S1 (the
  service VM proved, then podcast transcription in it) comes first among the
  builders, owner 2026-12-08; B1, C1, D1, R1 and N1 start in their own lanes.
- **Then:** B2 after B1; B3 after B2 and A2; E1 after D1.
- **Then:** U1 after D1, E1 and C1; U2 after U1 and B3.
- **Later, named:** T1 (deploys one server at a time) and M1 (a person's
  own machine), each after U2.

## What the experiment changes

Revision 3 of the design rejected shipping SQLite's write-ahead log and
built its own log. The owner then said replication of SQLite is a solved
problem. The experiment of 2026-12-08 found Litestream sound on our store
settings with two conditions: the store must stop issuing its own explicit
checkpoints (E1), and the loss on a hard kill is about a second, not zero
(decision D1). It also found that Litestream's first snapshot needs a full
local copy, so the paper is not replicated this way until its store is
small; the paper's protection in this mission is its snapshot plus tail in
S3.

Effort, in agent-hours, estimated and not measured: the three landings and
drills 3 to 6; B1 to B3 10 to 16; C1 4 to 8; D1 4 to 8 with its reviews; E1
8 to 14; R1 4 to 8; N1 6 to 10; U1 20 to 30; U2 4 to 8.
