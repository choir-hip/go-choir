# B. The product: what a DM and a group room are in a chat-agent app

One researcher's page for [the chat-protocol report](README.md), read-only, 2026-12-09. Kept as written apart from local paths; the lead's synthesis, and where it differs from this page, is in the report. Proposals here are the researcher's.


Researcher B, 2026-12-09. Area: the product. Nothing here is built; Part 2 is a PROPOSAL.

Mike is read at the Mike repository, git head 66b5b7f0 (dated 2026-10-31). Its docs say "State as of 2026-10-27". I read it strictly read-only. Every Mike claim below is marked BUILT only where I read the code (path and line given); DOCS ONLY where only a doc says so; NOT FOUND where I searched and found nothing. "Mike" paths are relative to the Mike repository.

## 1. Answer in ten lines

1. Mike already has shared threads: one `chats` row, extra people added by email grant (`chat_access_grants`), each message stamped with its author, one agent turn at a time per thread, "X is generating" shown to the others. BUILT. So a group room is not a blank-sheet object; it is today's shared chat with the missing parts added.
2. What is missing for a real DM or room: any human-to-human message that does not summon the agent except the `/nr` note (and that is refused while a turn runs), @mention, consent to join, live delivery of human messages, unread state, notifications, retention rules, and any way to find a person except by exact email. All NOT FOUND.
3. Today every member's send summons the agent, and the sender pays: their own stored API keys, or the deployment's server keys. The agent sees the whole active path with author names. BUILT (chat.prepare.ts, contextBuilders.ts).
4. Privacy of the summoner's world is half built. Private "app memory" is withheld from any shared-audience turn, by a data boundary and not a prompt (docs/memory.md:91; chat.prepare.ts:283). But the summoner's connectors (Slack, Gmail, Drive tools) are still loaded into a shared thread's turn (streaming.ts:640, 698). That is a leak path to close first.
5. Mike requires a workstation VM for every turn. In a shared thread the code runs in the starter's VM, and any other member's command waits up to 10 minutes for the starter to approve it. BUILT (chat.codeApprovals.ts). This is wrong for a DM; the default below is each summoner's own VM.
6. No push, no websockets, no presence beyond "generating", no read receipts, no typing, no block or report, no "delete for me", no retention or legal hold. The deletion policy is a draft for legal review and its holds are "proposed, not built".
7. Proposal: a room is a chat with `kind` dm or group and a member table with consent; one linear log; a human message never summons; `@agent` summons the mentioner's own agent; the summoner pays; the agent sees what the summoner sees, plus nothing private unless the summoner attaches it, and says what it used.
8. An agent message can never itself summon another agent turn without a human or a payer's standing grant in the causal chain. That bounds loops structurally, with no call quota.
9. A Choir computer joins as a member of kind "computer", speaking through its app agent, with evidence handles on claims. The room is untrusted input to the computer; it enters its tape only by the computer's own act.
10. Smallest version worth having: 1:1 DMs and groups of up to about eight inside one organisation, text and file references, @mention of your own agent, summoner pays, neutral push, unread counts, delete rules stated truthfully. No federation, no guests, no reactions, no threads inside rooms.

Unknown: whether Mike's tree-shaped history (per-user leaf pointers) behaves in a many-writer log (see 2.2); the repo's own licence terms for reuse of the protocol are not examined.

## 2. Findings by question (Part 1: facts about Mike)

Status words: BUILT = code read. DOCS ONLY = a doc says it, code not checked. NOT FOUND = searched.

### 2.1 What a chat is: tables, ownership, sharing

| Fact | Status | Source |
|---|---|---|
| `chats` row: id, project_id, user_id (creator, ON DELETE SET NULL), title, model, reasoning_level, org_id (requires a project), branch fields | BUILT | backend/schema.sql:2112-2133 |
| Sharing of a standalone chat = rows in `chat_access_grants` (chat_id, email, role owner/editor/viewer, created_by), unique per chat and email | BUILT | schema.sql:2153-2164 |
| A grant is written at once by the chat owner. It needs the recipient to already have an account ("doesn't have an account here"). No invitation, no accept step, no notice to the recipient found | BUILT | lib/contentAccess.ts:134-175; modules/chat/chat.sharing.ts:39-83 |
| Contrast: joining an organisation needs consent: an invitation row, expiry 14 days, and `org_members` appears only on accept | BUILT | schema.sql:408-436; docs/organizations.md:16-19 |
| Role ladder viewer < editor < owner; `content.edit` (editor) is what lets a person send into a chat; `container.delete` (owner) is what deletes it | BUILT | lib/permissions.ts:11-67; chat.routes.ts:631-650 |
| A chat inside an organisation project inherits project and org access; org admin and member both get Editor on org content (admin inherits Owner) | DOCS ONLY | docs/organizations.md:8-14 |
| People are identified by email; display_name is optional. No handle, no directory search, no contact list | BUILT | lib/userLookup.ts:1-80; NOT FOUND for any handle or directory |
| An org has exactly two roles (admin, member); the database keeps at least one admin | BUILT | schema.sql:329-396 |
| Anything creator-owned survives account deletion in an org project (user_id set null); a thread whose starter's account is gone cannot continue (its workstation went with it) | BUILT | schema.sql:2116-2118; engine/streaming.ts:159 |

### 2.2 Messages: tree, authorship, streaming, resume, attachments

| Fact | Status | Source |
|---|---|---|
| `chat_messages` is a tree: parent_message_id, role, content jsonb, files jsonb, citations, `author_user_id`, `origin` (for subagent reports); rows immutable, edits and regenerations insert siblings | BUILT | schema.sql:2275-2301, 2455-2459 |
| The reader's place in the tree is stored per person: `chat_leaf_state (chat_id, user_id)`. So each member has their own current leaf | BUILT | schema.sql:2461-2467 |
| A human note (`/nr`) is a user message with no reply asked. It is refused with 409 `turn_in_progress` while any turn runs, and it hangs off the poster's own leaf | BUILT | modules/chat/chat.notes.ts:18-62 |
| One generating turn per thread, fenced in Postgres (`claim_chat_turn`), 90 s lease renewed every 30 s; the claim records the actor and role | BUILT | migrations/20261010_01_firm_thread_handoff.sql:18-91; lib/turnClaims.ts:15-17 |
| Only the person who sent the turn can stop it (403 `turn_not_yours`) | BUILT | chat.routes.ts:380-386 |
| Streaming is SSE. A server-owned "run" buffers frames with sequence ids; any number of readers attach with `?from=seq`. The registry is in process memory; a finished run is kept 60 s. A reader must reach the replica that runs it | BUILT | lib/streamRuns.ts:33; docs/backend-architecture.md:177-184 |
| The doc says a run is stopped after 30 minutes; the code constant is 4 hours. The doc and code disagree | BUILT vs DOCS ONLY | lib/streamRuns.ts:67; docs/backend-architecture.md:179 |
| Restart: interrupted turns are resumed at boot from a durable record; readers reconnect 400 ms to 5 s for 3 minutes | DOCS ONLY (resumers read only by doc) | docs/backend-architecture.md:191-227 |
| What other members see of a colleague's turn: the chat read carries `generating` (who, since when) and authors; the page polls the chat every 3 s while someone generates, and may also attach to the live stream | BUILT | modules/chat/chat.presence.ts:1-80; frontend/src/app/hooks/useThreadGenerating.ts:6, 67-90 |
| Attachments: documents, images and saved web-page snapshots travel with the turn (`files` on the message); uploads go straight to object storage through signed URLs and are processed by a worker even if the app closes | DOCS ONLY | docs/chat.md:56-58; docs/documents.md:18-21 |

Unverified: a second person's message lands on that person's leaf. If member B's leaf is stale, B's reply forks the tree for everyone. Mike's own 2026-10-10 report proposed a linear log for group mode, disabled edit and regenerate there, and offered "fork to a private chat" instead; that report says "Nothing here is built yet" (docs/reports/group-threads-and-citation-viewer-2026-10-10.md:14, 91-101). I did not find a linear-log mode in the code. UNVERIFIED which parts of that plan landed after 10-10; the `/fork` route exists (chat.routes.ts:972-1011).

### 2.3 Accounts and authentication

Email and password through GoTrue, HttpOnly session cookie, OAuth/SSO with an email-domain allow list, TOTP MFA, short-lived handoff ticket for the Word add-in, login rate limited per IP and account. DOCS ONLY (docs/authentication.md:6-25). Self-hosted deployments are the model; mobile is a Capacitor shell that loads the web app and talks only to the firm server (mobile/README.md:1-12, 70-74). So the "mobile app's chat screens" are the web chat screens. BUILT as stated by the README; I did not run it.

### 2.4 Organisations, projects, memory, files

| Fact | Status | Source |
|---|---|---|
| Projects group documents, folders, chats and people; a project in an org inherits org access; per-item overrides (including deny) win | DOCS ONLY | docs/projects.md:1-25; docs/organizations.md:12-14 |
| Everyone in an org sees every org-project chat at Editor level. Nothing found for a private chat inside an org project | DOCS ONLY | docs/organizations.md:12 |
| Memory has two scopes: one private `memory.md` per user ("app memory") and one shared file per project. Both are readable and editable by the people who own them; every version is kept | DOCS ONLY | docs/memory.md:1-8, 66-92 |
| A conversation is private only while it belongs to the actor, has no org, and has no access grants. A chat with any grant is "shared audience": it never receives private app memory and never writes it; it may use project memory only | BUILT | modules/chat/chat.prepare.ts:283-290 (any grant, org, or non-creator makes `memorySharedAudience` true); docs/memory.md:84-92 |
| The memory curator runs after a quiet window (default 2 minutes) as one more turn on a fork of the conversation, so it reuses the provider's cache; edits are shown to the user as "Memory updated" rows | DOCS ONLY | docs/memory.md:9-52, 116-122 |
| Documents are versioned; owner and access rule per document; library files, project files, uploads through signed URLs | DOCS ONLY | docs/documents.md:1-21 |
| Vault: secrets belong to one user; the model, the VM and the backend never hold them; leases only in a turn the owner sent, in the owner's own VM; when a guest's turn starts in someone's VM the vault fences that VM | DOCS ONLY | docs/vault.md:30-31 |
| Publishing a document as a link (anyone, password, or signed-in-only; expiry 7/30/90/never) is the only sharing path for non-members that I found | DOCS ONLY | docs/publishing.md:20-50 |

### 2.5 Workstations: whose machine, how a turn uses one

- Each account has its own small VM; a pool of VMs is assigned by `workstation_assignments (vm, user_id unique)`. BUILT (schema.sql:8148-8165). "Needs a Linux host with KVM; the least mature part" (README.md:77-79, DOCS ONLY).
- Code mode is the only mode: the model's one tool is `run_python` in the workstation. A turn with no workstation is refused before the model is called. BUILT (docs/chat.md:7-22; engine/streaming.ts:153-157, 657).
- In a shared thread the code runs in the VM of the thread's starter (`workstationHostOf(chat) = chat.user_id`). BUILT (chat.codeApprovals.ts:39-41; chat.prepare.ts:273).
- Another member is a "guest": the first `run_python` in their message asks the host to allow it once, for the thread, or refuse; the guest's turn waits 10 minutes, then gives up. BUILT (chat.codeApprovals.ts:20, 76-100; schema.sql:8167-8190 `chat_code_approvals`).
- A guest turn gets fewer tools: no computer-use tools, no publish tools, no background subagents; the vault fences the host VM. BUILT (streaming.ts:675, 692, 694, 1058).
- Connectors are not removed for a guest or a shared audience: `buildUserMcpTools(userId)` is called unconditionally for the sender (streaming.ts:640, 698). Write tools are on by default and can be set to ask first (docs/connectors.md:111-134). So a summoned agent in a room holds the summoner's Slack, Gmail and Drive tools. BUILT.
- Mike's own 2026-10-10 report found shared threads split the Python kernel per sender and rejected "thread creator's VM" as a confused deputy; it recommended a per-matter VM. The code later chose the starter's VM with approval. The report is a record of reasoning, not of what shipped.

### 2.6 Who pays and what is metered

| Fact | Status | Source |
|---|---|---|
| The model call uses the sender's stored provider keys (`getUserModelSettings(userId)` returns `api_keys`), passed as `apiKeys` into the turn | BUILT | modules/user/user.settings.ts:34-48; chat.prepare.ts:574-584; chat.turn.ts:296 |
| Hosted deployments run on server keys, so every call without own keys is the deployment's money | DOCS ONLY | docs/model-costs.md:3-4 |
| No per-user or per-org quota, balance or meter | NOT FOUND (grep for quota, billing, metering in backend/src; hits were only error-text and Sentry) | |
| Cost is recorded per `chat.message` audit row (title, email, model, cost) | DOCS ONLY | docs/deletion-policy.md:31; docs/audit-log.md:1-5 |
| Bounds that exist without being user quotas: a model per thread chosen by the sender; subagent type files fix rounds, output tokens and a wall-clock limit; one turn at a time per thread | DOCS ONLY | docs/subagents.md:9-13; docs/backend-architecture.md:91-92 |

### 2.7 Notifications, realtime, presence, search

- Push notifications: NOT FOUND. The mobile README says "Push is not wired in this scaffold" and sets a rule: if added, payloads carry neutral text only ("New activity"), never matter names, titles or sender identities (mobile/README.md:501-516, DOCS ONLY).
- Realtime transport: SSE only, per turn, in process. No websocket use in product code; no `pg_notify` use (grep over backend/src and frontend/src found none; the only hits were a PostgREST reload comment and a heartbeat comment). The 2026-10-10 report names "one server-sent events channel per chat fed by NOTIFY" as the proper version and polling as the cheap start (report lines 160-168). NOT FOUND as built.
- Presence: only "X is generating" (database claim) and author names on the transcript. No online status, no typing, no read receipts, no unread counts. NOT FOUND.
- Search: the assistant has `history_search` and `history_read` over its own conversation (README.md:23-26, DOCS ONLY); documents have chunked hybrid retrieval (docs/backend-architecture.md:33-35). The History page filters the audit log (history/page.tsx:164-192). I did not find search across a person's chats or across several chats' messages. UNVERIFIED.
- Slack today: an optional MCP connector. The admin makes a Slack app from the example manifest; the user connects it; the assistant can then read, search and post in Slack with the user's own OAuth scopes (docs/connectors.md:52-80; docs/slack-mcp-app-manifest.example.json scopes list `chat:write`, `im:history`, `search:read.im`). Mike itself has no DM feature and sends nothing to Slack on its own. BUILT as a connector (lib/mcp/providers.ts names it; I did not read the whole file).

### 2.8 Retention, deletion, audit, legal context

- Deleting a chat is allowed to the chat's creator or a project admin (`container.delete`) and deletes it for every member. There is no "delete for me". BUILT (chat.routes.ts:631-650).
- The doc says "permanently delete" but several copies remain: the model's conversation store (Pi Durable), audit log, citation snapshots, workstation files, backups. Written by the Mike authors themselves. DOCS ONLY (docs/deletion-policy.md:23-42).
- Retention settings, legal holds, per-org policy, erasure of the model store: proposed, "Nothing in the Proposed policy section is built yet" (docs/deletion-policy.md:3-7, 142-175). Status: draft for legal review, 2026-10-22.
- The same doc lists, with the caution that items marked with a dagger are secondary sources, that AI chats can be ordered preserved (NYT v. OpenAI) and that privilege of consumer AI chats has been refused in at least one case (docs/deletion-policy.md:104-108). I have not verified those cases; RELAYED from Mike's doc only.
- Audit log: each turn writes a `chat.message` row; visible to the actor and to events in projects they can access; CSV export. DOCS ONLY (docs/audit-log.md).
- Privilege and confidentiality: the docs treat them as a reason for consent-based org joins and for the vault and the guest fence, and ask counsel questions (deletion-policy.md:177-200). I found no statement that a multi-person AI thread is or is not privileged. NOT FOUND, and I do not assert one.
- Moderation: login rate limits and express rate limiting exist (backend/src/app.ts:6, 82). No block, mute, report or spam handling for people. NOT FOUND.

### 2.9 What does NOT exist in Mike (plain list)

Direct messages as an object; a room; @mention or any way to post to people without summoning the agent other than `/nr`; consent to join a chat; handles, directory, contacts, invite links, guests outside the account system; live push of human messages; presence, typing, read receipts, unread counts; push notifications; delete-for-me; retention policy, legal hold; per-user or per-org spend meter; a linear-log group mode (UNVERIFIED, see 2.2); end-to-end encryption (messages are stored in Postgres in the clear for the operator and sent to model providers by design, so server-side search and agent turns are possible); federation.

## 3. Part 2: the product design (PROPOSAL)

Product rules this must keep (go-choir): no switches (CLAUDE.md "Delivery"); no hidden dossiers, "nothing is held about you that you cannot read", applied to what an agent learns about a person (docs/learning-engine.md:51-57); agents are desks, not people (docs/agent-product-doctrine.md:243-246); humans interface with Texture; the vision says "Not chat-first" and "Multiplayer happens between computers through publication and adoption, never direct merge" (docs/choir-vision.md:115-121, 150-160). So a room is a human surface, not the substrate.

### 3.1 What a DM and a room are

Options:

| Option | What | For | Against |
|---|---|---|---|
| A. A room is a chat with more than one human (kind dm or group, a member table) | Reuse `chats`, `chat_messages`, the claim, authors | Smallest; everything already built applies; the agent's context machinery (compaction, history_search) just works | Mike's chat is a tree with per-person leaves; a log needs one shared order |
| B. A room is a new container holding many threads (Slack channel) | New `rooms` table, threads as chats | Matches Slack; the agent unit is a thread | A second object before anyone has used the first; more surface to secure |
| C. A room is a project | People grants, shared memory, docs already exist | Free memory and files scope | A project is heavy for a 2-person DM; project page, folders, org inheritance |

DEFAULT: A. A DM is a room of two humans; a group is a room of three or more; `kind` is data about the object, not a feature switch. Room chats are linear (one shared order, no edit-and-branch, no regenerate), because many writers on a tree are confusing; a private chat stays a tree. Fork replaces branching.

Zulip topic question. The unit an agent is summoned into: DEFAULT the room itself, scoped by the mention: the agent answers one mention and sees the log as in 3.3. A "thread" (reply to a message) and a "topic" are deferred: a topic is only worth having when a room has many parallel subjects, and the smallest rooms do not. When parallel agent work is wanted, a thread should be a child chat with its own turn lane (the 2026-10-10 report says the same). Strongest objection to A: it keeps Mike's single-turn claim, so while one member's agent runs, another member's agent mention must queue. Answer: queue it (the report proposes this) and show "queued behind Priya's agent" in the log; the claim stays, a hard limit that is a physical fact about one thread, not an imposed call limit.

### 3.2 Who can summon, whose agent, who pays

Summon: DEFAULT any member with editor role, by an explicit @mention of their own agent (the agent appears as "Ana's agent"). A plain message never summons. Today every send summons; this reverses it. Options: only the room owner may summon (safe, but kills the point of a DM); any member may summon anyone's agent (loud and costly, and someone else's money and tools).

Whose agent: Options:

| Option | Agent | Memory and tools | Money |
|---|---|---|---|
| 1 (default) | The summoner's own, running as the summoner | The summoner's model choice; no private memory; room memory; tools per 3.3 | Summoner |
| 2 | One room agent shared by everyone | Room memory only, room tools | The room's owner or org |
| 3 | Each member's agent answers for its owner unprompted | Needs the owner's consent per reply | Each owner |

DEFAULT 1. It is what Mike already does (summoner's keys, summoner's turn) and nobody is asked to pay for another person's curiosity. Strongest objection: the agent in the room speaks with the summoner's authority and style but the other members never agreed to that agent, and two members' agents may contradict each other in one log. Answer: label every agent message with owner and summoner, show what it used (3.3), and let any member ask for "Show me what Ana's agent saw". Option 2 is a later, org-level add: a room agent owned by an org admin and paid by the org.

Whose workstation: DEFAULT the summoner's own VM. The room's files are mounted read-only; any file the agent produces for the room goes back through the room's file store (the way `save_to_mike` returns files today), never a path in a private VM. This gives up one thing Mike chose: shared Python state in one VM. Today's host-approval wait (up to 10 minutes) makes a DM unusable; and the host's VM, files and credentials sit under a guest's prompts (the confused-deputy problem the Mike authors identified). Objection: Python state then lives per summoner and can confuse an agent that expects continuity. Answer: key the kernel by (room, workstation) and tell the agent so in one line; both facts are already Mike's own interim fix.

Whose money: summoner; recorded as `summoned_by` on the audit event so the payer is readable in the room. An org may later say "summons in org rooms are paid by the org"; that is an organisational grant, not a default. A grant that spends the owner's money is an owner act on the tape (CLAUDE.md), so when a Choir computer is the payer the grant must be a standing record, not an inference.

### 3.3 What the agent may see and carry in or out

What it sees of the room. Options: (i) the whole room history; (ii) from the mention back N messages; (iii) only what is quoted. DEFAULT (i) with the same compaction and `history_search` that Mike already gives threads: what the summoner could read in the room, no more. A member who joined late is not shown earlier history by default (a room-level setting on join, written on the join record). Reason: the agent already must not outrank the summoner's own view. Objection: the whole log lets one summoner's agent summarise confidences from other people's earlier messages. That is true of any member who can scroll, and must be stated plainly in the room header ("agents see the whole room").

What it may bring IN of the summoner's private world. DEFAULT nothing automatic: no private app memory (already a data boundary, docs/memory.md:91), no private chats, no private library files, and no connectors. The last one is a change from today. The summoner may attach a specific file or paste a specific passage; attaching is itself a visible message in the room ("Ana attached Q3-draft.docx to her request"). A connector read in a room turn needs an approval card per call, the same pattern Mike already uses for connector writes (docs/connectors.md:114-127). A receipt is posted with every agent message: files read, tools called, room messages searched. Objection: stripping connectors makes the agent less useful in a DM, where one person may really want "check my Slack and tell Ben". Answer: the summoner can ask in their private chat and forward the result; a person approving a card for one specific read is the narrower, safer path.

What it may take OUT. DEFAULT room content does not enter any member's private memory. Mike already enforces this for the memory curator in shared chats (docs/memory.md:84-92). Add: a room has its own optional memory file, readable and editable by all members, versioned, never hidden; anything the agent learns about a member goes there or nowhere (rule 2). A fork of a room into a private chat marks its inherited part "from room" and the memory curator ignores it. No protocol can stop a human from copying text out; the design says so rather than promising it.

### 3.4 Agents talking to agents, loops and runaway cost

DEFAULT: an agent message cannot start another agent turn unless the causal chain contains either (a) a human mention in this room within the same exchange, or (b) a standing grant from a named payer, a record on the tape. Each agent message carries `caused_by` (the message that triggered it) so a chain is readable, and an exchange rooted in one human mention pays one payer. This is a structural bound, not a call quota. What bounds one turn without a hidden limit: the claim (one turn per room), a stated deadline (Mike has 30 minutes to 4 hours depending on source; see 2.2), an owner-set spending cap on a payer, and a visible "agent is running, N tool calls so far" row. CLAUDE.md allows deadlines and owner-set caps, and forbids rate buckets on our own model calls; a payer's own cap is not that. Objection: (a) and (b) mean desks cannot chatter freely, and the Choir side expects desks to message each other. Answer: desks message each other over the precommitment channel, not in human rooms; a room is where a human can read. If a desk must post to a room unprompted, that is rule (b), named payer, recorded.

### 3.5 Relation to private chats, memory and files

| Action | DEFAULT | Why |
|---|---|---|
| Forward a private chat message or passage into a room | A copy, attributed "forwarded by Ana", with a source-handle only Ana can open | Others get no access to Ana's private chat; no link that breaks |
| Share a file | The file becomes a room file (room-owned document, versioned, room members can read) or a link-reference that checks the viewer's access | Mike has no per-document grant I could confirm (UNVERIFIED), so room-owned is the safe base |
| Fork a room thread into my private chat | Copy of the log up to message M into a new private chat owned by the forker, provenance "from room R", curator ignores the inherited part | Mike's `/fork` route exists (chat.routes.ts:972) and is the reuse point; the private chat can then use private tools |
| Room becomes part of my agent's memory | No, unless I say "remember this" in my private chat, which writes only a note I can read | Rule 2 and Mike's existing memory boundary |

### 3.6 Notifications, presence, search, retention, moderation

- Notifications. DEFAULT: neutral push ("New activity"; no names, no text), because Mike's own mobile rule for a confidential product is exactly that (mobile/README.md:501-516), plus in-app unread counts per member (a single `last_read_message` per member). No read receipts, no typing, in the smallest version.
- Presence. Keep "X's agent is running" (built); skip online status.
- Search. Server-side over the room log for members, because Mike already stores plaintext for the agent and cannot run agent turns otherwise. If the product were end-to-end encrypted, search would be on-device and the agent would have to be an explicit member holding keys; that is the pq-research and A1 area, not decided here. Objection to server-side search: it fixes the operator as a reader forever. Honest answer: it does today for every Mike chat.
- Retention and deletion. Today's only delete is "delete for everyone, by creator or admin". DEFAULT for rooms: a member leaves (the log stays for the rest; their messages stay attributed); a member can hide a room for themselves (display only); delete-for-everyone is room-owner or org-admin only; every one of these says what really happens, including that copies remain in the model store, audit log and backups (the Mike authors list them in the table at deletion-policy.md:27-38). A legal hold must outrank every delete and must be set by an org admin; Mike has none, so the smallest version cannot claim legal-grade retention. If the product is sold for legal work, a room without a hold is a liability, not a feature.
- Moderation. DEFAULT inside an org: no strangers, so no spam path. Joining a room needs an accept step (same pattern as org invitations, which Mike already built). Block and report are required before any contact outside an org. Rate bounds on what strangers can cause (CLAUDE.md allows this): invites per day per sender, a cap on pending invites, and a cap on invite recipients who do not share an org.
- Organisations versus strangers. DEFAULT: org directory only. Contact by handle or invite link is deferred. Guests (non-members in one room) are deferred and need counsel on privilege (I make no legal claim).

### 3.7 A Choir computer or one of its desks in the room

What humans see: a member labelled "Priya's computer", of kind computer, with the room's owner able to remove it. It speaks only through the app agent the owner's computer assigns (Texture is the sole agent that writes documents; humans interface only with Texture, docs/agent-product-doctrine.md:29-36), not through engineering or management. Its messages: plain statements, each factual claim with an evidence handle that opens a receipt (a Choir report), so the room can read the basis and not only the prose. What it cannot do in the room: act on the tape or create effects; the room is untrusted input to the computer, like a feed, and enters its records only by the computer's own act ("adoption", never direct merge). Its payer is the computer's owner, and its first turn in a room needs a recorded grant (rule (b) in 3.4). If it makes a checkable prediction in a room, that is a forecast record on its own tape, not a chat message; the room only displays it. Whether the room protocol shares envelope fields with precommitment records is for researcher D and not decided here. Rule 2 applies both ways: whatever a desk holds about a human room member is readable by that member.

### 3.8 THE SMALLEST VERSION WORTH HAVING

Define it:

- 1:1 DMs and groups of 3 to about 8, inside one organisation only. Members come from the org directory; joining needs an accept step.
- Text, files as references into a room file store, quoted messages.
- A linear log; posts never summon; `@agent` summons the mentioner's own agent; mentions queue behind a running turn; a visible receipt on every agent message.
- Summoner pays and the payer is named. Summoner's own workstation. No connectors in room turns without a per-call card. No private memory in, no room into private memory.
- Neutral push, unread counts, "agent is running" shown. Leave a room; hide a room; delete only by owner or org admin with truthful wording.
- Fork a room to a private chat; forward a message to a room as a copy.

Deliberately left out: federation; guests; handles and invite links; reactions; topics and sub-threads; typing and read receipts; online presence; agent-to-agent summons without a human or a grant; end-to-end encryption; legal hold (so no claim of legal-grade retention); a room agent paid by an org; Choir computers as members (the protocol leaves a slot, the product ships without).

Order of the next three steps:

1. Make the shared thread safe and honest before adding people: stop loading the summoner's connectors into a shared-audience turn; change summon from "every send" to explicit mention; allow human posts while an agent runs; replace email grants with an accepted membership. (Closes the 2.4 and 2.5 leaks; Mike's own G1.)
2. Delivery: one live channel per room (SSE per room, fed by the database; polling as the first cut), unread counts, neutral push. Without this a DM is a thing you must refresh.
3. Cost and context: the summoner's workstation for room turns, per-message receipts, room memory file, fork and forward as copies.

Only after those three are used by real people write the wire format, from what the product needed, not from a spec first. The Choir computer member comes after, as an adapter that speaks that format.

What would make it not worth having: (a) a DM that is slower or less reliable than the email or Slack people already use, because the only reason to use it is that the agent is in the room; (b) any path where my private memory, files or connectors reach a room I did not knowingly bring them to; (c) the operator or agent reading a room's content that members believed private, without the readable receipt; (d) no honest statement of what delete does, in a product sold on confidentiality; (e) agents that fill rooms with output nobody asked for, because posting still summons them.

## 4. NOT FOUND / UNVERIFIED

| Item | Status | Where I looked |
|---|---|---|
| DMs, rooms, @mention, handles, directory, invite links | NOT FOUND | schema.sql, modules/chat, frontend/src, docs |
| Push notifications | NOT FOUND | whole repo grep; mobile README says "not implemented" |
| websockets, pg_notify, LISTEN in product code | NOT FOUND | backend/src, frontend/src |
| Presence beyond "generating"; typing; read receipts; unread counts | NOT FOUND | modules/chat/chat.presence.ts, frontend hooks |
| Block, mute, report, spam handling for people | NOT FOUND | grep "abuse", "block user", blocklist |
| Per-user or per-org usage meter or quota | NOT FOUND | grep quota, billing, metering in backend/src |
| Retention policy, legal hold, delete-for-me | NOT FOUND (policy is a draft) | docs/deletion-policy.md |
| Statement that a multi-person AI thread is or is not privileged | NOT FOUND | docs/*.md, README, deletion-policy |
| Linear-log group mode (Mike's report G1) | UNVERIFIED | did not read the full chat tree and frontend |
| Whether a second author's message forks the tree via a stale leaf | UNVERIFIED | chat.notes.ts uses the poster's leaf; behaviour not traced |
| Search across a user's chats or message text | UNVERIFIED | History page filters audit events; no chat-text search seen |
| Per-document sharing grants (as opposed to project and library scope) | UNVERIFIED | docs/documents.md says "owner and access rule"; routes not read |
| What the ChatGPT group-chat quota rule is | not researched here | sibling researcher A2 |
| Whether Mike's "30 minute" run limit or the code's 4 hours is true | code says 4 h | lib/streamRuns.ts:67 vs docs/backend-architecture.md:179 |

## 5. Questions for the owner

1. Room object. Options: (a) a room is a chat with more members and a linear log [DEFAULT]; (b) a new container of threads; (c) a room is a project. Default a because it is smallest and everything built applies.
2. Who pays. Options: (a) the summoner [DEFAULT]; (b) the room owner; (c) the org. Default a: nobody pays for another's curiosity, and Mike already does this.
3. Does a Mike room agent keep the summoner's connectors? Options: (a) off unless a per-call approval card [DEFAULT]; (b) on as today; (c) off entirely. Default a.
4. Can an agent message summon another agent? Options: (a) no, unless a human mention or a recorded payer grant is in the causal chain [DEFAULT]; (b) never; (c) freely. Default a.
5. Scope of first release. Options: (a) one org only, no guests, no handles [DEFAULT]; (b) allow handle/invite-link contact now. Default a, because stranger contact needs block, report and rate bounds first.
6. Legal use. Do you sell rooms for legal matters before a retention policy and legal hold exist? Default: no; call rooms a convenience and state what delete does.
7. Choir computers as room members: ship the slot only, or ship an adapter in step 3? Default: slot only, and wait for researcher D on whether room envelopes share fields with precommitment records.

## 6. Sources (all read 2026-12-09)

Mike repo, the Mike repository, read-only, head 66b5b7f0 (2026-10-31): README.md; CLAUDE.md; AGENTS.md (headings only); docs/README.md; docs/backend-architecture.md; docs/chat.md; docs/account.md; docs/authentication.md; docs/organizations.md; docs/projects.md; docs/memory.md (lines 1-140); docs/documents.md; docs/vault.md (lines 1-60); docs/subagents.md; docs/skills.md; docs/computer-use.md; docs/model-costs.md; docs/deletion-policy.md; docs/audit-log.md; docs/connectors.md (lines 1-147 partly); docs/publishing.md (lines 1-60); docs/resume-interrupted-answers.md (lines 1-80); docs/slack-mcp-app-manifest.example.json; docs/reports/group-threads-and-citation-viewer-2026-10-10.md (lines 1-250); goals/STATUS.md and goals/mission-5-firm-thread-handoff.md (grep only); docs/reports/fork-divergence-2026-10-21/product-ui.md (grep only); mobile/README.md (lines 1-80, 498-520); backend/schema.sql (tables listed; lines 315-436, 2105-2175, 2270-2320, 2455-2490, 8140-8200); backend/migrations/20261010_01_firm_thread_handoff.sql; 20261010_02; backend/src/modules/chat/{chat.sharing.ts, chat.access.ts, chat.notes.ts, chat.presence.ts, chat.codeApprovals.ts, chat.prepare.ts (215-380, 560-600), chat.turn.ts (230-345), chat.routes.ts (101-147, 631-652, 972-1012, route list)}; backend/src/modules/chat/engine/streaming.ts (150-175, 578-700, line grep); backend/src/modules/chat/engine/contextBuilders.ts (738-778); backend/src/modules/user/user.settings.ts (25-110); backend/src/lib/{permissions.ts, contentAccess.ts (1-200), userLookup.ts (1-80), turnClaims.ts (1-30), streamRuns.ts (grep)}; frontend/src/app/hooks/useThreadGenerating.ts; frontend history page (grep). Not read in full: backend/src/modules/orgs/, lib/access.ts, the memory code, engine tools, the Word add-in, the frontend chat components beyond grep.

go-choir lane the repository at origin/main: docs/agent-product-doctrine.md (whole); docs/choir-vision.md (lines 1-188); docs/learning-engine.md (lines 40-70); docs/system-map.md (grep only); CLAUDE.md. Also the owner's words and RESEARCHER-COMMON.md.

Web: none fetched. No outside product fact was needed; the ChatGPT group-chat survey belongs to researcher A2.
