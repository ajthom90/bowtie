package app.bowtie.core.vm

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import app.bowtie.core.ActiveSessionSummary
import app.bowtie.core.BowtieClient
import app.bowtie.core.BowtieError
import app.bowtie.core.Channel
import app.bowtie.core.ClientCaps
import app.bowtie.core.CreatedSession
import app.bowtie.core.IdleWatch
import app.bowtie.core.RecoveryBudget
import app.bowtie.core.SignalReading
import app.bowtie.core.ViewerErrors
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch

/**
 * Session-replace playback state machine.
 *
 * CONTRACT:
 * - Every [createSession] sends `effectiveCaps` = base [caps] with
 *   `profile = selectedProfile` (`""` = Auto).
 * - On 422: reset [selectedProfile] to `""` and retry ONCE; a second 422
 *   → [State.Failed] with the device-can't-play copy.
 * - On 404: [State.Failed] + [channelsStale] = true (channel list should refresh).
 * - Mid-play 403 via [onPlaybackAuthError]: one silent replace, then fail.
 * - [stop] is for real leave only (dismissal, sign-out, change-server) — never PiP.
 * - Zap / quality: cancel in-flight → DELETE old → debounce → POST new.
 * - Heartbeats (spec C / A6): 15s while session is open (Playing OR Stalled);
 *   stream-token auth; stop only on real leave.
 * - Slow start: after [SLOW_START_MS] still [State.Starting], [slowStart] turns
 *   true and the player shows [SLOW_START_NOTE] instead of "Starting…". Every
 *   zap / new start resets it.
 * - Recovery: [onPlaybackFailed] and a heartbeat 404 (viewer gone) open a new
 *   session by themselves within [RecoveryBudget]; only then [State.Failed].
 *   Failed and TunersBusy never hold a viewer: it is deleted and beats stop.
 * - "Still watching?" ([IdleWatch]): the screen reports input
 *   ([noteActivity]) and pauses ([onPausedChanged]) and calls [tickIdle]
 *   about once a second; [idlePromptMs] drives the prompt.
 */
class PlayerViewModel(
    private val client: BowtieClient,
    private val caps: ClientCaps,
    private val debounceMs: Long = 400,
    private val scope: CoroutineScope? = null,
    private val heartbeatIntervalMs: Long = HEARTBEAT_INTERVAL_MS,
    /**
     * Suspends for the heartbeat interval. Production: [delay].
     * Tests that need virtual-time beats inject `delay`; other tests inject a
     * sleeper that never schedules so `advanceUntilIdle` stays finite.
     */
    private val heartbeatSleeper: suspend (Long) -> Unit = { ms -> delay(ms) },
    /** Wall clock for recovery and "Still watching?" (tests inject one). */
    private val nowMs: () -> Long = System::currentTimeMillis,
) : ViewModel() {

    sealed class State {
        data object Idle : State()
        data object Starting : State()
        data class Playing(val s: CreatedSession) : State()
        data object Stalled : State()
        /**
         * No viewer is held. [idleStop]: stopped because "Still watching?" went
         * unanswered (show [IdleWatch] copy and a Resume button).
         */
        data class Failed(val message: String, val idleStop: Boolean = false) : State()
        data class TunersBusy(val sessions: List<ActiveSessionSummary>, val otherInUse: Int = 0) : State()
    }

    companion object {
        /** Spec-mandated copy for double-422 negotiation failure. */
        const val DEVICE_CANT_PLAY_MESSAGE =
            "This device can't play this channel at that quality"

        /** Surface after a second mid-play 403 without a successful silent replace. */
        const val PLAYBACK_AUTH_FAILED_MESSAGE =
            ViewerErrors.STREAM_STOPPED

        const val CHANNEL_NOT_FOUND_MESSAGE = "Channel not found"

        /** Out-of-window clamp notice (spec B) — exact copy. */
        const val OUT_OF_WINDOW_NOTICE =
            "Jumped to live — paused longer than the buffer"

        /** Shown instead of "Starting…" once a start has taken [SLOW_START_MS]. */
        const val SLOW_START_NOTE =
            "Still starting — the stream is buffering. This can take a little while."

        const val SLOW_START_MS = 5_000L

        const val RECONNECTING_TEXT = "Reconnecting…"

        /** The spinner's text while [State.Starting]. */
        fun startingText(slow: Boolean, reconnecting: Boolean = false): String =
            if (reconnecting) RECONNECTING_TEXT else if (slow) SLOW_START_NOTE else "Starting…"

        /** Client heartbeat interval (spec C). */
        const val HEARTBEAT_INTERVAL_MS = 15_000L

        /** Extract `token` query from a playlist path/URL. */
        fun streamTokenFromPlaylist(playlistUrl: String): String? {
            val q = playlistUrl.indexOf('?')
            if (q < 0) return null
            return playlistUrl.substring(q + 1)
                .split('&')
                .map { part ->
                    val eq = part.indexOf('=')
                    if (eq < 0) part to ""
                    else part.substring(0, eq) to part.substring(eq + 1)
                }
                .firstOrNull { it.first == "token" }
                ?.second
                ?.let {
                    try {
                        java.net.URLDecoder.decode(it, Charsets.UTF_8.name())
                    } catch (_: Exception) {
                        it
                    }
                }
                ?.takeIf { it.isNotEmpty() }
        }
    }

    private val workScope: CoroutineScope = scope ?: viewModelScope

    private val _state = MutableStateFlow<State>(State.Idle)
    val state: StateFlow<State> = _state.asStateFlow()

    private val _currentChannel = MutableStateFlow<Channel?>(null)
    val currentChannel: StateFlow<Channel?> = _currentChannel.asStateFlow()

    /**
     * Becomes true when create fails with 404 (unknown/disabled channel).
     * UI should refresh the channel list when this flips to true; call
     * [clearChannelsStale] after handling.
     */
    private val _channelsStale = MutableStateFlow(false)
    val channelsStale: StateFlow<Boolean> = _channelsStale.asStateFlow()

    private val _signal = MutableStateFlow<SignalReading?>(null)

    /**
     * Antenna reception from the latest heartbeat; null when unknown (older
     * server, no reading yet, a failed beat). Cleared on zap and leave.
     */
    val signal: StateFlow<SignalReading?> = _signal.asStateFlow()

    private val _weakSignal = MutableStateFlow(false)

    /**
     * The latest heartbeat says the picture may break up. The server already
     * needs two bad readings in a row, so this follows each beat as-is.
     */
    val weakSignal: StateFlow<Boolean> = _weakSignal.asStateFlow()

    private val _slowStart = MutableStateFlow(false)

    /**
     * The current start has been [State.Starting] for [SLOW_START_MS]: show
     * [SLOW_START_NOTE]. Only meaningful while the state is Starting.
     */
    val slowStart: StateFlow<Boolean> = _slowStart.asStateFlow()

    private val _reconnecting = MutableStateFlow(false)

    /** An automatic restart (after a playback failure) is opening a new session. */
    val reconnecting: StateFlow<Boolean> = _reconnecting.asStateFlow()

    private val _idlePromptMs = MutableStateFlow<Long?>(null)

    /** "Still watching?" is up with this long left (ms); null when not asking. */
    val idlePromptMs: StateFlow<Long?> = _idlePromptMs.asStateFlow()

    private val recovery = RecoveryBudget()
    private var lastActivityMs: Long = nowMs()
    private var pausedSinceMs: Long? = null

    /** `""` = Auto. */
    var selectedProfile: String = ""

    private var replaceJob: Job? = null
    private var slowStartJob: Job? = null
    private var heartbeatJob: Job? = null
    private var activeViewerId: String? = null
    /** Last successfully created session — used to recover from [State.Stalled]. */
    private var lastSession: CreatedSession? = null
    /** Generation token so cancelled replace tasks never clobber newer state. */
    private var generation: Long = 0
    /** Mid-play 403: one silent replace, then fail. */
    private var authFailureRetried: Boolean = false

    /** Caps sent on every create: base device caps + current profile selection. */
    val effectiveCaps: ClientCaps
        get() = caps.copy(profile = selectedProfile)

    // ── Public API ──────────────────────────────────────────────────────────

    /** Session-replace play: cancel in-flight create, DELETE old, debounce, POST new. */
    fun play(channel: Channel) {
        _currentChannel.value = channel
        authFailureRetried = false
        recovery.reset()
        _reconnecting.value = false
        scheduleReplace()
    }

    /** Quality change: same replace machine, keeps the current channel. */
    fun setProfile(p: String) {
        selectedProfile = p
        if (_currentChannel.value == null) return
        authFailureRetried = false
        recovery.reset()
        _reconnecting.value = false
        scheduleReplace()
    }

    /** Real leave only: DELETE active session and return to idle. */
    fun stop() {
        replaceJob?.cancel()
        replaceJob = null
        resetSlowStart()
        stopHeartbeat()
        generation++

        val viewerId = activeViewerId
        activeViewerId = null
        lastSession = null
        _currentChannel.value = null
        authFailureRetried = false
        _reconnecting.value = false
        _idlePromptMs.value = null

        if (viewerId != null) {
            workScope.launch {
                client.deleteSession(viewerId)
            }
        }
        _state.value = State.Idle
    }

    /**
     * Mid-play playlist/segment 403 handler: one silent session replace, then
     * [State.Failed].
     */
    fun onPlaybackAuthError() {
        val current = _state.value
        if (current !is State.Playing && current !is State.Stalled) return
        if (authFailureRetried) {
            failAndRelease(State.Failed(PLAYBACK_AUTH_FAILED_MESSAGE))
            return
        }
        authFailureRetried = true
        scheduleReplace()
    }

    /**
     * Media3 behind-live / buffer stall: flip UI to [State.Stalled] while the
     * session stays alive. Caller should seek/retry the player.
     */
    fun onPlaybackStalled() {
        val current = _state.value
        if (current is State.Playing || current is State.Stalled) {
            _state.value = State.Stalled
        }
    }

    /** After a stall recovery (seek + rebuffer), restore [State.Playing]. */
    fun onPlaybackRecovered() {
        val session = lastSession ?: return
        if (_state.value is State.Stalled) {
            _state.value = State.Playing(session)
        }
    }

    /**
     * Exhausted Media3 network retries (or another fatal player error): open a
     * new session by itself while [RecoveryBudget] allows; otherwise show
     * [message] and let the session go (Retry re-creates via [play]).
     */
    fun onPlaybackFailed(message: String) {
        val current = _state.value
        // Not while Starting: a failure then is the old stream's, already let go.
        if (current !is State.Playing && current !is State.Stalled) return
        if (_currentChannel.value != null && recovery.allowRestart(nowMs())) {
            _reconnecting.value = true
            scheduleReplace()
            return
        }
        failAndRelease(State.Failed(message))
    }

    /** The player is playing; called about once a second while it is. */
    fun notePlaying() {
        val current = _state.value
        if (current is State.Playing || current is State.Stalled) recovery.markHealthy(nowMs())
    }

    /** Show [failed] and let the viewer go, so an error screen never holds a tuner. */
    private fun failAndRelease(failed: State) {
        replaceJob?.cancel()
        replaceJob = null
        resetSlowStart()
        stopHeartbeat()
        generation++
        val viewerId = activeViewerId
        activeViewerId = null
        lastSession = null
        _reconnecting.value = false
        _idlePromptMs.value = null
        if (viewerId != null) {
            workScope.launch { client.deleteSession(viewerId) }
        }
        _state.value = failed
    }

    // ── Still watching? ─────────────────────────────────────────────────────

    /** Any touch, key or remote press while the player is shown. */
    fun noteActivity() {
        // While the prompt is up only Keep watching answers it.
        if (_idlePromptMs.value != null) return
        lastActivityMs = nowMs()
    }

    /** "Keep watching" on the prompt. */
    fun keepWatching() {
        lastActivityMs = nowMs()
        _idlePromptMs.value = null
    }

    fun onPausedChanged(paused: Boolean) {
        if (!paused) pausedSinceMs = null
        else if (pausedSinceMs == null) pausedSinceMs = nowMs()
    }

    /** About once a second: show, count down or act on "Still watching?". */
    fun tickIdle() {
        val current = _state.value
        if (current !is State.Playing && current !is State.Stalled) {
            _idlePromptMs.value = null
            return
        }
        val left = IdleWatch.remainingMs(nowMs(), lastActivityMs, pausedSinceMs)
        if (left != null && left <= 0L) {
            failAndRelease(State.Failed(IdleWatch.STOPPED_MESSAGE, idleStop = true))
            return
        }
        _idlePromptMs.value = left
    }

    fun clearChannelsStale() {
        _channelsStale.value = false
    }

    // ── Replace machine ─────────────────────────────────────────────────────

    private fun scheduleReplace() {
        replaceJob?.cancel()
        // The old session's beats (and its signal reading) end now, not after the DELETE.
        stopHeartbeat()
        generation++
        val gen = generation
        resetSlowStart()
        slowStartJob = workScope.launch {
            delay(SLOW_START_MS)
            if (isCurrent(gen) && _state.value is State.Starting) _slowStart.value = true
        }
        replaceJob = workScope.launch {
            performReplace(gen)
        }
    }

    private fun resetSlowStart() {
        slowStartJob?.cancel()
        slowStartJob = null
        _slowStart.value = false
    }

    private suspend fun performReplace(gen: Long) {
        val channel = _currentChannel.value ?: return

        val oldViewerId = activeViewerId
        activeViewerId = null
        stopHeartbeat()
        _state.value = State.Starting

        if (oldViewerId != null) {
            client.deleteSession(oldViewerId)
        }

        if (!isCurrent(gen)) return

        delay(debounceMs)

        if (!isCurrent(gen)) return

        createSession(channel = channel, gen = gen, isRetry = false)
    }

    private suspend fun createSession(
        channel: Channel,
        gen: Long,
        isRetry: Boolean,
    ) {
        try {
            val session = client.createSession(
                channelId = channel.id,
                caps = effectiveCaps,
            )
            if (!isCurrent(gen)) {
                // Orphaned success — tear down so we don't leak a tuner.
                client.deleteSession(session.viewerId)
                return
            }
            activeViewerId = session.viewerId
            lastSession = session
            _channelsStale.value = false
            // A new session someone started counts as activity; an automatic
            // restart doesn't, so an unattended stream still reaches the prompt.
            if (!_reconnecting.value) lastActivityMs = nowMs()
            _reconnecting.value = false
            pausedSinceMs = null
            _state.value = State.Playing(session)
            resetSlowStart()
            startHeartbeat(viewerId = session.viewerId, playlistUrl = session.playlistUrl)
        } catch (e: CancellationException) {
            throw e
        } catch (e: BowtieError) {
            if (!isCurrent(gen)) return
            handleCreateError(e, channel, gen, isRetry)
        } catch (e: Exception) {
            if (!isCurrent(gen)) return
            _reconnecting.value = false
            // e.g. an undecodable response: plain words; the cause goes to the log.
            _state.value = State.Failed(ViewerErrors.message(e))
        }
    }

    // ── Heartbeats (A6: session-open, continues through Stalled) ────────────

    private fun startHeartbeat(viewerId: String, playlistUrl: String) {
        stopHeartbeat()
        val token = streamTokenFromPlaylist(playlistUrl) ?: return
        // Detach from parent Job so kotlinx `runTest` / `advanceUntilIdle` are not
        // kept alive by the open-ended beat loop; still uses workScope's dispatcher.
        // Cancelled via stopHeartbeat / onCleared / stop().
        val job = Job()
        heartbeatJob = job
        CoroutineScope(workScope.coroutineContext.minusKey(Job) + job).launch {
            while (true) {
                heartbeatSleeper(heartbeatIntervalMs)
                // A6: continue while this viewer is still active (Playing or Stalled).
                if (activeViewerId != viewerId) return@launch
                try {
                    val reading = client.heartbeat(viewerId, token)
                    // A zap or leave during the beat: its reading is for the old channel.
                    if (activeViewerId == viewerId) setSignal(reading)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: BowtieError.NotFound) {
                    // 404: reaped or the server restarted. Nothing to DELETE; open a new one.
                    if (activeViewerId != viewerId) return@launch
                    activeViewerId = null
                    onPlaybackFailed(ViewerErrors.STREAM_STOPPED)
                    return@launch
                } catch (e: BowtieError.Parental) {
                    // Parental controls stopped this viewer (the program changed): say why.
                    if (activeViewerId != viewerId) return@launch
                    activeViewerId = null
                    setSignal(null)
                    _state.value = State.Failed(e.message)
                    return@launch
                } catch (_: Exception) {
                    // best-effort
                }
            }
        }
    }

    /** Ends the beat loop; its reading no longer describes what's playing. */
    private fun stopHeartbeat() {
        heartbeatJob?.cancel()
        heartbeatJob = null
        setSignal(null)
    }

    private fun setSignal(reading: SignalReading?) {
        _signal.value = reading
        _weakSignal.value = reading?.weak == true
    }

    override fun onCleared() {
        resetSlowStart()
        stopHeartbeat()
        replaceJob?.cancel()
        super.onCleared()
    }

    private suspend fun handleCreateError(
        error: BowtieError,
        channel: Channel,
        gen: Long,
        isRetry: Boolean,
    ) {
        if (error !is BowtieError.NegotiationFailed || isRetry) _reconnecting.value = false
        when (error) {
            is BowtieError.NegotiationFailed -> {
                // 422: force Auto and retry once; second 422 → device-can't-play.
                selectedProfile = ""
                if (!isRetry) {
                    createSession(channel = channel, gen = gen, isRetry = true)
                } else {
                    _state.value = State.Failed(DEVICE_CANT_PLAY_MESSAGE)
                }
            }
            is BowtieError.TunersBusy -> {
                _state.value = State.TunersBusy(error.sessions, error.otherInUse)
            }
            is BowtieError.Parental -> {
                _state.value = State.Failed(error.message)
            }
            is BowtieError.NotFound -> {
                _channelsStale.value = true
                _state.value = State.Failed(CHANNEL_NOT_FOUND_MESSAGE)
            }
            is BowtieError.Unauthorized -> {
                _state.value = State.Failed(ViewerErrors.SESSION_ENDED)
            }
            is BowtieError.Server,
            is BowtieError.RecordingConflict, // Only POST /recordings returns this; listed for exhaustiveness.
            is BowtieError.Network,
            -> {
                // The server's own message as-is; otherwise plain words (cause logged).
                _state.value = State.Failed(ViewerErrors.message(error))
            }
        }
    }

    private fun isCurrent(gen: Long): Boolean = gen == generation
}
