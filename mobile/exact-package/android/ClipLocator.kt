package choir.autoradio

import java.io.ByteArrayOutputStream
import java.io.File
import java.net.HttpURLConnection
import java.net.URL
import java.nio.file.AtomicMoveNotSupportedException
import java.nio.file.Files
import java.nio.file.StandardCopyOption
import java.util.Locale
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ScheduledExecutorService
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CancellableContinuation
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

/** One ranged GET (redirects followed by the transport). */
interface ClipRangeFetching : AutoCloseable {
    suspend fun fetch(url: String, range: LongRange, deadlineSeconds: Double): ClipFetchResult
    /** Releases any transport executors this fetcher owns. */
    override fun close() {}
}

data class ClipFetchResult(val bytes: ByteArray, val resolvedURL: String? = null, val totalBytes: Long? = null)

class ClipFetchError(
    val status: Int? = null,
    val transient: Boolean = false,
    val totalBytes: Long? = null,
    val resolvedURL: String? = null,
    message: String? = null,
) : Exception(message ?: (if (status != null) "status($status)" else "transport"))

/** The container of the fetched bytes: where a frame boundary is, and how to cut a playable file out of aligned bytes. */
interface ClipContainer {
    val fileExtension: String
    fun align(window: ByteArray): ByteArray?
    fun cut(aligned: ByteArray, from: Double, to: Double): ByteArray?
}

interface ClipDecoding {
    /** 16 kHz mono s16 samples of the audio file at [file]. */
    fun pcm16k(file: File): ShortArray
}

data class LocatedClip(
    val file: File,
    val seconds: Double,
    /** Where the clip starts in the served file minus where it started in the fingerprinted file (an estimate for the log). */
    val offsetSeconds: Double,
    val bytes: Int,
    /** The URL the host finally served after redirects, when the transport can tell. */
    val resolvedURL: String? = null,
    /** Where the clip ends in the episode the host serves now. */
    val clipEndInEpisode: Double = 0.0,
)

sealed class ClipLocation {
    data class Located(val clip: LocatedClip) : ClipLocation()
    data class Refused(val why: String) : ClipLocation()
}

interface ClipLocating {
    suspend fun locate(clip: PodcastClip): ClipLocation
    fun discard(clip: PodcastClip)
    /** Discard one exact located file, never a newer file that reused the same clip id. */
    fun discardLocated(located: LocatedClip) {}
    fun wipe() {}
    /** Releases the locator's transport executors when the deck is released. */
    fun close() {}
}

const val MAX_PLAUSIBLE_TOTAL_BYTES: Long = 1L shl 40
const val MAX_CLIP_WINDOW_BYTES: Int = 32 shl 20
/** Conservative 16 kHz mono PCM bound: 30 minutes (28.8M samples, 57.6 MB), above the longest observed clip plus margins. */
const val MAX_CLIP_PCM_SAMPLES: Int = 16_000 * 60 * 30

/** The concrete total in a Content-Range header (a range or a star range, over total); null for a star total, implausible or malformed values. */
fun contentRangeTotal(value: String?): Long? {
    val header = value?.trim() ?: return null
    val space = header.indexOfFirst { it.isWhitespace() }
    if (space <= 0 || !header.substring(0, space).equals("bytes", ignoreCase = true)) return null
    val rest = header.substring(space + 1).trim()
    val slash = rest.indexOf('/')
    if (slash < 0 || rest.indexOf('/', slash + 1) >= 0) return null
    val range = rest.substring(0, slash).trim()
    val totalText = rest.substring(slash + 1).trim()
    if (totalText.isEmpty() || totalText.length > MAX_PLAUSIBLE_TOTAL_BYTES.toString().length || !totalText.all { it in '0'..'9' }) return null
    val total = totalText.toLongOrNull() ?: return null
    if (total <= 0 || total > MAX_PLAUSIBLE_TOTAL_BYTES) return null
    if (range == "*") return total
    val dash = range.indexOf('-')
    if (dash < 0 || range.indexOf('-', dash + 1) >= 0) return null
    val loText = range.substring(0, dash)
    val hiText = range.substring(dash + 1)
    if (loText.isEmpty() || hiText.isEmpty() || !loText.all { it in '0'..'9' } || !hiText.all { it in '0'..'9' }) return null
    val lo = loText.toLongOrNull() ?: return null
    val hi = hiText.toLongOrNull() ?: return null
    if (hi < lo) return null
    return total
}

/** MPEG audio layer III (mp3): frame boundaries by header sync, and a cut on whole frames. */
object Mp3Container : ClipContainer {
    override val fileExtension: String = "mp3"
    private val bitrates1 = intArrayOf(0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0)
    private val bitrates2 = intArrayOf(0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0)
    private val rates = arrayOf(intArrayOf(11025, 12000, 8000), intArrayOf(), intArrayOf(22050, 24000, 16000), intArrayOf(44100, 48000, 32000))

    private data class Header(val length: Int, val samples: Int, val sampleRate: Int)

    private fun header(b: ByteArray, i: Int): Header? {
        if (i < 0 || i + 4 > b.size) return null
        val b0 = b[i].toInt() and 0xFF
        val b1 = b[i + 1].toInt() and 0xFF
        val b2 = b[i + 2].toInt() and 0xFF
        if (b0 != 0xFF || (b1 and 0xE0) != 0xE0) return null
        val ver = (b1 shr 3) and 3
        val layer = (b1 shr 1) and 3
        if (ver == 1 || layer != 1) return null
        val bi = (b2 shr 4) and 0xF
        val si = (b2 shr 2) and 3
        val pad = (b2 shr 1) and 1
        if (bi == 0 || bi == 15 || si == 3) return null
        val kbps = (if (ver == 3) bitrates1 else bitrates2)[bi]
        val sr = rates[ver][si]
        val mpeg1 = ver == 3
        val length = (if (mpeg1) 144 else 72) * kbps * 1000 / sr + pad
        return Header(length, if (mpeg1) 1152 else 576, sr)
    }

    /** The offset of the first position that starts a run of frames (three in a row, or to the end of the data); null when there is none. */
    fun firstFrame(data: ByteArray): Int? {
        var i = 0
        while (i + 4 <= data.size) {
            val b0 = data[i].toInt() and 0xFF
            val b1 = data[i + 1].toInt() and 0xFF
            if (b0 == 0xFF && (b1 and 0xE0) == 0xE0 && header(data, i) != null) {
                var j = i
                var run = 0
                while (true) {
                    val h = header(data, j) ?: break
                    run++
                    j += h.length
                    if (run >= 3 || j >= data.size) break
                }
                if (run >= 3 || (run >= 1 && j + 4 > data.size && j <= data.size)) return i
            }
            i++
        }
        return null
    }

    override fun align(window: ByteArray): ByteArray? {
        val i = firstFrame(window) ?: return null
        return window.copyOfRange(i, window.size)
    }

    override fun cut(aligned: ByteArray, from: Double, to: Double): ByteArray? {
        val offsets = ArrayList<Int>()
        val times = ArrayList<Double>()
        var i = 0
        var t = 0.0
        while (true) {
            val h = header(aligned, i) ?: break
            if (i + h.length > aligned.size) break
            offsets += i; times += t
            i += h.length
            t += h.samples.toDouble() / h.sampleRate
        }
        offsets += i
        if (offsets.size <= 1) return null
        val n = offsets.size - 1
        var first = 0
        for (k in times.indices.reversed()) if (times[k] <= from) { first = k; break }
        var lastEx = n
        for (k in times.indices) if (times[k] >= to) { lastEx = k; break }
        val a = maxOf(0, first - 2)
        if (lastEx <= first) return null
        return aligned.copyOfRange(offsets[a], offsets[lastEx])
    }
}

/**
 * Finds a podcast clip in the file the host serves now (docs/reference/PODCAST-CLIP-FINGERPRINT.md section 2; iOS ClipLocator).
 * It fetches one ranged window, decodes to 16 kHz mono, matches head and tail by fingerprint and keeps the exact cut bytes;
 * a refusal falls back to nothing (the deck fails the item, never playing raw timestamps or the whole episode).
 */
class ClipLocator(
    val fetcher: ClipRangeFetching = HttpUrlClipFetcher(),
    val decoder: ClipDecoding,
    val container: ClipContainer = Mp3Container,
    val directory: File = File(System.getProperty("java.io.tmpdir") ?: ".", "autoradio-clips"),
    var margin: Double = 300.0,
    var maxDecodedSamples: Int = MAX_CLIP_PCM_SAMPLES,
    var fetchDeadline: Double = 90.0,
    var log: (String) -> Unit = { println(it) },
    private val now: () -> Long = { System.currentTimeMillis() },
) : ClipLocating {
    private data class FileTicket(val generation: Long, val token: Long)
    private data class OwnedFile(val token: Long, val file: File)

    private val filesLock = Any()
    private var filesGeneration = 0L
    private var nextFileToken = 0L
    private val latestTokens = HashMap<String, Long>()
    private val ownedFiles = HashMap<String, OwnedFile>()

    init {
        synchronized(filesLock) {
            runCatching { directory.deleteRecursively() }
            directory.mkdirs()
        }
    }

    private fun safeClipName(id: String): String =
        id.filter { (it in 'a'..'z') || (it in 'A'..'Z') || (it in '0'..'9') || it == '-' }.take(80).ifEmpty { "clip" }

    private fun path(id: String, ext: String, token: Long): File {
        val safe = safeClipName(id)
        return File(directory, "$safe-$token.$ext")
    }

    private fun beginTicket(clipID: String): FileTicket = synchronized(filesLock) {
        val token = ++nextFileToken
        latestTokens[clipID] = token
        FileTicket(filesGeneration, token)
    }

    private fun keepFile(clipID: String, ext: String, bytes: ByteArray, ticket: FileTicket): File? = synchronized(filesLock) {
        if (ticket.generation != filesGeneration || latestTokens[clipID] != ticket.token) return@synchronized null
        directory.mkdirs()
        val safe = safeClipName(clipID)
        val target = path(clipID, ext, ticket.token)
        val tmp = File(directory, ".$safe-${ticket.token}-${UUID.randomUUID()}.tmp")
        try {
            tmp.writeBytes(bytes)
            try { Files.move(tmp.toPath(), target.toPath(), StandardCopyOption.REPLACE_EXISTING, StandardCopyOption.ATOMIC_MOVE) }
            catch (_: AtomicMoveNotSupportedException) { Files.move(tmp.toPath(), target.toPath(), StandardCopyOption.REPLACE_EXISTING) }
        } finally {
            if (tmp.exists()) runCatching { tmp.delete() }
        }
        ownedFiles[clipID] = OwnedFile(ticket.token, target)
        target
    }

    private fun discardTicket(clipID: String, ticket: FileTicket) {
        synchronized(filesLock) {
            if (latestTokens[clipID] == ticket.token) latestTokens.remove(clipID)
            val owned = ownedFiles[clipID]
            if (owned != null && owned.token == ticket.token) {
                ownedFiles.remove(clipID)
                runCatching { owned.file.delete() }
            }
        }
    }

    override fun discard(clip: PodcastClip) {
        synchronized(filesLock) {
            latestTokens.remove(clip.clipID)
            ownedFiles.remove(clip.clipID)?.let { runCatching { it.file.delete() } }
        }
    }

    override fun discardLocated(located: LocatedClip) {
        synchronized(filesLock) {
            val file = located.file
            val parent = runCatching { file.canonicalFile.parentFile }.getOrNull()
            val ours = runCatching { parent == directory.canonicalFile }.getOrDefault(false)
            if (ours) runCatching { file.delete() }
            val it = ownedFiles.entries.iterator()
            while (it.hasNext()) if (it.next().value.file == file) it.remove()
        }
    }

    override fun wipe() {
        synchronized(filesLock) {
            filesGeneration += 1
            latestTokens.clear()
            ownedFiles.clear()
            runCatching { directory.deleteRecursively() }
            directory.mkdirs()
        }
    }

    override fun close() { fetcher.close() }

    private sealed class Outcome {
        data class Located(val clip: LocatedClip) : Outcome()
        data class Miss(val why: String) : Outcome()
        data class Refused(val why: String) : Outcome()
    }

    private data class PassResult(
        val outcome: Outcome,
        val bytes: Int = 0,
        val fetchMs: Int = 0,
        val decodeMs: Int = 0,
        val fpMs: Int = 0,
        val h: ClipFingerprint.Match? = null,
        val t: ClipFingerprint.Match? = null,
        val offset: Double = 0.0,
        val resolvedURL: String? = null,
        val liveTotalBytes: Long? = null,
    )

    override suspend fun locate(clip: PodcastClip): ClipLocation {
        val ticket = beginTicket(clip.clipID)
        return try {
            withContext(Dispatchers.IO) { locateBlocking(clip, ticket) }
        } catch (_: CancellationException) {
            discardTicket(clip.clipID, ticket)
            ClipLocation.Refused("cancelled")
        }
    }

    private suspend fun locateBlocking(clip: PodcastClip, ticket: FileTicket): ClipLocation {
        val rec = clip.fingerprint
        if (rec == null || !rec.isUsable) return refuse(clip, "the clip has no usable fingerprint")
        val head = ClipFingerprint.unpack(rec.head) ?: return refuse(clip, "the clip has no usable fingerprint")
        val tail = ClipFingerprint.unpack(rec.tail) ?: return refuse(clip, "the clip has no usable fingerprint")
        val t0 = now()
        val baseFrom = maxOf(0.0, rec.start - margin)
        val baseTo = rec.end + margin
        val lo = rec.byteAt(baseFrom)
        var hi = rec.byteAt(baseTo)
        hi = minOf(hi, lo + MAX_CLIP_WINDOW_BYTES - 1)
        if (hi <= lo) return refuse(clip, "the window is empty")

        var result = runWindow(clip, rec, head, tail, lo, hi, baseFrom, fetchDeadline, ticket)
        var shiftedDelta: Long? = null
        if (result.outcome is Outcome.Miss && currentCoroutineContext().isActive) {
            val liveTotal = result.liveTotalBytes
            if (liveTotal != null && liveTotal > 0 && liveTotal <= MAX_PLAUSIBLE_TOTAL_BYTES && rec.fileBytes > 0) {
                val delta = liveTotal - rec.fileBytes
                if (kotlin.math.abs(delta) >= 65_536) {
                    val rawLo2 = rec.byteAt(baseFrom) + delta
                    val rawHi2 = rec.byteAt(baseTo) + delta
                    val lo2 = maxOf(0L, rawLo2)
                    val maxHi2 = if (lo2 > Long.MAX_VALUE - (MAX_CLIP_WINDOW_BYTES - 1)) Long.MAX_VALUE else lo2 + MAX_CLIP_WINDOW_BYTES - 1
                    val lastLiveByte = liveTotal - 1
                    val hi2 = minOf(lastLiveByte, minOf(rawHi2, maxHi2))
                    val from2 = maxOf(0.0, rec.secondsAtByte(lo2))
                    val remaining = fetchDeadline - (now() - t0) / 1000.0
                    if (hi2 > lo2 && (lo2 != lo || hi2 != hi) && remaining > 0) {
                        shiftedDelta = delta
                        result = runWindow(clip, rec, head, tail, lo2, hi2, from2, remaining, ticket)
                    }
                }
            }
        }
        val shiftField = shiftedDelta?.let { " shifted_delta_bytes=$it" } ?: ""
        return when (val outcome = result.outcome) {
            is Outcome.Located -> {
                log("AUTORADIO clip locate id=${clip.clipID} bytes=${result.bytes} fetch_ms=${result.fetchMs} decode_ms=${result.decodeMs} fp_ms=${result.fpMs} head_peak=${f(result.h?.peak ?: 0.0)} head_margin=${f(result.h?.margin ?: 0.0)} tail_peak=${f(result.t?.peak ?: 0.0)} offset_s=${f(result.offset)}$shiftField ok=true why=")
                ClipLocation.Located(outcome.clip)
            }
            is Outcome.Miss -> refuse(clip, outcome.why, result.bytes, result.fetchMs, result.decodeMs, result.fpMs, result.h, result.t, result.offset, shiftedDelta)
            is Outcome.Refused -> refuse(clip, outcome.why, result.bytes, result.fetchMs, result.decodeMs, result.fpMs, result.h, result.t, result.offset, shiftedDelta)
        }
    }

    private suspend fun runWindow(
        clip: PodcastClip, rec: ClipFingerprintRecord, head: ByteArray, tail: ByteArray,
        lo: Long, hi: Long, from: Double, deadlineSeconds: Double, ticket: FileTicket,
    ): PassResult {
        val t0 = now()
        fun ms(since: Long): Int = (now() - since).toInt()
        if (!currentCoroutineContext().isActive) return PassResult(Outcome.Refused("cancelled"), fetchMs = ms(t0))
        val fetched = try {
            fetcher.fetch(clip.audioURL, lo..hi, deadlineSeconds)
        } catch (e: CancellationException) {
            throw e
        } catch (e: ClipFetchError) {
            val why = "fetch failed (${e.message ?: "error"})"
            val liveTotal = e.totalBytes
            val miss = e.status == 416 && liveTotal != null && rec.fileBytes > 0 && liveTotal < rec.fileBytes
            return PassResult(if (miss) Outcome.Miss(why) else Outcome.Refused(why), fetchMs = ms(t0), resolvedURL = e.resolvedURL, liveTotalBytes = liveTotal)
        } catch (e: Exception) {
            return PassResult(Outcome.Refused("fetch failed (${e.message ?: e.javaClass.simpleName})"), fetchMs = ms(t0))
        }
        val fetchMs = ms(t0)
        val resolved = fetched.resolvedURL
        val liveTotal = fetched.totalBytes
        val aligned = container.align(fetched.bytes)
            ?: return PassResult(Outcome.Miss("no audio frame in the fetched bytes"), bytes = fetched.bytes.size, fetchMs = fetchMs, resolvedURL = resolved, liveTotalBytes = liveTotal)
        val t1 = now()
        val tmp = File(directory, "window-${UUID.randomUUID().toString().take(8)}.${container.fileExtension}")
        val pcm: ShortArray
        try {
            tmp.writeBytes(aligned)
            pcm = decoder.pcm16k(tmp)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            return PassResult(Outcome.Refused("decode failed (${e.message ?: e.javaClass.simpleName})"), bytes = aligned.size, fetchMs = fetchMs, decodeMs = ms(t1), resolvedURL = resolved, liveTotalBytes = liveTotal)
        } finally {
            runCatching { tmp.delete() }
        }
        val decodeMs = ms(t1)
        if (pcm.size > maxDecodedSamples) {
            return PassResult(Outcome.Refused("decode failed (decoded audio exceeds the PCM cap)"), bytes = aligned.size, fetchMs = fetchMs, decodeMs = decodeMs, resolvedURL = resolved, liveTotalBytes = liveTotal)
        }
        if (!currentCoroutineContext().isActive) {
            return PassResult(Outcome.Refused("cancelled"), bytes = aligned.size, fetchMs = fetchMs, decodeMs = decodeMs, resolvedURL = resolved, liveTotalBytes = liveTotal)
        }
        val t2 = now()
        var bestH: ClipFingerprint.Match? = null
        var bestT: ClipFingerprint.Match? = null
        var bestPhase = 0
        var bestRefusal: String? = "the window is shorter than the fingerprint"
        var bestScore = -1.0
        for (phase in intArrayOf(0, ClipFingerprint.hop / 2, ClipFingerprint.hop / 4, (ClipFingerprint.hop * 3) / 4)) {
            if (pcm.size <= phase + ClipFingerprint.frameLen) continue
            val slice = if (phase == 0) pcm else pcm.copyOfRange(phase, pcm.size)
            val track = ClipFingerprint.track(slice)
            val ch = ClipFingerprint.locate(head, track) ?: continue
            val ct = ClipFingerprint.locate(tail, track) ?: continue
            val phaseSec = phase.toDouble() / ClipFingerprint.sampleRate
            val offH = ch.seconds + phaseSec - rec.headAt
            val offT = ct.seconds + phaseSec - rec.tailAt
            val ref = jointRefusal(ch, ct, offH, offT)
            val score = minOf(ch.peak, ct.peak)
            if (ref == null && ch.found && ct.found) { bestH = ch; bestT = ct; bestPhase = phase; bestRefusal = null; break }
            if (ref == null && (bestRefusal != null || score > bestScore)) {
                bestScore = score; bestH = ch; bestT = ct; bestPhase = phase; bestRefusal = null
            } else if (bestRefusal != null && score > bestScore) {
                bestScore = score; bestH = ch; bestT = ct; bestPhase = phase; bestRefusal = ref
            }
        }
        val fpMs = ms(t2)
        val h = bestH
        val t = bestT
        if (h == null || t == null) {
            return PassResult(Outcome.Miss("the window is shorter than the fingerprint"), bytes = aligned.size, fetchMs = fetchMs, decodeMs = decodeMs, fpMs = fpMs, resolvedURL = resolved, liveTotalBytes = liveTotal)
        }
        val phaseSec = bestPhase.toDouble() / ClipFingerprint.sampleRate
        val offHead = h.seconds + phaseSec - rec.headAt
        val est = from + offHead
        fun fail(why: String, retryable: Boolean): PassResult = PassResult(
            if (retryable) Outcome.Miss(why) else Outcome.Refused(why), bytes = aligned.size, fetchMs = fetchMs, decodeMs = decodeMs,
            fpMs = fpMs, h = h, t = t, offset = est, resolvedURL = resolved, liveTotalBytes = liveTotal,
        )
        val refusal = bestRefusal
        if (refusal != null) {
            val retryable = refusal == "the head of the clip is not in the window" || refusal == "the tail of the clip is not in the window"
            return fail(refusal, retryable)
        }
        val s0 = h.seconds + phaseSec
        val s1 = t.seconds + phaseSec + (tail.size / ClipFingerprint.bands) / ClipFingerprint.fps
        val length = s1 - s0
        if (length <= 0 || s1 > pcm.size / 16_000.0 + 0.2) return fail("the clip runs past the window", true)
        val bytes = container.cut(aligned, s0, s1) ?: return fail("no whole frames for the clip", false)
        if (!currentCoroutineContext().isActive) {
            return PassResult(Outcome.Refused("cancelled"), bytes = aligned.size, fetchMs = fetchMs, decodeMs = decodeMs, fpMs = fpMs, h = h, t = t, offset = est, resolvedURL = resolved, liveTotalBytes = liveTotal)
        }
        val file = try { keepFile(clip.clipID, container.fileExtension, bytes, ticket) } catch (e: Exception) {
            return fail("could not keep the clip (${e.message ?: e.javaClass.simpleName})", false)
        } ?: return PassResult(
            Outcome.Refused("cancelled"), bytes = aligned.size, fetchMs = fetchMs, decodeMs = decodeMs,
            fpMs = fpMs, h = h, t = t, offset = est, resolvedURL = resolved, liveTotalBytes = liveTotal,
        )
        val clipEnd = maxOf(0.0, rec.start + est + length)
        val located = LocatedClip(file, length, est, bytes.size, resolved, clipEnd)
        return PassResult(Outcome.Located(located), bytes = aligned.size, fetchMs = fetchMs, decodeMs = decodeMs, fpMs = fpMs, h = h, t = t, offset = est, resolvedURL = resolved, liveTotalBytes = liveTotal)
    }

    private fun f(v: Double): String = String.format(Locale.ROOT, "%.2f", v)

    private fun refuse(
        clip: PodcastClip, why: String, bytes: Int = 0, fetchMs: Int = 0, decodeMs: Int = 0, fpMs: Int = 0,
        h: ClipFingerprint.Match? = null, t: ClipFingerprint.Match? = null, offset: Double = 0.0, shiftedDeltaBytes: Long? = null,
    ): ClipLocation.Refused {
        val shiftField = shiftedDeltaBytes?.let { " shifted_delta_bytes=$it" } ?: ""
        log("AUTORADIO clip locate id=${clip.clipID} bytes=$bytes fetch_ms=$fetchMs decode_ms=$decodeMs fp_ms=$fpMs head_peak=${f(h?.peak ?: 0.0)} head_margin=${f(h?.margin ?: 0.0)} tail_peak=${f(t?.peak ?: 0.0)} offset_s=${f(offset)}$shiftField ok=false why=$why")
        return ClipLocation.Refused(why)
    }
}

/** One ranged GET over HttpURLConnection: redirects followed by hand (preserving Range), a 206 accepted, a 200 refused unread, one transient retry. */
class HttpUrlClipFetcher internal constructor(
    private val retryBackoffMs: Long,
    private val now: () -> Long,
    private val openConnection: (URL) -> HttpURLConnection,
    private val pool: ExecutorService,
    private val watchdog: ScheduledExecutorService,
) : ClipRangeFetching {
    constructor(
        retryBackoffMs: Long = 500,
        now: () -> Long = { System.currentTimeMillis() },
    ) : this(
        retryBackoffMs, now,
        { url -> url.openConnection() as HttpURLConnection },
        Executors.newCachedThreadPool { r -> Thread(r, "choir-clip-fetch").apply { isDaemon = true } },
        Executors.newSingleThreadScheduledExecutor { r -> Thread(r, "choir-clip-fetch-deadline").apply { isDaemon = true } },
    )

    private class AttemptCancelled : Exception()

    private class Attempt(private val cont: CancellableContinuation<ClipFetchResult>) {
        val cancelled = AtomicBoolean(false)
        val connection = AtomicReference<HttpURLConnection?>(null)
        private val settled = AtomicBoolean(false)
        @Volatile var thread: Thread? = null

        fun attach(conn: HttpURLConnection) {
            connection.set(conn)
            if (cancelled.get()) {
                release(conn)
                throw AttemptCancelled()
            }
        }

        fun release(conn: HttpURLConnection?) {
            if (conn == null) return
            connection.compareAndSet(conn, null)
            runCatching { conn.disconnect() }
        }

        fun abortCurrent() {
            connection.getAndSet(null)?.let { runCatching { it.disconnect() } }
        }

        fun cancel() {
            cancelled.set(true)
            abortCurrent()
            synchronized(this) { thread?.interrupt() }
        }

        fun succeed(result: ClipFetchResult) {
            if (!settled.compareAndSet(false, true)) return
            if (cont.isActive) cont.resume(result)
        }

        fun fail(error: Throwable) {
            if (!settled.compareAndSet(false, true)) return
            if (cont.isActive) cont.resumeWithException(error)
        }
    }

    private val active = ConcurrentHashMap.newKeySet<Attempt>()
    @Volatile private var closed = false

    override fun close() {
        closed = true
        for (attempt in active.toList()) {
            attempt.cancel()
            attempt.fail(ClipFetchError(message = "transport(fetcher closed)"))
        }
        active.clear()
        pool.shutdownNow()
        watchdog.shutdownNow()
    }

    override suspend fun fetch(url: String, range: LongRange, deadlineSeconds: Double): ClipFetchResult {
        if (closed) throw ClipFetchError(message = "transport(fetcher closed)")
        if (!deadlineSeconds.isFinite() || deadlineSeconds <= 0) throw ClipFetchError(message = "deadline")
        val rawBudgetMs = deadlineSeconds * 1000.0
        val budgetMs = if (rawBudgetMs >= Long.MAX_VALUE / 4.0) Long.MAX_VALUE / 4 else maxOf(1L, rawBudgetMs.toLong())
        val began = now()
        val deadlineAt = if (began > Long.MAX_VALUE - budgetMs) Long.MAX_VALUE else began + budgetMs
        var retried = false
        while (true) {
            if (closed) throw ClipFetchError(message = "transport(fetcher closed)")
            currentCoroutineContext().ensureActive()
            val leftMs = deadlineAt - now()
            if (leftMs <= 0) throw ClipFetchError(message = "deadline")
            try {
                return attemptAsync(url, range, deadlineAt)
            } catch (e: CancellationException) {
                throw e
            } catch (e: ClipFetchError) {
                if (closed) throw ClipFetchError(message = "transport(fetcher closed)")
                val remainingMs = deadlineAt - now()
                if (remainingMs <= 0) throw ClipFetchError(message = "deadline")
                if (!e.transient || retried || remainingMs <= retryBackoffMs || !currentCoroutineContext().isActive) throw e
                retried = true
                delay(retryBackoffMs)
            }
        }
    }

    private suspend fun attemptAsync(url: String, range: LongRange, deadlineAt: Long): ClipFetchResult =
        suspendCancellableCoroutine { cont ->
            if (closed) {
                cont.resumeWithException(ClipFetchError(message = "transport(fetcher closed)"))
                return@suspendCancellableCoroutine
            }
            val attempt = Attempt(cont)
            active += attempt
            val task = try {
                pool.submit(Runnable {
                    synchronized(attempt) { attempt.thread = Thread.currentThread() }
                    try {
                        if (attempt.cancelled.get()) throw AttemptCancelled()
                        val result = attemptBlocking(url, range, deadlineAt, attempt)
                        attempt.succeed(result)
                    } catch (e: AttemptCancelled) {
                        attempt.fail(ClipFetchError(message = if (closed) "transport(fetcher closed)" else "transport(cancelled)"))
                    } catch (e: Throwable) {
                        attempt.fail(e)
                    } finally {
                        synchronized(attempt) {
                            attempt.thread = null
                            Thread.interrupted()
                        }
                        active -= attempt
                    }
                })
            } catch (_: RejectedExecutionException) {
                active -= attempt
                attempt.fail(ClipFetchError(message = "transport(fetcher closed)"))
                null
            }
            if (task != null) {
                cont.invokeOnCancellation {
                    attempt.cancel()
                    active -= attempt
                    task.cancel(true)
                }
            }
            if (closed) {
                active -= attempt
                attempt.cancel()
                attempt.fail(ClipFetchError(message = "transport(fetcher closed)"))
                task?.cancel(true)
            }
        }

    private fun attemptBlocking(url: String, range: LongRange, deadlineAt: Long, attempt: Attempt): ClipFetchResult {
        val timedOut = AtomicBoolean(false)
        val untilDeadline = deadlineAt - now()
        if (untilDeadline <= 0) throw ClipFetchError(message = "deadline")
        val alarm = watchdog.schedule({
            timedOut.set(true)
            attempt.abortCurrent()
        }, maxOf(1L, untilDeadline), TimeUnit.MILLISECONDS)
        fun checkCancelled() {
            if (attempt.cancelled.get() || Thread.currentThread().isInterrupted) throw AttemptCancelled()
        }
        fun deadline(): Nothing = throw ClipFetchError(message = "deadline")
        var current = url
        var redirects = 0
        var active: HttpURLConnection? = null
        try {
            while (true) {
                checkCancelled()
                if (timedOut.get() || now() >= deadlineAt) deadline()
                val remainingMs = deadlineAt - now()
                if (remainingMs <= 0) deadline()
                val timeoutMs = minOf(remainingMs, Int.MAX_VALUE.toLong()).toInt().coerceAtLeast(1)
                val u = try { URL(current) } catch (_: Exception) { throw ClipFetchError(message = "transport(bad url)") }
                checkCancelled()
                val conn = openConnection(u)
                active = conn
                attempt.attach(conn)
                try {
                    conn.instanceFollowRedirects = false
                    conn.requestMethod = "GET"
                    conn.connectTimeout = timeoutMs
                    conn.readTimeout = timeoutMs
                    conn.setRequestProperty("Range", "bytes=${range.first}-${range.last}")
                    conn.setRequestProperty("Accept-Encoding", "identity")
                    conn.setRequestProperty("User-Agent", "Autoradio")
                    checkCancelled()
                    if (timedOut.get() || now() >= deadlineAt) deadline()
                    val code = conn.responseCode
                    val resolved = conn.url?.toString() ?: current
                    checkCancelled()
                    if (code == 301 || code == 302 || code == 303 || code == 307 || code == 308) {
                        val location = conn.getHeaderField("Location")
                        attempt.release(conn)
                        active = null
                        if (location.isNullOrBlank() || redirects >= 8) throw ClipFetchError(resolvedURL = resolved, message = "transport(redirect)")
                        current = try { URL(URL(current), location).toString() } catch (_: Exception) { throw ClipFetchError(resolvedURL = resolved, message = "transport(redirect)") }
                        redirects++
                        checkCancelled()
                        continue
                    }
                    val header = conn.getHeaderField("Content-Range")
                    val total = if (code == 206 || code == 416) contentRangeTotal(header) else null
                    if (code != 206) {
                        attempt.release(conn)
                        active = null
                        throw ClipFetchError(status = code, transient = code == 502 || code == 503 || code == 504, totalBytes = total, resolvedURL = resolved, message = "status($code)")
                    }
                    val limit = minOf(range.last - range.first + 1, Int.MAX_VALUE.toLong()).toInt()
                    val out = ByteArrayOutputStream(minOf(limit, 1 shl 20))
                    var read = 0
                    conn.inputStream.use { input ->
                        val buf = ByteArray(8192)
                        while (read < limit) {
                            checkCancelled()
                            if (timedOut.get() || now() >= deadlineAt) deadline()
                            val n = input.read(buf, 0, minOf(buf.size, limit - read))
                            if (n < 0) break
                            out.write(buf, 0, n)
                            read += n
                        }
                    }
                    attempt.release(conn)
                    active = null
                    checkCancelled()
                    if (timedOut.get() || now() >= deadlineAt) deadline()
                    return ClipFetchResult(out.toByteArray(), resolved, total)
                } catch (e: Throwable) {
                    if (active === conn) { attempt.release(conn); active = null }
                    throw e
                }
            }
        } catch (e: AttemptCancelled) {
            throw e
        } catch (e: ClipFetchError) {
            if (attempt.cancelled.get()) throw AttemptCancelled()
            if (timedOut.get() || now() >= deadlineAt) throw ClipFetchError(message = "deadline")
            throw e
        } catch (e: Exception) {
            if (attempt.cancelled.get() || Thread.currentThread().isInterrupted) throw AttemptCancelled()
            if (timedOut.get() || now() >= deadlineAt) throw ClipFetchError(message = "deadline")
            throw ClipFetchError(transient = true, message = "transport(${e.javaClass.simpleName}: ${e.message ?: ""})")
        } finally {
            alarm.cancel(false)
            if (active != null) attempt.release(active)
            attempt.connection.set(null)
        }
    }
}
