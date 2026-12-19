# Autopaper stories accrete without bound (2026-12-19)

Status: open. Mutation class of the record: green (docs). The substrate fix
lands in the same commit (orange); this file is the problem it answers
([docs/memo-problem-documentation-first.md](../memo-problem-documentation-first.md)).

## Problem

A published Autopaper story that keeps receiving captures grows by one
sentence and one source per capture and almost never merges, condenses or
retires anything. Nothing in the frame, the commit or the publish gate pushes
back, so a story can reach thousands of words, repeat one event through many
outlets, and carry stale pre-event text under a post-event headline. A raw
`{{cite ...}}` token also leaked into published text.

## Evidence

Source: a forensic audit of `pub2d1fe1299` (v64 to v198) and of the newest
1,200 stories on `choir.news`, handed to this lane by the lead. The numbers
below are the audit's; this lane did not re-read the public pages. The one
thing it did reproduce is the cite leak's mechanism (below).

| | v64 | v198 |
| --- | --- | --- |
| words | 769 | 3,808 |
| sentences | 35 | 168 |
| sources | 46 | 188 |

About 57M attributed input tokens went into the 134 revisions between them.
Growth was +1 sentence and +1 source per capture. Pathologies in v198:

- Run-on paragraphs of 644 and 501 words in which eight outlets restate one
  event in sequence ("Le Monde reports ... Spiegel reports ... France24
  reports ... Reuters reports ..."); 48 of 167 sentences are coverage-style
  attribution.
- The headline changed three times in place (`clinches coalition agreements`,
  then `forms new Israeli government`, then `wins confidence vote`) without
  opening a successor (`succeeds`), leaving pre-vote sentences ("has until
  December 6") under a post-vote headline.
- From v192 a raw `{{cite obj:choir.web_capture:...}}` printed in the body,
  next to ``` `` ``` quote artifacts (`racist''`).

Across the newest 1,200 stories (median: 5 revisions, 339 words): 215 have 10
or more revisions, 25 have 50 or more, 11 have 100 or more (the top story is at
v224 with 6,753 words; the largest body is a 19,268-word arXiv roundup).

Code at `1eee9191d`:

- `FrameDocBudget` (`internal/texturewrite/frame.go`, `renderDoc`): above 12,000
  characters the frame shows headings and the blocks the last revision edited
  in full and every other block as an 80-character digest with no word count.
- `story_publish_quality.go` holds only floors (under 100 words, process text,
  not English). It has no ceiling, no redundancy check and no raw-cite check.
- `writeChangesNothing` (`internal/textureowner/texture_cell_author.go`) refuses
  only a Write that reads and cites exactly as its base; a +1-sentence append
  passes.
- `scanInline` (`internal/texturewrite/inline.go`) paired backticks one by one.

## Belief

1. **The digest closes a loop.** The block the writer just edited is the one it
   sees in full; the oversized block it did not touch is an 80-character stub.
   Each new sentence therefore lands in the paragraph the writer is already
   looking at, while the contradictions and restatements elsewhere stay hidden.
   Confidence in the mechanism: high (it is in the code). That it was the
   dominant cause in `pub2d1fe1299`: unread (see below).
2. **Every gate measures a floor or "did anything change"; none measures shape.**
   The commit path asks whether the text changed, the publish gate whether
   there is enough text. Nothing asks whether the story is getting longer than a
   story should be, whether a new sentence says anything the story did not,
   or whether one paragraph is a page.
3. **Feed has no exit but the beat judgment.** The task prompt says a story
   "stops growing only when its main beat changes", and the writer prompt said
   to report news, not coverage, only about the sentences it writes, never about
   the ones it keeps. When the beat moved (talks, then sworn in) the headline was
   edited in place and the old tense stayed.
4. **The raw-cite leak is a parser bug, not model noise (reproduced).** In
   `scanInline` a backtick opens a code span that runs to the next backtick, and
   a code span's contents are literal. A LaTeX-style ``` ``racist'' ``` is two
   backticks; the second pairs with the next backtick later in the line. Any
   `{{cite ...}}` between them becomes code-marked text: no parse error, no
   `source_ref`, and the token prints. Reproduced in a unit test with
   ``Critics called the plan ``racist'' {{cite ...}}, and later ``unfair'' too.``:
   the old parser yields one code run
   `racist'' {{cite ...}}, and later ` and zero citations. The frame renders a
   code mark back as backticks, so an `@all` rewrite copies the block unchanged
   and the leak persists from v192 on. That this is how v192 got its token is
   a match on the signature (`racist''`, quote-adjacent cite, `` ` `` artifacts),
   not a read of v192's Write script.

## Remaining error

The run ledger for `pub2d1fe1299` was not read: `choir paper status` was
degraded or unreachable at audit time, so no turn-commit reasons, controls, work
items or event order are in hand. Open questions the ledger would settle:

- Which captures were fed to this story and which management judged `next` or
  `new` (did management ever answer `succeeds`, and was it refused or skipped?).
- Whether the writer ever saw an oversized block in full, and what it gave as
  `why` for each +1-sentence revision.
- Whether the v192 Write script contained the backtick pairing, or the token
  arrived by another route.
- How the 57M attributed tokens were assigned (per revision or per turn).
- Whether other published stories carry a raw token (a body scan of the newest
  1,200 was not part of the audit).

What the fix does not do: it does not repair stories already bloated (it only
lets a condensing revision through); it does not catch a restatement that
shares no words with the sentence it restates (a synonym paraphrase); its
thresholds come from one audit and are not tuned; the frame flag cannot make a
writer condense.

## Clustering assessment

Rule 3 (three bugs in one subsystem in a week) is not met by the calendar: the
three records are 2026-11-09, 2026-11-10 and 2026-12-19. They share one subsystem
and one shape, and the shape is the reason to stop adding single-sided holds:

- [autopaper-article-quality-2026-11-09](autopaper-article-quality-2026-11-09.md):
  stories were too short (78% under 300 words) and some not English. The fix was
  a **floor** at the publish gate (`MinPublishWords`) and a prompt expectation.
- [unsupported-cites-duplicates-and-churn-2026-11-10](unsupported-cites-duplicates-and-churn-2026-11-10.md):
  stories were revised too often with nothing changed (8% of revision steps of the
  most revised stories republished identical text); the fix was
  `writeChangesNothing`, a check that the text differs.
- This record: stories grow without bound by changes that pass both checks.

All three live in the path that turns a feed into a published revision (frame,
Write commit, publish gate). Each fix measured the one thing its audit found and
stopped; the three together leave a revision loop that can be neither too short
nor identical, and is free to be too long, redundant and stale. The common
cause is that nothing in that path measures **shape per word**: how large the
story is for what it says, how much of a new sentence is new, how much a
paragraph carries. The assessment is that further holds added one audit at a
time will keep meeting the next unmeasured axis. The commit's response is one
place for the shape checks, `internal/texturewrite/accretion.go`, called from the
frame (to show the writer where mass sits) and from the commit (to refuse a
revision that only adds mass), with one standing escape: a revision that adds no
words is never refused, so a story can always be repaired. A shape contract the
next audit extends there is the alternative to a fourth separate hold. The
unread ledger is the honest limit of this assessment: it supports "the gates are
one-sided" from the code, not "the writer would have condensed if shown".

## What landed with this record (orange)

Thresholds, each read off the audit rather than invented: oversized paragraph 220
words (frame flag; about two-thirds of the median story in one block), large
paragraph 250 (may not grow while the story grows), run-on 350 (a new or growing
paragraph over it is refused; the runaways were 501 and 644), mature story 1,600
words (about 4.7 times the median 339; it may not net-add words). Change log:
[docs/changes/2026-12-19-autopaper-accretion-and-cite-leak-guards.md](../changes/2026-12-19-autopaper-accretion-and-cite-leak-guards.md).
Claim: `20261219T2340Z-autopaper-accretion-guard`.
