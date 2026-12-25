---
date: 2026-12-25
title: story pictures are shown whole, the hero overlaps upward, and related stories carry thumbnails
class: orange
---
What: in the shared Exact reader the story's picture is shown uncropped and
reaches 28 px up behind the header's lower lines; the pictures under Sources are
uncropped; a related (or cited and related) row with a picture shows a 76x56
thumbnail. Autoradio's on-air story photo is shown whole instead of cropped to
16:9 (podcast cover art stays a square cover crop). The web published-story
reader does the same: whole artwork overlapping the headline, whole source
pictures, related thumbnails. The shared artwork address check now also refuses
control characters.

Why: owner, 2026-12-25: cropping loses the photo ("cant crop the photo"), and
related stories had pictures the server already sent but no page drew.

Proof: not proved on a phone or on staging (no native build, not pushed: live
Paper freeze). In a lane: Exact contract build, the Bun suite (one test that
builds contracts timed out at 240 s under load and passed alone), Playwright
specs for the unified references (parsing, "both" rows, unsafe addresses,
CSS), and a throwaway 375 px browser check of the web overlap and thumbnail.
Not checked: how the Exact overlap and the photo read on a device, in either
theme. Thumbnails carry no visible credit line.

Replaced: a fixed 220 px cover crop (app), 28rem cover crop (web), 4:3 cover
source pictures (web), a 16:9 cover plate (radio), text-only related rows.

Undo: revert the commit.
