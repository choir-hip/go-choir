---
date: 2026-12-28
title: Adjust story text size in the clean Web reader
class: orange
---
What: Smaller and larger buttons change text by ten percentage points
from 80% through 200%. Press the percentage to reset. Save the preference
on the device independently of the palette. Scale article headings,
paragraphs, quotations, lists, fallback content and source excerpts.
Why: Fixed body text could not adapt to a reader's needs.
Proof: Before the change the larger button timed out. The static build
passed 80 offline Chromium checks including doubling paragraph size,
narrow layout, persistence through reload and font changes, smaller type
and reset. The scroll assertion waits for the final offset because one
run was five pixels away when focus first returned. 19 Bun tests passed.
Live proof, physical phones and assistive technology remain outstanding.
Replaced: Fixed reading sizes in the clean reader.
Undo: Revert the reader change and publish the previous Web build.
