---
date: 2026-12-24
title: a Research forecast is settled by what Texture's Write cites, not by Research's packet
class: red
---
What: A Write now reports which frame records its newly cited sources came from
(a handle, or the exact capture id or web URL, matched against the sources each
record lists; a source the document already cited counts for nothing; records
that brought the same source are all credited). A Texture turn names the
Research Reports it consumes, the ones its read cursor passes, and whether it
used each: in the revision's `texture_research_reports` metadata, in the turn's
receipt, and as one `research_use` learning record per Report, joined to the
Cast's gap forecast by the link Research's self-score already carries. A Cast is
used once any consumed Report is used, unused once its final Report is consumed
with none used, and otherwise open and in no rate. The posterior, the Brier
score, the quality gain and the track record Texture and Research read now use
these; `GET /api/calibration` `research_gap` adds `used`, `unused`,
`self_supported_but_unused` and `self_unsupported_but_used`, and keeps
Research's own counts beside them. The Research fold no longer forgets casts
past 256, which counted a late record twice.

Why: the forecast learned from an outcome Research itself decided.

Limits: a source first cited in a later turn than the one that consumed its
Report is not credited, which understates use. A turn that ends without a turn
verb consumes nothing. A Report whose self-score record failed to append is
never counted. A use record whose append fails is lost unless the same commit
is retried; so is one when the process stops between the commit and the append.
A turn without a revision (wait, reject, done) leaves the fact only in its
learning record. Casts settled before this change count only in Research's own
figures, so the posterior restarts at 0.5. A citation by Texture is independent
of Research but is not a reader outcome.

Proof: not proved on staging. Local tests only, including one with a real Cast
and Report through the reducer and a real Texture commit. The live measure is
claim `20261224T0549Z-research-use-disagrees-with-research-self-score`.

Replaced: Research's packet (`supported` when it held a claim) as the outcome of
the gap forecast.

Undo: `git revert`. The `research_use` records stay on the tape; the reverted
code ignores their action.
