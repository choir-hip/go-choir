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
import exact.android.ExactModuleContext
import java.io.File
import java.util.Locale
import java.util.UUID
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

private data class ReadySpeech(
    val id: String,
    val text: String,
    val voice: String,
    val file: File,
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
    private var closed = false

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

    private var generation = 0L
    private var userPaused = true
    private var interrupted = false

    private var player: MediaPlayer? = null
    private var prepared = false
    private var currentFile: File? = null
    private var pendingSeekMs = 0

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
    private var prefetched: ReadySpeech? = null

    private val subscribers = mutableSetOf<DeckSubscription>()
    private var lastSnapshot = buildSnapshot()

    private val noisyReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            if (intent?.action == AudioManager.ACTION_AUDIO_BECOMING_NOISY) {
                main.post {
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
                    val dur = p.duration / 1000.0
                    if (pos.isFinite() && pos >= 0) elapsed = pos
                    if (dur.isFinite() && dur > 0) duration = dur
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
        val firstId = upcoming.firstOrNull()?.id
        if (prefetched != null && prefetched?.id != firstId) {
            discardPrefetch()
        }
        if (state == "playing") {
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
                abandonFocusOnly()
                if (state == "playing" || state == "starting") {
                    pauseByUser()
                }
            }
            AudioManager.AUDIOFOCUS_LOSS_TRANSIENT -> {
                if (state == "playing" || state == "starting") {
                    interrupted = true
                    pausePlayerOnly()
                    state = "paused"
                    emit()
                }
            }
            AudioManager.AUDIOFOCUS_GAIN -> {
                if (interrupted && !userPaused) {
                    interrupted = false
                    if (player != null && prepared) {
                        resumeByUser()
                    }
                } else {
                    interrupted = false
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

        val spoken = item.text.trim()
        if (spoken.isEmpty()) {
            failCurrent(gen, "No spoken summary is available for this story.")
            return
        }

        val ready = prefetched
        if (ready != null && ready.id == item.id && ready.text == spoken && ready.voice == item.voice && ready.file.isFile && ready.file.length() > 44) {
            prefetched = null
            preparePlayer(url = null, file = ready.file, startSec = item.start.coerceAtLeast(0.0), gen = gen)
            return
        }

        requestSpeech(itemId = item.id, text = spoken, voice = item.voice, isPrefetch = false, gen = gen)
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
                if (pos.isFinite() && pos >= 0) elapsed = pos
            }
        }
    }

    private fun pauseByUser() {
        userPaused = true
        interrupted = false
        pausePlayerOnly()
        if (current != null && state != "idle" && state != "finished" && state != "failed") {
            state = "paused"
            emit()
        }
    }

    private fun resumeByUser() {
        val item = current ?: return
        userPaused = false
        interrupted = false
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
            emit()
            publishSession(startService = true)
            startTicker()
            maybePrefetchNext()
        } else if (state == "finished" || state == "failed" || p == null) {
            startItem(item, preserveEnded = true)
        }
    }

    private fun seek(seconds: Double) {
        if (!seconds.isFinite()) return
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

    private fun stopAll() {
        generation += 1L
        userPaused = true
        interrupted = false
        stopTicker()
        teardownPlayerOnly()
        cancelActiveSynth()
        discardPrefetch()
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
                prefetched = ReadySpeech(pref.itemId, pref.text, pref.voice, pref.file)
            } else {
                pref.file.delete()
            }
            startNextSynth()
        }
    }

    private fun cancelActiveSynth() {
        val old = activeSynth
        activeSynth = null
        if (old != null) {
            if (synthRunning == old.utteranceId) synthRunning = null
            runCatching { tts?.stop() }
            old.file.delete()
        }
    }

    private fun discardPrefetch() {
        val oldJob = queuedPrefetch
        queuedPrefetch = null
        if (oldJob != null) {
            if (synthRunning == oldJob.utteranceId) {
                synthRunning = null
                runCatching { tts?.stop() }
            }
            oldJob.file.delete()
        }
        prefetched?.file?.delete()
        prefetched = null
    }

    private fun maybePrefetchNext() {
        val next = upcoming.firstOrNull() ?: return
        if (next.kind == "audio") return
        val spoken = next.text.trim()
        if (spoken.isEmpty()) return
        val ready = prefetched
        if (ready != null && ready.id == next.id && ready.text == spoken && ready.voice == next.voice) return
        if (queuedPrefetch?.itemId == next.id) return
        discardPrefetch()
        requestSpeech(itemId = next.id, text = spoken, voice = next.voice, isPrefetch = true, gen = generation)
    }

    override fun close() {
        if (Looper.myLooper() != Looper.getMainLooper()) {
            main.post { close() }
            return
        }
        closed = true
        stopAll()
        subscribers.toList().forEach(::removeSubscriber)
        runCatching { tts?.shutdown() }
        tts = null
        speechDir()?.deleteRecursively()
    }
}
