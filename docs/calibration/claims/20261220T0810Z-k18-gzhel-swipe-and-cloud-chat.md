---
id: 20261220T0810Z-k18-gzhel-swipe-and-cloud-chat
recorded: 2026-12-20T08:10Z
who: K18 goal author (Claude Sonnet 5.5)
kind: landing
p: 0.55
settle_by: 2026-12-23T12:00Z
evidence_source: the CI run on main for the G1 landing commit (gh run list --commit <sha>), the output of scripts/check-autoradio-native-boundary on that commit, and the lead's simulator tour or Build 22 device verdict on Radio swipe and the menu
status: open
---
K18 station G1 (per-surface Gzhel horizontal axes, `bar-mark` opening the menu layer with no Simplex impulse, uniform PageDeck swiping retired) lands on main within three days of this record with every required CI job green, the native-boundary ceiling equal or lower than before (no new `.swift` or `.kt` file), the kept surface test ids all present except the removed list in design section 3.4, and the lead's simulator tour or device pass shows Radio swiping between `Up next` and `Heard` with the Simplex unchanged. Station G2a (full-screen chat with upload, `/skill-macros`, dictation and live-voice toggle) is not part of this claim; a G1 that lands but fails the tour or removes a kept test id makes this false.
