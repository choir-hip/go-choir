---
id: 20261225T0310Z-paper-story-open-and-frame-cpu-drop
recorded: 2026-12-25T03:10Z
who: deepseek
kind: runtime
p: 0.75
settle_by: 2026-12-26T12:00Z
evidence_source: a 30 s CPU profile and heap profile of the live Paper VM on Node B (go tool pprof, like the 2026-12-25 02:35Z baseline) from the first boot running this commit, plus scripts/check-live-paper-health
status: settled
settled: 2026-12-25T07:03Z
outcome: false
evidence: the same 2026-12-25T06:50Z profile on 066591769: agentcore.textureFrameInjector.func1 is 36.11% cumulative (22.87 s of 63.33 s) against under 4%, because new or changed story frames run StoryRelatedAndPredictions into ProminenceCheck (29.32%). The other parts held: reconcileStoryIndex and storyIndexRows are absent from the top 500, and searchTermCounts is 43.57 MB flat, 74.15 MB cumulative, against under 120 MB.
brier: 0.5625
---
Story opens no longer list every story row, unchanged Texture turns no longer rebuild the frame's world-model and capture-trust context, and search term counts no longer keep a map per head. Baseline: the 30 s CPU profile of the live Paper at 2026-12-25 02:35Z, 2.1 cores in use, had `store.reconcileStoryIndex` at 12.17% cumulative CPU, `agentcore.currentTextureFrame` at 19.97% (`textureCaptureTrustBudget` 10.21%, `worldMachineFrameContext` 9.75%), and `store.searchTermCounts` held 230 MB in the heap profile. Test: in a comparable 30 s CPU profile after the first boot running this commit, `store.reconcileStoryIndex` (or `storyIndexRows`) is under 2% and `agentcore.textureFrameInjector`/`currentTextureFrame` under 4% cumulative CPU, and `store.searchTermCounts` in-use heap is under 120 MB, while `scripts/check-live-paper-health` exits 0 and stories continue to open. A boot shorter than 10 minutes or a profile taken without story opens and writer turns lapses the claim.
