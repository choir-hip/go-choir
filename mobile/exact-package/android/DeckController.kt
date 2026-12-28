package choir.autoradio

import java.util.Locale
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/** The Apple deck's named rules over a replaceable engine. Shared TypeScript still chooses items and posts journal verdicts. */
class DeckController(
    val journal: DeckJournal,
    private val engine: DeckEngine,
    private val scheduler: DeckScheduler,
    private val scope: CoroutineScope,
    private val sessionReady: (suspend () -> Boolean)? = null,
    private val retryDelays: List<Long> = DeckRules.RETRY_DELAYS_MS,
    private val isForeground: () -> Boolean = { true },
    private val sessionGraceMs: Long = DeckRules.SESSION_GRACE_MS,
    private val log: (String) -> Unit = {},
    private val locator: ClipLocating? = null,
) : DeckEngineHost {
    private val mutex = Mutex()
    private data class Prefetch(
        val clip: PodcastClip,
        val result: Deferred<ClipLocation>,
        var ownerItemId: String,
        val located: AtomicReference<LocatedClip?> = AtomicReference(null),
    )
    private data class ActiveClip(val itemId: String, val clip: PodcastClip, val located: LocatedClip, var kept: Boolean)
    private data class PendingClip(val generation: Long, val itemId: String, var seekTarget: Double? = null, var keepListening: Boolean = false)
    private data class Handoff(val item: DeckItem, val clip: PodcastClip, val clipEnd: Double, val url: String)
    private val prefetches = LinkedHashMap<String, Prefetch>()
    private var activeClip: ActiveClip? = null
    private var pendingClip: PendingClip? = null
    private var continuedClipStart: Pair<String, Double>? = null
    var current: DeckItem? = null
        private set
    var held: List<DeckItem> = emptyList()
        private set
    var why: DeckWhy = DeckWhy.EMPTY
        private set

    @Volatile private var revisionValue = 0L
    val revision: Long get() = revisionValue
    var onChange: (() -> Unit)? = null
    private var generation = 0L
    private var sounded = false
    private var silentRun = 0
    private var lastHeard = false
    private var attempts = 0
    private var retryCancel: (() -> Unit)? = null
    private var sessionGraceCancel: (() -> Unit)? = null
    private var systemCause = ""
    private var systemMayResume = false

    init {
        engine.host = this
        val before = journal.seq
        journal.closeOpenAtBoot()
        if (journal.seq != before) changed()
    }

    fun snapshot(): DeckState {
        val item = current
        val p = if (item == null) DeckPosition() else currentPosition()
        return DeckState(why.wire, item?.id ?: "", p.block, if (item == null) 0.0 else p.seconds, p.duration,
            held.map { it.id }, journal.seq, journal.acked, journal.lines,
            place = if (item == null || item.kind != "speech") DeckPlace() else engine.place().takeIf { it.entry == item.id } ?: DeckPlace())
    }

    private fun clipOf(item: DeckItem?): PodcastClip? {
        if (item == null || item.kind != "audio" || item.clipRecord.isEmpty()) return null
        return PodcastClip.parse(item.clipRecord)
    }

    /** Episode-time position and duration while a located local cut file plays (iOS Deck.clipOnAir). */
    private fun currentPosition(): DeckPosition = mapPosition(engine.position(), current)

    private fun mapPosition(p: DeckPosition, item: DeckItem?): DeckPosition {
        val active = activeClip ?: return p
        if (item == null || active.itemId != item.id) return p
        val base = active.clip.fingerprint?.start ?: active.clip.start
        val fileSeconds = active.clip.fingerprint?.fileSeconds ?: 0.0
        val duration = if (fileSeconds > 0) fileSeconds else base + active.located.seconds
        return p.copy(seconds = base + p.seconds, duration = duration)
    }

    private fun prefetchLocked(clip: PodcastClip, ownerItemId: String): Prefetch {
        prefetches[clip.clipID]?.let { it.ownerItemId = ownerItemId; return it }
        val loc = locator
        val located = AtomicReference<LocatedClip?>(null)
        val result: Deferred<ClipLocation> =
            if (loc != null) scope.async {
                val got = loc.locate(clip)
                if (got is ClipLocation.Located) {
                    located.set(got.clip)
                    if (!isActive) located.getAndSet(null)?.let { loc.discardLocated(it) }
                }
                got
            } else scope.async { ClipLocation.Refused("locator unavailable") }
        val task = Prefetch(clip, result, ownerItemId, located)
        prefetches[clip.clipID] = task
        return task
    }

    private fun discardPrefetchLocked(task: Prefetch) {
        task.result.cancel()
        task.located.getAndSet(null)?.let { locator?.discardLocated(it) }
    }

    private fun nextPrefetchableHeldLocked(): Pair<DeckItem, PodcastClip>? {
        for (item in held) {
            val clip = clipOf(item) ?: continue
            if (clip.isRelocatable) return item to clip
        }
        return null
    }

    /** Prefetch at most the next eligible held clip, and not a second locate while the current clip is still locating. */
    private fun prefetchHeldLocked() {
        if (pendingClip != null) return
        val (item, clip) = nextPrefetchableHeldLocked() ?: return
        prefetchLocked(clip, item.id)
    }

    /** Drop prefetched clips that belong to neither the item on air nor the next eligible held clip, by owner identity. */
    private fun prunePrefetchedLocked() {
        val keepOwners = HashMap<String, MutableSet<String>>()
        fun allow(item: DeckItem, clip: PodcastClip) {
            keepOwners.getOrPut(clip.clipID) { HashSet() }.add(item.id)
        }
        current?.let { item -> clipOf(item)?.let { allow(item, it) } }
        nextPrefetchableHeldLocked()?.let { (item, clip) -> allow(item, clip) }
        for (id in prefetches.keys.toList()) {
            val task = prefetches[id] ?: continue
            if (task.ownerItemId in (keepOwners[id] ?: emptySet())) continue
            prefetches.remove(id) ?: continue
            discardPrefetchLocked(task)
        }
    }

    private fun discardActiveClipLocked(itemId: String? = null) {
        val active = activeClip ?: return
        if (itemId != null && active.itemId != itemId) return
        activeClip = null
        locator?.discardLocated(active.located)
    }

    private fun cleanupItemClipsLocked(item: DeckItem) {
        discardActiveClipLocked(item.id)
        pendingClip?.takeIf { it.itemId == item.id }?.let { pendingClip = null }
        val clip = clipOf(item)
        if (clip != null) {
            val task = prefetches[clip.clipID]
            if (task != null && task.ownerItemId == item.id) {
                prefetches.remove(clip.clipID)
                discardPrefetchLocked(task)
            }
        }
        if (continuedClipStart?.first == item.id) continuedClipStart = null
    }

    fun playAsync(item: DeckItem): Job = scope.launch { play(item) }

    suspend fun play(item: DeckItem): Boolean {
        val mine = mutex.withLock {
            if (current != null) endLocked(DeckEnd.REPLACED)
            silentRun = 0
            startLocked(item)
        }
        return begin(item, mine)
    }

    suspend fun enqueue(item: DeckItem, at: Int = -1) {
        val start = mutex.withLock {
            val next = held.filter { it.id != item.id }.toMutableList()
            if (at in 0 until next.size) while (next.size > at) next.removeAt(next.size - 1)
            if (next.size < DeckRules.HELD_MAX) next += item
            held = next
            // A held clip is located while the preceding entry plays (one fetch per clip id).
            prefetchHeldLocked()
            prunePrefetchedLocked()
            val playOn = current == null && why != DeckWhy.STOPPED
            if (playOn) cancelGraceLocked()
            changed()
            playOn
        }
        if (start) playOn()
    }

    suspend fun trim(keeping: Int) {
        mutex.withLock {
            val n = keeping.coerceAtLeast(0)
            if (held.size > n) { held = held.take(n); prefetchHeldLocked(); prunePrefetchedLocked(); changed() }
        }
    }

    private fun locatingPendingLocked(cur: DeckItem): PendingClip? =
        pendingClip?.takeIf { it.generation == generation && it.itemId == cur.id }

    private fun episodeStartOf(item: DeckItem, clip: PodcastClip?): Double {
        val base = clip?.fingerprint?.start ?: clip?.start ?: 0.0
        val seconds = DeckContract.finite(item.seconds)
        val start = DeckContract.finite(item.start)
        return maxOf(base, if (seconds > 0) seconds else 0.0, start)
    }

    suspend fun act(op: String, value: Double = 0.0) {
        when (op) {
            "pause" -> pause()
            "resume" -> resumed()
            "stop" -> stop()
            "skip" -> skip()
            "seekStart", "seekTo" -> if (current?.kind == "audio") {
                val target = if (op == "seekStart") {
                    continuedClipStart?.takeIf { it.first == current?.id }?.second
                        ?: activeClip?.clip?.fingerprint?.start ?: clipOf(current)?.fingerprint?.start ?: current?.start ?: 0.0
                } else DeckContract.finite(value)
                val active = activeClip
                val cur = current
                if (active != null && cur != null && active.itemId == cur.id) {
                    val base = active.clip.fingerprint?.start ?: active.clip.start
                    val v = target
                    val local = if (v >= base) minOf(active.located.seconds, maxOf(0.0, v - base)) else 0.0
                    engine.seekTo(local)
                } else {
                    val pending = cur?.let { locatingPendingLocked(it) }
                    if (pending != null) pending.seekTarget = target
                    else engine.seekTo(target)
                }
            }
            "seekBy" -> {
                val cur = current
                if (cur != null && cur.kind == "audio") {
                    val pending = locatingPendingLocked(cur)
                    if (pending != null) {
                        val clip = clipOf(cur)
                        val baseline = pending.seekTarget ?: episodeStartOf(cur, clip)
                        pending.seekTarget = maxOf(0.0, baseline + DeckContract.finite(value))
                    } else {
                        engine.seekBy(DeckContract.finite(value))
                    }
                }
            }
            "trim" -> trim(DeckContract.count(value))
            "clearEnd" -> if (current?.kind == "audio") {
                val active = activeClip
                val cur = current
                if (active != null && cur != null && active.itemId == cur.id) {
                    active.kept = true
                    current = cur.copy(clipRecord = "")   // a heldSession retry must not re-locate and restart the clip
                } else {
                    val pending = cur?.let { locatingPendingLocked(it) }
                    if (pending != null) pending.keepListening = true
                    else engine.clearEnd()
                }
            }
        }
    }

    suspend fun skip() {
        val had = mutex.withLock {
            if (current == null) false else { endLocked(DeckEnd.SKIPPED); true }
        }
        if (had) engine.stopItem()
        playOn()
    }

    private suspend fun stop() {
        mutex.withLock {
            if (current != null) endLocked(DeckEnd.STOPPED)
            cancelGraceLocked()
            held = emptyList(); prunePrefetchedLocked(); why = DeckWhy.STOPPED; changed()
        }
        engine.stop()
    }

    suspend fun pause() {
        mutex.withLock {
            if (current == null) return@withLock
            engine.pause()
            why = DeckWhy.PAUSED_LISTENER; systemCause = ""; systemMayResume = false
            noteLocked("remote", command = "pause"); changed()
        }
    }

    suspend fun resumed() {
        var held = false; var heldAt = 0L
        val item = mutex.withLock {
            val item = current
            if (item == null) { why = DeckWhy.EMPTY; changed(); null }
            else {
                held = attempts > 0 || why == DeckWhy.HELD_SESSION || why == DeckWhy.HELD_ENGINE; heldAt = generation
                why = DeckWhy.PLAYING; systemCause = ""; systemMayResume = false
                noteLocked("remote", command = "play"); changed(); item
            }
        }
        if (item == null) { playOn(); return }
        // A session or engine that was never started (HELD_*) must be started from the item, not
        // resumed on an empty player; a live session is resumed.
        if (held) { begin(item, heldAt); return }
        // The service can have let the player go without an item: prepare again, and start if the
        // player is empty (the engine's `play` is the only thing that installs media items).
        val ready = try { engine.prepareSession() } catch (_: Exception) { false }
        if (heldAt != generation || current?.id != item.id || why != DeckWhy.PLAYING) return
        if (ready) engine.resume() else begin(item, heldAt)
    }

    suspend fun systemPaused(routeLost: Boolean = false, transient: Boolean = false) {
        mutex.withLock {
            if (current == null) return@withLock
            engine.pause()
            why = DeckWhy.PAUSED_SYSTEM; systemCause = if (routeLost) "route" else "interruption"; systemMayResume = !routeLost && transient
            noteLocked("system", command = if (routeLost) "route-lost" else "interruption-began"); changed()
        }
    }

    suspend fun systemMayResume() {
        var resumeEngine = false
        val retry = mutex.withLock {
            if (why != DeckWhy.PAUSED_SYSTEM && why != DeckWhy.HELD_SESSION && why != DeckWhy.HELD_ENGINE) return@withLock null
            if (why == DeckWhy.PAUSED_SYSTEM && (!systemMayResume || systemCause != "interruption")) return@withLock null
            noteLocked("system", command = "interruption-ended")
            if (why == DeckWhy.PAUSED_SYSTEM) {
                why = DeckWhy.PLAYING; systemCause = ""; systemMayResume = false; changed()
                if (attempts > 0) return@withLock current?.let { it to generation }
                resumeEngine = true
                return@withLock null
            }
            current?.let { it to generation }
        }
        if (resumeEngine) engine.resume() else retry?.let { (item, mine) -> begin(item, mine) }
    }

    fun remoteCommand(command: String) {
        when (command) {
            "next" -> playAsyncRemote { remoteNext() }
            "previous" -> playAsyncRemote { remotePrevious() }
            "toggle" -> playAsyncRemote { if (why == DeckWhy.PLAYING) pause() else resumed() }
            "play" -> playAsyncRemote { resumed() }
            "pause" -> playAsyncRemote { pause() }
        }
    }

    private fun playAsyncRemote(block: suspend () -> Unit) { scope.launch { block() } }

    suspend fun remoteNext() {
        // The media-session command arrives outside any data answer. The deck ends what plays and
        // goes on to an item it already holds (its own engine, not a shared call); shared code reads
        // the journal line on its next pulse and starts a fetched entry itself (a call made from
        // this native callback would be outside an answer, and its reply would be let go).
        val had = mutex.withLock {
            if (current == null) { noteLocked("remote", command = "next"); changed(); return@withLock false }
            noteLocked("remote", command = "next")
            endLocked(DeckEnd.SKIPPED); changed(); true
        }
        if (had) { engine.stopItem(); playOn() }
    }

    suspend fun remotePrevious() {
        mutex.withLock {
            val item = current ?: return@withLock
            noteLocked("remote", command = "previous"); changed()
            val p = engine.position()
            when {
                item.kind == "audio" -> {
                    val active = activeClip
                    val continued = continuedClipStart
                    val pending = locatingPendingLocked(item)
                    when {
                        active != null && active.itemId == item.id -> engine.seekTo(0.0)
                        pending != null -> {
                            val clip = clipOf(item)
                            pending.seekTarget = continuedClipStart?.takeIf { it.first == item.id }?.second ?: clip?.fingerprint?.start ?: clip?.start ?: item.start
                        }
                        continued != null && continued.first == item.id -> engine.seekTo(continued.second)
                        else -> engine.seekTo(item.start)
                    }
                }
                p.block > 0 || p.seconds >= DeckRules.PREVIOUS_RESTART_SECONDS -> engine.restart()
            }
            changed()
        }
    }

    suspend fun remoteSeek(seconds: Double) {
        mutex.withLock {
            if (current?.kind != "audio") return@withLock
            noteLocked("remote", command = "seek")
            val active = activeClip
            val cur = current
            if (active != null && cur != null && active.itemId == cur.id) {
                val base = active.clip.fingerprint?.start ?: active.clip.start
                val v = DeckContract.finite(seconds)
                val local = if (v >= base) minOf(active.located.seconds, maxOf(0.0, v - base)) else 0.0
                engine.seekTo(local)
            } else {
                val pending = cur?.let { locatingPendingLocked(it) }
                if (pending != null) pending.seekTarget = DeckContract.finite(seconds)
                else engine.seekTo(DeckContract.finite(seconds))
            }
            changed()
        }
    }

    suspend fun ack(through: Int) {
        mutex.withLock {
            val before = journal.acked
            journal.ack(through)
            if (journal.acked != before) changed()
        }
    }

    suspend fun wipe() {
        mutex.withLock {
            retryCancel?.invoke(); retryCancel = null; generation += 1
            cancelGraceLocked()
            discardActiveClipLocked()
            pendingClip = null
            for (task in prefetches.values) task.result.cancel()
            prefetches.clear()
            locator?.wipe()
            continuedClipStart = null
            current = null; held = emptyList(); why = DeckWhy.EMPTY; sounded = false; silentRun = 0; lastHeard = false; attempts = 0
            systemCause = ""; systemMayResume = false
            journal.wipe(); changed()
        }
        engine.stop(); engine.wipeCache()
    }

    suspend fun release() {
        mutex.withLock {
            retryCancel?.invoke(); retryCancel = null; cancelGraceLocked(); generation += 1
            discardActiveClipLocked()
            pendingClip = null
            for (task in prefetches.values) task.result.cancel()
            prefetches.clear()
            locator?.wipe()
            continuedClipStart = null
            current = null; held = emptyList(); why = DeckWhy.EMPTY; changed()
        }
        engine.stop(); engine.release()
        locator?.close()
    }

    override fun onSounding(generation: Long, itemID: String, position: DeckPosition) {
        scope.launch {
            mutex.withLock {
                val item = current ?: return@withLock
                if (generation != this@DeckController.generation || item.id != itemID || sounded || why != DeckWhy.PLAYING) return@withLock
                sounded = true
                val p = mapPosition(position, item)
                journal.append("sounding", item.id, p.block, p.seconds, p.final, rendered = true)
                changed()
            }
        }
    }

    override fun onEnded(generation: Long, itemID: String) {
        scope.launch { finishFromEngine(generation, itemID, DeckEnd.FINISHED, played = sounded) }
    }

    override fun onFailed(generation: Long, itemID: String, reason: String) {
        scope.launch { finishFromEngine(generation, itemID, DeckEnd.FAILED, reason = reason) }
    }

    override fun onPausedOutsideDeck(generation: Long, itemID: String) {
        scope.launch { holdFromEngine(generation, itemID) }
    }

    override fun onSessionLost() {
        scope.launch { mutex.withLock { cancelGraceLocked() } }
    }

    override fun onSystemPause(generation: Long, itemID: String, routeLost: Boolean, transient: Boolean) {
        scope.launch {
            mutex.withLock {
                val item = current ?: return@withLock
                if (generation != this@DeckController.generation || item.id != itemID) return@withLock
                // A route lost while already paused for an interruption is still a lasting cause:
                // the deck must not resume out loud when the interruption ends.
                if (why != DeckWhy.PLAYING && !(routeLost && why == DeckWhy.PAUSED_SYSTEM)) return@withLock
                why = DeckWhy.PAUSED_SYSTEM; systemCause = if (routeLost) "route" else "interruption"; systemMayResume = !routeLost && transient
                noteLocked("system", command = if (routeLost) "route-lost" else "interruption-began")
                changed()
            }
        }
    }

    private suspend fun finishFromEngine(generation: Long, itemID: String, end: DeckEnd, played: Boolean = false, reason: String = "") {
        if (end == DeckEnd.FINISHED) {
            val handoff = mutex.withLock {
                if (generation != this.generation || current?.id != itemID) return@withLock null
                val active = activeClip?.takeIf { it.itemId == itemID && it.kept } ?: return@withLock null
                val item = current ?: return@withLock null
                val base = active.clip.fingerprint?.start ?: active.clip.start
                activeClip = null
                // Retain the measured clip start in the served episode for Previous after the handoff.
                continuedClipStart = itemID to (base + active.located.offsetSeconds)
                pendingClip = PendingClip(generation, itemID, seekTarget = active.located.clipEndInEpisode)
                locator?.discardLocated(active.located)
                changed()
                Handoff(item, active.clip, active.located.clipEndInEpisode, active.located.resolvedURL ?: active.clip.audioURL)
            }
            if (handoff != null) {
                val urls = listOf(handoff.url, handoff.clip.audioURL).distinct()
                for (url in urls) {
                    val target = mutex.withLock {
                        if (generation != this.generation || current?.id != itemID) return
                        pendingClip?.seekTarget ?: handoff.clipEnd
                    }
                    val ep = handoff.item.copy(url = url, start = 0.0, end = 0.0, seconds = target, clipRecord = "")
                    val ok = try { engine.play(ep, generation) } catch (_: Exception) { false }
                    if (ok) {
                        val paused = mutex.withLock {
                            if (generation != this.generation || current?.id != itemID) {
                                engine.stopIfGeneration(generation)
                                return
                            }
                            val latest = pendingClip?.seekTarget ?: target
                            pendingClip = null
                            current = ep.copy(seconds = latest)
                            if (latest != target) engine.seekTo(latest)
                            changed()
                            why != DeckWhy.PLAYING
                        }
                        if (paused) engine.pause()
                        return
                    }
                    if (generation != this.generation || current?.id != itemID) return
                }
                val finish = mutex.withLock {
                    if (generation != this.generation || current?.id != itemID) false
                    else { endLocked(DeckEnd.FINISHED, played = true); true }
                }
                if (finish) { engine.stopItem(); playOn() }
                return
            }
        }
        val finish = mutex.withLock {
            val item = current ?: return@withLock false
            if (generation != this.generation || item.id != itemID) return@withLock false
            endLocked(end, played = played, reason = reason)
            true
        }
        if (finish) { engine.stopItem(); playOn() }
    }

    private suspend fun holdFromEngine(generation: Long, itemID: String) {
        val item = mutex.withLock {
            val item = current ?: return@withLock null
            if (generation != this@DeckController.generation || item.id != itemID) return@withLock null
            holdLocked(item)
            item
        }
        if (item != null) scheduleRetry(item, generation)
    }

    private suspend fun begin(item: DeckItem, mine: Long): Boolean {
        // No caller-supplied gate (the Android engine): the engine's own audio session and media
        // service are prepared before the first item starts, so playback survives the screen.
        val ready = try { sessionReady?.invoke() ?: engine.prepareSession() } catch (_: Exception) { false }
        if (!ready) {
            val retry = mutex.withLock {
                val current = current ?: return@withLock null
                if (mine != generation || current.id != item.id) return@withLock null
                holdLocked(item)
                item
            }
            if (retry != null) scheduleRetry(retry, mine)
            return false
        }
        val live = mutex.withLock {
            if (mine != generation || current?.id != item.id) return@withLock false
            if (why == DeckWhy.PAUSED_LISTENER || why == DeckWhy.PAUSED_SYSTEM) { attempts += 1; return@withLock false }
            if (why == DeckWhy.HELD_SESSION) noteLocked("system", command = "session-back")
            attempts = 0; why = DeckWhy.PLAYING; changed()
            true
        }
        if (!live) return false
        if (item.kind == "audio" && item.clipRecord.isNotEmpty()) return beginClip(item, mine)
        val ok = try { engine.play(item, mine) } catch (_: Exception) { false }
        if (!ok) finishFromEngine(mine, item.id, DeckEnd.FAILED, reason = "engine-start-failed")
        return ok
    }

    private suspend fun failStart(mine: Long, itemID: String, reason: String): Boolean {
        finishFromEngine(mine, itemID, DeckEnd.FAILED, reason = reason)
        return false
    }

    private suspend fun beginClip(item: DeckItem, mine: Long): Boolean {
        val clip = PodcastClip.parse(item.clipRecord)
        if (clip == null || !clip.isRelocatable) return failStart(mine, item.id, "clip fingerprint unusable")
        val rec = clip.fingerprint!!
        val task = mutex.withLock { prefetchLocked(clip, item.id) }
        // Stop the previous audio before a slow locate: its end must never be taken for this clip.
        try { engine.stopItem() } catch (_: Exception) { }
        val result = try {
            task.result.await()
        } catch (_: CancellationException) {
            return false
        } catch (e: Exception) {
            ClipLocation.Refused("locator error: ${e.message ?: "failed"}")
        }
        var refused: String? = null
        var located: LocatedClip? = null
        var pendingSeekTarget: Double? = null
        val installed = mutex.withLock {
            if (mine != generation || current?.id != item.id) {
                if (result is ClipLocation.Located) locator?.discardLocated(result.clip)
                if (prefetches[clip.clipID]?.result === task.result) prefetches.remove(clip.clipID)
                return@withLock false
            }
            val pending = pendingClip?.takeIf { it.generation == mine && it.itemId == item.id }
            when (result) {
                is ClipLocation.Refused -> {
                    refused = result.why
                    pendingClip = null
                    if (prefetches[clip.clipID]?.result === task.result) prefetches.remove(clip.clipID)
                    discardPrefetchLocked(task)
                    false
                }
                is ClipLocation.Located -> {
                    located = result.clip
                    pendingSeekTarget = pending?.seekTarget
                    val kept = pending?.keepListening == true
                    activeClip = ActiveClip(item.id, clip, result.clip, kept = kept)
                    if (kept) current = current?.takeIf { it.id == item.id }?.copy(clipRecord = "")
                    pendingClip = null
                    if (prefetches[clip.clipID]?.result === task.result) prefetches.remove(clip.clipID)
                    task.located.set(null)
                    noteLocked("system", "clip-located offset_s=${String.format(Locale.ROOT, "%.2f", result.clip.offsetSeconds)}")
                    prunePrefetchedLocked()
                    prefetchHeldLocked()
                    prunePrefetchedLocked()
                    changed()
                    true
                }
            }
        }
        if (refused != null) return failStart(mine, item.id, "clip locate failed: $refused")
        if (!installed) return false
        val loc = located ?: return false
        val baseStart = rec.start
        val seekTarget = pendingSeekTarget
        val clipStart = when {
            seekTarget != null -> if (seekTarget >= baseStart) minOf(loc.seconds, maxOf(0.0, seekTarget - baseStart)) else 0.0
            item.seconds > baseStart -> minOf(maxOf(0.0, loc.seconds - 0.5), item.seconds - baseStart)
            else -> 0.0
        }
        val localItem = item.copy(url = loc.file.toURI().toString(), start = 0.0, end = 0.0, seconds = clipStart, clipRecord = "")
        val ok = try { engine.play(localItem, mine) } catch (_: Exception) { false }
        if (!ok) {
            mutex.withLock {
                if (activeClip?.itemId == item.id) { activeClip = null; locator?.discardLocated(loc) }
                if (prefetches[clip.clipID]?.result === task.result) prefetches.remove(clip.clipID)?.result?.cancel()
            }
            return failStart(mine, item.id, "the engine could not start it")
        }
        // A pause asked while the clip was locating wins over the start: prepared but silent.
        val pauseNow = mutex.withLock { mine != generation || current?.id != item.id || why != DeckWhy.PLAYING }
        if (pauseNow) { try { engine.pause() } catch (_: Exception) { } }
        return true
    }

    /** The activity is back: a held start is tried at once, with the retry delays begun again. */
    suspend fun foregrounded() {
        val (item, mine) = mutex.withLock {
            val item = current
            if (why != DeckWhy.HELD_SESSION || item == null) return
            retryCancel?.invoke(); retryCancel = null; attempts = 0
            item to generation
        }
        begin(item, mine)
    }

    /** Leaving the foreground only drops a retry that cannot succeed. It never touches playback or a live session. */
    suspend fun backgrounded() {
        mutex.withLock {
            if (why != DeckWhy.HELD_SESSION) return@withLock
            retryCancel?.invoke(); retryCancel = null
            logLocked("session-retry-paused-bg")
        }
    }

    private fun holdLocked(item: DeckItem) {
        if (why == DeckWhy.PAUSED_LISTENER || why == DeckWhy.PAUSED_SYSTEM) { attempts += 1; return }
        if (why != DeckWhy.HELD_SESSION) noteLocked("system", command = "session-held")
        why = DeckWhy.HELD_SESSION; attempts += 1; changed()
        logLocked("session-held")
    }

    private fun scheduleRetry(item: DeckItem, mine: Long) {
        retryCancel?.invoke(); retryCancel = null
        // With no visible activity, do not run a background retry loop (whether service or focus was refused): wait for the foreground.
        if (!isForeground()) { logLocked("session-held-bg-wait"); return }
        val delay = retryDelays[minOf(attempts - 1, retryDelays.lastIndex)]
        retryCancel = scheduler.schedule(delay) {
            retryCancel = null
            scope.launch {
                val retry = mutex.withLock {
                    if (mine != generation || current?.id != item.id || why != DeckWhy.HELD_SESSION) null else item
                }
                if (retry == null) return@launch
                if (!isForeground()) { log("session-retry-paused-bg item=${retry.id}"); return@launch }
                begin(retry, mine)
            }
        }
    }

    private suspend fun playOn() {
        var release = false
        val next = mutex.withLock {
            if (current != null) return@withLock null
            if (silentRun >= 2) {
                cancelGraceLocked(); why = DeckWhy.STOPPED; changed(); release = true
                logLocked("session-end silent-run")
                return@withLock null
            }
            while (held.isNotEmpty()) {
                val item = held.first(); held = held.drop(1)
                if (item.requiresPreviousHeard && !lastHeard) { changed(); continue }
                cancelGraceLocked()
                changed()
                return@withLock item
            }
            val stopped = why == DeckWhy.STOPPED
            if (stopped) {
                cancelGraceLocked()
                why = DeckWhy.EMPTY; changed()
                release = true
            } else if (sessionGraceCancel == null) {
                noteLocked("system", command = "held-dry"); logLocked("held-dry")
                why = DeckWhy.EMPTY; changed()
                scheduleGraceLocked()
            }
            null
        }
        if (release) engine.releaseSession()
        if (next != null) {
            val mine = mutex.withLock { startLocked(next) }
            begin(next, mine)
        }
    }

    private fun scheduleGraceLocked() {
        if (sessionGraceCancel != null || sessionGraceMs <= 0 || !engine.hasLiveSession()) return
        sessionGraceCancel = scheduler.schedule(sessionGraceMs) {
            sessionGraceCancel = null
            scope.launch {
                val dry = mutex.withLock { current == null && held.isEmpty() && why == DeckWhy.EMPTY && engine.hasLiveSession() }
                if (dry) { engine.releaseSession(); log("session-grace-released") }
            }
        }
    }

    private fun cancelGraceLocked() { sessionGraceCancel?.invoke(); sessionGraceCancel = null }

    /** One line for logcat: ids and states only, never titles, text or addresses. */
    private fun logLocked(event: String) {
        log("$event item=${current?.id ?: ""} kind=${current?.kind ?: ""} why=${why.wire} held=${held.size}")
    }

    private fun startLocked(item: DeckItem): Long {
        cancelGraceLocked()
        generation += 1
        current = item; sounded = false; why = DeckWhy.PLAYING; attempts = 0; systemCause = ""; systemMayResume = false
        pendingClip = if (item.kind == "audio" && item.clipRecord.isNotEmpty()) PendingClip(generation, item.id) else null
        journal.append("started", item.id, item.block, item.seconds)
        prefetchHeldLocked()
        prunePrefetchedLocked()
        changed()
        logLocked("started")
        return generation
    }

    private fun endLocked(end: DeckEnd, played: Boolean = false, reason: String = "") {
        val item = current ?: return
        val p = currentPosition()
        val rendered = sounded || played
        val actual = if (end == DeckEnd.FINISHED && !rendered) DeckEnd.FAILED else end
        val fixedReason = if (actual == DeckEnd.FAILED && reason.isEmpty()) "ended with no sound rendered" else reason
        journal.append("ended", item.id, p.block, p.seconds, p.final, rendered, actual.wire, reason = fixedReason)
        log("ended item=${item.id} kind=${item.kind} end=${actual.wire} reason=$fixedReason held=${held.size}")
        cleanupItemClipsLocked(item)
        pendingClip = null
        current = null; sounded = false; attempts = 0; generation += 1
        retryCancel?.invoke(); retryCancel = null
        lastHeard = actual == DeckEnd.FINISHED && rendered
        silentRun = if (rendered) 0 else silentRun + 1
        if (why != DeckWhy.STOPPED) why = DeckWhy.EMPTY
        prunePrefetchedLocked()
        changed()
    }

    private fun noteLocked(type: String, command: String) {
        val p = if (current == null) DeckPosition() else currentPosition()
        journal.append(type, current?.id ?: "", p.block, p.seconds, command = command)
    }

    private fun changed() { revisionValue += 1; onChange?.invoke() }
}
