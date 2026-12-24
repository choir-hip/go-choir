---
id: 20261224T1440Z-exact-window-stories-flush-on-staging
recorded: 2026-12-24T14:40Z
who: lead
kind: landing
p: 0.93
settle_by: 2026-12-26T17:00Z
evidence_source: a Playwright WebKit and Chromium run against https://choir.news/exact/ after the web deploy, reading element positions, and the owner's word on their iPhone
status: settled
settled: 2026-12-24T20:52Z
outcome: true
evidence: a Playwright run on the live site, 18 of 18 windowed stories and 6 of 6 narrow ones in place in WebKit and Chromium; and the owner's word, relayed by the agent in T3 thread 3ac88f34 on 2026-12-24, that Autopaper stories load correctly in windows on iOS
brier: 0.0049
---
After the Exact Web deploy of the window-track fix, every story opened from the Paper at 932x350, 1180x820 and 1440x900 sits within 1 px of its own window's left edge, with its own title and more than 500 characters of text, in both engines. False if any one does not, or if the owner still sees a wrong or empty story in a window.
