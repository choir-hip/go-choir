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

## Submission evidence on December 28

App Store Connect reported WAITING_FOR_REVIEW for 1.2 with VALID build
520275 from f2b4c22773fb and automatic release after approval. All 40
screenshots and the preview were COMPLETE with matching checksums. The
preview uses separate Heart narration. Local transcription checked the
words. Human listening review and a production install on a physical iPhone
remain unverified. A simulator upgrade retained app data and showed playback
with 12 upcoming entries. The separate fresh-install screenshot stalled.

Main CI 52250392725 and Exact Web 52250392786 passed. Staging deployed
f2b4c22773fb and scripts/check-live-paper-health passed. Apple approval
and public availability require separate observations. A git revert cannot
withdraw an Apple submission or replace a published binary.

## Public release on December 28

App Store Connect returned READY_FOR_SALE for 1.2, VALID for build
520275 and matching checksums for all 40 screenshots and the preview.
The unauthenticated Apple lookup for app 6838500877 returned version
1.2 and currentVersionReleaseDate 2026-12-28T18:31:29Z for each of the
[US](https://apps.apple.com/us/app/autoradio-1/id6838500877),
[UK](https://apps.apple.com/gb/app/autoradio-1/id6838500877) and
[Canadian](https://apps.apple.com/ca/app/autoradio-1/id6838500877)
storefronts. Repeat with the public lookup while 1.2 is current.

```sh
for country in us gb ca; do
  curl -fsS "https://itunes.apple.com/lookup?id=6838500877&country=$country" |
    jq -e '.results[0] | select(.trackId == 6838500877 and .version == "1.2") | .currentVersionReleaseDate'
done
```

This proves listing availability. A production install, upgrade and
playback on a physical iPhone remain unverified.
