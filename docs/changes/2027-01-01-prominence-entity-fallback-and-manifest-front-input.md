---
date: 2027-01-01
title: Keep declared story prominence during cold capture lag and rank it on publication
class: orange
---
What: Texture uses the capture mention extractor on bounded revision text,
then source display titles, when explicit entities and cited capture mentions
give no topics. Front observations prefer verified version manifest prominence,
including zero, then a valid score for the same revision.

Why: A cold ingestion backlog left declared forecasts without topics, and
waiting for the periodic scorer delayed Front placement even for scored versions.

Proof: Live recovery is not proved. Claim 20270101T1050Z-prominence-front-recovery
tracks new manifests and Front health after deployment. Regression tests cover
warm and cold scoring, label retention, omitted declarations and score selection.

Replaced: Skipping forecasts when capture mentions were missing and relying
solely on scores.json for observations. Committed desk placements are unchanged.

Undo: Revert the change. Previously written forecasts and published manifests remain.
