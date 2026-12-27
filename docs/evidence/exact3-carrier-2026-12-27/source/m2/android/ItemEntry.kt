package exact.local.item_entry

import dev.exact.sdui.*
import dev.exact.sduidemo.VectorChartView
import android.util.Log
import android.view.View
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.SeekBar
import exact.android.ExactModule
import exact.android.ExactModuleContext
import exact.android.ExactNativeEvents
import exact.android.ExactNativeFactory
import exact.android.ExactNativeInstance
import org.json.JSONArray
import org.json.JSONObject
import java.io.DataInputStream
import java.io.DataOutputStream
import java.io.File
import java.net.InetSocketAddress
import java.net.Socket
import java.nio.ByteBuffer
import java.security.MessageDigest

fun exactModule(context: ExactModuleContext): ExactModule = object : ExactModule(context) {
    override val views = mapOf(
        "item-entry" to ExactNativeFactory { module, props, events -> ItemEntry(module, props, events) },
    )
}

private class HttpRes(val status: Int, val body: ByteArray)
private class PlotTree(val bridge: ExactSduiBridge, val tree: ExactSduiTreeView)

private class ItemEntry(module: ExactModule, initialProps: Map<String, String>, events: ExactNativeEvents) : ExactNativeInstance(events) {
    private val ctx = module.androidContext
    override val view = LinearLayout(ctx).apply { orientation = LinearLayout.VERTICAL }
    private val client = "moto"
    private val snapshotFile = File(ctx.filesDir, "studio-v1-$client.json")
    private val historyFile = File(ctx.filesDir, "studio-v1-$client.dev.log")
    private var state: JSONObject? = null
    private var frameBytes: ByteArray? = null
    private var offlinePending = false
    private var plot: PlotTree? = null
    private var lastSeq: String = initialProps["seq"] ?: "0"
    private var lastTitleProp: String = ""
    private var latest: Map<String, String> = initialProps
    private var booted = false
    @Volatile private var closed = false
    private var history: MutableList<String> = mutableListOf()

    private fun nowMs(): Long = System.currentTimeMillis()
    private fun log(line: String) {
        Log.i("Studio", "pid=${android.os.Process.myPid()} client=$client $line")
        history.add("ms=${nowMs()} $line")
        if (history.size > 400) history = history.takeLast(300).toMutableList()
        runCatching { historyFile.writeText(history.joinToString("\n")) }
    }

    private fun emit(name: String, value: String) {
        events.event(name, value)
    }

    private fun docOf(json: JSONObject): JSONObject = json.getJSONObject("doc")

    private fun currentDoc(s: JSONObject): JSONObject {
        val branch = s.optJSONObject("branch")
        return docOf(if (branch != null) branch else s.getJSONObject("upstream"))
    }

    private fun emitAll() {
        val s = state ?: return
        val up = s.getJSONObject("upstream")
        val udoc = docOf(up)
        val doc = currentDoc(s)
        emit("loadedTitle", doc.optString("title"))
        emit("loadedLede", doc.optString("lede"))
        emit("loadedCaption", doc.optString("caption"))
        emit("loadedChartFirst", doc.optBoolean("chartFirst").toString())
        emit("loadedCompact", doc.optBoolean("compact").toString())
        val branch = s.optJSONObject("branch")
        emit("loadedBase", branch?.optInt("baseVersion")?.toString() ?: "0")
        emit("upstreamTitle", udoc.optString("title"))
        emit("upstreamLede", udoc.optString("lede"))
        emit("upstreamCaption", udoc.optString("caption"))
        emit("upstreamChartFirst", udoc.optBoolean("chartFirst").toString())
        emit("upstreamCompact", udoc.optBoolean("compact").toString())
        emit("upstreamVersion", up.optInt("version").toString())
        val prop = s.optJSONObject("proposal")
        val ps = if (prop == null) "none" else {
            val msg = prop.optString("message")
            prop.optString("status") + if (msg.isEmpty()) "" else " · $msg"
        }
        emit("proposalState", ps)
        log("emitState title=${doc.optString("title")} base=${branch?.optInt("baseVersion") ?: 0} upstream=${up.optInt("version")} proposal=$ps")
    }

    private fun setStatus(text: String) {
        log("status $text")
        emit("status", text)
    }

    private fun saveLocal() {
        runCatching {
            val snap = JSONObject()
            snap.put("state", state ?: JSONObject.NULL)
            snap.put("frame", frameBytes?.let { android.util.Base64.encodeToString(it, 0) } ?: JSONObject.NULL)
            snap.put("offlinePending", offlinePending)
            snapshotFile.writeText(snap.toString())
        }.onFailure { log("saveLocal failed ${it.message}") }
    }

    private fun loadLocal(): Boolean {
        if (!snapshotFile.exists()) { log("restore none"); return false }
        return runCatching {
            val snap = JSONObject(snapshotFile.readText())
            state = if (snap.isNull("state")) null else snap.getJSONObject("state")
            frameBytes = if (snap.isNull("frame")) null else android.util.Base64.decode(snap.getString("frame"), 0)
            offlinePending = snap.optBoolean("offlinePending")
            frameBytes?.let { installPlot(it) }
            log("restore local state=${state != null} frame=${frameBytes?.size ?: 0} offlinePending=$offlinePending")
            true
        }.getOrElse { log("restore failed ${it.message}"); false }
    }

    private fun installPlot(data: ByteArray) {
        runCatching {
            val bridge = ExactSduiBridge(1L, 0L, ctx.resources.displayMetrics.heightPixels.toFloat())
            val tree = ExactSduiTreeView(ctx, ExactSduiTreeView.Profile.SANDBOXED, bridge, 2)
            val factory = ExactSduiTreeView.ChartHostFactory { c ->
                object : ExactSduiTreeView.ChartHost {
                    private val chart = VectorChartView(c)
                    override fun getView() = chart
                    override fun setVectorWire(wire: ByteArray) { chart.setVectorWire(wire) }
                    override fun setScrubEnabled(enabled: Boolean) { chart.setScrubEnabled(enabled) }
                }
            }
            tree.setChartHostFactory(factory)
            tree.setLeafVectorHostFactory(factory)
            val hash = ByteBuffer.wrap(MessageDigest.getInstance("SHA-256").digest(data)).long
            if (bridge.mountSandboxedWidget(2, 1L, hash, data, "Unavailable") != 0) { log("plot mount failed"); return }
            bridge.setWidgetNumberCell(2, 0, 3.0)
            if (!tree.refreshFromBridge()) { log("plot refresh failed"); return }
            view.removeAllViews()
            view.addView(tree, LinearLayout.LayoutParams(-1, -1))
            plot = PlotTree(bridge, tree)
            log("plot installed bytes=${data.size}")
        }.onFailure { log("plot install error ${it.message}") }
    }

    private fun http(method: String, path: String, body: JSONObject?): HttpRes {
        Socket().use { s ->
            s.connect(InetSocketAddress("127.0.0.1", 18950), 1500)
            s.soTimeout = 5000
            val payload = body?.toString()?.toByteArray() ?: ByteArray(0)
            val head = StringBuilder()
            head.append("$method $path HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n")
            if (body != null) {
                head.append("Content-Type: application/json\r\nContent-Length: ${payload.size}\r\n")
            }
            head.append("\r\n")
            val out = s.getOutputStream()
            out.write(head.toString().toByteArray())
            if (payload.isNotEmpty()) out.write(payload)
            out.flush()
            val raw = s.getInputStream().readBytes()
            var sep = -1
            for (i in 0..raw.size - 4) {
                if (raw[i] == 13.toByte() && raw[i + 1] == 10.toByte() && raw[i + 2] == 13.toByte() && raw[i + 3] == 10.toByte()) { sep = i; break }
            }
            if (sep < 0) throw java.io.IOException("no header")
            val header = String(raw, 0, sep, Charsets.ISO_8859_1)
            val status = header.lineSequence().first().split(" ").getOrNull(1)?.toIntOrNull() ?: -1
            val bytes = if (sep + 4 <= raw.size) raw.copyOfRange(sep + 4, raw.size) else ByteArray(0)
            return HttpRes(status, bytes)
        }
    }

    private fun applyState(st: JSONObject, status: String, offline: Boolean = false) {
        state = st
        offlinePending = offline
        saveLocal()
        emitAll()
        val branch = st.optJSONObject("branch")
        val doc = currentDoc(st)
        val up = st.getJSONObject("upstream")
        log("stateApplied docTitle=${doc.optString("title")} base=${branch?.optInt("baseVersion") ?: 0} upstream=${up.optInt("version")}")
        setStatus(status)
    }

    private fun loadRemote(reason: String) {
        log("fetchState start reason=$reason")
        Thread {
            val result = runCatching {
                val stRes = http("GET", "/studio/state?client=$client", null)
                if (stRes.status != 200) throw java.io.IOException("state status ${stRes.status}")
                var frame = frameBytes
                if (frame == null) {
                    val fr = http("GET", "/frame", null)
                    if (fr.status == 200) frame = fr.body else log("frame fetch failed status=${fr.status}")
                }
                Pair(JSONObject(String(stRes.body)), frame)
            }
            view.post {
                if (closed) return@post
                val pair = result.getOrNull()
                if (pair == null) {
                    log("fetchState error reason=$reason ${result.exceptionOrNull()?.message}")
                    setStatus(if (state == null) "Offline · no data" else "Offline · showing local fork")
                    return@post
                }
                if (frameBytes == null && pair.second != null) {
                    frameBytes = pair.second
                    installPlot(pair.second!!)
                }
                val st = pair.first
                val branch = st.optJSONObject("branch")
                val up = st.getJSONObject("upstream")
                val msg = if (branch != null) "Fork saved · base v${branch.optInt("baseVersion")} · upstream v${up.optInt("version")}" else "Upstream v${up.optInt("version")} loaded"
                applyState(st, msg)
            }
        }.start()
    }

    private fun docFromProps(): JSONObject {
        val d = JSONObject()
        d.put("title", latest["title"] ?: "")
        d.put("lede", latest["lede"] ?: "")
        d.put("caption", latest["caption"] ?: "")
        d.put("chartFirst", (latest["chartFirst"] ?: "false") == "true")
        d.put("compact", (latest["compact"] ?: "false") == "true")
        return d
    }

    private fun postBranch(doc: JSONObject, rebase: Boolean, baseHint: String, reason: String) {
        log("postBranch start reason=$reason rebase=$rebase baseHint=$baseHint")
        val body = JSONObject()
        body.put("client", client)
        body.put("doc", doc)
        if (rebase) body.put("rebase", true)
        if (baseHint != "0" && baseHint.isNotEmpty()) body.put("baseHint", baseHint)
        Thread {
            val result = runCatching { http("POST", "/studio/branch", body) }
            view.post {
                if (closed) return@post
                val res = result.getOrNull()
                if (res == null) {
                    log("postBranch network reason=$reason ${result.exceptionOrNull()?.message}")
                    val cur = state
                    if (cur != null) {
                        val st = JSONObject(cur.toString())
                        val existing = st.optJSONObject("branch")
                        if (existing != null) {
                            existing.put("version", existing.optInt("version") + 1)
                            existing.put("doc", doc)
                            if (rebase && baseHint.toIntOrNull() == st.getJSONObject("upstream").optInt("version")) {
                                existing.put("baseVersion", st.getJSONObject("upstream").optInt("version"))
                            }
                        } else {
                            val b = JSONObject()
                            b.put("owner", client)
                            b.put("version", 1)
                            b.put("baseVersion", baseHint.toIntOrNull() ?: st.getJSONObject("upstream").optInt("version"))
                            b.put("doc", doc)
                            st.put("branch", b)
                        }
                        applyState(st, "Offline · fork saved locally", offline = true)
                    } else setStatus("Offline · no data")
                    return@post
                }
                if (res.status == 200) {
                    val st = JSONObject(String(res.body))
                    val branch = st.optJSONObject("branch")
                    val up = st.getJSONObject("upstream")
                    val msg = if (reason == "merge") "Merged upstream v${up.optInt("version")} into fork · base v${branch?.optInt("baseVersion") ?: 0}" else "Fork saved on this computer · base v${branch?.optInt("baseVersion") ?: 0}"
                    applyState(st, msg)
                    return@post
                }
                if (res.status == 409) {
                    log("postBranch stale_base reason=$reason")
                    val err = JSONObject(String(res.body))
                    val st = err.optJSONObject("state")
                    if (st != null) applyState(st, "Stale base · upstream v${st.getJSONObject("upstream").optInt("version")}") else setStatus("Stale base · upstream v${err.optInt("upstreamVersion")}")
                    return@post
                }
                if (res.status == 403) {
                    val err = JSONObject(String(res.body))
                    setStatus("Refused · ${err.optString("error")}")
                    log("postBranch refused reason=$reason err=${err.optString("error")}")
                    return@post
                }
                log("postBranch unexpected status=${res.status}")
                setStatus("Save failed · HTTP ${res.status}")
            }
        }.start()
    }

    private fun postProposal() {
        log("postProposal start")
        Thread {
            val result = runCatching { http("POST", "/studio/proposal", JSONObject().put("client", client)) }
            view.post {
                if (closed) return@post
                val res = result.getOrNull()
                if (res == null) {
                    log("postProposal network ${result.exceptionOrNull()?.message}")
                    setStatus("Offline · fork kept; not submitted")
                    return@post
                }
                if (res.status == 200) {
                    applyState(JSONObject(String(res.body)), "Submitted for approval")
                    return@post
                }
                if (res.status == 409) {
                    log("postProposal stale_base")
                    val err = JSONObject(String(res.body))
                    val st = err.optJSONObject("state")
                    if (st != null) applyState(st, "Stale base · upstream v${st.getJSONObject("upstream").optInt("version")}") else setStatus("Stale base · upstream v${err.optInt("upstreamVersion")}")
                    return@post
                }
                log("postProposal unexpected status=${res.status}")
                setStatus("Submit failed · HTTP ${res.status}")
            }
        }.start()
    }

    private fun execute(command: String) {
        when (command) {
            "refresh" -> {
                val b = state?.optJSONObject("branch")
                if (offlinePending && b != null) postBranch(docOf(b), false, b.optInt("baseVersion").toString(), "sync") else loadRemote("refresh")
            }
            "save" -> postBranch(docFromProps(), false, latest["baseVersion"] ?: "0", "save")
            "merge" -> postBranch(docFromProps(), true, latest["baseVersion"] ?: "0", "merge")
            "submit" -> postProposal()
            else -> log("unknown command $command")
        }
    }

    init {
        ExactSduiBridge.loadLibrary("sdui_android")
        log("init key=${initialProps["keyName"]} seq=$lastSeq")
        loadLocal()
        if (state != null) {
            emitAll()
            setStatus("Restored local data")
        }
        view.postDelayed({
            if (closed) return@postDelayed
            if (!booted) {
                booted = true
                val b = state?.optJSONObject("branch")
                if (offlinePending && b != null) {
                    log("boot syncing offline fork base=${b.optInt("baseVersion")}")
                    postBranch(docOf(b), false, b.optInt("baseVersion").toString(), "sync")
                } else loadRemote("boot")
            }
        }, 250)
    }

    override fun setProps(props: Map<String, String>) {
        latest = props
        val title = props["title"] ?: ""
        if (title != lastTitleProp) {
            lastTitleProp = title
            log("titleProp title=$title ms=${nowMs()}")
        }
        val seq = props["seq"] ?: return
        if (seq != lastSeq) {
            lastSeq = seq
            val command = props["command"] ?: ""
            log("command $command seq=$seq")
            execute(command)
        }
    }

    override fun destroy() {
        closed = true
        plot?.bridge?.close()
    }
}
