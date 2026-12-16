# Attribution as edges of the Autopaper object graph: the part the host can compute (G2a, design, 2026-12-09, revision 3)

Standing: undecided | kind: wanted | settled-by: the design review's verdict and the owner's answers in section 9, then the deployed proof of section 7 and the acceptance reading of section 9

**Status: commit 1 is on main (`062de8d33`; no writer), and its key function was fixed forward in lane `g2a-step2` before any row exists (section 5); commit 2, the writer, is built in lane `g2a-step2` (not landed, not proved on staging), with one rule added by the orchestrator: an attribution failure is counted and never returned to the capture path, so section 3's "retry completes" holds only for a crash before the capture write, and the stored body is not read back after a winning insert (see the change entry).** Station G2 of `the learning and trust mission` (`choir-learning-trust-2026-12-08.md`, in git history prior to 2026-12-16). Sections 3 to 5 and 7 are corrected where the build and its review (r1) differ; sections 8 and 9 are still the plan.
Revision 2 CUT revision 1 (`bf5edddd5`); revision 3 is the closing fix of round 3 and adds no mechanism: it adds fields to the one resolution
object, one rule, one order and one test list. Every file:line was read in lane `g2-design` at origin/main `f73c5ed0c` (2026-12-09; lane head
`7057cd6ff` before this commit). A guess is marked INFERENCE or UNVERIFIED. The sibling G1 design (another lane, not in this tree: cited
from a seat's quotation, UNVERIFIED here) uses section 5 as its seam. A builder is given only this document.

## 0. What this design covers, what it does not

1. **Covers:** on every NEW capture, the corpus service writes, from the capture's own item and the registry row alone, with no model and no
   reading of page text: a **resolution** object (the provenance record, section 2), the `relayed_by` edge (capture to source node) when the source
   is registered, and `published_by` (capture to publisher node) when the address resolves. Nothing else: no credit lines, forward headers, name
   candidates, model question, correction route or sequence numbers.
2. **Departure from the station text.** The station asks for extraction of the original publisher from an aggregator's or relay's item "inside the
   capture batch's existing call". This design delivers what host code computes from the address and records an explicit unknown for the rest.
   Extraction from text is **G2b**, deferred (section 10). The owner said extracting sources from sources is key: **G2a alone does not finish the
   station.** The claim that a link-forwarding aggregator's item address is the article is INFERENCE: no code was found that sets it (the item URL
   is the feed's item link); the acceptance reading (section 9) measures it. Redirects are not followed (G2b).
3. **Precondition: nothing written here counts toward any score until station G3's re-fetch audit exists.** The resolution's `basis` is
   `host_computed_from_guest_address`: the host computed the key from an address and a source id the guest supplied, and `valid_at` is the guest's own `fetched_at` (the row carries `valid_at_basis: guest_fetched_at`) (custody page
   `evidence-custody.md` is not in this tree: UNVERIFIED; the owner has been sent the options, Q0). G2a records structure, not truth.
4. **No correction.** The resolution records every input of the decision and the key function's version (section 2); a later change of the registry
   or the key function rewrites nothing. Supersession of permanent rows is a named residual for G3. Old captures are not backfilled: a capture with
   no resolution is **not attributed**, which every reader distinguishes from **unknown** (section 6).

## 1. What the code gives us (read at `f73c5ed0c`)

| Fact | Where |
|---|---|
| The corpus service's store is `platform.ObjectGraphStore`; the handler calls `WriteCaptures` with owner, computer and `Now` only (no paper key) | `cmd/corpusd/main.go:270-273`; `platform/captures.go:251`; `sourcegraph/captures.go:24-28` |
| New capture: lookup by id (a hit is `Repeated`), blobs, then `CreateWebCaptureIfAbsent` (a lost race is `Repeated`) | `sourcegraph/captures.go:182, 194-229` |
| `CreateWebCaptureIfAbsent` runs `BuildWebCaptureMetadata` (which validates) INSIDE it, so a refused capture fails after any earlier write | `objectgraph/web_capture.go:100-104, 116-135, 176-205`; `captures.go:229-232` |
| The capture id hashes `canonical URL#doc hash` only: no source id, no computer | `captures.go:171` |
| `ObjectGraphStore.PutEdge` is one upsert, `ON CONFLICT (edge_id) DO UPDATE` setting from, to, kind, metadata, tombstone (not `created_at`); it reads neither end; `og_edges` has only the PK and two indexes | `platform/objectgraph_store.go:396-418`; `corpus_schema.go:115-125` |
| **`objectgraph.Service.PutEdge` reads BOTH ends first and fails if either is absent, then picks its store by the from-object's kind** (seat 1 cited `platform/service.go:186-213`: the lines are `objectgraph/service.go:186-213`) | `objectgraph/service.go:182-213` |
| `InsertObjectIfAbsent` is `INSERT ... ON CONFLICT DO NOTHING`, true only if inserted; `CreateObjectIfAbsent` needs an `InsertOnlyStore` | `objectgraph_store.go:189-226`; `objectgraph/service.go:60-80` |
| Ids: `BuildCanonicalID`, `ParseCanonicalID` (kind, owner, suffix), `StableSuffixFromKey`, `BuildEdgeID` (hash of from, to, kind, metadata) | `objectgraph/object.go:124, 137, 214-218` |
| No edge-delete method exists; account purge lists and deletes `web_capture` objects only | `objectgraph_store.go:287-299`; `account_purge.go:290-306` |
| Generic object and edge writes are host-only (`requireHostGraphWrite`), so a guest cannot pre-write a resolution or a node | `platform/objectgraph_handlers.go:140-163, 166-176` |
| `TestEveryRegisteredKindHasAWriter` fails a registered object kind no production code names, and fails a `Reserved` kind that is named; the edge loop only logs | `objectgraph/registry_coverage_test.go:255-275`; `registry.go:33-43` |
| The registry has no `AppendOnly` flag at this commit (`Reserved` only), so there is nothing to test purge against | `grep AppendOnly internal/objectgraph`: none |
| `outlet.Of` is stricter in one way and looser in another than this design: `t.me/<channel>`, `x.com/<handle>` keys, 13 `notOutlets`, proxy unwrap (`r.jina.ai`, `web.archive.org`); agentcore keys on `Of` | `outlet/outlet.go:29-46, 71-77, 118-124`; `agentcore/event_layer.go:774`; `story_publish.go:319` |
| `registrableDomain` (public suffix list) feeds `ReadyCapture.Outlet` | `platform/capture_ready.go:289-300, 459, 466` |
| Registry: 253 rows, 134 hosts, 21 `Official`, 73 `t.me`, 20 `bsky.app`, 1 `lobste.rs`; CDN-hosted original feeds exist (`rss:marketwatch_top` on `feeds.content.dowjones.io`, `rss:zerohedge` on `feedburner.com`) | `sources/registry.json`, `sources/types.go:34-69` |
| Owner-added source ids start `custom:`; the prefix proves nothing about who minted the id | `agentcore/source_feed_add.go:36` |
| The paper's public base URL is held by `platform.Service` | `platform/service.go:127`; `publication_pieces.go:64` |

## 2. The rows: the resolution is the provenance record

All ids are a pure function of (owner, capture id, kind) or (owner, key): a repeat computes the same id and writes nothing new.

1. **Resolution** (`choir.attribution`, key `attribution:<capture_id>`, id `BuildCanonicalID(kind, owner, StableSuffixFromKey(key))`), with
   `computer_id` set to the writing computer. One id slot per capture. Source status and publisher status are **two separate facts** in it:
   - Source side: `source_id_claimed` (the guest's id, truncated to 128 bytes, of shape `[A-Za-z0-9:._-]`, else recorded as `malformed`),
     `source_status` (`registered | owner_claimed | read | unregistered | malformed`), `source_url` and `relay_kind` (from the registry row;
     empty unless registered), and `source_key` (`PublisherKey(source_url)`).
   - Publisher side: `address` (the capture's canonical URL), `resolution` (`resolved | unknown`), `publisher_key`, `key_kind`, `reason`, `own`.
   - Provenance: `registry_hash` (sha256 of the embedded `registry.json`), `key_func_version`, `paper_key` (the key `own` was judged against),
     `basis`, `recorded_at` (the poll's clock), `valid_at` (the capture's `fetched_at` string, exactly as `BuildWebCaptureMetadata` stores it).
   - **Validation, at write and at read:** `resolved` requires a non-empty `publisher_key` and `key_kind`; `unknown` requires a `reason`; the
     capture id, address, `key_func_version`, `registry_hash` and `valid_at` are required. A body that fails is not written (write) or is read as an
     error (read).
2. **Source node** (`choir.attribution_node`, key `source:<source_id>`, owner in the id). Only for `registered`. `custom:` ids, `read`, forged and
   malformed ids make no node (a guest could mint unlimited owner-scoped nodes otherwise; the claimed id stays in the body only).
3. **Publisher node** (same kind, key `publisher:<key>`, owner in the id). Only when resolved. No channel, hosted or person node exists.
4. **`relayed_by`** (capture to source node): only when the source is `registered`. 5. **`published_by`** (capture to publisher node): whenever
   the resolution is `resolved`, **whatever the source status**. The unknown has no edge: it is the resolution alone.
6. **Edges carry no basis of their own.** The resolution is the provenance record, and every reader of an edge joins the resolution of that
   capture (section 6). Edges are derived from the STORED body, never recomputed.

Registered in `objectgraph.DefaultRegistry` (owner corpusd; edges beside `cites`); custody comes from the kernel-service manifest
(`custody.go`; the load fails on a kind with none or two). The kinds are not append-only (no such flag exists; purge deletes them, section 6).

## 3. The write: validate, resolution first, read it back, rows, capture last

In `WriteCaptures`, for each item that passed the `Repeated` lookup at `:182`, after the blobs and with `req` built:

1. `BuildWebCaptureMetadata(req)`: if it refuses the capture, stop; **no graph row has been written** (blobs are stored earlier; seat 1 finding 1).
2. `InsertObjectIfAbsent` the resolution built from the pure resolver (section 4).
3. **Use the stored body**, whether or not step 2 inserted: `CreateObjectIfAbsent` returns the winner's stored object (the one just built when this call inserted it, the stored one when it lost), and the body is decoded and validated unconditionally; nodes and edges are built only from it (as built: no separate read statement after a winning insert). **The winner is the first writer to insert**; a later writer, from
   another source or after a key-function change, finds that body.
4. `InsertObjectIfAbsent` the nodes the stored body names, and `PutEdgeUnchecked` the edges the stored body names.
5. `CreateWebCaptureIfAbsent` the capture last.

No transaction spans them. A crash after any of steps 2 to 4 leaves rows for a capture that does not exist yet; the retry is still new, finds
the resolution, re-derives the same nodes and edges, writes the capture. A `Repeated` capture writes nothing. A failure of step 5 alone leaves
an orphan row set (resolution, nodes, edges), bounded by one per item, removed by purge, read by no one (readers start from a capture).
**An orphan from source A reused by a retry from source B** (the capture id ignores the source): the stored body names A; the reader compares
the body's `source_id_claimed` with the capture's own `source_id` and reports a **disagreement count**; `relayed_by` follows A.
A read error at step 3 aborts attribution for the item and never writes a different body. As built, after the first attribution failure of a `WriteCaptures` call (a deadline, a store error, a recovered panic) attribution is skipped for the rest of that call's captures; the batch-wide stop has two causes, a failure and the spent budget (one deadline of cumulative attribution time per call; each capture's deadline is the smaller of the deadline and the budget left): a deadline shortened by the remaining budget is counted as `deadline`, and the batch's single log line reads `budget` or `deadline` as the code decides; they have no resolution, are not picked up by a repeat (deduped before the writer) and read `not_attributed`; `sourcegraph.CountNotAttributedSQL` counts them.

**One method is missing.** The store takes an edge whose ends are absent, but `WriteCaptures` holds a `*objectgraph.Service`, whose `PutEdge`
refuses. Add `func (s *Service) PutEdgeUnchecked(ctx, fromID, toID string, kind EdgeKind, createdAt time.Time) error`. It **refuses**: an empty
or non-`ParseCanonicalID` from or to id, and an unregistered edge kind. It refuses a zero `createdAt`. It builds the id with `BuildEdgeID(from, to, kind, json.RawMessage(`{}`))` (a nil `RawMessage` fails the normaliser; `{}` is what `Service.PutEdge` stores for no metadata) and writes
through **`s.durable`** (the corpus store; it must not use the from-object's kind to pick a store, since that needs the object), as
`INSERT ... ON CONFLICT (edge_id) DO NOTHING` (the new `ObjectGraphStore.InsertEdgeIfAbsent`, reached through the optional interface `objectgraph.InsertOnlyEdgeStore`; a durable store without it is refused): a second call leaves one row and the first `created_at`. It reads neither end. Tests run on
the Postgres-backed `ObjectGraphStore`, never `SQLStore`. **A host-only write path** makes the rows safe from a guest (section 1).

## 4. The resolution rules (host code, no text)

One pure function `resolve(address, source_id, source row, paper_key, versions) -> body`. Source and publisher are decided separately.

| Source side: `source_id` is | `source_status`, node, `relayed_by` |
|---|---|
| in the registry | `registered`; node; `relayed_by`; `relay_kind`, `source_url` from the row |
| starts `custom:` and well-formed | `owner_claimed`; no node, no edge; no host check |
| `web:read` (`sourcegraph.ReadSourceID`) | `read`; none |
| any other id | `unregistered` or `malformed`; none; the claimed id is in the body only |

| Publisher side: first matching row | Result |
|---|---|
| address has no key (`resolvePublisher`) | **unknown**, its reason: `platform_host`, `shortener`, `aggregator_host`, `feed_proxy`, `proxy_unresolved`, `bad_address` |
| `registered`, `relay_kind` original, address key not equal to `source_key` | **unknown `host_mismatch`**; a row whose own URL has no key cannot be `original` (registry test) except the three named in `noKeyOriginals` (`official:uk_fcdo:news` and `official:uk_dsit:news` on `www.gov.uk`, a public suffix, and the test fixture on `raw.githubusercontent.com`): their `source_key` is empty, so an address with no key reads its own reason (`bad_address` for `www.gov.uk`, `platform_host` for `raw.githubusercontent.com`) and only a keyed foreign address reads `host_mismatch`: the two official UK government sources never resolve to a publisher under v1 (residual R9) |
| `registered`, `relay_kind` aggregator, relay **or mixed**, address key equal to `source_key` (the relay's own page) | **unknown `relay_own_host`** (`mixed` stays so until a per-item signal exists) |
| address key equals `paper_key` | **resolved, `own: true`**, excluded by the reader |
| otherwise | **resolved**, key and `key_kind` |

An unregistered or forged source still gets the address's `published_by` when the address resolves; there is no `unregistered_source`
reason. When both the address and the relay's host have no key (Telegram), **`platform_host` wins**: the address is judged first.
`relayed_by` rests on the guest's source id and the registry; `published_by` on the guest's address. A guest can pick the key by choosing the
address, also through a proxy or archive URL (`r.jina.ai/<url>` resolves to the inner host: disclosed, the same custody limit as Q0). The
**known limit**: the capture id ignores the source, so a second source carrying the same capture records no second `relayed_by`: G2a records
the first source (counted in section 9).
**`paper_key`** is `PublisherKey` of the public base URL, put in a new field `CaptureWriteConfig.PaperKey` set at `platform/captures.go:251`
from the Service's `publicBase()` (`publication_pieces.go:64`). `own` also excludes a sister publisher on the same registrable domain: stated.

## 5. The key function, the seam with G1

`outlet.PublisherKey(rawURL) (key, keyKind string)` in `internal/outlet`, pure, no I/O; `keyKind` is `"outlet"` or `""` (no key). It wraps
`resolvePublisher(rawURL) (key, keyKind, reason)`; `KeyFuncVersion` is a constant stored in each row. Rules: scheme http or https; lower-case
host, no trailing dot, no `www.`; proxy and archive unwrap in a loop of at most 4 layers (no recursion; proxy hosts matched on label boundaries, so `foo.r.jina.ai` is a proxy, never keyed `jina.ai`); the never-a-key table first, **matched on label boundaries** (the host
equals the entry or ends with `.` plus the entry: `box.com` is not `x.com`, `cvt.co` is not `t.co`); then the **public suffix list** (`golang.org/x/net/publicsuffix`, already imported by `internal/platform` and `internal/yaegikernel`, so no module changes): a host under a *private* suffix of the list (`netlify.app`, `vercel.app`, `pages.dev`, `amazonaws.com`, `githubusercontent.com`, `herokuapp.com` ...) is a hosting platform, `platform_host`; a host that is itself a public suffix (`www.co.uk`, `www.gov.uk`) names no publisher, `bad_address`; otherwise its registrable domain (an unknown top level gets the implicit one-label rule, so `foo.zzzz` keys `foo.zzzz`; `www.ck` reads `bad_address` because `www.` is stripped and one label is left, accepted); then
`sameOutlet`. Malformed hosts have no key, `bad_address`, checked after `www.` is stripped: an empty label (`a..com`, `example.com..`), an IP literal, a last label that is all digits or `0x` hex (`127.1`, `www.10.1.2.3`). A reader-proxy or archive URL (`r.jina.ai`, `web.archive.org`) whose inner address cannot be unwrapped has no key, reason `proxy_unresolved`: the proxy's own host is never the publisher. `outlet.Of` and `registrableDomain` are left as they are.
**`PublisherKey` is stricter than `Of`:** `Of` gives `t.me/<channel>` and `x.com/<handle>`; `PublisherKey` gives no key. If G1 switches from `Of`
to `PublisherKey`, channels and handles stop counting as outlets; until then agentcore (`event_layer.go:774`, `story_publish.go:319`) keeps `Of`.

**The never-a-key table: 92 hosts and 2 path patterns** (the 59 below, `tumblr.com`, the fix-forward's 11 and the closing review's 19 platforms (`beehiiv.com`, `ameblo.jp`, `note.com`, `hashnode.dev`, `ghost.io`, `livejournal.com`, `weebly.com`, `squarespace.com`, `fandom.com`, `mirror.xyz`, `buzzsprout.com`, `dev.to`, `soundcloud.com`, `linktr.ee`, `apple.news`, `twimg.com`, `nitter.net`, `mailchi.mp`, `telegra.ph`): `doi.org`, `dx.doi.org`, `archive.org` (feed_proxy), `nyti.ms`, `wapo.st`, `bbc.in`, `redd.it`, `g.co`, `forms.gle` (shortener), `pinterest.com`, `vimeo.com` (platform_host), a social platform the list does not hold as a hosting suffix; review r1). Hosting suffixes come from the public suffix list, not from this table. **Residual (R3):** the table is still a hand list for social, shortener and proxy hosts (`tumblr.com` is in it because the pinned public suffix list holds it only under the ICANN suffix `com`); a social platform that is neither in it nor a private suffix resolves to its registrable domain (pinned by a test).

| Reason | Hosts |
|---|---|
| `platform_host` (46) | t.me, telegram.me, x.com, twitter.com, mobile.twitter.com, bsky.app, facebook.com, instagram.com, threads.net, tiktok.com, youtube.com, youtu.be, linkedin.com, medium.com, substack.com, wordpress.com, blogspot.com, github.com, github.io, gitlab.io, vk.com, weibo.com, spotify.com, anchor.fm, tumblr.com, pinterest.com, vimeo.com, and the 19 platforms named above |
| `platform_host`, path (2) | Mastodon `/@user/<10+ digits>`, ActivityPub `/users/<u>/statuses/<id>` (`outlet.go:110-117`) |
| `shortener` (22) | bit.ly, t.co, tinyurl.com, ow.ly, buff.ly, goo.gl, is.gd, lnkd.in, fb.me, wp.me, dlvr.it, trib.al, ift.tt, cutt.ly, rebrand.ly, shorturl.at |
| `aggregator_host` (15) | the whole of `notOutlets` today (and `naver.com`, `baidu.com`, search portals whose subdomains are user content): ycombinator.com, google.com, reddit.com, lobste.rs, yahoo.com, aol.com, aol.co.uk, msn.com, bing.com, duckduckgo.com, flipboard.com, newsbreak.com, europesays.com |
| `feed_proxy` (9) | feedburner.com, rsshub.app, archive.ph, archive.today, archive.is, 12ft.io |

**Fixed forward before the first row (the key's version freezes when the writer first writes), after a tree-reading review of the landed commit 1:** (K1) a small hand table `multiPublisherDomains` (`go.com`, `uol.com.br`, `europa.eu`, `indiatimes.com`, `globo.com`, `sapo.pt`, `abril.com.br`); the country forms of `google`, `yahoo` and `blogspot` (an ICANN suffix after the brand label) follow the .com host: a host under one keys the registrable domain plus the label NEXT to it (`abcnews.go.com`; `www1.folha.uol.com.br` is `folha.uol.com.br`), and the portal's own host keys the portal; (K3) a host over 253 bytes or a label over 63 bytes is `bad_address`; (K4) the host is mapped to its ASCII form with `golang.org/x/net/idna` (no module change: already imported through the HTTP stack) before every rule, so `bücher.de` and `xn--bcher-kva.de` are one key and an invalid IDN is `bad_address`; (K5) proxy unwrapping reads the parsed URL, so host case, a port and a trailing dot do not matter (`outlet.Of` keeps its own raw-string unwrapping: unchanged). Residual (K6): the fediverse status path pattern (`/users/<u>/statuses/<id>`) applies on any host, inherited from `Of`: `https://www.example.com/users/alice/statuses/123` has no key (a miss, never a wrong key), pinned by a test. `DeleteEdgesFrom` is not atomic with the listing that feeds the purge: the purge is safe only while the owner's computers are stopped (the same residual as G1's purge).

**Wire names are not folded here.** The fold moves to G2b; **G1 must follow** (G1 says the wire fold is stated once there): until G2b, copies of one
wire story count as several outlets, and G1's guest wire tag stays a `claimed_origin` that counts for nothing.
**Gate before commit 1, the golden test** (in `internal/platform`, which can reach `registrableDomain`): `PublisherKey`, `registrableDomain`
**and `outlet.Of`** over the registry's 134 hosts and a fixture of redirectors and platforms; it **fails on any disagreement not listed in the golden
file**. Listed: every table host (against both), `t.me/<channel>` and `x.com/<handle>` (against `Of`), and `sameOutlet` (bbc).

## 6. The registry field, the reads, purge, retention

**`relay_kind`** on the 253 rows: `original`, `aggregator`, `relay`, `mixed`, set by a person in the file; owner-added feeds have none. The
registry test fails on a row without one, on a value outside the four, on a `social_lead` row set `original`, and on a `primary_government` row
not set `original`. It is independent of `Official`/`SourceStanding`. The 73 Telegram rows are `relay`. The values are reviewed like code by both
seats and listed for the owner (default: the proposed values stand; a later commit corrects one without rewriting old rows).
**Known false positives:** `host_mismatch` hits original feeds on CDN or feed hosts (`rss:marketwatch_top`, whose key is `dowjones.io`; bsky and t.me
rows; `rss:zerohedge` on feedburner is set `mixed`, and feedburner has no key, so its `source_key` is empty): safe (they read unknown) but they skew the acceptance reading; section 9 reports them apart. No per-row host list is added.

**Reads.** One reader, `ReadAttribution(ctx, captureID)`, returns `not_attributed` (no resolution object: absent, not an error), `unknown`
and its reason, or `resolved` and the key, with the body's provenance and the source disagreement flag. **A store or validation error is returned
as an error, never as `not_attributed`.** It excludes `own: true` and any key equal to today's `PublisherKey(public base URL)`. Every reader of
`relayed_by` or `published_by` goes through it (edges have no basis). Nothing here counts: G1 and G3 scoring read the stored address and the key
function; **G3's re-fetch audit reads these rows** as the claim it audits. The one existing `ListEdgesFrom` reader takes a publication version id
(`service_publication_read.go:412`), never a capture.

**Purge, owner-scoped** (commit 2). Node ids carry the owner, so purging one owner touches no other owner's rows. New `ObjectGraphStore`
method `DeleteEdgesFrom(ctx, ownerID string, fromIDs []string, kinds []EdgeKind) (int64, error)`: `DELETE FROM og_edges WHERE from_id IN (...) AND kind IN
(...)`, chunks of 500, each committing alone (a retry is safe). `og_edges` has no owner column, so every from id must carry `ownerID` in its canonical id; one that does not, or is malformed, refuses the whole call before any delete. Purge lists the owner's `choir.attribution` objects, reads each `capture_id`, deletes the two edge kinds from those ids
(which reaches orphan rows), then deletes the resolution and node objects; counts go in `AccountPurgeCounts`; `RemainingByKind` shows none.
**Retention:** what is true, as built, clause by clause against the tests. (1) `TestOnlyTheStoreAndTheRollbackFileHoldGraphDeleteText` is a static scan (no database, case and whitespace tolerant, with a positive control: the pattern must match at least twice in `objectgraph_store.go` and twice in `attribution_rollback.go`) of the non-test files of `internal/platform`; it fails when any other file holds delete text for `og_objects` or `og_edges`, and when the rollback file holds a delete that is not an element of `AttributionRollbackSQL` or declares anything but consts and vars. The files that do hold it: the store's own delete methods in `objectgraph_store.go` (`DeleteObject`, `DeleteEdgesFrom`), which the account purge (`account_purge.go`), the graph event purge (`graph_events.go`) and the takes code (`takes.go`) call, and the rollback statements in `attribution_rollback.go`, a file of consts and vars that no production code runs (one test runs them). That no code path calls the store's delete methods on a timer is NOT tested: it rests on reading those three callers. (2) `TestNoRetentionDeletesAttributionRows` writes the rows with a three-year-old `created_at`, makes the `search_leads` table ready, inserts one old lead, requires the `search_leads` prune to succeed and to remove exactly that lead, and expects every attribution row unchanged. It runs no other sweep: `artifact_gc` and `pruneSnapshotRoots` are not run (INFERENCE: they do not delete graph rows). The guest store's `store/object_retire.go:205` is another store (INFERENCE). Not exempt from purge.

## 7. Commit 1 (no writer), Commit 2 (the writer), landing

Red (persistent graph rows; protected surface: the capture write and the corpus store). Two commits.

**Commit 1 (no writer).** It adds, and **changes no runtime behaviour of the capture write** (`captures.go` and `web_capture.go` are untouched):
- `internal/sources`: field `RelayKind` (`types.go`), `relay_kind` on the 253 rows of `registry.json`, and the registry test (section 6).
- `internal/outlet/publisher_key.go`: `PublisherKey`, `resolvePublisher`, `KeyFuncVersion`, the never-a-key table, label-boundary matching;
  with `publisher_key_test.go` (table, boundary and reason tests).
- `internal/platform/publisher_key_golden_test.go` and its golden file: `PublisherKey` against **both** `registrableDomain` and `outlet.Of`
  over the registry's hosts, with the disagreements listed (section 5).
- `internal/objectgraph/registry.go`: the edge kinds `relayed_by` and `published_by` (owner corpusd; no gate test holds an edge kind to a
  writer: an edge registration names an owner only). **The two object kinds are NOT registered in commit 1** (ruling of the orchestrator,
  2026-12-09, reversing revisions 1 to 3). A `Reserved` corpusd kind cannot pass both gate tests: `writer_gate_test.go:27` requires a `Reserved`
  kind's writer to be `system:autoradio`, and `writer_gate_test.go:41` requires a corpusd-owned kind's writer to be corpusd. Holding them under
  autoradio's custody for a window would state a false custodian on main, and neither test is loosened. Commit 2 registers
  `choir.attribution` and `choir.attribution_node` in the same commit as their writer, owned by corpusd, not `Reserved`, with the corpusd
  kernel-service manifest claim.
- `internal/platform/objectgraph_store.go`: `DeleteEdgesFrom` (no kinds is refused) with its Postgres test, and `InsertEdgeIfAbsent`
  (`ON CONFLICT (edge_id) DO NOTHING`) with `objectgraph.InsertOnlyEdgeStore`, the insert-only primitive `PutEdgeUnchecked` needs.
- `internal/objectgraph/service.go`: `Service.PutEdgeUnchecked`, its refusals (empty or non-canonical ids, an unregistered edge kind, a zero
  `createdAt`, a durable store that cannot insert only), its `s.durable` routing, with its Postgres test.
- **Readers proven to tolerate rows of kinds the registry does not know by a runtime test** (the rolling-deploy case: an old binary reading
  what the writer's binary wrote): a Postgres test inserts the two object kinds by SQL and the two edge kinds beside captures and runs
  `ListObjects` over the owner, the front and related readers, the ready list, the account purge and `ListEdgesFrom`, and expects unchanged answers.
Tests carried: failure-list 11 to 15 (test 17 moves to commit 2: no `Reserved` mark exists in commit 1). Rollback: revert; nothing was written.

**Commit 2 (the writer).** Adds, in `internal/sourcegraph` a new `attribution.go` (the pure `resolve`, the body, its `Validate`,
`ReadAttribution`) and the new step in `WriteCaptures` (section 3) plus `CaptureWriteConfig.PaperKey` and its setting at `platform/captures.go:251`;
`sources.RegistryHash()`; the purge step in `account_purge.go` and its counts; and registers the two object kinds with the writer (corpusd,
not `Reserved`; `TestEveryRegisteredKindHasAWriter` then passes because production code names them). Tests carried:
failure-list 1 to 10, 16, 17 and 18 to 22. No capture-id input is touched. Rollback: revert; the rows written stay, are read by no reader, and
removable by a human-run statement set in the change entry: `DELETE FROM og_edges WHERE kind IN ('relayed_by','published_by')` then
`DELETE FROM og_objects WHERE object_kind IN ('choir.attribution','choir.attribution_node')`; a test runs both and shows only those rows vanish.
Or accept the residue (read by no reader).

**The host's rolling window.** On deploy corpusd is restarted (`.github/scripts/node-b-ci-deploy:551`, `systemctl restart go-choir-corpusd`):
one instance, stop then start, so old and new binaries do not write at once; the gap is seconds, **asserted, not measured**: UNVERIFIED.
Captures the old binary wrote have no resolution and read **not attributed**; they are not backfilled.
Proof: the deployed drill on staging: a poll writes new captures, each with a resolution; a repeat writes none; one read-only query counts
resolved and unknown by reason. Entries: a `docs/changes/` file, `current-architecture.md`, `system-map.md`.

## 8. Failure list (tests first; each names the mutation that turns it red)

Postgres-backed unless noted. Tests 11, 12 are guards (they pin existing behaviour), not discoveries.

| # | Test | Mutation |
|---|---|---|
| 1 | A repeat poll and a concurrent retry (two goroutines) leave one resolution, one `published_by`, one `relayed_by` | the id includes `time.Now()` or a counter |
| 2 | Pre-validation: an item `BuildWebCaptureMetadata` refuses (zero `FetchedAt`) writes no resolution, node or edge | move step 1 below step 2 |
| 3 | Crash after step 3, then after step 4: the retry completes, the rows equal a no-crash run; with an injectable `KeyFuncVersion`, a retry after a version change leaves node and edge counts unchanged and the stored body | write the capture first; recompute the body instead of reading it back |
| 4 | Concurrent writers with different source ids: one body, the first inserter's; the reader's disagreement count is 1 | the second writer overwrites; the reader drops the comparison |
| 5 | Forged `source_id` (and a `custom:` id, and a 300-byte id): no node, no `relayed_by`, `source_status` `unregistered`/`owner_claimed`/`malformed`; **the address still yields `published_by`** and no `unregistered_source` reason exists | skip the registry lookup; make source status gate the publisher |
| 6 | `original` row, address on another host: `host_mismatch`; `relay` row on its own host: `relay_own_host`; **`mixed` row with its own-host address: `relay_own_host`, no `published_by`**; Telegram row with a `t.me` address: `platform_host` | drop either rule; exempt `mixed` |
| 7 | Every table host (60) and both patterns: no key and the right reason, subdomains too; **boundary: `box.com` and `cvt.co` resolve**; ordinary outlets (`www.bbc.com`, `bbc.co.uk/news`) give one key, hosting-suffix hosts (`netlify.app`, `pages.dev`, `amazonaws.com`, `tumblr.com`, `githubusercontent.com`) and public-suffix hosts give no key, malformed and IP-like hosts (`a..com`, `127.1`, `www.10.1.2.3`) give no key, proxy unwrapping stops at 4 layers, and an unlisted social platform host gives its registrable domain (the pinned gap) | match by `HasSuffix` without the dot; drop a table host |
| 8 | The paper's address: resolved, `own: true`, excluded by the reader, also after the base URL changes | the reader trusts the stored flag only |
| 9 | Purge of owner A leaves owner B's rows for the same key and removes A's, with an orphan row; `RemainingByKind` has none of the new kinds | the node id loses the owner |
| 10 | Retention drill (section 6): old attribution rows survive the one sweep the test runs, the `search_leads` prune (which must demonstrably run), and a static scan finds graph delete text only in the store's methods and the rollback file | the prune deletes by kind; a retention path in another file; the prune silently not running |
| 11 | Old readers meeting the new kinds (commit 1) | a reader switches on edge kind with no default |
| 12 | Capture ids of existing and new captures equal a golden file made before; no hash input changed | add the source id to the identity key |
| 13 | Key golden against `registrableDomain` and `Of`; registry test | change suffix handling; a row without `relay_kind` |
| 14 | `PutEdgeUnchecked`: twice gives one row with the first `created_at`; refuses empty and non-canonical ids and an unregistered kind; with a from-object of a kind stored elsewhere, the row lands in `s.durable` | use `Service.PutEdge`; `DO UPDATE`; pick the store by from-kind |
| 15 | `DeleteEdgesFrom` removes only the named kinds from the named ids, across a chunk boundary (501 ids) | drop the kind filter; chunk off by one |
| 16 | A `Repeated` capture writes no row; no resolution reads `not_attributed`, not unknown | move step 2 above the lookup; absence maps to unknown |
| 17 | In commit 2 the two kinds are registered owned by corpusd, not `Reserved`, and the registry coverage, writer-gate and custody tests pass; in commit 1 they are not registered | register them `Reserved` or owned by autoradio |
| 18 | Body validation: `resolved` with an empty key, `unknown` without a reason, an empty `valid_at` are refused at write and error at read | drop a check |
| 19 | **Reproducible decision:** change the registry row (in a test registry) after a capture; the stored `source_url`, `relay_kind`, `registry_hash`, `key_func_version` and `paper_key` stay, and `resolve` fed those stored inputs returns the stored decision | record only the row id, not its fields |
| 20 | `valid_at` equals the capture's stored `fetched_at` string for the same item | `valid_at` taken from `cfg.Now` |
| 21 | A failing store makes `ReadAttribution` return an error, not `not_attributed` | map every error to absence |
| 22 | Rollback cleanup statements remove only the two edge kinds and two object kinds | widen the `WHERE` |

## 9. Acceptance, residuals, owner questions

**The acceptance reading decides G2b's shape.** After one full day of new captures on staging, a read-only count of the day's new captures by
`resolved`, `own`, and each unknown reason, split by `relay_kind`, with the **known false positives** (section 6) reported apart. `resolved`
is **not** read as correct: unlisted platforms and shorteners resolve to a registrable domain. The reading therefore lists the top 20 resolved
keys by count for review, and **a person hand-samples 30 resolved rows** against the live pages (the station's hand sample). Also: the share
unknown overall and for aggregator and relay captures (the station's case); the `platform_host` share; how many `relayed_by` the first-source
rule hides (`Repeats`); the source-disagreement count; how often a link-forwarding aggregator's address is the article (section 0.2). If most
unknowns are `platform_host`, G2b is forward headers and credit lines on those hosts; if `relay_own_host`, the aggregator extraction.

Residuals: (R1) address and source id are the guest's; nothing counts before G3's audit. (R2) no correction. (R3) the table is a list; an
unlisted platform reads as one publisher. (R4) the first-source rule. (R5) the deploy window is not measured. (R6) `own` marks only the paper's key
as set when written. (R7) the golden covers registry hosts, not research reads (65% of captures). (R9) the two official UK government sources (`www.gov.uk`, a public suffix) and the test fixture have no `source_key` and never resolve to a publisher under `publisher-key-v1`: a miss, never a wrong merge. (R8) `valid_at` is the guest-claimable
`fetched_at`'s equal, not an audited time.
**Owner questions, each with a default.** **Q0 custody:** who authors the address the trust is learned from. Default in force: `basis
host_computed_from_guest_address`, nothing counts until G3's audit. **Q1:** G2a alone does not finish the station; G2b waits for the first reading.
Default: yes. **Q2:** the 253 `relay_kind` values (a person sets them). Default: the proposed values stand.

## 10. G2b, deferred (its own design, after the acceptance reading)

1. Credit lines and forward headers. 2. Name and link candidates and the one model choice on the existing intake job. 3. The wire fold, AP and
Bloomberg. 4. Corrections, supersession, "highest row not superseded". 5. `attribution_head`, sequence numbers, conditional batches. 6. Capture-time
evidence fixes: feed anchors, Telegram forward header, redirects. 7. Channel and hosted keys, person channels. 8. G1's `origin` migration of
`wire:*`. 9. G3's re-fetch audit and supersession of permanent rows. 10. Registry-row corrections after a key-function change.

## 11. Findings, by round (answered here or deferred to G2b)

| Finding | Where |
|---|---|
| Rounds 1 and 2: A1 to A5, B1 to B7, C; `s1r2-1` to `-3`; `B-1` to `B-9` | the sections they named in revision 2: 0.3, 2 to 8; the rest deferred (10) |
| r3-B1 capture-time registry input | 2 (`source_url`, `registry_hash`, `key_func_version`, `paper_key`), test 19 |
| r3-B2 source and publisher separate; B3 `mixed` own-host | 2, 4, test 5; 4, test 6 |
| r3-B4 order; B5 `PutEdgeUnchecked` refusals, DO NOTHING, body validation; B6 provenance record, `valid_at` | 3, tests 2, 3; 3, 2, tests 14, 18; 2.6, 6, test 20 |
| r3-N1 trim; N2 proxy and archive; N3 acceptance and hand sample; N4 link-forwarding claim | this file (290 max); 4 (disclosed); 9; 0.2 (INFERENCE) |
| r3-N5 winner and concurrent writers; N6 read error | 3, test 4; 6, test 21 |
| r3-N7 restart quoted, one instance; N8 rollback cleanup | 7; 7, test 22 |
| r3-N9 consumer of the rows; N10 no `AppendOnly` flag exists; N11 `custom:` not proof | 6; 1, 2; 2.2, 4, test 5 |
| r3-N12 tests 11, 12 are guards, test 7 correctness; N13 `own` excludes sister publishers | 8; 4 |
| s1r3-1 validate before any write; 2 orphan from another source; 3 `Reserved` in commit 1 (reversed: not registered until commit 2) | 3, test 2; 3, test 4; 7, test 17 |
| s1r3-4 `s.durable` (the cited lines are `objectgraph/service.go`); 5 label boundaries; 6 strictness against `Of`, golden against `Of` | 3, test 14; 5, test 7; 5, test 13 |
| s1r3-7 CDN false positives; 8 `custom:` mints nodes; 9 Telegram precedence; 10 guest cannot pre-write | 6, 9; 2.2, test 5; 4, test 6; 1, 3 |
| s1r3-11 paper key and `computer_id`; 12 line limit, `evidence-custody.md` absent; 13 G1 fold seam | 4, 2.1; 0.3; 5 |
