---
date: 2026-12-28
title: App Store listing, release notes and review notes for iOS 1.2
class: green
---
What: Updated `mobile/store/en-US/promotional_text.txt`, `keywords.txt`, `description.txt`, `whats_new.txt` and `review_notes.txt` for the actual iOS 1.2 changes in `ios12-combined` and its base (kept `subtitle.txt`, `urls.json` unchanged): bundled Mesm natural rotation voices (Heart, Miles, Maeve, Hadley), optional larger voice downloads, Voice and models, dismissible sign-in reminder, signed-out no-repeat and local adaptation with seven upcoming stories and public podcast clips, unfolding reader, whole story pictures and related thumbnails, PDF/EPUB reader, pending playback controls and interruption/route-loss fixes, Takes Report and Block, painted Rothko fields, and the 1.2 wording for review sign-in, deletion, microphone, AI/data, background audio, model files and Takes.
Why: The 1.1 store copy still described the system voice and had no 1.2 release notes; review notes lacked the Report and Block controls, included Mesm voices, optional larger downloads, and the updated model files and playback-interruption behavior.
Proof: Local `python3 mobile/scripts/asc-release.py validate --store-dir mobile/store` passed (`validate: ok`; subtitle 29 chars, promotional text 161, keywords 93 bytes, description 3982, what's new 2245, review notes 3982 bytes, no banned strings). `python3 -m unittest mobile/scripts/test_asc_release.py` passed 58 tests, `node mobile/store/media/test-panels.mjs` passed 13 checks, `python3 -I scripts/check-entries` and `python3 -I scripts/check-doc-standing --base origin/main` passed. No upload, external write, capture, native build or device proof was run. Remaining media needs: recapture Rothko screenshots for all accepted sizes and the app preview/film and voice take from the 1.2 candidate, render them, inspect every asset, check audio rights and privacy, and validate with `--media-dir` before `prepare` / `upload-media`.
Replaced: The 1.1 promotional text, keywords, description, release notes and review notes; `subtitle.txt` and `urls.json` unchanged.
Undo: Revert this commit; the store copy returns to the 1.1 files.

The inherited listing promised a server computer to every account. The
entitlement check in internal/auth/computer_entitlement.go distinguishes
free on-device accounts from accounts granted a computer. The listing and
reviewer notes now make that distinction. Text validation and all 58 release
tool tests passed. This does not prove live provisioning.
