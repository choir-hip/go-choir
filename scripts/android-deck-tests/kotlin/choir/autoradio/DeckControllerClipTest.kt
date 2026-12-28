package choir.autoradio

import java.io.File
import java.nio.file.Files
import java.util.Collections
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** Real deck-controller integration for fingerprint-matched clips: prefetch, play the cut file, refusals, cancel/wipe, pause/seek/continue/skip. */
class DeckControllerClipTest {
    private val dirs = ArrayList<File>()
    private val scopes = ArrayList<CoroutineScope>()
    private fun tempDir(): File { val d = Files.createTempDirectory("deck-clip-test-").toFile(); dirs += d; return d }
    private fun scope(): CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined).also { scopes += it }
    @After fun clean() { scopes.forEach { it.cancel() }; dirs.forEach { it.deleteRecursively() } }

    private class Engine : DeckEngine {
        override var host: DeckEngineHost? = null
        val calls = ArrayList<String>()
        val played = ArrayList<DeckItem>()
        var position = DeckPosition()
        var lastGeneration = 0L
        var currentId = ""
        var failUrls = setOf<String>()
        var beforePlay: (suspend () -> Unit)? = null
        var prepareOk = true
        var sessionLive = false
        override suspend fun prepareSession(): Boolean { if (prepareOk) sessionLive = true; return prepareOk }
        override fun hasLiveSession(): Boolean = sessionLive
        override fun stopIfGeneration(expected: Long) { if (lastGeneration == expected) stopItem() }
        override suspend fun play(item: DeckItem, generation: Long): Boolean {
            beforePlay?.invoke()
            played += item; calls += "play:${item.id}"
            lastGeneration = generation; currentId = item.id
            if (item.url in failUrls) return false
            position = DeckPosition(0, if (item.seconds > 0) item.seconds else item.start, 0, 0.0)
            return true
        }
        override fun pause() { calls += "pause" }
        override fun resume() { calls += "resume" }
        override fun stopItem() { calls += "stopItem"; currentId = "" }
        override fun stop() { calls += "stop"; currentId = ""; sessionLive = false }
        override fun releaseSession() { calls += "releaseSession"; sessionLive = false }
        override fun seekTo(seconds: Double) { calls += "seek:$seconds"; position = position.copy(seconds = seconds) }
        override fun seekBy(seconds: Double) { calls += "seekBy:$seconds"; position = position.copy(seconds = position.seconds + seconds) }
        override fun clearEnd() { calls += "clearEnd" }
        override fun restart() { calls += "restart"; position = DeckPosition(0, 0.0, 0, position.duration) }
        override fun position(): DeckPosition = position
        override fun release() { calls += "release"; sessionLive = false }
        override fun wipeCache() { calls += "wipeCache" }
        fun ended() { host?.onEnded(lastGeneration, currentId) }
        fun failed(reason: String = "engine-error") { host?.onFailed(lastGeneration, currentId, reason) }
        fun sound(position: DeckPosition = this.position) { host?.onSounding(lastGeneration, currentId, position) }
    }

    private class Scheduler : DeckScheduler {
        val pending = ArrayList<Long>()
        override fun schedule(delayMs: Long, action: () -> Unit): () -> Unit { pending += delayMs; return {} }
    }

    private class Rig(
        val engine: Engine, val controller: DeckController, val dir: File, val lines: MutableList<String>,
        val fetcher: ClipRangeFetching, val scope: CoroutineScope,
    )

    private fun rig(fetcher: ClipRangeFetching, margin: Double = 40.0, directory: File = tempDir()): Rig {
        val engine = Engine()
        val scope = scope()
        val lines = Collections.synchronizedList(ArrayList<String>())
        val locator = ClipLocator(fetcher = fetcher, decoder = WavDecoder, container = PcmContainer, directory = directory, margin = margin, log = { lines += it })
        val controller = DeckController(DeckJournal(), engine, Scheduler(), scope, locator = locator)
        engine.host = controller
        return Rig(engine, controller, directory, lines, fetcher, scope)
    }

    private suspend fun eventually(what: String, check: () -> Boolean) {
        repeat(400) { if (check()) return; delay(5) }
        throw AssertionError("timed out waiting for $what")
    }

    private fun clipItem(rec: ClipFingerprintRecord, id: String = "c1", url: String = "https://example.test/ep.mp3"): DeckItem =
        DeckItem(id, "audio", title = "Ep", show = "Show", url = url, start = rec.start, end = rec.end, clipRecord = clipRecordJSON(rec, "clip-${id.padEnd(12, '0')}", url))
    private fun speech(id: String, requires: Boolean = false) = DeckItem(id, "speech", paragraphs = "One.\n\nTwo.", requiresPreviousHeard = requires)
    private fun audio(id: String, url: String = "https://example.test/$id.mp3", start: Double = 0.0, end: Double = 0.0) = DeckItem(id, "audio", url = url, start = start, end = end)

    private fun shifted(leadSeconds: Double = 7.3): Pair<ShortArray, ClipFingerprintRecord> {
        val source = synth(80.0, 7)
        val rec = fpRecord(source, 10.0, 40.0)
        val lead = synth(leadSeconds, 1234)
        val served = ShortArray(lead.size + source.size)
        lead.copyInto(served, 0); source.copyInto(served, lead.size)
        return served to rec
    }

    @Test fun prefetchedClipPlaysCutFileWithOffsetLoggedAndEpisodeTime() = runBlocking {
        val (served, rec) = shifted()
        val f = ServedFile(served, resolved = "https://cdn.example/landed.mp3")
        val r = rig(f)
        assertTrue(r.controller.play(speech("a")))
        r.controller.enqueue(clipItem(rec))
        r.controller.enqueue(audio("next"))
        eventually("prefetch started") { f.calls == 1 }            // prefetched while speech plays
        eventually("prefetch finished") { r.lines.any { it.contains("ok=true") } }
        assertEquals(1, f.calls)
        assertEquals(1, r.engine.played.size)
        r.engine.ended()
        eventually("clip playing") { r.engine.played.size == 2 }
        val local = r.engine.played[1]
        assertEquals("c1", local.id)
        assertEquals("", local.clipRecord)
        assertEquals(0.0, local.seconds, 1e-9)
        assertTrue(local.url.startsWith("file:"))
        val file = File(java.net.URI(local.url))
        assertTrue(file.isFile)
        val pcm = wavPcm(file.readBytes())
        assertEquals(30.0, pcm.size / 16_000.0, 0.3)
        assertEquals(1, f.calls)                                   // reused, never fetched twice
        val s = r.controller.snapshot()
        assertEquals("c1", s.item)
        assertEquals(DeckWhy.PLAYING.wire, s.why)
        assertEquals(10.0, s.seconds, 0.5)                         // baseStart (10) + local 0
        assertEquals(80.0, s.duration, 0.1)                        // fingerprinted file seconds
        assertTrue(r.controller.journal.lines.any { it.type == "system" && it.command == "clip-located offset_s=7.30" })
        // sounding and snapshot position report episode time
        r.engine.position = DeckPosition(0, 5.0, 0, 0.0)
        r.engine.sound(r.engine.position)
        delay(10)
        val sounding = r.controller.journal.lines.last { it.type == "sounding" }
        assertEquals(15.0, sounding.seconds, 0.01)
        assertEquals(15.0, r.controller.snapshot().seconds, 0.01)
        // skip while playing discards the cut file and plays next
        r.controller.skip()
        eventually("next playing") { r.controller.snapshot().item == "next" }
        assertFalse(file.exists())
        val skipped = r.controller.journal.lines.first { it.type == "ended" && it.item == "c1" }
        assertEquals(DeckEnd.SKIPPED.wire, skipped.end)
    }

    @Test fun refusedAndUnusableClipsFailCleanlyNeverPlayRawAudio() = runBlocking {
        val (served, rec) = shifted()
        // refused: the served file is a different recording
        val f = ServedFile(synth(80.0, 99))
        val r = rig(f)
        assertTrue(r.controller.play(speech("s")))
        r.controller.enqueue(audio("next"))
        assertFalse(r.controller.play(clipItem(rec)))
        eventually("next after refusal") { r.controller.snapshot().item == "next" }
        val ended = r.controller.journal.lines.first { it.type == "ended" && it.item == "c1" }
        assertEquals(DeckEnd.FAILED.wire, ended.end)
        assertTrue(ended.reason.startsWith("clip locate failed:"))
        assertTrue(r.engine.played.none { it.id == "c1" })
        assertTrue(r.engine.played.any { it.id == "next" })

        // unusable clipRecord (malformed and without a usable fingerprint)
        val r2 = rig(ServedFile(served))
        assertTrue(r2.controller.play(speech("s2")))
        r2.controller.enqueue(audio("next2"))
        assertFalse(r2.controller.play(audio("bad").copy(id = "bad", clipRecord = "{not json")))
        eventually("next after unusable") { r2.controller.snapshot().item == "next2" }
        val ended2 = r2.controller.journal.lines.first { it.type == "ended" && it.item == "bad" }
        assertEquals(DeckEnd.FAILED.wire, ended2.end)
        assertEquals("clip fingerprint unusable", ended2.reason)
        assertTrue(r2.engine.played.none { it.id == "bad" })

        val noFp = """{"clip_id":"clip-0000000000c9","audio_url":"https://example.test/ep.mp3","start":10,"end":40}"""
        val r3 = rig(ServedFile(served))
        assertTrue(r3.controller.play(speech("s3")))
        r3.controller.enqueue(audio("next3"))
        assertFalse(r3.controller.play(audio("bad3").copy(id = "bad3", clipRecord = noFp)))
        eventually("next after unusable 3") { r3.controller.snapshot().item == "next3" }
        val ended3 = r3.controller.journal.lines.first { it.type == "ended" && it.item == "bad3" }
        assertEquals("clip fingerprint unusable", ended3.reason)
        assertTrue(r3.engine.played.none { it.id == "bad3" })
    }

    @Test fun skipAndWipeDuringLocateDiscardLateResult() = runBlocking {
        val (served, rec) = shifted()
        val gated = GatedFetch(served)
        val r = rig(gated)
        val job = r.controller.playAsync(clipItem(rec))
        r.controller.enqueue(audio("next"))
        gated.entered.await()
        r.controller.skip()
        job.join()
        eventually("next playing after skip") { r.controller.snapshot().item == "next" }
        assertEquals("c1", r.controller.journal.lines.first { it.type == "ended" && it.item == "c1" }.item)
        assertEquals(DeckEnd.SKIPPED.wire, r.controller.journal.lines.first { it.type == "ended" && it.item == "c1" }.end)
        gated.release()
        delay(30)
        assertTrue("a skipped clip is never started late", r.engine.played.none { it.id == "c1" })
        assertTrue(r.dir.listFiles().orEmpty().isEmpty())

        // wipe while locating
        val gated2 = GatedFetch(served)
        val r2 = rig(gated2)
        val job2 = r2.controller.playAsync(clipItem(rec, id = "c2"))
        gated2.entered.await()
        r2.controller.wipe()
        gated2.release()
        job2.join()
        assertNull(r2.controller.current)
        assertTrue(r2.controller.journal.lines.isEmpty())
        delay(30)
        assertTrue(r2.engine.played.none { it.id == "c2" })
        assertTrue(r2.dir.listFiles().orEmpty().isEmpty())
    }

    @Test fun pauseDuringLocateHoldsSilenceAndSeekMapsEpisodeSeconds() = runBlocking {
        val (served, rec) = shifted()
        val gated = GatedFetch(served)
        val r = rig(gated)
        val playing = r.controller.playAsync(clipItem(rec))
        gated.entered.await()
        r.controller.pause()
        assertEquals(DeckWhy.PAUSED_LISTENER.wire, r.controller.snapshot().why)
        gated.release()
        playing.join()
        eventually("located clip prepared") { r.engine.played.any { it.id == "c1" } }
        eventually("paused after locate") { r.engine.calls.contains("pause") }
        assertEquals(DeckWhy.PAUSED_LISTENER.wire, r.controller.snapshot().why)
        assertTrue(r.controller.journal.lines.none { it.type == "sounding" })
        r.controller.resumed()
        assertEquals(DeckWhy.PLAYING.wire, r.controller.snapshot().why)
        assertTrue(r.engine.calls.contains("resume"))
        r.controller.act("seekTo", 20.0)
        assertEquals("seek:10.0", r.engine.calls.last())
        delay(10)
        assertEquals(20.0, r.controller.snapshot().seconds, 0.01)
        r.controller.act("seekBy", 5.0)
        assertEquals("seekBy:5.0", r.engine.calls.last())
        delay(10)
        assertEquals(25.0, r.controller.snapshot().seconds, 0.01)
        r.controller.act("seekTo", 2.0)
        assertEquals("seek:0.0", r.engine.calls.last())
        r.controller.act("seekTo", 35.0)
        assertEquals("seek:25.0", r.engine.calls.last())
    }

    @Test fun repairedClipAndSuspendedContinuationUseMeasuredPrevious() = runBlocking {
        val (served, rec) = shifted()
        val r = rig(ServedFile(served))
        assertTrue(r.controller.play(clipItem(rec).copy(start = rec.start + 4.0)))
        eventually("cut") { r.engine.played.size == 1 }
        r.controller.act("seekStart")
        assertEquals("seek:0.0", r.engine.calls.last())
        val entered = CompletableDeferred<Unit>()
        val resume = CompletableDeferred<Unit>()
        r.engine.beforePlay = { entered.complete(Unit); resume.await() }
        r.controller.act("clearEnd")
        r.engine.ended()
        eventually("waiting") { entered.isCompleted }
        r.controller.remotePrevious()
        r.controller.act("seekBy", 5.0)
        resume.complete(Unit)
        eventually("episode seek") { r.engine.calls.lastOrNull() == "seek:22.3" }
    }

    @Test fun stoppedContinuationCannotReturnAsCurrent() = runBlocking {
        val (served, rec) = shifted()
        val r = rig(ServedFile(served))
        assertTrue(r.controller.play(clipItem(rec)))
        val entered = CompletableDeferred<Unit>()
        val resume = CompletableDeferred<Unit>()
        r.engine.beforePlay = { entered.complete(Unit); resume.await() }
        r.controller.act("clearEnd")
        r.engine.ended()
        eventually("waiting") { entered.isCompleted }
        r.controller.act("stop")
        resume.complete(Unit)
        eventually("stale episode stopped") { r.engine.played.size == 2 && r.engine.currentId == "" }
    }

    @Test fun keepListeningHandsOffAtMeasuredEndAndPreviousRestartsAtMeasuredStart() = runBlocking {
        val (served, rec) = shifted()
        val resolved = "https://cdn.example/redirected.mp3"
        val f = ServedFile(served, resolved = resolved)
        val r = rig(f)
        assertTrue(r.controller.play(clipItem(rec)))
        eventually("clip playing") { r.engine.played.size == 1 }
        val clipFile = File(java.net.URI(r.engine.played[0].url))
        val beforeCalls = r.engine.calls.toList()
        r.controller.act("clearEnd")
        assertEquals(beforeCalls, r.engine.calls)                   // never interrupts or restarts the local clip
        assertTrue(clipFile.exists())
        assertEquals("", r.controller.current?.clipRecord)          // a retry must not re-locate and restart the clip
        // the local cut reaches its end
        r.engine.ended()
        eventually("episode continued") { r.engine.played.size == 2 }
        val ep = r.engine.played[1]
        assertEquals("c1", ep.id)
        assertEquals(resolved, ep.url)
        assertEquals(rec.start + 7.3 + 30.0, ep.seconds, 0.2)      // clipEndInEpisode
        assertEquals(0.0, ep.start, 1e-9)
        assertEquals(0.0, ep.end, 1e-9)
        assertEquals("", ep.clipRecord)
        assertFalse(clipFile.exists())
        assertTrue(r.controller.journal.lines.none { it.type == "ended" && it.item == "c1" })
        assertEquals("c1", r.controller.snapshot().item)
        r.controller.act("seekStart")
        assertEquals("seek:17.3", r.engine.calls.last())
        r.controller.act("seekTo", 0.0)
        assertEquals("seek:0.0", r.engine.calls.last())
        // lock screen previous goes back to the measured clip start in the served episode
        r.controller.remotePrevious()
        assertEquals("seek:${10.0 + 7.3}", r.engine.calls.last())
        r.engine.position = DeckPosition(0, 60.0, 0, 80.0)
        r.engine.sound(r.engine.position)
        delay(10)
        r.engine.ended()
        eventually("continued clip finished") { r.controller.current == null }
        val ended = r.controller.journal.lines.first { it.type == "ended" && it.item == "c1" }
        assertEquals(DeckEnd.FINISHED.wire, ended.end)
        assertTrue(ended.rendered)

        // resolved URL fails: fallback to the record's audio URL; both fail: heard clip finishes and advances
        val r2 = rig(ServedFile(served, resolved = resolved))
        r2.engine.failUrls = setOf(resolved)
        assertTrue(r2.controller.play(clipItem(rec)))
        r2.controller.act("clearEnd")
        r2.engine.ended()
        eventually("fallback episode started") { r2.engine.played.any { it.url == "https://example.test/ep.mp3" } }
        val ep2 = r2.engine.played.last { it.url == "https://example.test/ep.mp3" }
        assertEquals(rec.start + 7.3 + 30.0, ep2.seconds, 0.2)
        assertEquals("c1", r2.controller.snapshot().item)

        val r3 = rig(ServedFile(served, resolved = resolved))
        r3.engine.failUrls = setOf(resolved, "https://example.test/ep.mp3")
        assertTrue(r3.controller.play(speech("s3")))
        r3.controller.enqueue(audio("next"))
        assertTrue(r3.controller.play(clipItem(rec)))
        r3.controller.act("clearEnd")
        r3.engine.ended()
        eventually("next plays after both episode attempts fail") { r3.controller.snapshot().item == "next" }
        val ended3 = r3.controller.journal.lines.first { it.type == "ended" && it.item == "c1" }
        assertEquals(DeckEnd.FINISHED.wire, ended3.end)
        assertTrue(ended3.rendered)
    }

    @Test fun seeksAndClearEndDuringLocateAreQueuedAndPreviousUsesMeasuredStart() = runBlocking {
        val (served, rec) = shifted()
        val gated = GatedFetch(served)
        val r = rig(gated)
        val playing = r.controller.playAsync(clipItem(rec))
        gated.entered.await()
        r.controller.act("seekTo", 20.0)
        r.controller.act("seekBy", 5.0)
        gated.release()
        playing.join()
        eventually("clip playing") { r.engine.played.any { it.id == "c1" } }
        val local = r.engine.played.first { it.id == "c1" }
        assertEquals(15.0, local.seconds, 0.2)                     // 25 episode - baseStart 10
        assertEquals(25.0, r.controller.snapshot().seconds, 0.5)

        val gated2 = GatedFetch(served)
        val r2 = rig(gated2)
        val p2 = r2.controller.playAsync(clipItem(rec, id = "c2"))
        gated2.entered.await()
        r2.controller.act("clearEnd")
        gated2.release()
        p2.join()
        eventually("clip playing after queued clearEnd") { r2.engine.played.any { it.id == "c2" } }
        assertEquals("", r2.controller.current?.clipRecord)
        assertTrue("clearEnd during locate must be queued, not sent to the stopped engine", r2.engine.calls.none { it == "clearEnd" })
        r2.engine.ended()
        eventually("episode continued after queued clearEnd") { r2.engine.played.size == 2 }
        assertEquals(rec.start + 7.3 + 30.0, r2.engine.played[1].seconds, 0.3)
        r2.controller.remotePrevious()
        assertEquals("seek:${rec.start + 7.3}", r2.engine.calls.last())
    }

    @Test fun prefetchIsBoundedToTheNextEligibleHeldClip() = runBlocking {
        val (served, rec) = shifted()
        val f = ServedFile(served)
        val r = rig(f)
        assertTrue(r.controller.play(speech("a")))
        r.controller.enqueue(clipItem(rec, id = "c1"))
        r.controller.enqueue(clipItem(rec, id = "c2"))
        r.controller.enqueue(clipItem(rec, id = "c3"))
        eventually("first prefetch done") { r.lines.any { it.contains("id=clip-c10000000000") && it.contains("ok=true") } }
        delay(50)
        assertEquals("only the next eligible held clip is prefetched", 1, f.calls)
        r.engine.ended()
        eventually("first clip playing") { r.engine.played.any { it.id == "c1" } }
        eventually("next held clip prefetched") { f.calls == 2 }
        delay(50)
        assertEquals("later held clips wait until they are next", 2, f.calls)
        assertTrue(r.lines.any { it.contains("id=clip-c20000000000") && it.contains("ok=true") })
        assertTrue(r.lines.none { it.contains("id=clip-c30000000000") })
    }

    @Test fun endingAClipKeepsANextPrefetchThatReusesTheSameClipId() = runBlocking {
        val (served, rec) = shifted()
        val f = ServedFile(served)
        val r = rig(f)
        val sharedRecord = clipRecordJSON(rec, "clip-0000000000aa", "https://example.test/ep.mp3")
        val first = clipItem(rec, id = "c1").copy(clipRecord = sharedRecord)
        val second = clipItem(rec, id = "c2").copy(clipRecord = sharedRecord)
        assertTrue(r.controller.play(speech("a")))
        r.engine.sound()
        delay(10)
        r.controller.enqueue(first)
        r.controller.enqueue(second)
        eventually("first prefetch done") { f.calls == 1 }
        r.engine.ended()
        eventually("first clip playing") { r.engine.played.any { it.id == "c1" } }
        r.engine.sound()
        delay(10)
        val firstFile = File(java.net.URI(r.engine.played.first { it.id == "c1" }.url))
        eventually("next same-id clip prefetched") { f.calls == 2 }
        eventually("second located file exists") { r.dir.listFiles().orEmpty().count { it.extension == "wav" } == 2 }
        val nextFile = r.dir.listFiles().orEmpty().first { it.extension == "wav" && it != firstFile }
        r.controller.skip()
        eventually("second clip playing") { r.engine.played.any { it.id == "c2" } }
        assertEquals("ending the old item must not discard the next same-id locate", 2, f.calls)
        assertTrue("the next prefetched file survives the old item's cleanup", nextFile.isFile)
        assertEquals(nextFile, File(java.net.URI(r.engine.played.first { it.id == "c2" }.url)))
    }

    @Test fun releaseCleansLocatedPrefetchFile() = runBlocking {
        val (served, rec) = shifted()
        val f = ServedFile(served)
        val r = rig(f)
        assertTrue(r.controller.play(speech("a")))
        r.controller.enqueue(clipItem(rec))
        eventually("prefetch done") { r.lines.any { it.contains("ok=true") } }
        assertTrue("prefetched clip file exists before release", r.dir.listFiles().orEmpty().any { it.extension == "wav" })
        r.controller.release()
        assertTrue("release removes located clip files", r.dir.listFiles().orEmpty().isEmpty())
    }

    @Test fun trimDropsPrefetchAndSkipRemovesActiveFile() = runBlocking {
        val (served, rec) = shifted()
        val f = ServedFile(served)
        val r = rig(f)
        assertTrue(r.controller.play(speech("a")))
        r.controller.enqueue(clipItem(rec))
        eventually("prefetch done") { r.lines.any { it.contains("ok=true") } }
        assertEquals(1, f.calls)
        assertEquals(1, r.dir.listFiles().orEmpty().count { it.extension == "wav" })
        r.controller.trim(0)
        eventually("prefetched file discarded on trim") { r.dir.listFiles().orEmpty().none { it.extension == "wav" } }

        val r2 = rig(ServedFile(served))
        assertTrue(r2.controller.play(speech("s2")))
        r2.controller.enqueue(audio("next"))
        assertTrue(r2.controller.play(clipItem(rec)))
        eventually("clip playing") { r2.engine.played.any { it.id == "c1" } }
        val file = File(java.net.URI(r2.engine.played.last().url))
        assertTrue(file.exists())
        r2.controller.skip()
        eventually("next playing") { r2.controller.snapshot().item == "next" }
        assertFalse(file.exists())
        assertEquals(DeckEnd.SKIPPED.wire, r2.controller.journal.lines.first { it.type == "ended" && it.item == "c1" }.end)
    }

    @Test fun remotePreviousDuringLocateOverridesPriorQueuedSeek() = runBlocking {
        val (served, rec) = shifted()
        val gated = GatedFetch(served)
        val r = rig(gated)
        val playing = r.controller.playAsync(clipItem(rec))
        gated.entered.await()
        r.controller.act("seekTo", 20.0)
        r.controller.act("seekBy", 5.0)
        r.controller.remotePrevious()
        val earlySeeks = r.engine.calls.filter { it.startsWith("seek:") }
        gated.release()
        playing.join()
        eventually("clip playing") { r.engine.played.any { it.id == "c1" } }
        val local = r.engine.played.first { it.id == "c1" }
        assertTrue("remotePrevious while locating is queued, not sent to the stopped engine: $earlySeeks", earlySeeks.isEmpty())
        assertEquals("queued Previous overrides the prior pending seek", 0.0, local.seconds, 1e-9)
        assertEquals(rec.start, r.controller.snapshot().seconds, 0.5)
    }

    @Test fun trimDropsSameClipIdDifferentOwnerPrefetchWhileActive() = runBlocking {
        val (served, rec) = shifted()
        val f = ServedFile(served)
        val r = rig(f)
        val sharedRecord = clipRecordJSON(rec, "clip-0000000000aa", "https://example.test/ep.mp3")
        val first = clipItem(rec, id = "c1").copy(clipRecord = sharedRecord)
        val second = clipItem(rec, id = "c2").copy(clipRecord = sharedRecord)
        assertTrue(r.controller.play(speech("a")))
        r.controller.enqueue(first)
        r.controller.enqueue(second)
        eventually("first prefetch done") { f.calls == 1 }
        r.engine.ended()
        eventually("first clip playing") { r.engine.played.any { it.id == "c1" } }
        val firstFile = File(java.net.URI(r.engine.played.first { it.id == "c1" }.url))
        eventually("next same-id clip prefetched") { f.calls == 2 }
        eventually("second located clip file exists") {
            r.dir.listFiles().orEmpty().count { it.extension == "wav" && it.name.startsWith("clip-") } == 2
        }
        r.controller.trim(0)
        eventually("trim discards the removed owner's same-id prefetch") {
            r.dir.listFiles().orEmpty().count { it.extension == "wav" && it.name.startsWith("clip-") } == 1
        }
        assertTrue("the active clip's own file remains", firstFile.isFile)
        assertEquals(listOf(firstFile.name), r.dir.listFiles().orEmpty().filter { it.extension == "wav" && it.name.startsWith("clip-") }.map { it.name })
    }

    @Test fun releaseClosesLocatorFetcherExecutors() = runBlocking {
        val worker = Executors.newSingleThreadExecutor { r -> Thread(r, "release-test-fetch").apply { isDaemon = true } }
        val watchdog = Executors.newSingleThreadScheduledExecutor { r -> Thread(r, "release-test-watchdog").apply { isDaemon = true } }
        val fetcher = HttpUrlClipFetcher(
            0, { System.currentTimeMillis() }, { url -> error("no connection expected: $url") }, worker, watchdog,
        )
        val r = rig(fetcher)
        try {
            r.controller.release()
            assertTrue("release closes the fetcher worker executor", worker.awaitTermination(2, TimeUnit.SECONDS))
            assertTrue("release closes the fetcher watchdog executor", watchdog.awaitTermination(2, TimeUnit.SECONDS))
        } finally {
            fetcher.close()
        }
    }

    @Test fun trimWhileSameClipIdPrefetchInFlightKeepsTheActiveClipFile() = runBlocking {
        val (served, rec) = shifted()
        val inner = ServedFile(served)
        val secondStarted = CompletableDeferred<Unit>()
        val releaseSecond = CompletableDeferred<Unit>()
        val calls = AtomicInteger(0)
        val fetcher = object : ClipRangeFetching {
            override suspend fun fetch(url: String, range: LongRange, deadlineSeconds: Double): ClipFetchResult {
                if (calls.incrementAndGet() == 2) {
                    secondStarted.complete(Unit)
                    releaseSecond.await()
                }
                return inner.fetch(url, range, deadlineSeconds)
            }
        }
        val r = rig(fetcher)
        val sharedRecord = clipRecordJSON(rec, "clip-0000000000aa", "https://example.test/ep.mp3")
        val first = clipItem(rec, id = "c1").copy(clipRecord = sharedRecord)
        val second = clipItem(rec, id = "c2").copy(clipRecord = sharedRecord)
        assertTrue(r.controller.play(speech("a")))
        r.controller.enqueue(first)
        r.controller.enqueue(second)
        eventually("first prefetch done") { inner.calls == 1 }
        r.engine.ended()
        eventually("first clip playing") { r.engine.played.any { it.id == "c1" } }
        val firstFile = File(java.net.URI(r.engine.played.first { it.id == "c1" }.url))
        secondStarted.await()
        r.controller.trim(0)
        releaseSecond.complete(Unit)
        delay(50)
        assertTrue("trimming the same-id prefetcher must not discard the active clip file", firstFile.isFile)
        assertEquals(
            "the trimmed prefetch leaves no second clip file",
            listOf(firstFile.name),
            r.dir.listFiles().orEmpty().filter { it.extension == "wav" && it.name.startsWith("clip-") }.map { it.name },
        )
    }
}
