---
id: 20261227T1737Z-exact3-web-studio-fork
recorded: 2026-12-27T17:37Z
who: lead
kind: experiment
p: 0.5
settle_by: 2026-12-30T15:00Z
evidence_source: Studio carrier static Web build in headless Chromium and fixture server state
status: settled
settled: 2026-12-27T19:10Z
outcome: true
evidence: Static exact --static-web build served same-origin in headless Chromium 390x844: all 31 checks passed, 0 page errors. Save fork DOM title visible in 113.1 ms, web-a fork base v1, upstream v1 unchanged; web-b stayed on upstream v1; cross-owner 403; rejection kept fork; upstream v2 left fork base v1 and submit showed Stale base · upstream v2; merge base v2 kept fork title with v2 lede/caption; approval made upstream v3 visible to web-b; route-blocked offline edit saved locally, survived reload, and synced on reconnect keeping upstream v3.
brier: 0.25
---

Predict the same shared Studio app.contract and module.contract build as a
static Exact Web client that renders the editable article and bounded X3WD
plot in headless Chromium; Save fork measures a save-to-visible update in
the DOM without rebuild, creates a Web-owned fork while a separate client's
upstream stays unchanged, refuses a cross-owner write, shows rejection, stale
base after upstream v2, explicit merge then approval, and offline/local
recovery. Any missing shared UI control, failed plot, wrong owner or state
loss refutes this run. Real touch/mobile layout acceptance stays with the
phone runs.
