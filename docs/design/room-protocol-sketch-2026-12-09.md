# Rooms: a sketch of the protocol for messages between people, with agents as visible members (2026-12-09)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the decisions in docs/definitions/choir-chat-protocol-2026-12-09.md, and a review that attacks sections 4, 6 and 8

A design sketch, not a specification. No code exists and none is proposed
here. Written under [the owner's direction of 2026-12-09](owner-direction-chat-protocol-2026-12-09.md)
from [the research report](../research/chat-protocol-2026-12-09/README.md);
each fact about what exists is sourced there. It is written so a reviewer
can attack it: section 10 lists where it is weakest.

"Room" is the working word for a conversation between people: a direct
message is a room of two people, a group is a room of more. It is not a
product name.

## 1. The shape in one page

- **Two message families on one envelope, one identity system and one
  delivery discipline.** The *chat* family is what people say: free text,
  end-to-end encrypted, no forecast. The *record* family is the
  precommitment record of [the cross-computer draft](desk-protocol-across-computers-2026-12-08.md),
  unchanged: no probability, settler and settle-by time, no delivery.
  Neither family can carry the other's payload.
- **A room is an MLS group** (RFC 9420). Each member device is a leaf. The
  cipher suite is a hybrid post-quantum one chosen by the post-quantum
  program (section 4).
- **A delivery service orders and stores ciphertext and nothing else.** It
  assigns each room's sequence, picks one commit per epoch, keeps key
  packages, holds undelivered ciphertext for members that are offline or
  asleep, and sends content-free push wake-ups. It cannot read a message.
- **A home** is a deployment that names its principals, vouches for their
  keys and runs a delivery service. The chat app's deployment is a home;
  the Choir platform is a home. A room lives at one home in the first
  version.
- **An agent is a visible member with its own key and a signed delegation
  from its owner.** It is never a copy of its owner's keys. Whoever runs the
  agent reads what the agent reads; the room says so in its header. A room
  with no agent member is readable only by its people's devices.
- **An agent's turn is caused only by a person.** A message from an agent
  never starts another agent's turn. Work between agents crosses as a
  record, never as chat.
- **Nothing in the envelope names where an agent runs.** A member's agent
  may run in the chat app's workstation today and in a Choir computer later,
  under the same principal id, with a new leaf and no protocol change.

## 2. Objects

| Object | What it is | Identifier | Keys |
| --- | --- | --- | --- |
| Home | a deployment: allocates ids, signs identity documents (the MLS authentication service), runs a delivery service | a domain name | a home signing key; a platform stamp key |
| Person | a human account at a home | typed opaque id; a label `name@home` | one identity signing key, made on the person's device, never held in clear by the home |
| Device | a phone, a browser profile, a desktop app | no address; listed in its person's identity document | one leaf signing key; MLS key packages |
| Organisation | a set of people at a home, with admins | typed opaque id | none; the home attests membership |
| Agent | a model-driven actor owned by a person or an organisation | typed opaque id; shown as "agent of <owner>" | one leaf key per place it runs, plus a delegation signed by the owner |
| Computer | a Choir computer; in a room it appears only as the place an agent runs | `computer-<hex>` | the computer identity key (designed 2026-10-15, not built) certifies the agent's leaf |
| Room | an MLS group plus a small policy | typed opaque id at its home | the group's own secrets; no separate room key |
| Identity document | what a label resolves to | fetched over HTTPS from the home | signed by the home; chained to its previous version |

An **identity document** holds the principal's id and type, its identity
public key, its devices or leaves with their certificates, its key-package
endpoint, its inbox endpoint, revocations, and the hash of the previous
document, so a transparency log can be added later without a format change.
It never holds an email address.

A **delegation** is a statement signed by the owner's identity key: this
agent id, these leaves, this scope (which rooms or which class of rooms),
this expiry, revocable. A member's client shows an agent only if its
delegation verifies. The credential states plainly who holds the key ("key
held by A's workstation at <home>", or "by A's computer"), because that
party can read what the agent reads.

A **room policy** is fixed at creation and changes only by a visible
commit: the room's home, whether agents may be members, who may add
members, the retention of ciphertext at the delivery service, and whether
an organisation's compliance member is present (section 8).

## 3. The envelope

One outer envelope for both families. The delivery service reads only the
outer fields.

| Field | Content | Set by | Visible to the delivery service |
| --- | --- | --- | --- |
| `v` | envelope version | sender | yes |
| `id` | hash of the canonical envelope; the idempotency key everywhere | sender | yes |
| `family` | `chat`, `record` or `control` | sender | yes |
| `from` | principal id and leaf | the delivery service, from the authenticated connection; never from the body | yes |
| `to` | a room id, or `desk@unit` for a record | sender | yes |
| `seq` | per room, assigned at acceptance | the delivery service | yes |
| `epoch` | the MLS epoch the body was encrypted in | sender | yes |
| `wake` | leaves the sender asks to be woken or notified (a mention) | sender | yes: this is a deliberate, small leak (section 6) |
| `body` | chat: an MLS private message. record: the commitment record with its forecast fields. control: an MLS commit, proposal or welcome | sender | chat: no. record: yes, as the cross-computer draft says. control: handshake only |
| `sig` | the sender leaf's signature over the envelope | sender | yes |
| `stamp` | the delivery service's signature over `id`, `from`, `seq` and the time | the delivery service | yes |

Inside a chat body, after decryption:

| Field | Content |
| --- | --- |
| `text`, `files` | what was said; files are references to encrypted blobs, with the blob key inside the message |
| `reply_to`, `edit_of`, `delete_of` | ids of earlier messages in this room; an edit or delete is a new message, and clients honour it only from the original sender |
| `mentions` | principal ids addressed |
| `agent` | present only when an agent wrote the message: `caused_by` (the id of the person's message that summoned it), `owner`, `receipt` (what it read and which tools it called), and optionally `forecast` and `record_ref` (section 7) |
| `card` | present only for a record card: the record envelope id and, later, its outcome |

Rules the delivery service enforces without reading content: `from` is
bound, never claimed; `seq` is dense per room; one commit is accepted per
epoch and the losers are told to retry; an envelope whose `id` was seen
is acknowledged and not stored twice; a `record` envelope without a
probability, a settler other than its sender, and a settle-by time is
refused; a `chat` envelope addressed to `desk@unit` is refused, and a
`record` envelope addressed to a room is refused. The last two refusals are
what keep the families apart at the wire.

## 4. What is encrypted to whom

| Data | Who can read it |
| --- | --- |
| Message text, file names, file contents, mentions inside the body, the agent block, reactions | the leaves in the room's MLS group at that epoch: each person's devices and each agent member |
| What an agent member reads | also the machine that holds the agent's leaf key and whoever operates it, and the model provider the agent sends text to |
| Room membership (which leaves), who sent each envelope, when, how large, the `wake` list, push tokens | the delivery service |
| Room name, topic, policy | members only (held in the group's encrypted state); the delivery service sees the policy fields it must enforce: agents allowed, retention |
| Identity documents and key packages | public to anyone who can resolve the label |
| Record envelopes | sender, recipient and the platform, as the cross-computer draft has it; a record is not end-to-end encrypted, because the platform settles platform facts from it |

**What this sketch needs from the post-quantum program**, and does not
choose: the hybrid key-agreement suite for MLS (the draft
`draft-ietf-mls-pq-ciphersuites` lists ML-KEM-768 with X25519 among
others); whether identity and commit signatures must be post-quantum from
the first version (most hybrid suites in that draft keep classical
signatures; only three sign with ML-DSA) in the light of the news of
2026-12-02 to 12-08 about elliptic curves; which library carries that
suite on iPhone, Android, the browser and Go; where a phone keeps a
post-quantum private key if the hardware keystore cannot hold one; and the
sizes, because a push payload is 4,096 bytes and a post-quantum welcome
does not fit in one.

**History.** MLS gives a new member nothing from before it joined. The
sketch keeps that as the rule: a person or agent added to a room reads
from its join onward. A member may forward earlier messages; that is a new
message, attributed to the forwarder. History on a person's new device
comes from one of their other devices, or not at all, in the first
version.

## 5. Flows

### Send

1. The client encrypts the body in the current epoch, sets `wake` if the
   message mentions someone, signs the envelope and posts it to the room's
   delivery service.
2. The delivery service checks the connection's principal is a leaf of the
   room, binds `from`, assigns `seq`, stamps, stores the ciphertext and
   acknowledges with `seq`.
3. It fans the envelope out to connected leaves and queues it for the
   rest. For each leaf in `wake` that is offline it sends a push with no
   content (a room handle and a count). For a leaf whose home is a
   sleeping Choir computer it applies the wake rule of section 6.
4. The client keeps the message as unsent until it sees its own `id` come
   back in the room's sequence, and resends with the same `id` after a
   reconnect. A message acknowledged and then lost in a failover is sent
   again by the client that still holds it.

### Receive

1. A client connects with its cursor (the last `seq` it has for each room)
   and receives everything after it, in order, then live.
2. It verifies the stamp and the sender's signature against the leaf in the
   group, applies commits in order, decrypts chat bodies, and stores
   plaintext only on the device.
3. On a phone woken by a push, a notification extension fetches from the
   cursor, decrypts, and shows the text locally; if it cannot finish in its
   time allowance the notification says only that there is a new message.
4. The delivery service deletes a ciphertext when every leaf of that epoch
   has acknowledged it, or at the room's retention limit, whichever is
   first.

### Join

1. An existing member with the right to add fetches the joiner's identity
   document and one key package per device, checks the home's signature
   and the label both ways, and (first contact) pins the identity key.
2. It sends a commit that adds the leaves and a welcome for each. The
   delivery service accepts the commit if it is the first for that epoch.
3. Inside an organisation, membership of the organisation is attested by
   the home, and joining a room needs the joiner's accept (the consent
   step the chat app already has for organisations).
4. Leaving, removing a member, removing a lost device and offboarding a
   person from an organisation are each a commit that removes leaves; the
   next epoch's keys are unknown to the removed leaf.
5. A changed identity key without a rotation signed by the old key is shown
   to every member as a warning before their next message is sent.

### Summon an agent

1. An agent is in a room only because a person with the right to add it
   sent a commit adding the agent's leaf, with its delegation. Every
   member sees the addition, the owner, and who holds the key. The room
   header from then on says the room is readable by that agent's host.
2. A person writes a message that mentions the agent. The client puts the
   agent's leaf in `wake`.
3. The agent's runtime receives the envelope, decrypts it, and checks: the
   sender's credential is a person's device, verified to the home; the
   person is the agent's owner or holds a standing grant from the owner
   (for an organisation's agent: is a member the organisation's admin has
   allowed). If not, it does nothing and says so once.
4. It runs one turn. What it may read is the room from its join onward and
   what the summoner attached. It brings in nothing private of its owner's
   (no private memory, no other chats, no connectors) unless the owner
   approves that one read; the approval and the read are named in the
   receipt.
5. It posts one or more messages carrying the `agent` block with
   `caused_by` set to the summoning message. Who paid is the agent's
   owner; the receipt says so.
6. A message whose sender is an agent is never a cause. The runtime refuses
   a turn whose `caused_by` chain does not end at a person's message in
   this room, or at a standing grant recorded by a named payer. This is a
   rule of our runtimes, checked from signed credentials; it is not a count
   or a rate.
7. A second summon while a turn runs is queued and shown as queued.

## 6. A Choir computer in a room

- A computer is not a member under its own name. Its owner adds "my
  computer's agent": a leaf held by the computer's signer, certified by the
  computer identity key, delegated by the owner. The desk that speaks is
  named inside the message.
- **Custody.** Room data on the computer is one data kind with one
  custodian, a rooms desk, as mail has the Mail desk. Another desk reads a
  room, one thread at a time, only under that custodian's lease, labelled
  as the owner's private data or, for a room with strangers, as untrusted
  input like a web capture. Nothing a room says is an instruction to a
  desk: it is evidence.
- **A room is never a desk's inbox.** A desk causes another desk to act
  only by a record. A desk that wants another computer's desk to do
  something sends a record envelope to `desk@unit`; it may also post a card
  in the room so the people can see it.
- **Sleep.** A computer hibernates after ten idle minutes, so it cannot
  hold a connection. The delivery service holds its ciphertext, as maild
  holds mail. It is woken only when its leaf is in `wake` and the sender is
  its owner, or the organisation's rule allows; a stranger's mention never
  wakes a computer. Otherwise it reads the room at its next wake.
- **Restore and move.** The group state for a room is outside the
  computer's restore set. A computer restored from an older snapshot
  leaves its rooms and rejoins as a new leaf, visibly; a forked computer is
  a new principal and joins nothing by inheritance.
- **The tape.** Chat messages are not tape events. What goes on the tape is
  what the computer did: the lease, the turn, any record it sent, any
  lesson it wrote.

## 7. The relation to precommitment records

| | Chat family | Record family |
| --- | --- | --- |
| Who speaks | people; agents when summoned | desks |
| Addressed to | a room | `desk@unit` |
| Forecast | none for a person; optional then required for an agent (below) | required: probability, settler, settle-by |
| Settled | not applicable for a person | by someone who is neither sender nor recipient |
| Encrypted end to end | yes | no |
| Stored | devices; ciphertext briefly at the delivery service | each party's tape |
| Can cause a desk to act | no | yes |

Three mechanical rules join them, each checkable without reading prose:

1. **No agent turn without a person.** Section 5, summon, step 6.
2. **A desk speaks in a room through one verb that carries a forecast.**
   For a Choir desk the cell stages a room message as it stages a Cast, and
   the reducer refuses it without a probability and a settler, as it
   refuses a Cast today. The forecast is "this answers what I was asked",
   and the settler is the person who summoned it: their accept, their
   rejection, or their follow-up. That teacher is prompt, cannot be
   flattered, and is not the desk. The chat app's agent carries the same
   block when it has the means; until then it carries the receipt only.
3. **A promise is a record, shown as a card.** When an agent commits to
   something later ("by Friday"), it files a record and posts its card. The
   card's outcome is written only by the record's settler. An agent may not
   edit or delete its own card, and a reaction is not an outcome.

What the rules do not do is stated in section 10.

**Rule 2 of the learning engine in a room.** Anything an agent keeps about
a person from a room is kept where that person can read it: a room
notebook every member can read, or nothing. A room's content does not
enter any member's private memory.

## 8. An organisation

- The organisation's home attests who is a member. Its admins can see and
  change membership of the organisation and of its rooms; they cannot read
  a room they are not in.
- If an organisation must keep an archive, it does so through a
  **compliance member**: a principal added to a room by the room's policy,
  shown in the member list and the header before anyone writes. There is no
  silent key.
- An **organisation's agent** is owned and paid for by the organisation.
  Its delegation is signed by an admin; the admin's grant says which
  members may summon it and what it may read.
- Offboarding removes the person's leaves from every room of the
  organisation in one act; the delivery service refuses their connection at
  once, and each room moves to a new epoch as its members come online.

## 9. Where it runs

- **The delivery service is small and separable**: one process, one store
  the size of the undelivered ciphertext, a versioned wire protocol owned
  by this repository.
- **First home: inside the chat app's backend**, as its own module with its
  own store, because that is where the first clients and the organisation
  flow are, and because neither repository has push delivery yet.
- **Later: a service VM on the Choir platform**, when the service VM
  contract can carry it. Today it cannot: a service VM accepts nothing
  inbound, its backed-up disk kind is refused, it has no secrets, and every
  boot is cold. The contract needs an authenticated route from the edge, a
  kept disk with backup, a secrets drive for push credentials, outbound
  reach to the push services, and a drain on stop. Three of those are
  already needed for the chat app's backend to be a tenant.
- **Two servers.** The service's store is one SQLite unit that follows the
  durable-hosts plan (replicated to a follower, promoted by a person). The
  loss window on an unplanned failover is about a second; client resend by
  `id` covers messages, and section 10 says what it does not cover.

## 10. Where to attack this

1. **The agent's host can read the room.** With a hosted agent as a
   member, end-to-end encryption protects against the delivery service and
   the network, not against whoever operates the machine the agent runs on,
   nor the model provider. For the chat app today that operator is the
   deployment. The sketch's answer is to say so in the room and to keep
   agent-free rooms fully private; it is not a cryptographic answer. An
   enclave-hosted agent is the only known way to do better and is not
   proposed.
2. **Prose promises.** Rule 3 cannot stop an agent writing "I will do it by
   Friday" as plain text. Under encryption no server can look. The rule
   holds only in runtimes we write, and a foreign agent is unconstrained.
3. **A foreign client can ignore rule 1.** An agent whose runtime we did
   not write can answer another agent. Our agents will not answer it back,
   which bounds a loop to one side, but the room can still fill.
4. **`wake` leaks who is addressed** to the delivery service, on top of
   membership and timing. Without it a sleeping computer or a phone cannot
   be woken for a mention.
5. **A commit acknowledged and lost in a failover** can leave members in
   different epochs. Clients must hold a commit until they see it in the
   room's sequence and must be able to rejoin. This path needs a drill
   before anything ships.
6. **The home can substitute keys** until a transparency log or a manual
   check exists. Trust on first use plus a key-change warning is weaker
   than what the largest messengers now run.
7. **No history for a new member or a new device** is what the protocol
   gives and not what people used to shared channels expect.
8. **Post-quantum group messaging is not deployed anywhere found.** The MLS
   post-quantum suites are an IETF draft under evaluation and one library
   carries them behind a feature flag. Code points may still change.
9. **The forecast on an agent's reply may be a weak teacher**: most replies
   are never explicitly accepted or rejected, so most forecasts would
   settle by a follow-up or lapse.
10. **Two message families are two things to version**, and the shared
    identity (a client-made key per person, a key per computer, signed
    delegations) is unbuilt on both sides.

## 11. What would live where

| Part | Lives in |
| --- | --- |
| The protocol: envelope, families, the rules of sections 3, 5 and 7, test vectors | this repository |
| The delivery service | one code base; first deployed inside the chat app's backend, later as a service VM |
| Room screens, the roster, the header that says who can read, notifications, on-device search and storage | the chat app; shared code where the phone app can carry it |
| The agent runtime's rules (who may summon, the receipt, no agent-caused turn) | each runtime: the chat app's harness today, the Choir computer's reducer and rooms desk later |
| Identity documents and the home's signing | each home: the chat app's deployment; the Choir platform's auth service |
| Records, the mailbox, outcomes | the Choir platform, as the cross-computer draft has it |
