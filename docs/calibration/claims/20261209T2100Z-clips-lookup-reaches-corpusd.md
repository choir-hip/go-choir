---
id: 20261209T2100Z-clips-lookup-reaches-corpusd
recorded: 2026-12-09T21:00Z
who: lead
kind: landing
p: 0.8
settle_by: 2026-12-11T21:00Z
evidence_source: the deployed programme route called as the drill account, and the computer's log line
status: open
---
After the deploy of the commit that moves the programme clip lookup to corpusd's `/internal/platform/published/podcast-clips`, a POST to the programme route as the drill account on a computer on the second site, with candidate stories whose routes have clips on the public clips route and no clips in the request, on a cause other than open, makes the computer log "podcast clips attached" with a count above zero (not "skipped ... 403"), and the model's input carries those clips; a `podcast_clip` segment in the stream is a bonus, since the model may decline. A refusal or a timeout counts against the claim.
