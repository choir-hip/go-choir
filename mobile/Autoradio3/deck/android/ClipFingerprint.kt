package exact.local.autoradio_deck

import java.io.ByteArrayOutputStream
import java.net.URI
import kotlin.math.cos
import kotlin.math.log10
import kotlin.math.sin
import org.json.JSONObject

/**
 * Podcast clip fingerprint, version 1: docs/reference/PODCAST-CLIP-FINGERPRINT.md, pinned by
 * mobile/fixtures/podcast-clip-fingerprint-v1.json. The Kotlin twin of AutoradioKit/Choir/ClipFingerprint.swift and
 * AutoradioLab/clip-fingerprint.ts: 16 kHz mono PCM -> 10 frames a second of 8 log-energy bands, 8 bits each.
 */
object ClipFingerprint {
    const val version = 1
    const val sampleRate = 16_000
    const val frameLen = 1024
    const val hop = 1600
    const val fps = 10.0
    const val bands = 8
    val bandBins = intArrayOf(6, 10, 16, 25, 39, 62, 98, 154, 243)
    const val foundPeak = 0.80
    const val foundMargin = 0.19
    const val secondExclusion = 15
    const val weakPeak = 0.68
    const val weakMargin = 0.15
    const val symmetricPeak = 0.72
    const val symmetricMargin = 0.18
    const val agreeSeconds = 0.3

    private val window = DoubleArray(frameLen) { n -> 0.5 - 0.5 * cos(2 * Math.PI * n / frameLen) }
    private val twiddleRe = DoubleArray(frameLen / 2) { k -> cos(-2 * Math.PI * k / frameLen) }
    private val twiddleIm = DoubleArray(frameLen / 2) { k -> sin(-2 * Math.PI * k / frameLen) }
    private val reverse = IntArray(frameLen).also { r ->
        var j = 0
        for (i in 1 until frameLen) {
            var bit = frameLen shr 1
            while ((j and bit) != 0) { j = j xor bit; bit = bit shr 1 }
            j = j xor bit
            r[i] = j
        }
    }

    data class Match(val pos: Int, val peak: Double, val second: Double) {
        val margin: Double get() = peak - second
        val found: Boolean get() = peak >= foundPeak && margin >= foundMargin
        val seconds: Double get() = pos / fps
    }

    /** The frame track of 16 kHz mono PCM: frame k covers samples [1600k, 1600k + 1024), emitted only when complete. Frame-major, 8 bytes a frame. */
    fun track(pcm: ShortArray): ByteArray {
        if (pcm.size < frameLen) return ByteArray(0)
        val frames = (pcm.size - frameLen) / hop + 1
        val out = ByteArray(frames * bands)
        // Per-call work buffers: ClipFingerprint is a process-wide singleton, so concurrent track calls must not share FFT state.
        val re = DoubleArray(frameLen)
        val im = DoubleArray(frameLen)
        var at = 0
        for (f in 0 until frames) {
            val start = f * hop
            im.fill(0.0)
            for (n in 0 until frameLen) re[reverse[n]] = pcm[start + n] / 32768.0 * window[n]
            var size = 2
            while (size <= frameLen) {
                val half = size / 2
                val step = frameLen / size
                var st = 0
                while (st < frameLen) {
                    for (k in 0 until half) {
                        val wr = twiddleRe[k * step]
                        val wi = twiddleIm[k * step]
                        val a = st + k
                        val b = st + k + half
                        val tr = re[b] * wr - im[b] * wi
                        val ti = re[b] * wi + im[b] * wr
                        re[b] = re[a] - tr
                        im[b] = im[a] - ti
                        re[a] += tr
                        im[a] += ti
                    }
                    st += size
                }
                size = size shl 1
            }
            for (b in 0 until bands) {
                var sum = 0.0
                for (k in bandBins[b] until bandBins[b + 1]) sum += re[k] * re[k] + im[k] * im[k]
                val mean = sum / (bandBins[b + 1] - bandBins[b]) / (frameLen * frameLen).toDouble()
                val db = 10 * log10(mean + 1e-10)
                val v = kotlin.math.floor((db + 100) * 2.55 + 0.5).toInt()
                out[at++] = v.coerceIn(0, 255).toByte()
            }
        }
        return out
    }

    fun pack(frames: ByteArray): ByteArray? {
        if (frames.isEmpty() || frames.size % bands != 0 || frames.size / bands > 0xFFFF) return null
        val n = frames.size / bands
        val out = ByteArray(4 + frames.size)
        out[0] = version.toByte()
        out[1] = bands.toByte()
        out[2] = (n shr 8).toByte()
        out[3] = (n and 0xFF).toByte()
        frames.copyInto(out, 4)
        return out
    }

    fun unpack(packed: ByteArray): ByteArray? {
        if (packed.size < 4 + bands || (packed[0].toInt() and 0xFF) != version || (packed[1].toInt() and 0xFF) != bands) return null
        val n = ((packed[2].toInt() and 0xFF) shl 8) or (packed[3].toInt() and 0xFF)
        if (n <= 0 || packed.size != 4 + n * bands) return null
        return packed.copyOfRange(4, packed.size)
    }

    /** Normalised cross-correlation of `template` over every position of `window` (both frame tracks); null when the window is shorter. */
    fun locate(template: ByteArray, windowTrack: ByteArray): Match? {
        if (template.isEmpty() || template.size % bands != 0 || windowTrack.size % bands != 0) return null
        val n = template.size / bands
        val m = windowTrack.size / bands
        if (n == 0 || m < n) return null
        val countValues = n * bands
        var meanT = 0.0
        for (i in 0 until countValues) meanT += template[i].toInt() and 0xFF
        meanT /= countValues
        val tz = DoubleArray(countValues) { i -> (template[i].toInt() and 0xFF) - meanT }
        var tt = 0.0
        for (v in tz) tt += v * v
        val w = DoubleArray(m * bands) { i -> (windowTrack[i].toInt() and 0xFF).toDouble() }
        val p = DoubleArray(m + 1)
        val q = DoubleArray(m + 1)
        for (x in 0 until m) {
            var s = 0.0
            var s2 = 0.0
            for (b in 0 until bands) { val v = w[x * bands + b]; s += v; s2 += v * v }
            p[x + 1] = p[x] + s
            q[x + 1] = q[x] + s2
        }
        val count = m - n + 1
        val scores = DoubleArray(count)
        var best = 0
        for (pos in 0 until count) {
            val sx = p[pos + n] - p[pos]
            val sxx = q[pos + n] - q[pos]
            var dot = 0.0
            val base = pos * bands
            for (i in 0 until countValues) dot += tz[i] * w[base + i]
            val variance = sxx - sx * sx / countValues
            if (variance > 1e-9 && tt > 1e-9) scores[pos] = dot / kotlin.math.sqrt(tt * variance)
            if (scores[pos] > scores[best]) best = pos
        }
        var second = 0.0
        for (pos in 0 until count) if (pos < best - secondExclusion || pos > best + secondExclusion) second = maxOf(second, scores[pos])
        return Match(best, scores[best], second)
    }
}

/** The record's additive `fingerprint` object (all optional on the wire; the whole object is dropped when it does not decode). */
data class ClipFingerprintRecord(
    val version: Int,
    val head: ByteArray,
    val tail: ByteArray,
    val headAt: Double,
    val tailAt: Double,
    val start: Double,
    val end: Double,
    val fileBytes: Long,
    val fileSeconds: Double,
    val firstFrameOffset: Long,
    val bitrateKbps: Int,
    val seekableByBitrate: Boolean,
) {
    val isUsable: Boolean
        get() {
            if (version != ClipFingerprint.version || !seekableByBitrate || bitrateKbps <= 0 || end <= start) return false
            val h = ClipFingerprint.unpack(head) ?: return false
            val t = ClipFingerprint.unpack(tail) ?: return false
            return h.size == frames * ClipFingerprint.bands && t.size == frames * ClipFingerprint.bands
        }

    /** The byte of a file, by its constant bitrate: first audio frame offset plus seconds at bitrate (spec section 3). */
    fun byteAt(seconds: Double): Long =
        firstFrameOffset + Math.round(minOf(9e15, maxOf(0.0, seconds) * bitrateKbps * 125.0))

    /** Seconds in the fingerprinted file for a byte (the inverse of byteAt). */
    fun secondsAtByte(byte: Long): Double {
        val rate = bitrateKbps * 125.0
        return if (rate > 0) (byte - firstFrameOffset) / rate else 0.0
    }

    companion object {
        const val frames = 120

        internal fun parse(o: JSONObject?): ClipFingerprintRecord? {
            if (o == null) return null
            fun num(key: String): Double? {
                if (!o.has(key) || o.isNull(key)) return null
                val raw = o.opt(key)
                if (raw !is Number) return null
                return raw.toDouble().takeIf { it.isFinite() }
            }
            fun bytes(key: String): ByteArray? {
                if (!o.has(key) || o.isNull(key)) return null
                val raw = o.opt(key) as? String ?: return null
                return decodeBase64(raw)
            }
            val versionN = num("version") ?: return null
            val head = bytes("head") ?: return null
            val tail = bytes("tail") ?: return null
            val ha = num("head_at") ?: return null
            val ta = num("tail_at") ?: return null
            val s = num("start") ?: return null
            val e = num("end") ?: return null
            fun whole(x: Double?): Long? {
                if (x == null || !x.isFinite() || x < -9e15 || x > 9e15) return null
                if (x != kotlin.math.floor(x)) return null
                return x.toLong()
            }
            val version = whole(versionN)?.takeIf { it in Int.MIN_VALUE..Int.MAX_VALUE }?.toInt() ?: return null
            val ffo = whole(num("first_frame_offset") ?: 0.0) ?: return null
            val kbps = whole(num("bitrate_kbps") ?: 0.0)?.takeIf { it in Int.MIN_VALUE..Int.MAX_VALUE }?.toInt() ?: return null
            val fb = whole(num("file_bytes") ?: 0.0) ?: return null
            val seekable = (o.opt("seekable_by_bitrate") as? Boolean) ?: false
            return ClipFingerprintRecord(version, head, tail, ha, ta, s, e, fb, num("file_seconds") ?: 0.0, ffo, kbps, seekable)
        }
    }
}

/** One podcast clip row, as much as the locator needs. */
data class PodcastClip(
    val clipID: String,
    val audioURL: String,
    val start: Double,
    val end: Double,
    val fingerprint: ClipFingerprintRecord? = null,
) {
    val isRelocatable: Boolean get() = fingerprint?.isUsable == true

    companion object {
        fun parseRecord(record: String): PodcastClip? = parse(record)

        fun parse(record: String): PodcastClip? {
            val o = try { JSONObject(record) } catch (_: Exception) { return null }
            val id = o.opt("clip_id") as? String ?: return null
            if (id.isEmpty()) return null
            val audio = o.opt("audio_url") as? String ?: return null
            val start = (o.opt("start") as? Number)?.toDouble()?.takeIf { it.isFinite() } ?: return null
            val end = (o.opt("end") as? Number)?.toDouble()?.takeIf { it.isFinite() } ?: return null
            if (start < 0 || end <= start) return null
            val uri = try { URI(audio) } catch (_: Exception) { return null }
            val scheme = uri.scheme?.lowercase()
            if (scheme != "https" || uri.host.isNullOrEmpty()) return null
            val fpObj = o.optJSONObject("fingerprint")
            return PodcastClip(id, audio, start, end, fpObj?.let { ClipFingerprintRecord.parse(it) })
        }
    }
}

/** nil when head and tail together locate the clip, else why not. */
fun jointRefusal(head: ClipFingerprint.Match, tail: ClipFingerprint.Match, offHead: Double, offTail: Double): String? {
    val gap = kotlin.math.abs(offHead - offTail)
    val agree = gap <= ClipFingerprint.agreeSeconds
    fun disagree() = "head and tail disagree by " + String.format(java.util.Locale.ROOT, "%.1f", gap) + " s (something is inside the clip)"
    if (head.found && tail.found) return if (agree) null else disagree()
    if (head.found || tail.found) {
        val weak = if (head.found) tail else head
        val end = if (head.found) "tail" else "head"
        if (weak.peak < ClipFingerprint.weakPeak || weak.margin < ClipFingerprint.weakMargin) return "the $end of the clip is not in the window"
        return if (agree) null else disagree()
    }
    if (head.peak >= ClipFingerprint.symmetricPeak && head.margin >= ClipFingerprint.symmetricMargin &&
        tail.peak >= ClipFingerprint.symmetricPeak && tail.margin >= ClipFingerprint.symmetricMargin) {
        return if (agree) null else disagree()
    }
    return if (head.peak <= tail.peak) "the head of the clip is not in the window" else "the tail of the clip is not in the window"
}

/** Strict standard base64 decoder (padded); null for anything malformed. */
internal fun decodeBase64(text: String): ByteArray? {
    if (text.length % 4 != 0) return null
    val alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
    val out = ByteArrayOutputStream()
    var i = 0
    while (i < text.length) {
        val c0 = text[i]
        val c1 = text[i + 1]
        val c2 = text[i + 2]
        val c3 = text[i + 3]
        val a = alphabet.indexOf(c0)
        val b = alphabet.indexOf(c1)
        if (a < 0 || b < 0) return null
        val pad2 = c2 == '='
        val pad3 = c3 == '='
        if (pad2 && !pad3) return null
        if (pad2 && i + 4 != text.length) return null
        val c = if (pad2) 0 else alphabet.indexOf(c2)
        val d = if (pad3) 0 else alphabet.indexOf(c3)
        if ((!pad2 && c < 0) || (!pad3 && d < 0)) return null
        out.write((a shl 2) or (b shr 4))
        if (!pad2) out.write(((b and 15) shl 4) or (c shr 2))
        if (!pad3) out.write(((c and 3) shl 6) or d)
        i += 4
    }
    return out.toByteArray()
}
