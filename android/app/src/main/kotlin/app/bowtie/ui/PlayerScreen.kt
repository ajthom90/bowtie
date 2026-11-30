package app.bowtie.ui

import app.bowtie.core.TunersBusyCopy
import android.app.Activity
import android.view.ViewGroup
import android.view.WindowManager
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.media3.common.util.UnstableApi
import androidx.media3.ui.PlayerView
import app.bowtie.BowtieColors
import app.bowtie.BowtieDimens
import app.bowtie.BowtieType
import app.bowtie.PipHost
import app.bowtie.core.Channel
import app.bowtie.core.CreatedSession
import app.bowtie.core.GuideLogic
import app.bowtie.core.IdleWatch
import app.bowtie.core.SessionInfoMeta
import app.bowtie.core.SignalCopy
import app.bowtie.core.player.LiveBackgroundGuard
import app.bowtie.core.player.PlayerEngine
import app.bowtie.core.player.TrackPrefsStore
import app.bowtie.core.player.nextAudio
import app.bowtie.core.vm.PlayerViewModel
import kotlinx.coroutines.delay
import okhttp3.HttpUrl

private const val OVERLAY_HIDE_MS = 3_000L

/**
 * Media3 HLS player: shared [PlayerEngine], overlay controls, quality sheet,
 * stats, keep-screen-on. PiP is coordinated via [PipHost].
 *
 * Global constraint: NEVER share the Bearer OkHttp client with HlsMediaSource
 * (enforced inside [PlayerEngine]).
 */
@OptIn(ExperimentalMaterial3Api::class, UnstableApi::class)
@Composable
fun PlayerScreen(
    channel: Channel,
    playerViewModel: PlayerViewModel,
    server: HttpUrl,
    maxQuality: String,
    nowTitle: String?,
    onBack: () -> Unit,
    modifier: Modifier = Modifier,
    /** When the program now on a channel ends (guide, epoch ms), for End of this program. */
    programEndMs: (Channel) -> Long? = { null },
) {
    val context = LocalContext.current
    val activity = context as? Activity
    val state by playerViewModel.state.collectAsStateWithLifecycle()
    val signal by playerViewModel.signal.collectAsStateWithLifecycle()
    val slowStart by playerViewModel.slowStart.collectAsStateWithLifecycle()
    val reconnecting by playerViewModel.reconnecting.collectAsStateWithLifecycle()
    val idlePromptMs by playerViewModel.idlePromptMs.collectAsStateWithLifecycle()
    // Only while this session is open: a failed or busy panel says enough.
    val sessionOpen = state is PlayerViewModel.State.Playing || state is PlayerViewModel.State.Stalled
    val weakNote = if (sessionOpen) SignalCopy.weakNote(signal) else null
    val signalLine = if (sessionOpen) SignalCopy.statsLine(signal) else null
    val scope = rememberCoroutineScope()

    var overlayVisible by remember { mutableStateOf(true) }
    var showStats by remember { mutableStateOf(false) }
    var showQualitySheet by remember { mutableStateOf(false) }
    var showSleepSheet by remember { mutableStateOf(false) }
    var bitrateBps by remember { mutableStateOf<Int?>(null) }
    var droppedFrames by remember { mutableLongStateOf(0L) }
    var sessionMeta by remember { mutableStateOf<SessionInfoMeta?>(null) }
    var activeViewerId by remember { mutableStateOf<String?>(null) }
    var outOfWindowNotice by remember { mutableStateOf<String?>(null) }

    val onBackLatest = rememberUpdatedState(onBack)
    val viewModelLatest = rememberUpdatedState(playerViewModel)
    val setBitrate = rememberUpdatedState { bps: Int? -> bitrateBps = bps }
    val setDropped = rememberUpdatedState { total: Long -> droppedFrames = total }
    val setJumpedToLive = rememberUpdatedState {
        outOfWindowNotice = PlayerViewModel.OUT_OF_WINDOW_NOTICE
    }

    var tracksVersion by remember { mutableIntStateOf(0) }
    val trackPrefs = remember { TrackPrefsStore(context) }
    val engine = remember {
        PlayerEngine(
            context = context,
            scope = scope,
            loadPrefs = trackPrefs::load,
            savePrefs = trackPrefs::save,
            listener = object : PlayerEngine.Listener {
                override fun onAuthError() {
                    viewModelLatest.value.onPlaybackAuthError()
                }

                override fun onStalled() {
                    viewModelLatest.value.onPlaybackStalled()
                }

                override fun onRecovered() {
                    viewModelLatest.value.onPlaybackRecovered()
                }

                override fun onFailed(message: String) {
                    viewModelLatest.value.onPlaybackFailed(message)
                }

                override fun onReady() {
                    // Phone: no focus restore requirement.
                }

                override fun onBitrate(bps: Int?) {
                    setBitrate.value.invoke(bps)
                }

                override fun onDroppedFrames(total: Long) {
                    setDropped.value.invoke(total)
                }

                override fun onTracksAvailable() {
                    tracksVersion++
                }

                override fun onJumpedToLive() {
                    setJumpedToLive.value.invoke()
                }
            },
        )
    }

    // Auto-dismiss out-of-window notice.
    LaunchedEffect(outOfWindowNotice) {
        if (outOfWindowNotice == null) return@LaunchedEffect
        delay(4_000L)
        outOfWindowNotice = null
    }

    fun leave() {
        playerViewModel.stop()
        onBack()
    }

    BackHandler { leave() }

    // Sleep timer: fires the same leave as Back (stops the session, frees the tuner).
    val sleepTimer = rememberSleepTimer { leave() }
    val sleepStatus by sleepTimer.status.collectAsStateWithLifecycle()

    // Keep screen on while this screen is shown.
    DisposableEffect(activity) {
        val window = activity?.window
        window?.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        onDispose {
            window?.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        }
    }

    // PiP host: want PiP while we have an active playback session.
    val wantsPip = state is PlayerViewModel.State.Playing ||
        state is PlayerViewModel.State.Stalled ||
        state is PlayerViewModel.State.Starting
    DisposableEffect(wantsPip, activity) {
        val host = activity as? PipHost
        host?.setWantsPip(wantsPip)
        host?.setOnPipClosed {
            viewModelLatest.value.stop()
            onBackLatest.value()
        }
        onDispose {
            host?.setWantsPip(false)
            host?.setOnPipClosed(null)
        }
    }

    DisposableEffect(engine) {
        onDispose {
            engine.release()
        }
    }

    // Leaving the app without PiP (Home with PiP off, screen lock, another app
    // on top): stop playback and free the tuner, then start the same channel
    // again on return. In PiP the window is still showing, so keep playing.
    val lifecycleOwner = LocalLifecycleOwner.current
    DisposableEffect(lifecycleOwner, engine) {
        val guard = LiveBackgroundGuard(
            currentChannel = { viewModelLatest.value.currentChannel.value },
            stopMedia = {
                activeViewerId = null
                engine.stopAndClear()
            },
            endSession = { viewModelLatest.value.stop() },
            resume = { viewModelLatest.value.play(it) },
        )
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_STOP ->
                    guard.onStop(inPictureInPicture = activity?.isInPictureInPictureMode == true)
                Lifecycle.Event.ON_START -> guard.onStart()
                else -> Unit
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

    // Bind session → media when Playing with a new viewer/session.
    LaunchedEffect(state) {
        when (val s = state) {
            is PlayerViewModel.State.Playing -> {
                val session = s.s
                if (session.viewerId != activeViewerId) {
                    activeViewerId = session.viewerId
                    sessionMeta = session.session
                    droppedFrames = 0L
                    loadSession(engine, server, session)
                } else {
                    sessionMeta = session.session
                }
            }
            is PlayerViewModel.State.Starting -> {
                // Keep last frames until new source attaches.
            }
            is PlayerViewModel.State.Idle -> {
                activeViewerId = null
                engine.stopAndClear()
            }
            is PlayerViewModel.State.Failed,
            is PlayerViewModel.State.TunersBusy,
            -> {
                // Stop decoder but keep state for UI; session may still exist until retry/stop.
                engine.stopDecoder()
            }
            is PlayerViewModel.State.Stalled -> {
                // Engine handles seek retry.
            }
        }
    }

    // "Still watching?" clock: pause state and a tick once a second.
    LaunchedEffect(engine) {
        while (true) {
            delay(1_000L)
            viewModelLatest.value.onPausedChanged(!engine.player.playWhenReady)
            if (engine.player.isPlaying) viewModelLatest.value.notePlaying()
            viewModelLatest.value.tickIdle()
        }
    }

    // Auto-hide overlay after 3s of idle (while playing).
    LaunchedEffect(overlayVisible, state, showQualitySheet, showSleepSheet) {
        if (!overlayVisible || showQualitySheet || showSleepSheet) return@LaunchedEffect
        if (state !is PlayerViewModel.State.Playing) return@LaunchedEffect
        delay(OVERLAY_HIDE_MS)
        overlayVisible = false
    }

    // PlayerView takes every touch, so Bowtie's overlay shows and hides with
    // Media3's controller (otherwise it never comes back after the first hide).
    val setOverlayVisible = rememberUpdatedState { visible: Boolean -> overlayVisible = visible }

    // Media3 controller exposes live-window seek / rewind (spec D); custom overlay
    // keeps channel chrome + quality/stats.
    Box(
        modifier = modifier
            .fillMaxSize()
            .background(Color.Black)
            // Any touch (seen before PlayerView takes it) counts for "Still watching?".
            .pointerInput(Unit) {
                awaitPointerEventScope {
                    while (true) {
                        awaitPointerEvent(PointerEventPass.Initial)
                        viewModelLatest.value.noteActivity()
                    }
                }
            }
            .clickable(
                interactionSource = remember { MutableInteractionSource() },
                indication = null,
            ) {
                overlayVisible = !overlayVisible
            },
    ) {
        AndroidView(
            factory = { ctx ->
                PlayerView(ctx).apply {
                    useController = true
                    controllerShowTimeoutMs = OVERLAY_HIDE_MS.toInt()
                    setShowFastForwardButton(true)
                    setShowRewindButton(true)
                    setShowNextButton(false)
                    setShowPreviousButton(false)
                    setShowSubtitleButton(false)
                    setControllerVisibilityListener(
                        PlayerView.ControllerVisibilityListener { visibility ->
                            setOverlayVisible.value.invoke(visibility == android.view.View.VISIBLE)
                        },
                    )
                    keepScreenOn = true
                    layoutParams = ViewGroup.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.MATCH_PARENT,
                    )
                    this.player = engine.player
                }
            },
            update = { view ->
                view.player = engine.player
            },
            modifier = Modifier.fillMaxSize(),
        )

        val idleLeft = idlePromptMs
        if (idleLeft != null) {
            SleepWarning(
                remainingMs = idleLeft,
                text = "${IdleWatch.PROMPT_TITLE} ${IdleWatch.promptText(idleLeft)}",
                onKeepWatching = { playerViewModel.keepWatching() },
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .padding(bottom = 148.dp, start = 16.dp, end = 16.dp),
            )
        } else if (sleepStatus.warning) {
            SleepWarning(
                remainingMs = sleepStatus.remainingMs ?: 0L,
                onKeepWatching = { sleepTimer.extend() },
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .padding(bottom = 148.dp, start = 16.dp, end = 16.dp),
            )
        }

        if (outOfWindowNotice != null) {
            Text(
                text = outOfWindowNotice!!,
                style = BowtieType.body,
                color = BowtieColors.text,
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .padding(bottom = 88.dp, start = 16.dp, end = 16.dp)
                    .background(BowtieColors.bg.copy(alpha = 0.88f), RoundedCornerShape(8.dp))
                    .padding(horizontal = 16.dp, vertical = 12.dp),
            )
        }

        // Starting / stalled spinner
        when (state) {
            is PlayerViewModel.State.Starting,
            is PlayerViewModel.State.Stalled,
            -> {
                Box(
                    modifier = Modifier.fillMaxSize(),
                    contentAlignment = Alignment.Center,
                ) {
                    Column(horizontalAlignment = Alignment.CenterHorizontally) {
                        CircularProgressIndicator(color = BowtieColors.amber)
                        Spacer(Modifier.height(12.dp))
                        Text(
                            text = if (state is PlayerViewModel.State.Stalled) {
                                "Reconnecting…"
                            } else {
                                PlayerViewModel.startingText(slowStart, reconnecting)
                            },
                            textAlign = TextAlign.Center,
                            modifier = Modifier.padding(horizontal = 32.dp).semantics { liveRegion = LiveRegionMode.Polite },
                            style = BowtieType.mono,
                            color = BowtieColors.dim,
                        )
                    }
                }
            }
            is PlayerViewModel.State.Failed -> {
                val failed = state as PlayerViewModel.State.Failed
                ErrorPanel(
                    title = if (failed.idleStop) IdleWatch.STOPPED_TITLE else failed.message,
                    detail = if (failed.idleStop) failed.message else null,
                    retryLabel = if (failed.idleStop) IdleWatch.RESUME_LABEL else "Try again",
                    onRetry = {
                        playerViewModel.play(channel)
                    },
                    onBack = { leave() },
                )
            }
            is PlayerViewModel.State.TunersBusy -> {
                val busy = state as PlayerViewModel.State.TunersBusy
                ErrorPanel(
                    title = "All tuners are in use",
                    detail = (
                        listOfNotNull(TunersBusyCopy.otherAppsLine(busy.otherInUse)) +
                            busy.sessions.map { session ->
                                val watchers = session.viewers.joinToString { it.username }
                                    .ifEmpty { "—" }
                                "${session.channelName}: $watchers"
                            }
                        ).joinToString("\n"),
                    onRetry = { playerViewModel.play(channel) },
                    onBack = { leave() },
                )
            }
            else -> Unit
        }

        val overlayShown = overlayVisible &&
            state !is PlayerViewModel.State.Failed &&
            state !is PlayerViewModel.State.TunersBusy
        // Chrome hidden: the weak-signal note stays up in the corner on its own.
        if (weakNote != null && !overlayShown) {
            WeakSignalNote(
                text = weakNote,
                modifier = Modifier
                    .align(Alignment.TopStart)
                    .padding(16.dp),
            )
        }

        if (overlayShown) {
            PlayerOverlay(
                channel = channel,
                nowTitle = nowTitle,
                weakNote = weakNote,
                signalLine = signalLine,
                showStats = showStats,
                sessionMeta = sessionMeta,
                bitrateBps = bitrateBps,
                droppedFrames = droppedFrames,
                selectedProfile = playerViewModel.selectedProfile,
                audioLabel = remember(tracksVersion) {
                    val opts = engine.audioOptions()
                    if (opts.size < 2) {
                        null
                    } else {
                        val current = engine.selectedAudioId()
                        "Audio: " + (opts.firstOrNull { it.id == current } ?: opts.first()).label
                    }
                },
                onAudio = {
                    overlayVisible = true
                    nextAudio(engine.audioOptions(), engine.selectedAudioId())?.let {
                        engine.selectAudio(it)
                    }
                },
                captionsOn = remember(tracksVersion) {
                    if (engine.hasCaptions()) engine.captionsOn() else null
                },
                onCaptions = {
                    overlayVisible = true
                    engine.setCaptions(!engine.captionsOn())
                },
                onBack = { leave() },
                onQuality = {
                    overlayVisible = true
                    showQualitySheet = true
                },
                onToggleStats = {
                    showStats = !showStats
                    overlayVisible = true
                },
                sleepLabel = sleepChipLabel(sleepStatus),
                onSleep = {
                    overlayVisible = true
                    showSleepSheet = true
                },
                onInteraction = { overlayVisible = true },
                modifier = Modifier.fillMaxSize(),
            )
        }
    }

    if (showSleepSheet) {
        SleepTimerSheet(
            timer = sleepTimer,
            programEndMs = programEndMs(playerViewModel.currentChannel.value ?: channel),
            onDismiss = { showSleepSheet = false },
        )
    }

    if (showQualitySheet) {
        val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
        val profiles = remember(maxQuality) {
            listOf("") + GuideLogic.allowedProfiles(maxQuality)
        }
        ModalBottomSheet(
            onDismissRequest = { showQualitySheet = false },
            sheetState = sheetState,
            containerColor = BowtieColors.surface,
            contentColor = BowtieColors.text,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 20.dp, vertical = 8.dp)
                    .padding(bottom = 24.dp),
            ) {
                Text(
                    text = "Quality",
                    style = BowtieType.title,
                    color = BowtieColors.text,
                    modifier = Modifier.padding(bottom = 4.dp),
                )
                // Choices are a ceiling: playback adapts below it.
                Text(
                    text = "The most this player will use",
                    style = BowtieType.label,
                    color = BowtieColors.dim,
                    modifier = Modifier.padding(bottom = 12.dp),
                )
                profiles.forEach { profile ->
                    val label = if (profile.isEmpty()) "Auto" else profile.replaceFirstChar {
                        if (it.isLowerCase()) it.titlecase() else it.toString()
                    }
                    val selected = playerViewModel.selectedProfile == profile
                    TextButton(
                        onClick = {
                            showQualitySheet = false
                            if (playerViewModel.selectedProfile != profile) {
                                playerViewModel.setProfile(profile)
                            }
                        },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(
                            text = if (selected) "✓ $label" else label,
                            style = BowtieType.body,
                            color = if (selected) BowtieColors.amber else BowtieColors.text,
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                }
            }
        }
    }
}

@UnstableApi
private fun loadSession(
    engine: PlayerEngine,
    server: HttpUrl,
    session: CreatedSession,
) {
    engine.loadPlaylist(session.playlistUrl, server)
}

@Composable
private fun PlayerOverlay(
    channel: Channel,
    nowTitle: String?,
    weakNote: String?,
    signalLine: String?,
    showStats: Boolean,
    sessionMeta: SessionInfoMeta?,
    bitrateBps: Int?,
    droppedFrames: Long,
    selectedProfile: String,
    audioLabel: String?,
    onAudio: () -> Unit,
    captionsOn: Boolean?,
    onCaptions: () -> Unit,
    onBack: () -> Unit,
    onQuality: () -> Unit,
    onToggleStats: () -> Unit,
    sleepLabel: String,
    onSleep: () -> Unit,
    onInteraction: () -> Unit,
    modifier: Modifier = Modifier,
) {
    Box(modifier = modifier) {
        // Top: channel number + now title
        Column(
            modifier = Modifier
                .align(Alignment.TopStart)
                .padding(16.dp),
        ) {
            Text(
                text = channel.guideNumber,
                style = BowtieType.channelNumber,
                color = BowtieColors.amber,
            )
            Spacer(Modifier.height(4.dp))
            Text(
                text = channel.name,
                style = BowtieType.body,
                color = BowtieColors.text,
            )
            if (!nowTitle.isNullOrBlank()) {
                Spacer(Modifier.height(2.dp))
                Text(
                    text = nowTitle,
                    style = BowtieType.label,
                    color = BowtieColors.dim,
                )
            }
            weakNote?.let {
                Spacer(Modifier.height(6.dp))
                // Read with the chrome, not re-announced on every show.
                WeakSignalNote(text = it, announce = false)
            }
        }

        if (showStats) {
            StatsOverlay(
                sessionMeta = sessionMeta,
                bitrateBps = bitrateBps,
                droppedFrames = droppedFrames,
                signalLine = signalLine,
                modifier = Modifier
                    .align(Alignment.TopEnd)
                    .padding(16.dp)
                    .width(220.dp),
            )
        }

        // Controls row under the channel name; the bottom edge belongs to
        // Media3's scrubber. Scrolls sideways on narrow phones.
        Row(
            modifier = Modifier
                .align(Alignment.TopStart)
                .padding(top = 120.dp)
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .padding(horizontal = 12.dp, vertical = 10.dp)
                .clickable(
                    interactionSource = remember { MutableInteractionSource() },
                    indication = null,
                    onClick = onInteraction,
                ),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            ControlChip(label = "Back", onClick = onBack)
            val qualityLabel = if (selectedProfile.isEmpty()) {
                "Quality: Auto"
            } else {
                "Quality: ${selectedProfile.replaceFirstChar {
                    if (it.isLowerCase()) it.titlecase() else it.toString()
                }}"
            }
            audioLabel?.let { ControlChip(label = it, onClick = onAudio) }
            captionsOn?.let { ControlChip(label = if (it) "CC ✓" else "CC", onClick = onCaptions) }
            ControlChip(label = qualityLabel, onClick = onQuality)
            ControlChip(label = sleepLabel, onClick = onSleep)
            ControlChip(
                label = if (showStats) "Stats ✓" else "Stats",
                onClick = onToggleStats,
            )
        }
    }
}

/** Small "Weak signal (46%) — …" pill; [announce]d (politely) when it appears. */
@Composable
private fun WeakSignalNote(text: String, modifier: Modifier = Modifier, announce: Boolean = true) {
    Text(
        text = text,
        style = BowtieType.label,
        color = BowtieColors.amber,
        modifier = modifier
            .then(if (announce) Modifier.semantics { liveRegion = LiveRegionMode.Polite } else Modifier)
            .background(BowtieColors.bg.copy(alpha = 0.72f), RoundedCornerShape(6.dp))
            .padding(horizontal = 8.dp, vertical = 4.dp),
    )
}

@Composable
private fun ControlChip(label: String, onClick: () -> Unit) {
    Text(
        text = label,
        style = BowtieType.label.copy(color = BowtieColors.text),
        modifier = Modifier
            .clip(RoundedCornerShape(BowtieDimens.cornerRadius))
            .background(BowtieColors.raised)
            .clickable(onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 10.dp),
    )
}

@Composable
private fun ErrorPanel(
    title: String,
    detail: String? = null,
    retryLabel: String = "Try again",
    onRetry: () -> Unit,
    onBack: () -> Unit,
) {
    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(Color.Black.copy(alpha = 0.85f))
            .padding(24.dp),
        contentAlignment = Alignment.Center,
    ) {
        Column(
            horizontalAlignment = Alignment.CenterHorizontally,
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState()),
        ) {
            Text(
                text = title,
                style = BowtieType.title,
                color = BowtieColors.alert,
            )
            if (!detail.isNullOrBlank()) {
                Spacer(Modifier.height(12.dp))
                Text(
                    text = detail,
                    style = BowtieType.body,
                    color = BowtieColors.dim,
                )
            }
            Spacer(Modifier.height(24.dp))
            Button(
                onClick = onRetry,
                colors = ButtonDefaults.buttonColors(
                    containerColor = BowtieColors.amber,
                    contentColor = BowtieColors.bg,
                ),
            ) {
                Text(retryLabel)
            }
            Spacer(Modifier.height(8.dp))
            TextButton(onClick = onBack) {
                Text("Back", color = BowtieColors.amber)
            }
        }
    }
}
