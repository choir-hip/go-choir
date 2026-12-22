# WM12: better capture extraction and story pictures from the object graph

Standing: built | kind: decided | scope: in part | settled-by: owner direction of 2026-12-22 (initial images set programmatically from the hybrid vector database and object graph, visible in Sources, fallback hero; images themselves left to the research and Texture desks); Slice A is in the change that adds this file, Slice B is not built

The benchmark and diagnosis below are from a read-only Claude Opus 5.6 (low)
run at `e5b97601c` on 2026-12-22. Its scratch directory was deleted, so the
numbers cannot be re-run without rebuilding the harness. They are recorded as
its report, not re-measured here.

## Why stories had no pictures

All 20 stories on the first live front page had no image field. The web and
Autoradio renderers drew `image_url` if sent, but nothing attached one:

| Link | State found |
| --- | --- |
| Feed poll | keeps only text; HTML, blocks, images and feed media tags are dropped |
| Source policy | 132 of 254 registry entries are `excerpt_only`, so those pages are never fetched |
| Capture record | `WebCaptureMetadata` has no media field |
| Entity pictures | `EntityVisual` stores them under the entity; the front reads only the publication version |
| Entity matching | without a Wikidata id it needs exactly one exact label match |
| Texture desk | stories are `texture_doc.v1` with no figures; `WriteV2` is for beat indexes only |
| Hero mark | both readers look for `hero: true`; the Go `Figure` struct has no such field |
| Publish | `queuePublicationImage` only copies the previous version's image, and there was never a first |
| Existing images | 95 AI rows are filtered out on purpose (`16266fe7d`); 0 real attachments |

## Extraction benchmark (56 pages cited by live front stories, median 196 KB)

| Extractor | Noise vs publisher text (n=10) | Noise vs trafilatura (n=53) | Recall vs trafilatura | Total characters | Median / p95 |
| --- | --- | --- | --- | --- | --- |
| Choir `html1` | 21.7% | 21.1% | 0.966 | 368,786 | 1.9 / 4.6 ms |
| `html1` + simple link rules | 19.7% | 16.8% | 0.960 | −5.5% | 1.9 / 4.6 ms |
| webxtract (Node) | 6.5% | 8.7% | 0.931 | −19.8% | 5.7 / 11.9 ms |
| go-trafilatura (Go) | 2.8% | 5.9% | 0.913 | −25.5% | 6.3 / 13.7 ms |

Noise is the share of 4-word sequences absent from the reference. Only 10
pages had usable publisher text (JSON-LD `articleBody`), and the trafilatura
reference favours go-trafilatura. The campaign's "48% boilerplate" figure was
not reproduced: about 20% less text and 59–70% less noise were measured.
Tables are at risk (one game page kept 8.7k of 38.7k characters under
webxtract). A prototype image walker (0.2 ms a page) cut 657 `<img>` tags to
184 candidates; 52 of 56 pages had an `og:image`, 45 of 132 in-article images
had a caption, and sponsor ads, default cards and related thumbnails got
through.

Recommendation: port only webxtract's body classifier and use it to filter
Choir's existing blocks, keeping tables, captions, links and block ids. That
filter approach is itself not yet measured.

## Two kinds of picture

- **Displayable media:** Commons/Wikidata images already in the corpus with a
  verified licence. Only these are thumbnails or the hero.
- **Source media:** a publisher's picture as metadata only (URL, alt, caption,
  credit, capture id), shown in Sources as a text link to the article. No bytes
  stored, nothing hotlinked. The rights research says to link to a source's
  `og:image`, not show it.

## Slice A: visible pictures (built)

`story_media_candidates` links a story version to corpus images, filled by one
background worker after publish and after the research desk records a story's
entities, with one pass over the current front stories at startup.
`internal/platform/story_media.go` is the code.

- **Sources of candidates:** the previous version's hero; pictures of central
  person, organization or place entities that carry a Wikidata id (Slice A2:
  then those without one that the headline or first paragraph names by a
  proper name, looked up on Wikidata and checked for kind); corpus images within the editorial reuse threshold (0.80)
  of the headline and first paragraph. No model generation.
- **Eligibility, checked again on every read:** not tombstoned, not AI, CC0 /
  CC BY / CC BY-SA, sourced from `commons.wikimedia.org`.
- **Hero order:** Texture's explicit "no image"; Texture's or a carried-over
  attachment; the top candidate, labelled "File photo" (or Logo, Map); nothing.
- **Served:** `image_url` and `image_provenance` on front rows and the story
  read; `media_candidates` on the story read, listed under Sources on web and
  Exact.
- A Wikidata item with "subclass of" (P279) is a kind of thing and now
  supplies no entity picture anywhere.

Not built in Slice A: a Texture caller for `RefusePublicationImage` (stories
cannot yet write figures or a hero); source-media rows in Sources; candidates
from cited captures.

Coverage is not measured. It depends on how many front stories have a central
entity with a Wikidata id and a licensed picture, and on corpus matches, which
the 0.80 threshold will make rare for story text.

## Slice B: `html2` and source media (not built)

Files: `internal/sourcefetch/` (`readability.go`, `blocks.go`, new
`bodymodel.go`, `media.go`, `tiny.bin`), `internal/sources/`
(`article_import.go`, `rss.go`, `types.go`), `internal/researchtools/`,
`internal/sourcegraph/captures.go`, `internal/objectgraph/web_capture.go`,
`docs/reference/WEBXTRACT.md` and the MIT notice.

Main risk: a flood of false "new" captures. Capture identity is URL plus
`DocHash` and the poll's memory of handled items is lost on restart, so on the
poll path an existing URL captured by a different extractor is a repeat (the
cost is a missed edit to those older items).

Failure tests to write first: an extractor change creates new captures for
unchanged feed items; table rows, captions or notes disappear; the classifier
empties a short page; Go and JavaScript scores differ; an old citation no
longer resolves; icons, ads or default cards become candidates; truncation cuts
a block.

Ship gate: on a similar page set, noise at or below 10%, recall at least 0.95,
no table loss, p95 under 15 ms.

A separate red change (two review seats) would let story Textures write figures
and `hero`: it touches canonical writes and the locked document format.

## Open for the owner

Is a text link to the source's photo enough in Sources? Assumed yes, following
the repo's rights research. Showing publisher photos would be richer and that
research rates it high risk (not legal advice).
