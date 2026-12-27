---
id: 20261227T1642Z-exact3-iphone-root-trait-flow
recorded: 2026-12-27T16:42Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T15:00Z
evidence_source: Port Live 23 physical iPhone window log and captures
status: settled
settled: 2026-12-27T16:55Z
outcome: true
evidence: Port Flow build 24 (framework d707e7e473d988cf6a4557ac778c3551b3fd0599314582ce5077a8d9967fad9b, unsigned IPA 3eb83b2abcf1cfc65c5a5aa973f11b5943a617e575d32c75c8e993b08461d38c) iPhone PID 15110: traitBox/Root AccessibilityXXXL, control 15 to 53 pt, shared title/body/caption fonts 26/15/11 to 58/53/43 pt, content height 940 to 2045, slots 280x336, full comparison capture at offset 1206, total 360 to 840. A prior root-view attempt crashed reading traitOverrides getter.
brier: 0.1225
---

After UIWindow.traitOverrides crashed with NSInternalInconsistencyException
(Can't return value for trait PreferredContentSizeCategory that has no
override), predict that setting preferredContentSizeCategory
accessibilityExtraExtraExtraLarge on the root view controller's view keeps
the app alive. The device base is UICTContentSizeCategoryS (Small): the
positive-control UILabel with adjustsFontForContentSizeCategory=true grows
from 15 pt to at least 40 pt; the module box inherits the XXXL trait; shared
Exact named-font title, body and caption labels grow and wrap without
clipping; both bounded 280 by 336 plot slots remain complete and reachable
by scrolling; the shared total still updates from 360 to 840. A crash,
unchanged shared labels under the override, clipping or unreachable plot
refutes.
