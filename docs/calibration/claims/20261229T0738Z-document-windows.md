---
id: 20261229T0738Z-document-windows
recorded: 2026-12-29T07:38Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T07:38Z
evidence_source: First compiled Chromium workspace check reaching desktop document selection
status: settled
settled: 2026-12-29T07:39Z
outcome: true
evidence: Chromium workspaceCheck at a51057af80 passed the two-frame count, first draft text and focused frame assertions. The earlier build failed compilation before reaching Chromium.
brier: 0.1225
---

Opening a second document and returning through the list will preserve
the first draft without creating a duplicate frame.
