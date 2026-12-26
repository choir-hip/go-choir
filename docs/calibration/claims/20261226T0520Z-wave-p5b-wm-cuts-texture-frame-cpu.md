---
id: 20261226T0520Z-wave-p5b-wm-cuts-texture-frame-cpu
recorded: 2026-12-26T05:20Z
who: Gemini 4 Helium implementation sub-agent (Wave P5b-WM)
kind: performance
p: 0.72
settle_by: 2026-12-30T18:00Z
evidence_source: live Paper boot+40m CPU and heap pprof after deploying Wave P5b-WM, comparing buildTextureFrame, StoryRelatedAndPredictions, CaptureCompressionTrust and WorldModelLessons against boot46-78e4cb744-{cpu,heap}.pb.gz
status: open
---
After deploying Wave P5b-WM to the live Paper and capturing a `boot+40m` CPU
and heap profile comparable to `boot46-78e4cb744-{cpu,heap}.pb.gz`, the combined
CPU share of `StoryRelatedAndPredictions`, `CaptureCompressionTrust` (including
its `SourceTrust` calls), and `WorldModelLessons` drops from `34.44%` of live
Paper VM CPU to at most `10.0%`, and their combined `alloc_space` drops from
`7.47 GB` to at most `1.5 GB`.
