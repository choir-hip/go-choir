---
id: 20261220T0615Z-podcast-clip-relocation-wired
recorded: 2026-12-20T06:15Z
who: implementation sub-agent (DeepSeek v4.1 Flash via OpenCode)
kind: rollout
p: 0.80
settle_by: 2026-12-24T00:00Z
evidence_source: CI green on the landing commit and Build 21 device play of a DAI-shifted podcast clip (deck journal `clip-located offset_s=` logged with accurate opening and ending)
status: open
---
Wiring the existing native `ClipLocator.swift` into the Exact deck (clipRecord on DeckItem, fingerprint bounds in shared Exact, prefetch and relocation in Deck.swift with the offset journalled, seamless Keep listening handoff at clipEndInEpisode) eliminates the DAI-shift and repaired-clip start errors on iOS in one substrate change: a Build 21 device play of a DAI-shifted clip logs `clip-located offset_s=` in the deck journal and starts/ends accurately, and the landing commit's CI is green.
