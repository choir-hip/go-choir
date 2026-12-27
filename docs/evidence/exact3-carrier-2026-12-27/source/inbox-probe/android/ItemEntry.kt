package exact.local.item_entry

import android.media.MediaPlayer
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.util.Log
import android.view.View
import android.view.ViewGroup
import android.widget.EditText
import android.widget.LinearLayout
import exact.android.ExactModule
import exact.android.ExactModuleContext
import exact.android.ExactNativeEvents
import exact.android.ExactNativeFactory
import exact.android.ExactNativeInstance
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.net.InetSocketAddress
import java.net.Socket
import kotlin.math.sin

fun exactModule(context: ExactModuleContext): ExactModule = object : ExactModule(context) {
    override val views = mapOf(
        "item-entry" to ExactNativeFactory { module, props, events -> InboxProbe(module, props, events) },
    )
}

private class InboxProbe(module: ExactModule, initialProps: Map<String, String>, events: ExactNativeEvents) : ExactNativeInstance(events) {
    private val ctx = module.androidContext
    override val view = LinearLayout(ctx).apply {
        orientation = LinearLayout.VERTICAL
        layoutParams = ViewGroup.LayoutParams(1, 1)
    }
    private val handler = Handler(Looper.getMainLooper())
    private val client = "moto"
    private val logFile = File(ctx.filesDir, "inbox-probe-$client.txt")
    private var logLines: MutableList<String> = mutableListOf()
    private var latest: Map<String, String> = initialProps
    private var latestLayout: String = initialProps["layout"] ?: "1"
    private var latestDraft: String = initialProps["draft"] ?: ""
    private var lastSeenLayout: String = initialProps["layout"] ?: "1"
    private var lastSeq: String = initialProps["seq"] ?: "0"
    @Volatile private var closed = false
    private var started = false
    private var pollInFlight = false
    private var pollFailing = false
    private var pollFirstLogged = false
    private var player: MediaPlayer? = null
    private var lastTickLog = 0L
    private var startedAt = 0L

    private fun nowMs(): Long = System.currentTimeMillis()

    private fun log(line: String) {
        val entry = "ms=${nowMs()} pid=${android.os.Process.myPid()} client=$client $line"
        Log.i("InboxProbe", entry)
        logLines.add(entry)
        if (logLines.size > 2500) logLines = logLines.takeLast(1800).toMutableList()
        runCatching { logFile.writeText(logLines.joinToString("\n")) }
    }

    private fun emit(name: String, value: String) {
        events.event(name, value)
    }

    private fun focusDesc(): String {
        val f = view.rootView.findFocus()
        return when (f) {
            is EditText -> "EditText[aria=${f.contentDescription}] text=${f.text} sel=${f.selectionStart}"
            null -> "none"
            else -> f.javaClass.simpleName
        }
    }

    private fun httpGetJson(path: String): String {
        Socket().use { s ->
            s.connect(InetSocketAddress("127.0.0.1", 18960), 400)
            s.soTimeout = 1500
            val out = s.getOutputStream()
            out.write("GET $path HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n\r\n".toByteArray())
            out.flush()
            val raw = s.getInputStream().readBytes()
            var sep = -1
            for (i in 0..raw.size - 4) {
                if (raw[i] == 13.toByte() && raw[i + 1] == 10.toByte() && raw[i + 2] == 13.toByte() && raw[i + 3] == 10.toByte()) {
                    sep = i
                    break
                }
            }
            if (sep < 0) throw java.io.IOException("no header")
            val header = String(raw, 0, sep, Charsets.ISO_8859_1)
            val status = header.lineSequence().first().split(" ").getOrNull(1)?.toIntOrNull() ?: -1
            if (status != 200) throw java.io.IOException("HTTP $status")
            return String(raw, sep + 4, raw.size - sep - 4, Charsets.UTF_8)
        }
    }

    private fun schedulePoll(delay: Long) {
        if (closed) return
        handler.postDelayed({ pollOnce() }, delay)
    }

    private fun pollOnce() {
        if (closed || pollInFlight) return
        pollInFlight = true
        Thread {
            val result = runCatching { JSONObject(httpGetJson("/probe/layout")).optString("layout", "1") }
            handler.post {
                if (closed) return@post
                pollInFlight = false
                val layout = result.getOrNull()
                if (layout == null) {
                    if (!pollFailing) {
                        pollFailing = true
                        log("poll error ${result.exceptionOrNull()?.message}")
                    }
                } else {
                    if (pollFailing) log("poll recovered")
                    pollFailing = false
                    if (!pollFirstLogged) {
                        pollFirstLogged = true
                        log("poll first layout=$layout")
                    }
                    if (layout != lastSeenLayout) {
                        lastSeenLayout = layout
                        log("poll layout=$layout focus=${focusDesc()}")
                        emit("layoutVersion", layout)
                    }
                }
                schedulePoll(300)
            }
        }.start()
    }

    private fun ensureToneFile(): File {
        val f = File(ctx.filesDir, "inbox-tone.wav")
        if (f.exists() && f.length() > 44) return f
        val sampleRate = 44100
        val count = sampleRate * 4
        val bytes = ByteArrayOutputStream()
        fun ascii(s: String) = bytes.write(s.toByteArray(Charsets.US_ASCII))
        fun le16(v: Int) {
            bytes.write(v and 0xff)
            bytes.write((v ushr 8) and 0xff)
        }
        fun le32(v: Int) {
            bytes.write(v and 0xff)
            bytes.write((v ushr 8) and 0xff)
            bytes.write((v ushr 16) and 0xff)
            bytes.write((v ushr 24) and 0xff)
        }
        val dataSize = count * 2
        ascii("RIFF"); le32(36 + dataSize); ascii("WAVE")
        ascii("fmt "); le32(16); le16(1); le16(1); le32(sampleRate); le32(sampleRate * 2); le16(2); le16(16)
        ascii("data"); le32(dataSize)
        for (i in 0 until count) {
            val sample = (sin(2.0 * Math.PI * 440.0 * i / sampleRate) * 0.2 * 32767.0).toInt()
            le16(sample)
        }
        f.writeBytes(bytes.toByteArray())
        return f
    }

    private fun startPlayback() {
        try {
            if (player == null) {
                val p = MediaPlayer()
                p.setDataSource(ensureToneFile().absolutePath)
                p.isLooping = true
                p.prepare()
                player = p
            }
            val p = player!!
            p.start()
            startedAt = SystemClock.elapsedRealtime()
            log("playback start isPlaying=${p.isPlaying} duration=${p.duration} focus=${focusDesc()}")
            emit("playingState", if (p.isPlaying) "true" else "false")
            if (p.isPlaying) startTick()
        } catch (e: Exception) {
            log("playback error ${e.message}")
            emit("playingState", "false")
        }
    }

    private fun startTick() {
        handler.removeCallbacks(tickRunnable)
        lastTickLog = 0
        handler.postDelayed(tickRunnable, 150)
    }

    private val tickRunnable = object : Runnable {
        override fun run() {
            if (closed) return
            val p = player ?: return
            val elapsed = (SystemClock.elapsedRealtime() - startedAt).toInt().coerceAtLeast(0)
            val mpPos = p.currentPosition.coerceAtLeast(0)
            emit("position", elapsed.toString())
            val now = nowMs()
            if (now - lastTickLog >= 500) {
                lastTickLog = now
                log("playback tick elapsed=$elapsed mpPos=$mpPos isPlaying=${p.isPlaying} focus=${focusDesc()}")
            }
            handler.postDelayed(this, 150)
        }
    }

    private fun stopPlayback() {
        val p = player
        if (p == null) {
            log("playback stop ignored")
            return
        }
        val elapsed = (SystemClock.elapsedRealtime() - startedAt).toInt().coerceAtLeast(0)
        handler.removeCallbacks(tickRunnable)
        runCatching { p.pause(); p.seekTo(0) }
        log("playback stop elapsed=$elapsed focus=${focusDesc()}")
        emit("position", elapsed.toString())
        emit("playingState", "false")
    }

    private fun start() {
        if (started) return
        started = true
        log("boot control=0")
        schedulePoll(250)
    }

    override fun setProps(props: Map<String, String>) {
        latest = props
        val layout = props["layout"] ?: "1"
        if (layout != latestLayout) {
            latestLayout = layout
            lastSeenLayout = layout
            log("layoutProp layout=$layout draft=${props["draft"] ?: ""} playing=${props["playFlag"] ?: "false"} focus=${focusDesc()}")
            handler.postDelayed({
                if (!closed) log("focusCheck layout=$layout propLayout=$latestLayout draftProp=${latest["draft"] ?: ""} focus=${focusDesc()}")
            }, 450)
        }
        latestDraft = props["draft"] ?: ""
        val seq = props["seq"] ?: "0"
        if (seq != lastSeq) {
            lastSeq = seq
            val cmd = props["command"] ?: ""
            log("command $cmd seq=$seq focus=${focusDesc()}")
            when (cmd) {
                "play" -> startPlayback()
                "stop" -> stopPlayback()
                "" -> {}
                else -> log("unknown command $cmd")
            }
        }
    }

    init {
        log("init key=${initialProps["keyName"] ?: ""} layout=$latestLayout")
        handler.postDelayed({ if (!closed) start() }, 300)
    }

    override fun destroy() {
        log("destroy wasPlaying=${player?.isPlaying == true}")
        closed = true
        handler.removeCallbacksAndMessages(null)
        runCatching { player?.stop() }
        runCatching { player?.release() }
        player = null
    }
}
