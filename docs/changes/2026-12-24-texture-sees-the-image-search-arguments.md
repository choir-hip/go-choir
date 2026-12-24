---
date: 2026-12-24
title: Texture's prompt shows the image search call with its arguments
class: orange
---
What: the image sentence in Texture's prompt now shows
`choir.SearchImages(query, entities, 6)` and says that `entities` is a string of
names, or `""`. Before, it named the verb and never its arguments. The names are
bare, as for the sentence's other verbs, so a call copied without filling them in
fails to compile instead of searching for a placeholder. The verb itself is unchanged.

Why: on the Paper, from 12:00Z to 18:00Z on 2026-12-24, 13 of Texture's 702
cells failed to compile on this one call: 8 passed the count as the second
argument, 4 passed the wrong number of arguments, and 1 passed text as the
count. It was the most repeated verb error Texture made. Each one costs a model
turn.

Proof: the built prompt carries the call and stays under its size bound (15,859
of 15,900 characters), in `internal/agentcore/prompt_cut_test.go`. Not proved
live; the claim is
`20261224T1805Z-texture-calls-image-search-with-three-arguments`.

Replaced: the bare name `choir.SearchImages` in that sentence.

Undo: revert the commit, then set the prompt version to 10, since versions only rise.
