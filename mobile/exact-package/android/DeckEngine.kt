package choir.autoradio

/** What the deck needs from an audio engine. Every callback names the start generation it belongs to. */
interface DeckEngine {
    var host: DeckEngineHost?
    suspend fun prepareSession(): Boolean
    suspend fun play(item: DeckItem, generation: Long): Boolean
    fun pause()
    fun resume()
    fun stop()
    /** Ends the item only: the audio session stays for the next one. */
    fun stopItem() = stop()
    fun stopIfGeneration(expected: Long)
    /** Gives back the audio session (the foreground media service and audio focus). */
    fun releaseSession() {}
    fun hasLiveSession(): Boolean = false
    fun seekTo(seconds: Double)
    fun seekBy(seconds: Double)
    fun clearEnd()
    fun restart()
    fun position(): DeckPosition
    /** Where the voice is in the text the deck was handed (see [DeckPlace]); empty for audio and when nothing is known. */
    fun place(): DeckPlace = DeckPlace()
    fun release()
    fun wipeCache()
}

interface DeckEngineHost {
    /** Real rendered evidence: Media3's audio position advanced, not merely prepare/play returning. */
    fun onSounding(generation: Long, itemID: String, position: DeckPosition)
    fun onEnded(generation: Long, itemID: String)
    fun onFailed(generation: Long, itemID: String, reason: String)
    /** The service or another player paused outside a deck command. The item stays open and the session is retried. */
    fun onPausedOutsideDeck(generation: Long, itemID: String)
    /** The service dropped its claim while nothing was playing (for example during the dry grace window). */
    fun onSessionLost() {}
    /** Audio focus or an unsuitable output paused the player. A noisy route is never resumed automatically. */
    fun onSystemPause(generation: Long, itemID: String, routeLost: Boolean, transient: Boolean) {
        onPausedOutsideDeck(generation, itemID)
    }
}

/** A deterministic retry clock in tests; a main-looper Handler in the app. */
interface DeckScheduler {
    fun schedule(delayMs: Long, action: () -> Unit): () -> Unit
}

