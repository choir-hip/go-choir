# Podcast overlap alone cannot supply an Autoradio queue

In the December 28 public snapshot, 100 front stories and 200 clips
yielded four distinct route matches. Following the queue fix, one was
selected and only three remained. Reader access and front-page listening
should survive a missing or unreachable catalogue. No external audio
requests occurred during this observation.

Start with signed-out headline and summary narration using the available
public title and dek. Label these as summaries and preserve the canonical
reader. Prove eight distinct stories without clips, keep matching excerpts,
reject duplicates, preserve playback when feeds refresh, and verify speech
without fetching additional episodes. Full article narration, signed-in
personalization and mobile parity remain separate tests.

The offline summary test omitted delayed reader responses. Hold the first
resolve across Back and automatic advance, open the second story, then
release the first response. Reject any replacement of the second title or
interruption of the second audio element. Live response timing remains unproved.

Review raised a second timing question. With the front ready and the
catalogue still pending, a placeholder could seed summaries permanently.
Delay the catalogue, require no premature selection and require the
matching excerpt after it settles. Preserve summary playback on a 503.

## Failure cluster and recovery boundary

A missing catalogue, a delayed catalogue and an unreachable episode all
affect the audio available for a story. The publication route is stable
through all three. A verified excerpt and a narrated summary are separate
ways of listening to that row. The initial join should wait for a settled
catalogue. After a refused locate, keep the failure visible and let the
listener select narration without reopening the episode or advancing.
Test the refused range response first, then require the same title,
summary label and dek, no clip version or quote, one episode request and
real local playback. A summary failure must not recursively offer itself.

### Narration ownership

The Web briefing loader and gain stage always receive Heart. Exact 3 cannot
honour a listener's choice of the other nine shared voices. Treat a saved
choice and the voice of an existing cut as separate state. Fail if changing
the preference fetches media, replaces current audio, changes a podcast,
or if the next narration still loads Heart. Check reload without autoplay
and unknown IDs. Device playback and listening quality need separate proof.

The first narrator build calls the MESM loader for every cut. The loader
caches Heart but constructs a fresh Phonon engine on each request. Keep
one ready engine per player. Check two consecutive summaries, voice
replacement, an aborted late load and release after synthesis failure.
An obsolete preference must show the same Heart fallback as the loader.
