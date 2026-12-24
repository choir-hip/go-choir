---
date: 2026-12-24
title: a refusal no code matches is logged by hashes of its words
class: orange
---
What: when the reducer refuses a cell and no reason code matches (`reason=other`), the console line ends with `sig=<hex>`: one hex digit of the hash of each of the first 16 words of the refusal's first line. Words after the first quote mark, and words with a digit, are left out, and a message of fewer than four such words has no sig. `scripts/match-cell-sig <sig>` prints the messages in `internal/` whose fixed words fit the sig in order, up to where the sig ends, most words first, and where in the sig each one starts. The message itself is still never logged. Nothing a desk sees or does changes.
Why: from 09:50Z to 12:50Z on 2026-12-24, 11 of Texture's 26 refusals on the Paper read `other`; 10 of those were 161 bytes long, probably one message. Reading the code did not find it.
Changed the same day: the first form hashed four words at a time, and its first live signature (`01f4f8.15f9af.b446a8`, one run refused three times, 18:26Z to 18:27Z) matched nothing: not in `internal/`, not in the other tracked files or Go dependencies, and not with one value filled in. One value or one seam of a wrapped error inside each four words is enough to hide a message. Now such a word costs only itself.
Why one digit: a refusal may print the model's words unquoted. A sixteenth of all words share a digit, so a guess at one word is not confirmed. A sig holds at most 64 bits, where the first form held 72, but it spreads them over 16 words instead of 12, and a refusal of 7 words has 28 bits where it had 24.
Proof: tests only; not proved on the Paper. The script puts the right message first, with the right count and start, for eight messages of the shapes a refusal takes: filled with ids, with an intent kind, with values among the words, wrapped, with an unquoted value of several words, with a quoted value, cut inside a value, and longer than the sig. The claim is `20261224T1838Z-word-hashes-name-the-unknown-refusal`.
Not covered: three or four words fit by chance, so a refusal built mostly from values is not named; someone who guesses a whole phrase of the model's in a refusal can still check it.
Replaced: the hashes of four words each.
Undo: revert.
