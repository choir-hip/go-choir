# Autocapital: compute credits for contributed compute, matched to the sources the paper cites (2026-12-20)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the decisions of section 11 and the deployed proofs of slices 1 to 3 (section 10); nothing here is built

> Read with [choir-system-definition-2026-12-24.md](choir-system-definition-2026-12-24.md) §1–§2: credit also goes to users who contribute their own inference (on-device or a linked inference subscription), kept distinct from verified public work and measured before anything is spendable.

Class of this file: green. Written on the owner's direction of 2026-12-20 for a design of Autocapital, the fourth word of the sequence Autoputer, Autopaper, Autoradio, Autocapital. The slices it describes are orange and red; each carries its own class and review (section 10). Nothing in this document is deployed, and no number in it is measured unless it says so.

Tags: **[V]** read at the place cited, not run. **[B]** belief or estimate, with its basis. **[N]** not checked. A starting value is a guess that a measurement of slice 1 replaces; CLAUDE.md's rule applies: "a limit we learned is not a limit we invented", so every bound below names the observation that will set it.

## 0. The recommendation

**Autocapital is the platform's one ledger of compute credits, kept by one custodian desk, and one rule that pays the sources.** Three sentences carry it:

1. People who supply compute to Choir's *shared, public* work (first the speech pipeline that thin clients depend on) earn **compute credits** for work the platform verified, and people who consume that work spend them.
2. For every credit spent or earned on work that serves public content, a **match** is set aside for the **source providers** whose journalism, feeds and podcasts grounded that content, and shared out by an attribution computed from the citation graph Autopaper already keeps.
3. During the beta a credit is **never money**: not transferable, not redeemable for cash, with no dollar field anywhere on the ledger. A provider's match is a **share of an epoch's pool**, not a debt. Real money, if it ever enters, enters as one owner act per epoch, after counsel (section 7).

What makes this safe to build now is the order, not the cleverness: **slice 1 measures and writes nothing that anyone can spend** (section 10). The ledger kernel, the verification of strangers' work and the provider portal each land only after the number before it has been observed.

What it deliberately does not do: it never gates our own model calls ("too many model calls is a code problem to fix, not a limit to impose", owner, 2026-11-10); it never sends a private byte to a contributor; it never lets a stranger's device decide what is true.

## 1. Why this, and why not yet

### 1.1 The flywheel

```
Autoputer  -> a persistent computer, its own models and keys, its own desk of agents
Autopaper  -> the public record: captures, signed story versions, citations   (live since 2026-10-13)
Autoradio  -> listeners; free, thin, or paid; the demand for speech and the attention signal
Autocapital-> the meter and the ledger that make the three pay each other
```

The loop, in one turn of the wheel: a listener on a Kobo or a weak Android asks the radio to speak a public story. Speech for a public story is the same bytes for everyone, so it is made **once** and cached. Someone's spare machine makes it (or ours does, if no one is free), the platform checks it, and the machine's owner earns credits. The listener spends a fraction of a credit, or part of a free allowance. The pool the platform sets aside from that credit goes to the publishers whose reporting the story rests on, in proportion to how much the network actually listened to and how independently the story was sourced. Publishers who see credit arrive have a reason to be citable: first-party feeds, clean metadata, original reporting. The corpus gets better, the next story is cheaper to ground, and the speech for it is cheaper to make.

The arbitrage this uses is already named in [big-picture.md](../big-picture.md) ("What we arbitrage"): research and speech amortised once per item, and compute that runs where it is already paid for. Autocapital is the accounting that lets other people's compute and other people's reporting enter that table without trusting them.

### 1.2 Why onboarding waits

The owner's order ([big-picture.md](../big-picture.md), "The product sequence to marketing", 2026-12-19) puts the app, the learning engine and the media team before marketing, and 1.7 ("solid economics: metering; one unit of account; credits; people's own sources as the paid step") after the platform is production. Onboarding contributors and providers waits for four things, each of which is a prerequisite, not a preference:

| Prerequisite | Why it must come first | Today |
| --- | --- | --- |
| **One unit of account and a rate card** | A credit that means different things in different places cannot be audited. | No unit exists. The gateway logs input, output and cached tokens per call [V] `internal/gateway/handlers.go:1314-1319` and counts calls per computer and provider each hour, as visibility only [V] `internal/gateway/call_tally.go:12-20`. Voice and transcription carry `audio_seconds` [V] `internal/podcastworker/client.go:212-214`. Nothing sums them into one measure. |
| **Verification that does not trust the worker** | An unverified worker is paid to lie. | The podcast worker is one operator's fleet with one operator key; a result replaces the last [V] `internal/podcastworker/serve.go` header comment. There is no checker. |
| **Citations that survive adversaries** | Money attached to a citation count invites farming it. | Autopaper's citations are rich ([V] `internal/platform/publication_citation_sources.go`) and K9's L9 already counts a cited Choir story as its underlying outlets [V] `internal/worldmachine/views.go:736-750`. No weight, no independence test beyond L9. |
| **A listener signal that is not a client's word** | Attention is the weight; a client can claim any attention it likes. | The thin-client programme and speech API does not exist yet (K17 station S2, [goal file](../definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md), `status: pending`). |

Prerequisite 4 is the most useful one: the server-side speech cache of K17 S2 is both the first consumer of Autocapital's pool and the first source of attention the server itself observes, so the two are one build.

## 2. Terms and the shape of the system

| Term | Meaning |
| --- | --- |
| **Credit (cc)** | The unit of account. Stored as integer micro-credits (`ucc`, 10^6 per credit) in an int64. Non-transferable, no cash value. |
| **Work class** | A kind of metered work with a rate-card line: `gateway_tokens`, `stt_seconds`, `tts_seconds`, `podcast_transcript_seconds`, later `vm_hours`. |
| **Work order** | An issued, content-addressed request for one unit of pool work. Names its input by hash in the **public** store (section 6). |
| **Receipt** | The signed evidence a ledger entry rests on: a gateway request id and its log line, or a work order's result hash plus the verification verdict. |
| **Contributor node** | A machine a person supplies to run pool jobs. Not a Choir computer; it holds no computer's state. |
| **Source provider** | A publisher, feed owner or podcast show that has **claimed** its origin identity (section 5.5). |
| **Epoch** | The attribution window. Seven UTC days, with a provisional daily statement. Seven because the anonymous aggregate seam already bounds its day buckets to a seven-day window [V] `internal/worldmachine/privacy.go:48-52`. |
| **Match pool** | The credits set aside in an epoch for providers: shares of the epoch's pool, not fixed claims. |

Three participants and one custodian:

```
 listeners (thin, free, paid)        contributors (nodes)         source providers
        |  spend / allowance               |  earn                        |  match shares
        v                                  v                              v
 +--------------------------------------------------------------------------------+
 |  AUTOCAPITAL desk (custodian of the credit kinds; sole reader and writer)      |
 |   meter intake -> rate card -> posting kernel (deterministic) -> ledger        |
 |   work broker (orders, leases, results)   verification   attribution (pure)    |
 +--------------------------------------------------------------------------------+
        ^ observations only                  ^ public store refs only
 gateway, voice service VM, podcast worker   corpus / edition (the public record)
```

## 3. The ledger and the custodian desk

### 3.1 Autocapital as a custodian

Per doctrine I26 ([choir-doctrine.md](../choir-doctrine.md)): "each data kind has one custodian desk with sole read and write authority over it", desks reach each other only through precommitment records, and a grant over a kind flows through the custodian's lease. Autocapital is a **package desk**, registered like every other desk, and the custodian of these kinds:

| Kind | What it holds |
| --- | --- |
| `choir.capital_account` | an account: owner reference, class, created time |
| `choir.capital_entry` | one posting (below) |
| `choir.capital_rate_card` | a versioned rate card, signed by an owner act |
| `choir.capital_epoch` | an epoch statement: totals, shares, the attribution digest |
| `choir.capital_claim` | a source provider's claim of an origin identity |
| `choir.capital_node` | a contributor node's key, class set, trust, hold |

**Where it runs.** On the platform side, with the edition and corpus services, **not inside any user's computer**. Balances span computers, and a computer can be restored, forked or rolled back ([computer-ontology.md](../computer-ontology.md)); a restore must never rewind a ledger. A user's computer gets a **read-only projection** of its own account (balance, recent entries, a receipt viewer), the way a tape's projections work. This is invariant L-1 below.

**An RLM desk with a deterministic kernel.** The desk's model-driven side judges, it does not post. Posting is a Go function, `Post(txn)`, that either appends a balanced transaction or refuses; no model output reaches it unvalidated. The desk's judgment work is: reading anomaly flags, proposing a *compensating* transaction for the kernel to validate, writing an epoch statement's narrative, and explaining an entry to its owner. Calls to Jev for that judgment follow the one-call rule (all of an epoch's questions in one context).

### 3.2 The ledger

Double entry, append only, one writer.

```
Entry {
  entry_id      ULID                              // unique, time-ordered
  txn_id        ULID                              // groups the legs of one event
  account       AccountRef                        // {kind, id}
  unit          "ucc"                             // one unit in beta: no currency field exists
  amount        int64                             // signed micro-credits
  class         work class | grant | match | hold | vest | slash | reversal
  receipt_ref   hash of the receipt               // gateway request id + log hash, or work order + result + verdict
  rate_card     version the amount was computed under
  epoch         epoch id
  prev          hash of this account's previous entry   // per-account chain
  hash          sha256 over the canonical entry
  at            server time (authoritative)
}
```

**Invariants.** Each is checked by the kernel on every post and again by a nightly reconciler that reads the ledger and nothing else.

- **L-1. Platform custody.** The ledger lives outside every computer's tape and state. A computer restore, fork or rollback changes no balance.
- **L-2. Balanced.** For every `txn_id`, the legs sum to zero. Credits are created and destroyed only against named platform accounts (`platform:reserve`, `platform:allowance`, `platform:match_pool(epoch)`, `sink:slashed`, `sink:expired`).
- **L-3. Append only, zero silent mutation.** There is no update and no delete. A mistake is corrected by a `reversal` entry that names the entry it reverses and carries its own receipt. A reversal of a vested earning is allowed only into a negative `hold` position, never into silence.
- **L-4. Per-account hash chain, daily root.** Each account's entries chain by `prev`; each UTC day yields a Merkle root over the day's entries. The root is published inside the public epoch statement and copied to the cold tier ([K11](../definitions/choir-tiered-storage-and-s3-cold-archive-2026-12-16.md)). The witness machine's chain-with-append-only-file pattern [V] `docs/reference/WITNESS.md` ("Reading the record") is the reference for a record only an outsider can check; a third copy of the root outside both servers is a station of slice 2, not a given.
- **L-5. A balance is a fold.** A balance is the sum of an account's entries and nothing else; a cached balance is a projection and is rebuilt, never trusted.
- **L-6. Every entry has a receipt.** An entry whose `receipt_ref` does not resolve is refused. The receipt names the evidence (the gateway log line, the result hash and the verifier's verdict) so an auditor can recompute the amount from the rate card.
- **L-7. Rate cards move forward only.** A rate card takes effect at a stated time and never rewrites earlier entries. Changing one is an owner act on the tape ("a grant that spends the owner's money is an owner act on the tape", CLAUDE.md).

### 3.3 The unit of account

**One credit is one reference-core-second.** The reference is defined once, in the rate card's preamble: a named host class, one thread, running a named reference job at full load; slice 1 fixes it by measurement (section 10). The physical anchor makes two things true: contributor work is valued by what the platform would have spent to get the same verified result, and any rate can be re-derived by running the reference job again.

- **Compute work classes** (`stt_seconds`, `tts_seconds`, `podcast_transcript_seconds`) have a rate `ucc` per audio-second, set to the measured reference-core-seconds per audio-second on the reference engine. For tstt on one thread, [V] [tstt.md](../reference/tstt.md) names the engine and one thread per job but gives no real-time factor in the lines read; **the real-time factor is [N]** and is slice 1's first measurement.
- **`gateway_tokens`** has a rate `ucc` per thousand input, output and cached tokens by model family. These come from the provider's price, which is dollars. The conversion from dollars to reference-core-seconds is done **off the ledger**, once, by the owner's act that signs the rate card; the ledger and every user surface see credits only.
- **Valued by verified work, never wall time.** A slow device earns the same per verified audio-second as a fast one; it completes fewer jobs. Wall time is gameable (a node can idle) and device speed is a fact about the contributor, not the work.

### 3.4 Metering hooks

Every hook is **observation**: it emits a meter event and returns. None refuses, delays or rate-limits a call, per the no-limits rule. Events are written to a spool and posted to the kernel asynchronously, idempotent on a request id.

| Hook | Where | Event | Basis |
| --- | --- | --- | --- |
| Gateway model tokens | beside the existing `h.calls.Served(...)` at `internal/gateway/handlers.go:561` and `:646` | `{computer, provider, model, in, out, cached, request_id}` | tokens already read at `:1314-1319` [V] |
| Shared voice (STT of a voice turn, TTS of a line) | the thin-client programme and speech API (K17 S2) and the voice service VM | `{principal, class, audio_seconds, engine, cache_hit}` | **does not exist yet**; defined here, built with K17 S2 |
| Podcast transcription | the existing `PutTranscript` path | `{episode, engine, audio_seconds, file_seconds, worker}` | the fields exist [V] `internal/podcastworker/client.go:212-214` |
| Verified contributor work | the work broker | `{order, node, class, units, result_hash, verdict}` | new, slice 2 |
| VM hours | vmctl lifecycle | `{computer, ref_class, hours}` | **out of scope for slices 1 to 3**; named so the unit stays one |

A cache hit is metered as a hit (it costs the platform nothing and earns no one anything; it counts as consumption for attribution, section 5). **The metering path never becomes a limit.** Where a free listener's allowance runs out, section 8 says what happens, and it is a bound on what strangers can cause, not a bound on our calls.

## 4. The two sides

### 4.1 Supply: three ways in, one of which is not contributor work

| Mode | Who | What they supply | What they earn | Trust needed |
| --- | --- | --- | --- | --- |
| **Self-serve (BYO)** | a person with a Choir computer | their own provider keys or local models, serving **their own** computer's jobs | nothing is minted. Their consumption is recorded at the rate card as **notional** spend (`self_served`), so attribution still sees what they listened to. | none: nothing leaves their computer |
| **Contributor node** | anyone with a spare machine | CPU (and GPU) running **pool jobs** over **public** inputs | credits for verified work | the broker verifies; the node is trusted with nothing |
| **Own host** | a person running an Autoputer host on their desktop | their own computer's VM (heterogeneous-hosts, [1.6 in big-picture](../big-picture.md)) | avoided cost on their own computer, shown as credit at the rate card for `vm_hours` (when that class opens) | none: the host holds only the owner's own state. **A user-supplied host never receives another person's computer.** |

Two consequences the owner should see:

- **Bring-your-own keys never serve other people.** A key is the contributor's own secret. A contributor node may call the contributor's own provider *inside the node* to do a pool job whose output the platform can verify; the key never reaches the platform. Pool jobs that call an LLM and whose output cannot be verified deterministically (section 6.2) are **not offered to nodes** in slices 1 to 3.
- **Self-serve is not earning.** The earned-credits side is bounded by real, verified, platform-demanded work (section 6.5). A person who runs their own models for their own use saves the platform money without being paid for it, and still appears on the attention side of the match.

### 4.2 Demand: who spends

- **Paid computers** spend credits on their own gateway tokens and VM hours (the rate card prices them; the plan's subscription includes a credit grant; slice 3 does not sell credits).
- **Free thin clients** (weak Androids, the 512 MB Kobo, web) spend an **allowance** on shared voice. They have no account and no computer (big-picture decision 10); the allowance is keyed to a **device key**, not an account (section 8).
- **The platform** spends on its own work (Autopaper's newsroom). Platform spend is **recorded for attribution and match**, and posts to `platform:cost`, which is a reference table, not a user balance.

### 4.3 The match

**Rule.** For each epoch, `pool(E) = ρ × Σ credits(j)` over jobs `j` in `E` whose class serves public content (`tts_seconds` of a public story, `podcast_transcript_seconds`, a listener turn grounded on retrieved public items, newsroom tokens that wrote a published story) and whose receipt is verified. The pool is created against `platform:match_pool(E)` and **distributed by attribution** (section 5), so every such credit triggers a match and the whole pool is always shared out.

- **One trigger per job, not per leg.** A pool job has a spend leg (the listener), an earn leg (the contributor) and one match set. Counting the earn and the spend legs both would double the pool for the same work.
- **Only content-serving classes.** Private work (VM hours, self-development, mail) has no source to match; the brief's "every compute credit" is read as "every credit on work whose output serves content that sources grounded".
- **ρ is a rate-card parameter, not a promise.** Slice 1 measures `Σ credits(j)` and the resulting pool sizes under candidate values; the owner sets ρ (decision D3). A starting hypothesis is `ρ = 1` (a one-for-one match) **[B]**; it is not a design fact.
- **Shares, not debts.** The pool is a fixed size per epoch; a provider's balance is `share × pool`. If total demand for payout ever exceeded funding, every provider scales together. Nothing in the ledger promises a fixed number of anything to anyone. This is what lets the system run for a year before a payout rail exists.

## 5. Attribution: how the pool finds the sources

### 5.1 It is a pure function

`Attribute(snapshot, window, aggregates) -> shares` is a **pure function of stored relations**, in the style of K9's laws L1 and L5: no new tables, no mutation, reproducible by anyone with the same inputs. It lives beside the K9 views (`internal/worldmachine`, a new `attribution.go`) and reads the hypergraph that K9 already stores (`choir.wm_source`, `wm_event`, `wm_citation`, with the `cites` and `backs` edges) [V] `internal/worldmachine/doc.go`. The epoch statement records the **attribution digest** (the hash of the inputs and the result); a second computation yielding a different digest is a defect that holds the epoch open (section 9).

### 5.2 The graph it walks

Autopaper's publication bundle already says which sources a story cites: `PublicationSourceEntity` rows and their transclusions, enriched into `PublicationReference` entries with `CitationNumbers` and a `PublicationID` for a cited own-host story [V] `internal/platform/types.go:142-186`, `internal/platform/publication_citation_sources.go`. The pinned block a transclusion resolves to is stronger evidence than a bare link [V] `info.transclusions`, `info.captureID`, `info.refCID` in `enrichPublicationCitations`. K9's L9 resolves a cited Choir story to the **external origin publishers beneath it**, cycle-safe, sanitising platform and Choir self-reports [V] `internal/worldmachine/views.go:757` (`UnderlyingOutlets`). Attribution is built from exactly these.

### 5.3 The weight of one story

For a published version `v` with references `R(v)`:

```
origin(r)   = UnderlyingOutlets(S, r)                 // L9: strictly external origin publishers
g(r)        = 1.0 pinned transclusion to a resolved block
              0.5 cited in text, no pinned block
              0.2 retrieved by the turn but not cited      // listener turns only
ind(v)      = number of distinct ownership groups among all origin(r)   // section 5.4
c(v)        = 1.0 if ind(v) >= 2 else kappa                // kappa < 1; starting 0.5 [B]
w(v,p)      = c(v) * ( sum over r with p in origin(r) of g(r) / |origin(r)| )
              / ( sum over all r of g(r) )                 // so sum_p w(v,p) = c(v)
```

`c(v)` is the **independent multi-source corroboration** term: a story resting on one ownership group is discounted, a story corroborated by two independent groups is not. It reuses the machinery of `OutletCorroboration.Corroborated` [V] `internal/worldmachine/views.go:745` (default minimum of two outlets, `CorroborationMinOutlets`). The discount is relative, not a deduction: the pool is re-normalised across the epoch (5.5), so a lone scoop still earns, less than the same story with a second independent source. **Raw crawl count and raw citation count do not enter** except through `g(r)` per reference of a published story; a source captured a thousand times and cited by nothing gets weight zero.

### 5.4 Independence: what counts as two

The attack on corroboration is to make one source look like two. Four rules, each checked in slice 1 against the real graph:

1. **Origin, not mirror.** A syndicated or mirrored copy is credited to the origin publisher (L9 already does this for a cited Choir story; extending it to external mirrors is the work). Origin among near-duplicate captures is the **earliest capture time** of the duplicate set (captures are content-addressed by sha256 [V] `internal/platform/captures.go:25-29`; near-duplicates need an embedding or shingle test, the measured size of which is slice 1's question).
2. **Ownership groups collapse.** Domains and feeds claimed by the same provider account, or declared as the same syndication family, are one group. An unclaimed domain is its own group until a claim says otherwise.
3. **Self-citation is excluded.** Choir's own stories and the platform's reports never count as an outlet (L9 [V] `TestUnderlyingOutletsSanitizesPlatformAndChoirSelfReports`).
4. **Cross-citation rings collapse.** Providers that cite each other's reporting in the same epoch more than they are cited by anyone else are flagged to the desk for review; their citations between each other carry no corroboration.

### 5.5 Attention and the pool share

```
A(v)        = sum over distinct verified listeners of min(listened_seconds(v), length(v))
              // each listener once per story; k-anonymous (section 5.6)
rep(p)      = clamp( CorpusReputation(p).Score, 0.5, 1.5 )   // K9's settled-outcome trust; 1.0 neutral
mass(v,p)   = ( lambda * 1  +  (1 - lambda) * damp(A(v)) ) * w(v,p) * rep(p)
share(p)    = sum over v of mass(v,p)  /  sum over all p', v of mass(v,p')
pool(p)     = share(p) * pool(E)
```

- **`damp`** is sub-linear (a logarithm or square root) so volume of attention to one story does not dominate; it is the main defence against a farm that buys attention for a single story.
- **`lambda`** is the weight of "cited at all" against "listened to": a story nobody listened to (and so below the k floor) still counts a little, or a long tail of careful small sources would earn nothing. Starting `0.3` **[B]**, set from slice 1's measured concentration (see 10.1).
- **`rep(p)`** is K9's `CorpusReputation` [V] `internal/worldmachine/scoring.go:382`: a provider whose past claims settled true weighs more; a self-score never counts (K9's rule L8). The clamp keeps a poor early record from zeroing a provider and a good one from capturing the pool.

### 5.6 Verified attention, not client-reported attention

Attention is the weight an adversary most wants to forge, so it is bounded by **physical** facts first:

- **A person cannot listen faster than time passes.** Seconds counted for one device are capped at the wall seconds since its session began.
- **The server sees thin-client playback.** For a thin client (the Kobo, web, a weak Android), audio is fetched from the platform in chunks (K17 S2); the server sees which chunks were requested and when. A client that asks for an hour of audio in a minute earns an hour of *fetch*, not an hour of listening. Seconds count only when chunk requests keep pace with play time.
- **On-device voice is client-reported and weighs less.** An iPhone playing locally generated speech reports through the Listener Feedback Event seam (K14, Seam 1). Reports are counted at a lower weight tier than server-observed playback and only inside an aggregate.
- **Per-account and per-device daily cap.** Seconds counted per principal per day have an upper bound (starting value 4 hours **[B]**). It is a bound on what a stranger can cause; it is not a limit on any of our own calls.
- **k-anonymous aggregation.** No individual listener's attention reaches attribution. A per-story count is used only when at least **k = 5** distinct listeners contributed, quantised on the same 0.01 grid, bucketed to UTC days, with the same fail-closed discipline as K9's WM8 `AnonAggregate` [V] `internal/worldmachine/privacy.go` (`MinAnonAggregateK = 5`, day buckets, quantisation, closed enums, no identifiers). Stories below the floor contribute only the `lambda` term.
- **Independence of listener from provider.** Attention from accounts linked to the provider (same claim owner, a device on a claimed provider's household of nodes) is excluded from that provider's mass.

### 5.7 What this cannot yet distinguish

An honest statement: the design resists *volume* farming (damp, caps, k floor), *mirror* farming (origin rule), *self-dealing* (independence rules) and *attention* farming (server-observed playback). It does **not** defeat an adversary who produces a few genuinely original, well-corroborated, widely heard articles of poor accuracy; that is what `rep(p)` and K9's settled outcomes exist to demote, slowly. A provider's reputation moves only on settled forecasts, and the first epochs have none (neutral prior 1.0). That residual is named in section 9.

## 6. Contributor work: verifying strangers

### 6.1 The shape of a job

```
WorkOrder {
  order_id     ULID
  class        tts_pub | stt_pod | (later) embed_pub | fp_pod
  input_ref    sha256 of an object in the PUBLIC store     // never inline bytes, never a URL
  params       engine id + build hash, voice, language, window       // pinned
  deadline     lease expiry
  verify_plan  secret, server-side: {none | redundant | canary | recheck}   // not sent
}
```

The broker issues orders and renews leases; it generalises today's short-lease claim, which already lets several workers divide a queue without repeating work [V] `internal/podcastworker/serve.go` (`ClaimBackend`, `RenewBackend`) and `internal/platform/podcast.go:465-468` (`podcastEpisodeClaimTTL` 20 minutes). Two changes from the podcast worker as it stands: contributors hold **per-node, revocable keys** (the podcast worker uses one operator key; [V] `internal/podcastworker/client.go:21`), and they **never fetch a third-party URL themselves** (section 7.2).

### 6.2 What is verifiable and what is not

A class is offered to contributor nodes only if the platform can check a result **cheaper than it makes one** and **without trusting the node**:

| Class | Why it is checkable | Check |
| --- | --- | --- |
| `stt_pod` transcript | the audio is public and fixed; two honest engines agree to within a bounded word error | redundant run, or canary of known text; structural checks |
| `tts_pub` speech | the input text is public; the result can be transcribed back and compared with the text | round-trip transcription error; duration bound; feature-fingerprint distance to a reference |
| `embed_pub` (later) | the input is public; a result is a vector | cosine to a reference within a tolerance |
| LLM judgment, drafting, any model with unverifiable output | **not** checkable cheaply | **not offered**; stays on platform or the owner's own computer |

### 6.3 Four checks, in order of cost

1. **Structure (free, always).** `stt_pod`: word timestamps monotone, last word ends within the audio's length, speech rate inside a human range (words per second between bounds that slice 1 measures from the corpus, not invented), no text outside the audio's language. `tts_pub`: sample rate, duration within ±δ of the duration the platform's own reference predicts, no silence run longer than the text implies, clipping bounds. These cost nothing and catch lazy lies.
2. **Redundancy (one extra run).** The same order goes to a second, independent executor (another node, or a platform node) and the two results are compared. For `stt_pod`, **the audio bytes are identical for both**: the platform fetches an episode once and stores the exact bytes, because the host inserts different ads in each download [V] [PODCAST-CLIP-FINGERPRINT.md](../reference/PODCAST-CLIP-FINGERPRINT.md) ("all 27 differed in length"). Two nodes that each downloaded their own copy would disagree with no one cheating. Acceptance is word error rate (WER) between the two ≤ θ_stt.
3. **Canary (indistinguishable).** A fraction of orders are real, already-checked work reissued: `stt_pod` windows whose platform transcript is **stored but embargoed** (not served publicly until the canary is retired), so a node cannot look the answer up; `tts_pub` orders for a public story with a variant parameter (rate, seed) whose rendering exists only in the platform's holdout. A canary's envelope is byte-for-byte the shape of a real order; the node cannot tell.
4. **Recheck (the platform runs it).** A sampled result is recomputed on a platform host and compared to the node's. This is the root of trust: some check is always an engine the platform controls.

`θ` values (maximum word error between honest results, TTS round-trip error, feature distance) are **learned from slice 1**, from running one reference engine on several platform hosts (Node A, Node B, a second CPU family) to measure honest divergence. Whether tstt is bit-identical across hosts is **[N]**; this document assumes it is not and sets thresholds from the measured spread. A threshold with no observation behind it is the defect (CLAUDE.md, "a limit we learned").

### 6.4 Trust, audit rate, hold and slash

Autocapital applies the four-stroke engine to its own workers: **forecast** (an executor's result is correct with probability `q_n`), **outcome** (an independent check's verdict; the contributor is never the checker), **lesson** (the node-and-class estimate updates), **trust** (what the node is given next: audit rate and hold). Per [choir-vision.md](../choir-vision.md) (the four-stroke engine), "you do not mark your own work, and nothing is held about you that you cannot read": a node can read its own entries, verdicts and audit rate on its dashboard.

- **The audit probability `p_n`** starts high and falls with a node's settled record, **never below a floor `p_min`** (starting `0.02` **[B]**). A new node is checked on every order (`p = 1`, redundancy), then on a fraction.
- **Credits vest, they do not land.** Earned credits post as a `hold` entry and vest to the spendable balance after the window in which the result could still be audited (starting 72 hours **[B]**, set from observed audit latency in slice 2). Every audit of a vested-or-held result is allowed to land inside the window by construction: the broker selects what to audit *after* a result arrives, with a secret server-side salt.
- **Cheating must have negative expected value.** For an order worth `c`, audited with probability `p`, a fraudulent result gains `c` if unaudited and costs `m×c` (the `slash`) if audited. Cheating is unprofitable iff `p × m×c > (1−p) × c`, i.e. **`m > (1−p)/p`**. At `p = 0.1`, `m ≥ 9`; at `p_min = 0.02`, `m ≥ 49`. So the **hold** a node keeps must always be at least `m × (value of its unaudited exposure)`; the broker sizes holds to the audit rate, and a node whose hold is below that is issued fewer orders. This is the reason credits vest late.
- **Slash.** A failed audit or canary forfeits the failed order's earning **and** `m×c` from the node's hold into `sink:slashed`, drops the node's class estimate, and raises `p_n`. Repeated failure revokes the node key. A slash is a ledger entry with its receipt, never an edit (L-3).
- **Disputes.** A node can contest a slash with its evidence; the desk resolves by a *compensating* transaction. The independent verifier is never the contested node.

### 6.5 Anti-Sybil and anti-farming bounds on the earning side

**Physical bounds first.** The earning side is bounded by facts nobody can bribe:

- **Demand.** `Σ earned ≤ Σ verified platform-demanded work`. A node earns only against orders **the platform issued**, and the platform issues an order only for a cache miss that a listener or the newsroom asked for. A million Sybil nodes share the same fixed order flow; identities do not make work.
- **Throughput.** A node's claimed rate is checked against its enrollment benchmark (a reference job it ran at enrollment, timed by the broker's own clock and re-run later): a node whose verified audio-seconds per wall-second exceeds its benchmark by more than a slack factor is flagged for recheck.
- **Issuance ≤ avoided cost.** `earn(order) = α × reference_cost(order)` with `α ≤ 1` (starting `0.8` **[B]**), and the verification overhead is inside the other `1−α`. Credits are minted against a cost the platform would otherwise bear, so they are never worth more than the saving that paid for them.
- **Identity cost.** Enrolling a node needs a signed-in Choir account bound to a node key and, at first, a verified benchmark; vesting is per account, so splitting one machine across many identities splits the same hold and the same order flow.
- **No self-dealing.** A node's operator never earns on orders that serve its own listening, and never earns a *match* from a story whose source claim it owns.

## 7. Privacy, consent and the dollar boundary

### 7.1 Three domains and a wall

Three kinds of party, three kinds of data. The wall is structural: **a contributor-facing message has no field in which private data could be put.**

```
 DOMAIN P  paid computers and the platform's own hosts
   owner-private: mail, notes, unpublished takes, drafts, tapes, a user's voice audio,
   personalised DJ lines, anything under an owner's scope, capture-compression events,
   sealed events.   Runs only on the owner's computer and on platform-owned hosts.
                                   |   (no edge to C: nothing crosses)
 DOMAIN C  contributor-served public work
   inputs: objects in the PUBLIC store, by hash. outputs: results about public objects.
   The node sees: an order id, a class, a hash, params, bytes of a PUBLIC object.
                                   |
 DOMAIN F  free thin clients with no computer
   their voice audio goes to PLATFORM hosts only (P-class handling);
   they may OPT IN to k-anonymous aggregate listening telemetry for a larger allowance.
```

| Data | Domain P | Domain C (contributor node) | Domain F (free thin client) |
| --- | --- | --- | --- |
| Mail, notes, unpublished takes, the tape, owner scope, sealed events | yes, the owner's computer and platform hosts | **never** | n/a (they have none) |
| A person's **voice audio** (a voice turn) | transcribed on a platform host, kept no longer than the turn | **never**. Voice is a biometric; it cannot be anonymised, so no anonymity claim is made for it. | transcribed on a platform host only |
| A personalised DJ line (uses learned preferences) | generated and spoken on P | **never** | generated on P |
| Public Autopaper story or shared (non-personalised) programme segment | yes | **yes**: `tts_pub` | served from the cache |
| Public podcast audio window | yes | **yes**: `stt_pod`, a short window | n/a |
| Listening telemetry | the owner's own computer (K14) | **never** | opt-in k≥5 aggregate only (WM8-style) |
| Provider claims, public epoch statements | yes | no | no |

### 7.2 How the wall is enforced

1. **Typed input.** `WorkOrder.input_ref` is a hash into the **public store** (the public record: published edition objects and captures whose rights allow it), checked against the object's `scope = public` at issue time. There is no inline-text field and no URL field. A private object has no public hash; the issuer cannot produce an order for it.
2. **No identity in the envelope.** A contributor never sees a ComputerID, an owner, an account id of a listener, a gateway token, a route or a session. Orders carry an order id only; listener identity is never joined to an order on the contributor side.
3. **Network.** A node speaks only to the broker over TLS, with a per-node key scoped to its class set. It has no route to vmctl, the gateway or any computer, in the manner of a service VM's strict reach ([V] `nix/services/podcast-worker.nix`: `ownAddressTcpPorts = [ ]`, and the reach script) and the `guest_reach` pattern in the gateway.
4. **Nodes fetch nothing from third parties.** The platform fetches podcast audio (as the worker does today, through its SSRF guard [V] `internal/podcastworker/netguard.go`) and hands the node a **short window by hash**, so a contributor's own address is never the one that calls a publisher, no contributor's connection is attributed to a download, and the whole episode is never held by one stranger. Rights for redistributing podcast audio to third-party machines are **an open question** for counsel (section 11, D6), not settled here; the mitigations are windows of minutes, a per-job key, and deletion on result.
5. **A wall test, then a gate.** A test fuzzes the issuer with every kind of private reference (computer-scoped objects, sealed events, owner-private captures, voice audio) and asserts refusal; `UnderlyingOutlets` already has a test that owner-private sources and events never leak into outlet counts [V] `internal/worldmachine/prominence_test.go:504`. A repository check (`scripts/check-autocapital-wall`, written as a failing check first, per CLAUDE.md) refuses a code path where a contributor-facing type gains a field reachable from a private kind.
6. **Results are untrusted input.** A transcript or audio from a node is parsed with size and structure caps, quarantined until its verification verdict, and **never concatenated into a prompt before that**. A transcript that fails verification is never read by a desk. This closes injection through a contributor's output.

### 7.3 Consent

- **Contributing** is an opt-in act by the node's owner on the node: it names the class set it will run, shows the hash of the engine it will run, and states plainly that its machine will fetch public bytes and run a model on them.
- **Free thin clients.** The baseline allowance does not depend on telemetry. Opting in to the aggregate seam raises the allowance (a multiplier, starting `2×` **[B]**) because the direction for this design is that free non-VM users trade anonymised telemetry for thin-client voice and transcription (the 2026-12-20 brief; no owner quote of it is recorded in the repo yet). Declining telemetry never denies service: it lowers the allowance. A person can read exactly what the aggregate says about them, because it says nothing about them: it is `k ≥ 5` buckets with no identifiers. The consent record is a toggle on the device's own state, never read by a contributor.
- **Providers** consent by claiming (slice 3, section 10.3). A provider that never claims is still credited into escrow until the epoch's claim window closes (decision D4); nothing about an unclaimed provider is published beyond what Autopaper already publishes.

### 7.4 The dollar boundary

The aim is a beta that cannot be mistaken for a money business. These are rules, not a legal opinion; **none of the legal questions is settled here** (D6).

1. **No currency field.** No ledger entry, account, receipt or user surface carries a dollar amount. Dollars exist only in the rate card's off-ledger derivation and in `platform:cost`, the reference table.
2. **Non-transferable.** No account-to-account transfer, no gifting, no marketplace, no export. A credit leaves only by being spent on a Choir service or by expiry.
3. **No cash-out.** A contributor's credits buy Choir services (voice minutes, tokens, later VM hours). A provider's credits buy the same, plus, in slice 3, Choir's tools for publishers.
4. **A match is a share of a pool.** It has no face value (section 4.3).
5. **Payout, if ever, is one owner act per epoch.** `fund(E, F)` is a record the owner writes: a real-currency amount `F` for the epoch's pool, executed outside the platform by the owner; each provider's payout is `share × F`. The ledger records the act and the resulting provider payables; it does not move money. No rail is wired in slices 1 to 3. Building one needs counsel first: money-transmission and prepaid-access rules, tax reporting for earners and for payees, sanctions screening, provider-side contracts, and the platform's own terms. It also needs the app-store rules read where credits would be sold or spent inside an app (big-picture decision 12 says the app must stay approvable).
6. **Credits are not "bought".** Slices 1 to 3 do not sell credits. The paid plan includes a grant; a purchase path for credits is a separate decision with its own review.
7. **A grant that spends the owner's money is an owner act on the tape** (CLAUDE.md): the rate card, `ρ`, `α`, the allowance size and every `fund(E, F)` are signed by the owner, not by the desk.

## 8. The free thin client, concretely

The thin-client voice pipeline is an architectural invariant, not a feature: a weak Android, a 512 MB Kobo and the web cannot carry the on-device models that an iPhone carries (K17 [V] `docs/definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md`: TinyVoca measured 0.40× real time and about 143 MB resident on the Kobo and "must not return as the device TTS path"). Their speech is made somewhere else.

### 8.1 What "no cloud voice models" means here

Decision 3 of [big-picture.md](../big-picture.md) is "no cloud voice models". The pool honours it: every speech and transcription model in the pool is an open model **we run or a contributor runs** (tstt, Kokoro-class TTS), never a vendor's cloud voice API. The server-side speech of K17 S2 is the sanctioned exception for devices that cannot run a model, and it is consistent with the decision in letter.

### 8.2 The jobs

| Job | Input | Who may run it | Spends | Cached |
| --- | --- | --- | --- | --- |
| Speak a public story or shared segment | public text by hash | pool or platform | `tts_seconds` once, on a miss | yes, `tts/<voice>/<engine>/<sha256(text)>`, shared by everyone |
| Hear a podcast (transcribe a public window) | public audio window by hash | pool or platform | `podcast_transcript_seconds` once | yes, the transcript store |
| Understand the listener's voice turn | the person's voice audio | **platform host only** | `stt_seconds` against the allowance | never |
| Speak a personalised line | private preference + public text | **platform host only** | `tts_seconds` | no |

The caching is where the arbitrage lives: a public story spoken once serves every listener. A **cache hit costs no credit and earns no node anything**, which keeps the pool's earnings tied to real new work and means the cheapest listener is the second one.

### 8.3 The allowance

- Keyed to a **device key**, not an account (decision 10: a free listener has no account).
- Granted as `platform:allowance` → device account, per period, an owner-set amount.
- When it runs out, a **phone falls back to on-device voice**, as it does today; a Kobo falls back to a **text-only or plain-mode programme** and says so. It is a bound on what a stranger can cost, not a limit on our own calls.
- Telemetry opt-in (7.3) raises the amount. A device that earns contributor credit (a desktop node tied to the same person's account) adds to it.

## 9. Failure modes and what the design says about each

| Failure | What happens |
| --- | --- |
| A node returns a wrong transcript | fails a check or an audit; the order's earning is forfeited, `m×c` slashed, the result quarantined, the order reissued to a platform host. No listener hears it. |
| A node returns an injection payload in a transcript | parsed under caps, quarantined until verified; never reaches a prompt (7.2.6). |
| Two honest nodes disagree because ads differ | cannot occur: both are given the same bytes by hash (6.3.2). |
| A cheat is audited too rarely | `m > (1−p)/p` holds by construction, and the hold is sized to the audit rate; a node whose hold is smaller is issued fewer orders. |
| A Sybil swarm joins | the swarm shares a fixed order flow and a per-account hold; no extra work exists for it; throughput and benchmark checks flag it. |
| A publisher farms citations | citation count is not the weight; `g(r)`, `c(v)`, `damp`, `rep(p)` and the origin and ownership rules apply; unproven independence earns the corroboration discount. |
| A publisher farms attention | server-observed playback only counts at wall speed; per-principal caps; k floor; `damp`; linked-account exclusion. |
| A contributor is also a provider | excluded from matches on its own claimed sources; no earnings on its own listening. |
| The attribution digest differs between two computations | the epoch stays open; no shares are posted; the defect is recorded before the fix. |
| A computer is restored | the ledger is untouched (L-1); the projection is rebuilt. |
| The desk crashes | postings are idempotent on `txn_id`; the spool replays; per CLAUDE.md a crash restart never resumes work, but a **ledger post is not work in flight**: it either committed or it did not, and the spool re-presents the meter event. |
| The rate card is wrong | the next card corrects forward; the wrong period is repaired with `reversal` entries and a named record, never an edit (L-3, L-7). |
| A provider disputes a share | the epoch statement and its attribution digest are public; the dispute reruns `Attribute` on the same inputs. A defect in the function is a repair with a record. |

**Residual risks, named.** (1) An adversary producing genuinely original, widely heard, inaccurate content earns until K9's settled outcomes demote it (5.7). (2) Honest cross-host divergence of the engines is not measured, so `θ` has no value yet (6.3). (3) Redistributing podcast audio to strangers' machines has an unresolved rights question (7.2.4). (4) Aggregated telemetry with `k = 5` can still leak through side channels in a very small deployment; slice 1 measures how many stories clear `k = 5` before anything depends on it. (5) Everything here is a design of a system with no users on the earning side yet; the first honest question is whether anyone contributes at all.

## 10. Ordered vertical slices

Each slice is a vertical cut to a deployed proof on staging (`https://choir.news`), written failure-list first, then tests, then code. Every slice has a precommitted claim entered in `docs/calibration/claims/` before it lands, settled by something its author cannot write.

### 10.1 Slice 1: shadow metering and attribution (orange; no balances, no payouts)

**What exists after it.** A **shadow meter** and a **shadow attribution**, both read-only against real production-shaped data, and nothing a person can spend, see or be affected by.

- The gateway, `PutTranscript` and (as K17 S2 lands) the speech cache each emit meter events to a spool, posted to a **shadow table that no decision reads**. This is a stage of the design, not a switch: the code that would effect a balance does not exist in this slice. It ships on.
- `internal/worldmachine/attribution.go`: `Attribute`, pure, with golden-file tests over a fixed snapshot, run over a trailing epoch of the real citation graph on staging.
- A **reference measurement** script: one reference STT and one reference TTS engine run on Node A, Node B and one other CPU family; the output fixes the reference-core-second definition, the rate-card candidates, and honest divergence `θ`.
- A **reconciliation** of shadow totals against the gateway's inference log within tolerance.

**What it measures** (each is a number the later slices need):

1. Real cost per audio-second for STT and TTS, per host class (the unit of account).
2. Honest cross-host divergence of the engines (the `θ` thresholds), and whether tstt is bit-identical.
3. The share distribution of a real epoch: Gini of provider shares, the share of the top 1, 5 and 20 providers, and the sensitivity to `kappa`, `lambda`, `damp` and `rep`. Would a handful of wires take everything?
4. How many stories clear `k = 5`, and how many providers have only sub-floor attention.
5. How many citation sets contain near-duplicate or mirrored sources, and how the earliest-capture rule resolves them.
6. Attention capture: the fraction of listening the server can observe (thin client) against client-reported.
7. The pool size under candidate `ρ` and the resulting per-provider amounts, to inform decision D3.

**Forecast (to be entered as a claim before landing).** *Statement:* at least 80% of the epoch's attributed mass concentrates on providers the owner would recognise as original reporters, not on aggregators or wire mirrors, under the origin and independence rules. *Probability:* 0.45 **[B]**. *Settle by:* the owner's reading of the top-20 list and the Gini, a verdict nobody but the owner can write. If false, slice 1's `lambda`, `kappa` and independence rules are redesigned before slice 2 begins; that is the reason slice 1 exists.

**Class and ceremony.** Orange (a gateway hook; runtime behavior); one non-author seat from [AGENTS.md](../../AGENTS.md)'s seat table. Rollback: revert; the shadow table is unread. Protected surfaces: the gateway call path (the hook must not add latency or an error mode; asserted by a test that the hook failing returns no error to the caller). Change-log entry required at landing.

**Out of slice 1.** No account, no entry, no allowance, no contributor, no claim, no UI, nothing a person can see.

### 10.2 Slice 2: the contributor thin-client voice pool and the internal ledger (red; two seats)

**Depends on.** Slice 1's measured `θ`, rate-card candidates and share distribution, K17 S2 (the speech endpoint and cache), the service-VM kind for the platform's own pool hosts (the podcast worker VM is the pattern: `nix/services/podcast-worker.nix` [V]).

**What exists after it.**

- **The Autocapital desk** and its posting kernel, with the kinds of section 3, running on the platform, with L-1 to L-7 enforced and a nightly reconciler.
- **The work broker** with per-node keys, leases (the existing 20-minute short lease and renewal) and the four verification checks of 6.3, for `tts_pub` and `stt_pod` only.
- **A contributor node** (`choir-worker`, host-side Go derived from the podcast worker; **not** a phone app) that enrolls, runs a benchmark, runs pool jobs over public inputs and shows its entries and audit rate.
- **A free allowance** for thin clients, keyed to a device key, spent on the shared-speech cache.
- **Earn, hold, vest and slash** in the ledger.
- **Match accrual to provider accounts** posts in the ledger (`platform:match_pool(E)` → `provider:<claim>` in escrow of **unclaimed** providers), **visible only in the public epoch statement**; no portal yet.
- The **wall test and `scripts/check-autocapital-wall`**.
- A **balance view** in the paid person's computer and, as shared Exact code, in the thin clients' settings (Exact, with no new native code, per the phone-app rule); nothing in `mobile/AutoradioKit` or `mobile/exact-package/apple` gains logic.

**Proof (deployed, on `d@e`, adversarial drills on `d@e` only per CLAUDE.md).** A contributor node enrolled on a second machine completes real `tts_pub` orders; a deliberately corrupt node build is caught by a canary and slashed; a Sybil enrollment of N nodes earns no more than one node's order flow; a restore of a user's computer leaves the ledger unchanged; the wall test refuses every private reference; the reconciler's totals match the gateway log. A thin Kobo plays cached speech made by a pool node.

**Class and ceremony.** Red: canonical writes of a new kind, money-adjacent accounting, auth for node keys. Conjecture delta, protected surfaces, evidence class, rollback and heresy delta in the commit; two seats (seat 1, DeepSeek v4.1 Flash via OpenCode; seat 2, Claude Sonnet 5.5 via Claude), neither the author; guest-security trailers if a guest-reachable path is touched. Rollback: stop issuing orders; the ledger is append-only and **stays**; revert the broker and the desk, with every balance reconstructible from entries.

**Out of slice 2.** Provider claims and a portal; any redemption beyond spending credits on Choir's own voice and tokens; any real-money movement; `embed_pub`; mobile contributors.

### 10.3 Slice 3: source-provider claim and payout portal (red; two seats)

**Depends on.** Slice 2's ledger and at least one full epoch of public statements; counsel's reading for any payout; an owner decision on D3 to D5.

**What exists after it.**

- **Claim.** A provider proves control of an origin identity: a DNS TXT record, a `/.well-known/choir-source.txt` file, or a token inside a podcast feed's own channel text. A claim names the domains and feeds it covers; unclaimed escrow for those sources releases to the claimant. Claims are the `choir.capital_claim` kind and are public.
- **Dashboard.** For each provider: its shares by epoch, the stories and citations that earned them (the **attribution trace**), its reputation and why it moved, and the public attribution digest and Merkle root to check against.
- **Disputes.** A provider can contest an attribution (a mirror credited as origin, a missed citation); the desk reruns `Attribute` on the same inputs, and a defect in the function becomes a recorded repair.
- **Redemption in credits.** A provider's match credits spend on Choir services, including Choir's publisher-side tools (a beat of its own, hosted speech and transcription of its archive).
- **The payout seam, with no rail.** `fund(E, F)` and `PayoutInstruction` records exist; the portal shows what a share *would* be for a given `F`; **nothing moves money.** A real payout is slice 3b, and it begins only with counsel's written answer and an owner act (section 7.4).

**Proof.** A real provider claims a real domain, sees its trace, disputes and receives a correction; a provider with no claim sees nothing about itself that Autopaper does not already publish; the same epoch recomputed from scratch matches the digest; an attempted transfer or cash-out is refused at the kernel.

**Class and ceremony.** Red: identity, canonical writes, an outward-facing surface for strangers. Two seats; security pass before the portal faces strangers (big-picture: "security passes come before each new exposure"). Rollback: take the portal down; claims and entries are append-only and stay.

### 10.4 Later, not scheduled

`embed_pub` and `fp_pod` pool classes; `vm_hours` as a class; own-host credits; paid compute credits; a payout rail (3b); mobile contributors; an organisation's private pool with its own boundary (a different design, since its inputs are not public).

## 11. Decisions for the owner, with defaults

Per CLAUDE.md, no blocking asks: each has a conservative default the work proceeds under.

| # | Question | Default taken |
| --- | --- | --- |
| D1 | Is the unit "one reference-core-second", anchored to a measured reference job, rather than a fixed number of tokens or a dollar-pegged unit? | yes; the reference is fixed by slice 1's measurement and signed in the first rate card |
| D2 | Is the earning side limited to `tts_pub` and `stt_pod` until slice 3 is settled? | yes; no LLM jobs go to strangers |
| D3 | The match ratio `ρ` and the epoch length. | `ρ` stays a parameter; shadow values reported in slice 1; epoch seven UTC days with a provisional daily statement |
| D4 | How long does an unclaimed provider's match wait before it returns to the pool? | one year **[B]**, so a provider can find out and claim; decided when the first epoch statement is public |
| D5 | Does a free thin client's telemetry opt-in raise the allowance, and by how much? | yes, a `2×` multiplier; declining never denies baseline service |
| D6 | Counsel before any of: a payout rail, selling credits, transfers, redistributing podcast audio to contributor machines, and app-store treatment of credits in an app. | nothing in slices 1 to 3 needs any of them; the document is explicit that it is not a legal opinion |
| D7 | Where does the epoch statement's public root live, and who else holds a copy? | the public statement, the cold tier, and a third copy at the witness machine as a slice 2 station |
| D8 | Is a contributor required to hold a signed-in Choir account? | yes in slice 2 (identity cost for Sybil resistance); a device-key-only contributor identity is a later question and sits against big-picture decision 10 |

## 12. How this fits what exists and what it must not break

- **Doctrine I26.** One custodian per kind; desks talk by records. Autocapital does not read Texture and does not write any other desk's kind. Management reaches it through leases and precommitment records; the gateway and the voice VM emit **observations**, not writes.
- **No switches.** There is no off-by-default flag: slice 1 ships on because it cannot affect anyone; slices 2 and 3 are different code, landed when proven.
- **No limits on our own model calls.** Autocapital's meter observes; the allowance is a bound on strangers' use of shared voice; the pool's audit and hold are bounds on what strangers can claim. The one limit class in this document that touches calls (`p_min`, caps, the attention cap) is on what outsiders can cause or claim, and names its observation.
- **Exact and native.** The contributor node is host-side Go (not a phone); balance and enrollment screens are shared Exact; the only native code anywhere near this is voice itself, as the phone-app rule says.
- **Autopaper's rights.** A provider's reporting is already captured and cited; Autocapital does not change what Autopaper does with a source, only whether the source shares in what the network earns from it. The unresolved rights question on transcripts ([big-picture.md](../big-picture.md), "Not known") stays unresolved and stays internal: transcripts feed the matcher and are not shown in full.
- **Privacy.** The wall of section 7 adds no new data kind to a computer. K9's WM8 privacy seam is the precedent and the code the attention aggregate reuses.
- **Docs.** When slice 1 lands: `docs/current-architecture.md` gains a row; `docs/system-map.md` and the K9 stations learn the attribution view; `docs/reference/` gains an Autocapital page (the reference page rule); a `docs/changes/` entry. None of them is written by this document.

## 13. What to read

[big-picture.md](../big-picture.md) (the offers table; decisions 3, 9, 10, 12; the 2026-12-19 sequence) · [choir-vision.md](../choir-vision.md) · [choir-doctrine.md](../choir-doctrine.md) (I26) · [computer-ontology.md](../computer-ontology.md) · [learning-engine.md](../learning-engine.md) · [world-machine-spec-2026-12-10.md](world-machine-spec-2026-12-10.md) (L9, WM8, ruling 6) · [service-vm-kind-2026-11-28.md](service-vm-kind-2026-11-28.md) · [autopaper-data-architecture-2026-12-08.md](autopaper-data-architecture-2026-12-08.md) · [podcast-clips-2026-11-15.md](podcast-clips-2026-11-15.md) · [PODCAST-CLIP-FINGERPRINT.md](../reference/PODCAST-CLIP-FINGERPRINT.md) · [tstt.md](../reference/tstt.md) · [K17: Kobo thin client](../definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md) · the code at `internal/gateway/handlers.go`, `internal/gateway/call_tally.go`, `internal/platform/publication_citation_sources.go`, `internal/platform/types.go`, `internal/worldmachine/views.go`, `internal/worldmachine/privacy.go`, `internal/podcastworker/`, `nix/services/podcast-worker.nix`.
