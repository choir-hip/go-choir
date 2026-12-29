---
id: 20261229T2246Z-programme-session
recorded: 2026-12-29T22:46Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-31T22:46Z
evidence_source: First post-main deployed browser replay with simulated visibility changes on a full episode and a local summary
status: settled
settled: 2026-12-29T23:24Z
outcome: true
evidence: First deployed replay on 85fc493b06 passed checkBackground and checkTransport for both the episode and the Mesm summary in Chromium and WebKit. Both kept their titles and resumed the same player. Physical iOS controls remain unverified.
brier: 0.09
---
Both sources advance on the same audio element while hidden, expose
the correct media title, and stay paused after deliberate pause.
