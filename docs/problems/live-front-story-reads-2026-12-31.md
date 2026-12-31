# Front links freeze stories and embed sections

Standing: built | kind: happened | settled-by: TestLiveFrontProjection in internal/platform/desk_texture_test.go

Problem and evidence. In desk_texture.go, readDeskPins replays each saved version and adds child desks to the same body. In service_publication_read.go even the bare desk route supplies a version cursor. A story correction therefore needs an unrelated Front publish.

Belief. The saved Front decides membership and order. The bare route and Front API can resolve those identities again, leaving explicit history pinned. Pagination should advance by editorial rank so revoking an earlier story cannot skip a later one.

Failure list. A stale title or versioned link survives, navigation becomes a story, a cursor changes edition or skips a survivor, a restricted or mismatched head falls back to stale text, or a live projection is passed off as the signed historical payload.

Remaining error. Local fixtures cannot establish staging v7 contents or latency.

Scope update. Categories and subbeats have the same stale-story failure. Their child navigation stays available. Live source targets carry the publication ID and bare URI, while the saved edition still records the revision it admitted. A cursor outside that edition must still fail.

## Cache failure list

The relay allowed a successful Front or section to be reused for 30 seconds
and served stale for another 120. A bare article or desk allowed 60 plus
300 seconds. A reload could therefore bypass current publication checks.
Reject cached success for the live list, a section and bare story or desk.
Preserve versioned link behavior, nav polling and refusal headers. Already
cached responses may outlast deployment until their old lifetime expires.

## Reader consistency failure list

The projected bundle cleared the old graph rows while replacing the body.
The web reader consumes the top-level sources and Exact consumes references.
Fail if either representation loses a surviving story, includes a restricted
one, or points to a different version than the live document. Do not pass
off stored manifest or projection hashes as attestations of regenerated text.

## Staging observation before the link change

On 2026-12-31 at 19:59 UTC, staging af0efed05465 served Front v7.
For Front and each of the nine sections, compare every story permalink
from publications/front?limit=100 with the permalink returned by
publications/resolve?view=nav using its URL-encoded bare route.
Ten of 41 placements differed. Front, Business, Culture, Health, Politics
and Technology each had one mismatch. US and World each had two. Climate
and Science had none. All 41 requests resolved. A story may occur in more
than one section. The reads were sequential across sections and do not
establish a transactionally consistent snapshot or explain editorial choices.

## Historical reader failure list

After withdrawal, the filtered historical desk still names the selected
revision in surviving targets. Web reference links and Exact inline
citations strip that revision. Fail if a card and its body link disagree,
if either drops a historical revision or adds one on a live read, or if
a missing manifest or absent anchor prevents reading the projected bundle.

The unfiltered historical response still passed through generic story
enrichment. That path canonicalizes the edition link to a bare URL.
Exercise the same real edition before and after archiving the first
selection. Both responses must agree on the surviving story version in
the artifact, top-level source and card, with the original manifest
available only for the unchanged edition.
