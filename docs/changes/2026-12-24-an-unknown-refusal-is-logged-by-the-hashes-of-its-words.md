---
date: 2026-12-24
title: a refusal no code matches is logged by hashes of its words
class: orange
---
What: when the reducer refuses a cell and no reason code matches (`reason=other`), the console line ends with `sig=<h.h.h>`: up to three short hashes, each of four words of the refusal's first line. Words after the first quote mark, and words with a digit, are left out. `scripts/match-cell-sig <sig>` prints the messages in `internal/` that hold the same words. The message itself is still never logged. Nothing a desk sees or does changes.
Why: from 09:50Z to 12:50Z on 2026-12-24, 11 of Texture's 26 refusals on the Paper read `other`; 10 of those were 161 bytes long, probably one message. Reading the code did not find it.
Proof: tests only; not proved on the Paper. For two real refusals the hash leads the script to their file; one is filled with ids, one with an intent kind.
Not covered: a message shorter than four such words has no sig; a refusal built mostly from values matches little; the script tries only intent kinds and desk names for a value, and does not find four words that cross into a wrapped error, so no match does not prove the message is absent. Up to 80 bytes of a model's own rebase notice can be among the hashed words: the hash cannot be read back, but someone who guesses the exact four words can confirm them.
Replaced: nothing.
Undo: revert.
