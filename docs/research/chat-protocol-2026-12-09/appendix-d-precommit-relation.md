# D. Chat protocol and the desk-to-desk precommitment protocol: how they relate

One researcher's page for [the chat-protocol report](README.md), read-only, 2026-12-09. Kept as written apart from local paths; the lead's synthesis, and where it differs from this page, is in the report. Proposals here are the researcher's.


Researcher D, 2026-12-09. Reading only. Repo read: lane `chat-protocol-research` at origin/main (L = that lane root). Paths below are relative to L. Status words: BUILT (code read), DEPLOYED (a doc with evidence says so), DESIGNED ONLY, UNVERIFIED. "Inferred" marks my reading, not a source's statement.

## 1. Answer in ten lines

1. A precommitment record today is `types.CommitmentRecord` (`internal/types/commitment.go:252`), stored as an object-graph object of kind `choir.commitment_record` on ONE computer's tape and `state.db`, addressed to an inbox on that same computer. BUILT.
2. No cross-computer or cross-VM record exchange exists in code. The owner's phrase "desk-to-desk (cross-vm)" names a DESIGN (draft, undecided, 2026-12-08) not a built thing. The nearest built thing is a guest PULL of platform feeds (op-ed and notice feeds) that commits items to its own tape. No push, no desk-to-desk address, no signature.
3. The desk protocol lock (`internal/deskprotocol`, version 20.0.0 at `version.go:7`) is the contract between desks INSIDE one computer. docs still say 14.0.0 (`docs/learning-engine.md:303`, practice doc section 3): stale.
4. Which guarantees are enforced: a request (Cast, Ask, Escalate, Feed, Decline) is refused unless it states `p_success` in [0,1] and a `settlement` (`rlm_reduce.go:278-289`). Provenance is stamped by the reducer, not the cell. Custody is enforced for package kinds and only counted for built-in kinds. Who settles is NOT enforced against the settler being the recipient (`settlement: "recipient"` is allowed). Reply and Report carry no forecast.
5. The system-map sentence "Desks talk only through records does not hold" is mostly right in effect but imprecise in mechanism: Feed, Decline, Delegate and Cast do mint records (`rlm_reduce.go:1576-1590`); what is outside records is `choir.Research` (a host verb that spawns children) and host-minted arrivals. See 2.1.
6. A chat message is the opposite shape: free text, many readers, no forecast, no settlement. It cannot be a precommitment record without destroying the "hard property" the 2026-12-08 draft states for the cross-computer protocol ("a message is valid only if it carries a probability about an outcome its sender cannot write").
7. The owner has said, 2026-12-08, "every message must be a learning signal" and the vision doc says "Not chat-first" and "multiplayer happens between computers through publication and adoption". A chat protocol sits against both unless it is built as a surface over records, not a replacement for them.
8. Recommendation (PROPOSAL): design (ii), two protocols sharing identity and a signed envelope, with a hard bridge rule: an agent's chat message that makes a commitment must carry or be followed by a record reference, and a desk acts on a room only through records. Separate payload families, one envelope, one identity. Details in section 5.
9. Strongest argument against: two protocols means two lock/version regimes and two custody stories, and a bridge rule that cannot be enforced on free text (an agent can promise in prose). Section 5.
10. Unknown: whether a Choir computer can authenticate to a service VM at all today (the service VM design says a service has "no identity toward the gateway, corpusd or maild"), and what the owner wants for E2EE with agents that must read the room.

## 2. Findings by question

### 2.1 What a precommitment record is today (BUILT unless marked)

| Fact | Status | Evidence |
| --- | --- | --- |
| Type is `CommitmentRecord`, persisted as object-graph kind `choir.commitment_record` ("never a third store") | BUILT | `internal/types/commitment.go:12-16, 252`; `internal/store/inbox.go:537-545` (`lifecycleObject(ogKindCommitmentRecord, ...)`) |
| Wire names: `schema_id`, `record_id`, `prediction`, `observation`, `scores`, `discrepancy`, `provenance` (required five); optional `precommit`, `resolve`, `disagreement`, `kind`, `directive`, `p_success`, `weight`, `impact_class`, `settlement`, `materiality_procedure`, `weight_zero`, `inert_flags`, `subcall`, `addressee`, `evidence_refs`, `parent_id`, `child_ids`, `related_ids`, `emitter_kind`, `computer_id`, `subject_refs`, `inbox`, `sender_inbox`, `inbox_seq`, `conversation_id`, `round`, `final`, `cast`, `report`, `support`, `captures`, `disposition`, `task_outcome`, `job`, `calibration`, `changelog`, `oped` | BUILT | `commitment.go:252-420` |
| Provenance wire names: `agent_id`, `model_id`, `context_ref`, `committed_at`, `resolved_at`, `acting_task`, `acting_run_id`, `desk`, `run_id`, `origin`, `prompt_version`, `labels`. Desk, run, origin, prompt version and labels are stamped by the reducer; a cell cannot set them | BUILT | `commitment.go:~170-205`; `request_record.go:134` (`cellForbiddenRequestKeys`); practice doc section 2 |
| Request fields: `p_success`, `weight`, `impact_class`, `settlement`, optional `questions` | BUILT | `internal/types/request_record.go:113-122` |
| Record kinds: `precommit`, `report`, `resolve`, `disagreement`, `directive`. Directive subtypes: `escalate`, `cast`, `retract`, `feed`, `decline`, `notice` (system only). Staged intent kinds also include `ask`, `reply`, `cancel`, `restate`, `delegate`, `object_put` and others | BUILT | `commitment.go:36-46, 55-72`; `internal/yaegikernel/intent.go:22-106` |
| Emitter kinds: `agent`, `owner`, `edition`, `source`, `system` (open enum in the lock) | BUILT | `commitment.go:571-581`; `deskprotocol/roots.go:149` |
| Who may write: the reducer commits what a cell staged; the cell cannot name the writer. Engineering may only reach Texture through management; one engineering Cast per cell. Outside the desks, an API-key caller may write claims and settlements through `/api/precommit` | BUILT | `rlm_reduce.go:120-140`; `internal/agentcore/api_precommit.go:12-27` |
| Who settles: the field `settlement` is `"recipient"` or a rule kind. A recipient settling the sender's forecast about the recipient's own work fails rule 1b; the code allows it. `/api/precommit` lets the caller settle as `self`. The learning-engine page lists these as defects | BUILT (allowed) | `request_record.go:107-109, 164-168`; `docs/learning-engine.md:222-229` |
| Reply is staged with no `Req`; a Reply is recorded as kind `report`, linked to the Ask by `related_ids`, and the reducer derives the resolve. Report requires a claim or packet only | BUILT | `rlm_reduce.go:311-316, 1591-1602, 337-341` |
| Storage: object in the computer's store (a projection of the hash-chained tape; the tape is the durable truth) | BUILT; the tape/projection split is from `docs/system-map.md` section 3 | `internal/store/inbox.go:536-600`; system-map section 3 |
| Lifecycle: a conversation has one open round; a Cast opens it, only the round's recipient may send the final Report; the store stamps `inbox_seq`, `conversation_id`, `round` | BUILT | `internal/store/inbox.go:289-310`; `commitment.go:~344-360` |
| Wake: committing a record writes an actor wake outbox object `inbox:<inbox>:<seq>` in the same batch, unless the record is a system record not on the waking list or the inbox is `source:` | BUILT | `store/inbox.go:578-596`; `store/management_tasks.go:78-103` |
| Wake runs the desk: `WakeRecordsInbox` starts a turn if the desk has unread records and no active run. A package desk wakes the same way | BUILT | `internal/agentcore/inbox_records.go:1083+`; `desk_app_wake.go:11-17` |
| A crash restart closes open rounds and leases and resumes nothing | BUILT (CLAUDE.md, practice doc section 12) | `agentcore/leases.go:56-72` |
| Leases: a lease is a `choir.lease` record; the request is itself a scored precommit; duration set from posterior lower bound; ends at run end, boot, owner revoke | BUILT | `agentcore/leases.go:74-90`; `internal/lease/`; practice doc section 4 |
| Custody: one custodian per kind, checked at registry load. Package kinds are enforced on write and read; built-in kinds are counted and allowed ("the enforce flip ... has not been taken") | BUILT; enforcement partial | `internal/objectgraph/custody.go:14-60`; practice doc section 5 |
| Reader gate admits a non-custodian only against a live lease held by the run | BUILT | `objectgraph/lease_gate.go:1-50` |
| Act gate: enforced only on third-party app desks; none exists. First-party desks are counted, not held | BUILT code; DEPLOYED effect none | `internal/actgate/gate.go:1-30`; `docs/system-map.md` section 4 "Not true" list |
| Trust: `trust.Derive` over evidence classes E1 to E8 (outcome, coverage, fidelity, refusal, peer, owner, platform, cost); impact classes I0 to I4. "message a desk" is I1; "effects on other users" is I4 | BUILT | `internal/trust/evidence.go:18-25`; `impact_table.json:1-10` |
| Forecast is scored only where a teacher exists. Ask, Escalate, Feed, Decline and lease-request forecasts are "stated and never scored"; `verify_pass` and Cast hypotheses are settled by the party itself; the lesson stroke is "not built" for desks (the Autoradio notebook is the first, deployed on d@e per current-architecture line 135) | BUILT/UNVERIFIED as of 2026-11-14 | `docs/learning-engine.md:219-243`; may have moved since: I did not re-read each site |
| Protocol lock: `internal/deskprotocol` extracts the surface and a CI job refuses a change that moves it without a bump; locks are append-only; version 20.0.0, locks 1.0.0 to 20.0.0 exist | BUILT | `deskprotocol/version.go:7`; `deskprotocol/lock/` listing; `doc.go` |
| What the lock covers: staged intents, commitment records, work item and trajectory lifecycles, verbs, transition tables, broker wire. It records no allowlist of who may address whom | BUILT | `deskprotocol/doc.go:1-12`; `roots.go:62-` |

Correction/confirmation of the system-map line "Desks talk only through records does not hold: Research, Feed, Decline, Delegate and host-minted arrival Casts are direct host actions" (`docs/system-map.md` section 4 "Not true"):

- Feed and Decline: CONTRADICTED in the narrow sense. They are typed request kinds that must carry `p_success` and mint a `directive` record (`rlm_reduce.go:278-304, 1576-1581`). They are also host actions (captures move), and they are never scored. So they are both a record and a direct effect.
- Delegate: a staged intent reduced only by the records route, opens management tasks each with a Cast record into a task inbox (`intent.go:90-94`, `rlm_reduce.go:220-231`). A record, plus a host effect.
- Research: `choir.Research(children)` is a verb in the cell surface (`yaegikernel` ChoirScope list). The practice doc says every child-agent call is a Cast record (`subcall_record.go`). I did not read the Research verb body; UNVERIFIED whether the child spawn is itself record-gated.
- Host-minted arrival Casts: system emitter records (`EmitterKind=system`), confirmed in code (`types/commitment_*` files use `CommitmentEmitterSystem`). They are records but not written by a desk.
- Conclusion: the rule "only through records" is better stated as "every inter-desk act mints a record, and several acts also have a host-side effect that is not itself settled". The doc's headline is directionally right (the rule is not a closed guarantee), but the examples blur record and effect.
- Also not covered by records: the owner's human UI path, and the older "coagent-packet lifecycle" which system-map says is a second live control plane for management (UNVERIFIED share). `rlm_reduce.go:497` shows a free-text channel mailbox with `kind "channel"` still being read by `AssembleCellInbox`. So an untyped message path exists inside a computer today.

### 2.2 Cross-VM / cross-computer exchange

| Fact | Status | Evidence |
| --- | --- | --- |
| No desk-to-desk record exchange between two computers exists in code. `EmitterKind`, `ComputerID` and `SubjectRefs` on the record are "reserved for records that will be scored across computers"; only system emitters set them today | BUILT as fields only | `commitment.go:339-346`; grep of non-test uses: only `types/*` system records |
| The design: "One protocol for desks in different computers", draft, standing "undecided", "not reviewed to acceptance". Address `desk@unit`; a platform mailbox in corpusd; sender posts, recipient PULLS and commits to its own tape under command id = envelope id; per-pair `seq`; at-least-once; no remote read, no write into another custody, no lease across computers | DESIGNED ONLY | `docs/design/desk-protocol-across-computers-2026-12-08.md:1-110` |
| Its envelope fields: `id`, `from` (set by the mailbox from the host's binding), `to`, `kind`, `causes`, `seq`, `p`, `settler`, `settle_by`, `body`, `refs`, `stamp`, `sig` (computer signature optional now) | DESIGNED ONLY | same, lines 75-85 |
| Its hard property: the mailbox "refuses an envelope with no probability, no settler or no settle-by time, or whose settler is its own sender". "FYI with no forecast does not cross" | DESIGNED ONLY | same, lines 17, 43, 57 |
| Owner words behind it: "the precommitment records protocol is of course correct ... every message must be a learning signal"; "multiple vms and the right protocol for desk-to-desk comms across vms. this is how users agents would interact as well" | quoted in repo, 2026-12-08 | `docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md` |
| Nearest BUILT thing: the platform poll. A computer polls corpusd feeds (`/internal/platform/opeds` every minute, `/internal/platform/notices` every 5 minutes, no model call), commits each item to its own tape with a deterministic record id, and posts a verdict to `/internal/platform/oped-verdicts`. The caller's owner is bound from the guest's address; the route takes no owner parameter | BUILT. Whether it runs in production today: UNVERIFIED (I found no deployed-proof doc) | `internal/agentcore/platform_poll.go:15-45`; `internal/platform/handlers_oped.go:13-38`; `internal/platform/publication_oped.go:1-8` |
| Those three routes are on the relay allow-list, so a computer on a site can call them | BUILT | `internal/siterelay/routes.go:118-120` |
| Transport/identity today for a guest: the guest reaches host services over its tap; host binds the caller by address (and by (site, address) for relayed guests); `hostlink` only retries refused dials | BUILT; relayed identity "deployed and in use" per current-architecture row line 125 | `internal/hostlink/hostlink.go:1-30`; `docs/current-architecture.md:125` |
| What the op-ed path is NOT: not desk to desk, not a push, not signed by the sender computer, not settled by a third party. A stranger publishes an object; the platform writes a notice for the story's owner | BUILT | `publication_oped.go:1-8` |
| Service VM: a platform VM kind with no ComputerID, owner, tape, session, gateway token or desks. "The service has no identity toward the gateway, corpusd or maild." Standing "undecided"; "Nothing here is built" (2026-11-28). Later a contract package and fakes exist (`internal/servicecontract`, `internal/vmctl/service_*`), the controller handlers are still stand-ins per revision 6. Mike is named as the second tenant; "long term Mike is an app agent inside a person's Choir computer (owner, 2026-12-01)" | DESIGNED ONLY (contract types BUILT, controller not) | `docs/design/service-vm-kind-2026-11-28.md:13, 120-170`; `docs/design/service-vm-contract-changes-r4.md` section 0 |
| So today a chat server as a service VM could not authenticate a Choir computer through any existing identity, and the computer's guest cannot be dialed from outside (the 12-08 draft keeps "the guest stays the only writer of its tape and the only initiator") | inferred from the two docs | see above |
| "mirrorgrant" and "hostlink" are unrelated to record exchange (a capsule package-mirror switch; a retrying client) | BUILT | file headers |

Plainly: cross-computer desk-to-desk does not exist in code. What exists is (a) a record format with reserved cross-computer fields, (b) a guest-initiated pull of platform feeds, (c) a relay that lets a site's guest call a listed set of host routes, (d) a design for a mailbox that generalizes (b).

### 2.3 What a chat message is, by contrast

(Inferred from the brief and from standard chat shape; nothing here is a claim about a source.)

| Property | Precommitment record | Chat message |
| --- | --- | --- |
| Body | typed, with forecast, settler, settle-by | free text plus attachments, reactions, replies |
| Readers | one addressee inbox, one open round | a room: N members, late joiners, history |
| Settlement | required for requests; owed an outcome | none; an agent may separately promise something |
| Ordering | per inbox `inbox_seq`, per conversation round | per room total order (or per sender causal); edits and deletes mutate it |
| Mutability | append-only; `retract` is a new record | edit, delete, redact; users expect it |
| Author | a desk or system, stamped by the host | a human or an agent, authenticated by identity |
| Confidentiality | owner-private labels, disclosure gate | E2EE wanted by the owner program |
| Cost model | the recipient's model call (12-08 draft: "a record is kilobytes, the cost is the model call it causes") | a message is cheap; an agent reply is not |

Existing fit: the record already has `conversation_id`, `round`, `inbox_seq`; but a conversation is a two-party stream with one open round (`store/inbox.go:289-310`), not a room.

### 2.4 Three designs (all PROPOSAL)

Common to all: a human or a Choir computer must have an identity in the chat service; a Choir desk never speaks as a human; a room is read by a desk as untrusted input.

How mail already works, as the nearest model: inbound mail lands in maild (`TrustStatus`, an untrusted source packet, attachments quarantined; `maild/ingest.go:15-35, 180-205`). Nothing in code wakes a desk on arrival (I found no maild-to-guest arrival path; UNVERIFIED by exhaustive search, but the Mail desk "no call seen", system-map line 4). A desk sees one email only if the owner asks: the cell calls `choir.RequestLease` with `grants:[mail.read]` and one ref; the request is recorded as a scored precommit addressed to the Mail desk; Mail's rule grants one email per task, per ref; `choir.ReadMail` serves it labelled `owner_private:mail` (`agentcore/leases.go:157-260`; `maildesk/maildesk.go:97-160`; `trust/impact_table.json` `mail.read` I1). Sending mail is I3 and goes through the disclosure/act gate (practice doc sections 6, 9). Mail is thus a custodian service reached through a lease, not a stream a desk reads.

#### (i) One protocol: chat as an untyped record kind

Envelope: the existing `CommitmentRecord` with a new kind `message` (or reuse the retired `note`). Fields: `record_id`, `kind=message`, `inbox=room:<id>`, `sender_inbox`, `inbox_seq`, `body`, `provenance`. No `p_success`, no `settlement`.

Rules: reducer's request validation (`rlm_reduce.go:278-289`) exempts `message`.
- Doctrine effect: breaks the rule "desks talk only through records" by making the record itself an unconstrained channel. A desk could use a room to delegate ("please do X") and pass grants in prose with no forecast and no settler; nothing in the reducer can tell a delegation from chatter. The 12-08 draft's hard property (no forecast, no crossing) is dropped by construction. The existing carve-out (the free-text `channel` mailbox at `rlm_reduce.go:497`) shows this already leaks inside a computer.
- Trust and learning: a message is not a forecast so no score; but it enters the trust views only through whatever other records cite it. A promise in a message is invisible to the engine.
- Participation: a desk would be a room member via an inbox; the room becomes a record custody question (one custodian per kind); every message wakes a desk unless filtered (`RecordWakesReader`, `store/management_tasks.go:78`), which turns a 50-person room into 50 wakes of model calls per message unless wakes are made opt-in.
- Lock cost: a new kind, an added enum value on a closed type is a MAJOR bump (`deskprotocol/doc.go` F8: closed enums classify a new value as major) so 21.0.0, and every message field becomes part of the inter-desk lock. Edit and delete do not fit append-only records.
- What breaks: the tape (every chat message becomes a tape event on every participating computer: unbounded growth against the paper's measured 2 GiB a day store problem), E2EE (records are readable by the host), erasure (the tape purge is per account), and the 12-08 draft's mailbox admission rule (it refuses unforecast envelopes).

#### (ii) Two protocols, shared envelope and identity

Envelope (PROPOSAL, extends the 12-08 draft's field list):

| Field | Meaning |
| --- | --- |
| `v` | envelope version |
| `id` | hash of canonical envelope (idempotency) |
| `from` | `{unit, actor, kind}` where kind is `human`, `desk`, `service`; set by the service from the authenticated binding, never the body |
| `to` | `desk@unit` OR `room:<id>` |
| `family` | `record` or `chat` (the discriminator) |
| `sig`, `stamp` | sender signature, service stamp |
| `body` | family payload |

Payload family `record`: exactly the 12-08 draft: `p`, `settler`, `settle_by`, `causes`, `seq`; the mailbox refuses an envelope missing them or settled by its sender.
Payload family `chat`: `room`, `seq`, `text`, `refs`, `reply_to`, `edit_of`, `deleted`, `mentions`, `commitment_ref` (optional). Rules: a chat message by a `desk` actor may not carry `kind` in {request, notice, report, decline}; it may `refs` a record envelope id.

Bridge rules (the part that carries the doctrine):
1. A desk's chat message is admitted only if the desk holds a room grant (a lease with a ceiling, like `mail.read`), and it counts as outbound (I3) or effect-on-others (I4): through the act gate. Nothing about its grant or obligation can be created in chat.
2. A message from a desk that matches a commitment shape (the same Jev System 1 call that already judges inertness could classify) is held until the desk files a record and attaches `commitment_ref`; otherwise it posts flagged "no forecast" (PROPOSAL; detection is fallible, see 5).
3. A record envelope can be echoed into a room as a `chat` card (`refs` its id): the room shows the record and its outcome when the settler writes it. The room does not own the record; the settlement stays on the two tapes.
4. A human's chat message carries no obligation: humans are not desks (but see 6, rule 1 for what agents may learn).
5. A desk reads a room only through a custodian lease, one room or one thread at a time, labelled `owner_private:room` or `world_untrusted` (for rooms with strangers). Same as mail.

- Doctrine effect: preserves "desks talk only through records" for work and promises, because the only way to cause another desk to act is a `record` envelope, and the bridge forbids chat from carrying that. It does not prevent a desk from saying "I will do X by Friday" in prose; rule 2 detects and holds, but detection is probabilistic, so the guarantee is weaker than the record path's refusal. Say so.
- Trust and learning: a chat message is not evidence about the world; it is evidence only through `commitment_ref`. A promise lifted into a record becomes a forecast with a settler other than the promiser; the room shows the card and the later outcome.
- Participation: a Choir computer is a unit with a signed binding; a desk joins as a `desk` actor; the custodian of room data is the chat service (a platform service or a Mike service VM), not a desk. The computer holds a local copy of what it was allowed to read, as a package kind `choir.app.<pkg>.room_message` if a desk wants durable memory (custodian: that package's desk).
- Lock cost: the chat family is a separate versioned schema, not in the desk-protocol lock. Only the shared envelope fields and the bridge rule are common. The desk lock moves minor (an optional `commitment_ref`-style field) at most. A second lock regime for chat, which does not exist today (`deskprotocol` is Go-extracted from Choir source; Mike is not Go as far as I know: UNVERIFIED, Mike repo not read).
- What breaks: needs an identity and signing story for computers that today have none toward a service (service VM design says none; 12-08 draft defers computer signatures). Sig on every message is new code on both sides.

#### (iii) Fully separate

A chat service speaks its own protocol with its own accounts; Choir computers participate as bots using an owner's API key, as an external agent would use `/api/precommit` today (`api_precommit.go`).
- Doctrine effect: the doctrine rule is not violated inside the computer, but it is bypassed: a desk in a room can delegate and promise to another computer's desk through a free-text channel the engine never sees. Nothing prevents it except that the bot has no desk grant. The learning engine gets no signal from the room.
- Trust and learning: no chat message becomes evidence; commitments in chat never become forecasts unless a person copies them.
- Participation: the computer's bot reads the room as a stranger would; the room is an external untrusted source like the web (`world_untrusted`).
- Lock cost: zero for the desk lock. Chat gets its own freedom.
- What breaks: the owner's "this is how users agents would interact as well" (a human's agents talking to each other would route through chat, outside the engine). Duplicate identity systems. Choir computers become second-class members.

### 2.5 Comparison

| | (i) one protocol | (ii) shared envelope, two families | (iii) separate |
| --- | --- | --- | --- |
| Doctrine "only through records" | broken by design | kept for work, probabilistic for prose promises | bypassed |
| Engine signal from chat | none unless promoted | via `commitment_ref` bridge | none |
| Desk lock | major bump, grows with chat | minor at most | none |
| E2EE feasible | no (host reads records) | yes for chat family, if service is not given keys | yes |
| Tape growth | every message on every tape | only records on tapes | none |
| New code | smallest | largest | medium (a bot adapter) |
| Needs computer-to-service identity | yes (not built) | yes (not built) | owner API key only (built) |

## 3. NOT FOUND / UNVERIFIED

- NOT FOUND: any code that sends a record from one computer to another computer or to a service VM. Searched `internal/`, grep for cross-computer, hostlink, mirrorgrant, siterelay, publication.
- NOT FOUND: a maild-to-guest arrival record or wake for inbound mail. Inbound mail is stored in maild only; desks reach it by lease.
- NOT FOUND: any signature on a commitment record (no `sig` field in `commitment.go`). The tape is hash-chained and host-receipted, from docs (system-map section 3), not re-read in code by me.
- UNVERIFIED: whether the op-ed and notice polls run on staging or the paper today. I read the code and the relay list, not a deployed proof.
- UNVERIFIED: the Research verb body and whether child spawn is itself a Cast record (practice doc says yes).
- UNVERIFIED: how much of the 2026-11-14 section 9 defect list (unscored Ask, Escalate, Feed, Decline) has changed since; I did not re-read each site.
- UNVERIFIED: whether Mike is Go and could import the desk-protocol extractor. Mike repo was not read.
- Doc drift: learning-engine and practice doc say lock 14.0.0; code is 20.0.0.
- Not read in depth: `internal/deskmcp` (broker for coding agents, bound by assignment, not cross-computer), `internal/coagentpacket` (report packet validator), `rlm_reduce.go` beyond the intent switch, `internal/lease/policy.go`, `docs/design/multi-host-2026-12-02.md`.

## 4. Questions for the owner

1. Is a chat message allowed to be a promise by a desk? Options: (a) never; desks may chat only through records echoed into the room; (b) allowed but must reference a record or be flagged; (c) free. Default: (b).
2. Does a Choir computer speak in a room as a unit with its own signing key, or only as its owner's bot? Options: unit key (needs the 12-08 decision 2 on signing); owner API key bot. Default: owner API key bot first, unit key later.
3. Should an agent read a room as a stream (every message wakes) or only on a lease, per thread, on request or mention? Default: lease per thread, wake on mention only. This avoids per-message model calls (CLAUDE.md: too many calls is a code problem, so the fix is to not wake).
4. E2EE with agent members: is an agent a key holder in the room (the room's content is then visible to that agent's computer and its model provider), or is the agent excluded from E2EE rooms? Default: agent is an explicit, visible member and a room with an agent is marked as not end-to-end private from that agent's provider.
5. Is chat history kept on tapes at all? Default: no; only records and explicit "keep" kinds.

## 5. Recommendation, strongest objection, conditions

Recommend (ii): one signed envelope with `family` = `record` or `chat`, shared identity and transport, separate payload rules, a hard bridge: desk acts only via record envelopes; chat cards can reference records and show outcomes. Reasons: (1) it keeps the owner's rule that a message that moves work is a learning signal, at the one place it matters; (2) it keeps humans' conversation free and E2EE-possible; (3) it does not widen the desk lock or tape; (4) it matches the 12-08 draft's own statement that a plain notification with no forecast should publish an object rather than cross, so chat is naturally a different family; (5) it parallels how A2A separates a stateless `Message` from a stateful `Task` (A2A, "Life of a Task": Message is "for immediate, self-contained interactions" and a Task is for "substantial, trackable work over a longer period"; read 2026-12-09, VERIFIED, https://a2a-protocol.org/latest/topics/life-of-a-task/), so the split is a known pattern, not a Choir quirk.

Strongest argument against: the bridge cannot be enforced on free text. An agent can promise or delegate in prose and my rule 2 relies on a probabilistic classifier, whereas the current record path refuses mechanically (`rlm_reduce.go:278-289`). If that enforcement is weak, design (ii) is design (iii) with a pretty envelope, and the doctrine rule is decorative in rooms. Also two families means two schemas to version and two custody stories, and neither the service identity nor the computer signature exists today, so the "shared identity" is the hardest unbuilt part.

I would change my mind: toward (iii) if the owner decides chat is only ever human-to-human plus owner-bot agents (no desk-to-desk through rooms), since then the bridge has nothing to guard and a separate protocol is simpler; toward (i) only if an inter-computer mailbox exists and the owner wants all messages to be forecasts (then a chat message with an empty forecast is a bug, not a feature, and the right answer is that humans are not subject to it, which makes (i) wrong again); toward a stricter (ii) if a trial shows prose promises by desks are rare and a classifier catches most.

## 6. Rules 1 and 2 applied to chat

Rule 1, "you do not mark your own work" (`docs/learning-engine.md:41-49`): 1a, the author of a forecast does not settle it; 1b, the party judged cannot write the outcome. In chat: an agent that says "I will do X by Friday" and then reacts to its own message with a checkmark or edits the room card to "done" has marked its own work. So: outcome cards in a room are written only by the settler named in the record, never by the room member whose work is judged; a room's reactions are not outcomes. Agents may not edit or delete their own commitment cards (append only for the bridge). Also an agent grading another agent's reply by reaction is a peer (E5) signal at most, not a settlement.

Rule 2, "nothing is held about you that you cannot read" (`learning-engine.md:51-65`): agents learning about room members (preferences, style, a "do-say" score for a person) must keep each such note readable by that member, in the same place the member can read, and a desk's lesson about a human cannot be hidden in the room custodian's private store. The owner's own quote says the rule covers the listener and, by symmetry, agents. Concretely: any per-member memory a desk writes from a room is a record the member can read and not write (the 2026-11-14 "readable is not writable" clarification); a held-out test may stay unseen only until its window closes. The existing code does not meet this fully even for the owner (section 9.1 of the learning-engine page lists the hidden sample, control arm and owner-only trust routes), so chat must not add a new hidden surface. Also: because chat has strangers, a lesson about a stranger needs a read route for that stranger, which does not exist (learning-engine open question 6, "the actor's read route").

## 7. Sources

Repo files read (L, 2026-12-09): `docs/learning-engine.md` (whole); `docs/archive/precommitment-records-practice-2026-11-08.md` (whole); `docs/system-map.md` (lines 1-330, section 4 rows); `docs/choir-doctrine.md` (lines 100-150, 405-470); `docs/choir-vision.md` (12-22, 132-156); `docs/agent-product-doctrine.md` (26-42, 232-242); `docs/design/desks-and-engine-2026-11-24.md` (1-60); `docs/design/desk-protocol-across-computers-2026-12-08.md` (whole); `docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md` (1-200); `docs/design/learning-paper-edition-radio-2026-12-08.md` (140-155); `docs/design/service-vm-kind-2026-11-28.md` (grep and 1-140); `docs/design/service-vm-contract-changes-r4.md` (whole); `docs/design/service-vm-build-plan-2026-12-06.md` (grep); `docs/current-architecture.md` (55-70, grep); `internal/types/commitment.go`; `internal/types/request_record.go` (110-170); `internal/yaegikernel/intent.go`; `internal/agentcore/api_precommit.go`, `leases.go`, `rlm_reduce.go` (120-345, 1410-1610), `inbox_records.go` (1020-1100), `platform_poll.go` (1-45), `desk_app_wake.go` (1-30); `internal/store/inbox.go` (280-310, 536-600), `management_tasks.go` (75-105); `internal/objectgraph/custody.go`, `lease_gate.go`; `internal/deskprotocol/doc.go`, `roots.go`, `version.go`, `lock/` listing; `internal/maildesk/maildesk.go`; `internal/maild/ingest.go`, `desk_seam.go`, `notifications.go`; `internal/actgate/gate.go`; `internal/trust/evidence.go`, `impact_table.json`; `internal/calibration/handler.go`; `internal/hostlink/hostlink.go`; `internal/mirrorgrant/grant.go`; `internal/platform/handlers_oped.go`, `publication_oped.go`; `internal/siterelay/routes.go` (110-125).

Web (read 2026-12-09): https://a2a-protocol.org/latest/topics/life-of-a-task/ , VERIFIED quotes in section 5. No other web sources. Not read: the Mike repository.

