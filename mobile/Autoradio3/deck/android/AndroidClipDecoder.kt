package exact.local.autoradio_deck

import android.media.AudioFormat
import android.media.MediaCodec
import android.media.MediaExtractor
import android.media.MediaFormat
import java.io.File
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.min
import kotlin.math.sin

/**
 * Platform decode of a fetched MP3 window to 16 kHz mono s16 PCM on Android (the AVFoundation decoder's twin).
 * Native because only the platform has MediaExtractor/MediaCodec; the fingerprint and locator around it are shared Kotlin.
 */
class AndroidClipDecoder : ClipDecoding {
    companion object {
        private const val MAX_SAMPLE_RATE = 384_000
        private const val MAX_CHANNELS = 8
    }

    override fun pcm16k(file: File): ShortArray {
        if (file.length() > MAX_CLIP_WINDOW_BYTES.toLong()) throw IllegalStateException("clip window exceeds the 32 MiB cap")
        val extractor = MediaExtractor()
        var codec: MediaCodec? = null
        try {
            extractor.setDataSource(file.absolutePath)
            var trackIndex = -1
            var format: MediaFormat? = null
            for (i in 0 until extractor.trackCount) {
                val f = extractor.getTrackFormat(i)
                val mime = f.getString(MediaFormat.KEY_MIME) ?: continue
                if (mime.startsWith("audio/")) { trackIndex = i; format = f; break }
            }
            if (trackIndex < 0 || format == null) throw IllegalStateException("no audio track in clip window")
            extractor.selectTrack(trackIndex)
            val mime = format.getString(MediaFormat.KEY_MIME) ?: throw IllegalStateException("no audio mime")
            val decoder = MediaCodec.createDecoderByType(mime)
            codec = decoder
            decoder.configure(format, null, null, 0)
            decoder.start()
            val info = MediaCodec.BufferInfo()
            var inputDone = false
            var outputDone = false
            var idle = 0
            var sampleRate = intOf(format, MediaFormat.KEY_SAMPLE_RATE, 44_100)
            var channels = intOf(format, MediaFormat.KEY_CHANNEL_COUNT, 2)
            var encoding = intOf(format, MediaFormat.KEY_PCM_ENCODING, AudioFormat.ENCODING_PCM_16BIT)
            val resampler = StreamingResampler()
            checkFormat(sampleRate, channels)
            resampler.configure(sampleRate)
            while (!outputDone) {
                if (!inputDone) {
                    val inIndex = decoder.dequeueInputBuffer(10_000)
                    if (inIndex >= 0) {
                        val inBuf = decoder.getInputBuffer(inIndex)
                        if (inBuf == null) {
                            inputDone = true
                        } else {
                            inBuf.clear()
                            val size = extractor.readSampleData(inBuf, 0)
                            if (size < 0) {
                                decoder.queueInputBuffer(inIndex, 0, 0, 0, MediaCodec.BUFFER_FLAG_END_OF_STREAM)
                                inputDone = true
                            } else {
                                decoder.queueInputBuffer(inIndex, 0, size, extractor.sampleTime, 0)
                                extractor.advance()
                            }
                        }
                    }
                }
                val outIndex = decoder.dequeueOutputBuffer(info, 10_000)
                when {
                    outIndex == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED -> {
                        val outFormat = decoder.outputFormat
                        sampleRate = intOf(outFormat, MediaFormat.KEY_SAMPLE_RATE, sampleRate)
                        channels = intOf(outFormat, MediaFormat.KEY_CHANNEL_COUNT, channels)
                        encoding = intOf(outFormat, MediaFormat.KEY_PCM_ENCODING, encoding)
                        checkFormat(sampleRate, channels)
                        resampler.configure(sampleRate)
                        idle = 0
                    }
                    outIndex == MediaCodec.INFO_TRY_AGAIN_LATER -> {
                        if (inputDone) idle += 1
                        if (idle > 200) outputDone = true
                    }
                    outIndex >= 0 -> {
                        idle = 0
                        val outBuf = decoder.getOutputBuffer(outIndex)
                        if (outBuf != null && info.size > 0) {
                            outBuf.position(info.offset)
                            outBuf.limit(info.offset + info.size)
                            val bytes = ByteArray(info.size)
                            outBuf.get(bytes)
                            resampler.feed(bytes, channels, encoding)
                        }
                        decoder.releaseOutputBuffer(outIndex, false)
                        if ((info.flags and MediaCodec.BUFFER_FLAG_END_OF_STREAM) != 0) outputDone = true
                    }
                }
            }
            return resampler.finish()
        } finally {
            runCatching { codec?.stop() }
            runCatching { codec?.release() }
            runCatching { extractor.release() }
        }
    }

    private fun intOf(format: MediaFormat, key: String, fallback: Int): Int =
        if (format.containsKey(key)) runCatching { format.getInteger(key) }.getOrDefault(fallback) else fallback

    private fun checkFormat(sampleRate: Int, channels: Int) {
        if (sampleRate <= 0 || sampleRate > MAX_SAMPLE_RATE) throw IllegalStateException("unsupported audio sample rate in clip window")
        if (channels <= 0 || channels > MAX_CHANNELS) throw IllegalStateException("unsupported channel count in clip window")
    }

    /** Mono mix, then a 12-tap windowed-sinc low-pass to 16 kHz (bypassed at 16 kHz). */
    private class StreamingResampler {
        private var rate = 16_000
        private var configuredRate = -1
        private var bypass = true
        private var channels = 2
        private var encoding = AudioFormat.ENCODING_PCM_16BIT
        private var carry = ByteArray(0)
        private val mono = FloatBuffer()
        private val out = ShortBuffer(MAX_CLIP_PCM_SAMPLES)
        private var buffer = FloatArray(0)
        private var bufferStart = 0L
        private var totalIn = 0L
        private var nextOut = 0L
        private var tables: Array<DoubleArray> = emptyArray()
        private var tableMod = 1
        private val half = 6
        private val taps = 2 * half

        fun configure(sampleRate: Int) {
            if (sampleRate <= 0 || sampleRate == configuredRate) return
            configuredRate = sampleRate
            rate = sampleRate
            bypass = rate == 16_000
            if (bypass) { tables = emptyArray(); return }
            val g = gcd(rate, 16_000)
            tableMod = 16_000 / g
            val fc = min(0.49, 7200.0 / rate)
            tables = Array(tableMod) { phase ->
                val frac = phase.toDouble() / tableMod
                val row = DoubleArray(taps)
                var sum = 0.0
                for (tap in 0 until taps) {
                    val k = tap - half + 1
                    val t = frac - k
                    val w = if (abs(t) >= half) 0.0 else 0.5 + 0.5 * cos(Math.PI * t / half)
                    val x = 2 * fc * t
                    val sinc = if (abs(x) < 1e-12) 1.0 else sin(Math.PI * x) / (Math.PI * x)
                    val c = 2 * fc * sinc * w
                    row[tap] = c
                    sum += c
                }
                if (sum != 0.0) for (tap in 0 until taps) row[tap] /= sum
                row
            }
        }

        fun feed(bytes: ByteArray, ch: Int, enc: Int) {
            channels = ch; encoding = enc
            val all = ByteArray(carry.size + bytes.size)
            carry.copyInto(all, 0)
            bytes.copyInto(all, carry.size)
            val sampleBytes = if (enc == AudioFormat.ENCODING_PCM_FLOAT) 4 else 2
            val frameBytes = sampleBytes * channels
            if (frameBytes <= 0) { carry = ByteArray(0); return }
            val frames = all.size / frameBytes
            val used = frames * frameBytes
            carry = if (used == all.size) ByteArray(0) else all.copyOfRange(used, all.size)
            if (frames == 0) return
            mono.clear()
            var at = 0
            for (frame in 0 until frames) {
                var sum = 0.0
                for (c in 0 until channels) {
                    val v: Double = if (sampleBytes == 4) {
                        val bits = (all[at].toInt() and 0xFF) or ((all[at + 1].toInt() and 0xFF) shl 8) or
                            ((all[at + 2].toInt() and 0xFF) shl 16) or ((all[at + 3].toInt() and 0xFF) shl 24)
                        java.lang.Float.intBitsToFloat(bits).toDouble()
                    } else {
                        val lo = all[at].toInt() and 0xFF
                        val hi = all[at + 1].toInt()
                        ((hi shl 8) or lo).toShort().toDouble() / 32768.0
                    }
                    sum += v
                    at += sampleBytes
                }
                mono.add((sum / channels).toFloat())
            }
            val incoming = mono.toArray()
            if (bypass) {
                for (v in incoming) out.add(sampleToShort(v.toDouble()))
                totalIn += incoming.size
                return
            }
            val combined = FloatArray(buffer.size + incoming.size)
            buffer.copyInto(combined, 0)
            incoming.copyInto(combined, buffer.size)
            buffer = combined
            totalIn += incoming.size
            produce(false)
        }

        private fun produce(flush: Boolean) {
            val totalOut: Long = if (flush) Math.round(totalIn * 16_000.0 / rate) else Long.MAX_VALUE
            while (nextOut < totalOut) {
                val num = nextOut * rate
                val q = num / 16_000L
                val rem = (num % 16_000L).toInt()
                val fracIndex = ((rem.toLong() * tableMod) / 16_000L).toInt() % tableMod
                val row = tables[fracIndex]
                val lastNeeded = q + half
                if (!flush && lastNeeded >= bufferStart + buffer.size) break
                var sum = 0.0
                val first = q - half + 1
                for (tap in 0 until taps) {
                    val pos = first + tap - bufferStart
                    if (pos >= 0 && pos < buffer.size) sum += buffer[pos.toInt()] * row[tap]
                }
                out.add(sampleToShort(sum))
                nextOut++
            }
            if (flush) { buffer = FloatArray(0); return }
            val keepFrom = (nextOut * rate) / 16_000L - half - 1
            if (keepFrom > bufferStart) {
                val drop = min(buffer.size.toLong(), keepFrom - bufferStart).toInt()
                if (drop > 0) {
                    buffer = buffer.copyOfRange(drop, buffer.size)
                    bufferStart += drop
                }
            }
        }

        fun finish(): ShortArray {
            if (!bypass && configuredRate > 0) produce(true)
            return out.toArray()
        }

        private fun sampleToShort(v: Double): Short = Math.max(-32768, Math.min(32767, Math.round(v * 32768).toInt())).toShort()

        private fun gcd(a: Int, b: Int): Int {
            var x = a; var y = b
            while (y != 0) { val t = x % y; x = y; y = t }
            return if (x == 0) 1 else abs(x)
        }
    }

    private class FloatBuffer {
        private var data = FloatArray(1024)
        private var size = 0
        fun clear() { size = 0 }
        fun add(v: Float) {
            if (size == data.size) data = data.copyOf(data.size * 2)
            data[size++] = v
        }
        fun toArray(): FloatArray = data.copyOf(size)
    }

    private class ShortBuffer(private val limit: Int) {
        private var data = ShortArray(minOf(1 shl 16, limit.coerceAtLeast(1)))
        private var size = 0
        fun add(v: Short) {
            if (size >= limit) throw IllegalStateException("decoded audio exceeds the PCM cap")
            if (size == data.size) {
                val next = minOf(limit, maxOf(size + 1, data.size * 2))
                data = data.copyOf(next)
            }
            data[size++] = v
        }
        fun toArray(): ShortArray = data.copyOf(size)
    }
}
