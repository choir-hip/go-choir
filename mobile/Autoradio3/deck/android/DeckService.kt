package exact.local.autoradio_deck

// Native Android media-playback foreground service boundary.
// Required so Autoradio playback continues across story boundaries while
// backgrounded or locked and exposes Play/Pause/Next controls via MediaSession.
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.media.MediaMetadata
import android.media.session.MediaController
import android.media.session.MediaSession
import android.media.session.PlaybackState
import android.os.Handler
import android.os.Looper

class DeckService : Service() {
    companion object {
        private const val CHANNEL_ID = "autoradio_deck"
        private const val NOTIFICATION_ID = 2026
        const val EXTRA_TOKEN = "session"
        const val ACTION_PLAY = "exact.local.autoradio_deck.PLAY"
        const val ACTION_PAUSE = "exact.local.autoradio_deck.PAUSE"
        const val ACTION_NEXT = "exact.local.autoradio_deck.NEXT"
        const val ACTION_STOP = "exact.local.autoradio_deck.STOP"
    }

    private val main = Handler(Looper.getMainLooper())
    private var controller: MediaController? = null
    private var observer: MediaController.Callback? = null
    private var wasPlaying = true
    private var shown: List<Any?>? = null
    private var lastStart = 0
    private val expire = Runnable { controller?.transportControls?.stop() }

    override fun onBind(intent: Intent?) = null

    @Suppress("DEPRECATION")
    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        lastStart = startId
        val token = intent?.getParcelableExtra<MediaSession.Token>(EXTRA_TOKEN)
        if (token == null) {
            stopSelf(startId)
            return START_NOT_STICKY
        }
        val action = intent.action
        if (action != null) {
            val current = controller
            if (current == null) {
                stopSelf(startId)
            } else if (current.sessionToken == token) {
                when (action) {
                    ACTION_PLAY -> current.transportControls.play()
                    ACTION_PAUSE -> current.transportControls.pause()
                    ACTION_NEXT -> current.transportControls.skipToNext()
                    ACTION_STOP -> current.transportControls.stop()
                }
            }
            return START_NOT_STICKY
        }
        detach()
        val next = MediaController(this, token)
        controller = next
        val callback = object : MediaController.Callback() {
            override fun onSessionDestroyed() {
                if (controller !== next) return
                detach()
                stopSelf(lastStart)
            }

            override fun onPlaybackStateChanged(state: PlaybackState?) = show(next, starting = false)
            override fun onMetadataChanged(metadata: MediaMetadata?) = show(next, starting = false)
        }
        observer = callback
        next.registerCallback(callback)
        getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel(CHANNEL_ID, "Autoradio Playback", NotificationManager.IMPORTANCE_LOW)
        )
        show(next, starting = true)
        if (next.playbackState == null) stopSelf(startId)
        return START_NOT_STICKY
    }

    private fun pending(requestCode: Int, action: String, token: MediaSession.Token): PendingIntent =
        PendingIntent.getService(
            this,
            requestCode,
            Intent(this, DeckService::class.java).setAction(action).putExtra(EXTRA_TOKEN, token),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )

    @Suppress("DEPRECATION")
    private fun show(current: MediaController, starting: Boolean) {
        if (current !== controller) return
        val pb = current.playbackState
        val playing = pb?.state == PlaybackState.STATE_PLAYING || pb?.state == PlaybackState.STATE_BUFFERING
        val metadata = current.metadata
        val title = metadata?.getString(MediaMetadata.METADATA_KEY_TITLE).orEmpty().ifEmpty { "Autoradio" }
        val artist = metadata?.getString(MediaMetadata.METADATA_KEY_ARTIST).orEmpty().ifEmpty { "Choir" }
        val hasNext = ((pb?.actions ?: 0L) and PlaybackState.ACTION_SKIP_TO_NEXT) != 0L
        val nextKey = listOf(title, artist, playing, hasNext)
        if (!starting && nextKey == shown) return
        shown = nextKey

        val toggleAction = if (playing) ACTION_PAUSE else ACTION_PLAY
        val toggleIcon = if (playing) android.R.drawable.ic_media_pause else android.R.drawable.ic_media_play
        val toggleLabel = if (playing) "Pause" else "Play"
        val toggleIntent = pending(0, toggleAction, current.sessionToken)

        val builder = Notification.Builder(this, CHANNEL_ID)
            .setSmallIcon(android.R.drawable.ic_media_play)
            .setContentTitle(title)
            .setContentText(artist)
            .setOnlyAlertOnce(true)
            .setOngoing(playing)
            .addAction(Notification.Action.Builder(toggleIcon, toggleLabel, toggleIntent).build())

        if (hasNext) {
            val nextIntent = pending(1, ACTION_NEXT, current.sessionToken)
            builder.addAction(
                Notification.Action.Builder(android.R.drawable.ic_media_next, "Next", nextIntent).build()
            )
            builder.setStyle(
                Notification.MediaStyle()
                    .setMediaSession(current.sessionToken)
                    .setShowActionsInCompactView(0, 1)
            )
        } else {
            builder.setStyle(
                Notification.MediaStyle()
                    .setMediaSession(current.sessionToken)
                    .setShowActionsInCompactView(0)
            )
        }

        val notification = builder.build()
        if (starting) {
            startForeground(NOTIFICATION_ID, notification)
        } else {
            getSystemService(NotificationManager::class.java).notify(NOTIFICATION_ID, notification)
        }

        if (playing == wasPlaying) return
        wasPlaying = playing
        if (playing) main.removeCallbacks(expire) else main.postDelayed(expire, 300_000)
    }

    private fun detach() {
        wasPlaying = true
        shown = null
        main.removeCallbacks(expire)
        observer?.let { controller?.unregisterCallback(it) }
        controller = null
        observer = null
    }

    override fun onDestroy() {
        detach()
        super.onDestroy()
    }
}
