package exact.local.speech_synthesis

// Android TextToSpeech is the platform voice boundary. Render one private
// file for Exact's audio element, which owns media focus and the service.
import android.content.Context
import android.os.Handler
import android.os.Looper
import android.speech.tts.TextToSpeech
import android.speech.tts.UtteranceProgressListener
import exact.android.ExactModuleContext
import java.io.File
import java.util.Locale
import java.util.UUID
import kotlin.coroutines.Continuation
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlin.coroutines.suspendCoroutine

private fun ExactModuleContext.reader() = service(Reader::class.java) { Reader() }

suspend fun renderSpeech(context: ExactModuleContext, text: String, lang: String, keep: String): SpeechFile {
    val reader = context.reader()
    val id = UUID.randomUUID().toString()
    return suspendCoroutine { reply ->
        reader.main.post {
            val app = context.androidContext?.applicationContext
            if (app == null) reply.resumeWithException(IllegalStateException("Speech request retired"))
            else reader.start(app, text, lang, id, reply, keep)
        }
        context.onStop { reader.main.post { reader.cancelPending(id) } }
    }
}

suspend fun cancelSpeech(context: ExactModuleContext) {
    val reader = context.reader()
    suspendCoroutine<Unit> { reply ->
        reader.main.post { reply.resumeWith(runCatching { reader.stop() }) }
    }
}

private class Reader : UtteranceProgressListener(), AutoCloseable {
    val main = Handler(Looper.getMainLooper())
    private var engine: TextToSpeech? = null
    private var initializing = false
    private var closed = false
    private var retained: File? = null
    private var file: File? = null
    private var request: Request? = null
    private data class Request(
        val id: String, val text: String, val lang: String, val reply: Continuation<SpeechFile>
    )

    fun start(app: Context, text: String, lang: String, id: String, reply: Continuation<SpeechFile>, keep: String) {
        retained?.delete()
        retained = null
        if (request == null && file != null && keep == "app:/tmp/autoradio/${file?.name}") {
            retained = file
            file = null
        }
        discardWriter()
        request = Request(id, text, lang, reply)
        try {
            check(!closed && text.isNotEmpty())
            val dir = File(app.cacheDir, "tmp/autoradio")
            check(dir.isDirectory || dir.mkdirs())
            dir.listFiles()?.filter { it.extension == "wav" && it != retained }?.forEach { it.delete() }
            // Bind look-ahead output to its retained predecessor. Both IDs
            // come from this writer, never from caller-supplied paths.
            val previous = retained?.nameWithoutExtension?.substringBefore('_')
            file = File(dir, if (previous == null) "$id.wav" else "${id}_$previous.wav")
            if (engine == null) {
                initializing = true
                engine = TextToSpeech(app) { result ->
                    main.post {
                        // A retired engine can reply after the next Play.
                        if (closed || request?.id != id) return@post
                        initializing = false
                        if (result == TextToSpeech.SUCCESS) write()
                        else {
                            engine?.shutdown()
                            engine = null
                            discardWriter()
                        }
                    }
                }
            } else if (!initializing) write()
        } catch (e: Exception) {
            discardWriter()
        }
    }

    private fun write() {
        val active = request ?: return
        try {
            val voice = checkNotNull(engine)
            check(voice.setOnUtteranceProgressListener(this) == TextToSpeech.SUCCESS)
            check(voice.setLanguage(Locale.forLanguageTag(active.lang)) >= 0)
            check(voice.synthesizeToFile(active.text, null, checkNotNull(file), active.id) == TextToSpeech.SUCCESS)
        } catch (e: Exception) {
            discardWriter()
        }
    }

    override fun onStart(id: String) {}
    override fun onError(id: String) = end(id, false)
    override fun onStop(id: String, interrupted: Boolean) = end(id, false)
    override fun onDone(id: String) = end(id, true)

    private fun end(id: String, completed: Boolean) {
        main.post {
            val active = request ?: return@post
            if (active.id != id) return@post
            val output = file
            if (!completed || output == null || output.length() <= 44) {
                discardWriter()
                return@post
            }
            request = null
            active.reply.resume(SpeechFile("app:/tmp/autoradio/" + output.name))
        }
    }

    fun cancelPending(id: String) {
        if (request?.id == id) discardWriter()
    }

    fun stop() {
        discardWriter()
        retained?.delete()
        retained = null
    }

    private fun discardWriter() {
        val pending = request
        request = null
        if (initializing) {
            initializing = false
            engine?.shutdown()
            engine = null
        } else if (pending != null) engine?.stop()
        file?.delete()
        file = null
        pending?.reply?.resumeWithException(IllegalStateException("Voice unavailable or interrupted"))
    }

    override fun close() {
        if (Looper.myLooper() != Looper.getMainLooper()) {
            main.post { close() }
            return
        }
        closed = true
        stop()
        engine?.shutdown()
        engine = null
    }
}
