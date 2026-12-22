# Exact Web: the radio sent hold after hold

Standing: built | kind: exists | settled-by: `mobile/AutoradioLab/web-no-native.test.ts` and a headless Chrome run on 2026-12-22

**Problem.** In a browser the radio ran `radioHold` without pause.

**Evidence.** Headless Chrome on a local build at 42e57a139: about 800 holds in
the first seconds, each third one logging `deckPlay failed: NotSupportedError`.

**Cause.** A browser has no deck. `deckState` answers a silent default there, so
the entry on air never appears in the deck, `needsWork()` stays true, and every
pulse calls for another hold. Only the fire-and-forget `deckPlay` reports
`NotSupportedError`, and nothing remembered it.

**Fix.** The deck port remembers that refusal (`DeckPort.absent`), and the pulse
then asks for no pump and no programme. After the fix: one hold in 25 s.

**Remaining.** Play is still drawn on web and plays nothing.
