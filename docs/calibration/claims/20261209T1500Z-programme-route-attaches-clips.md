---
id: 20261209T1500Z-programme-route-attaches-clips
recorded: 2026-12-09T15:00Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-12-11T15:00Z
evidence_source: the deployed programme route called as the drill account, and the computer's log line
status: settled
settled: 2026-12-09T21:00Z
outcome: false
evidence: on staging, drill computer on 081f8fadc, request m32-clips-8f594dfa at 2026-12-09T20:34:12Z logged "podcast clips skipped after 3 ms: the paper answered 403"; the site relay at the guest port refused the lookup (service_restricted). The named main risk came true. Record docs/problems/programme-podcast-clips-lookup-refused-on-second-site-2026-12-09.md
brier: 0.49
---
After the deploy of the commit that adds the computer's own clip lookup to the programme route, a POST to the programme route as the drill account, with candidate stories whose routes have clips on the public clips route and no clips in the request, returns a stream carrying at least one `podcast_clip` segment whose clip id is one the public route lists for that story, and the computer's log shows "podcast clips attached" with a count above zero. The model choosing to play a clip is part of the claim; if it declines, the log line and the clip lines in the model's input (an attached count above zero) settle it as partial. The main risk is that a guest's request does not reach `/api/platform/*` on the proxy port. The deadline is the paper search's 1.5 s reused and has not been measured for a read of up to 40 routes; the deployed proof must record the read time (the log line carries it) and whether any read timed out, and a timeout counts against the claim. The proof is on a cause other than open, which neither looks up nor uses clips.
