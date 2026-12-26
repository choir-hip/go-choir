---
id: 20261226T0510Z-wave-p5b-store-cuts-inbox-and-run-cpu
recorded: 2026-12-26T05:10Z
who: implementation sub-agent (Claude Sonnet 5.6), wave P5b-Store
kind: deployed-proof
p: 0.6
settle_by: 2026-12-29T00:00Z
evidence_source: a live Paper VM CPU pprof taken at boot+40m on a deployed commit that contains this change, read with go tool pprof -top -cum and compared with boot46-78e4cb744-cpu.pb.gz (openConversationHeads 21.78%, latestLifecycleRunByAgent 6.22%)
status: open
---
In that profile, `openConversationHeads` (cumulative) is under 2.2% of samples
and `latestLifecycleRunByAgent` (cumulative) is under 3.1%. Both must hold.
The doubt is the second: a lookup that finds no run of the agent still walks
every header, and the profile does not say how many lookups are of that kind.
