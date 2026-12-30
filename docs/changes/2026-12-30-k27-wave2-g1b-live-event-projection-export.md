---
date: 2026-12-30
title: Export corroborated Paper events from the Capture Router
class: red
---
What: A bounded guest worker posts verified public event snapshots to Store B.
A routed story contributes its publication version and beat only after the
newsroom verifies the publication assignment.

Why: The platform has an event reader and writer but the router sent no events.
Store B requires a has_policy edge on each capture. The only production writer
of that edge found in this tree attaches it to publication versions. Ordinary
captures may therefore receive HTTP 400 even when public.

Proof: Not proved on staging. Compare a new routed event with the public events
feed and check for evidence refusals. Queue overflow drops work. A stale
in-memory predecessor stops at conflict and cannot recover a head after restart.

Replaced: Routing without a guest event export.

Undo: Revert this change to stop future posts. Existing Store B revisions remain.
