package app.bowtie.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** Mirrors web idleModel.test.ts / recoveryModel.test.ts. */
class IdleWatchTest {
    @Test
    fun playingAsksAfterFourHoursThenStops() {
        assertNull(IdleWatch.remainingMs(IdleWatch.PLAYING_PROMPT_MS - 1, 0, null))
        assertEquals(60_000L, IdleWatch.remainingMs(IdleWatch.PLAYING_PROMPT_MS, 0, null))
        assertEquals(0L, IdleWatch.remainingMs(IdleWatch.PLAYING_PROMPT_MS + 60_000, 0, null))
    }

    @Test
    fun pausedAsksAfterFifteenMinutesAndInputAfterThePauseCounts() {
        assertEquals(60_000L, IdleWatch.remainingMs(1_000 + IdleWatch.PAUSED_PROMPT_MS, 0, 1_000))
        assertNull(IdleWatch.remainingMs(IdleWatch.PAUSED_PROMPT_MS + 10, 20, 0))
    }

    @Test
    fun promptText() {
        assertEquals("Stopping in 42 s to free the tuner.", IdleWatch.promptText(41_200))
    }

    @Test
    fun recoveryAllowsTwoRestartsAndRefillsAfterAQuietMinute() {
        val r = RecoveryBudget()
        assertTrue(r.allowRestart(0))
        assertTrue(r.allowRestart(1_000))
        assertFalse(r.allowRestart(2_000))
        assertTrue(r.allowRestart(2_000 + RecoveryBudget.RESET_MS))
        r.reset()
        assertTrue(r.allowRestart(0))
    }
}
