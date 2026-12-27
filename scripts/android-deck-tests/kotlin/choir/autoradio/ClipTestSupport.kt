package choir.autoradio

import java.io.ByteArrayOutputStream
import java.io.File
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.Base64
import kotlinx.coroutines.CompletableDeferred

/** Synthetic non-musical speech-like noise for the clip tests (a Kotlin twin of ClipLocatorTests.swift's synth). */
class LCG(private var x: Int) {
    fun next(): Int { x = x * 1664525 + 1013904223; return x }
    fun unit(): Double = (next() ushr 8) / 16777216.0 * 2.0 - 1.0
}

fun synth(seconds: Double, seed: Int): ShortArray {
    val g = LCG(seed)
    val n = Math.round(seconds * 16_000).toInt()
    val out = ShortArray(n)
    var i = 0
    while (i < n) {
        val len = minOf(n - i, 2400 + (g.next() ushr 1) % 4000)
        val amp = 2000 + (g.next() ushr 1) % 9000
        val a = 0.05 + 0.9 * ((g.next() ushr 1) % 100) / 100.0
        var y = 0.0
        for (k in 0 until len) {
            y = a * y + (1 - a) * g.unit()
            out[i + k] = Math.max(-32768, Math.min(32767, (y * amp * 3).toInt())).toShort()
        }
        i += len
    }
    return out
}

fun wav(pcm: ShortArray): ByteArray {
    val out = ByteArray(44 + pcm.size * 2)
    val bb = ByteBuffer.wrap(out).order(ByteOrder.LITTLE_ENDIAN)
    out[0] = 'R'.code.toByte(); out[1] = 'I'.code.toByte(); out[2] = 'F'.code.toByte(); out[3] = 'F'.code.toByte()
    bb.putInt(4, 36 + pcm.size * 2)
    out[8] = 'W'.code.toByte(); out[9] = 'A'.code.toByte(); out[10] = 'V'.code.toByte(); out[11] = 'E'.code.toByte()
    out[12] = 'f'.code.toByte(); out[13] = 'm'.code.toByte(); out[14] = 't'.code.toByte(); out[15] = ' '.code.toByte()
    bb.putInt(16, 16); bb.putShort(20, 1); bb.putShort(22, 1); bb.putInt(24, 16_000); bb.putInt(28, 32_000); bb.putShort(32, 2); bb.putShort(34, 16)
    out[36] = 'd'.code.toByte(); out[37] = 'a'.code.toByte(); out[38] = 't'.code.toByte(); out[39] = 'a'.code.toByte()
    bb.putInt(40, pcm.size * 2)
    for (i in pcm.indices) bb.putShort(44 + i * 2, pcm[i])
    return out
}

fun wavPcm(bytes: ByteArray): ShortArray {
    require(bytes.size >= 46 && bytes[0] == 'R'.code.toByte() && bytes[1] == 'I'.code.toByte() && bytes[2] == 'F'.code.toByte() && bytes[3] == 'F'.code.toByte()) { "not a wav" }
    val bb = ByteBuffer.wrap(bytes).order(ByteOrder.LITTLE_ENDIAN)
    var at = 12
    while (at + 8 <= bytes.size) {
        val id = String(bytes, at, 4, Charsets.US_ASCII)
        val len = bb.getInt(at + 4)
        if (id == "data") {
            val n = minOf(len, bytes.size - at - 8) / 2
            val out = ShortArray(n)
            for (i in 0 until n) out[i] = bb.getShort(at + 8 + i * 2)
            return out
        }
        at += 8 + len + (len % 2)
    }
    error("no data chunk")
}

/** The test stand-in for MP3 frame alignment: fetched bytes are raw PCM and align wraps them in a WAV. */
object PcmContainer : ClipContainer {
    override val fileExtension: String = "wav"
    override fun align(window: ByteArray): ByteArray? {
        if (window.size < 3200) return null
        val n = window.size / 2
        val pcm = ShortArray(n)
        val bb = ByteBuffer.wrap(window).order(ByteOrder.LITTLE_ENDIAN)
        for (i in 0 until n) pcm[i] = bb.getShort(i * 2)
        return wav(pcm)
    }
    override fun cut(aligned: ByteArray, from: Double, to: Double): ByteArray? {
        val pcm = wavPcm(aligned)
        val a = maxOf(0, Math.round(from * 16_000).toInt())
        val b = minOf(pcm.size, Math.round(to * 16_000).toInt())
        if (b <= a) return null
        return wav(pcm.copyOfRange(a, b))
    }
}

object WavDecoder : ClipDecoding {
    override fun pcm16k(file: File): ShortArray = wavPcm(file.readBytes())
}

fun fpRecord(source: ShortArray, start: Double = 100.0, end: Double = 130.0): ClipFingerprintRecord {
    val frames = ClipFingerprint.track(source)
    val f0 = Math.round(start * 10).toInt()
    val f1 = Math.round(end * 10).toInt()
    val n = minOf(120, f1 - f0)
    fun cut(a: Int, b: Int): ByteArray = ClipFingerprint.pack(frames.copyOfRange(a * 8, b * 8))!!
    return ClipFingerprintRecord(
        version = 1, head = cut(f0, f0 + n), tail = cut(f1 - n, f1), headAt = f0 / 10.0, tailAt = (f1 - n) / 10.0,
        start = start, end = end, fileBytes = source.size * 2L + 44, fileSeconds = source.size / 16_000.0,
        firstFrameOffset = 44, bitrateKbps = 256, seekableByBitrate = true,
    )
}

fun clipOf(rec: ClipFingerprintRecord?, id: String = "clip-0000000000c1", topStart: Double? = null, topEnd: Double? = null, audioURL: String = "https://example.test/ep.mp3"): PodcastClip =
    PodcastClip(clipID = id, audioURL = audioURL, start = topStart ?: rec?.start ?: 100.0, end = topEnd ?: rec?.end ?: 130.0, fingerprint = rec)

fun clipRecordJSON(rec: ClipFingerprintRecord, id: String = "clip-0000000000c1", audioURL: String = "https://example.test/ep.mp3"): String {
    val b64 = Base64.getEncoder()
    val fp = """{"version":1,"head":"${b64.encodeToString(rec.head)}","tail":"${b64.encodeToString(rec.tail)}","head_at":${rec.headAt},"tail_at":${rec.tailAt},"start":${rec.start},"end":${rec.end},"file_bytes":${rec.fileBytes},"file_seconds":${rec.fileSeconds},"first_frame_offset":${rec.firstFrameOffset},"bitrate_kbps":${rec.bitrateKbps},"seekable_by_bitrate":${rec.seekableByBitrate}}"""
    return """{"clip_id":"$id","audio_url":"$audioURL","start":${rec.start},"end":${rec.end},"fingerprint":$fp}"""
}

class ServedFile(
    pcm: ShortArray,
    private val status: Int = 206,
    private val reportedTotal: Long? = null,
    private val resolved: String? = null,
) : ClipRangeFetching {
    val bytes: ByteArray = wav(pcm)
    var calls: Int = 0
    var lastRange: LongRange? = null
    override suspend fun fetch(url: String, range: LongRange, deadlineSeconds: Double): ClipFetchResult {
        calls++; lastRange = range
        if (status != 206) throw ClipFetchError(status = status, totalBytes = reportedTotal, resolvedURL = resolved, message = "status($status)")
        val lo = minOf(range.first, bytes.size.toLong()).toInt()
        val hi = minOf(range.last + 1, bytes.size.toLong()).toInt()
        return ClipFetchResult(if (lo >= hi) ByteArray(0) else bytes.copyOfRange(lo, hi), resolved, reportedTotal ?: bytes.size.toLong())
    }
}

class DriftFile(pcm: ShortArray, private val reportsTotal: Boolean = true) : ClipRangeFetching {
    val bytes: ByteArray = wav(pcm)
    private val recorded = ArrayList<LongRange>()
    val calls: Int get() = recorded.size
    val ranges: List<LongRange> get() = recorded
    override suspend fun fetch(url: String, range: LongRange, deadlineSeconds: Double): ClipFetchResult {
        recorded += range
        if (range.first >= bytes.size) throw ClipFetchError(status = 416, message = "status(416)", totalBytes = if (reportsTotal) bytes.size.toLong() else null)
        val lo = range.first.toInt()
        val hi = minOf(range.last + 1, bytes.size.toLong()).toInt()
        return ClipFetchResult(bytes.copyOfRange(lo, hi), null, if (reportsTotal) bytes.size.toLong() else null)
    }
}

class GatedFetch(pcm: ShortArray) : ClipRangeFetching {
    val bytes: ByteArray = wav(pcm)
    val entered = CompletableDeferred<Unit>()
    private val gate = CompletableDeferred<Unit>()
    @Volatile var aborted = false
    override suspend fun fetch(url: String, range: LongRange, deadlineSeconds: Double): ClipFetchResult {
        entered.complete(Unit)
        try { gate.await() } catch (e: kotlinx.coroutines.CancellationException) { aborted = true; throw e }
        val lo = minOf(range.first, bytes.size.toLong()).toInt()
        val hi = minOf(range.last + 1, bytes.size.toLong()).toInt()
        return ClipFetchResult(bytes.copyOfRange(lo, hi), null, bytes.size.toLong())
    }
    fun release() { gate.complete(Unit) }
}
