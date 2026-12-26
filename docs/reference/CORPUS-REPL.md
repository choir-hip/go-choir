# The corpus as values (research cell)

Owner, 2026-11-24: "we should definitely be able to have the whole corpus and new captures at a desks fingertips (repl)". Code: `internal/yaegikernel/corpus_repl.go` (verbs and types), `internal/researchtools/corpus_repl.go` (host tools), `internal/platform/corpus_repl.go` (corpusd routes `/internal/platform/captures/{page,near,edges,texts}`). Grant `corpus.read` in `internal/deskmanifest/grants.go`, held by the research desk only.

## Verbs and bounds

| Verb | Returns | Bound |
| --- | --- | --- |
| `CorpusCaptures(since, until, source, kind, cursor, limit)` | `CorpusPage{Captures []CorpusRow, Next}`; newest fetched first, then those with no fetch time; kind `source` (a poll) or `read` (a research Read) | 1,000 rows by default, 5,000 at most; cut at 2 MiB as written with `Next` set |
| `CorpusTexts(ids, maxChars)` | `CorpusTexts{Texts []CorpusText, Unreached}`; blocks with ids, in the order asked | 200 ids; 20,000 chars each by default, 200,000 at most; cut at 2 MiB as written, the rest in `Unreached` |
| `CorpusNear(of, k, since, until)` | `CorpusNear{Captures []NearCapture, Stories []NearStory, PodcastPassages []NearPodcastPassage, Cut}`, cosine `Score` | k 20 by default, 500 at most of each; `of` is a capture id, a `pub-` id or a text; cut at 2 MiB |
| `CorpusEdges(ref)` | `CorpusEdges`: see below; `Cut` names a shortened list | 500 per list; cut at 2 MiB |

A byte bound is on the answer as corpusd writes it (JSON escapes: `<`, `>` and `&` are six bytes), under the desk frame of 4 MiB. It is a bound on an answer, not on how many calls a desk makes. The host refuses an answer that still reaches its read bound; it never reads one short. A page is a walk of what existed when it started: a capture indexed late with an old fetch time lands behind the cursor and is missed.

No generative model is called. A text query (`CorpusNear` with a text) is one call to the host's embedder, bounded by the text's size (8,192 bytes from a cell) and not by a rate; with a story as `of` the first passage's vector is used, and stories are one row each (best passage), so fewer than k can come back.

## Podcast passages in CorpusNear

Desk protocol 28.1.0 adds `r.PodcastPassages`. Each row has `EpisodeID`, `Show`,
`EpisodeTitle`, `Published` (UTC RFC3339 when known), `StartSec`, `EndSec`,
`Quote`, `URL` and cosine `Score`. The lists share one query vector and the
same day window. The podcast list keeps the best matching passage per episode,
in score order. The host checks the current featured feeds and live episodes
and transcripts on every read. Unfeaturing a feed or tombstoning an episode or
transcript removes its passages before reindexing. A byte cut adds
`podcast_passages` to `r.Cut`.

The passage list fails alone. An absent table, a failed or partial search, an
unreadable featured-feed list, a failed episode or transcript read or a spent
deadline leaves captures and stories as they are, sets `r.State` to `partial`
and adds a `podcast_passages: ` reason to `r.Partial`. Passages listed beside a
reason passed every visibility check. An empty list with no reason means no
public passage matched.

The route also takes `podcast_only`, which skips the capture and story
searches. The digest uses it; no cell verb does.

Use the bounded `URL` as the source reference. Its range is in milliseconds
(`podcast:ep:<id>#t=<start_ms>-<end_ms>`). Read the passage before quoting it.

```go
near, err := choir.CorpusNear("harbor strike", 20, "", "")
if err != nil { panic(err) }
for _, p := range near.PodcastPassages {
    fmt.Println(p.Show, p.EpisodeTitle, p.Quote, p.URL)
    span, err := choir.ReadCapture(p.URL, 0, 0)
    fmt.Println(span, err)
    break
}
```

The Research digest uses the same route after nearby captures. It queries the
newest seed capture, or the Cast title when there is no seed or the seed has no
vector (at most one embedding). A partial list is logged in `digest_degraded`
as `podcasts_partial`. Up to six excerpts
fit the remaining budget, one per episode and named show. The entire section's
source data carries `world_untrusted`. The opening log counts excerpts in
`digest_podcasts`. A failed lookup leaves earlier sections intact.

## Edges that exist

`publication --has_version--> version --cites_capture--> capture`; `publication <--related_story--> publication` (symmetric, relation `same_incident`, `later_development` or `same_subject`; the edge has no direction, so a successor cannot be told from a predecessor; a relation outside these three is ignored); captures of the same canonical URL. The entity and event layers are retired and not exposed.

## Custody

Scope is the run's own owner and computer (from the run context). The routes are admitted as the neighbours route is: an internal caller, or the guest vmctl binds to the owner and computer the body names (the gate is tested on all four routes; store tests pin each scope predicate). Owner-private, tombstoned and superseded captures are never listed or served: every capture statement, text included, carries the one eligibility predicate of the vector search. A story, version or title appears only if the version is published and public itself; the title is the latest version's, shown only when that version is public. A ref that is absent, another computer's, private, withdrawn, unpublished or restricted gets one answer.

Not exposed: Texture documents and their `succeeds` refs (the Texture custodian's), the search-lead conversation links, the entity and event layers. The older `GET /internal/platform/captures/<id>` serves a world capture by id to any bound guest and reads an owner-private one as not found to every caller but the host and guests of its owner ([problem](../problems/capture-read-serves-any-capture-id-to-any-guest-2026-11-24.md), [scope record](../problems/guest-capture-read-scope-2026-12-09.md)); tombstoned and superseded captures are still served by id to a guest only when they are world captures or its own owner's (another owner's private capture gets 404; the host reads any); these verbs do not use it.

**The web child does not hold these verbs.** A page it reads can steer it, `Read` reaches any host with a URL of 8 KB, and with the corpus enumerable (5,000 rows a page, 200 texts a call) that is a way to carry it out. The parent holds the verbs and passes the child the ids or texts it chooses (owner, 2026-11-24, on the review's finding).

## A capture desk

Add `G("corpus.read")` to its manifest row. Nothing else changes. The grant is privileged (first-party desks only); decide there whether that desk may reach the open web: if it can, the same exfiltration argument applies to it.

## Real pictures and Wikipedia (`wiki.read`, owner, 2026-12-21)

Owner, 2026-12-21: "Yes we should do programmatic lookups before research desk. Those all should be available in research desk repl in addition to full arbitrary Wikipedia queries." Design: [capture-desk-entity-visuals-and-exact-textures-2026-12-21](../design/capture-desk-entity-visuals-and-exact-textures-2026-12-21.md) section 5. Code: `internal/yaegikernel/wiki_repl.go` (verbs), `internal/researchtools/wiki_repl.go` (host tools), `internal/platform/image_source_entity.go` and `objectgraph_entity_visual.go` (the lookup and its corpusd route `POST /internal/platform/entities/visual`). Grant `wiki.read`, held by the research desk only (its web child does not hold it, for the reason above).

| Verb | Returns | Bound |
| --- | --- | --- |
| `EntityVisual(entity)` | `EntityVisual{Status, Property, ImageID, ImageURL, ImageAlt, Provenance}`; `entity` is a canonical id, `wd:Q42`, `ent:<hex>` or a name | one entity per call; answer under 64 KiB |
| `WikiQuery(site, params)` | the MediaWiki or Wikibase Action API's JSON; `site` is `wikipedia`, `commons`, `wikidata` or `<language>.wikipedia.org` | read-only actions only (`query`, `parse`, `opensearch`, `wbsearchentities`, `wbgetentities`, `wbgetclaims`); 40 params, 4 KiB each; answer 2 MiB at most, refused (never read short) above it |

`EntityVisual` reads the entity's Wikidata item (P18 image, then P154 logo, then P242 map), takes the first Commons file that passes the one license filter `image_source_wikimedia.go` applies to its keyword search (CC0 / public domain, CC BY, CC BY-SA 2.0 to 4.0; NonFree, Restrictions, NC, ND, GFDL, fair use, an unknown license, no creator or a license URL off creativecommons.org refuse), registers it in `image_corpus_items` with creator, license name and URL, source URL and attribution, `ai_generated=false`, and attaches it with `image_attachments(subject_kind='entity', subject_id=<canonical id>)`. One attachment per entity, idempotent; a "none" answer is remembered for a day. A name with no Wikidata id matches a Wikidata item only on one exact label, else the entity gets nothing. Nothing is generated, and nothing runs on a story's publication. A story Texture places the returned `ImageID` in a `figure` block's `image` field (an `img-<64 hex>` id passes the lock's Files-path check) with the credit in its caption; both readers draw `/api/platform/images/<id>/web` over the flat plate and only when the caption is present.

Pace: Wikimedia's own refusals (HTTP 429, 503) set a wait from `Retry-After` (else 30 s doubling to 15 min); until it passes, no request is made and the verb says so. There is no call quota. Both verbs are disclosure sinks (the entity name and the query leave the computer) and their answers are the world's, untrusted text.
