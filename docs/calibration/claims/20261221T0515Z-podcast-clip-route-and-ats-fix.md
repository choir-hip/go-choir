---
id: 20261221T0515Z-podcast-clip-route-and-ats-fix
recorded: 2026-12-21T05:15Z
who: implementation sub-agent (Claude Sonnet 5.5)
kind: deployed-outcome
p: 0.70
settle_by: 2026-12-28T00:00Z
evidence_source: the owner's iPhone Build 24 diagnostic report (autoradio-diag-*.json), read for playback error events and clip starts, with live playback of a BBC podcast clip and a clip from a story that has left the front page
status: open
---
On a build that carries the route lookup and the ATS key, a podcast clip whose story has left the front page and a BBC podcast clip both start playing on the owner's iPhone, and the diagnostic report shows no `clip_record_missing` error for them and no `-1022` fetch failure for a BBC clip, over a session of at least five podcast clips including at least one from each group. A clip that fails for another reason does not count against the claim if its report names a different code (`clip_locate_failed`, `clip_disagree`, `clip_fingerprint_unusable`, `clip_fetch_failed`); a build not on the phone by the settle-by time lapses the claim.
