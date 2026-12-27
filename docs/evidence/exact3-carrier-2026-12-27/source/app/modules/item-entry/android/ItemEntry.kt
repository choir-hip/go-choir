package exact.local.item_entry

import dev.exact.sdui.*
import dev.exact.sduidemo.VectorChartView
import android.util.Log
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.SeekBar
import android.widget.TextView
import exact.android.ExactModule
import exact.android.ExactModuleContext
import exact.android.ExactNativeEvents
import exact.android.ExactNativeFactory
import exact.android.ExactNativeInstance
import java.io.DataInputStream
import java.io.DataOutputStream
import java.io.IOException
import java.net.InetSocketAddress
import java.net.Socket
import java.nio.ByteBuffer
import java.security.MessageDigest

fun exactModule(context: ExactModuleContext): ExactModule = object : ExactModule(context) {
    override val views = mapOf(
        "item-entry" to ExactNativeFactory { module, props, events -> ItemEntry(module, props, events) },
    )
}

private class Snapshot(val data: ByteArray, val days: Int, val label: String)
private class Built(val rc: Int, val bridge: ExactSduiBridge?, val tree: ExactSduiTreeView?, val slider: SeekBar?)
private class HttpResponse(val status: Int, val body: ByteArray)

private class ItemEntry(module: ExactModule, props: Map<String, String>, events: ExactNativeEvents) : ExactNativeInstance(events) {
    private val ctx = module.androidContext
    override val view = LinearLayout(ctx).apply { orientation = LinearLayout.VERTICAL }
    private val key = requireNotNull(props["keyName"])
    private val id = if (key == "article") 1 else 2
    private val file = android.util.AtomicFile(java.io.File(ctx.noBackupFilesDir, "carrier-v1-$key"))
    private var activeBridge: ExactSduiBridge? = null
    private var activeTree: ExactSduiTreeView? = null
    private var activeSlider: SeekBar? = null
    private var activeData: ByteArray? = null
    private var activeLabel = "none"
    private var lastTick: String = props["refreshTick"] ?: "0"
    private var lastStatus = ""
    private var seq = 0
    @Volatile private var closed = false

    private fun log(line: String) {
        Log.i(TAG, "pid=${android.os.Process.myPid()} key=$key $line")
    }

    private fun findSlider(v: View): SeekBar? {
        if (v is SeekBar) return v
        if (v is ViewGroup) for (i in 0 until v.childCount) findSlider(v.getChildAt(i))?.let { return it }
        return null
    }

    private fun findTotal(v: View): String? {
        if (v is TextView && v !is android.widget.Button) {
            val raw = v.text?.toString()?.trim() ?: ""
            val t = if (raw.isNotEmpty() && raw.all { it.isDigit() }) raw
                else raw.substringAfterLast(": ").trim().takeIf { it.isNotEmpty() && it.all { c -> c.isDigit() } } ?: ""
            if (t.isNotEmpty()) return t
        }
        if (v is ViewGroup) for (i in 0 until v.childCount) findTotal(v.getChildAt(i))?.let { return it }
        return null
    }

    private fun build(data: ByteArray, days: Int, label: String): Built {
        if (data.isEmpty() || data.size > 65536) return Built(-100, null, null, null)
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
        val rc = bridge.mountSandboxedWidget(2, id.toLong(), hash, data, "Unavailable")
        log("mount bytes=${data.size} rc=$rc days=$days")
        if (rc != 0) {
            bridge.close()
            return Built(rc, null, null, null)
        }
        val cell = bridge.setWidgetNumberCell(2, 0, days.toDouble())
        if (cell != 0) {
            log("cell rc=$cell days=$days")
            bridge.close()
            return Built(cell, null, null, null)
        }
        if (!tree.refreshFromBridge()) {
            log("refresh failed")
            bridge.close()
            return Built(-101, null, null, null)
        }
        val slider = findSlider(tree)
        if (slider == null || slider.progress != days - 1) {
            log("slider mismatch progress=${slider?.progress} days=$days")
            bridge.close()
            return Built(-102, null, null, null)
        }
        return Built(0, bridge, tree, slider)
    }

    private fun persist(data: ByteArray, days: Int, label: String): Boolean {
        return runCatching {
            val out = file.startWrite()
            try {
                val stream = DataOutputStream(out)
                stream.writeInt(1)
                stream.writeUTF(key)
                stream.writeInt(days)
                stream.writeInt(data.size)
                stream.write(data)
                stream.writeUTF(label)
                stream.flush()
                file.finishWrite(out)
            } catch (e: Exception) {
                file.failWrite(out)
                throw e
            }
            log("saved days=$days bytes=${data.size} label=$label")
            true
        }.getOrElse {
            log("save failed ${it.message}")
            false
        }
    }

    private fun loadSnapshot(): Snapshot? = runCatching {
        if (!file.baseFile.exists()) return@runCatching null
        DataInputStream(file.openRead()).use { input ->
            require(input.readInt() == 1)
            require(input.readUTF() == key)
            val days = input.readInt()
            val len = input.readInt()
            require(days in 1..30 && len in 1..65536)
            val data = ByteArray(len)
            input.readFully(data)
            val label = input.readUTF()
            require(input.read() == -1)
            Snapshot(data, days, label)
        }
    }.getOrElse {
        log("restore invalid ${it.message}")
        null
    }

    private fun emitTotal(reason: String) {
        val total = findTotal(activeTree ?: return) ?: return
        log("emit total reason=$reason total=$total")
        events.event("entered", total)
    }

    private fun setStatus(status: String, reason: String) {
        lastStatus = status
        log("status reason=$reason text=$status")
        events.event("status", status)
    }

    private fun onUserEdit() {
        val data = activeData ?: return
        val days = (activeSlider?.progress ?: return) + 1
        persist(data, days, activeLabel)
        emitTotal("slider")
        setStatus("Edited $days days · saved", "edit")
        log("slider days=$days total=${findTotal(activeTree ?: return)}")
    }

    private fun install(built: Built, data: ByteArray, days: Int, label: String, save: Boolean) {
        val tree = built.tree ?: return
        val slider = built.slider ?: return
        activeTree?.let { view.removeView(it) }
        activeBridge?.close()
        activeBridge = built.bridge
        activeTree = tree
        activeSlider = slider
        activeData = data
        activeLabel = label
        view.removeAllViews()
        view.addView(tree, LinearLayout.LayoutParams(-1, -1))
        slider.setOnTouchListener { _, e ->
            if (e.actionMasked == MotionEvent.ACTION_UP) {
                tree.postDelayed({ if (!closed && activeTree === tree) onUserEdit() }, 80)
            }
            false
        }
        if (save) persist(data, days, label)
    }

    init {
        ExactSduiBridge.loadLibrary("sdui_android")
        log("init bytes-prop=${props["prompt"]} tick=$lastTick")
        val snap = loadSnapshot()
        if (snap != null) {
            val built = build(snap.data, snap.days, snap.label)
            if (built.rc == 0 && built.tree != null) {
                install(built, snap.data, snap.days, snap.label, save = false)
                log("restored label=${snap.label} bytes=${snap.data.size} days=${snap.days} total=${findTotal(built.tree!!)}")
                view.post {
                    if (!closed) {
                        emitTotal("restore")
                        setStatus("Restored ${snap.label} · ${snap.days} days", "restore")
                    }
                }
            } else {
                log("restore failed rc=${built.rc} bytes=${snap.data.size} days=${snap.days}")
            }
        } else {
            log("restore none")
        }
        view.postDelayed({ if (!closed) fetch("auto") }, 300)
    }

    private fun httpGet(): HttpResponse {
        Socket().use { s ->
            s.connect(InetSocketAddress("127.0.0.1", 18950), 1200)
            s.soTimeout = 4000
            val out = s.getOutputStream()
            out.write("GET /$key HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\nCache-Control: no-cache\r\n\r\n".toByteArray())
            out.flush()
            val raw = s.getInputStream().readBytes()
            var sep = -1
            for (i in 0..raw.size - 4) {
                if (raw[i] == 13.toByte() && raw[i + 1] == 10.toByte() && raw[i + 2] == 13.toByte() && raw[i + 3] == 10.toByte()) {
                    sep = i
                    break
                }
            }
            if (sep < 0) throw IOException("no header")
            val header = String(raw, 0, sep, Charsets.ISO_8859_1)
            val status = header.lineSequence().first().split(" ").getOrNull(1)?.toIntOrNull() ?: -1
            val body = if (sep + 4 <= raw.size) raw.copyOfRange(sep + 4, raw.size) else ByteArray(0)
            return HttpResponse(status, body)
        }
    }

    private fun fetch(reason: String) {
        val request = ++seq
        log("fetch start reason=$reason path=/$key")
        Thread {
            val result = runCatching { httpGet() }
            view.post {
                if (closed || request != seq) {
                    log("fetch stale request=$request seq=$seq")
                    return@post
                }
                val response = result.getOrNull()
                if (response == null) {
                    val err = result.exceptionOrNull()
                    log("fetch error reason=$reason error=${err?.message}")
                    setStatus("Offline · no new revision", "offline")
                    return@post
                }
                if (response.status != 200) {
                    log("fetch http reason=$reason status=${response.status}")
                    setStatus("HTTP ${response.status} · kept revision", "http")
                    return@post
                }
                val data = response.body
                val days = activeSlider?.progress?.plus(1) ?: 3
                val sha4 = MessageDigest.getInstance("SHA-256").digest(data).take(4).joinToString("") { "%02x".format(it) }
                val label = "rev ${data.size}B $sha4"
                log("fetch response reason=$reason bytes=${data.size} sha4=$sha4 days=$days")
                val built = build(data, days, label)
                if (built.rc != 0 || built.tree == null) {
                    log("rejected reason=$reason rc=${built.rc} bytes=${data.size} kept=$activeLabel total=${findTotal(activeTree ?: return@post)}")
                    setStatus("Rejected rc ${built.rc} · kept revision", "reject")
                    return@post
                }
                install(built, data, days, label, save = true)
                log("accepted reason=$reason bytes=${data.size} days=$days total=${findTotal(built.tree!!)}")
                emitTotal("accept-$reason")
                setStatus("Live ${data.size}B · $days days", "live")
            }
        }.start()
    }

    override fun setProps(props: Map<String, String>) {
        val tick = props["refreshTick"] ?: return
        if (tick != lastTick) {
            log("tick changed $lastTick->$tick")
            lastTick = tick
            fetch("tick $tick")
        }
    }

    override fun destroy() {
        closed = true
        activeTree?.let { view.removeView(it) }
        activeBridge?.close()
    }

    companion object {
        private const val TAG = "PortCarrier"
    }
}
