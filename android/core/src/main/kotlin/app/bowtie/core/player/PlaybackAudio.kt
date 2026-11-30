package app.bowtie.core.player

import androidx.media3.common.AudioAttributes
import androidx.media3.common.C

/**
 * Audio attributes for every Bowtie player. Passed to
 * `ExoPlayer.Builder.setAudioAttributes(ATTRIBUTES, handleAudioFocus = true)`
 * so playback requests audio focus: it pauses for calls and when another app
 * starts playing, instead of playing over it.
 */
object PlaybackAudio {
    val ATTRIBUTES: AudioAttributes = AudioAttributes.Builder()
        .setUsage(C.USAGE_MEDIA)
        .setContentType(C.AUDIO_CONTENT_TYPE_MOVIE)
        .build()
}
