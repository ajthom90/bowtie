package app.bowtie.core

/**
 * "Still watching?" for the live player. The same numbers are used by every
 * Bowtie app (web idleModel.ts, Roku IdleWatch.bs, Windows IdleWatch.cs,
 * Apple IdleWatch.swift).
 *
 * - Paused for 15 minutes, or playing for 4 hours, with no input → ask.
 * - No answer within 60 s → stop the stream and free the tuner.
 * - Any input (or Keep watching) starts the clock over.
 */
object IdleWatch {
    const val PAUSED_PROMPT_MS = 15 * 60_000L
    const val PLAYING_PROMPT_MS = 4 * 60 * 60_000L
    const val GRACE_MS = 60_000L

    const val PROMPT_TITLE = "Still watching?"
    const val STOPPED_TITLE = "Stopped to free the tuner"
    const val STOPPED_MESSAGE =
        "Nobody seemed to be watching, so playback stopped and the tuner is free for others."
    const val RESUME_LABEL = "Resume"

    /** When the prompt shows. [pausedSinceMs] is null while playing. */
    fun promptAt(lastActivityMs: Long, pausedSinceMs: Long?): Long =
        if (pausedSinceMs != null) maxOf(pausedSinceMs, lastActivityMs) + PAUSED_PROMPT_MS
        else lastActivityMs + PLAYING_PROMPT_MS

    /** null: nobody needs asking. Positive: prompt with this long left. 0: stop now. */
    fun remainingMs(nowMs: Long, lastActivityMs: Long, pausedSinceMs: Long?): Long? {
        val at = promptAt(lastActivityMs, pausedSinceMs)
        if (nowMs < at) return null
        return (at + GRACE_MS - nowMs).coerceAtLeast(0L)
    }

    fun promptText(remainingMs: Long): String =
        "Stopping in ${((remainingMs + 999) / 1000).coerceAtLeast(0)} s to free the tuner."
}

/**
 * After a playback failure the player opens a new session by itself, up to
 * [MAX_RESTARTS] times; [RESET_MS] of healthy playback (see [markHealthy])
 * refills the budget. Only then is the error shown (and the session let go).
 * A channel that never plays reaches the error after [MAX_RESTARTS], however
 * slow each attempt is.
 */
class RecoveryBudget {
    companion object {
        const val MAX_RESTARTS = 2
        const val RESET_MS = 60_000L
    }

    private var restarts = 0
    private var healthySinceMs: Long? = null

    /** Playback is seen playing at [nowMs]. */
    fun markHealthy(nowMs: Long) {
        if (healthySinceMs == null) healthySinceMs = nowMs
    }

    /** true: restart. false: give up. */
    fun allowRestart(nowMs: Long): Boolean {
        val since = healthySinceMs
        if (since != null && nowMs - since >= RESET_MS) restarts = 0
        healthySinceMs = null
        if (restarts >= MAX_RESTARTS) return false
        restarts++
        return true
    }

    fun reset() {
        restarts = 0
        healthySinceMs = null
    }
}
