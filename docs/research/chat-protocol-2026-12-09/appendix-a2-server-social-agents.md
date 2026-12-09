# A2: server-authoritative chat, open social protocols, agents in chat, agent protocols

One researcher's page for [the chat-protocol report](README.md), read-only, 2026-12-09. Kept as written apart from local paths; the lead's synthesis, and where it differs from this page, is in the report. Proposals here are the researcher's.


Researcher A2, 2026-12-09. Reading only. Nothing in go-choir or mike was read for this page (the questions are about outside prior art). Every "VERIFIED" fact was read on the page named, today. Date-read for all rows below is 2026-12-09 unless stated. WebFetch summarises pages with a small model, so quotes marked VERIFIED are the tool's quotation of the page, not my own reading of raw HTML; where a fact is load-bearing I say so.

## 1. Answer in ten lines

1. The owner's premise holds, and it got stronger this year: both big consumer chatbots tried human group chat and pulled it back. ChatGPT group chats (pilot launched 2025-11-13) have been in retirement since 2026-07-09. Microsoft's consumer Copilot group chat was retired on 2026-08-18 (read on Microsoft's Italian support page). VERIFIED, sources below.
2. Neither vendor gave a reason beyond "simplify". OpenAI says it still wants ChatGPT to be collaborative. The cause of the retreat is UNKNOWN; do not infer one.
3. The agent vendors that do chat among humans do it by joining an existing chat product as a member: Anthropic's Claude Tag (Slack, beta, 2026-06-23), Microsoft Copilot inside GroupMe and Teams, Meta AI inside WhatsApp and Messenger, Linear and Slack agents. The pattern across all of them: anyone in the room may summon the agent; the agent is a member with admin-set scopes; room memory is kept apart from private memory.
4. Server-authoritative chat is cheap at small scale. Zulip (Apache 2.0) documents 1 CPU and 2 GB RAM for under 100 users on Django, Tornado, PostgreSQL, RabbitMQ, Redis, memcached. Slack and Discord's published scale designs (consistent-hashed in-memory channel servers; ScyllaDB partitioned by channel and time bucket; snowflake ids) are answers to a scale we do not have.
5. Ordering authority in Slack and Discord is the server. Discord ids are snowflakes (timestamp plus worker plus counter). Slack's channel is hashed to one Channel Server. Neither Slack nor Discord has end-to-end encrypted text. Discord has E2EE for voice and video only (DAVE, built on MLS).
6. Zulip's stream plus topic model is the best fit for "an agent is summoned into a unit of conversation": the topic is a small, named, mutable-label conversation. Zulip bots respond to mentions and DMs; I could not verify topic-scoped summoning.
7. Open social protocols are not chat protocols today. ActivityPub DMs are addressed notes readable by server admins (Mastodon says so). MLS over ActivityPub is a draft at W3C; Mastodon says its implementation is estimated for 2027. Nostr NIP-17 gift wraps work and relays see only the recipient tag; MLS on Nostr has moved from NIP-EE to the Marmot protocol (MIT). Bluesky's built-in DMs are not E2EE; Germ DM (MLS, atproto identity) is the third-party E2EE option.
8. A2A is the only agent protocol with a hard Task/Message split. Spec 1.0.0: a Task is "the core unit of action", a Message is "one unit of communication", and "Messages SHOULD NOT be used to deliver task outputs" (outputs go in Artifacts). A2A has no commitment, SLA or obligation semantics in what I read. MCP has an optional Tasks extension, with a similar state set. ACP merged into A2A in 2025. Both A2A and MCP now sit under the Agentic AI Foundation.
9. Design implication (PROPOSAL, argued in section 2.8): chat and typed task/record should be two protocols that share an envelope and identity, because every protocol that tried to fold them (A2A) ended by banning outputs in messages and forbidding mixing in one stream.
10. Unknown: why OpenAI and Microsoft retired group chat; who pays for a Claude Tag turn beyond admin spend limits; whether Zulip bots can be summoned per topic; Slack's own message-id and ordering description (the engineering post I read does not describe it).

## 2. Findings by question

Claim | status | URL | date read

### 2.1 Slack and Discord (question 1)

| Claim | Status | URL |
| --- | --- | --- |
| Slack real-time: Channel Servers are "stateful and in-memory, holding some amount of history of channels"; the channel id is hashed and mapped to a unique server by consistent hashing; Gateway Servers hold websocket subscriptions and run in multiple regions; Admin Servers route; Presence Servers track online state. Post dated 2023-04-11. | VERIFIED | https://slack.engineering/real-time-messaging/ |
| The same post does NOT describe message ordering or id assignment, and does not describe persist-before-send. | VERIFIED (absence on that page) | same |
| Slack persistence: "every message sent in Slack is persisted before it's sent across the real-time websocket stack." MySQL via Vitess; sharded by workspace id originally, moving to shard message data by channel id; peak 2.3M queries/s, p99 11 ms (2020-12-01 post). | VERIFIED | https://slack.engineering/scaling-datastores-at-slack-with-vitess/ |
| Slack conversation types: public channels, private channels, DMs, group DMs, shared channels. Ids start with C, G or D. Cursor pagination. (My fetch did not return `ts` / `thread_ts` text; message timestamp as id is UNVERIFIED here.) | VERIFIED for types; message id UNVERIFIED | https://docs.slack.dev/apis/web-api/using-the-conversations-api |
| Slack Events API: HTTP POST per event, 2xx within 3 seconds, retries 3 times (about immediately, 1 min, 5 min), 30,000 events per workspace per app per hour; Socket Mode is the alternative. | VERIFIED | https://docs.slack.dev/apis/events-api/ |
| Slack agents: an app with an AI response loop; reached by a split view, a DM, a top-nav entry (`assistant:write`), and optional channel @-mentions; events include `message.im`, `app_context_changed`, `agent_session_stopped`. Some AI features need a paid plan. Billing for model usage: the page does not say. | VERIFIED | https://docs.slack.dev/ai/developing-agents |
| Slack MCP server and Real-time Search API released, changelog dated 2026-02-17. `search:read.public` required; `search:read.private`, `.im`, `.mpim` need user consent. "Third-party apps can query ... without storing customer information on external servers." | VERIFIED (GA date not on page) | https://docs.slack.dev/changelog/2026/02/17/slack-mcp |
| Slack has no end-to-end encryption on the page I read; Enterprise Key Management lets customers hold keys in their own AWS KMS for messages, files and the search index. The page does not say whether Slack can read messages. | VERIFIED (page says encryption at rest only); Slack E2EE existence NOT FOUND | https://slack.com/help/articles/360019110974-Slack-Enterprise-Key-Management |
| Discord storage: messages partitioned by channel plus a time-window bucket; every id is a snowflake, "chronologically sortable"; 2017 12 Cassandra nodes; early 2022 177 Cassandra nodes; after May 2022, 72 ScyllaDB nodes at 9 TB; hot partitions mitigated by Rust data services that coalesce duplicate reads and route by channel id. Post 2023-03-06. | VERIFIED | https://discord.com/blog/how-discord-stores-trillions-of-messages |
| Discord snowflake: 42-bit timestamp since 2015-01-01, 5-bit worker, 5-bit process, 12-bit increment. | VERIFIED | https://docs.discord.com/developers/reference |
| Discord gateway: persistent websocket; heartbeat; intents are bit flags; privileged intents (members, presences, `MESSAGE_CONTENT`) need portal opt-in; a shard handles at most 2500 guilds; resume replays missed events; apps without `MESSAGE_CONTENT` get empty content except for DMs with the app, messages that mention it, and messages it sends; 120 gateway events per 60 s. | VERIFIED | https://docs.discord.com/developers/topics/gateway |
| Discord interactions (slash commands, components, modals) arrive over the gateway by default or over HTTP with Ed25519 signature checks. | VERIFIED | https://docs.discord.com/developers/interactions/overview |
| Discord E2EE: "every voice and video call" (DMs, group DMs, voice channels, Go Live) is E2EE by default as of early March 2026, outside stage channels; "We have no current plans to extend E2EE to text messages"; DAVE is open, implementation open source, audited by Trail of Bits. Post dated 2026-05-18. | VERIFIED | https://discord.com/blog/every-voice-and-video-call-on-discord-is-now-end-to-end-encrypted |
| DAVE uses MLS for group key exchange ("The protocol uses Messaging Layer Security (MLS) for group key exchange"); post dated 2024-09-17. | VERIFIED | https://discord.com/blog/meet-dave-e2ee-for-audio-video |
| Slack and Discord search, retention and push internals. | NOT FOUND (I did not open their search, retention or push documentation) | n/a |

What the data model shows, my reading (INFERENCE): both have a two-level container (workspace or guild, then channel), a thread as a child of a message, DMs and group DMs as channels without a workspace-visible name, and the ordering authority is the server that holds the channel. Discord's guild-hash shard rule (`(guild_id >> 22) % num_shards`) and Slack's channel-hash rule both make the channel the unit of serialisation. That is the single fact to carry over: one writer per channel gives total order cheaply.

Cost to run (INFERENCE, with sourced anchors): their shape is thousands of in-memory servers and a sharded store (Slack 2.3M qps, Discord 72 nodes at 9 TB). At our scale a single Postgres table keyed by (channel, sequence) with websockets from one process gives the same ordering guarantee. The only sourced small-scale number I have is Zulip's: 1 CPU and 2 GB for under 100 users. Strongest objection: a single process is a single point of failure, and fan-out per message grows with room size; I have no measured number for either.

### 2.2 Zulip (question 2)

| Claim | Status | URL |
| --- | --- | --- |
| Topics are labels on conversations inside a channel; they "fill the role of threads in other chat apps" with no separate threads sidebar; any user can start one; several discussions run at once in a channel; replies go to the conversation you are reading; the first message has no special status. | VERIFIED | https://zulip.com/help/introduction-to-topics |
| Architecture: Django (requests), Tornado (long-poll event delivery, "tens of thousands" of connections), nginx, RabbitMQ (deferred work and app-to-Tornado), Redis (rate limiting, no persistence), memcached, PostgreSQL (all persistent data). | VERIFIED | https://zulip.readthedocs.io/en/latest/overview/architecture-overview.html |
| Requirements: under 100 users, "1 CPU and 2 GB RAM with 2 GB of swap is sufficient"; over 100 users, 2 CPUs and 4 GB; at least 10 GB disk for dozens of users. | VERIFIED | https://zulip.readthedocs.io/en/latest/production/requirements.html |
| Licence: "Zulip is distributed under the Apache 2.0 license." The repo page shows no E2EE mention. | VERIFIED | https://github.com/zulip/zulip |
| Bots: interactive bot framework, `zulip_bots` Python package, created with a `zuliprc`; bots respond to direct messages and mentions in a channel. Whether a mention inside one topic scopes the bot to that topic: the page does not say. | VERIFIED; topic scoping UNVERIFIED | https://zulip.com/api/running-bots |

Mapping to agents (PROPOSAL): a topic is a good unit to summon an agent into because it is small, named, relabelable, and visible in the main stream, so the agent's working context can be exactly "this topic's messages". It also gives a natural place to attach a typed task record: a topic could carry at most one open task. Strongest objection: topics make people name conversations, which costs effort in casual DMs and group chats; for a phone chat app a plain thread or a flat room may feel lighter. Zulip needs no E2EE for this model, but E2EE and server-side topic search conflict (INFERENCE).

### 2.3 ActivityPub (question 3)

| Claim | Status | URL |
| --- | --- | --- |
| ActivityPub is a W3C Recommendation of 2018-01-23. Delivery goes to `to`, `bto`, `cc`, `bcc`, `audience`; servers strip `bto`/`bcc` before delivery. The document does not mention encryption. A Note posted alone is wrapped in a Create with its addressing copied. | VERIFIED | https://www.w3.org/TR/activitypub/ |
| Mastodon: "Mentioned people only" posts are visible only to mentioned accounts; the docs say "Mastodon is not an encrypted messaging app like Signal or Matrix" and that admins of the sending and receiving servers may read the text. | VERIFIED (tool paraphrased the quote; I did not see raw page) | https://docs.joinmastodon.org/user/posting/ |
| Social Web Foundation, post 2025-12-19: Sovereign Tech Fund commissioned two interoperable implementations of MLS over ActivityPub (Emissary and Bonfire); the spec is developed in the W3C ActivityPub E2EE Messaging Task Force; "ActivityPub's existing privacy controls do not protect message content from server operators." | VERIFIED | https://socialwebfoundation.org/?c=2204 |
| The task-force spec repo is early: many sections are "TODO", 44 commits, 73 issues; text and code under the W3C Software and Document License. | VERIFIED | https://github.com/swicg/activitypub-e2ee |
| Mastodon plans E2EE private messages after the W3C spec exists and interoperability is shown; the STF award is EUR 614k; Privacy Guides (2026-04-15) says Mastodon estimates the work for 2027. Mastodon's own announcement was not opened. | RELAYED (Privacy Guides) | https://www.privacyguides.org/news/2026/04/15/mastodon-to-get-e2ee-for-private-messages-thanks-to-sovereign-tech-fund/ |
| Whether the June 2026 deliverables shipped. | NOT FOUND | n/a |

Fit for chat: ActivityPub is a federated publish-and-deliver model with eventual, per-server timelines and no shared total order; a DM is a note addressed to one actor. Nothing in the spec gives group membership, read state or ordering (INFERENCE from the spec text read; I did not search the spec for them). Not fit as a base for a chat protocol today.

### 2.4 Nostr (question 4)

| Claim | Status | URL |
| --- | --- | --- |
| NIP-17 Private Direct Messages: status `draft`, `optional`, `relay` in the NIP file, "Active" in the index. Kind 14 message; rumor sealed (kind 13) and gift-wrapped (kind 1059) per recipient and for the sender; wrap signed with a random one-time key; `created_at` randomised up to two days; relays should serve kind 1059 only to the `p`-tagged user (NIP-42 auth). The receiver's `p` tag on each wrap stays visible to relays. Group use practical to about 10 participants; no group admins. | VERIFIED | https://raw.githubusercontent.com/nostr-protocol/nips/master/17.md ; index at https://raw.githubusercontent.com/nostr-protocol/nips/master/README.md |
| NIP-28 Public Chat is marked "Unrecommended: try NIP-29 instead"; NIP-29 Relay-based Groups, `draft`, `optional`: a relay enforces membership; relay master key signs group metadata; a `previous` tag references the first 8 hex characters of events among the last 50 seen to prevent out-of-context broadcast; the spec does not address encryption. | VERIFIED | https://raw.githubusercontent.com/nostr-protocol/nips/master/29.md |
| NIP-EE is "Unrecommended: superseded by the Marmot Protocol". | VERIFIED | NIPs README above |
| Marmot repo: status "adopted"; Nostr public keys for identity, Nostr-event-shaped payloads inside MLS, MLS for group key agreement; transports must allow redundant delivery; licence MIT. What relays can read: the page I read does not say. | VERIFIED; relay visibility NOT FOUND on that page | https://github.com/marmot-protocol/marmot |
| White Noise: the old Flutter repo is archived (2026-10-12), legacy code AGPL-3.0; new clients are Kotlin (Android), Swift (iOS and macOS), Rust and Slint (Linux), in development. | VERIFIED | https://github.com/marmot-protocol/whitenoise |
| Least Authority published audits of Marmot (review dated 2025-11-07 per search listing), MDK (final report 2026-03-20) and whitenoise-rs (2026-04-01). | RELAYED (search listing; reports not opened) | https://leastauthority.com/blog/audit-of-white-noise-marmot-protocol-review/ |
| Relay running cost. | NOT FOUND (no source read) | n/a |

What relays can read (NIP-17): recipient pubkey, an unlinkable random sender key, a fuzzed time, ciphertext size. Under NIP-29 group traffic is plaintext to the relay (INFERENCE from spec silence on encryption plus relay enforcement of membership).

### 2.5 AT Protocol and Bluesky (question 5)

| Claim | Status | URL |
| --- | --- | --- |
| atproto DIDs: only `did:plc` (self-authenticating, atproto-specific) and `did:web` (domain-bound; the spec says it has no migration or recovery mechanism if the domain is lost). Handles are a bidirectionally verified claim in the DID document's `alsoKnownAs`; the account's host (PDS) is separate from the identifier. | VERIFIED | https://atproto.com/specs/did |
| Bluesky's own DMs are a centralised service, not E2EE; moderation staff may in rare cases read them (search summary, no primary read). | RELAYED (search result summary; Bluesky's 2024 DM post URL returned 404 and I did not find another primary) | https://techcrunch.com/2024/05/22/bluesky-now-has-dms |
| Germ DM: "an end-to-end encrypted messaging app that integrates with Bluesky via the AT Protocol"; users message by Bluesky handle with no separate account; "Messages cannot be decrypted in transit by service operators, including Germ Network or Bluesky." Year not on the page. | VERIFIED (year UNVERIFIED) | https://www.germnetwork.com/blog/germ-dm-for-at-protocol-is-live |
| Germ DM 2.1 moved to MLS (page dated "Oct 10", year not shown; built on `mls-rs` and CryptoKit HPKE). A featured teaser dated 2026-07-29 says Germ "now defaults to post-quantum cryptography." | VERIFIED for MLS; PQC teaser VERIFIED as a headline only (post body not opened) | https://www.germnetwork.com/blog/germ-dm-is-now-on-messaging-layer-security |
| Bluesky's official account posted that Germ DM is reachable from profiles. | RELAYED (search listing of bsky.app post; not opened) | https://bsky.app/profile/bsky.app/post/3ml54ry2iwc2x |
| A built-in Bluesky E2EE DM. | NOT FOUND | n/a |

Reusable for chat (INFERENCE): a DID gives a stable, host-independent id and a verified human-readable handle with no central registry. Cost: `did:plc` rests on a directory service; `did:web` rests on DNS and loses the id with the domain.

### 2.6 Agents and human-to-human chat (question 6, the main table)

Columns: who can summon | whose account or quota pays | what the agent sees | room memory versus private memory | privacy statement. "Not on page" means I opened the page and it was silent; that is not a finding that the answer is "none".

| Product (vendor page, date) | Status today | Who can summon | Who pays | Agent sees | Memory | Privacy statement |
| --- | --- | --- | --- | --- | --- | --- |
| ChatGPT group chats (launch post https://openai.com/index/group-chats-in-chatgpt/ , pilot 2025-11-13, global 2025-11-20; retirement https://help.openai.com/en/articles/12703475-group-chats ) | RETIRING. Since 2026-07-09: cannot create, convert, or join by link; existing chats viewable; messaging allowed outside the UK while enabled, UK read-only. VERIFIED. Reason beyond "simplify": not on the help page; RELAYED by CryptoBriefing (2026-07-11) | Anyone, by naming "ChatGPT"; the model also "decides when to respond and when to stay quiet" | "Each response counts against the limit of the user ChatGPT is responding to"; no limit on member-to-member messages | The group conversation; model GPT-5.1 Auto | "Personal memory stays out of group chats"; "ChatGPT does not create new memories from these conversations" | Separate from private chats; invitation required; up to 20 invited by link; members can remove others except the creator; under-18 presence reduces sensitive content |
| ChatGPT "messages tab" | NOT FOUND officially. Android Authority and others reported code for user-to-user DMs in 2025-10; the CryptoBriefing article headline says a DM-style tab; I found no OpenAI page. UNVERIFIED | n/a | n/a | n/a | n/a | RELAYED only: BGR headline says no E2EE at first |
| Claude on claude.ai (https://support.claude.com/en/articles/16762496-share-a-chat-with-specific-people , undated "Updated yesterday") | No live multi-human chat. Sharing is a view-only snapshot; recipients "can't reply, copy the chat, or continue it"; invites expire in 30 days | Owner shares | n/a | Final answers only; raw connector or MCP tool data not shown | Later messages hidden unless "Update shared chat" | External sharing off by default; not for HIPAA-ready or customer-managed-key orgs |
| Claude Tag in Slack (https://www.anthropic.com/news/introducing-claude-tag , 2026-06-23) | Beta, Enterprise and Team. Replaces Claude in Slack | "anyone in the channel can tag @Claude in"; one shared Claude per channel | Admins set token spend limits per org and per channel; "introductory launch credit"; who is billed beyond that: not on page | Channels it is granted; threads; in DMs it replies privately with that user's connectors | Builds context over time, "scoped to the channels admins define"; "doesn't report from private channels" | Admins control tools and data per channel and see a log of everything it did, including who asked |
| Gemini in Google Chat (https://support.google.com/chat/answer/15345722 ) | Per-user side tool "Ask Gemini": summarise a space or conversation, find action items, answer questions. Whether `@Gemini` in a space works: not on page, NOT FOUND | The requesting user, privately | Workspace plan; page silent on quota | The space or conversation the user is viewing; linked Drive files | Conversations "not saved to Gemini Activity" | as quoted |
| Microsoft Copilot consumer "Groups" (launch 2025-10-23 per press; Microsoft Italian support page https://support.microsoft.com/it-it/microsoft-365-copilot/learning/changes-microsoft-copilot-app ) | RETIRED 2026-08-18; threads not transferred to the updated app; no reason on page. Launch details (up to 32 people, link invite): RELAYED, the-decoder, Microsoft's launch blog page did not mention Groups when I fetched it | n/a now | n/a | n/a | n/a | n/a |
| Copilot in GroupMe (https://support.microsoft.com/en-us/groupme/what-is-copilot-in-groupme ) | Live | Anyone via `@Copilot` unless an owner or admin sets "Message Copilot" to Everyone, Admins Only or Nobody | Page silent on quota | "Only messages you choose to send it"; not other chats, DMs, calls | Remembers follow-ups within a conversation; user can clear | "Copilot does not track your activity on GroupMe"; data exportable |
| Copilot in Teams chats (Microsoft support, https://support.microsoft.com/en-us/office/copilot-in-teams-chats-2c613de4-cd26-4ae3-9e4b-6905d745d991 ) | Exists; I did not open it | UNVERIFIED | UNVERIFIED | Search summary says a user can start a group chat from a 1:1 Copilot chat and choose which messages (limit 10) to bring forward | UNVERIFIED | UNVERIFIED |
| Meta AI in group chats (https://www.messenger.com/help/1093117295527969 ; date not on page) | Live in Messenger, WhatsApp | Any member via `@Meta AI` | Not on page | On invocation "messages from the past 30 days are shared"; "up to 50 recent messages ... can be shared per use, and any chat member can trigger this"; sharing can be turned off per chat | Not on page | "In encrypted chats, messages shared with Meta AI can be accessed by Meta"; other messages stay E2EE. (Search summary of Meta's statement that it reads only invoking messages is RELAYED from a 2023 Meta post, not reconciled with the 30-day line) |
| Poe group chat (TechCrunch 2025-11-18 https://techcrunch.com/2025/11/18/poes-ai-app-now-supports-group-chats-across-ai-models ; Poe's own post returned 403) | Launched 2025-11-18 | Not on page | Not on page | Not on page | Not on page | Not on page. Limit RELAYED: up to 200 other people, 200+ models |
| Character.AI group chat | Launched 2023-10 for paying users per press (search summaries only; no vendor page read). UNVERIFIED today | UNVERIFIED | UNVERIFIED | UNVERIFIED | UNVERIFIED | UNVERIFIED |
| Telegram bots (https://telegram.org/blog/ai-bot-revolution-11-new-features/ , 2026-05-07) | Live | "Guest AI bots can now be mentioned in any private or group chat, even when they aren't members"; bots can respond to other bots | Not on page | "Bots only have access to the specific message they are tagged in and any replies to that message"; cannot see members or other messages | Not on page | as quoted. Bot API changelog (https://core.telegram.org/bots/api-changelog) lists 9.6 managed bots and 10.2 ephemeral messages; read only via search snippet |
| Discord bots (Midjourney-style) | Intents model VERIFIED above: without the privileged `MESSAGE_CONTENT` intent a bot gets empty content except messages that mention it, its DMs and its own | Anyone in a guild where the app is installed (slash commands, mentions) | Per-bot developer; Midjourney billing UNVERIFIED | as intents | n/a | https://docs.discord.com/developers/topics/gateway |
| Slack agents (above) | Live | DM, split view, top-nav, optional channel @mention | Page silent | Per OAuth scopes; user-consent scopes for private and DM search | n/a | https://docs.slack.dev/ai/developing-agents |
| Linear agents (https://linear.app/docs/agents-in-linear ) | Live | "any user with access to the selected teams can interact with the agent"; assign (delegate) or @mention | "Agents are not counted as billable seats"; the agent provider may charge separately | Workspace and team guidance plus granted permissions; agents cannot sign in or use admin functions | Not on page | Linear does not train on customer data; cannot speak for third-party agents. Delegation keeps work visible in "My issues" (page does not state responsibility) |
| Notion agents | NOT FOUND (my search returned nothing for Notion) | n/a | n/a | n/a | n/a | n/a |

Pattern across the table (INFERENCE from the rows above, stated as inference): (a) summoning is open to any member in every case I could read, with an admin switch in GroupMe and admin spend caps in Claude Tag; (b) the cost lands either on the asker (ChatGPT) or on an organisation budget (Claude Tag, Linear); (c) the agent either sees the whole room (Claude Tag channels, ChatGPT) or only the invoking message plus a window (Telegram, Meta, GroupMe); (d) room memory is kept apart from private memory by design in the two cases that state it (ChatGPT, Claude Tag). The strongest counter-reading of the owner's observation: the two consumer products with a native group chat both retired it within a year, so native chat inside a chatbot may have been tried and found not worth its cost, for a reason that is not public.

### 2.7 Agent-to-agent protocols (question 7)

| Protocol | Status | Facts | URL |
| --- | --- | --- | --- |
| A2A | Version 1.0.0 is "the latest released version" (earlier 0.3.0, 0.2.6, 0.1.0). v1.0 spec froze 2026-03-12. Joined the Agentic AI Foundation on 2026-08-17 after Linux Foundation hosting from June 2025 | VERIFIED (version, bindings, quotes); governance dates RELAYED from the AAIF post, which is a primary-ish foundation post dated 2026-08-27 | https://a2a-protocol.org/latest/specification/ ; https://aaif.io/blog/a2a-v1-0-a-builder-s-guide-part-1-discovery-tasks-and-clients |
| A2A transport | JSON-RPC, gRPC, HTTP+JSON/REST; push notifications by webhook; `A2A-Version` header | VERIFIED | spec |
| A2A identity | Agent Card at `/.well-known/agent-card.json`: identity, skills, endpoints (ordered `supportedInterfaces`), auth requirements; signable. Security schemes: API key, HTTP auth, OAuth 2.0, OpenID Connect, mutual TLS | VERIFIED | spec and AAIF post |
| A2A Task versus Message | Task: "the core unit of action for A2A", stateful with a lifecycle; states SUBMITTED, WORKING, COMPLETED, FAILED, CANCELED, REJECTED, INPUT_REQUIRED, AUTH_REQUIRED (terminal: COMPLETED, FAILED, CANCELED, REJECTED). Message: "one unit of communication between client and server", a role plus parts. "Messages SHOULD NOT be used to deliver task outputs": results are Artifacts. A stream is either a single Message or a Task plus updates ("You pick one pattern per stream"; mixing is an `InvalidAgentResponseError` in 1.0). `contextId` groups related tasks and messages, server-generated, opaque. "Messages MUST NOT be considered a reliable delivery mechanism for critical information." | VERIFIED (spec quotes via tool); the mix-error line is from the AAIF post | spec; AAIF post |
| A2A commitment or outcome | Outcome = Artifact on a task; cancellation "not guaranteed". No commitment, SLA, or obligation object in the 100,000 characters I read of a 257,757-character page; the remaining 157,757 characters were NOT read | VERIFIED for what was read; rest UNVERIFIED | spec |
| MCP | Current spec dated 2026-07-28; JSON-RPC 2.0; stateless requests, per-request capability negotiation; server features resources, prompts, tools; client features listed on the overview: elicitation only (sampling and roots are not listed there; I did not open the client pages to confirm removal). Extensions: Tasks, Skills over MCP, MCP Apps | VERIFIED | https://modelcontextprotocol.io/specification/latest |
| MCP Tasks extension | Server returns a durable `taskId`; states working, input_required, completed, failed, cancelled; polling via `tasks/get`, input via `tasks/update`, cancel is cooperative; capability negotiated per request. It is client-to-server tool execution, not peer messaging | VERIFIED | https://modelcontextprotocol.io/extensions/tasks/overview.md |
| ACP (IBM/BeeAI) | Merged into A2A, announced 2025-08-29 (IBM and Google post); BeeAI now uses A2A | RELAYED (search summary of a Linux Foundation blog post; I did not open it) | https://research.ibm.com/projects/agent-communication-protocol |
| ANP | Version 1.2 is latest; DID method `did:wba` plus human-readable WNS handles; layers include messaging profiles for direct and group messaging with end-to-end encryption; group E2EE "P6" still a candidate; no governance stated on the page | VERIFIED (own site) | https://agent-network-protocol.com/ |
| AGNTCY SLIM | IETF individual Internet-Drafts (`draft-mpsb-agntcy-slim-02` dated July 2026; a later rendering dated November 2026 exists); name-routed messaging over gRPC on HTTP/2 and HTTP/3; MLS group encryption described as optional in the newest text. Not opened by me | RELAYED (search results only) | https://spec.slim.agntcy.org/draft-mpsb-agntcy-slim.html |
| AG-UI | "Open, lightweight, event-based protocol" between agent backends and user-facing apps over HTTP and WebSockets; layered with MCP (tools) and A2A (agent to agent). Born from CopilotKit with LangChain and CrewAI. No governance stated | VERIFIED | https://docs.ag-ui.com/introduction |

How A2A separates Task from Message, exactly (VERIFIED, as above): two top-level objects; a task has an id, a lifecycle and artifacts; a message has a role and parts and may belong to a task or stand alone; a stream picks one pattern; outputs of work live in artifacts and not in messages; messages are explicitly unreliable for critical information. The lesson for us (INFERENCE): the standard that most carefully tried to serve both conversation and work refused to let a message carry a result.

### 2.8 What each family gets right and PROPOSAL on one protocol or two

PROPOSAL (not verified; for the research lead): two protocols, one envelope. Chat is an ordered, mutable-by-edit, human-readable log per room with one ordering authority. A typed record (precommitment, task, outcome) is a state machine with an owner and terminal states and must not be edited by a chat reaction. A2A's own text separates them; Slack agents and Linear keep the work object (issue, agent session) beside the chat. Chat messages can reference a record by id (as A2A's `contextId` groups messages and tasks), and a record's state changes can be posted into a room as system messages, so a human sees them without the two being the same object. Strongest objection: two protocols double the identity, auth and delivery work; mitigation is that both ride one authenticated channel and one id space, and the chat side can be the simpler one. I did not read go-choir's precommitment record format for this page; its fit with the Task states above is UNVERIFIED.

## 3. NOT FOUND and UNVERIFIED

- Why OpenAI retired group chats and why Microsoft retired consumer Groups: not on either page. The OpenAI page says only that the pilot was a way to explore collaboration; CryptoBriefing (RELAYED) says "simplify".
- Any official OpenAI page for a ChatGPT user-to-user "messages tab": NOT FOUND (searched help.openai.com via search).
- Notion agents in comments: NOT FOUND.
- Poe's own help or blog page on group chats (403); Poe bot-trigger rules and who pays: NOT FOUND.
- Character.AI group chat today: only 2023 coverage; UNVERIFIED.
- Midjourney in Discord, billing and visibility: UNVERIFIED.
- Slack: message id (`ts`) and ordering description from Slack itself; search, retention and push internals; whether Slack can read message content: NOT FOUND on pages read.
- Discord search, retention, push: not opened.
- Gemini `@Gemini` in a space: NOT FOUND.
- Copilot in Teams chats page: not opened.
- Zulip bot mention scoped to a topic: not on the page I read.
- Nostr relay cost: no source read. Marmot relay visibility (kinds 443-445): not on the page read; the NIP index lists kinds 443, 444, 445 and 10051 under Marmot.
- Whether MLS over ActivityPub deliverables shipped by June 2026; Mastodon's own roadmap post.
- Bluesky: primary Bluesky statement on built-in DM encryption (the 2024 post URL returned 404); years on Germ blog posts.
- A2A spec: 157,757 of 257,757 characters unread; AAIF governance date relayed from a foundation blog.
- ACP merger, AGNTCY SLIM current text: search results only.
- Microsoft's 2025-10-23 Groups launch details (32 people) are RELAYED from press.
- Anything in go-choir (precommitment records, current architecture, Mike): not read by this researcher.

## 4. Questions for the owner

1. Is the product claim "chatbots should be chat apps" tested against the retirements? Options: (a) treat the ChatGPT and Copilot retirements as a warning and ship DMs as a minimal feature first; (b) treat them as a failure of group-chat-with-a-bot and build human DMs without the agent in the room first; (c) ignore. Conservative default: (b), with the agent joining a room only by explicit summon.
2. Who pays for an agent turn in a room? Options: the summoner (ChatGPT's rule), the room owner or an admin budget (Claude Tag, Linear), the agent's own owner. Conservative default: the summoner, with an owner-set cap on the room.
3. What does the agent see in a room? Options: whole room (ChatGPT, Claude Tag), invoking message plus window (Meta AI, 30 days), only the invoking message and its replies (Telegram). Conservative default: the invoking message, its thread or topic, and a bounded window, shown to every member as "what the agent saw".
4. Room unit: flat room, thread, or Zulip-style topic? Conservative default: flat room with threads; revisit topics after the first agent summon design.
5. One protocol or two (section 2.8)? Conservative default: two protocols, shared identity and envelope, chat messages referencing record ids.

## 5. Sources (every URL opened, read 2026-12-09 unless stated)

Opened and used:
- https://help.openai.com/en/articles/12703475-group-chats
- https://openai.com/index/group-chats-in-chatgpt/
- https://cryptobriefing.com/openai-retires-chatgpt-group-chats-messages-tab/ (dated 2026-07-11; secondary)
- https://support.microsoft.com/it-it/microsoft-365-copilot/learning/changes-microsoft-copilot-app
- https://www.microsoft.com/en-us/microsoft-copilot/blog/2025/10/23/human-centered-ai/ (did not mention Groups)
- https://support.microsoft.com/en-us/groupme/what-is-copilot-in-groupme
- https://support.claude.com/en/articles/16762496-share-a-chat-with-specific-people
- https://www.anthropic.com/news/introducing-claude-tag
- https://techradar.com/pro/bringing-claude-tag-into-slack-is-about-making-ai-multiplayer-you-can-now-tag-claude-directly-in-slack (2026-06-25; secondary)
- https://www.messenger.com/help/1093117295527969
- https://techcrunch.com/2025/11/18/poes-ai-app-now-supports-group-chats-across-ai-models (secondary)
- https://support.google.com/chat/answer/15345722
- https://telegram.org/blog/ai-bot-revolution-11-new-features/?setln=en
- https://linear.app/docs/agents-in-linear
- https://docs.slack.dev/ai/developing-agents ; https://docs.slack.dev/changelog/2026/02/17/slack-mcp ; https://docs.slack.dev/apis/events-api/ ; https://docs.slack.dev/apis/web-api/using-the-conversations-api
- https://slack.engineering/real-time-messaging/ ; https://slack.engineering/scaling-datastores-at-slack-with-vitess/
- https://slack.com/help/articles/360019110974-Slack-Enterprise-Key-Management
- https://discord.com/blog/how-discord-stores-trillions-of-messages ; https://docs.discord.com/developers/topics/gateway ; https://docs.discord.com/developers/reference ; https://docs.discord.com/developers/interactions/overview
- https://discord.com/blog/every-voice-and-video-call-on-discord-is-now-end-to-end-encrypted ; https://discord.com/blog/meet-dave-e2ee-for-audio-video
- https://zulip.com/help/introduction-to-topics ; https://zulip.com/api/running-bots ; https://zulip.readthedocs.io/en/latest/overview/architecture-overview.html ; https://zulip.readthedocs.io/en/latest/production/requirements.html ; https://github.com/zulip/zulip
- https://www.w3.org/TR/activitypub/ ; https://docs.joinmastodon.org/user/posting/ ; https://docs.joinmastodon.org/user/network/ (no E2EE statement)
- https://socialwebfoundation.org/?c=2204 ; https://github.com/swicg/activitypub-e2ee ; https://www.privacyguides.org/news/2026/04/15/mastodon-to-get-e2ee-for-private-messages-thanks-to-sovereign-tech-fund/ (secondary)
- https://raw.githubusercontent.com/nostr-protocol/nips/master/17.md ; .../29.md ; .../README.md
- https://github.com/marmot-protocol/marmot ; https://github.com/marmot-protocol/whitenoise
- https://atproto.com/specs/did ; https://www.germnetwork.com/blog/germ-dm-for-at-protocol-is-live ; https://www.germnetwork.com/blog/germ-dm-is-now-on-messaging-layer-security
- https://a2a-protocol.org/latest/specification/ (first 100,000 of 257,757 characters) ; https://aaif.io/blog/a2a-v1-0-a-builder-s-guide-part-1-discovery-tasks-and-clients (2026-08-27)
- https://modelcontextprotocol.io/specification/latest ; https://modelcontextprotocol.io/extensions/tasks/overview.md
- https://docs.ag-ui.com/introduction ; https://agent-network-protocol.com/

Seen only as search-result listings (RELAYED or UNVERIFIED, not opened): Slack and Salesforce blog posts on the RTS API; Fortune, The Register, TechCrunch, Engadget on Claude Tag; the-decoder, Windows Central on Copilot Groups; EFF and Heise on WhatsApp; TechCrunch 2024-05-22 and 2025-07-30 on Bluesky and Germ; Least Authority audit pages; IBM and Linux Foundation pages on ACP; IETF datatracker pages on SLIM; Telegram Bot API changelog; Android Authority, BGR on ChatGPT DMs; Character.AI coverage.

Failed: https://docs.bsky.app/blog/direct-messages (redirect then 404 at https://bsky.network/blog/direct-messages); https://poe.com/blog/group-chats (403).

Repo files read: none. Page written: this file.

## Appendix: summary table (question 8)

| System | Unit of conversation | Ordering authority | Who can read | Agents as members | Cost to run small | Licence |
| --- | --- | --- | --- | --- | --- | --- |
| Slack | workspace, channel, thread, DM, group DM | server (channel hashed to one Channel Server; persisted before delivery) | Slack (no E2EE on pages read; customer keys option) | yes: apps, agents, MCP server | hosted only; not self-hostable (UNVERIFIED, not checked) | proprietary |
| Discord | guild, channel, thread, DM, group DM | server (snowflake ids; channel-bucket partitions) | Discord for text; voice and video E2EE (DAVE) | yes: bots, interactions, intents | hosted only (not checked) | proprietary; DAVE implementation open source |
| Zulip | channel plus topic, DM | server (PostgreSQL) | server operator | yes: bots by mention or DM | 1 CPU, 2 GB for under 100 users (documented) | Apache 2.0 |
| ActivityPub / Mastodon | addressed Note | none global; per-server delivery | sender and receiver server admins | actors can be bots | a Mastodon server; not measured here | W3C Recommendation; Mastodon licence not read |
| Nostr NIP-17 | gift-wrapped rumor | none; relay stores by event | recipient only (relay sees recipient tag) | any keypair | relay cost: NOT FOUND | NIPs: public; Marmot MIT |
| Nostr NIP-29 | relay-enforced group | the relay | the relay (no encryption in spec) | any keypair | NOT FOUND | public spec |
| Marmot / White Noise | MLS group | MLS epoch plus transport | members only | any keypair | NOT FOUND | MIT (spec); AGPL-3.0 (legacy app) |
| Bluesky DM | conversation | Bluesky service (centralised, RELAYED) | Bluesky staff in rare cases (RELAYED) | n/a | n/a | n/a |
| Germ DM on atproto | MLS 1:1 | MLS | members only | not checked | n/a | not checked |
| ChatGPT group chats | group chat, up to 20 invited | OpenAI | OpenAI | ChatGPT as responder | n/a | retiring |
| Claude Tag | Slack channel | Slack | Slack and Anthropic (per admin) | Claude as shared member | admin spend caps | proprietary |
| A2A | task (with messages) plus context | the serving agent | the two agents | agents are the parties | SDK plus web server | open (licence not read) under AAIF |
| MCP Tasks | task handle | the server | client and server | n/a | n/a | open (licence not read) |
