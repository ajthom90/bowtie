package app.bowtie.core.player

import androidx.media3.common.C
import androidx.media3.common.util.UnstableApi
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

/** Both players declare media audio so ExoPlayer manages audio focus. */
@OptIn(UnstableApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class PlaybackAudioTest {

    @Test
    fun attributesAreMovieMedia() {
        assertEquals(C.USAGE_MEDIA, PlaybackAudio.ATTRIBUTES.usage)
        assertEquals(C.AUDIO_CONTENT_TYPE_MOVIE, PlaybackAudio.ATTRIBUTES.contentType)
    }

    @Test
    fun liveEngineUsesPlaybackAudio() {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        val engine = PlayerEngine(
            context = RuntimeEnvironment.getApplication(),
            scope = scope,
            listener = object : PlayerEngine.Listener {
                override fun onAuthError() {}
                override fun onStalled() {}
                override fun onRecovered() {}
                override fun onFailed(message: String) {}
                override fun onReady() {}
                override fun onBitrate(bps: Int?) {}
                override fun onDroppedFrames(total: Long) {}
            },
        )
        try {
            assertEquals(PlaybackAudio.ATTRIBUTES, engine.player.audioAttributes)
        } finally {
            engine.release()
            scope.cancel()
        }
    }

    @Test
    fun recordingPlayerUsesPlaybackAudio() {
        val player = VodPlayer.create(RuntimeEnvironment.getApplication())
        try {
            assertEquals(PlaybackAudio.ATTRIBUTES, player.audioAttributes)
        } finally {
            player.release()
        }
    }
}
