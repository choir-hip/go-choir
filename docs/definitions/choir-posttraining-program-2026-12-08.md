---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-08 (docs/design/owner-direction-posttraining-2026-12-08.md): "starting a new research program: fine tuning using tinker ... i would like to be able to sell the service of tuning a model for a specific user, learning their style and generally learning a corpus (eg an org''s knowledge). this is something id like to serve in february. we should look to start training probably in late dec to jan. for now we need to research the whole posttraining space". The words authorise research and planning. They do not authorise an account, a key, an upload, spending or any product change: each of those is a decision below.'
review:
  reviewer: none (drafted by the research lead; not reviewed)
  frozen_ref: none
  verdict: none
  evidence_ref: none
start:
  captured_at: 2026-12-09T00:03Z
  source:
    canonical_ref: origin/main f5621382c
    deploy_identity: unknown (not read; this program has changed nothing deployed)
  what_is_true_now:
    - 'Research only has been done: docs/research/posttraining-2026-12-08/README.md and its six appendices, read from primary sources on 2026-12-08. Nothing was run, built, downloaded, signed up for or paid for.'
    - 'No account with Thinking Machines exists that this program knows of. No code in the repository calls Tinker (docs/reference/TINKER.md).'
    - 'Tinker trains LoRA adapters only. Its free tier is one model, Inkling 2 Mini (26.4B parameters, about 20 GB, Apache-2.0), at 64K context, rate limited, and needs a positive prepaid balance. Its smallest model is Qwen3.5-4B. The free tier''s rate limits and minimum balance are unknown (console only).'
    - 'Tinker''s terms give us our datasets and tuned changes and bar them from training on our content; they bar resale of the service and uploading sensitive data; whether an Inkling adapter may be downloaded is unresolved (s.1(d) against s.1(f)).'
    - 'The phone app runs llama.cpp on iPhone and Android with Qwen3-0.6B as its first-answer model. Its wrapper calls neither the adapter nor the grammar functions, though both are in the pinned header. The Autoradio desk has no cell: nothing on the phone writes or runs a program today.'
    - 'A desk cell''s program and result leave the working store after 7 days and the model-call row after 14; the system prompt is kept as a hash; the cell event carries no call id; no route reads the tape for training (appendix D).'
    - 'The repository has the parts of an offline grader for desk cells (the Yaegi session, staged intents, typed failures, the reducer''s check) and no evaluation harness for model-written cells (appendix E).'
    - 'The graph learning (claims, attribution, dependability of sources and entities) is design only; its goal file is docs/archive/definitions/choir-learning-trust-2026-12-08.md. It yields no training labels yet.'
    - 'Unknown: every speed and memory figure on the owner''s phones for a 2B model; whether llama.cpp''s adapter converter handles Qwen3.5''s layers; whether a 2B model with an adapter writes valid code or reads as a person''s style; how many recorded cells exist and which model wrote each (needs a read-only count on the server).'
  worktrees:
    - path: the primary checkout
      status: unknown
      class: user_wip
      owner: the owner
      touch: forbidden
      recovery: leave in place
    - path: .lane/trees/posttraining-research
      status: clean
      class: goal_candidate
      owner: the research lead of the session of 2026-12-08
      touch: goal_owned
      recovery: lane rm posttraining-research after it lands
    - path: every other lane under .lane/trees
      status: unknown
      class: other_agent_wip
      owner: other agents and the leads of other sessions
      touch: forbidden
      recovery: leave in place
finish:
  deliver: In February a person in a private beta has, on their own phone, a small model tuned by us that writes working code for the Autoradio desk, and may add an adapter trained on their own writing that makes drafts read as theirs; each claim of "better" was forecast before and settled after by an outcome its author could not write.
  artifact: 'a tuned base model file and per-user adapter files the phone app downloads and loads through its existing model door; the grader and its frozen task files in the repository; the settled calibration claims for each experiment; a written answer from Thinking Machines on the terms questions; the privacy, consent and deletion text for the adapter service.'
  acceptance:
    - action: run the offline cell grader on the frozen held-out task file against the base and the tuned model
      proves: tuning beats prompting on desk-cell tasks by the forecast margin, or does not
      evidence_class: a rerunnable Go test output on a hashed file, run by an agent that did not train; claim 20261209T0002Z-h1-tuned-cells-beat-the-prompted-base
    - action: run the proposed phone benchmark (appendix C section 8) on the owner's phones with the chosen 4-bit base, an adapter loaded and a grammar on
      proves: the model fits the memory budget beside the voice stack and holds the stated speed under ten minutes of load
      evidence_class: measurement on physical devices, recorded under docs/evidence
    - action: the same held-out task file graded against the 4-bit model on the phone runtime
      proves: the tuned behaviour survives quantisation within the stated margin
      evidence_class: grader output
    - action: the owner chooses blind between 50 pairs of drafts, tuned adapter against the base with examples
      proves: a style adapter on the phone-sized base is preferred (32 of 50 or more), or is not
      evidence_class: the owner's verdict, recorded pair by pair
    - action: on the drill account only, request deletion and read that the adapter, the training text and every copy are gone
      proves: a per-user adapter is a separate artefact that deletion removes
      evidence_class: deployed proof on staging
    - action: a beta user installs, downloads the base and their adapter through the consented door, and uses both with the phone offline
      proves: the service is served, on the device, with nothing leaving it at inference
      evidence_class: human inspection on a physical phone
  rollback: 'research and docs: revert the commit. Each later station carries its own: a logging field is dropped by revert; a model or adapter is a downloaded file removed from the model list; the service is not offered.'
  landing:
    required: true
    environment: staging, then the phone
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'the gap between what a small model on a person''s own phone can do for them (write code the desk runs, write as they write) and what it does today, measured on held-out tasks and the person''s own blind choice, at a cost per user we can state.'
  goodharting_would_be: 'a tuned model that passes the grader on task families it was trained on and fails new ones; cells that parse and run but stage the wrong intents counted as wins; a style score from a classifier or a judge model called proof without the person''s blind choice; a benchmark on a new 12 GB phone called proof for the owner''s; "trained on your organisation" sold when retrieval does the work; a free-tier run on a 26B cloud model reported as progress on the phone.'
homotopy:
  realism_axis: 'from fixtures to real frames, from a 26B cloud model to the 2B phone model, from full precision to the 4-bit file that ships, from our own fixtures to one consenting user''s own writing, from one phone to the supported range.'
boundaries:
  mutation_class: green for research and docs; yellow for the grader and task files; orange for logging fields and the phone wrapper's adapter and grammar calls; red for a permanent training record on the tape, any change to retention, a training export, consent as an owner act and anything in account deletion. No black.
  authority_sources:
    - the owner's words of 2026-12-08 in docs/design/owner-direction-posttraining-2026-12-08.md
    - CLAUDE.md (the phone app is Exact and only voice and on-device models are native; no switches; no limits on our own model calls; precommit, then score; adversarial drills on the drill account only)
    - docs/learning-engine.md (rule 1, you do not mark your own work; rule 2, nothing is held about you that you cannot read)
    - docs/choir-doctrine.md (one custodian per data kind)
  must_preserve:
    - No account, key, upload or spend by any agent; each is the owner's act.
    - Only data we wrote ourselves goes to a third-party tuner until the owner rules otherwise; never a user's text, an organisation's corpus, captured third-party text or a vendor's outputs whose terms bar training on them.
    - A per-user adapter is one separate file per person, never merged into a shared model, readable and deletable by that person.
    - Every experiment has a claim entered before its evidence exists, settled by an outcome its author cannot write.
    - The phone keeps one language-model runtime per platform unless the owner rules otherwise.
    - The paper is production; nothing here restarts, exports from or changes it without the owner's words.
  excluded:
    - tuning a model to hold an organisation's facts (retrieval does that)
    - training on raw captured third-party text
    - production serving on Tinker
    - any change to the campaign's now card (the interface and the owner place this mission)
  protected_surfaces:
    - tape and evidence (a permanent per-cell record; retention)
    - auth and session, account deletion (consent as an owner act; the adapter inside the purge)
    - gateway and provider calls (if a tuned model is ever served from our own compute)
stations:
  - id: P0
    name: the research report
    scope: the report and six appendices, the Tinker reference page, the owner's direction file, this draft
    class: green
    review: none
    depends_on: []
    carrier: lane posttraining-research
    status: working
  - id: P1
    name: the owner's decisions and the written questions to Thinking Machines
    scope: 'the owner rules on D1 to D12; the owner opens the account if at all and reads the free-tier limits; a written question to the vendor on per-user serving, on downloading Inkling adapters and on service terms. Target: 2026-12-15.'
    class: green (records of rulings and of the vendor's answer)
    review: none
    depends_on: [P0]
    carrier: none yet
    status: pending
  - id: P2
    name: stop losing the data
    scope: 'a prompt version on the model-call row and a call id on the cell event (appendix D, L1 and L2), so a cell joins its result and its prompt by id. Target: 2026-12-19, because each day''s cells are gone in 7 to 14 days. A permanent per-cell record and anything touching retention (L3, L4) is a separate red station after the owner rules on D4.'
    class: orange (new fields in durable run events)
    review: one seat
    depends_on: []
    carrier: none yet
    status: pending
  - id: P3
    name: the cell grader and the task files
    scope: 'a Go test that grades a model-written cell on the ladder (parses, allowlist, compiles, runs, stages exactly the expected intents, reducer accepts) against fixtures; 400 training, 30 development and 150 held-out tasks written from the repository''s own fixtures, the held-out file hashed and frozen. Failure list first. Target: 2026-12-24.'
    class: yellow
    review: none
    depends_on: []
    carrier: none yet
    status: pending
  - id: P4
    name: experiment H1 on the free tier
    scope: 'three arms on desk-cell tasks (base with examples, base with retrieved examples, tuned with neither), about 4M training tokens a run, on Tinker with our own fixtures only; graded offline by P3. Also tries the adapter export and records what happens. Window: 2026-12-26 to 2027-01-09. Needs the owner''s account (D2).'
    class: yellow (a driver script; no product change)
    review: none
    depends_on: [P1, P3]
    carrier: none yet
    status: pending
  - id: P5
    name: the phone benchmark
    scope: 'appendix C section 8 on the owner''s phones: fit and speed of the candidate 4-bit bases alone and beside the voice stack; adapter load and swap through llama.cpp; the four quantisation arms; code under a grammar. Run by the lead under the one build lock. Window: 2027-01-05 to 2027-01-16. Needs downloads and, for the adapters, a small GPU spend (D11).'
    class: orange (adapter and grammar calls added to the native model wrapper, which is on-device model code the contract allows native)
    review: one seat
    depends_on: [P3]
    carrier: none yet
    status: pending
  - id: P6
    name: the style trial
    scope: 'one author, the owner: neutral-to-voice pairs from about 150k words of the owner''s own writing, a LoRA on the phone-sized base on rented compute, 50 blind pairs judged by the owner. Window: 2027-01-12 to 2027-01-23. Needs D10.'
    class: yellow
    review: none
    depends_on: [P4, P5]
    carrier: none yet
    status: pending
  - id: P7
    name: the tuned desk model on the phone
    scope: 'the base chosen by P5, tuned on the desk-scripting tasks (the language chosen under D7), quantised, loaded by the app with a grammar; the held-out file graded on the phone runtime. Window: 2027-01-19 to 2027-02-06.'
    class: orange
    review: one seat
    depends_on: [P4, P5]
    carrier: none yet
    status: pending
  - id: P8
    name: the inference decision
    scope: 'from P4, P5 and the vendor''s answer: what is served on the phone, what if anything from compute we rent or own, and what is not served. A design note with numbers of our own. Target: 2027-01-30.'
    class: green
    review: none
    depends_on: [P4, P5]
    carrier: none yet
    status: pending
  - id: P9
    name: the private beta of the adapter service
    scope: 'consent as a recorded owner act, the adapter inside account deletion, the privacy and App Store text, the adapter through the existing consented download door, a revert button; then a handful of beta users. Window: 2027-02-09 to 2027-02-27.'
    class: red (consent, deletion, a training export)
    review: two seats
    depends_on: [P6, P7, P8]
    carrier: none yet
    status: pending
decisions_for_the_owner:
  - id: D1
    question: Is "inkling-2-mini" Thinking Machines' Inkling 2 Mini?
    why: it is the one free model on Tinker, and at 26.4B parameters it is a cloud model; our model catalog names Inkling 2 Small as the intended default, which is a different, larger model
    options: Inkling 2 Mini; Inkling 2 Small; something else
    default: Inkling 2 Mini, used as a cloud model for learning the method; the phone model is a different, smaller base
  - id: D2
    question: Will the owner open the Tinker account, fund the balance the free tier requires and read its rate limits?
    why: the limits decide whether H1 runs free; no agent may sign up or spend
    options: the owner opens it; not yet
    default: no account action by any agent; P4 waits
  - id: D3
    question: Do we ask Thinking Machines in writing whether we may serve many users' tuned adapters, whether Inkling adapters may be downloaded given s.1(f), and for terms that fit a tuning service?
    why: the public terms bar resale and competing use, and the download clause conflicts with the model's licence
    options: ask now; ask after H1; do not build the service on Tinker at all
    default: ask now; until answered, only our own data on Tinker and no customer tuning there
  - id: D4
    question: May recorded desk turns from the paper be used to train a model we own, and whose outputs among them?
    why: most recorded cells were written by a vendor model whose terms bar training competing models; a training export is a new act no desk performs
    options: fixtures only; our prompts plus outputs of open-weight models; everything
    default: fixtures and our own prompts only; no export from any computer
  - id: D5
    question: Land the two logging changes (prompt version on the model-call row, call id on the cell event) now?
    why: without them a cell cannot be joined to its prompt and result once training wants it, and each day's rows are deleted in 7 to 14 days
    options: now; after the owner's ruling on D4; never
    default: now, as an ordinary orange change with one seat, since it adds fields and exports nothing
  - id: D6
    question: Is 2 GB the budget for the language model alone or for the whole app, and which phones must carry it?
    why: a 2B model beside the voice stack is about 2.9 GB resident by estimate; tight on a 6 GB phone
    options: model alone on 8 GB phones; whole app; the 6 GB phone as a requirement
    default: the model alone, at most 2.0 GB resident, on 8 GB phones; the 6 GB phone best effort
  - id: D7
    question: Which language does the phone model write to script Autoradio?
    why: the server desk writes a Go cell for Yaegi; the phone app is Exact and has no cell today
    options: the Go cell; Exact; a small command language with a grammar
    default: the Go cell for H1 (the grader exists); decided for the phone in P5 from what the benchmark shows
  - id: D8
    question: Is the first paid offer a style adapter from the user's own writing, with organisation knowledge sold as retrieval plus style?
    why: the evidence is that tuning holds facts poorly and cannot honour deletion
    options: style adapter and retrieval; tuning on an organisation's corpus as well
    default: style adapter and retrieval; tone promised, facts cited
  - id: D9
    question: May a user's text be sent to a third-party tuner?
    why: it leaves our custody and the vendor's terms then govern it
    options: no, compute we rent or own only; yes with disclosure; on the user's own device or Mac only
    default: no; compute we rent, deleted after the run
  - id: D10
    question: Will the owner supply about 150k words of their own writing and judge 50 blind pairs in January?
    why: the repository holds about 1,400 words in the owner's own voice, and only a person's blind choice settles a style claim
    options: yes; a smaller corpus; not in January
    default: the style trial waits until both are given
  - id: D11
    question: Approve a small rented-GPU spend for the phone model's tuning and the benchmark's adapters?
    why: Tinker trains nothing under 4B, so the 2 GB model is tuned elsewhere; estimates are single dollars a run
    options: approve up to a stated cap; Tinker's 4B only; wait for our own compute
    default: nothing spent until the owner approves an amount
  - id: D12
    question: May the iPhone app carry a second language-model runtime (MLX) for adapters?
    why: MLX reads Tinker's adapter format directly and is faster in third-party tests, but uses more memory and is iPhone only
    options: llama.cpp only; MLX as well
    default: llama.cpp only; MLX appears in the benchmark for comparison only
owner_rulings: []
now:
  status: working
  slice: P0 (the research report and this draft, in the lane, waiting on the landing queue)
  source_ref: origin/main f5621382c
  deploy_identity: unknown
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: PT-1
    calibration_claim: 20261209T0002Z-h1-tuned-cells-beat-the-prompted-base
    claim: tuning a small model on graded examples of our own desk tasks makes it stage the right intents more often than prompting the same model with examples, by a margin that survives a held-out task family and 4-bit quantisation
    test: the offline grader on the frozen held-out file, three arms, run by an agent that did not train
    edge: missing_oracle
    delta_o: a held-out set of real production frames, once D4 allows any to be used
    scope_if_supported: fixture tasks of the families tested, on the model tested; not the phone, not style, not production frames
    status: proposed
    evidence_refs: []
  decision:
    what: research first; the free tier for method only; the phone model chosen by measurement and tuned on rented compute; style adapter and retrieval as the offer
    kind: purpose
    status: proposal
    evidence_ref: docs/research/posttraining-2026-12-08/README.md
    owner_ratification_ref: none yet
  belief:
    believed_state: the method is affordable and the phone runtime can already load a per-user adapter; the named free model is a cloud model; our data is thinner and less ours than it looks
    main_uncertainty: whether a model that fits 2 GB, tuned and quantised, writes code that runs and prose that reads as a person's
    next_observation: the owner's rulings on D1 to D5, then H1's grader output
  blocker_or_risk: every station after P3 needs an owner act (an account, a spend, a corpus or a ruling); February holds only if P1 and P2 happen in December
  next_action: the interface and the owner decide where this mission sits and rule on D1 to D5
---

# The post-training program (draft)

Standing: undecided | kind: wanted | settled-by: nothing

A draft for the owner to place and correct. It is not on the campaign's now
card. The research behind every line is
[the report](../research/posttraining-2026-12-08/README.md); the owner's
words are in
[the direction file](../design/owner-direction-posttraining-2026-12-08.md).

The dates work back from "serve in february" and "start training probably
in late dec to jan": the two things that cannot be recovered later are the
December logging change (P2) and the owner's decisions (P1). Everything
else slips a week for a week.
