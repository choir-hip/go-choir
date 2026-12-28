package choir.autoradio

import java.io.ByteArrayOutputStream
import java.io.File
import java.util.Collections
import java.util.concurrent.CyclicBarrier
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** The shared podcast clip fingerprint on Kotlin, pinned to the same fixture as Swift and TypeScript. */
class ClipFingerprintTest {
    private fun fixture(): Map<String, Any> {
        var dir: File? = File("").absoluteFile
        while (dir != null && !File(dir, "mobile/fixtures/podcast-clip-fingerprint-v1.json").isFile) dir = dir.parentFile
        val file = File(dir ?: error("repo root not found"), "mobile/fixtures/podcast-clip-fingerprint-v1.json")
        @Suppress("UNCHECKED_CAST")
        return fixtureJsonParse(file.readText()) as Map<String, Any>
    }

    @Test fun conformanceFixtureMatchesByteForByte() {
        val j = fixture()
        val env = intArrayOf(1, 2, 4, 8, 16, 8, 4, 2)
        var x = 1
        val pcm = ShortArray(48_000)
        for (i in pcm.indices) {
            x = x * 1664525 + 1013904223
            val noise = (x ushr 16) - 32768
            val v = (noise * env[(i / 1600) % 8]) / 64 + if ((i / 20) % 2 == 0) 3000 else -3000
            pcm[i] = v.toShort()
        }
        val first = (j["first_samples"] as List<*>).map { (it as Number).toInt() }
        assertArrayEquals(first.toIntArray(), pcm.take(16).map { it.toInt() }.toIntArray())
        val frames = ClipFingerprint.track(pcm)
        assertEquals(j["frames_hex"] as String, frames.joinToString("") { "%02x".format(it) })
        val loc = j["locate"] as Map<*, *>
        val from = (loc["from"] as Number).toInt()
        val to = (loc["to"] as Number).toInt()
        val pack = ClipFingerprint.pack(frames.copyOfRange(from * 8, to * 8))!!
        assertEquals(loc["pack_hex"] as String, pack.joinToString("") { "%02x".format(it) })
        val m = ClipFingerprint.locate(ClipFingerprint.unpack(pack)!!, frames)!!
        assertEquals((loc["pos"] as Number).toInt(), m.pos)
        assertTrue(m.peak >= (loc["min_peak"] as Number).toDouble())
        assertTrue(m.found)
    }

    @Test fun concurrentTrackCallsDoNotShareMutableFftBuffers() {
        val pcmA = synth(4.0, 11)
        val pcmB = synth(4.0, 29)
        val expectedA = ClipFingerprint.track(pcmA)
        val expectedB = ClipFingerprint.track(pcmB)
        assertFalse(expectedA.contentEquals(expectedB))
        val threads = 4
        val rounds = 12
        val barrier = CyclicBarrier(threads)
        val errors = Collections.synchronizedList(ArrayList<String>())
        val pool = Executors.newFixedThreadPool(threads)
        try {
            for (t in 0 until threads) pool.execute {
                try {
                    for (r in 0 until rounds) {
                        barrier.await(10, TimeUnit.SECONDS)
                        val a = (t + r) % 2 == 0
                        val got = ClipFingerprint.track(if (a) pcmA else pcmB)
                        val expected = if (a) expectedA else expectedB
                        if (!got.contentEquals(expected)) errors += "thread=$t round=$r"
                    }
                } catch (e: Throwable) {
                    errors += "thread=$t ${e.javaClass.simpleName}: ${e.message}"
                }
            }
            pool.shutdown()
            assertTrue("worker pool did not finish", pool.awaitTermination(30, TimeUnit.SECONDS))
        } finally {
            pool.shutdownNow()
        }
        assertTrue("concurrent track calls corrupted shared FFT buffers: $errors", errors.isEmpty())
    }

    @Test fun mp3ContainerFindsFramesMidStreamAndCutsWholeFrames() {
        fun frame(pad: Int = 0): ByteArray {
            val d = ByteArray(417 + pad)
            d[0] = 0xFF.toByte(); d[1] = 0xFB.toByte(); d[2] = if (pad == 1) 0x92.toByte() else 0x90.toByte(); d[3] = 0
            return d
        }
        val file = ByteArrayOutputStream()
        for (k in 0 until 10) file.write(frame(k % 2))
        val bytes = file.toByteArray()
        assertEquals(4175, bytes.size)
        val junk = byteArrayOf(0x12, 0xFF.toByte(), 0x00, 0xFF.toByte(), 0xFB.toByte(), 0x00, 0x77)
        val window = junk + bytes
        assertEquals(junk.size, Mp3Container.firstFrame(window))
        assertArrayEquals(bytes, Mp3Container.align(window))
        val ft = 1152.0 / 44_100
        val cut = Mp3Container.cut(bytes, 4 * ft + 0.001, 8 * ft)!!
        var sum = 0
        for (k in 2 until 8) sum += 417 + (k % 2)
        assertEquals(sum, cut.size)
        assertEquals(0xFF, cut[0].toInt() and 0xFF)
        assertEquals(0xFB, cut[1].toInt() and 0xFF)
        assertNull(Mp3Container.align(ByteArray(5000)))
        assertNull(Mp3Container.firstFrame(byteArrayOf(0xFF.toByte(), 0xE0.toByte(), 0x90.toByte(), 0) + ByteArray(600)))
    }

    @Test fun recordParsingUsabilityAndByteMath() {
        val rec = fpRecord(ShortArray(16_000 * 60), 5.0, 35.0)
        val b64 = java.util.Base64.getEncoder()
        val fp = """{"version":1,"head":"${b64.encodeToString(rec.head)}","tail":"${b64.encodeToString(rec.tail)}","head_at":5,"tail_at":23,"start":5,"end":35,"file_bytes":1000,"file_seconds":20,"first_frame_offset":44,"bitrate_kbps":256,"seekable_by_bitrate":true}"""
        val row = """{"clip_id":"clip-0000000000a1","audio_url":"https://example.test/x.mp3","start":5,"end":35,"quote":"q","fingerprint":$fp}"""
        val c = PodcastClip.parse(row)!!
        assertEquals(256, c.fingerprint!!.bitrateKbps)
        assertArrayEquals(rec.head, c.fingerprint!!.head)
        assertTrue(c.isRelocatable)
        val old = PodcastClip.parse("""{"clip_id":"clip-0000000000a1","audio_url":"https://example.test/x.mp3","start":5,"end":35}""")!!
        assertNull(old.fingerprint)
        assertFalse(old.isRelocatable)
        val notSeekable = row.replace("\"seekable_by_bitrate\":true", "\"seekable_by_bitrate\":false")
        assertFalse(PodcastClip.parse(notSeekable)!!.isRelocatable)
        val bad = PodcastClip.parse("""{"clip_id":"clip-0000000000a1","audio_url":"https://example.test/x.mp3","start":5,"end":35,"fingerprint":{"version":1,"head":"!!","tail":"x"}}""")!!
        assertNull(bad.fingerprint)
        assertNull(PodcastClip.parse("not json"))
        assertNull(PodcastClip.parse(row.replace("https://example.test/x.mp3", "ftp://example.test/x.mp3")))
        val badInt = fp.replace("\"first_frame_offset\":44", "\"first_frame_offset\":1e30")
        assertNull(PodcastClip.parse(row.replace(fp, badInt))!!.fingerprint)
        assertEquals(44L + 64_000L, rec.byteAt(2.0))
        assertEquals(2.0, rec.secondsAtByte(44L + 64_000L), 1e-9)
        val short = fpRecord(ShortArray(16_000 * 40), 5.0, 15.0)
        assertFalse(short.isUsable)
    }

    @Test fun thresholdsAndJointRuleMatchTheMeasuredSpec() {
        assertEquals(0.80, ClipFingerprint.foundPeak, 1e-12)
        assertEquals(0.19, ClipFingerprint.foundMargin, 1e-12)
        assertEquals(15, ClipFingerprint.secondExclusion)
        assertEquals(120, ClipFingerprintRecord.frames)
        assertEquals(listOf(6, 10, 16, 25, 39, 62, 98, 154, 243), ClipFingerprint.bandBins.toList())
        fun m(peak: Double, margin: Double) = ClipFingerprint.Match(0, peak, peak - margin)
        assertNull(jointRefusal(m(0.81, 0.44), m(0.75, 0.25), 16.14, 16.30))
        assertNull(jointRefusal(m(0.78, 0.29), m(0.81, 0.30), 33.81, 33.60))
        assertNull(jointRefusal(m(0.85, 0.40), m(0.85, 0.40), 5.0, 5.1))
        assertTrue(jointRefusal(m(0.81, 0.44), m(0.75, 0.25), 16.0, 16.5)!!.contains("disagree"))
        assertTrue(jointRefusal(m(0.95, 0.60), m(0.95, 0.60), 5.0, 12.0)!!.contains("disagree"))
        assertNull(jointRefusal(m(0.75, 0.23), m(0.75, 0.23), -0.70, -0.70))
        assertTrue(jointRefusal(m(0.75, 0.23), m(0.75, 0.23), 10.0, 11.0)!!.contains("disagree"))
        assertTrue(jointRefusal(m(0.69, 0.30), m(0.70, 0.30), 10.0, 10.0)!!.contains("not in the window"))
        assertTrue(jointRefusal(m(0.75, 0.14), m(0.75, 0.25), 10.0, 10.0)!!.contains("not in the window"))
        assertTrue(jointRefusal(m(0.90, 0.50), m(0.60, 0.30), 10.0, 10.0)!!.contains("tail"))
        assertTrue(jointRefusal(m(0.90, 0.50), m(0.75, 0.10), 10.0, 10.0)!!.contains("tail"))
        assertTrue(jointRefusal(m(0.60, 0.30), m(0.90, 0.50), 10.0, 10.0)!!.contains("head"))
        assertTrue(m(0.80, 0.191).found)
        assertFalse(m(0.79, 0.50).found)
        assertFalse(m(0.90, 0.18).found)
    }
}

// A tiny JSON parser only for the conformance fixture in this test file (the production record parser uses DeckJournal's internal parser).
private fun fixtureJsonParse(text: String): Any? = FixtureJson(text).parse()
private class FixtureJson(private val s: String) {
    private var i = 0
    fun parse(): Any? { val v = value(); ws(); require(i == s.length); return v }
    private fun ws() { while (i < s.length && s[i].isWhitespace()) i++ }
    private fun value(): Any? {
        ws(); return when (s[i]) {
            '{' -> { i++; val m = LinkedHashMap<String, Any?>(); ws(); if (take('}')) return m
                while (true) { ws(); val k = string(); ws(); require(take(':')); m[k] = value(); ws(); if (take('}')) break; require(take(',')) }; m }
            '[' -> { i++; val l = ArrayList<Any?>(); ws(); if (take(']')) return l
                while (true) { l += value(); ws(); if (take(']')) break; require(take(',')) }; l }
            '"' -> string()
            't' -> { require(s.startsWith("true", i)); i += 4; true }
            'f' -> { require(s.startsWith("false", i)); i += 5; false }
            'n' -> { require(s.startsWith("null", i)); i += 4; null }
            else -> number()
        }
    }
    private fun string(): String {
        require(s[i] == '"'); i++; val out = StringBuilder()
        while (s[i] != '"') { val c = s[i++]; if (c == '\\') { val e = s[i++]; out.append(when (e) { '"' -> '"'; '\\' -> '\\'; '/' -> '/'; 'b' -> '\b'; 'f' -> '\u000c'; 'n' -> '\n'; 'r' -> '\r'; 't' -> '\t'; 'u' -> { val hex = s.substring(i, i + 4); i += 4; hex.toInt(16).toChar() }; else -> error("escape") }) } else out.append(c) }
        i++; return out.toString()
    }
    private fun number(): Double { val start = i; if (s[i] == '-') i++; while (i < s.length && (s[i].isDigit() || s[i] in ".eE+-")) i++; return s.substring(start, i).toDouble() }
    private fun take(c: Char): Boolean = if (i < s.length && s[i] == c) { i++; true } else false
}
