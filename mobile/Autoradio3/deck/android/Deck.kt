package exact.local.autoradio_deck

// Native Android voice and background playback boundary.
// Owns MediaPlayer, TextToSpeech file synthesis, AudioFocusRequest, MediaSession,
// noisy-route handling and foreground DeckService so Autoradio advances across
// story boundaries while backgrounded or locked and answers system controls.
// All editorial selection, queue order, Paper/Reader state and UI stay in Exact.
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.media.AudioAttributes
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.media.MediaMetadata
import android.media.MediaPlayer
import android.media.session.MediaSession
import android.media.session.PlaybackState
import android.os.Handler
import android.os.Looper
import android.speech.tts.TextToSpeech
import android.speech.tts.UtteranceProgressListener
import android.util.Log
import exact.android.ExactModuleContext
import java.io.File
import java.util.Locale
import java.util.UUID
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.Future
import kotlin.coroutines.Continuation
import kotlin.coroutines.resume
import kotlin.coroutines.suspendCoroutine

private fun ExactModuleContext.deck() = service(DeckEngine::class.java) { DeckEngine() }

suspend fun deckPlay(
    context: ExactModuleContext,
    item: DeckItem,
    queue: List<DeckItem>,
    rate: Double,
    ticket: Double,
): DeckSnapshot {
    val engine = context.deck()
    val app = context.androidContext?.applicationContext
    return suspendCoroutine { reply ->
        engine.main.post {
            reply.resume(engine.play(app, item, queue, rate, ticket))
        }
    }
}

suspend fun deckSyncQueue(
    context: ExactModuleContext,
    queue: List<DeckItem>,
): DeckSnapshot {
    val engine = context.deck()
    val app = context.androidContext?.applicationContext
    return suspendCoroutine { reply ->
        engine.main.post {
            reply.resume(engine.syncQueue(app, queue))
        }
    }
}

suspend fun deckAct(
    context: ExactModuleContext,
    op: String,
    value: Double,
): DeckSnapshot {
    val engine = context.deck()
    val app = context.androidContext?.applicationContext
    return suspendCoroutine { reply ->
        engine.main.post {
            reply.resume(engine.act(app, op, value))
        }
    }
}

suspend fun deckWipe(context: ExactModuleContext): DeckSnapshot {
    val engine = context.deck()
    return suspendCoroutine { reply ->
        engine.main.post {
            reply.resume(engine.wipe())
        }
    }
}

suspend fun deckSample(
    context: ExactModuleContext,
    text: String,
    voice: String,
    rate: Double,
): DeckAck {
    val engine = context.deck()
    val app = context.androidContext?.applicationContext
    return suspendCoroutine { reply ->
        engine.main.post {
            engine.playSample(app, text, voice, rate)
            reply.resume(DeckAck(ok = true))
        }
    }
}

suspend fun deckStopSample(context: ExactModuleContext): DeckAck {
    val engine = context.deck()
    return suspendCoroutine { reply ->
        engine.main.post {
            engine.stopSample()
            reply.resume(DeckAck(ok = true))
        }
    }
}

suspend fun deckObserve(
    context: ExactModuleContext,
    emit: suspend (DeckSnapshot) -> Unit,
): DeckSnapshot {
    val engine = context.deck()
    val sub = DeckSubscription()
    context.onStop { engine.main.post { engine.removeSubscriber(sub) } }
    var last: DeckSnapshot? = null
    while (true) {
        val previous = last
        last = suspendCoroutine<DeckSnapshot?> { next ->
            engine.main.post { engine.readSubscriber(sub, previous, next) }
        } ?: return last ?: engine.currentSnapshot()
        emit(last)
    }
}

private class DeckSubscription {
    var closed = false
    var waiting: Continuation<DeckSnapshot?>? = null
}

private data class ReadyMedia(
    val id: String,
    val kind: String,
    val key: String,
    val voice: String,
    val file: File,
    val chunkCount: Int = 1,
    val duration: Double = 0.0,
)

private data class SynthJob(
    val utteranceId: String,
    val itemId: String,
    val text: String,
    val voice: String,
    val file: File,
    val isPrefetch: Boolean,
    val gen: Long,
)

private class DeckEngine : UtteranceProgressListener(), AutoCloseable {
    val main = Handler(Looper.getMainLooper())
    private var appContext: Context? = null
    @Volatile private var closed = false

    private var state = "idle"
    private var current: DeckItem? = null
    private val upcoming = ArrayDeque<DeckItem>()
    private var elapsed = 0.0
    private var duration = 0.0
    private var rate = 1.0
    private var seq = 0.0
    private var ticket = 0.0
    private val endedIds = ArrayDeque<String>()
    private var error = ""

    @Volatile private var generation = 0L
    private var userPaused = true
    private var interrupted = false

    private var player: MediaPlayer? = null
    private var prepared = false
    private var currentFile: File? = null
    private var pendingSeekMs = 0

    private var isStreamingSpeech = false
    private val readyChunks = ArrayList<Pair<File, Double>>()
    private var currentChunkIndex = 0
    private var totalChunksExpected = 0
    private var estimatedTotalDuration = 0.0
    private var synthesisComplete = false
    private var waitingForNextChunk = false
    private var streamFinishedWhilePaused = false
    private var pendingSeekTarget: Double? = null
    private var nextPlayer: MediaPlayer? = null
    private var nextPlayerPrepared = false
    private var nextPlayerChunkIndex = -1
    private val streamDemandLock = Object()
    private var streamDemandSynthesizedSec = 0.0
    private var streamDemandAnchorSec = 0.0
    private var streamDemandReadyCount = 0
    private var streamDemandCurrentIdx = 0
    private var streamDemandPaused = false
    private var streamDemandHasSeek = false
    private var streamDemandWaiting = false
    private var streamDemandSleeping = false

    private var session: MediaSession? = null
    private var focusRequest: AudioFocusRequest? = null
    private var serviceStarted = false
    private var noisyRegistered = false

    private var tts: TextToSpeech? = null
    private var ttsReady = false
    private var ttsInitializing = false
    private var activeSynth: SynthJob? = null
    private var queuedPrefetch: SynthJob? = null
    private var synthRunning: String? = null
    private var prefetched: ReadyMedia? = null
    private val workExecutor: ExecutorService = Executors.newCachedThreadPool { r ->
        Thread(r, "choir-deck-work").apply { isDaemon = true }
    }
    private var activeWorkJob: Future<*>? = null
    private var prefetchWorkJob: Future<*>? = null
    private var prefetchTargetId: String? = null
    private var prefetchGeneration: Long = 0L
    private var sampleWorkJob: Future<*>? = null
    private var samplePlayer: MediaPlayer? = null
    private var sampleFile: File? = null
    private var sampleGeneration: Long = 0L
    private var mesmEngine: MesmDeckSynthesizer? = null
    private var clipLocator: ClipLocator? = null

    private val subscribers = mutableSetOf<DeckSubscription>()
    private var lastSnapshot = buildSnapshot()

    private val noisyReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            if (intent?.action == AudioManager.ACTION_AUDIO_BECOMING_NOISY) {
                main.post {
                    stopSample()
                    if (state == "playing" || state == "starting") {
                        pauseByUser()
                    }
                }
            }
        }
    }

    private val ticker = object : Runnable {
        override fun run() {
            if (closed || state != "playing") return
            val p = player
            if (p != null && prepared) {
                runCatching {
                    val pos = p.currentPosition / 1000.0
                    if (isStreamingSpeech) {
                        if (pos.isFinite() && pos >= 0) {
                            elapsed = cumulativeStreamPrefix(currentChunkIndex) + pos
                        }
                        syncStreamDemandState()
                        if (synthesisComplete && (duration - elapsed) <= 20.0) {
                            maybePrefetchNext()
                        }
                    } else {
                        val dur = p.duration / 1000.0
                        if (pos.isFinite() && pos >= 0) elapsed = pos
                        if (dur.isFinite() && dur > 0) duration = dur
                    }
                }
                emit()
            }
            main.postDelayed(this, 500L)
        }
    }

    fun currentSnapshot(): DeckSnapshot = lastSnapshot

    fun readSubscriber(
        sub: DeckSubscription,
        last: DeckSnapshot?,
        next: Continuation<DeckSnapshot?>,
    ) {
        if (closed || sub.closed) {
            next.resume(null)
            return
        }
        subscribers.add(sub)
        if (last === lastSnapshot) sub.waiting = next else next.resume(lastSnapshot)
    }

    fun removeSubscriber(sub: DeckSubscription) {
        subscribers.remove(sub)
        sub.closed = true
        sub.waiting?.resume(null)
        sub.waiting = null
    }

    fun play(
        app: Context?,
        item: DeckItem,
        queue: List<DeckItem>,
        nextRate: Double,
        nextTicket: Double,
    ): DeckSnapshot {
        if (app != null) appContext = app
        stopSample()
        rate = clampRate(nextRate)
        ticket = nextTicket
        upcoming.clear()
        upcoming.addAll(queue)
        endedIds.clear()
        userPaused = false
        interrupted = false
        startItem(item, preserveEnded = false)
        return lastSnapshot
    }

    fun syncQueue(app: Context?, queue: List<DeckItem>): DeckSnapshot {
        if (app != null) appContext = app
        upcoming.clear()
        upcoming.addAll(queue)
        val first = upcoming.firstOrNull()
        val firstId = first?.id
        val firstKey = if (first?.kind == "clip") first.clipRecord else first?.text?.trim().orEmpty()
        if ((prefetched != null && (prefetched?.id != firstId || (prefetched?.kind == "speech" && prefetched?.key != firstKey))) ||
            (prefetchWorkJob != null && prefetchTargetId != firstId) ||
            (queuedPrefetch != null && queuedPrefetch?.itemId != firstId)
        ) {
            discardPrefetch()
        }
        if (state == "playing" && (!isStreamingSpeech || (synthesisComplete && (duration - elapsed) <= 20.0))) {
            maybePrefetchNext()
        }
        publishSession(startService = false)
        return lastSnapshot
    }

    fun act(app: Context?, op: String, value: Double): DeckSnapshot {
        if (app != null) appContext = app
        when (op) {
            "pause" -> pauseByUser()
            "resume" -> resumeByUser()
            "seek" -> seek(value)
            "rate" -> setRate(value)
            "next" -> advanceToNext(recordCurrentEnded = state == "playing" || elapsed > 0.25)
            "finish" -> finishCurrent()
            "stop" -> stopAll()
        }
        return lastSnapshot
    }

    fun wipe(): DeckSnapshot {
        stopAll()
        runCatching { clipLocator?.wipe() }
        return lastSnapshot
    }

    private fun buildSnapshot(): DeckSnapshot = DeckSnapshot(
        state = state,
        itemId = current?.id.orEmpty(),
        elapsed = elapsed,
        duration = duration,
        rate = rate,
        seq = seq,
        ticket = ticket,
        endedIds = endedIds.toList(),
        error = error,
    )

    private fun emit() {
        seq += 1.0
        val snap = buildSnapshot()
        lastSnapshot = snap
        for (sub in subscribers) {
            val next = sub.waiting ?: continue
            sub.waiting = null
            next.resume(snap)
        }
        publishSession(startService = false)
    }

    private fun clampRate(v: Double): Double =
        if (v.isFinite() && v > 0.0) v.coerceIn(0.5, 3.0) else 1.0

    private fun ensureSessionAndFocus(): Boolean {
        val app = appContext ?: return false
        if (session == null) {
            val media = MediaSession(app, "AutoradioDeck")
            media.setCallback(object : MediaSession.Callback() {
                override fun onPlay() {
                    main.post { resumeByUser() }
                }

                override fun onPause() {
                    main.post { pauseByUser() }
                }

                override fun onSkipToNext() {
                    main.post { advanceToNext(recordCurrentEnded = true) }
                }

                override fun onStop() {
                    main.post { stopAll() }
                }

                override fun onSeekTo(pos: Long) {
                    main.post { seek(pos / 1000.0) }
                }
            })
            session = media
        }
        if (focusRequest == null) {
            val audioManager = app.getSystemService(AudioManager::class.java)
            val req = AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
                .setAudioAttributes(
                    AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_MEDIA)
                        .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                        .build()
                )
                .setOnAudioFocusChangeListener { change ->
                    main.post { handleFocusChange(change) }
                }
                .build()
            if (audioManager.requestAudioFocus(req) != AudioManager.AUDIOFOCUS_REQUEST_GRANTED) {
                return false
            }
            focusRequest = req
        }
        if (!noisyRegistered) {
            runCatching {
                app.registerReceiver(noisyReceiver, IntentFilter(AudioManager.ACTION_AUDIO_BECOMING_NOISY))
                noisyRegistered = true
            }
        }
        return true
    }

    private fun handleFocusChange(change: Int) {
        when (change) {
            AudioManager.AUDIOFOCUS_LOSS -> {
                stopSample()
                abandonFocusOnly()
                if (state == "playing" || state == "starting") {
                    pauseByUser()
                }
            }
            AudioManager.AUDIOFOCUS_LOSS_TRANSIENT -> {
                stopSample()
                if (state == "playing" || state == "starting") {
                    interrupted = true
                    pausePlayerOnly()
                    syncStreamDemandState()
                    state = "paused"
                    emit()
                }
            }
            AudioManager.AUDIOFOCUS_GAIN -> {
                if (interrupted && !userPaused) {
                    interrupted = false
                    syncStreamDemandState()
                    if (current != null) {
                        resumeByUser()
                    }
                } else {
                    interrupted = false
                    syncStreamDemandState()
                }
            }
        }
    }

    private fun abandonFocusOnly() {
        val app = appContext ?: return
        val req = focusRequest ?: return
        focusRequest = null
        runCatching {
            app.getSystemService(AudioManager::class.java).abandonAudioFocusRequest(req)
        }
    }

    private fun releaseSessionAndFocus() {
        abandonFocusOnly()
        val app = appContext
        if (noisyRegistered && app != null) {
            runCatching { app.unregisterReceiver(noisyReceiver) }
            noisyRegistered = false
        }
        serviceStarted = false
        session?.isActive = false
        session?.release()
        session = null
    }

    private fun publishSession(startService: Boolean) {
        val app = appContext ?: return
        val media = session ?: return
        val item = current
        if (item == null || state == "idle") return

        val title = item.title.ifEmpty { "Autoradio" }
        val artist = item.artist.ifEmpty { "Choir" }
        val durMs = if (duration > 0) (duration * 1000.0).toLong() else -1L
        media.setMetadata(
            MediaMetadata.Builder()
                .putString(MediaMetadata.METADATA_KEY_TITLE, title)
                .putString(MediaMetadata.METADATA_KEY_ARTIST, artist)
                .putString(MediaMetadata.METADATA_KEY_ALBUM, "Choir")
                .putLong(MediaMetadata.METADATA_KEY_DURATION, durMs)
                .build()
        )
        val pbState = when (state) {
            "playing" -> PlaybackState.STATE_PLAYING
            "starting" -> PlaybackState.STATE_BUFFERING
            "paused" -> PlaybackState.STATE_PAUSED
            "finished", "idle" -> PlaybackState.STATE_STOPPED
            "failed" -> PlaybackState.STATE_ERROR
            else -> PlaybackState.STATE_NONE
        }
        var actions = PlaybackState.ACTION_PLAY or
            PlaybackState.ACTION_PAUSE or
            PlaybackState.ACTION_PLAY_PAUSE or
            PlaybackState.ACTION_STOP
        if (upcoming.isNotEmpty()) {
            actions = actions or PlaybackState.ACTION_SKIP_TO_NEXT
        }
        if (duration > 0) {
            actions = actions or PlaybackState.ACTION_SEEK_TO
        }
        media.setPlaybackState(
            PlaybackState.Builder()
                .setActions(actions)
                .setState(
                    pbState,
                    (elapsed * 1000.0).toLong(),
                    if (state == "playing") rate.toFloat() else 0f,
                )
                .build()
        )
        if ((startService || state == "playing" || state == "starting") && !serviceStarted) {
            media.isActive = true
            serviceStarted = true
            runCatching {
                app.startForegroundService(
                    Intent(app, DeckService::class.java).putExtra(DeckService.EXTRA_TOKEN, media.sessionToken)
                )
            }.onFailure {
                serviceStarted = false
            }
        }
    }

    private fun startItem(item: DeckItem, preserveEnded: Boolean) {
        stopSample()
        cancelInflightPrefetch()
        generation += 1L
        val gen = generation
        stopTicker()
        teardownPlayerOnly()
        cancelActiveSynth()
        if (!preserveEnded) endedIds.clear()

        current = item
        elapsed = item.start.coerceAtLeast(0.0)
        duration = if (item.end > item.start) item.end - item.start else 0.0
        error = ""
        state = "starting"

        if (!ensureSessionAndFocus()) {
            failCurrent(gen, "Audio focus unavailable.")
            return
        }
        emit()
        publishSession(startService = true)

        if (item.kind == "audio") {
            val url = item.url.trim()
            if (!url.startsWith("https://")) {
                failCurrent(gen, "Audio is unavailable for this story.")
                return
            }
            preparePlayer(url = url, file = null, startSec = item.start.coerceAtLeast(0.0), gen = gen)
            return
        }

        if (item.kind == "clip") {
            val clip = PodcastClip.parseRecord(item.clipRecord)
            if (clip == null || !clip.isRelocatable) {
                failCurrent(gen, "No verifiable excerpt.")
                return
            }
            val ready = prefetched
            if (ready != null && ready.id == item.id && ready.kind == "clip" && ready.key == item.clipRecord && ready.file.isFile && ready.file.length() > 44) {
                prefetched = null
                preparePlayer(url = null, file = ready.file, startSec = 0.0, gen = gen)
                return
            }
            val locator = ensureClipLocator()
            if (locator == null) {
                failCurrent(gen, "Unable to allocate clip cache.")
                return
            }
            activeWorkJob = workExecutor.submit {
                val loc = try {
                    locator.locate(clip)
                } catch (_: InterruptedException) {
                    return@submit
                } catch (_: Exception) {
                    ClipLocation.Refused("Could not load this excerpt.")
                }
                main.post {
                    if (generation != gen || closed) return@post
                    activeWorkJob = null
                    when (loc) {
                        is ClipLocation.Located -> {
                            val owned = copyToOwnedFile(loc.clip.file)
                            if (owned != null) {
                                preparePlayer(url = null, file = owned, startSec = 0.0, gen = gen)
                            } else {
                                failCurrent(gen, "Could not load this excerpt.")
                            }
                        }
                        is ClipLocation.Refused -> {
                            failCurrent(gen, "Could not verify this excerpt.")
                        }
                    }
                }
            }
            return
        }

        val spoken = item.text.trim()
        if (spoken.isEmpty()) {
            failCurrent(gen, "No spoken summary is available for this story.")
            return
        }

        val ready = prefetched
        if (ready != null && ready.id == item.id && ready.kind == "speech" && ready.key == spoken && ready.voice == item.voice && ready.file.isFile && ready.file.length() > 44) {
            prefetched = null
            val mesm = ensureMesm()
            if (ready.chunkCount <= 1 || mesm == null || !mesm.isAvailable()) {
                preparePlayer(url = null, file = ready.file, startSec = item.start.coerceAtLeast(0.0), gen = gen)
                return
            }
            startStreamingSpeech(
                mesm = mesm,
                itemId = item.id,
                spoken = spoken,
                voice = item.voice,
                gen = gen,
                prefetchedChunk0 = Triple(ready.file, ready.duration, ready.chunkCount),
            )
            return
        }

        val mesm = ensureMesm()
        if (mesm != null && mesm.isAvailable()) {
            startStreamingSpeech(
                mesm = mesm,
                itemId = item.id,
                spoken = spoken,
                voice = item.voice,
                gen = gen,
                prefetchedChunk0 = null,
            )
            return
        }

        requestSpeech(itemId = item.id, text = spoken, voice = item.voice, isPrefetch = false, gen = gen)
    }

    private fun cumulativeStreamPrefix(chunkIdx: Int): Double {
        if (chunkIdx <= 0) return 0.0
        val limit = chunkIdx.coerceAtMost(readyChunks.size)
        var sum = 0.0
        for (i in 0 until limit) sum += readyChunks[i].second
        return sum
    }

    private fun updateStreamingDuration() {
        val known = readyChunks.sumOf { it.second }
        if (synthesisComplete) {
            duration = known
            return
        }
        val remaining = (totalChunksExpected - readyChunks.size).coerceAtLeast(0)
        if (remaining == 0) {
            duration = maxOf(known, estimatedTotalDuration)
            return
        }
        val avg = if (readyChunks.isEmpty()) 6.0 else known / readyChunks.size.toDouble()
        val estRem = maxOf(remaining.toDouble() * avg, estimatedTotalDuration - known)
        duration = known + estRem.coerceAtLeast(0.0)
    }

    private fun releaseNextStreamPlayer() {
        runCatching { player?.setNextMediaPlayer(null) }
        val np = nextPlayer
        nextPlayer = null
        nextPlayerPrepared = false
        nextPlayerChunkIndex = -1
        if (np != null) {
            runCatching { np.setOnPreparedListener(null) }
            runCatching { np.setOnCompletionListener(null) }
            runCatching { np.setOnErrorListener(null) }
            runCatching { np.release() }
        }
    }

    private fun releaseActiveStreamPlayersKeepFiles() {
        stopTicker()
        releaseNextStreamPlayer()
        prepared = false
        val p = player
        player = null
        if (p != null) {
            runCatching { p.setOnPreparedListener(null) }
            runCatching { p.setOnCompletionListener(null) }
            runCatching { p.setOnErrorListener(null) }
            runCatching { p.stop() }
            runCatching { p.release() }
        }
    }

    private fun startStreamingSpeech(
        mesm: MesmDeckSynthesizer,
        itemId: String,
        spoken: String,
        voice: String,
        gen: Long,
        prefetchedChunk0: Triple<File, Double, Int>?,
    ) {
        val chunks = MesmDeckSynthesizer.chunkSentences(spoken)
        val estTotal = MesmDeckSynthesizer.estimateSpeechSeconds(spoken)
        isStreamingSpeech = true
        readyChunks.clear()
        currentChunkIndex = 0
        totalChunksExpected = maxOf(1, prefetchedChunk0?.third ?: chunks.size)
        estimatedTotalDuration = estTotal
        duration = estTotal
        synthesisComplete = false
        waitingForNextChunk = false
        streamFinishedWhilePaused = false
        pendingSeekTarget = null

        val startChunk: Int
        if (prefetchedChunk0 != null) {
            startChunk = 1
            onStreamChunkReady(
                gen = gen,
                totalChunks = maxOf(prefetchedChunk0.third, chunks.size),
                file = prefetchedChunk0.first,
                chunkDuration = prefetchedChunk0.second,
            )
        } else {
            startChunk = 0
        }
        syncStreamDemandState()

        val t0 = System.currentTimeMillis()
        activeWorkJob = workExecutor.submit {
            try {
                mesm.synthesizeStreaming(
                    itemId = itemId,
                    text = spoken,
                    voice = voice,
                    rate = 1.0,
                    startChunk = startChunk,
                    isCancelled = { closed || generation != gen || Thread.currentThread().isInterrupted },
                    waitForDemand = { waitForStreamDemand(gen) },
                ) { chunkIdx, total, file, seconds ->
                    if (chunkIdx == 0) {
                        Log.i("AutoradioDeck", "mesm stream chunk0 voice=$voice bytes=${file.length()} ms=${System.currentTimeMillis() - t0}")
                    }
                    main.post {
                        onStreamChunkReady(gen = gen, totalChunks = total, file = file, chunkDuration = seconds)
                    }
                }
                main.post { onStreamSynthesisFinished(gen) }
            } catch (_: InterruptedException) {
                return@submit
            } catch (e: Exception) {
                Log.e("AutoradioDeck", "mesm stream failed voice=$voice", e)
                main.post { onStreamSynthesisError(gen) }
            }
        }
    }

    private fun syncStreamDemandState() {
        val synthesized = readyChunks.sumOf { it.second }
        val seekTarget = pendingSeekTarget
        val anchor = seekTarget ?: elapsed
        synchronized(streamDemandLock) {
            streamDemandSynthesizedSec = synthesized
            streamDemandAnchorSec = anchor
            streamDemandReadyCount = readyChunks.size
            streamDemandCurrentIdx = currentChunkIndex
            streamDemandPaused = userPaused || interrupted
            streamDemandHasSeek = seekTarget != null
            streamDemandWaiting = waitingForNextChunk
            streamDemandLock.notifyAll()
        }
    }

    private fun waitForStreamDemand(gen: Long): Boolean {
        synchronized(streamDemandLock) {
            while (!closed && generation == gen && !Thread.currentThread().isInterrupted) {
                val ahead = streamDemandSynthesizedSec - streamDemandAnchorSec
                val chunksAhead = streamDemandReadyCount - streamDemandCurrentIdx
                val needMore = when {
                    streamDemandPaused -> if (streamDemandHasSeek) {
                        ahead < 6.0
                    } else {
                        streamDemandReadyCount == 0 || chunksAhead < 1 || ahead < 2.0
                    }
                    streamDemandWaiting || streamDemandHasSeek -> {
                        streamDemandSleeping = false
                        ahead < 24.0 || chunksAhead < 2
                    }
                    streamDemandSleeping -> {
                        if (ahead < 14.0 || chunksAhead < 2) {
                            streamDemandSleeping = false
                            true
                        } else {
                            false
                        }
                    }
                    ahead >= 24.0 && chunksAhead >= 2 -> {
                        streamDemandSleeping = true
                        false
                    }
                    else -> true
                }
                if (needMore) return true
                try {
                    streamDemandLock.wait()
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                    return false
                }
            }
            return false
        }
    }

    private fun seekIntoSynthesizedStream(clamped: Double, gen: Long) {
        if (readyChunks.isEmpty()) return
        var acc = 0.0
        var targetIdx = 0
        for (i in readyChunks.indices) {
            val d = readyChunks[i].second
            if (clamped < acc + d || i == readyChunks.lastIndex) {
                targetIdx = i
                break
            }
            acc += d
        }
        val offsetMs = ((clamped - acc).coerceAtLeast(0.0) * 1000.0).toInt()
        elapsed = clamped
        val p = player
        if (targetIdx == currentChunkIndex && p != null && prepared && !waitingForNextChunk) {
            runCatching { p.seekTo(offsetMs) }
        } else {
            waitingForNextChunk = false
            startStreamChunkPlayer(chunkIndex = targetIdx, offsetMs = offsetMs, gen = gen)
        }
    }

    private fun onStreamChunkReady(gen: Long, totalChunks: Int, file: File, chunkDuration: Double) {
        if (generation != gen || closed || !isStreamingSpeech) {
            file.delete()
            return
        }
        readyChunks.add(Pair(file, chunkDuration.coerceAtLeast(0.05)))
        totalChunksExpected = maxOf(totalChunksExpected, totalChunks)
        updateStreamingDuration()
        syncStreamDemandState()

        val seekTarget = pendingSeekTarget
        if (seekTarget != null) {
            val synthesized = readyChunks.sumOf { it.second }
            if (synthesized <= seekTarget) {
                waitingForNextChunk = true
                elapsed = seekTarget
                emit()
                return
            }
            pendingSeekTarget = null
            waitingForNextChunk = false
            seekIntoSynthesizedStream(seekTarget, gen)
            syncStreamDemandState()
            emit()
            return
        }

        if (player == null && !waitingForNextChunk) {
            startStreamChunkPlayer(chunkIndex = 0, offsetMs = 0, gen = gen)
        } else if (waitingForNextChunk && currentChunkIndex < readyChunks.size) {
            waitingForNextChunk = false
            startStreamChunkPlayer(chunkIndex = currentChunkIndex, offsetMs = 0, gen = gen)
        } else if (prepared && nextPlayer == null && currentChunkIndex + 1 < readyChunks.size) {
            prepareNextStreamPlayer(gen)
        }
        emit()
    }

    private fun startStreamChunkPlayer(chunkIndex: Int, offsetMs: Int, gen: Long) {
        if (generation != gen || closed || !isStreamingSpeech || chunkIndex !in readyChunks.indices) return
        releaseActiveStreamPlayersKeepFiles()
        currentChunkIndex = chunkIndex
        pendingSeekMs = offsetMs.coerceAtLeast(0)
        val file = readyChunks[chunkIndex].first
        val mp = MediaPlayer()
        player = mp
        prepared = false
        try {
            mp.setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                    .build()
            )
            mp.setDataSource(file.absolutePath)
            mp.setOnPreparedListener { readyPlayer ->
                main.post {
                    if (generation != gen || player !== readyPlayer || closed || !isStreamingSpeech) return@post
                    prepared = true
                    if (pendingSeekMs > 0) {
                        runCatching { readyPlayer.seekTo(pendingSeekMs) }
                        pendingSeekMs = 0
                    }
                    if (userPaused || interrupted) {
                        state = "paused"
                        emit()
                    } else {
                        if (!ensureSessionAndFocus()) {
                            state = "paused"
                            emit()
                            return@post
                        }
                        runCatching {
                            readyPlayer.start()
                            applyRateIfPlaying(readyPlayer)
                        }.onFailure {
                            failCurrent(gen, "Audio playback failed.")
                            return@post
                        }
                        state = "playing"
                        emit()
                        publishSession(startService = true)
                        startTicker()
                        prepareNextStreamPlayer(gen)
                    }
                }
            }
            mp.setOnCompletionListener { donePlayer ->
                main.post {
                    if (generation != gen || player !== donePlayer || closed || !isStreamingSpeech) return@post
                    handleStreamChunkCompleted(gen)
                }
            }
            mp.setOnErrorListener { failedPlayer, _, _ ->
                main.post {
                    if (generation != gen || player !== failedPlayer || closed) return@post
                    failCurrent(gen, "Audio is unavailable for this story.")
                }
                true
            }
            mp.prepareAsync()
        } catch (_: Exception) {
            failCurrent(gen, "Audio is unavailable for this story.")
        }
    }

    private fun prepareNextStreamPlayer(gen: Long) {
        if (generation != gen || closed || !isStreamingSpeech) return
        val nextIdx = currentChunkIndex + 1
        if (nextIdx !in readyChunks.indices) return
        if (nextPlayer != null && nextPlayerChunkIndex == nextIdx) return
        releaseNextStreamPlayer()
        val file = readyChunks[nextIdx].first
        val np = MediaPlayer()
        nextPlayer = np
        nextPlayerPrepared = false
        nextPlayerChunkIndex = nextIdx
        try {
            np.setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                    .build()
            )
            np.setDataSource(file.absolutePath)
            np.setOnPreparedListener { readyNext ->
                main.post {
                    if (generation != gen || nextPlayer !== readyNext || closed || !isStreamingSpeech) {
                        runCatching { readyNext.release() }
                        return@post
                    }
                    nextPlayerPrepared = true
                    val active = player
                    if (active != null && prepared) {
                        runCatching { active.setNextMediaPlayer(readyNext) }
                    }
                }
            }
            np.setOnCompletionListener { donePlayer ->
                main.post {
                    if (generation != gen || player !== donePlayer || closed || !isStreamingSpeech) return@post
                    handleStreamChunkCompleted(gen)
                }
            }
            np.setOnErrorListener { failedPlayer, _, _ ->
                main.post {
                    if (generation != gen || closed) return@post
                    if (nextPlayer === failedPlayer) {
                        releaseNextStreamPlayer()
                    } else if (player === failedPlayer) {
                        failCurrent(gen, "Audio playback failed.")
                    }
                }
                true
            }
            np.prepareAsync()
        } catch (_: Exception) {
            releaseNextStreamPlayer()
        }
    }

    private fun handleStreamChunkCompleted(gen: Long) {
        if (generation != gen || closed || !isStreamingSpeech || userPaused) return
        val nextIdx = currentChunkIndex + 1
        val chained = nextPlayer
        if (chained != null && nextPlayerPrepared && nextPlayerChunkIndex == nextIdx) {
            val finished = player
            player = chained
            prepared = true
            currentChunkIndex = nextIdx
            nextPlayer = null
            nextPlayerPrepared = false
            nextPlayerChunkIndex = -1
            if (finished != null) {
                runCatching { finished.setOnPreparedListener(null) }
                runCatching { finished.setOnCompletionListener(null) }
                runCatching { finished.setOnErrorListener(null) }
                runCatching { finished.release() }
            }
            if (!userPaused && !interrupted) {
                runCatching {
                    if (!chained.isPlaying) chained.start()
                    applyRateIfPlaying(chained)
                }
                state = "playing"
                startTicker()
            }
            elapsed = cumulativeStreamPrefix(currentChunkIndex)
            syncStreamDemandState()
            emit()
            prepareNextStreamPlayer(gen)
            return
        }

        if (nextIdx < readyChunks.size) {
            startStreamChunkPlayer(chunkIndex = nextIdx, offsetMs = 0, gen = gen)
            syncStreamDemandState()
            return
        }

        if (synthesisComplete) {
            handleItemEnded(gen)
            return
        }

        releaseActiveStreamPlayersKeepFiles()
        currentChunkIndex = nextIdx
        waitingForNextChunk = true
        elapsed = cumulativeStreamPrefix(currentChunkIndex)
        if (!userPaused && !interrupted) {
            state = "starting"
        }
        syncStreamDemandState()
        emit()
    }

    private fun onStreamSynthesisFinished(gen: Long) {
        if (generation != gen || closed || !isStreamingSpeech) return
        activeWorkJob = null
        synthesisComplete = true
        updateStreamingDuration()
        if (pendingSeekTarget != null || waitingForNextChunk || currentChunkIndex >= readyChunks.size) {
            pendingSeekTarget = null
            waitingForNextChunk = false
            if (userPaused) {
                streamFinishedWhilePaused = true
                elapsed = duration
                state = "paused"
                emit()
            } else {
                handleItemEnded(gen)
            }
            return
        }
        emit()
        if (state == "playing" && (duration - elapsed) <= 20.0) {
            maybePrefetchNext()
        }
    }

    private fun onStreamSynthesisError(gen: Long) {
        if (generation != gen || closed || !isStreamingSpeech) return
        activeWorkJob = null
        if (readyChunks.isEmpty()) {
            failCurrent(gen, "Could not read this summary.")
            return
        }
        synthesisComplete = true
        updateStreamingDuration()
        if (pendingSeekTarget != null || waitingForNextChunk || currentChunkIndex >= readyChunks.size) {
            pendingSeekTarget = null
            waitingForNextChunk = false
            if (userPaused) {
                streamFinishedWhilePaused = true
                elapsed = duration
                state = "paused"
                emit()
            } else {
                handleItemEnded(gen)
            }
            return
        }
        emit()
    }

    private fun preparePlayer(url: String?, file: File?, startSec: Double, gen: Long) {
        if (generation != gen || closed) {
            file?.delete()
            return
        }
        teardownPlayerOnly()
        currentFile = file
        pendingSeekMs = (startSec * 1000.0).toInt().coerceAtLeast(0)
        val mp = MediaPlayer()
        player = mp
        prepared = false
        try {
            mp.setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                    .build()
            )
            if (file != null) {
                mp.setDataSource(file.absolutePath)
            } else {
                mp.setDataSource(checkNotNull(url))
            }
            mp.setOnPreparedListener { readyPlayer ->
                main.post {
                    if (generation != gen || player !== readyPlayer || closed) return@post
                    prepared = true
                    val dur = readyPlayer.duration / 1000.0
                    if (dur.isFinite() && dur > 0) duration = dur
                    if (pendingSeekMs > 0) {
                        runCatching { readyPlayer.seekTo(pendingSeekMs) }
                    }
                    if (userPaused || interrupted) {
                        state = "paused"
                        emit()
                    } else {
                        if (!ensureSessionAndFocus()) {
                            state = "paused"
                            emit()
                            return@post
                        }
                        runCatching {
                            readyPlayer.start()
                            applyRateIfPlaying(readyPlayer)
                        }.onFailure {
                            failCurrent(gen, "Audio playback failed.")
                            return@post
                        }
                        state = "playing"
                        emit()
                        publishSession(startService = true)
                        startTicker()
                        maybePrefetchNext()
                    }
                }
            }
            mp.setOnCompletionListener { donePlayer ->
                main.post {
                    if (generation != gen || player !== donePlayer || closed) return@post
                    handleItemEnded(gen)
                }
            }
            mp.setOnErrorListener { failedPlayer, _, _ ->
                main.post {
                    if (generation != gen || player !== failedPlayer || closed) return@post
                    failCurrent(gen, "Audio is unavailable for this story.")
                }
                true
            }
            mp.prepareAsync()
        } catch (_: Exception) {
            failCurrent(gen, "Audio is unavailable for this story.")
        }
    }

    private fun applyRateIfPlaying(mp: MediaPlayer) {
        if (!prepared || !mp.isPlaying) return
        runCatching {
            val params = mp.playbackParams
            params.speed = rate.toFloat()
            mp.playbackParams = params
        }
    }

    private fun handleItemEnded(gen: Long) {
        if (generation != gen || userPaused) return
        stopTicker()
        current?.let { appendEnded(it.id) }
        if (upcoming.isNotEmpty()) {
            val next = upcoming.removeFirst()
            startItem(next, preserveEnded = true)
        } else {
            teardownPlayerOnly()
            releaseSessionAndFocus()
            state = "finished"
            if (duration > 0) elapsed = duration
            emit()
        }
    }

    private fun finishCurrent() {
        generation += 1L
        userPaused = true
        interrupted = false
        stopTicker()
        teardownPlayerOnly()
        cancelActiveSynth()
        discardPrefetch()
        releaseSessionAndFocus()
        state = "finished"
        if (duration > 0) elapsed = duration
        emit()
    }

    private fun advanceToNext(recordCurrentEnded: Boolean) {
        stopTicker()
        if (upcoming.isEmpty()) {
            if (recordCurrentEnded) current?.let { appendEnded(it.id) }
            teardownPlayerOnly()
            cancelActiveSynth()
            userPaused = true
            releaseSessionAndFocus()
            state = "finished"
            if (duration > 0) elapsed = duration
            emit()
            return
        }
        if (recordCurrentEnded) current?.let { appendEnded(it.id) }
        userPaused = false
        interrupted = false
        val next = upcoming.removeFirst()
        startItem(next, preserveEnded = true)
    }

    private fun appendEnded(id: String) {
        if (id.isEmpty()) return
        endedIds.remove(id)
        endedIds.addFirst(id)
        while (endedIds.size > 32) endedIds.removeLast()
    }

    private fun pausePlayerOnly() {
        stopTicker()
        val p = player
        if (p != null && prepared) {
            runCatching {
                if (p.isPlaying) p.pause()
                val pos = p.currentPosition / 1000.0
                if (pos.isFinite() && pos >= 0) {
                    elapsed = if (isStreamingSpeech) cumulativeStreamPrefix(currentChunkIndex) + pos else pos
                }
            }
        }
    }

    private fun pauseByUser() {
        userPaused = true
        interrupted = false
        pausePlayerOnly()
        syncStreamDemandState()
        if (current != null && state != "idle" && state != "finished" && state != "failed") {
            state = "paused"
            emit()
        }
    }

    private fun resumeByUser() {
        stopSample()
        val item = current ?: return
        userPaused = false
        interrupted = false
        syncStreamDemandState()
        if (isStreamingSpeech && streamFinishedWhilePaused) {
            streamFinishedWhilePaused = false
            handleItemEnded(generation)
            return
        }
        if (isStreamingSpeech && waitingForNextChunk) {
            if (!ensureSessionAndFocus()) {
                state = "paused"
                emit()
                return
            }
            state = "starting"
            syncStreamDemandState()
            emit()
            publishSession(startService = true)
            return
        }
        val p = player
        if (p != null && prepared && state == "paused") {
            if (!ensureSessionAndFocus()) {
                state = "paused"
                emit()
                return
            }
            runCatching {
                p.start()
                applyRateIfPlaying(p)
            }.onFailure {
                startItem(item, preserveEnded = true)
                return
            }
            state = "playing"
            syncStreamDemandState()
            emit()
            publishSession(startService = true)
            startTicker()
            if (isStreamingSpeech) {
                prepareNextStreamPlayer(generation)
                if (synthesisComplete && (duration - elapsed) <= 20.0) maybePrefetchNext()
            } else {
                maybePrefetchNext()
            }
        } else if (state == "finished" || state == "failed" || (p == null && activeWorkJob == null && activeSynth == null)) {
            startItem(item, preserveEnded = true)
        } else if (p == null) {
            state = "starting"
            syncStreamDemandState()
            emit()
        }
    }

    private fun seek(seconds: Double) {
        if (!seconds.isFinite()) return
        if (isStreamingSpeech) {
            val synthesized = readyChunks.sumOf { it.second }
            val upper = maxOf(duration, synthesized)
            val limit = if (upper > 0.5) upper - 0.25 else upper.coerceAtLeast(0.0)
            val clamped = seconds.coerceIn(0.0, limit)
            streamFinishedWhilePaused = false
            if (!synthesisComplete && clamped >= synthesized) {
                pendingSeekTarget = clamped
                releaseActiveStreamPlayersKeepFiles()
                waitingForNextChunk = true
                elapsed = clamped
                state = if (userPaused || interrupted) "paused" else "starting"
                syncStreamDemandState()
                emit()
                return
            }
            pendingSeekTarget = null
            if (readyChunks.isEmpty()) return
            val availLimit = if (synthesized > 0.5) synthesized - 0.25 else synthesized.coerceAtLeast(0.0)
            seekIntoSynthesizedStream(clamped.coerceAtMost(availLimit), generation)
            syncStreamDemandState()
            emit()
            return
        }
        val p = player
        if (p == null || !prepared) return
        val limit = if (duration > 1.0) duration - 0.25 else seconds.coerceAtLeast(0.0)
        val clamped = seconds.coerceIn(0.0, limit)
        elapsed = clamped
        runCatching { p.seekTo((clamped * 1000.0).toInt()) }
        emit()
    }

    private fun setRate(nextRate: Double) {
        rate = clampRate(nextRate)
        val p = player
        if (p != null && prepared && state == "playing") {
            applyRateIfPlaying(p)
        }
        emit()
    }

    private fun ensureMesm(): MesmDeckSynthesizer? {
        val app = appContext ?: return null
        return mesmEngine ?: MesmDeckSynthesizer(app).also { mesmEngine = it }
    }

    private fun ensureClipLocator(): ClipLocator? {
        val app = appContext ?: return null
        return clipLocator ?: run {
            val dir = File(app.cacheDir, "autoradio-clips").apply { mkdirs() }
            ClipLocator(
                fetcher = HttpUrlClipFetcher(),
                decoder = AndroidClipDecoder(),
                container = Mp3Container,
                directory = dir,
            ).also { clipLocator = it }
        }
    }

    private fun copyToOwnedFile(source: File): File? {
        val dir = speechDir() ?: return null
        val ext = source.extension.ifEmpty { "mp3" }
        val dst = File(dir, "clip-${UUID.randomUUID()}.$ext")
        return runCatching {
            source.copyTo(dst, overwrite = true)
            dst
        }.getOrNull()
    }

    fun playSample(app: Context?, text: String, voice: String, rate: Double) {
        if (app != null && appContext == null) appContext = app
        stopSample()
        val sGen = sampleGeneration
        if (state == "playing" || state == "starting") {
            pauseByUser()
        }
        val spoken = text.trim()
        if (spoken.isEmpty()) return
        val mesm = ensureMesm()
        if (mesm == null || !mesm.isAvailable()) return
        val speed = clampRate(rate)
        sampleWorkJob = workExecutor.submit {
            val file = try {
                mesm.synthesizeToWav("", spoken, voice, speed, highPriority = true)
            } catch (_: InterruptedException) {
                return@submit
            } catch (_: Exception) {
                null
            }
            main.post {
                if (closed || sampleGeneration != sGen || file == null || !file.isFile || file.length() <= 44) {
                    file?.delete()
                    return@post
                }
                if (!ensureSessionAndFocus()) {
                    file.delete()
                    return@post
                }
                val mp = MediaPlayer()
                samplePlayer = mp
                sampleFile = file
                runCatching {
                    mp.setAudioAttributes(
                        AudioAttributes.Builder()
                            .setUsage(AudioAttributes.USAGE_MEDIA)
                            .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                            .build()
                    )
                    mp.setDataSource(file.absolutePath)
                    mp.setOnCompletionListener { main.post { if (sampleGeneration == sGen) stopSample() } }
                    mp.setOnErrorListener { _, _, _ -> main.post { if (sampleGeneration == sGen) stopSample() }; true }
                    mp.prepare()
                    mp.start()
                }.onFailure {
                    stopSample()
                }
            }
        }
    }

    fun stopSample() {
        sampleGeneration += 1L
        sampleWorkJob?.cancel(true)
        sampleWorkJob = null
        val p = samplePlayer
        samplePlayer = null
        if (p != null) {
            runCatching { p.stop() }
            runCatching { p.release() }
        }
        sampleFile?.delete()
        sampleFile = null
    }

    private fun stopAll() {
        generation += 1L
        userPaused = true
        interrupted = false
        stopSample()
        stopTicker()
        teardownPlayerOnly()
        cancelActiveSynth()
        discardPrefetch()
        mesmEngine?.resetRotation()
        current = null
        upcoming.clear()
        endedIds.clear()
        elapsed = 0.0
        duration = 0.0
        error = ""
        state = "idle"
        releaseSessionAndFocus()
        emit()
    }

    private fun failCurrent(gen: Long, message: String) {
        if (generation != gen) return
        stopTicker()
        teardownPlayerOnly()
        cancelActiveSynth()
        releaseSessionAndFocus()
        state = "failed"
        error = message
        emit()
    }

    private fun startTicker() {
        main.removeCallbacks(ticker)
        main.postDelayed(ticker, 500L)
    }

    private fun stopTicker() {
        main.removeCallbacks(ticker)
    }

    private fun teardownPlayerOnly() {
        releaseNextStreamPlayer()
        prepared = false
        val p = player
        player = null
        if (p != null) {
            runCatching { p.setOnPreparedListener(null) }
            runCatching { p.setOnCompletionListener(null) }
            runCatching { p.setOnErrorListener(null) }
            runCatching { p.stop() }
            runCatching { p.release() }
        }
        currentFile?.delete()
        currentFile = null
        for ((file, _) in readyChunks) {
            file.delete()
        }
        readyChunks.clear()
        isStreamingSpeech = false
        currentChunkIndex = 0
        totalChunksExpected = 0
        estimatedTotalDuration = 0.0
        synthesisComplete = false
        waitingForNextChunk = false
        streamFinishedWhilePaused = false
        pendingSeekTarget = null
        synchronized(streamDemandLock) {
            streamDemandSleeping = false
            streamDemandLock.notifyAll()
        }
    }

    private fun speechDir(): File? {
        val app = appContext ?: return null
        val dir = File(app.cacheDir, "autoradio-deck")
        return if (dir.isDirectory || dir.mkdirs()) dir else null
    }

    private fun requestSpeech(
        itemId: String,
        text: String,
        voice: String,
        isPrefetch: Boolean,
        gen: Long,
    ) {
        val dir = speechDir()
        if (dir == null) {
            if (!isPrefetch) failCurrent(gen, "Unable to allocate speech cache.")
            return
        }
        val uid = UUID.randomUUID().toString()
        val file = File(dir, "$uid.wav")
        val job = SynthJob(uid, itemId, text, voice, file, isPrefetch, gen)
        if (isPrefetch) {
            queuedPrefetch?.file?.delete()
            queuedPrefetch = job
            if (activeSynth == null && synthRunning == null) startNextSynth()
        } else {
            cancelActiveSynth()
            if (synthRunning != null) {
                runCatching { tts?.stop() }
                synthRunning = null
                queuedPrefetch?.file?.delete()
                queuedPrefetch = null
            }
            activeSynth = job
            startNextSynth()
        }
    }

    private fun startNextSynth() {
        if (closed || synthRunning != null) return
        val job = activeSynth ?: queuedPrefetch ?: return
        val app = appContext ?: return
        if (tts == null) {
            ttsInitializing = true
            ttsReady = false
            tts = TextToSpeech(app) { status ->
                main.post {
                    if (closed) return@post
                    ttsInitializing = false
                    if (status == TextToSpeech.SUCCESS) {
                        ttsReady = true
                        startNextSynth()
                    } else {
                        ttsReady = false
                        runCatching { tts?.shutdown() }
                        tts = null
                        val failedActive = activeSynth
                        activeSynth = null
                        failedActive?.file?.delete()
                        queuedPrefetch?.file?.delete()
                        queuedPrefetch = null
                        if (failedActive != null && !failedActive.isPrefetch) {
                            failCurrent(failedActive.gen, "Speech engine unavailable.")
                        }
                    }
                }
            }
            return
        }
        if (ttsInitializing || !ttsReady) return
        val engine = tts ?: return
        runCatching {
            engine.setOnUtteranceProgressListener(this)
            val us = engine.setLanguage(Locale.US)
            if (us == TextToSpeech.LANG_MISSING_DATA || us == TextToSpeech.LANG_NOT_SUPPORTED) {
                engine.setLanguage(Locale.getDefault())
            }
            val limit = TextToSpeech.getMaxSpeechInputLength().coerceAtMost(3500)
            val clipped = if (job.text.length > limit) job.text.substring(0, limit) else job.text
            synthRunning = job.utteranceId
            check(engine.synthesizeToFile(clipped, null, job.file, job.utteranceId) == TextToSpeech.SUCCESS)
        }.onFailure {
            synthRunning = null
            finishSynth(job.utteranceId, ok = false)
        }
    }

    override fun onStart(utteranceId: String?) {}
    override fun onDone(utteranceId: String?) {
        if (utteranceId != null) main.post { finishSynth(utteranceId, ok = true) }
    }
    override fun onError(utteranceId: String?) {
        if (utteranceId != null) main.post { finishSynth(utteranceId, ok = false) }
    }
    override fun onError(utteranceId: String?, errorCode: Int) {
        if (utteranceId != null) main.post { finishSynth(utteranceId, ok = false) }
    }
    override fun onStop(utteranceId: String?, interrupted: Boolean) {
        if (utteranceId != null) main.post { finishSynth(utteranceId, ok = false) }
    }

    private fun finishSynth(utteranceId: String, ok: Boolean) {
        if (closed) return
        if (synthRunning == utteranceId) synthRunning = null
        val active = activeSynth
        if (active != null && active.utteranceId == utteranceId) {
            activeSynth = null
            if (!ok || active.gen != generation || !active.file.isFile || active.file.length() <= 44) {
                active.file.delete()
                if (active.gen == generation) {
                    failCurrent(active.gen, "Voice synthesis produced no audio.")
                }
            } else {
                val startSec = current?.start?.coerceAtLeast(0.0) ?: 0.0
                preparePlayer(url = null, file = active.file, startSec = startSec, gen = active.gen)
            }
            startNextSynth()
            return
        }
        val pref = queuedPrefetch
        if (pref != null && pref.utteranceId == utteranceId) {
            queuedPrefetch = null
            if (ok && pref.file.isFile && pref.file.length() > 44 && upcoming.firstOrNull()?.id == pref.itemId) {
                prefetched?.file?.delete()
                prefetched = ReadyMedia(pref.itemId, "speech", pref.text, pref.voice, pref.file)
            } else {
                pref.file.delete()
            }
            startNextSynth()
        }
    }

    private fun cancelActiveSynth() {
        synchronized(streamDemandLock) {
            streamDemandLock.notifyAll()
        }
        activeWorkJob?.cancel(true)
        activeWorkJob = null
        val old = activeSynth
        activeSynth = null
        if (old != null) {
            if (synthRunning == old.utteranceId) synthRunning = null
            runCatching { tts?.stop() }
            old.file.delete()
        }
    }

    private fun cancelInflightPrefetch() {
        prefetchGeneration += 1L
        prefetchWorkJob?.cancel(true)
        prefetchWorkJob = null
        prefetchTargetId = null
        val oldJob = queuedPrefetch
        queuedPrefetch = null
        if (oldJob != null) {
            if (synthRunning == oldJob.utteranceId) {
                synthRunning = null
                runCatching { tts?.stop() }
            }
            oldJob.file.delete()
        }
    }

    private fun discardPrefetch() {
        cancelInflightPrefetch()
        prefetched?.file?.delete()
        prefetched = null
    }

    private fun maybePrefetchNext() {
        val next = upcoming.firstOrNull() ?: return
        if (next.kind == "audio") return
        if (next.kind == "clip") {
            val clip = PodcastClip.parseRecord(next.clipRecord) ?: return
            if (!clip.isRelocatable) return
            val ready = prefetched
            if (ready != null && ready.id == next.id && ready.kind == "clip" && ready.key == next.clipRecord) return
            if (prefetchWorkJob != null && prefetchTargetId == next.id) return
            discardPrefetch()
            val locator = ensureClipLocator() ?: return
            val targetId = next.id
            val record = next.clipRecord
            prefetchTargetId = targetId
            prefetchGeneration += 1L
            val pgen = prefetchGeneration
            prefetchWorkJob = workExecutor.submit {
                val loc = try {
                    locator.locate(clip)
                } catch (_: InterruptedException) {
                    return@submit
                } catch (_: Exception) {
                    ClipLocation.Refused("prefetch failed")
                }
                main.post {
                    if (closed || prefetchGeneration != pgen || prefetchTargetId != targetId) return@post
                    prefetchWorkJob = null
                    prefetchTargetId = null
                    if (upcoming.firstOrNull()?.id != targetId) {
                        if (state == "playing") maybePrefetchNext()
                        return@post
                    }
                    if (loc is ClipLocation.Located) {
                        val owned = copyToOwnedFile(loc.clip.file)
                        if (owned != null) {
                            prefetched?.file?.delete()
                            prefetched = ReadyMedia(targetId, "clip", record, "", owned)
                        }
                    }
                }
            }
            return
        }
        if (isStreamingSpeech && (!synthesisComplete || (duration - elapsed) > 20.0)) return
        val spoken = next.text.trim()
        if (spoken.isEmpty()) return
        val ready = prefetched
        if (ready != null && ready.id == next.id && ready.kind == "speech" && ready.key == spoken && ready.voice == next.voice) return
        if (queuedPrefetch?.itemId == next.id || (prefetchWorkJob != null && prefetchTargetId == next.id)) return
        discardPrefetch()
        val mesm = ensureMesm()
        if (mesm != null && mesm.isAvailable()) {
            val chunks = MesmDeckSynthesizer.chunkSentences(spoken)
            val firstChunk = chunks.firstOrNull() ?: return
            val chunkCount = chunks.size
            val totalSentences = chunks.sumOf { MesmDeckSynthesizer.splitSentences(it).size }
            val targetId = next.id
            val targetVoice = next.voice
            prefetchTargetId = targetId
            prefetchGeneration += 1L
            val pgen = prefetchGeneration
            prefetchWorkJob = workExecutor.submit {
                val file = try {
                    mesm.synthesizeToWav(
                        itemId = targetId,
                        text = firstChunk,
                        voice = targetVoice,
                        rate = 1.0,
                        sentenceIndex = 0,
                        totalSentences = totalSentences,
                    )
                } catch (_: InterruptedException) {
                    return@submit
                } catch (_: Exception) {
                    null
                }
                main.post {
                    if (closed || prefetchGeneration != pgen || prefetchTargetId != targetId) {
                        file?.delete()
                        return@post
                    }
                    prefetchWorkJob = null
                    prefetchTargetId = null
                    if (upcoming.firstOrNull()?.id != targetId || file == null || !file.isFile || file.length() <= 44) {
                        file?.delete()
                        if (state == "playing" && (!isStreamingSpeech || (synthesisComplete && (duration - elapsed) <= 20.0))) maybePrefetchNext()
                        return@post
                    }
                    val chunk0Dur = ((file.length() - 44L).coerceAtLeast(0L).toDouble() / 48000.0).coerceAtLeast(0.05)
                    prefetched?.file?.delete()
                    prefetched = ReadyMedia(targetId, "speech", spoken, targetVoice, file, chunkCount, chunk0Dur)
                }
            }
            return
        }
        requestSpeech(itemId = next.id, text = spoken, voice = next.voice, isPrefetch = true, gen = generation)
    }

    override fun close() {
        if (Looper.myLooper() != Looper.getMainLooper()) {
            main.post { close() }
            return
        }
        closed = true
        stopAll()
        workExecutor.shutdownNow()
        subscribers.toList().forEach(::removeSubscriber)
        runCatching { tts?.shutdown() }
        tts = null
        mesmEngine?.destroy()
        mesmEngine = null
        runCatching { clipLocator?.wipe() }
        runCatching { clipLocator?.close() }
        clipLocator = null
        speechDir()?.deleteRecursively()
    }
}
