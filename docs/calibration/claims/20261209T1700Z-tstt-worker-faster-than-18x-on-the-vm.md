---
id: 20261209T1700Z-tstt-worker-faster-than-18x-on-the-vm
recorded: 2026-12-09T17:00Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-12-12T17:00Z
evidence_source: the service VM's feeds unit log (go-choir-podcast-worker.service) and the deployed staging clips route, read after the deploy of the commit that lands lane tstt-worker
status: open
---
After the deploy of the tstt worker, the podcast worker's service VM boots on the new image (4 vCPU, 3072 MiB, three jobs), transcribes new episodes with word timings, the matcher writes clips from them on staging (`GET /api/platform/podcast-clips` shows a clip whose episode was transcribed after the deploy), and the measured throughput over at least four episodes, audio seconds transcribed divided by wall seconds from the decode unit's log lines, exceeds today's 18x. Test: read the log of `go-choir-podcast-worker.service` ("episode ... %.0f s of audio in %.0f s") for the episodes after the deploy and the clips route; the claim is false if the unit does not boot, a transcript lacks words, no clip comes from a new episode, or the rate is 18x or less.
