# Learning for the paper, the edition and the radio desk: what exists and what to build (2026-12-08)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on its decisions section

Draft, not reviewed to acceptance. Written under [the owner's direction of 2026-12-08](owner-direction-autopaper-scale-and-learning-2026-12-08.md). Read with the data architecture and desk protocol drafts of the same date; where they disagree the later owner words win.


Read-only audit of the tree at `origin/main` 1d84a8e5b. Nothing was run, built or changed. Paths are relative to the repository. Marks: **[V]** read in code, **[D]** read in a doc, **[U]** not verified.

## The answer

**Do we have docs for a plan? Partly, and none that is current.**

- **The radio desk has a plan, and most of it is built.** Forecast, outcome and lesson run. Trust does not. Whether the lessons help has never been measured (ledger claim C120 is open).
- **The paper has no executable plan.** It has the theory, one campaign row with no goal file, and older designs. The best is forgotten: a say-do design of 2026-10-14 that no current doc cites. In code the paper learns nothing about a source, an entity, a story or its own front page.
- **The edition has no plan.** It is a topic list on the phone.
- **"Do-say" is not in `docs/learning-engine.md`.** It is in archived theory and in the October design, which defines it as you did today.

## 1. The docs

| Surface | Doc | Standing | What it is |
| --- | --- | --- | --- |
| all | `docs/learning-engine.md` (11-14) | governing | theory; sections 8 and 9 stale |
| all | `docs/design/desks-and-engine-2026-11-24.md` section 4 | governing | design: a forecast at every decision; mostly not built |
| all | campaign rows "the learning system for the paper and the radio", "1.10" (11-27) | governing | rows only, no goal file |
| paper | campaign row "1.3 Autopaper's lesson and trust strokes" (11-27) | governing | one sentence, no goal file |
| paper | `docs/reports/claims-events-entities-ontology-2026-10-14.md` | design only, panel-reviewed | **the say-do design**: claims, attribution, settlement, say-do (section 7), slices E0 to E8. Only an offline lab exists (`internal/claimslab/doc.go:1-6` [V]) |
| paper | `docs/design/autopaper-learning-materiality-2026-11-04.md` | undecided | design note; nothing built |
| paper | `docs/design/first-design-2026-11-22.md` sections 4, 6 | governing where not overruled | the root predicts; "only captures settle". Its offline test failed (C192) |
| paper | `docs/definitions/choir-records-and-measurement-2026-11-23.md` | reviewed, incomplete | goal file: the decision record; R0 on main |
| paper | `semantic-layer`, `entity-layer` (11-20) | superseded in part; undecided | no reliability, no "believed when" |
| radio | `docs/design/autoradio-learned-document-2026-11-17.md` | governing | design: notebook, takes, trust (section 8) |
| radio | `docs/definitions/choir-autoradio-learning-loop-2026-11-18.md` | cleared, incomplete | goal file: trust (L8) not done |
| radio | `docs/reference/AUTORADIO-NOTEBOOK.md`, `AUTORADIO-TAKES.md` | stale headers | as-built pages |
| edition | `docs/reference/AUTORADIO-EDITION-PICKS.md` | built | the topic list. **No learning plan exists** |

## 2. As built today

| Stroke | Paper | Edition | Radio desk |
| --- | --- | --- | --- |
| Forecast | **partly**: desk requests only | **not built** | **built** |
| Outcome | **partly**: judges score desk reports; the world settles nothing | **partly**: only the DJ's entries count | **built**, passes rule 1 |
| Lesson | **not built** | **partly**: topics enter the notebook | **built**, unmeasured |
| Trust | **partly**: per-desk lease length; nothing per source or entity | **not built** | **not built** |

**The paper [V].**
- **Claims settled by the world:** none. Nothing extracts a dated claim, matches a later capture to it, or settles on expiry.
- **Per-source score:** none. The 253 sources carry static fields no code reads to choose context. `RulePrecommitSayDo` (`internal/types/commitment_rules.go:987`) scores our own engineering desk and has no caller.
- **Importance:** a host timer asks one model for 1 to 10 against a rubric (`internal/frontimportance/scorer.go:626-650`). Nothing checks it. Rows are **deleted after 14 days** (`scorer.go:43-45`).
- **Front page:** importance × depth × decay (`internal/frontrank/rank.go:216-290`). Each change of our first page is recorded (`internal/platform/front_render_record.go`), so its history can be scored.
- **Reader signals:** the paper reads none.
- **The root Texture:** built, off by default (`internal/store/computer_setting.go:127,190`), sent back six times. It predicts nothing.

**Attribution today [V].**
- A capture records the feed it came through and the item's address (`internal/sources/types.go:111-120`). Its "outlet" is the domain of that address (`internal/platform/capture_ready.go:128,289`).
- So a link aggregator's item usually resolves to the original publisher by luck of its link. A Telegram relay resolves to the channel. **Nothing records "came through X, said by Y".**
- The graph has edges capture to source (`captured_from`), story to capture (`cites_capture`), story to earlier story (`relies_on`, read by nothing), story to entity (`mentions_entity`) (`internal/objectgraph/registry.go:355-372`). **No node is a claim. No edge says who said what.**
- Aggregators: at least 10 of 253 by name (an event stream, link aggregators, a regional roundup) [measured by name]. A further 73 Telegram channels and 27 social accounts often relay [estimate]. The source table has no field for it.

**The edition [V].** A topic file on the phone, merged into the notebook. The edition text sent to the DJ is hard-coded empty (`mobile/AutoradioLab/radio-bridge.ts:195`). Candidates are the paper's first 40 in the paper's order (`radio-writer.ts:41`). Stories the phone places itself carry no forecast, so playing them teaches nothing.

**The radio desk [V].** One `p_heard` per segment (`internal/agentcore/api_autoradio_programme.go:965`). Only the listener's end-of-segment act settles (`api_autoradio_settle.go:91-110`). Lessons cite two settled claims, live in "My notebook", are editable, and are read by the next call with "heard h of m" (`internal/notebook/notebook.go:270-287`). Gaps: a replayed skip stays false (`api_autoradio_settle.go:139-141`); nothing calls the take outcome (`internal/calibration/autoradio_take.go:34`); nothing is forecast on the device.

**Section 9 of the theory, re-checked.**

| It says | Now |
| --- | --- |
| fourteen forecast sites | **17** |
| radio: only the forecast is built | **stale** |
| never scored: Ask, Escalate, Feed, Decline, lease requests, install review | **still true** (`internal/agentcore/rlm_reduce.go:1562-1584`, `internal/lease/lease.go:304-345`) |
| self-settled: `verify_pass`, Cast hypotheses, `/api/precommit`, the Claude ledger | **still true** |
| the self-settlement guard reads a field with no writer | **still true** (`internal/trust/extract.go:264-269`) |
| lesson: unused fields, empty Pack, digest to engineering only | **still true** |
| trust reads accuracy only | **changed**: also breaker trips and your gate answers |
| the gate enforces only on third-party desks | **still true** (`internal/agentcore/act_gate.go:89-96`) |

## 3. "Every message must be a learning signal"

A message passes when it carries a forecast, another party settles it, the result returns to the sender, and it moves trust.

| Message | Forecast | Settled by another | Returned | Moves trust |
| --- | --- | --- | --- | --- |
| Cast `p_success`; delegate and research sub-call | yes | yes | **no** | yes |
| Radio `p_heard` | yes | yes | yes | **no** |
| Engineering rule forecast; Texture write | yes | yes | partly | **no** |
| Cast hypotheses; management's round predictions; `/api/precommit` | yes | **no**: recipient or self | partly | no |
| Ask; lease request; Escalate; Feed; Decline; Report; install review | yes | **no**: nobody | no | no |
| Notice and capture arrival; op-ed and feed records; Retract; Disagreement; steer and topic pick; take published; story version | **no** | | | |

**Of 21 kinds, none passes all four; three pass three.** The fixes are one rule, applied everywhere: a message names its settler when sent, the settler is host code or a third party, the score comes back at the sender's next decision, and a message with no possible settler carries no number.

## 4. The plan

### What is learned

**Trust, as a do-say score.** For any actor: how far what it says matches what then happens. Forecast, outcome and lesson exist to produce it.

| Level | Whose say | The teacher | Read by |
| --- | --- | --- | --- |
| Paper | a source; an entity | the corpus: later captures from independent origins | story writing, source choice, the front, listeners |
| Paper's root | its forecasts: what comes next, what will be prominent | the corpus: how many independent origins carry an event, and when | the front, research spend |
| Edition | the listener's asks; the personal root's forecast per story | what the listener then plays | candidate order |
| Radio desk | the DJ's `p_heard`; a lesson line; a take's publisher | the listener's act | room given to the DJ, a line, a voice |

Two rules hold at every level. **Host code settles, never a desk.** The paper's own stories never count as evidence.

### Attribution: the structure trust hangs on

A score attached to a relay teaches nothing. So the chain of who said it is part of the object graph, not a side table.

| Node | Edge | Says |
| --- | --- | --- |
| capture | `relayed_by` → source | the feed or aggregator it came through |
| capture | `published_by` → source | the original publisher |
| **claim** (new node: "X said Y at T", with the verbatim span) | `stated_in` → capture; `said_by` → entity or source; `cites` → document | who is answerable |
| story version | `rests_on` → claim | what the story depends on |
| take | `cites` → story or claim | the same, for a person |
| settlement | `settles` → claim, with its evidence captures | the outcome |

- **Scores hang on source and entity nodes.** The originator carries the claim's outcome. A relay is scored only on what it is responsible for: selection and timeliness.
- **A settlement travels along the edges.** It moves the originator's score, and every story that rests on that claim shows it.
- **"N independent sources" counts original publishers once each**, however many relays carried them.
- **Custodian:** the corpus service on the host, as for entities today. Desks propose through records; host code writes. Extraction is one model call per capture batch in the capture path; a quote that does not match the capture is dropped.
- **Bi-temporal and kept:** each row carries when it was true in the world and when we recorded it. A correction adds a row. Retention never touches it.

### By whom: the root, at each level

The root holds the whole view, states the forecasts and is woken when they settle.

| Option for a paper of several computers | Verdict |
| --- | --- |
| One root over everything | the single writer again |
| A root per newsroom only | no home for the front or for merges |
| **The same thing at each level**: a root per newsroom for its beat; the paper's root one level up in a platform computer, reading only what newsrooms publish plus the scorecard, speaking to newsroom roots by records | **recommended** |

- **Custodian of:** the paper-level forecasts, the front's steering, merges across newsrooms (the protocol draft's "desk of record").
- **Not custodian of:** stories, the graph, counts or scores. It sees totals, not captures. The front is a host render that runs when the root is down.
- **The recursion holds:** a person's root predicts its owner; an organisation's root sits over its members' computers.
- **No first step waits for the root.** The teacher is built first, in host code.

### The front page

The front is a commitment to carry what is heard around the world. A key event is one many independent sources carry. So the front is a filter on the corpus, and the corpus scores it: for each key event, did we carry it, at what rank, how early. Reported beside it: sources per event, and how that grows with the corpus. Aggregators are part of this signal: their selection is a view of what is heard. Later-settled importance is tracked, not used as a correction.

### Through what protocol, kept where

- **Precommitment records, unchanged on the wire.** Across computers: the request names its settler; a report is a delivery; a notice carries a host-settled forecast ("used or corroborated within H hours").
- **The scorecard** (forecast and outcome pairs, lessons, scores) leaves the tape for its own permanent table before any retention runs. Today one deletion exists: the 14-day drop of importance scores.
- **The kept cross-newsroom layer** is this graph: sources, entities, claims, settlements, what was believed when. Newsroom stores can then be small and rebuilt.

### The first full cycles, in order

Fastest teacher first.

**1. Radio desk (12 to 16 agent-hours, red).** Add trust. A lesson line whose forecasts do worse than the rest is retired by rule; a line at 10 or more is offered for promotion. The take outcome is wired, so a publisher's record fills. A replayed skip re-settles. Settle C120.
*Proof:* `scripts/prove-autoradio-learning` with a trust phase on the drill account.
*Next:* a real listener's 60 forecasts; then a forecast on the device.

**2. Edition (14 to 20, red).** Every story played is a settled forecast: a phone-placed story gets a baseline forecast (that topic's heard rate) on the person's computer, settled by the same act. The notebook shows each ask with its record ("heard 2 of 9"): the listener's own do-say, theirs to read and edit. Candidates are ordered by it.
*Proof:* a scripted session on the drill account moves a topic's rate and the next order changes.
*Next:* the personal root forecasts per story against that baseline; then reading and podcasts settle too.

**3. Paper (40 to 55, red).** Do-say for a handful of sources, attributed to the original publisher.
- Attribution first: `relayed_by` and `published_by` on every new capture.
- Say: a capture's report that an event happened. Do: at least N other original publishers carry it within H hours. Host code counts.
- The same table scores our front: recall, rank and lead time against the key events.
*Proof:* a read route on staging: for at least five original publishers, corroborated share, lead time, n of at least 30 and an interval; the day's key events with sources per event and our front's row; a hand sample of 30 settlements agrees on 24.
*Next:* claim nodes and entity do-say in shadow (dated commitments, quote-matched, settled from later captures, "not observable" where we do not cover the actor). *Then:* the scores are read by story writing, source choice and the front; importance becomes the root's forecast, scored against "what is carried now stays carried".

**Against gaming.** An actor who says only safe things reads "n too small" or "uninformative", never "reliable". Skill is against a base rate. Vague claims are counted as not checkable. Several measures, each with its denominator.

**Named later items.**
- Per-message fixes: return scores in the pack; named settlers for Ask, Feed, Decline and lease requests; recipients stop settling (30 to 42).
- Reference outlets' homepages captured with rank.
- Forecasts on the device for signed-out listening.
- Update `docs/learning-engine.md` sections 8, 9 and add do-say and attribution.

**Total for the three first cycles: about 65 to 90 agent-hours.**

## 5. Decisions for you

| # | Decision | Default if you say nothing |
| --- | --- | --- |
| 1 | The paper's first say | a source's report settled by independent corroboration; entity commitments second |
| 2 | Named people | sources and organisations first, internal only; people in public roles later, under the October design's bar (verbatim quote, readings shown, right of reply) |
| 3 | Custodian of attribution and scores | the corpus service on the host; append-only; exempt from retention; readable by whoever it is about |
| 4 | The root across computers | the same thing at each level; the old root-desk code stays off until the new root replaces it |
| 5 | Does listening ever reach the paper | no. The paper's teacher is the corpus; listening stays on the person's computer unless they publish |

## Not verified

- Whether a real listener has settled any forecast, and whether the notebook is deployed: the docs disagree; no ledger was read.
- **Sources per event today**, and so whether 253 sources give enough breadth. It needs a count on the host. One reading: about half of publish holds were for fewer than two outlets [D].
- How many aggregator items already resolve to the original publisher's address.
- Whether the paper's desks have enough settlements for the trust view to move anything.
- Whether Feed and Decline act outside their records; whether management sees how its predictions settled.
- The agent-hour figures are estimates. Line numbers came from search agents; ten were re-read by hand and held.
