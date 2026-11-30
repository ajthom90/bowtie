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
    fun recoveryAllowsTwoRestartsHoweverSlowEachAttemptIs() {
        val r = RecoveryBudget()
        assertTrue(r.allowRestart(0))
        assertTrue(r.allowRestart(5 * RecoveryBudget.RESET_MS))
        assertFalse(r.allowRestart(10 * RecoveryBudget.RESET_MS))
        r.reset()
        assertTrue(r.allowRestart(0))
    }

    @Test
    fun aMinuteOfPlayingRefillsTheBudget() {
        val r = RecoveryBudget()
        assertTrue(r.allowRestart(0))
        assertTrue(r.allowRestart(1_000))
        r.markHealthy(10_000)
        r.markHealthy(40_000) // later marks don't move the start
        assertFalse(r.allowRestart(10_000 + RecoveryBudget.RESET_MS - 1))
        r.markHealthy(100_000)
        assertTrue(r.allowRestart(100_000 + RecoveryBudget.RESET_MS))
    }
}
