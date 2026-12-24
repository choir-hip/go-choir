---
date: 2026-12-23
title: Voice and models is one page that says whether voice works
class: orange
---
What: Settings has one entry, "Voice and models". The page says in one
sentence whether voice is ready, has one button that fetches everything voice
setup would fetch and is not on the phone (files and sizes listed above it),
then the voices on the phone, a microphone check, the space the models take
with a confirmed "Remove unused models", and "All models", closed at first: one
list by job where every model keeps Download, Use, Test, Remove and its licence.
"Ready" means every job voice setup fetches has a model that passed its check
on this phone; search is not part of it. The browser page is unchanged.

Why: the owner, 2026-12-23: "the settings for models downloading and config is
very convoluted".

Proof: bun test (3323 pass), with tests for each line of the design's failure
list; the phone branch rendered in the web host from made-up facts in seven
states, light and dark. Not proved: nothing ran on a phone or simulator, so no
real download, removal or microphone check from this page has happened.
Native facts carry no memory or free-space figure, so on a phone today the page
shows no "free" number and blocks no download for space.

Replaced: the six-tab page and Settings' "Voice setup" entry. No Swift or
Kotlin changed.

Undo: revert the commit.
