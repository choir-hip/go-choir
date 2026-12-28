# Pending audio controls are lost during async deck and player transitions (2026-12-27)

Standing: governing | kind: happened | settled-by: the interleaving tests drive pause, Previous/seekTo/seekBy/clearEnd, fallback, stop and replacement across the async cut-locate, Keep listening handoff and RemoteAudioPlayer ready/initial-seek windows and the final state follows the latest intent with no stale playback

## Problem

Review of the iOS podcast clip path found two windows where controls issued by the listener or shared code are overwritten or ignored:

- During `RemoteAudioPlayer.play(url:...)`, the player awaits `ready(it)` and then awaits the initial `seek(to: start)`. A pause, seek or `clearEnd` issued in that window is lost: the tail of `play` sets `wantPlaying = true` and calls `play()` unconditionally, the initial seek overwrites a newer seek, and a boundary installed after `clearEnd` still ends the clip.
- During `Deck.begin`, a located clip awaits the `locator.locate` task before `activeClip` exists. `clearEnd`, pause and `seekTo`/`seekBy`/Previous in that window are sent to the stopped/old engine (or ignored) and are not preserved when the located cut starts.
- During the async `Keep listening` handoff in `Deck.remoteEnded`, controls can arrive while the resolved URL's `playRemote` is starting, and a failed resolved URL falls back to the record's `audio_url`. The fallback used the original `clipEndInEpisode` start and did not reapply pause or a newer seek/Previous; stop or replacement during the first attempt could still launch the stale fallback, replacing the new item's player.

## Evidence

- `mobile/AutoradioKit/Sources/AutoradioKit/RemoteAudioPlayer.swift` `play`: `wantPlaying = true`, `if !held { p.play() }`, the initial `await p.seek`, and `setBoundary` after the awaits all run after suspension points without consulting a newer pause/seek/clearEnd intent.
- `Deck.swift` `act` (`clearEnd`, `seekTo`, `seekBy`, `previousItemPosition`), `begin` and the handoff `Task` in `remoteEnded`: `activeClip` and the handoff task are not yet visible to those commands; the handoff `Task` calls the fallback with the captured original `start` and only guards `my == self.generation` after both attempts.
- Failure list and interleaving tests added first: `DeckTests` 39-47 (pending Keep/pause/seek/Previous while locating; pause/seek/Previous during handoff; pause/seek/Previous through fallback; stop/replacement during handoff and stale-intent replacement) and `PendingAudioControlTests` P1-P8 (pause during ready/initial seek; seek/seekBy during ready/initial seek; clearEnd during ready/initial seek; level pause; stop/replacement during ready).

## Belief and remaining error

Belief: the deck and player must keep the latest control intent per current item/start and apply it after each async start step, while clearing it on end/stop/replacement. A fallback for the same item carries the intent; a superseded or stopped transition must not touch the engine or start stale audio.

Remaining error: Swift package tests use fake engines and injected ready/seek/play seams, so no device or simulator has exercised real AVPlayer readiness/seek timing or audible pause/handoff behavior. Stage/device acceptance remains outstanding.

Review cluster. The same startup boundary loses transport intent in three
ways. A pause applied only after AVPlayer starts allows a burst of sound.
Clearing a clip record before location lets session retry use the raw episode.
A browser reporting zero before metadata erases the base for relative seek.
Carry initial pause into player creation, retain identity until resolution,
and treat the pending position as authoritative until metadata arrives.

Android follow-up. A repaired fingerprint can disagree with item.start.
Previous needs the fingerprint before continuation and the measured offset
afterward. Suspend a fake episode start to test pending Previous and relative
seek, including a stop before the attempt returns. A pooled HTTP worker must
also detach from its attempt before that attempt can interrupt another job.

Further boundary cases. The first metadata event may reject a seek. An
enqueue can also start playback and change the returned journal. A session
refusal must preserve listener Pause, and resuming an unloaded item must
retry admission. A preview's own cold engine start may replace its output
node without changing the listener or account. Separate explicit stops from
node invalidation while binding that first stream.

The generated native enqueue deliberately dispatches without waiting. Its
placeholder was normalized to an empty deck and could replace the real
playing item, position and journal. The port needs to represent a missing
reply explicitly. Exercise the generated bridge with the send still pending.
Also invalidate delayed remote resume on system pause and engine loss.

### Dispatch and session ownership

Review of 1b294022a2 found two variants of the same missing observation. Both Play and enqueue dispatch without an observed reply, and a remote resume can be refused after the deck reports playing. Route loss must reach the starting player as well as invalidate the resume ticket. Keep start commands separate from observations, apply system pause without clearing listener history, and report refusal only to the still-current item. Regression cases cover Play with no reply and a refused resume after pause. Physical session timing remains open.

### Who requested the session

The latest review traced the remaining failures to mixing system events and listener requests. The coordinator admits explicit resume after a no-recommendation interruption but the remote engine sent an unrecognized reason. Completion of a delayed start also replayed a system pause as a listener tap. Test both boundaries. Route all three startup completions through the same pause policy, distinguish explicit retry from automatic retry, and use the coordinator's explicit resume reason. Keep automatic held-item advances passive.
