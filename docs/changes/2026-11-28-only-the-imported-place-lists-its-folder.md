---
date: 2026-11-28
title: Only the imported documents place lists its folder
class: orange
---
What: `importedList` (`mobile/AutoradioLab/imported.ts`) answers an empty "loading" record, with no request to the server and no "the folder changed" announcement, when the page on top is not the imported documents place (`imported:`). The place itself lists as before, and an import answers as the place. No page on top (the empty address) is not the place either: that came from the review, which accepted the first form and named the empty address as a way the home page would still list.

Why: the contract asks the list with the address of whatever page is on top (`members-imported.contract`: `importedList(pg.top, acs.state)`), so every page change was a request for the folder, and each one also told the search to list it again. Two proof runs of 29 drives each made 113 and 115 such requests, 404 every time on an account with no such folder. The first fix ([the source lists only when the folder can have changed](2026-11-28-imported-source-lists-the-folder-when-it-can-have-changed.md)) was right about the search's source and wrong about the cause: the count did not move, and the claim that it would fall under 60 settled false.

Proof: `I22` in `imported.test.ts` (the empty address and five others: no request, nothing announced; the place: one request), seen failing first. The whole shared suite: 2,068 pass on the second run; the first run had one failure that the second did not repeat and that was not captured. Not proved in the app until the next proof run's access log is counted.

Replaced: a list on every page change.

Undo: revert the commit.
