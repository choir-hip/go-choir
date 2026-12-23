---
date: 2026-12-23
title: podcast clip delivery to Autoradio and clip counts on the programme log line
class: orange
---
What: The clip matcher reads `need=transcribed`, every transcribed episode of the featured feeds in its window (bound 3000), in place of the transcription queue's fair batch of at most 500. The matcher keeps each transcript compressed, reads one at a time (once for term statistics, once to rank) and keeps only each story's best 12 passages, never every window (same scoring and order). A match pass runs beside the transcription loop, one at a time, so it no longer holds up new transcriptions. The default match cadence is 10 minutes, not 30. The programme call cuts long clip titles and quotes as the phone does, names the clip-bearing candidates to the model after the candidate list, and asks it to prefer them. Every non-open completion line ends with `clips{phone server offered filtered_unrelocatable filtered_url filtered_check emitted placed dropped}` and, when clips were offered and none placed, `clips_reason`.

Why: The owner's deck of 12 stories had no clip. See [the problem record](../problems/autoradio-decks-light-on-podcast-clips-2026-12-23.md).

Proof: `-race` tests T1-T5 (platform listing), R1-R4 and A8 (worker: listing size, cadence, a slow match neither blocks transcription nor overlaps, the packed cache), D1-D6 (programme), and merged one-transcript ranking equal to ranking all windows. `PODCAST_MATCH_HEAP_EPISODES=3000 go test ./internal/podcastworker -run TestMatcherHeap` (synthetic 45-minute transcripts, 100 stories, developer Mac, two passes): peak heap in use 188 MiB, Go memory from the system 205 MiB, 86 MiB held between passes, about 2 min 20 s a pass. The same synthetic load peaked at 559 MiB for 960 episodes before this memory change. Not proved: deployed clip coverage, a placed clip on a device, the workers' memory and pass time on Nodes A and B, or why the owner's own stretches placed none.

Replaced: the matcher's use of the transcription queue listing; the 30 minute cadence.

Undo: revert the commit.
