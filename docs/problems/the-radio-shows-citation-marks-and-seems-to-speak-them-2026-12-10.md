# The radio shows citation marks in the sentence on air, and seems to speak them

Date: 2026-12-10. Status: fixed on lane `t3/strip-radio-citation-marks-1`
(2026-12-16; not yet landed or verified on staging — see Update below).
Seen on a simulator build of `0bde00114` while capturing store screenshots
and video.

## What happened

The Autoradio page shows the sentence being read. For a story from the
paper, that sentence carries what is left of the story's citations, in one
of two forms.

- The mark itself, as text. Read from the page's tree in scripted drives
  (the `radio-onair-sentence` node), three readings:
  - "…signaled two more hikes in 2027 [1] [2]."
  - "…artillery shelling and airstrikes [3]."
  - "…14 S8000 Bandrol jet-powered loitering munitions [4]."
- The mark removed and its space left, so the full stop stands alone. Read
  the same way, twelve readings:
  - "…signaled two more hikes in 2027 ." (ten readings)
  - "…above the 0.3% economists expected ."
  - "A Reuters post says the increase was unanimous ."

The same sentence of the same story ("…two more hikes in 2027") showed
both forms on the same evening: with the marks when the radio resumed the
story at launch, without them after Listen was pressed in the reader.

The voice seems to say the numbers. The app was run in real time (a plain
launch, signed in to the test account) and the Mac's system audio was
recorded for 138 seconds while it read that story. A transcript of the
recording, made by a speech recogniser, has a stray number at each place
where the story carries citations:

| Story text (reader) | Transcript |
|---|---|
| "…two more hikes in 2027 `1` `2`. A Reuters post says…" | "…two more hikes in twenty twenty seven two A Reuters post says…" |
| "…above the 0.3% economists expected `4`. Core prices…" | "…economists expected four core prices also rose…" |
| "…force the Fed to raise rates again `5`." | "…to raise rates again five." |
| "…should be considered `6` `7`." | "…should be considered six seven." |

Six later sentences in the same recording end the same way ("…this
winter of seven", "…unpriced seven", "…East Coast eight", "…rate hikes
nine").

## Evidence

- The drives' tree dumps and the recording are on the build Mac under
  `/Users/wiz/tmp/ar-store` (`shots/*/drive-*.txt`, `takes/live1.wav`,
  `takes/live1.words.json`). They are not in the repository.
- Nobody listened to the recording. The transcript is the only evidence
  for the spoken numbers. It agrees with the citation numbers at every
  place checked, which a recogniser's own mistakes would not do.
- `mobile/AutoradioKit/Sources/AutoradioKit/Choir/ChoirProgramme.swift:33`
  removes `[n]` from text on the Swift path. Which code prepares the
  radio's sentences now, for the screen and for the voice, was not read.

## Belief

The run sheet's text for a story from the paper keeps its `[n]` marks. One
path to the screen removes them without closing the gap; another shows
them; the voice is given text that still has them. Probability the voice
really speaks them: 0.85.

## Remaining error

- The spoken numbers are unproved until someone hears them or the text
  handed to the voice is read from a log.
- Not checked on a phone or on the store build (1.0, 25 November).
- The radio's opening and an answer to a typed question had no stray
  numbers in a second recording, so the defect may be limited to stories
  from the paper.

## What it cost

Store screenshots had to be re-shot on sentences that carry no citation,
and the opening was used for the videos' sound instead of a story.

## Update (2026-12-16): cause traced and fixed on a lane

The two forms came from the two routes a story's words take into the radio:

- **Launch / resume / front-fill / programme path:** `radio-bridge.ts`
  `storyText()` reads the paper's resolve bundle with `story-text.ts`
  `storyWords()`/`storyParagraphs()`, which takes `payload.text` (the
  paper's projection, `internal/texturedoc/projection.go`: source refs as
  `[1] [2]`). `storyParagraphs()` converted Markdown links and emphasis but
  kept `[n]`; `radio-runtime.ts` handed those paragraphs to the deck as
  `DeckItem.paragraphs`. The native deck spoke that text, and the on-air
  sentence (`radio-follow.ts` `nowOf()`) slices the *same handed text*, so
  `radio-onair-sentence` showed `…2027 [1] [2].` and the voice read the
  numbers.
- **Reader Listen path:** `radioListen` receives `rdoc.plain` from
  `reader-parse.ts`. Its plain text excludes `source_ref` nodes entirely,
  but a text node before a citation can end in a space (`"…2027 "` followed
  by `source_ref`, then `"."`), leaving `"…2027 ."` in `rdoc.plain`. That
  is why the same sentence was clean of marks but had the dangling space
  before the full stop after Listen was pressed in the reader.

One shared Exact function, `mobile/AutoradioLab/citation-text.ts`
`stripCitations()`, now removes numeric citation markers (single, adjacent,
space-separated, multi-digit, comma/range lists), footnote marks, citation
`source:`/`cite:` links, expanded `[source N: …]` refs and numeric `<sup>`
citation HTML, then normalises horizontal spacing and the space left before
punctuation while preserving newlines and non-citation bracketed prose
(`[sic]`, `[Editor's note]`, `[Reuters]`, `[2026]`, `[...]`, `[a]`). It is
wired at every text boundary: `storyParagraphs` (paper stories and the
desk's candidate text), `listenWords` (reader/mail Listen), `entryFrom` and
`heldStory` (run sheet entries, keeping `cites`), and `radio-runtime.ts`
when building every speech `DeckItem` (the single hand-off used by both
the voice and the displayed sentence). `radio-follow.ts` `normalised()` also
ignores the space before closing punctuation so reader sentence highlight
still matches the cleaned radio copy.

Proof so far on the lane: `bun test` in `mobile/AutoradioLab` passed 2096
tests across 115 files (0 fail), including the new
`mobile/AutoradioLab/citation-text.test.ts` (C1–C11, with end-to-end deck
handoff, `nowOf` display and reader follow); `bun exact.mjs contract build
app.contract` succeeded (warnings only); `bun exact.mjs test web` passed
every contract test except `paper.test.contract` (6) and
`voices.test.contract` (1), which fail identically on clean HEAD without
this change (confirmed by running them with the tracked edits reverted).
Not proved on a device or the store build, and not yet landed/deployed.
