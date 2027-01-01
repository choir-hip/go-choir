package exact.local.autoradio_deck

// On-device Mesm voice synthesis for local/autoradio-deck on Android.
// Runs the bundled publisher JS front end and import-free WebAssembly engines
// (Heart v3 + compact Phonon cast: Heart, Miles, Maeve, Hadley) inside one
// persistent offscreen Android WebView (Chromium/V8 WASM SIMD128, zero
// third-party native .so libraries -> 16 KiB page-size clean). Assets are
// served strictly from the APK's local assets/mesm tree via @JavascriptInterface.
import android.annotation.SuppressLint
import android.content.Context
import android.net.Uri
import android.os.Handler
import android.os.Looper
import android.util.Base64
import android.util.Log
import android.webkit.ConsoleMessage
import android.webkit.WebChromeClient
import android.webkit.WebMessage
import android.webkit.WebMessagePort
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.UUID
import java.util.concurrent.CompletableFuture
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.locks.ReentrantLock
import kotlin.concurrent.withLock
import kotlin.math.abs
import kotlin.math.log10
import kotlin.math.max
import kotlin.math.min
import kotlin.math.pow
import kotlin.math.roundToInt
import kotlin.math.tanh
import org.json.JSONObject

private data class MesmProfile(
    val gainDb: Double,
    val leadingSilenceMs: Double,
    val trailingGapScale: Double,
)

private object MesmProfiles {
    val compact = listOf("heart", "miles", "maeve", "hadley")
    private val map = mapOf(
        "heart" to MesmProfile(gainDb = 2.4, leadingSilenceMs = 20.0, trailingGapScale = 1.0),
        "miles" to MesmProfile(gainDb = 2.8, leadingSilenceMs = 20.0, trailingGapScale = 0.597),
        "maeve" to MesmProfile(gainDb = 1.4, leadingSilenceMs = 20.0, trailingGapScale = 0.756),
        "hadley" to MesmProfile(gainDb = 2.2, leadingSilenceMs = 20.0, trailingGapScale = 0.496),
    )

    fun normalize(raw: String): String {
        val v = raw.trim().lowercase()
        if (v.isEmpty() || v == "auto") return "auto"
        return if (v in compact) v else "heart"
    }

    fun of(voice: String): MesmProfile = map[voice] ?: map.getValue("heart")
}

private object MesmText {
    const val SAMPLE_RATE = 24_000
    const val FRAME = 240
    const val SILENT_PEAK = 0.005f
    private val ABBREV = Regex(
        """(?:^|[\s"“(])(?:Mr|Mrs|Ms|Dr|St|Jr|Sr|Prof|Rev|Gen|Gov|Sen|Rep|Capt|Lt|Col|Sgt|Adm|Mt|Ft|No|Nos|vs|etc|Inc|Ltd|Co|Corp|Bros|Jan|Feb|Mar|Apr|Jun|Jul|Aug|Sep|Sept|Oct|Nov|Dec|[A-Z]|(?:[A-Za-z]\.)+[A-Za-z])\.$"""
    )

    fun hasWords(s: String): Boolean = s.any { it.isLetterOrDigit() }

    fun firstLoud(y: FloatArray): Int? {
        for (i in y.indices) {
            val a = abs(y[i])
            if (a.isFinite() && a >= SILENT_PEAK) return i
        }
        return null
    }

    private val PUNCT = setOf('.', '!', '?', '…')
    private val CLOSERS = setOf('"', '”', '’', '\'', ')', ']')

    private fun splitParagraphs(text: String): List<String> {
        val normalized = text.replace("\r\n", "\n").replace('\r', '\n')
        val paras = ArrayList<String>()
        val current = ArrayList<String>()
        for (line in normalized.split('\n')) {
            val trimmed = line.trim()
            if (trimmed.isEmpty()) {
                if (current.isNotEmpty()) {
                    paras.add(current.joinToString(" "))
                    current.clear()
                }
            } else {
                current.add(trimmed)
            }
        }
        if (current.isNotEmpty()) paras.add(current.joinToString(" "))
        return paras
    }

    private fun splitParagraphSentences(paragraph: String): List<String> {
        val normalized = paragraph.trim().split(Regex("\\s+")).filter { it.isNotEmpty() }.joinToString(" ")
        if (normalized.isEmpty()) return emptyList()
        fun starter(c: Char): Boolean = c == '"' || c == '“' || c == '(' || c in 'A'..'Z' || c in '0'..'9'
        val pieces = ArrayList<String>()
        var start = 0
        var i = 0
        while (i < normalized.length) {
            if (normalized[i] in PUNCT) {
                var j = i + 1
                while (j < normalized.length && normalized[j] in CLOSERS) j++
                var k = j
                while (k < normalized.length && normalized[k].isWhitespace()) k++
                if (k > j && k < normalized.length && starter(normalized[k])) {
                    val part = normalized.substring(start, j).trim()
                    if (part.isNotEmpty()) pieces.add(part)
                    start = k
                    i = k
                    continue
                }
            }
            i++
        }
        if (start < normalized.length) {
            val part = normalized.substring(start).trim()
            if (part.isNotEmpty()) pieces.add(part)
        }
        val out = ArrayList<String>(pieces.size)
        for (p in pieces) {
            if (out.isNotEmpty() && ABBREV.containsMatchIn(out.last())) {
                out[out.lastIndex] = out.last() + " " + p
            } else {
                out.add(p)
            }
        }
        return out
    }

    fun splitSentences(text: String): List<String> {
        val out = ArrayList<String>()
        for (para in splitParagraphs(text)) {
            out.addAll(splitParagraphSentences(para))
        }
        return out
    }

    private fun hasTerminalPunct(s: String): Boolean {
        for (i in s.lastIndex downTo 0) {
            val c = s[i]
            if (c in CLOSERS) continue
            return c in PUNCT
        }
        return false
    }

    private fun joinChunk(acc: String, next: String): String {
        if (acc.isEmpty()) return next
        return if (hasTerminalPunct(acc)) "$acc $next" else "$acc. $next"
    }

    fun chunkSentences(text: String): List<String> {
        val sentences = splitSentences(text)
        if (sentences.size <= 1) return sentences
        val chunks = ArrayList<String>()
        var current = ""
        var count = 0
        for (sentence in sentences) {
            val isFirst = chunks.isEmpty()
            val maxSentences = if (isFirst) 2 else 3
            val maxChars = if (isFirst) 180 else 320
            if (count == 0) {
                current = sentence
                count = 1
                continue
            }
            val candidate = joinChunk(current, sentence)
            if (count < maxSentences && candidate.length <= maxChars) {
                current = candidate
                count += 1
            } else {
                chunks.add(current)
                current = sentence
                count = 1
            }
        }
        if (current.isNotEmpty()) chunks.add(current)
        return chunks
    }

    fun estimateSpeechSeconds(text: String): Double {
        val words = text.trim().split(Regex("\\s+")).count { it.isNotEmpty() }
        return if (words > 0) max(1.0, words.toDouble() / 2.5) else 0.0
    }

    private fun edges(y: FloatArray): Pair<Int, Int>? {
        if (y.size < FRAME) return null
        val blocks = y.size / FRAME
        val db = DoubleArray(blocks)
        var peak = Double.NEGATIVE_INFINITY
        for (b in 0 until blocks) {
            val o = b * FRAME
            var sum = 0.0
            for (i in o until o + FRAME) {
                val s = y[i].toDouble()
                sum += s * s
            }
            val v = 10.0 * log10(sum / FRAME + 1e-12)
            db[b] = v
            if (v > peak) peak = v
        }
        val floor = peak - 35.0
        var first = -1
        var last = -1
        for (b in db.indices) {
            if (db[b] > floor) {
                if (first < 0) first = b
                last = b
            }
        }
        if (first < 0 || last < 0) return null
        return Pair(first * FRAME, (last + 1) * FRAME)
    }

    private fun fadeIn(i: Int): Float = i.toFloat() / (FRAME - 1).toFloat()

    fun joinSentence(raw: FloatArray, index: Int, last: Boolean, profile: MesmProfile): FloatArray {
        var y = FloatArray(raw.size) { i -> val v = raw[i]; if (v.isFinite()) v else 0f }
        if (profile.trailingGapScale != 1.0) {
            val e = edges(y)
            if (e != null) {
                val lead = (profile.leadingSilenceMs / 1000.0 * SAMPLE_RATE).roundToInt()
                if (index > 0 && e.first > lead) {
                    y = y.copyOfRange(e.first - lead, y.size)
                    for (k in 0 until min(FRAME, y.size)) y[k] *= fadeIn(k)
                }
                val end = edges(y)?.second ?: y.size
                val keep = ((y.size - end) * profile.trailingGapScale).toInt()
                if (!last && keep < y.size - end) {
                    y = y.copyOfRange(0, end + keep)
                    for (k in 0 until min(FRAME, y.size)) y[y.size - 1 - k] *= fadeIn(k)
                }
            }
        }
        val gain = 10.0.pow(profile.gainDb / 20.0)
        for (i in y.indices) {
            val s = y[i].toDouble() * gain
            val a = abs(s)
            y[i] = if (a <= 0.9) {
                s.toFloat()
            } else {
                val sign = if (s < 0) -1.0 else if (s > 0) 1.0 else 0.0
                val lim = sign * (0.9 + 0.1 * tanh((a - 0.9) / 0.1))
                max(-1.0, min(1.0, lim)).toFloat()
            }
        }
        return y
    }

    fun writeWav16(pcm: FloatArray, out: File) {
        val dataBytes = pcm.size * 2
        val buf = ByteBuffer.allocate(44 + dataBytes).order(ByteOrder.LITTLE_ENDIAN)
        buf.put("RIFF".toByteArray(Charsets.US_ASCII))
        buf.putInt(36 + dataBytes)
        buf.put("WAVE".toByteArray(Charsets.US_ASCII))
        buf.put("fmt ".toByteArray(Charsets.US_ASCII))
        buf.putInt(16)
        buf.putShort(1) // PCM
        buf.putShort(1) // mono
        buf.putInt(SAMPLE_RATE)
        buf.putInt(SAMPLE_RATE * 2)
        buf.putShort(2)
        buf.putShort(16)
        buf.put("data".toByteArray(Charsets.US_ASCII))
        buf.putInt(dataBytes)
        for (s in pcm) {
            val clamped = max(-1.0f, min(1.0f, if (s.isFinite()) s else 0f))
            val i16 = (clamped * 32767.0f).roundToInt().coerceIn(-32768, 32767).toShort()
            buf.putShort(i16)
        }
        out.writeBytes(buf.array())
    }
}

class MesmDeckSynthesizer(private val app: Context) {
    private val main = Handler(Looper.getMainLooper())
    private val synthLock = ReentrantLock(true)
    private val samplePending = AtomicInteger(0)
    private val nextReqId = AtomicInteger(1)
    private val inflight = ConcurrentHashMap<Int, CompletableFuture<FloatArray>>()
    private val synthBuffers = ConcurrentHashMap<Int, StringBuilder>()
    private val cachedAssetBytes = ConcurrentHashMap<String, ByteArray>()
    private val rotLock = Any()
    private var rotationIndex = 0
    private val assignedVoice = LinkedHashMap<String, String>()

    @Volatile private var webView: WebView? = null
    @Volatile private var nativePort: WebMessagePort? = null
    @Volatile private var ready: CompletableFuture<Unit>? = null
    @Volatile private var destroyed = false

    private fun assetExists(path: String): Boolean = runCatching {
        app.assets.open(path).use { true }
    }.getOrDefault(false)

    fun isAvailable(): Boolean =
        assetExists("app_assets/mesm/v3/models/v3.pdn") &&
            assetExists("app_assets/mesm/v3/engine/pdn.wasm") &&
            assetExists("app_assets/mesm-glue/mesm.bundle.js")

    fun availableVoices(): List<String> {
        if (!isAvailable()) return emptyList()
        val out = ArrayList<String>()
        out.add("heart")
        if (assetExists("app_assets/mesm/pv/engine/pdn.wasm")) {
            for (v in MesmProfiles.compact) {
                if (v != "heart" && assetExists("app_assets/mesm/voices/$v.pdn")) out.add(v)
            }
        }
        return out
    }

    fun resolveVoice(itemId: String, requested: String): String {
        val avail = availableVoices()
        if (avail.isEmpty()) return "heart"
        val norm = MesmProfiles.normalize(requested)
        if (norm != "auto") return if (norm in avail) norm else "heart"
        synchronized(rotLock) {
            if (itemId.isNotEmpty()) {
                val kept = assignedVoice[itemId]
                if (kept != null && kept in avail) return kept
            }
            val chosen = avail[rotationIndex % avail.size]
            rotationIndex += 1
            if (itemId.isNotEmpty()) {
                if (assignedVoice.size >= 64) assignedVoice.clear()
                assignedVoice[itemId] = chosen
            }
            return chosen
        }
    }

    fun resetRotation() {
        synchronized(rotLock) {
            assignedVoice.clear()
            rotationIndex = 0
        }
    }

    private fun readAssetBase64(path: String): ByteArray? {
        val rel = path.trimStart('/')
        if (rel.isEmpty() || rel.contains("..")) return null
        val bytes = cachedAssetBytes[rel] ?: runCatching {
            app.assets.open("app_assets/mesm/$rel").use { it.readBytes() }
        }.getOrNull()?.also { loaded ->
            if (loaded.size <= 512 * 1024) cachedAssetBytes[rel] = loaded
        } ?: return null
        return Base64.encode(bytes, Base64.NO_WRAP)
    }

    private fun handlePortMessage(data: String) {
        if (data.startsWith("R:")) {
            val err = data.substring(2)
            Log.i("AutoradioMesm", "onReady err=${err.ifEmpty { "ok" }}")
            val d = ready ?: return
            if (err.isEmpty()) d.complete(Unit) else d.completeExceptionally(IllegalStateException(err))
            return
        }
        if (data.startsWith("C:")) {
            val sep = data.indexOf(':', 2)
            if (sep <= 2) return
            val reqId = data.substring(2, sep).toIntOrNull() ?: return
            if (!inflight.containsKey(reqId)) return
            val sb = synthBuffers.computeIfAbsent(reqId) { StringBuilder() }
            sb.append(data, sep + 1, data.length)
            return
        }
        if (data.startsWith("E:")) {
            val sep = data.indexOf(':', 2)
            if (sep <= 2) return
            val reqId = data.substring(2, sep).toIntOrNull() ?: return
            val err = data.substring(sep + 1)
            val sb = synthBuffers.remove(reqId)
            val d = inflight.remove(reqId) ?: return
            if (err.isNotEmpty()) {
                d.completeExceptionally(IllegalStateException(err))
                return
            }
            val b64 = sb?.toString().orEmpty()
            if (b64.isEmpty()) {
                d.complete(FloatArray(0))
                return
            }
            runCatching {
                val bytes = Base64.decode(b64, Base64.DEFAULT)
                val count = bytes.size / 4
                val floats = FloatArray(count)
                ByteBuffer.wrap(bytes).order(ByteOrder.LITTLE_ENDIAN).asFloatBuffer().get(floats)
                floats
            }.onSuccess { d.complete(it) }.onFailure { d.completeExceptionally(it) }
        }
    }

    private fun resetEngine() {
        ready?.cancel(true)
        ready = null
        val pending = inflight.values.toList()
        inflight.clear()
        synthBuffers.clear()
        pending.forEach { it.cancel(true) }
        val port = nativePort
        nativePort = null
        val wv = webView
        webView = null
        if (port != null || wv != null) {
            main.post {
                runCatching { port?.close() }
                runCatching { wv?.destroy() }
            }
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun ensureEngine(): WebView {
        if (destroyed) throw InterruptedException("Mesm synthesizer closed")
        ready?.let { existing ->
            if (existing.isDone && !existing.isCompletedExceptionally && !existing.isCancelled) {
                webView?.let { return it }
            }
        }
        resetEngine()
        val deferred = CompletableFuture<Unit>()
        ready = deferred
        val created = CompletableFuture<WebView>()
        main.post {
            if (destroyed) {
                val c = InterruptedException("Mesm synthesizer closed")
                deferred.completeExceptionally(c)
                created.completeExceptionally(c)
                return@post
            }
            try {
                val wv = WebView(app)
                wv.settings.javaScriptEnabled = true
                wv.settings.allowFileAccess = false
                wv.settings.allowContentAccess = false
                wv.settings.blockNetworkLoads = false
                wv.webChromeClient = object : WebChromeClient() {
                    override fun onConsoleMessage(msg: ConsoleMessage): Boolean {
                        Log.i("AutoradioMesm", "console[${msg.messageLevel()}]: ${msg.message()}")
                        return true
                    }
                }
                val html = """
                    <!doctype html><html><head><meta charset="utf-8"><script>
                    window.__mesmPort = null;
                    window.__mesmBootErr = '';
                    window.__mesmReadBase64 = function(p) {
                      var path = String(p).replace(/^\/+/, '');
                      var xhr = new XMLHttpRequest();
                      xhr.open('GET', 'https://mesm.local/mesm-b64/' + path, false);
                      xhr.send();
                      return xhr.status === 200 ? xhr.responseText : '';
                    };
                    window.__mesmSendResult = function(reqId, b64) {
                      if (!window.__mesmPort) return;
                      if (b64 && b64.length > 0) {
                        for (var i = 0; i < b64.length; i += 200000) {
                          window.__mesmPort.postMessage('C:' + reqId + ':' + b64.slice(i, i + 200000));
                        }
                      }
                      window.__mesmPort.postMessage('E:' + reqId + ':');
                    };
                    window.__mesmSendErr = function(reqId, err) {
                      if (window.__mesmPort) window.__mesmPort.postMessage('E:' + reqId + ':' + String(err || 'error'));
                    };
                    window.onerror = function(msg) {
                      window.__mesmBootErr = String(msg || 'script error');
                      if (window.__mesmPort) window.__mesmPort.postMessage('R:' + window.__mesmBootErr);
                    };
                    window.addEventListener('message', function(ev) {
                      if (ev.data === 'init' && ev.ports && ev.ports[0]) {
                        window.__mesmPort = ev.ports[0];
                        if (window.__mesmBootErr) {
                          window.__mesmPort.postMessage('R:' + window.__mesmBootErr);
                        } else if (typeof MesmNative === 'object' && MesmNative) {
                          window.__mesmPort.postMessage('R:');
                        } else {
                          window.__mesmPort.postMessage('R:MesmNative missing');
                        }
                      }
                    });
                    </script><script src="https://mesm.local/mesm.bundle.js"></script></head><body></body></html>
                """.trimIndent()
                wv.webViewClient = object : WebViewClient() {
                    override fun onPageFinished(view: WebView, url: String?) {
                        if (destroyed || url != "https://mesm.local/index.html") return
                        val channel = view.createWebMessageChannel()
                        val port = channel[0]
                        nativePort = port
                        port.setWebMessageCallback(object : WebMessagePort.WebMessageCallback() {
                            override fun onMessage(p: WebMessagePort, message: WebMessage) {
                                handlePortMessage(message.data ?: "")
                            }
                        })
                        view.postWebMessage(WebMessage("init", arrayOf(channel[1])), Uri.parse("https://mesm.local"))
                    }

                    override fun shouldInterceptRequest(
                        view: WebView,
                        request: WebResourceRequest,
                    ): WebResourceResponse {
                        val url = request.url
                        val headers = mapOf("Access-Control-Allow-Origin" to "*")
                        if (url.scheme == "https" && url.host == "mesm.local") {
                            val path = url.path.orEmpty()
                            if (path == "/index.html") {
                                return WebResourceResponse(
                                    "text/html",
                                    "utf-8",
                                    200,
                                    "OK",
                                    headers,
                                    ByteArrayInputStream(html.toByteArray(Charsets.UTF_8))
                                )
                            }
                            if (path == "/mesm.bundle.js") {
                                return runCatching {
                                    WebResourceResponse(
                                        "application/javascript",
                                        "utf-8",
                                        200,
                                        "OK",
                                        headers,
                                        app.assets.open("app_assets/mesm-glue/mesm.bundle.js")
                                    )
                                }.getOrElse {
                                    WebResourceResponse("text/plain", "utf-8", 404, "Not Found", emptyMap(), ByteArrayInputStream(ByteArray(0)))
                                }
                            }
                            if (path.startsWith("/mesm-b64/")) {
                                val rel = path.removePrefix("/mesm-b64/")
                                val b64 = readAssetBase64(rel)
                                if (b64 != null) {
                                    return WebResourceResponse(
                                        "text/plain",
                                        "us-ascii",
                                        200,
                                        "OK",
                                        headers,
                                        ByteArrayInputStream(b64)
                                    )
                                }
                                return WebResourceResponse("text/plain", "utf-8", 404, "Not Found", emptyMap(), ByteArrayInputStream(ByteArray(0)))
                            }
                        }
                        return WebResourceResponse("text/plain", "utf-8", 403, "Forbidden", emptyMap(), ByteArrayInputStream(ByteArray(0)))
                    }
                }
                wv.loadUrl("https://mesm.local/index.html")
                webView = wv
                created.complete(wv)
            } catch (t: Throwable) {
                deferred.completeExceptionally(t)
                created.completeExceptionally(t)
            }
        }
        return try {
            val wv = created.get(30_000L, TimeUnit.MILLISECONDS)
            deferred.get(30_000L, TimeUnit.MILLISECONDS)
            wv
        } catch (t: Throwable) {
            resetEngine()
            throw t
        }
    }

    private fun synthSentence(wv: WebView, sentence: String, voice: String, rate: Double): FloatArray {
        val reqId = nextReqId.getAndIncrement()
        val deferred = CompletableFuture<FloatArray>()
        inflight[reqId] = deferred
        val vJson = JSONObject.quote(voice)
        val tJson = JSONObject.quote(sentence)
        val speed = rate.coerceIn(0.5, 3.0)
        val js = """
            (function(){
              try {
                MesmNative.selectVoice($vJson);
                MesmNative.synthBase64($vJson, $tJson, $speed).then(
                  function(b64){ window.__mesmSendResult($reqId, b64 || ''); },
                  function(e){ window.__mesmSendErr($reqId, String(e && e.stack || e)); }
                );
              } catch(e) {
                window.__mesmSendErr($reqId, String(e && e.stack || e));
              }
            })();
        """.trimIndent()
        main.post {
            if (destroyed || webView !== wv) {
                inflight.remove(reqId)?.cancel(true)
                synthBuffers.remove(reqId)
            } else {
                wv.evaluateJavascript(js, null)
            }
        }
        return try {
            deferred.get(90_000L, TimeUnit.MILLISECONDS)
        } catch (t: Throwable) {
            // Reset WebView JS context on timeout/interrupt so cancelled synthesis cannot
            // overlap with the next synthLock caller's selectVoice/synthBase64 call.
            resetEngine()
            throw t
        } finally {
            inflight.remove(reqId)
            synthBuffers.remove(reqId)
        }
    }

    companion object {
        fun splitSentences(text: String): List<String> = MesmText.splitSentences(text)
        fun chunkSentences(text: String): List<String> = MesmText.chunkSentences(text)
        fun estimateSpeechSeconds(text: String): Double = MesmText.estimateSpeechSeconds(text)
    }

    private fun synthSentenceWithPriority(
        sentence: String,
        voiceId: String,
        rate: Double,
        isCancelled: () -> Boolean,
        highPriority: Boolean,
    ): FloatArray {
        if (!highPriority) {
            while (samplePending.get() > 0) {
                if (isCancelled() || Thread.currentThread().isInterrupted) {
                    throw InterruptedException("cancelled")
                }
                Thread.sleep(15L)
            }
        }
        return synthLock.withLock {
            if (isCancelled() || Thread.currentThread().isInterrupted) {
                throw InterruptedException("cancelled")
            }
            val wv = ensureEngine()
            synthSentence(wv, sentence, voiceId, rate)
        }
    }

    fun synthesizeStreaming(
        itemId: String,
        text: String,
        voice: String,
        rate: Double = 1.0,
        startChunk: Int = 0,
        isCancelled: () -> Boolean,
        waitForDemand: () -> Boolean = { true },
        onChunk: (Int, Int, File, Double) -> Unit,
    ) {
        if (!isAvailable()) throw IllegalStateException("Mesm assets missing")
        val voiceId = resolveVoice(itemId, voice)
        val profile = MesmProfiles.of(voiceId)
        val chunks = MesmText.chunkSentences(text)
        if (chunks.isEmpty()) throw IllegalStateException("Empty text")
        if (startChunk >= chunks.size) return
        val chunkSentences = chunks.map { MesmText.splitSentences(it) }
        val totalSentences = chunkSentences.sumOf { it.size }
        val hasWords = chunks.any { MesmText.hasWords(it) }
        val dir = File(app.cacheDir, "autoradio-deck").apply { mkdirs() }

        // Acquire synthLock per sentence (never across the whole article) so high-priority
        // voice previews preempt immediately after the current sentence (~300ms).
        // Use global sentence indices in joinSentence so chunk seams never leave untrimmed
        // trailing + leading silence, and honor waitForDemand backpressure to avoid heating.
        var anySounded = startChunk > 0
        var silentRun = 0
        var globalSentenceIndex = 0
        for (c in 0 until startChunk) globalSentenceIndex += chunkSentences[c].size
        for (chunkIdx in startChunk until chunks.size) {
            if (isCancelled() || Thread.currentThread().isInterrupted) throw InterruptedException("cancelled")
            if (chunkIdx > 0 && !waitForDemand()) throw InterruptedException("cancelled")
            val sentences = chunkSentences[chunkIdx]
            val parts = ArrayList<FloatArray>(sentences.size)
            var totalSamples = 0
            for (sentence in sentences) {
                val idx = globalSentenceIndex
                globalSentenceIndex += 1
                if (isCancelled() || Thread.currentThread().isInterrupted) throw InterruptedException("cancelled")
                if (!MesmText.hasWords(sentence)) continue
                val raw = synthSentenceWithPriority(sentence, voiceId, rate, isCancelled, highPriority = false)
                if (isCancelled() || Thread.currentThread().isInterrupted) throw InterruptedException("cancelled")
                if (MesmText.firstLoud(raw) == null) {
                    silentRun += 1
                    if (silentRun >= 3) throw IllegalStateException("Three silent Mesm sentences")
                    continue
                }
                silentRun = 0
                anySounded = true
                val shaped = MesmText.joinSentence(raw, idx, idx == totalSentences - 1, profile)
                if (shaped.isNotEmpty()) {
                    parts.add(shaped)
                    totalSamples += shaped.size
                }
            }
            if (isCancelled() || Thread.currentThread().isInterrupted) throw InterruptedException("cancelled")
            if (totalSamples > 0) {
                val joined = FloatArray(totalSamples)
                var offset = 0
                for (p in parts) {
                    p.copyInto(joined, offset)
                    offset += p.size
                }
                val file = File(dir, "mesm-chunk-${UUID.randomUUID()}.wav")
                MesmText.writeWav16(joined, file)
                if (isCancelled() || Thread.currentThread().isInterrupted) {
                    file.delete()
                    throw InterruptedException("cancelled")
                }
                val seconds = totalSamples.toDouble() / MesmText.SAMPLE_RATE.toDouble()
                onChunk(chunkIdx, chunks.size, file, seconds)
            }
        }
        if (hasWords && !anySounded) throw IllegalStateException("Mesm made no sound")
    }

    fun synthesizeToWav(
        itemId: String,
        text: String,
        voice: String,
        rate: Double = 1.0,
        highPriority: Boolean = false,
        sentenceIndex: Int = 0,
        totalSentences: Int? = null,
    ): File {
        if (!isAvailable()) throw IllegalStateException("Mesm assets missing")
        val voiceId = resolveVoice(itemId, voice)
        val profile = MesmProfiles.of(voiceId)
        val sentences = MesmText.splitSentences(text)
        if (sentences.isEmpty()) throw IllegalStateException("Empty text")
        val effectiveTotal = max(totalSentences ?: (sentenceIndex + sentences.size), sentenceIndex + sentences.size)
        val hasWords = sentences.any { MesmText.hasWords(it) }

        if (highPriority) samplePending.incrementAndGet()
        val pcm = try {
            val chunks = ArrayList<FloatArray>(sentences.size)
            var total = 0
            var sounded = false
            var silentRun = 0
            for ((index, sentence) in sentences.withIndex()) {
                if (Thread.currentThread().isInterrupted) throw InterruptedException("cancelled")
                if (!MesmText.hasWords(sentence)) continue
                val raw = synthSentenceWithPriority(
                    sentence = sentence,
                    voiceId = voiceId,
                    rate = rate,
                    isCancelled = { Thread.currentThread().isInterrupted },
                    highPriority = highPriority,
                )
                if (MesmText.firstLoud(raw) == null) {
                    silentRun += 1
                    if (silentRun >= 3) throw IllegalStateException("Three silent Mesm sentences")
                    continue
                }
                silentRun = 0
                sounded = true
                val globalIdx = sentenceIndex + index
                val shaped = MesmText.joinSentence(raw, globalIdx, globalIdx == effectiveTotal - 1, profile)
                if (shaped.isNotEmpty()) {
                    chunks.add(shaped)
                    total += shaped.size
                }
            }
            if (hasWords && !sounded) throw IllegalStateException("Mesm made no sound")
            val joined = FloatArray(total)
            var offset = 0
            for (c in chunks) {
                c.copyInto(joined, offset)
                offset += c.size
            }
            joined
        } finally {
            if (highPriority) samplePending.decrementAndGet()
        }

        if (pcm.isEmpty()) throw IllegalStateException("Empty Mesm audio")
        val dir = File(app.cacheDir, "autoradio-deck").apply { mkdirs() }
        val file = File(dir, "mesm-${UUID.randomUUID()}.wav")
        MesmText.writeWav16(pcm, file)
        return file
    }

    fun destroy() {
        destroyed = true
        resetEngine()
    }
}
