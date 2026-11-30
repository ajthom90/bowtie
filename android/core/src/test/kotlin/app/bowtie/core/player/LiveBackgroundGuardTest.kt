package app.bowtie.core.player

import app.bowtie.core.Channel
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Before
import org.junit.Test

class LiveBackgroundGuardTest {

    private val news = Channel(id = 7, guideNumber = "4.1", name = "News", logoUrl = "")

    private var current: Channel? = null
    private val calls = mutableListOf<String>()
    private lateinit var guard: LiveBackgroundGuard

    @Before
    fun setUp() {
        current = news
        calls.clear()
        guard = LiveBackgroundGuard(
            currentChannel = { current },
            stopMedia = { calls += "stopMedia" },
            endSession = {
                calls += "endSession"
                current = null // PlayerViewModel.stop() clears the channel
            },
            resume = { calls += "resume:${it.id}"; current = it },
        )
    }

    @Test
    fun stop_silencesAndEndsSession_thenStartResumesSameChannel() {
        guard.onStop(inPictureInPicture = false)
        assertEquals(listOf("stopMedia", "endSession"), calls)
        assertEquals(news, guard.suspendedChannel)

        guard.onStart()
        assertEquals(listOf("stopMedia", "endSession", "resume:7"), calls)
        assertNull(guard.suspendedChannel)
    }

    @Test
    fun stop_inPictureInPicture_keepsPlaying() {
        guard.onStop(inPictureInPicture = true)
        guard.onStart()
        assertEquals(emptyList<String>(), calls)
    }

    @Test
    fun start_withoutStop_doesNothing() {
        // The first ON_START arrives when the observer is added.
        guard.onStart()
        assertEquals(emptyList<String>(), calls)
    }

    @Test
    fun stop_withNothingPlaying_silencesButHasNothingToResume() {
        current = null
        guard.onStop(inPictureInPicture = false)
        guard.onStart()
        assertEquals(listOf("stopMedia"), calls)
    }

    @Test
    fun resumesOnlyOnce() {
        guard.onStop(inPictureInPicture = false)
        guard.onStart()
        guard.onStart()
        assertEquals(1, calls.count { it.startsWith("resume") })
    }

    @Test
    fun repeatedStops_resumeChannelBeingWatched() {
        guard.onStop(inPictureInPicture = false)
        guard.onStart()
        val sports = news.copy(id = 9, name = "Sports")
        current = sports
        guard.onStop(inPictureInPicture = false)
        guard.onStart()
        assertEquals("resume:9", calls.last())
    }
}
