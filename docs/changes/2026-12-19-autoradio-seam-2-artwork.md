---
date: 2026-12-19
title: Autoradio plays stories with their published artwork
class: orange
---
What: Autoradio reads top-level `image_url` and `image_alt` from a publication resolve bundle and from the paper's front list. The deck gets the resolve attachment first, then the front-list attachment, then the first usable Markdown image. Paths on other schemes are refused by the existing artwork URL validator.
Why: The Story/Segment Image Attachment seam supplies artwork alongside the story. Autoradio can use it on the lock screen and in Dynamic Island without a separate lookup.
Proof: Focused Bun tests exercise nested fields, alt text, unsafe URLs, Markdown fallback and the actual deck call with a front attachment. Device and live publisher proof remain pending.
Replaced: Markdown was the only artwork source for a spoken publication.
Undo: Revert this commit. Already cached front lists and run sheets need no conversion.
