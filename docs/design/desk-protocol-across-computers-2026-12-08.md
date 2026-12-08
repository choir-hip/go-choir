# One protocol for desks in different computers (2026-12-08)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on section 6

Draft, not reviewed to acceptance. Written under [the owner's direction of 2026-12-08](owner-direction-autopaper-scale-and-learning-2026-12-08.md). Two design reviews of the data architecture found that its first step (intake out of the VM) is wrong: a measurement the same day put polling at 5 to 10% of the paper's writes and desk turns at about 85%; the owner then ruled that the paper scales as several computers speaking precommitment records. Read the three drafts together; where they disagree the later owner words win.


Read-only, near origin/main. **[V]** = read at the place cited. **[B]** = belief or estimate. Effort is in agent-hours.

Binding rulings (owner, 2026-12-08): "scaling should be done with multiple vms and the right protocol for desk-to-desk comms across vms. this is how users agents would interact as well"; "the precommitment records protocol is of course correct ... every message must be a learning signal".

## The recommendation

**The protocol is the precommitment record, given an address that names a computer. Every message is a forecast that someone else settles. It travels through a mailbox on the platform that the recipient's computer empties itself.**

- **The record** is the one desks exchange today. Inside a computer it is addressed to an inbox such as `management:<owner>`. Across computers the address is `desk@unit`; a **unit** is whatever holds a tape (today a computer).
- **The hard property.** A message is valid only if it carries a probability about an outcome its sender cannot write, names who or what settles it, and says by when. The outcome returns to the sender and moves trust. Anything else is not a message (section 1).
- **The carrier** is a **mailbox**: a table in the platform's corpus service (corpusd). The sender posts; the recipient **pulls** and writes the record into its own tape. Nothing outside a computer writes into it.
- **This is already built once**, for op-eds (section 0). The work is to generalise it and delete the special case.
- **Tiers change admission and bounds, never the wire.**
- **Paper newsrooms share through published objects in corpusd**, and hand each other captures with one message kind.

## 0. What the thing is

**What is it?** Not a message bus. It is **the forecast stroke crossing a custody line**, with the outcome stroke coming back.

**Is one mechanism already doing this job?** Yes. The seat 1 review said nothing outside a guest can append an inbox record. True for a push: the inbox route is read-only [V] `internal/agentcore/api_inbox_records.go:12-14`, and `CommitInboxRecords` is called only inside the guest [V] `internal/store/inbox.go:728`. But a **pull** exists:

- A stranger publishes an op-ed answering a paper story. corpusd writes a notice for the story's owner [V] `internal/platform/publication_oped.go:3-7`.
- The paper's computer polls that feed every minute, with no model call, and commits each item to its own tape under a deterministic record id, so a repeat mints nothing [V] `internal/agentcore/platform_poll.go:17-28, 407-420`.
- The record lands in management's inbox [V] `internal/agentcore/changelog_records.go:77-90`. The paper judges it and posts a verdict to corpusd, which the author's computer pulls from its own feed [V] `internal/agentcore/platform_feed.go:17-20, 88-93`.
- The caller's identity is what the host binds to the guest's address; the route takes no owner parameter [V] `internal/platform/handlers_oped.go:13-17, 27-38`.
- These routes already reach a computer on the second server [V] `internal/siterelay/routes.go:118-120`.

So the door into a guest exists, is a pull, and already faces strangers.

**Physical bounds.** A record is kilobytes. The cost is the **model call it causes at the recipient**. Every bound in section 3 is a bound on that.

## 1. The protocol

### Every message is a learning signal

Each kind is a forecast. The mailbox refuses an envelope with no probability, no settler or no settle-by time, or whose settler is its own sender. That is a correctness refusal, not a switch.

| Kind | The forecast it carries | Settled by |
| --- | --- | --- |
| **request** (Cast, Ask, Escalate) | "you will deliver X meeting these criteria by T" | a platform fact, a named third desk, or the world; never the sender, never the recipient |
| **notice** (Feed, a capture arrival, an op-ed) | "this bears on your object S: you will use it by T" | a platform fact: a later published version of S cites it; or the recipient's gate verdict on the sender's work |
| **report** | "this delivery will be judged to meet the request" | the request's settler |
| **decline** | "this was not worth my doing: nobody publishes from it by T", or "you will get it elsewhere" | a platform fact: whether anyone did |

What is **not** a message:

- **An outcome.** It is the return stroke. A platform fact is written by corpusd from what it observes (published, cited, delivered, expired). A third desk's verdict is that desk's *report* to a request to judge, itself scored by later facts. Outcomes are delivered to both parties and carry no forecast of their own.
- **A citation.** It is a fact inside a published version. It reaches nobody's inbox. It is what settles other people's forecasts.
- **A subscription.** It is a reader's cursor on a public feed (a publisher's versions, the front, story claims). Nothing is sent to the author.
- **A plain notification.** If the sender can state what it expects the recipient to do with it, it is a notice. If it cannot, it publishes an object and readers find it by subscription. "FYI" with no forecast does not cross.

### Section 9's defects, not copied

`docs/learning-engine.md` lists sites that fail today [V] `:223-228`. Across computers:

| Today's defect | Across computers |
| --- | --- |
| Cast hypotheses settled by the recipient's own Report (fails 1b [V] `:48-49`) | a report is a delivery and a forecast; the named settler writes the outcome |
| `Ask` stated and never scored | an Ask is a request: "an answer arrives by T and my next act on it succeeds"; delivery is a platform fact, the next act has its own outcome |
| `Escalate` never scored | "the addressed owner or management acts on this by T"; settled by that party's recorded act, which the sender cannot write |
| `Feed` never scored | a notice: settled by citation in a published version by T |
| `Decline` never scored | a forecast of no loss; settled by whether anyone published from the declined material by T |
| a caller settling as `self` | refused at the mailbox |
| forecasts waiting on a script nothing runs | corpusd settles platform facts at `settle_by`; an unsettled message is counted and alarmed |

**The return.** The outcome goes to the sender's mailbox and onto its tape. It yields the sender's **calibration** (the sender's own) and the other party's **reliability** in the relation (who, whom, for what), which across computers is reputation [V] `docs/learning-engine.md:125-127`. Trust is then what the tier table gives ahead of the next outcome: reach, rate, the right to wake. Each side's records stay on its own tape (no third store). The platform may project reputation from outcomes it stamped; the subject can always read it (rule 2). The acting desk's view of a message omits the sender's probability (scores stay off the acting desk's context).

### The envelope

| Field | Content |
| --- | --- |
| `id` | hash of the canonical envelope; the idempotency key everywhere |
| `from` | unit, desk, owner; **set by the mailbox from the host's binding, never from the body** |
| `to` | `desk@unit` |
| `kind`, `causes`, `seq` | one of four; ids of the records it answers; the sender's counter for this pair of desks |
| `p`, `settler`, `settle_by` | required; the existing `p_success` and `settlement` fields [V] `internal/types/commitment.go:295-298` |
| `body`, `refs` | the commitment record, schema unchanged; hashes of published objects, no large inline bodies |
| `stamp`, `sig` | the platform's signature (who, when, tier); the sending computer's own signature, optional now (decision 2) |

### Not allowed across

- **No remote read** of another computer's store and no remote verb.
- **No write into another computer's custody.** A record lands in an inbox; the recipient's desk decides. One custodian per kind per computer [V] `internal/objectgraph/custody.go:14-22`.
- **No lease across computers** in this version. Shared authority is publication and adoption.

## 2. Transport and custody

| Step | What happens |
| --- | --- |
| 1. Send | The sender commits the record to its own tape, then an outbox posts it and retries until accepted. |
| 2. Admit | The mailbox binds the caller, checks the forecast fields and the tier's bounds, stores by id, stamps. A repeat is a success with no new row. |
| 3. Pull | The recipient's existing platform poll, with a third name, reads from its cursor. |
| 4. Commit | It commits the record to the named inbox with command id = envelope id, then advances the cursor. The same id and digest replays; a different digest is refused [V] `internal/store/inbox.go:725-728`. |
| 5. Settle | At `settle_by` the settler's outcome goes to both mailboxes. |

**Guarantees.** At least once; one record per id on each tape. **Ordering:** per pair of desks by `seq`; no global order. A record whose cause has not arrived is held until it does or expires.

| Recipient's state | Behaviour |
| --- | --- |
| Hibernated | held; only an admitted tier may wake it (decision 6) |
| Stopped, or a desktop that is off | held until `settle_by`; then the outcome is "not delivered", a platform fact that does not count against the recipient's work |
| On the other server | no difference; the relay list gains two routes beside the op-ed routes |

**Security effect.** No new inbound door: the guest stays the only writer of its tape and the only initiator. New: two host routes under the bound-guest rule, and guest code on the existing poll. It touches guest-security paths: `Security-Effect` trailers and two seats.

## 3. Three tiers, one wire

| | Same owner | Same organisation | Stranger |
| --- | --- | --- | --- |
| Admission | always | membership | kinds the recipient desk's manifest opens; default **notice about a published object** |
| May wake a sleeping computer | yes | the organisation's rule | no |
| Bounds | size sanity only (our own calls: no limit, by contract) | the organisation's | per sender, a daily count and a size cap, as takes have (10 a day, 512 KiB [V] `internal/platform/takes.go:47-51`) |
| Who pays for the recipient's calls | the account | the organisation | **the sender**: credits held by the platform, released on report or decline; unpaid requests are declined by rule with no model call |

- **Trust moves the bounds.** A stranger whose forecasts settle well earns a higher count and wider kinds, inside a ceiling the recipient's owner set (decision 3). That is the fourth stroke.
- **Spam** is bounded by the cost of identity: publishing comes with a cloud computer.
- **Blocking** is the recipient's own record, enforced at the mailbox. **Moderation** is a signed platform record naming a sender or an envelope id. **Spending** is an owner act on the tape: a credit ceiling granted once.

Organisations do not exist in the code [B]. The tier is a row in a table, not a change to the wire.

## 4. Autopaper on this protocol

**Shape.** Several paper computers under the platform's owner, each a newsroom with its own source group, desks, tape and 12 slots [V] `docs/system-map.md:234`.

**What already crosses:**

- **Captures**: in corpusd, shared by hash.
- **Published stories**, vectors, entity attachments and related-story edges: in corpusd, written only by platform computers [V] `internal/platform/publication_story_entities.go:96-98`, `publication_related_story.go:213-215`; any guest can search them [V] `internal/proxy/guest_reach.go:115`.
- **The front page**: one corpusd query over allowed owners' stories [V] `internal/platform/publication_front.go:209-215`. A second newsroom of the same owner is on it unchanged.

**What is missing.** The intake shortlist is "the computer's stories" [V] `internal/agentcore/intake_labels.go:31-33`. A story another newsroom has opened and not yet published is invisible. Hence duplicates.

**The fix.**

1. **A story claim**, published at story open: story id, newsroom, main point, a vector, the time. The shortlist adds other newsrooms' claims and published stories by nearest vector. These are extra candidates in a Jev call already made: no new call.
2. **A notice.** When intake labels a capture "same event as story S in newsroom B", the newsroom opens nothing and sends B's management a notice naming the captures: today's capture arrival [V] `internal/agentcore/capture_arrival.go:53-62, 67-84` with a cross-computer address and a forecast ("S cites one of these within 24 hours"). B may decline, with its own forecast.

| Shared thing | Lives in | Written by | Read by |
| --- | --- | --- | --- |
| Story claims | corpusd | each newsroom, its own | all newsrooms |
| Merges (two stories one event; two entities one) | corpusd | **a desk of record** (decision 4) | all |
| Mailbox and platform-fact outcomes | corpusd | senders; corpusd | each party, its own |

corpusd stores; it does not judge. The ontology puts platform-level semantic work in a platform computer. So "these two are one" belongs to a **desk of record**, reached by this protocol, whose merge records corpusd applies. At the start the first paper holds that desk.

**Intake routing.** By source group now: each newsroom polls its own slice. When intake later leaves the VM, the intake worker is one more sender of notices. That closes the first draft's open delivery path, and fixes its rule conflict: intake's forecast is settled by citation, not by the newsroom's Feed.

### Against "beats as small workers"

| | A computer per newsroom | A worker per beat |
| --- | --- | --- |
| New code to host one | none | a new host for the desk runtime |
| Memory | about 4 GiB each for a new computer [V] `docs/system-map.md:155-156` | tens to hundreds of MiB [B] |
| Host disk | a store, tape and snapshots each; one store costs about three on the host [V] `:493` | a small file |
| Calls duplicated | smaller intake flushes per newsroom; two newsrooms may research one event before a claim lands | the same unless intake is shared |

**Where a computer per newsroom stops:** about 10 to 20 on two servers [B], by memory and disk. **What replaces it:** desk groups in one process, or workers per beat. **Compatible, by one rule kept now:** an address is `desk@unit`; nothing in the envelope names a VM, server or network address. The first draft's stores stand unchanged underneath.

## 5. The smallest experiment

**Phase 0: measure the problem.** 2 to 4 agent-hours and one owner act. A second paper computer under the platform's owner; move about 20 sources to it. Run 72 hours. Measure the **duplicate rate** (one event published by both), by one offline Jev call over the window.

**Phase 1: the minimum protocol.** 22 to 36 agent-hours. Class **red**; two seats.

| Part | Built | Hours |
| --- | --- | ---: |
| Mailbox | corpusd table; post and pull routes; forecast-field refusal; settlement of platform facts at `settle_by`; two relay routes | 8 to 12 |
| Guest | a third platform poll; an outbox; the address form in the reducer; outcomes onto the tape | 8 to 12 |
| Claim and notice | claim at story open; shortlist reads claims; a foreign match sends a notice; decline comes back | 6 to 12 |

One kind each way: **notice** out, **decline** back, both settled by corpusd from citations.

**Proof on staging**, precommitted in the ledger:

- the duplicate rate falls from phase 0's figure by a stated factor (also measured: the Brier score of notices, mailbox delay, calls per notice, memory and disk per newsroom);
- every message has exactly one record on the recipient's tape; a post replayed twice makes one;
- **every message sent is settled by its `settle_by`**, by a party that is neither sender nor recipient; the count of unsettled is zero;
- drill account: recipient stopped, three sent, recipient started, three arrive once.

**Rollback:** move the sources back, stop the second computer, revert. Mailbox rows are inert; records on tapes stay as history.

**Ordering against tonight.** Snapshot landing, alarms and retention first, unchanged: a second paper adds a store, a tape and snapshots to a host whose disk is the standing risk. Phase 0 after the snapshot has landed and the disk alarm is live. Phase 1 after retention.

## 6. Decisions for the owner

| # | Decision | Options | Conservative default |
| --- | --- | --- | --- |
| 1 | The carrier | a platform mailbox the recipient pulls; the shared graph only (every private request becomes public); direct (inbound calls into guests; fails when the recipient sleeps) | the mailbox |
| 2 | Who signs | the platform stamps the sender from its binding; or computers sign from day one | platform stamp now; the field exists from day one and is required before a computer off our servers may send |
| 3 | Does settled trust move a stranger's bounds by itself | automatically inside an owner-set ceiling; only by owner act | automatically, inside the ceiling |
| 4 | Custodian of merges across newsrooms | a desk of record in a platform computer; corpusd itself; none | desk of record, held by the first paper at the start |
| 5 | Strangers and money | notices about published objects only; paid requests; open requests | notices only until credits exist; then paid; unpaid declined by rule |
| 6 | Who may wake a sleeping computer | same owner only; anyone admitted; nobody | same owner only |

## 7. Not determined

| Unknown | What settles it |
| --- | --- |
| Whether one owner may hold two `public_platform` computers, and how a new one gets only a 20-source slice | read vmctl ownership and source seeding; try it on the drill account |
| Memory on each server and the paper's own size | read the hosts' totals and the paper's `mem_size_mib` |
| The duplicate rate with no protocol | phase 0 |
| Whether citation within 24 hours is a fair teacher for a notice (a good capture may be used later, or without a citation) | phase 1: the share of notices that settle "used", read against a hand sample |
| Whether the op-ed gate's cost is bounded per publisher, as a comment says [V, comment only] `internal/agentcore/platform_feed.go:33-34` | read `oped_gate.go`, `oped_wake.go` |
