# Exact Textures have no live v2 writer, and Research scores its own work

Date: 2026-12-23. Missions: K19, K24, K9. Code read at `80a71f85e`.

## 1. Nothing in production writes `choir.texture_doc.v2`

**Problem.** K19 T5 is recorded as landed, but no beat runs, so K24 starts
with no live v2 output to build on.

**Evidence.** `ProduceBeatIndexAt` and `ProduceBeatIndex`
(`internal/agentcore/wm_beat_rlm.go`) have no caller outside tests. No
production code that starts a `front` or `beat` run was found, and the Paper
console shows no beat cells from 2026-12-23 22:45 to 2026-12-24 01:44.
`WriteV2` is held only by `front` and `beat`
(`internal/deskmanifest/manifest.go`), and its reducer refuses any document
that is not a beat index. `deskSurfacePrompt` gives those two desks no verb
list. Choir Desk is not a registered desk and has no write path.

**Belief.** A story cannot move to v2 by a prompt change. Ordinary revision
paths and publication decode v1 only.

**Remaining error.** How speech, mail, search and Kobo treat a v2 body was
not traced.

## 2. Research marks its own outcome

**Problem.** The Research-gap forecast learned only from an outcome that
Research itself decides. Rule 1 of the [learning engine](../learning-engine.md)
was amended on 2026-12-09, not a flat prohibition: self-scoring is encouraged
but is never sole authority, and the **difference** between the self-score
and external scores is the key signal. The defect here was that Research's
self-score stood alone as authority over the posterior that fed the next
forecast and the track record both desks read, not that Research scored
itself.

**Evidence.** `recordResearchOutcome`
(`internal/agentcore/research_gap_learning.go`) records `supported` and
success when Research's own packet holds at least one claim. The result fed
the next forecast and the track record shown to Texture and Research; no
other outcome entered the fold.

**Belief.** The posterior measured whether Research reported something, not
whether the story used it. A better witness is Texture's next committed
revision: does it cite a source this packet brought?

**Fixed by this change (2026-12-24).**
[the entry](../changes/2026-12-23-research-casts-scored-by-texture-citations.md)
keeps the self-score record for history and gives each Cast one terminal
external outcome derived from committed story data, off the Texture commit
path. The verdict is one pure function over the Cast, its Reports, the
revision parent chain and resolved capture keys: the revision walk starts at
the story head by point reads, stops at the first revision committed at or
before the Cast's first Report or at the root (at most 128; cap or read
failure leaves it open), and takes its baseline from that stop revision plus
the Cast's own captures (a source dropped before the stop revision and cited
again later counts as used). Each Report source is timed from the first Report
of the Cast that brought it; a Texture-authored revision uses it only when
committed after that time, introducing it relative to its own parent, and
outside the baseline; matching is by capture id and normalized URI/stored
capture URL. used lands at the first such revision. unused counts only from
the Cast's final Report: three eligible ordinary Texture-authored later
revisions without a use; host-written evidence embeds and owner edits/reverts
do not count, and because neither a revision nor its run durably records what
the frame had read, the first later ordinary Texture revision is skipped and
four after the final Report are needed. Evaluation is in chain order stopping
at the first terminal event, so a late or post-restart evaluation agrees with
a prompt one. A failed or timed-out capture URL lookup is unavailable
evidence: if an unresolved key could change the answer the Cast stays open,
and URLs are resolved lazily only for Report sources and sources newly
introduced after the Report where ids/URIs do not match. An explicit parent
link from a Report wins even if its Cast is outside the window (then the
Report belongs to no other Cast); the single-Cast-in-round fallback applies
only without a link. A full inbox window that may hide an earlier Report or
the Cast leaves it open. The self verdict comes from the Report packets (any
parsed Report with claims is supported), not the self-score record; an
unparseable packet stays open while other Reports do not decide it. A missing
forecast record invents no probability: the record marks ForecastMissing, has
no Forecast, is left out of Brier, and still counts used/unused. The one
terminal record carries its own forecast probability when present, so the
fold only adds records up and counts each record id once without eviction or
join. The posterior (Probability, ExpectedQualityGain, Brier) and the track
record use these external outcomes; the self-score stays visible beside them
and the summary carries used/unused and the two self-versus-external
difference counts. Casts without a final Report stay open and never settle
unused; the open count is not exposed because it is not cheaply derivable
from the learning ledger alone (it needs the story inboxes and revision
histories). Old self-score-only records are not counted as externally
settled. A source brought by two Casts may credit both; it is not claimed as
an independent origin.

**Remaining error.** The live share of terminally settled Casts marked used
is unmeasured; claim `20261224T0500Z-paper-external-research-use-share-terminal`
settles whether at least 30% of live Paper Casts are used by 2026-12-27.
Casts without a final Report stay open and are excluded from that share, so
the live rate may be biased toward casts that did finish. Citation by Texture
is independent of Research but is not a reader outcome. Settlement reads
bounded recent windows (256 inbox records per story inbox), walks at most 128
revisions by point read, and never durably records frame reads today; the live
use share and the window/four-revision limits are unmeasured on Paper.

## 3. The most common cell failure cannot be read

**Problem.** Prompts and verbs cannot be fixed from evidence, because the
reason for a compile failure is not in any reading the lead can reach.

**Evidence.** Paper console, the same three hours, `runtime: cell` lines:

| Desk | Cells | Compile failures | Reducer refusals |
| --- | --- | --- | --- |
| Texture | 821 | 106 (13%) | 15 |
| Management | 189 | 27 (14%) | 8 |
| Research | 65 | 11 (17%) | 0 |

The line carries the class only. The text is in the owner-scoped run ledger.

**Belief.** A small set of fixed reason codes on the line would separate a
wrong verb or argument from an ordinary Go mistake, with no cell source leaked.

**Remaining error.** The mix of reasons is unknown until such a line is live.

## Order of work

1. Reason codes on the cell line.
2. Remove prompt text that names retired intake labels, and repeated or
   conflicting Research rules.
3. Typed v2 builders and block edits.
4. A private v2 note through the Texture custodian.
5. Research outcomes scored by Texture's citations. (Fixed in the 2026-12-23 change; live use share open in claim `20261224T0500Z-paper-external-research-use-share-terminal`.)
6. v2 story readers and publication, after 4.

Starting beats is not needed for K24 S1 and waits.
