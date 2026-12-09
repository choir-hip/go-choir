---
date: 2026-12-09
title: typed forecast fields on precommit and resolve (paper redesign ST2)
class: orange
---
What: `CommitmentPrecommit` gains the optional fields `nodes` (`[]NodeRef{kind,id}`), `horizon`, `basis` (the commitment tense: history, nowcast or forecast), `measure_kind`, `source_id`, `capture_id` and `binds` (`[]CollisionBinding{forecast_id, conflict}`); `CommitmentResolve` gains `outcome` and `target_forecast_kind`. All are omitted when empty, so every record written today encodes byte-identically (a digest test on today's shapes holds this). There is no Surprise field: Surprise stays computed from p(outcome) in `Scores[i].Probabilities` and the verdict, and a resolve's basis rides `evidence_refs`. Nothing writes the new fields yet, and nothing reads them yet (the node index and the wake rules are later stations). The desk protocol moves by a minor step: 20.2.0, with a new tool-written lock. The paper-contract tests that asserted the store could not carry these fields are flipped (behind the `papercontract` tag). Build-time choice S14 (who fills p(outcome) and `Self`): not decided here; the types add no filler, and the reducer's fill belongs to the station that makes the first writer (ST7/ST8 with ST23), where the cell's distribution and scorer are in hand.
Why: dormant substrate for the paper redesign (SPINE.v3 13.1 ST2, V3, W1, D2), so a later station can write and index forecasts and a revert stays clean.
Proof: not proved. Local: the round-trip and digest tests failed to build before the fields and pass after; the flipped C2 and C6 contract tests failed before and pass after. Deployed proof not run.
Replaced: nothing.
Undo: revert the commit (the 20.2.0 lock goes with it). Old binaries drop the fields on decode; no data is written today, so nothing needs repair.
