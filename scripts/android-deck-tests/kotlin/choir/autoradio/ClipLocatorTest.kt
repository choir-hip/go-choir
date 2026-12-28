package choir.autoradio

import java.io.File
import java.nio.file.Files
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ClipLocatorTest {
    private val dirs = ArrayList<File>()
    private fun tempDir(): File { val d = Files.createTempDirectory("clip-test-").toFile(); dirs += d; return d }

    @After fun clean() { dirs.forEach { it.deleteRecursively() } }

    private fun locator(fetcher: ClipRangeFetching, lines: MutableList<String> = ArrayList(), margin: Double = 40.0, dir: File = tempDir()): ClipLocator =
        ClipLocator(fetcher = fetcher, decoder = WavDecoder, container = PcmContainer, directory = dir, margin = margin, log = { lines += it })

    @Test fun shiftedLeadInGainAndNoiseIsFoundAndCut() = runBlocking {
        val source = synth(200.0, 7)
        val rec = fpRecord(source)
        val g = LCG(99)
        val lead = synth(7.3, 1234)
        val served = ShortArray(lead.size + source.size)
        for (i in served.indices) {
            val s = if (i < lead.size) lead[i] else source[i - lead.size]
            served[i] = Math.max(-32768, Math.min(32767, (s * 0.7 + g.unit() * 120).toInt())).toShort()
        }
        val lines = ArrayList<String>()
        val f = ServedFile(served)
        val r = locator(f, lines).locate(clipOf(rec))
        val got = (r as ClipLocation.Located).clip
        assertEquals(7.3, got.offsetSeconds, 0.5)
        assertEquals(1, f.calls)
        assertEquals(30.0, got.seconds, 0.3)
        val kept = wavPcm(got.file.readBytes())
        assertEquals(30.0, kept.size / 16_000.0, 0.3)
        val m = ClipFingerprint.locate(ClipFingerprint.unpack(rec.head)!!, ClipFingerprint.track(kept))!!
        assertTrue(m.pos <= 3)
        assertTrue(m.peak > 0.9)
        val line = lines.last()
        for (key in listOf("AUTORADIO clip locate ", "id=", "bytes=", "fetch_ms=", "decode_ms=", "fp_ms=", "head_peak=", "head_margin=", "tail_peak=", "offset_s=", "ok=true", "why=")) assertTrue(line.contains(key))
        locator(f, ArrayList()).discard(clipOf(rec))
    }

    @Test fun absentClipAndHostAnswering200AreRefusedAndKeepNothing() = runBlocking {
        val source = synth(200.0, 7); val rec = fpRecord(source)
        val other = synth(200.0, 31337)
        val dir = tempDir()
        val lines = ArrayList<String>()
        val r = locator(ServedFile(other), lines, dir = dir).locate(clipOf(rec))
        assertTrue((r as ClipLocation.Refused).why.contains("not in the window"))
        assertTrue(lines.last().contains("ok=false why="))
        val r200 = locator(ServedFile(source, status = 200), dir = dir).locate(clipOf(rec))
        assertTrue((r200 as ClipLocation.Refused).why.contains("fetch failed"))
        assertTrue(dir.listFiles().orEmpty().isEmpty())
        val unusable = locator(ServedFile(source), dir = dir).locate(clipOf(null))
        assertEquals("the clip has no usable fingerprint", (unusable as ClipLocation.Refused).why)
    }

    @Test fun insertionInsideTheClipIsRefused() = runBlocking {
        val source = synth(200.0, 7); val rec = fpRecord(source)
        val ad = synth(8.0, 555)
        val cut = 115 * 16_000
        val served = ShortArray(source.size + ad.size)
        source.copyInto(served, 0, 0, cut)
        ad.copyInto(served, cut)
        source.copyInto(served, cut + ad.size, cut)
        val r = locator(ServedFile(served)).locate(clipOf(rec))
        assertTrue((r as ClipLocation.Refused).why.contains("disagree"))
    }

    @Test fun repairedClipUsesTheRecordsBounds() = runBlocking {
        val source = synth(400.0, 11)
        val rec = fpRecord(source, 300.0, 330.0)
        val lead = synth(1.5, 4)
        val served = ShortArray(lead.size + source.size)
        lead.copyInto(served, 0); source.copyInto(served, lead.size)
        val c = clipOf(rec, topStart = 100.0, topEnd = 130.0)
        val r = locator(ServedFile(served), margin = 60.0).locate(c)
        val got = (r as ClipLocation.Located).clip
        assertEquals(1.5, got.offsetSeconds, 0.5)
        assertEquals(30.0, got.seconds, 0.3)
        val kept = wavPcm(got.file.readBytes())
        val m = ClipFingerprint.locate(ClipFingerprint.unpack(rec.head)!!, ClipFingerprint.track(kept))!!
        assertTrue(m.pos <= 3); assertTrue(m.peak > 0.9)
        val f = ServedFile(served)
        locator(f, margin = 60.0).locate(c)
        assertEquals(44L + (300 - 60) * 32_000L, f.lastRange!!.first)
    }

    @Test fun shortHeadIsNotUsableAndCancelledLocateWritesNoFile() = runBlocking {
        val short = fpRecord(synth(40.0, 3), 5.0, 15.0)
        assertFalse(short.isUsable)
        val source = synth(200.0, 7); val rec = fpRecord(source)
        val dir = tempDir()
        val gated = GatedFetch(source)
        val loc = locator(gated, dir = dir)
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        try {
            val job = scope.launch { loc.locate(clipOf(rec)) }
            gated.entered.await()
            job.cancel()
            gated.release()
            job.join()
            assertTrue(gated.aborted)
            // the cancelled fetch never writes a cut file (only the empty locator directory remains)
            assertTrue(dir.listFiles().orEmpty().isEmpty())
        } finally { scope.cancel() }
    }

    @Test fun wipeDuringDecodePreventsAStaleFileWrite() = runBlocking {
        val source = synth(200.0, 7)
        val rec = fpRecord(source)
        val dir = tempDir()
        val served = ServedFile(source)
        lateinit var loc: ClipLocator
        var wiped = false
        val decoder = object : ClipDecoding {
            override fun pcm16k(file: File): ShortArray {
                val pcm = WavDecoder.pcm16k(file)
                if (!wiped) { wiped = true; loc.wipe() }
                return pcm
            }
        }
        loc = ClipLocator(fetcher = served, decoder = decoder, container = PcmContainer, directory = dir, margin = 40.0)
        val result = loc.locate(clipOf(rec))
        assertTrue("a locate from before wipe must not write a file: $result", result is ClipLocation.Refused)
        assertTrue(dir.listFiles().orEmpty().isEmpty())
    }

    @Test fun decodedPcmOverTheLocatorCapIsRefused() = runBlocking {
        val source = synth(200.0, 7)
        val rec = fpRecord(source)
        val dir = tempDir()
        val decoder = object : ClipDecoding {
            override fun pcm16k(file: File): ShortArray = ShortArray(2_000)
        }
        val capped = ClipLocator(
            fetcher = ServedFile(source), decoder = decoder, container = PcmContainer,
            directory = dir, margin = 40.0, maxDecodedSamples = 1_000,
        )
        val result = capped.locate(clipOf(rec))
        assertTrue("PCM over the cap is refused: $result", result is ClipLocation.Refused && result.why.contains("PCM cap"))
        assertTrue(dir.listFiles().orEmpty().isEmpty())
    }

    @Test fun repeatedLocateForSameClipIdKeepsNewerFileSafeFromStaleDiscard() = runBlocking {
        val source = synth(200.0, 7)
        val rec = fpRecord(source)
        val dir = tempDir()
        val loc = locator(ServedFile(source), dir = dir)
        val first = (loc.locate(clipOf(rec)) as ClipLocation.Located).clip
        val second = (loc.locate(clipOf(rec)) as ClipLocation.Located).clip
        assertFalse("each locate owns a distinct file", first.file == second.file)
        assertTrue(second.file.isFile)
        loc.discardLocated(first)
        assertTrue("stale discard must not delete the newer same-id file", second.file.isFile)
        assertFalse("stale discard still deletes its own file", first.file.exists())
    }

    @Test fun clipLongerThanMarginAndHalfHopPhaseShiftAreLocated() = runBlocking {
        val source = synth(260.0, 21)
        val rec = fpRecord(source, 60.0, 160.0)
        val lead = synth(2.8, 77)
        val served = ShortArray(lead.size + source.size)
        lead.copyInto(served, 0); source.copyInto(served, lead.size)
        val f = ServedFile(served)
        val l = locator(f)
        assertTrue(l.margin < rec.end - rec.start)
        val got = (l.locate(clipOf(rec)) as ClipLocation.Located).clip
        assertEquals(2.8, got.offsetSeconds, 0.5); assertEquals(100.0, got.seconds, 0.3)
        assertEquals(1, f.calls)
        assertEquals(rec.byteAt(rec.start - 40), f.lastRange!!.first)
        assertEquals(rec.byteAt(rec.end + 40), f.lastRange!!.last)

        val s2 = synth(90.0, 42); val r2 = fpRecord(s2, 20.0, 50.0)
        val lead2 = synth(2.05, 88)
        val served2 = ShortArray(lead2.size + s2.size)
        lead2.copyInto(served2, 0); s2.copyInto(served2, lead2.size)
        val got2 = (locator(ServedFile(served2)).locate(clipOf(r2)) as ClipLocation.Located).clip
        assertEquals(2.05, got2.offsetSeconds, 0.2)
        assertEquals(30.0, got2.seconds, 0.3)
    }

    @Test fun fileSizeDriftShiftsWindowOnceOrSucceedsOnPassOne() = runBlocking {
        val source = synth(120.0, 31); val rec = fpRecord(source, 90.0, 115.0)
        val ad = synth(300.0, 32)
        val served = ShortArray(ad.size + source.size)
        ad.copyInto(served, 0); source.copyInto(served, ad.size)
        val f = DriftFile(served)
        val lines = ArrayList<String>()
        val got = (locator(f, lines).locate(clipOf(rec)) as ClipLocation.Located).clip
        assertEquals(2, f.calls)
        assertEquals(300.0, got.offsetSeconds, 0.5)
        assertEquals(25.0, got.seconds, 0.3)
        assertEquals(rec.start + 300 + 25, got.clipEndInEpisode, 0.5)
        val servedBytes = served.size * 2L + 44
        assertEquals(rec.byteAt(rec.start - 40), f.ranges[0].first)
        assertEquals(rec.byteAt(rec.end + 40), f.ranges[0].last)
        assertEquals(rec.byteAt(rec.start - 40) + (servedBytes - rec.fileBytes), f.ranges[1].first)
        assertEquals(servedBytes - 1, f.ranges[1].last)
        assertTrue(lines.last().contains("shifted_delta_bytes=9600000"))
        assertTrue(lines.last().contains("ok=true"))
        val kept = wavPcm(got.file.readBytes())
        assertTrue(ClipFingerprint.locate(ClipFingerprint.unpack(rec.head)!!, ClipFingerprint.track(kept))!!.peak > 0.9)

        val source2 = synth(120.0, 41); val rec2 = fpRecord(source2, 90.0, 115.0)
        val lead = synth(5.0, 42)
        val served2 = ShortArray(lead.size + source2.size)
        lead.copyInto(served2, 0); source2.copyInto(served2, lead.size)
        val f2 = DriftFile(served2)
        val lines2 = ArrayList<String>()
        val got2 = (locator(f2, lines2).locate(clipOf(rec2)) as ClipLocation.Located).clip
        assertEquals(1, f2.calls)
        assertTrue(f2.ranges[0].last > rec2.fileBytes - 1)
        assertEquals(5.0, got2.offsetSeconds, 0.5)
        assertEquals(25.0, got2.seconds, 0.3)
        assertFalse(lines2.last().contains("shifted_delta_bytes"))

        val oldFile = ShortArray(synth(100.0, 62).size + source2.size)
        synth(100.0, 62).copyInto(oldFile, 0); source2.copyInto(oldFile, synth(100.0, 62).size)
        val rec3 = fpRecord(oldFile, 140.0, 165.0)
        val lead3 = synth(20.0, 63)
        val served3 = ShortArray(lead3.size + source2.size)
        lead3.copyInto(served3, 0); source2.copyInto(served3, lead3.size)
        val f3 = DriftFile(served3)
        val got3 = (locator(f3).locate(clipOf(rec3)) as ClipLocation.Located).clip
        assertEquals(2, f3.calls)
        assertEquals(-80.0, got3.offsetSeconds, 0.5)
        assertEquals(25.0, got3.seconds, 0.3)
    }

    @Test fun unchangedUnknownOrSmallDriftDoesNotRetry() = runBlocking {
        val source = synth(120.0, 71); val rec = fpRecord(source, 90.0, 115.0)
        val other = synth(120.0, 31337)
        val same = DriftFile(other)
        assertTrue(locator(same).locate(clipOf(rec)) is ClipLocation.Refused)
        assertEquals(1, same.calls)
        val unknown = DriftFile(other, reportsTotal = false)
        locator(unknown).locate(clipOf(rec))
        assertEquals(1, unknown.calls)
        val small = DriftFile(synth(121.0, 31338))
        locator(small).locate(clipOf(rec))
        assertEquals(1, small.calls)
    }

    @Test fun contentRangeParserAcceptsOnlyConcretePlausibleTotals() {
        assertEquals(12345L, contentRangeTotal("bytes 0-99/12345"))
        assertEquals(9876L, contentRangeTotal("bytes */9876"))
        assertEquals(12345L, contentRangeTotal(" bytes 0-99/12345 "))
        assertEquals(null, contentRangeTotal("bytes 0-99/*"))
        assertEquals(null, contentRangeTotal("bytes */*"))
        assertEquals(null, contentRangeTotal("bytes 0-99/0"))
        assertEquals(null, contentRangeTotal("bytes 99-0/12345"))
        assertEquals(null, contentRangeTotal("bytes 0-99"))
        assertEquals(null, contentRangeTotal("bytes /12345"))
        assertEquals(null, contentRangeTotal("bytes 0-99/12345 extra"))
        assertEquals(null, contentRangeTotal("items 0-99/12345"))
        assertEquals(null, contentRangeTotal(""))
        assertEquals(null, contentRangeTotal(null))
        assertEquals(null, contentRangeTotal("bytes 0-99/9223372036854775807"))
        assertEquals(null, contentRangeTotal("bytes */" + (MAX_PLAUSIBLE_TOTAL_BYTES + 1)))
        assertEquals(MAX_PLAUSIBLE_TOTAL_BYTES, contentRangeTotal("bytes 0-99/$MAX_PLAUSIBLE_TOTAL_BYTES"))
    }

    @Test fun hostileClipIdLocatesSafelyInsideTheClipDirectory() = runBlocking {
        val source = synth(200.0, 7)
        val rec = fpRecord(source)
        val root = tempDir()
        val dir = File(root, "clips").apply { mkdirs() }
        val loc = locator(ServedFile(source), dir = dir)
        val result = loc.locate(clipOf(rec, id = "/../escaped/name"))
        assertTrue("a hostile clip id must still locate: $result", result is ClipLocation.Located)
        val file = (result as ClipLocation.Located).clip.file
        assertEquals("the cut file is the clip directory", dir.canonicalFile, file.canonicalFile.parentFile)
        assertTrue(file.isFile)
        assertEquals("only the cut file exists in the clip directory", listOf(file.name), dir.listFiles().orEmpty().map { it.name })
        assertEquals("nothing is written beside the clip directory", listOf("clips"), root.listFiles().orEmpty().map { it.name })
        assertFalse(file.name.contains("/"))
        assertFalse(file.name.contains(".."))
    }
}
