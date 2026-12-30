---
date: 2026-12-30
title: K27 subbeat claims and public speaker dependability
class: red
---
What: Matched final subbeat reports can propose up to 16 attributed claims and
16 settlements. The host checks public captures, including original sources
at settlement, and appends through the existing WorldMachine operations.
Permanent refusals leave story delivery intact. Transient failures retry
before the host cursor advances. Research and Texture story openings include
up to 2 KiB of public speaker counts only when the snapshot is already
available. Research reads the continuing 3-cast first. A cold scope scan
could otherwise consume the 8-second brief deadline or stall Texture for
up to 90 seconds. Explicit reads may still load the scope on demand.
The existing desk.cast.read grant serves
choir.SpeakerDependability with ten recent claims at most, under 32 KiB.
Contradicted maps to refuted and unresolved to ambiguous. The unresolved
count includes pending claims. Only decisive outcomes enter the smoothed score.

Why: Research could report a statement without preserving its speaker's
track record for the next desk. A guest capture ID alone cannot establish
public provenance.

Proof: Local TestSubbeatResearchLiveClaims exercises mixed public and refused
proposals, replay, story delivery, read authorization, scoring and cold and warm openings.
TestTryAcquireSharedSnapshot counts scope loads and checks release. Staging
and integrated CI remain unproved under claim
20261230T1750Z-k27-wave2c-live-claims-and-dependability.

Replaced: Recommendation-only subbeat delivery and cast-only reads on this
handle. No new SQL tables, switches or direct guest writes.

Undo: Revert the integration while retaining security epoch 133 or higher
and the append-only protocol lock history. Existing graph events remain.
