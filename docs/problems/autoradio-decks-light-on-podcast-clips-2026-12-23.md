# Autoradio decks carry few or no podcast clips: the matcher sees a fraction of the transcripts (2026-12-23)

Standing: governing | kind: happened | settled-by: staging counts after deploy: clips on 6 or more of the top 12 front stories by the public read, and a `clips{... placed=N}` line with N at least 1 on an owner-computer stretch

## Problem

On 2026-12-23 about 14:26 UTC the owner's iPhone showed 12 story entries in a row and
no podcast clip.

## Evidence

- Podcast processing was running: in 24 h, 506 episodes, 503 transcripts, 77 matched clips.
- The public clips read answered 52 clips across 22 of the top 50 front stories, and 2 of
  the top 12 (a repeat read about 15:30 UTC: 2 of 12, 14 of 40).
- The matcher listed episodes through the transcription queue's listing: at most 500,
  shared fairly across feeds, untranscribed episodes included. Read-only count on Node B:
  963 transcribed episodes from 65 feeds in the previous 54 h, one feed alone with 215.
- The matcher ran every 30 minutes (and on a drained queue, which a loaded worker seldom
  has), while the newest front stories were minutes old.
- Listing every transcribed episode alone would not fit the worker, whose process is
  capped at 1 GiB. With synthetic 45-minute transcripts on a developer Mac the matcher
  peaked at 595 MB of heap for 400 episodes and 1407 MB for 960. Compact term lists per
  window brought 960 to about 540 MB, which still passes the cap near 2,000 episodes
  (the live rate, 963 in 54 h, is about 2,140 in the 120 h window). Keeping transcripts
  compressed and no windows, 3,000 episodes peak at 188 MiB.
- The match pass ran on the transcription loop itself, so a pass of minutes held up new
  transcriptions. It now runs beside the loop, never two at once.
- The server refused whole clips whose episode title exceeded 200 bytes or whose quote
  exceeded 400 bytes; the phone's own path cuts them instead.
- No log line said how many clips were offered, refused, written by the model or placed.

## Belief

The listing cap is the largest cause of the thin coverage; the cadence explains the
newest stories having none. Why the owner's particular deck had zero is **not proved**:
their computer's programme log lines were not on Node B, so whether clips were offered
and ignored is unknown. The new counts answer that on the next stretch.

## Remaining error

Each feed's episode index keeps its newest 50, so a feed with more than that in the
window is still cut. Match precision rules are unchanged, so many stories will have no
clip because no episode discussed them.
