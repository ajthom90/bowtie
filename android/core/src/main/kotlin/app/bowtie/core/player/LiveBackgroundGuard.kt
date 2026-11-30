package app.bowtie.core.player

import app.bowtie.core.Channel

/**
 * Live TV must not keep playing, or keep a tuner, once the app is no longer
 * visible (Home on Fire TV / Android TV, screen lock, switching apps without
 * PiP). The player screens call [onStop] / [onStart] from the activity
 * lifecycle; this class decides what happens.
 *
 * [onStop] silences the player and ends the server session (freeing the
 * tuner), remembering the channel. [onStart] starts that channel again, so the
 * viewer comes back to what they were watching.
 *
 * Picture in Picture is the exception: the window is still visible, so playback
 * goes on. (Closing the PiP window is handled by the activity, which ends the
 * session and leaves the player.)
 */
class LiveBackgroundGuard(
    /** The channel being watched, or null when nothing is playing. */
    private val currentChannel: () -> Channel?,
    /** Stop the local decoder and audio right away. */
    private val stopMedia: () -> Unit,
    /** End the server session (stops heartbeats, frees the tuner). */
    private val endSession: () -> Unit,
    /** Start [Channel] again when the app comes back. */
    private val resume: (Channel) -> Unit,
) {
    /** Channel to start again on [onStart]; non-null while backgrounded. */
    var suspendedChannel: Channel? = null
        private set

    fun onStop(inPictureInPicture: Boolean) {
        if (inPictureInPicture) return
        stopMedia()
        val channel = currentChannel() ?: return
        suspendedChannel = channel
        endSession()
    }

    fun onStart() {
        val channel = suspendedChannel ?: return
        suspendedChannel = null
        resume(channel)
    }
}
