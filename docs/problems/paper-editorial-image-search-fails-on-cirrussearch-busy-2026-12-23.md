# Paper editorial image search fails on Wikimedia CirrusSearch busy answers (2026-12-23)

Status: fixed in lane pending review/landing. Mutation class: orange
(editorial image search/search routing). Found from the live Paper trace
(deployed commit `3301736e49d1`, 2026-12-23, first 4 hours after editorial image
search `3301736e4` deployed).

## Problem

Research and Texture could not find Wikimedia Commons photographs for the
front page: 44 of 57 live `image_search` calls (77%) failed with
`wikimedia search refused: cirrussearch-too-busy-error`, leaving front-page
image coverage at 18% (9/50). The calls that Commons answered produced clean
selections (`File:La Moneda...`, `File:Sansad Bhavan-1.jpg`).

## Evidence

- Live corpusd logs on commit `3301736e49d1`: 57 `image_search` calls and 14
  `SelectStoryImage`/`RefuseStoryImage` calls; 44 `image_search` answers
  returned the `cirrussearch-too-busy-error` note. Front image coverage 9/50.
- `internal/platform/image_source_wikimedia.go:search` sent
  `gsrsearch = "filetype:bitmap " + strings.Join(terms, " ")` with up to eight
  terms, and treated any MediaWiki API error as a plain error with no retry.
- `internal/platform/image_editorial.go:SearchEditorialImages` had no second
  source when Commons refused, although Wikidata P18 lookup
  (`image_source_entity.go`) already did not use CirrusSearch.

## Belief

Wikimedia Commons CirrusSearch sheds load on long `filetype:bitmap` multi-term
queries. A lean four-term query, one short two-term retry without
`filetype:bitmap` (MIME is still enforced by `acceptWikimediaCandidate`), and a
Wikidata `wbsearchentities` -> `P18` -> Commons `fileInfo` fallback through the
same strict rights/license/dimension/AI gates should keep editorial image
search answering during CirrusSearch load shedding.

## Remaining error

The fix is locally tested (`-race` unit tests with mock Wikidata/Commons
servers); live proof on deployed corpusd (log `cirrus_busy`/`fallback_used`,
`commons_hits`/`wikidata_hits`, and first-day coverage recovery) and a
calibration claim score remain to be recorded after landing.
