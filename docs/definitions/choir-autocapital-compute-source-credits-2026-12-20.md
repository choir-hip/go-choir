---
definition_version: 7
readiness: executable
authority: 'owner architectural principles of 2026-12-20 as recorded in docs/big-picture.md: product sequence Autoputer -> Autopaper -> Autoradio -> Autocapital ("Autocapital is the next major unlock: compute credits for users who self-serve or contribute their own models or devices for service computing, matched by credits to source content providers"); the shared thin-client voice pipeline is an architectural invariant and a direct on-ramp for Autocapital; onboarding waits until after the core systems and the pricing/credit logics. Payouts and anything money-adjacent wait for an owner ruling and counsel (CLAUDE.md: a grant that spends the owner''s money is an owner act on the tape).'
review:
  reviewer: none (the owner principles are the authority for the goal; the design doc is a proposal; each red station names two seats)
  frozen_ref: none
  verdict: none
  evidence_ref: docs/design/autocapital-compute-credits-and-source-matching-2026-12-20.md
start:
  captured_at: 2026-12-20T08:12Z
  source:
    canonical_ref: origin/main 7188a7f84
    deploy_identity: 'staging serving 21d76acb1 as handed over by the lead on 2026-12-20; not independently re-observed in this docs-only lane'
  what_is_true_now:
    - 'No credit unit, ledger, account, rate card or Autocapital desk exists. The gateway logs input, output and cached tokens per call (`internal/gateway/handlers.go:1314-1319`) and counts calls per computer and provider each hour as visibility only (`internal/gateway/call_tally.go`); voice and transcription carry `audio_seconds` (`internal/podcastworker/client.go`); nothing sums them into one measure.'
    - 'Autopaper''s citation graph is rich (`internal/platform/publication_citation_sources.go`) and K9''s L9 counts a cited Choir story as its underlying outlets (`internal/worldmachine/views.go`), with no weight or independence test beyond L9; `internal/worldmachine/attribution.go` does not exist.'
    - 'The podcast worker is one operator''s fleet with one operator key; there is no verifier, no work broker and no contributor node. The shared thin-client speech endpoint and cache are K17 station S2, status pending, on the Kobo track''s own branch.'
    - 'The real-time factor of the reference STT/TTS engines, cross-host divergence and the share distribution of a real epoch are all unmeasured.'
    - 'Whether redistributing podcast audio to contributor machines, selling or transferring credits, and any payout rail are lawful or app-store-safe is not known; no counsel reading exists (design D6).'
  worktrees:
    - path: /Users/wiz/Dev/go-choir
      status: unknown
      class: user_wip
      owner: primary checkout
      touch: forbidden
      recovery: never commit or dirty the primary checkout; work only in lanes
    - path: /Users/wiz/.t3/worktrees/go-choir/t3-9df2ac56-43565619be5bd18f
      status: clean
      class: goal_candidate
      owner: K18-K20 goal-authoring lane (branch t3/author-k18-k20-overnight-goals)
      touch: goal_owned
      recovery: docs-only lane; the commit stays on the branch, nothing is pushed from here
finish:
  deliver: 'Autocapital exists as the platform''s one ledger of compute credits, kept by one custodian desk outside every computer, with a rule that sets aside a match for the source providers whose reporting grounded the content served; it reaches that state in three ordered stages: a shadow meter and shadow attribution that nothing can spend (C1), a contributor voice pool with an internal double-entry ledger and a hard voice-is-biometric privacy wall (C2), and a source-provider claim portal with no payout rail (C3).'
  artifact: 'C1: meter hooks writing a shadow table no decision reads, `internal/worldmachine/attribution.go` (`Attribute`, pure, golden-file tests), the reference-measurement script and its report, and a shadow-versus-gateway reconciliation. C2: the Autocapital package desk and posting kernel with invariants L-1 to L-7, the work broker, `choir-worker`, the allowance, `scripts/check-autocapital-wall` and the balance view. C3: the claim, dashboard, dispute and credit-redemption portal. Each with change-log entries, an `docs/reference/` Autocapital page and a precommitted claim.'
  acceptance:
    - action: after C1 deploys, run the shadow attribution over a trailing epoch of the real citation graph on staging; run the reference STT/TTS measurement on Node A, Node B and one other CPU family; reconcile shadow totals against the gateway inference log; and show the owner the top-20 provider list, the Gini and the share of the top 1, 5 and 20 providers
      proves: C1 measures cost per audio-second, cross-host divergence and the real share distribution with zero balances, zero payouts and no effect on a gateway call (the hook failing returns no error to the caller)
      evidence_class: deployed proof (staging) + golden-file Go tests + owner reading of the top-20 list
    - action: on d@e only, enrol a contributor node on a second machine and complete real `tts_pub` orders; run a deliberately corrupt node build, a Sybil enrolment of N nodes, a restore of a user computer, and the wall fuzz against every private reference; have a thin Kobo play cached speech made by a pool node
      proves: C2 pays verified work only, catches and slashes a corrupt node, gives N Sybil nodes no more than one node's order flow, leaves the ledger unchanged on a computer restore, and refuses every private reference (voice audio, personalised lines, owner-private captures) at the issuer
      evidence_class: deployed proof (d@e drills) + reconciler totals equal to the gateway log + two review seats
    - action: have a real provider claim a real domain, read its attribution trace, dispute a mirror credited as origin and receive a correction; attempt a transfer and a cash-out
      proves: C3 lets a provider see only what Autopaper already publishes until it claims, recomputes an epoch to the same digest, and refuses transfer and cash-out at the kernel with no payout rail wired
      evidence_class: deployed proof + two review seats + security pass before the portal faces strangers
  rollback: 'C1 reverts by git revert; the shadow table is unread. C2: stop issuing orders; the ledger is append-only and stays; revert the broker and the desk, every balance reconstructible from entries. C3: take the portal down; claims and entries are append-only and stay. This goal-file commit reverts by revert.'
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'The platform can say what each unit of shared work cost and which sources it stood on, can pay strangers for verified work without trusting them, and can share what the network earns with the reporters it cites, while no private byte reaches a contributor and no credit is ever mistaken for money.'
  goodharting_would_be: 'A balance or a payout before slice 1''s numbers are read; a dollar field anywhere on the ledger; a metering hook that delays, refuses or rate-limits a model call; attribution that credits wire mirrors and aggregators because they are cited most; a trust score a Sybil can farm; voice audio or a personalised line sent to a contributor on the grounds that it was "anonymised"; a client-reported listening figure used as attention; transfers, gifting or a marketplace; or a portal that exposes a provider''s data to strangers before a security pass.'
homotopy:
  realism_axis: 'shadow meter and attribution with nothing spendable (C1) -> internal ledger and verified voice pool with allowance and unclaimed escrow, no portal (C2) -> provider claim and credit redemption, `fund`/`PayoutInstruction` records with no rail (C3) -> later: a payout rail after counsel. Each stage keeps the same unit (one reference-core-second), the same custodian and the same wall.'
boundaries:
  mutation_class: 'orange for C1 (a gateway observation hook and shadow table); red for C2 and C3 (canonical writes of a new kind, money-adjacent accounting, node-key auth, identity, an outward-facing surface for strangers); this goal-file commit is green'
  authority_sources:
    - 'docs/big-picture.md, "Architectural principles (owner, 2026-12-20)", principles 3 and 4, and decisions 3, 9, 10 and 12'
    - 'CLAUDE.md: one custodian per kind (I26); no switches; no limits on our own model calls; a grant that spends the owner''s money is an owner act on the tape; adversarial drills on d@e only'
    - 'docs/design/autocapital-compute-credits-and-source-matching-2026-12-20.md (proposal; D1-D8 default as written)'
  must_preserve:
    - 'Metering is observation: no hook refuses, delays or rate-limits a call; the hook failing returns no error to the caller; limits exist only on what strangers can cause or claim and each names its observation'
    - 'The ledger lives outside every computer; a restore, fork or rollback changes no balance (L-1); double-entry, append-only, per-account hash chain, every entry has a resolving receipt, rate cards move forward only (L-2 to L-7)'
    - 'Voice is a biometric: a person''s voice audio and personalised DJ lines go only to platform hosts, never to a contributor; a contributor-facing message has no field in which private data could be put (typed public-store hash input only)'
    - 'No currency field, no transfer, no cash-out and no sale of credits in slices 1 to 3; a provider''s match is a share of an epoch''s pool, not a debt; real money enters only as one owner act per epoch after counsel'
    - 'Contributor results are untrusted input: quarantined until verified and never concatenated into a prompt before that; no LLM jobs go to strangers; the earning side is `tts_pub` and `stt_pod` only'
    - 'Autocapital does not read Texture and writes no other desk''s kind; K9''s privacy seam (WM8) is reused for aggregates; no new data kind lands in a computer'
    - 'The contributor node is host-side Go, not a phone app; balance and enrolment screens are shared Exact with no new native code; the app must stay approvable (decision 12)'
  excluded:
    - 'Any payout rail, selling or transferring credits, redistribution of podcast audio to contributor machines before counsel (D6), and legal conclusions'
    - 'Onboarding of contributors and providers beyond what slices need (the owner defers onboarding behind pricing/credit logics); `embed_pub`, `fp_pod`, `vm_hours`, mobile contributors and an organisation''s private pool (design 10.4)'
    - 'Autoradio surfaces (K18), Texture (K19) and the Kobo thin client itself (K17), except that C2 consumes K17 S2''s speech endpoint and cache'
  protected_surfaces:
    - 'Gateway call path and provider calls (internal/gateway/): the hook must add no latency or error mode'
    - 'The Autocapital custodian kinds and posting kernel (new, red); node keys and work broker auth'
    - 'The privacy wall: public-store object scope, voice audio, personalised lines, computer-scoped state, K9 aggregate seam (internal/worldmachine/privacy.go)'
    - 'Rate card, rho, alpha, allowance size and any fund(E, F): owner acts on the tape'
stations:
  - id: C0
    name: Register K20, its claim and the campaign entry
    scope: This goal file, claim 20261220T0812Z-k20-autocapital-shadow-attribution and the campaign section; gates pass.
    class: green
    review: none
    depends_on: []
    carrier: landed on origin/main
    status: landed
  - id: C1
    name: Shadow metering and shadow attribution (design slice 1)
    scope: 'Meter events from the gateway (beside `h.calls.Served`), `PutTranscript` and, as it lands, K17 S2, into a spool and a shadow table that no decision reads; `Attribute` pure with golden files over a trailing epoch; reference STT/TTS measurement on Node A, Node B and one other CPU family; reconciliation against the gateway inference log. No account, entry, allowance, contributor, claim or UI. Failure list first.'
    class: orange (gateway hook is a protected surface; no new canonical kind)
    review: one seat (non-author)
    depends_on: [C0]
    carrier: 'landed on origin/main 18bfa7b36 (Seat 1 DeepSeek CLEAR, Security-Effect: none, lane CI 50615242321 30/30 green, Main CI 50617911219 29/29 green; PROVED LIVE on Node B: 87/87 exact-match rows in autocapital_shadow_meter vs go-choir-gateway, 2,978,337 in / 116,849 out / 320,512 cached tokens, zero errors)'
    status: landed
  - id: C2
    name: Contributor thin-client voice pool and internal ledger (design slice 2)
    scope: 'Autocapital package desk and kernel with L-1 to L-7 and a nightly reconciler; work broker with leases and the four verification checks for `tts_pub` and `stt_pod`; `choir-worker` node; free allowance on the shared-speech cache; earn/hold/vest/slash; match accrual into unclaimed escrow visible only in the public epoch statement; `scripts/check-autocapital-wall` written as a failing check first; balance view in Exact.'
    class: red
    review: two seats (seat 1 DeepSeek v4.1 Flash via OpenCode; seat 2 Claude Sonnet 5.5 via Claude; neither the author); guest-security trailers if a guest-reachable path is touched
    depends_on: [C1]
    carrier: none yet
    status: pending
  - id: C3
    name: Source-provider claim and payout-seam portal (design slice 3)
    scope: 'DNS TXT / `/.well-known/choir-source.txt` / feed-token claims, dashboard with attribution trace, disputes, credit redemption on Choir services and publisher tools, `fund`/`PayoutInstruction` records with no rail. A real payout is slice 3b and is not authorised by this goal.'
    class: red
    review: two seats (as C2) plus a security pass before the portal faces strangers
    depends_on: [C2]
    carrier: none yet
    status: pending
decisions_for_the_owner:
  - id: D1
    question: Is the unit one reference-core-second anchored to a measured reference job, rather than a fixed token count or a dollar-pegged unit?
    why: Fixes what a credit means before any entry exists.
    options: 'reference-core-second; token-based; dollar-pegged'
    default: 'reference-core-second, fixed by C1''s measurement and signed in the first rate card'
  - id: D2
    question: Is the earning side limited to `tts_pub` and `stt_pod` until slice 3 is settled?
    why: Keeps strangers off LLM jobs and private data.
    options: 'those two classes only; add embeddings; other'
    default: 'those two classes only; no LLM jobs go to strangers'
  - id: D3
    question: The match ratio rho and the epoch length.
    why: Sets how much of the network''s credit flow is shared with sources.
    options: 'fixed now; a parameter whose shadow values C1 reports; other'
    default: 'a parameter; C1 reports shadow values; epoch seven UTC days with a provisional daily statement'
  - id: D6
    question: Counsel before any payout rail, sale or transfer of credits, redistribution of podcast audio to contributor machines, and app-store treatment of credits in an app?
    why: Money-transmission, tax, sanctions, rights and App Store rules are unread; the design is not a legal opinion.
    options: 'counsel first; proceed without; other'
    default: 'counsel first; nothing in C1 to C3 needs any of them'
  - id: D8
    question: Is a contributor required to hold a signed-in Choir account?
    why: Identity cost is the Sybil defence; a device-key-only identity sits against big-picture decision 10.
    options: 'signed-in account required; device key only; other'
    default: 'signed-in account required in C2'
owner_rulings:
  - on: 2026-12-20
    decision: product sequence and Autocapital as the next major unlock
    said: 'Product sequence Autoputer -> Autopaper -> Autoradio -> Autocapital; Autocapital is the next major unlock: compute credits for users who self-serve or contribute their own models or devices for service computing, matched by credits to source content providers; the shared thin-client voice pipeline is a permanent invariant and a direct on-ramp (as recorded in docs/big-picture.md, "Architectural principles (owner, 2026-12-20)").'
    read_as: 'K20 builds Autocapital in the design''s order and authorises C1 tonight; C2 and C3 stay pending behind C1''s measured numbers, K17 S2 and counsel, and no payout is authorised. The design records that no owner quote of the telemetry-for-allowance trade is in the repo yet; D5 of the design keeps its default and is not asserted here.'
now:
  status: working
  slice: 'C0 and C1 (`18bfa7b36`) landed on origin/main and PROVED LIVE on Node B (`autocapital_shadow_meter` 87/87 exact-match vs `go-choir-gateway`, 2,978,337 in / 116,849 out / 320,512 cached tokens, zero errors, zero balances/payouts). Next: run `autocapital-shadow-report` on a full trailing epoch for owner top-20 reading and cross-host `measure-autocapital-ref`. C2 and C3 stay pending behind C1 numbers + counsel.'
  source_ref: origin/main 051ba0b5b
  deploy_identity: 'staging serving 051ba0b5bb3a867a607ad0087eb99a476bbe2025; `go-choir-gateway` live with `autocapital_shadow_meter` (87/87 exact reconciliation against gateway journal).'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K20-C1
    calibration_claim: 20261220T0812Z-k20-autocapital-shadow-attribution
    claim: 'At least 80% of an epoch''s attributed mass, computed by the pure `Attribute` function from the real citation graph with the origin and independence rules, lands on providers the owner would recognise as original reporters, not on aggregators or wire mirrors.'
    test: 'The owner reads the top-20 provider list, the Gini and the top-1/5/20 shares that C1 produces on staging; the verdict is the owner''s and nobody else can write it.'
    edge: missing_oracle
    delta_o: 'Add the origin and independence rules to the golden snapshot and report how many citation sets hold near-duplicate or mirrored sources and how the earliest-capture rule resolves them, so the owner reads a diagnosis and not just a list.'
    scope_if_supported: 'The attribution parameters (kappa, lambda, damp, rep) and independence rules may proceed to C2 as the basis of the epoch statement; not a claim about fair payment.'
    status: proposed
    evidence_refs: []
  decision:
    what: 'Run C1 first, as a shadow stage that ships on (no off-by-default switch; the code that would affect a balance does not exist in C1). If the forecast is false, kappa, lambda and the independence rules are redesigned before C2 begins.'
    kind: architecture
    status: proposal
    evidence_ref: docs/design/autocapital-compute-credits-and-source-matching-2026-12-20.md
    owner_ratification_ref: 'owner principles of 2026-12-20 ratify the direction (docs/big-picture.md); the ledger, rate card, rho and any payout are not yet ruled'
  belief:
    believed_state: 'C1 shadow metering (`internal/shadowmeter`), pure source attribution (`internal/worldmachine/attribution.go`), `cmd/autocapital-shadow-report` and `scripts/measure-autocapital-ref` are landed and live on Node B (`18bfa7b36`). Live reconciliation is 87/87 (100.0% match against gateway inference succeeded, zero errors, zero latency/call impact). K17 S2 is now landed (`7ee91f68d`) and live on staging, clearing C2''s thin-client speech prerequisite once C1''s trailing-epoch attribution report and counsel are reviewed.'
    main_uncertainty: 'Whether live trailing-epoch attribution concentrates >= 80% on original reporters (owner top-20 reading still pending); cross-host reference STT/TTS divergence; counsel on D6.'
    next_observation: 'Export a trailing-epoch `/api/worldmachine/replay` snapshot and run `autocapital-shadow-report` for the owner''s top-20 reading, plus `scripts/measure-autocapital-ref` across Node A, Node B and Mac.'
  blocker_or_risk: 'C2 and C3 are RED and wait for C1''s owner top-20 attribution reading plus counsel for anything money-adjacent.'
  next_action: 'Generate the first trailing-epoch `autocapital-shadow-report` for owner review and run `scripts/measure-autocapital-ref` across hosts; hold C2 until the owner reads the top-20 list.'
receipts: []
---

# K20 — Autocapital: compute credits matched to the sources Autopaper cites

Standing: governing | kind: wanted | settled-by: owner principles of 2026-12-20; the design is settled slice by slice by C1's measured shadow numbers and the deployed proofs of C2 and C3

One of the three parallel overnight tracks of 2026-12-20 (K18, K19, K20) and the
fourth word of the sequence Autoputer → Autopaper → Autoradio → Autocapital.
Read the design first:
[autocapital-compute-credits-and-source-matching-2026-12-20](../design/autocapital-compute-credits-and-source-matching-2026-12-20.md).
Run with `/goal docs/definitions/choir-autocapital-compute-source-credits-2026-12-20.md`.

## Scope after the December 29 ruling

K20 addresses the contributor and source credit application of
[Autocapital](../learning-engine.md#autocapital). A desk staking trust on
another's impact affects the case for allocating compute. Keep that judgment
distinct from metered cost, source attribution and any spendable balance.
K27 can compare such judgments offline without issuing credits or advancing
C1–C3. Cross-computer predictions do not move funds.

## Order, and why

What makes this safe to build now is the order. C1 measures and writes nothing
anyone can spend; the ledger kernel, the verification of strangers' work and
the provider portal each land only after the number before it has been read.
The design's first forecast (0.45) sits on the owner reading C1's top-20 list:
if attribution rewards mirrors, the weights are redesigned before a credit
exists. Credits are never money in these three stations: no currency field, no
transfer, no cash-out, no payout rail.

## The wall

Voice is a biometric and cannot be anonymised. A person's voice audio and
personalised lines go to platform hosts only; a contributor sees an order id, a
class and a hash of a public object. This is enforced by typed input, not by
policy, and by `scripts/check-autocapital-wall` once C2 begins.

## Seams with the other tracks

- **K17** (Kobo thin client, its own branch) owns the speech endpoint and cache
  C2 consumes; C1 adds its meter event when K17 S2 lands.
- **K9** supplies L9 citation counting and the WM8 aggregate seam; C1's
  `Attribute` reads the same graph and must not change K9's views.
- **K19** and **K18** model calls are metered as observation only; nothing
  here gates them.
