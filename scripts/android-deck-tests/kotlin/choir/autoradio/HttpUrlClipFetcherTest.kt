package choir.autoradio

import java.io.ByteArrayOutputStream
import java.io.Closeable
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CopyOnWriteArrayList
import kotlin.concurrent.thread
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

/** The real Android/Java ranged fetcher over a local socket host: 206, refusal without reading, 416 total, redirects and one transient retry. */
class HttpUrlClipFetcherTest {
    private data class Reply(
        val status: Int,
        val headers: Map<String, String>,
        val body: ByteArray = ByteArray(0),
        val delayBeforeMs: Long = 0,
        val trickleMs: Long = 0,
    )

    private class Host(private val replies: List<Reply>) : Closeable {
        private val server = ServerSocket(0, 50, InetAddress.getByName("127.0.0.1"))
        val port: Int get() = server.localPort
        val requests = CopyOnWriteArrayList<String>()
        private val worker = thread(isDaemon = true) {
            for (reply in replies) {
                try {
                    server.accept().use { socket -> serve(socket, reply) }
                } catch (_: Exception) { break }
            }
        }

        private fun serve(socket: Socket, reply: Reply) {
            val input = socket.getInputStream()
            val head = ByteArrayOutputStream()
            var state = 0
            while (true) {
                val b = input.read()
                if (b < 0) break
                head.write(b)
                state = when {
                    b == '\r'.code && (state == 0 || state == 2) -> state + 1
                    b == '\n'.code && (state == 1 || state == 3) -> state + 1
                    else -> 0
                }
                if (state == 4) break
            }
            val request = head.toString(Charsets.US_ASCII.name())
            requests += request
            if (reply.delayBeforeMs > 0) Thread.sleep(reply.delayBeforeMs)
            val out = socket.getOutputStream()
            val headText = StringBuilder("HTTP/1.1 ${reply.status} X\r\n")
            for ((k, v) in reply.headers) headText.append(k).append(": ").append(v).append("\r\n")
            headText.append("Content-Length: ").append(reply.body.size).append("\r\nConnection: close\r\n\r\n")
            out.write(headText.toString().toByteArray(Charsets.US_ASCII))
            out.flush()
            if (reply.trickleMs > 0) {
                for (b in reply.body) {
                    out.write(b.toInt())
                    out.flush()
                    Thread.sleep(reply.trickleMs)
                }
            } else {
                out.write(reply.body)
                out.flush()
            }
        }

        override fun close() { runCatching { server.close() }; worker.join(2_000) }
    }

    @Test fun ranged206IsReturnedWithTotalAndFinalURL() = runBlocking {
        val body = ByteArray(1000) { (it % 251).toByte() }
        Host(listOf(Reply(206, mapOf("Content-Range" to "bytes 0-999/12345", "Content-Type" to "audio/mpeg"), body))).use { host ->
            val got = HttpUrlClipFetcher(retryBackoffMs = 0).fetch("http://127.0.0.1:${host.port}/ep.mp3", 0L..999L, 10.0)
            assertEquals(1000, got.bytes.size)
            assertEquals(body.toList(), got.bytes.toList())
            assertEquals(12345L, got.totalBytes)
            assertTrue(got.resolvedURL!!.contains("/ep.mp3"))
            val req = host.requests.single()
            assertTrue(req.contains("Range: bytes=0-999", ignoreCase = true))
            assertTrue(req.contains("Accept-Encoding: identity", ignoreCase = true))
        }
    }

    @Test fun a200AndAnErrorStatusAreRefusedAnd416KeepsItsTotal() = runBlocking {
        Host(listOf(Reply(200, mapOf("Content-Type" to "audio/mpeg"), ByteArray(2_000_000)))).use { host ->
            try {
                HttpUrlClipFetcher(retryBackoffMs = 0).fetch("http://127.0.0.1:${host.port}/ep.mp3", 0L..999L, 10.0)
                fail("a 200 was accepted")
            } catch (e: ClipFetchError) { assertEquals(200, e.status) }
            assertEquals(1, host.requests.size)
        }
        Host(listOf(Reply(416, mapOf("Content-Range" to "bytes */9876")))).use { host ->
            try {
                HttpUrlClipFetcher(retryBackoffMs = 0).fetch("http://127.0.0.1:${host.port}/ep.mp3", 5000L..5999L, 10.0)
                fail("a 416 was accepted")
            } catch (e: ClipFetchError) {
                assertEquals(416, e.status)
                assertEquals(9876L, e.totalBytes)
            }
            assertEquals(1, host.requests.size)
        }
    }

    @Test fun totalDeadlineBoundsATricklingBody() = runBlocking {
        val body = ByteArray(30) { (it % 251).toByte() }
        Host(listOf(Reply(206, mapOf("Content-Range" to "bytes 0-29/30"), body, trickleMs = 60))).use { host ->
            val started = System.nanoTime()
            try {
                HttpUrlClipFetcher(retryBackoffMs = 0).fetch("http://127.0.0.1:${host.port}/ep.mp3", 0L..29L, 0.25)
                fail("a trickling body outlived the total deadline")
            } catch (e: ClipFetchError) {
                assertTrue("expected deadline, got ${e.message}", e.message?.contains("deadline") == true)
            }
            val elapsedMs = (System.nanoTime() - started) / 1_000_000
            assertTrue("trickle deadline took ${elapsedMs} ms", elapsedMs < 1_200)
        }
    }

    @Test fun totalDeadlineIncludesTheRetryAttemptAndBackoff() = runBlocking {
        val body = ByteArray(10) { it.toByte() }
        Host(listOf(
            Reply(502, emptyMap()),
            Reply(206, mapOf("Content-Range" to "bytes 0-9/10"), body, delayBeforeMs = 250),
        )).use { host ->
            val started = System.nanoTime()
            try {
                HttpUrlClipFetcher(retryBackoffMs = 150).fetch("http://127.0.0.1:${host.port}/ep.mp3", 0L..9L, 0.35)
                fail("a retry outlived the fetch deadline")
            } catch (e: ClipFetchError) {
                assertTrue("expected deadline, got ${e.message}", e.message?.contains("deadline") == true)
            }
            val elapsedMs = (System.nanoTime() - started) / 1_000_000
            assertTrue("retry deadline took ${elapsedMs} ms", elapsedMs < 1_200)
        }
    }

    @Test fun redirectsPreserveRangeAndTransient502RetriesOnce() = runBlocking {
        val finalBody = ByteArray(10) { it.toByte() }
        Host(listOf(
            Reply(502, emptyMap()),
            Reply(206, mapOf("Content-Range" to "bytes 0-9/10"), finalBody),
        )).use { finalHost ->
            val target = "http://127.0.0.1:${finalHost.port}/final.mp3"
            Host(listOf(Reply(302, mapOf("Location" to target)), Reply(302, mapOf("Location" to target)))).use { host ->
                val got = HttpUrlClipFetcher(retryBackoffMs = 1).fetch("http://127.0.0.1:${host.port}/start.mp3", 0L..9L, 10.0)
                assertEquals(10, got.bytes.size)
                assertEquals(target, got.resolvedURL)
                assertEquals(2, host.requests.size)                    // one retry after the final host's 502
                assertTrue(host.requests.all { it.contains("Range: bytes=0-9", ignoreCase = true) })
                assertEquals(2, finalHost.requests.size)
                assertTrue(finalHost.requests.all { it.contains("Range: bytes=0-9", ignoreCase = true) })
            }
        }
    }
}
