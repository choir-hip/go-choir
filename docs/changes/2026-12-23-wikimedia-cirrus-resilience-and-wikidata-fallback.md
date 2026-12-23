---
date: 2026-12-23
title: Wikimedia CirrusSearch resilience and Wikidata P18 editorial image fallback
class: orange
---
What: Wikimedia Commons search (`internal/platform/image_source_wikimedia.go`)
now keeps the CirrusSearch query lean (top four distinct terms) and types the
MediaWiki busy codes `cirrussearch-too-busy-error`, `search-error` and
`maxlag` (`maxlag-error`) as `errWikimediaSearchBusy`. On a busy refusal, or
zero pages from a multi-term query, it retries once with the top two terms and
no `filetype:bitmap` filter; `acceptWikimediaCandidate` still enforces
JPEG/PNG, dimensions and every rights/license/AI gate. A single busy answer
never trips the provider-wide HTTP 429/503 pacer; only when both queries are
refused does a separate learned search backoff (15s doubling to 5m, reset by a
successful search) gate new searches while Commons `fileInfo` and Wikidata
remain usable. The automatic `find` image lookup shares the same retry.
`SearchEditorialImages` (`internal/platform/image_editorial.go`) now adds a
Wikidata P18 fallback (`internal/platform/image_source_wikidata.go`): when
Commons is busy or returns fewer than three vetted candidates, it queries
`wbsearchentities` for the query and up to two subject entities, reads their
`P18` statements in one `wbgetentities` call, validates every file through
`wikimedia.fileInfo` + `acceptWikimediaCandidateChecked` (same rights,
dimension, aspect and `wikimediaAIGenerated` filters), deduplicates by
normalized `File:` title against Commons hits, and returns normal
`commons:File:...` candidates that `SelectPublicationImage` revalidates. The
search result and structured `corpusd: image search` log line carry
`commons_hits`, `wikidata_hits`, `cirrus_busy`, `fallback_used` and adjusted
`rejected_rights`; no switch or new default-off setting was added.
Why: Live Paper on deployed commit `3301736e49d1` (2026-12-23, 4 hours after editorial
search deployed) had 44 of 57 `image_search` calls (77%) fail with
`wikimedia search refused: cirrussearch-too-busy-error` on long
`filetype:bitmap` queries while clean Commons selections worked, leaving front
image coverage at 18% (9/50). Wikidata P18 does not use CirrusSearch and
already had the same rights filter, so it keeps editorial search alive during
Commons load shedding.
Proof: Failure-list-first tests in
`internal/platform/image_editorial_wikimedia_resilience_test.go` plus the
existing image/editorial/entity tests; local commands run on the lane head:
`nix develop --command env GOFLAGS=-mod=readonly go test -race -count=1
./internal/platform -run 'Test.*Image|Test.*Wikimedia|Test.*Wikidata|Test.*Editorial|TestEntityVisual'`
and `go test -race -count=1 ./internal/researchtools`, both passing. Not yet
proved on staging or the live Paper VM: deployed `cirrus_busy`/`fallback_used`
logs and live front-image coverage recovery are owed after landing.
Replaced: the single long `filetype:bitmap` Commons query with no retry and the
Commons-only editorial search that returned only a note when CirrusSearch
refused; the existing strict `wikimediaClient`/`acceptWikimediaCandidate`
rights substrate, HTTP 429/503 pacer and entity P18 lookup are unchanged.
Undo: revert this commit (`orange; rollback: revert`); the response fields are
additive JSON and no schema or stored-data migration is involved.
