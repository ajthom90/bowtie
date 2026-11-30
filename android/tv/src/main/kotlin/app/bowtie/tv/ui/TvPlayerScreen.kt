package app.bowtie.tv.ui

import app.bowtie.core.TunersBusyCopy
import android.view.ViewGroup
import android.view.WindowManager
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.focusable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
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
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.onPreviewKeyEvent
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
import androidx.tv.material3.Button
import androidx.tv.material3.ButtonDefaults
import androidx.tv.material3.Text
import app.bowtie.core.Channel
import app.bowtie.core.GuideLogic
import app.bowtie.core.SessionInfoMeta
import app.bowtie.core.SignalCopy
import app.bowtie.core.IdleWatch
import app.bowtie.core.SleepTimer
import app.bowtie.core.player.LiveBackgroundGuard
import app.bowtie.core.player.PlayerEngine
import app.bowtie.core.player.TrackPrefsStore
import app.bowtie.core.player.nextAudio
import app.bowtie.core.vm.PlayerViewModel
import app.bowtie.tv.BowtieColors
import app.bowtie.tv.BowtieDimens
import app.bowtie.tv.BowtieType
import okhttp3.HttpUrl

/**
 * Fire TV player: [PlayerEngine] + focus-safe DPAD controls.
 *
 * Focus ownership (binding A1):
 * - [PlayerView] is never focusable (`isFocusable=false`, `FOCUS_BLOCK_DESCENDANTS`)
 * - Compose container owns keys via [onPreviewKeyEvent] + [FocusRequester]
 * - Focus re-requested on entry and when the engine reaches STATE_READY
 *
 * Key map (README + A1 + spec D):
 * - DPAD_CENTER short = play/pause
 * - DPAD_CENTER long (≥700ms) or MENU = transport/quality drawer
 * - DPAD_UP / DPAD_DOWN = zap (debounced via [PlayerViewModel])
 * - DPAD_LEFT / DPAD_RIGHT = seek ∓30s while drawer hidden
 * - BACK = stop + pop (or close drawer first)
 *
 * Sleep timer: in the drawer. In its last minute a "Still watching?" prompt
 * takes focus (Keep watching); keys then go to it, like the drawer.
 */
@OptIn(UnstableApi::class)
@Composable
fun TvPlayerScreen(
    channel: Channel,
    channels: List<Channel>,
    playerViewModel: PlayerViewModel,
    server: HttpUrl,
    maxQuality: String,
    nowTitle: String?,
    onChannelChanged: (Channel, String?) -> Unit,
    onBack: () -> Unit,
    modifier: Modifier = Modifier,
    /** When the program now on a channel ends (guide, epoch ms), for End of this program. */
    programEndMs: (Channel) -> Long? = { null },
) {
    val context = LocalContext.current
    val activity = context as? android.app.Activity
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

    var showDrawer by remember { mutableStateOf(false) }
    var showStats by remember { mutableStateOf(false) }
    var bitrateBps by remember { mutableStateOf<Int?>(null) }
    var droppedFrames by remember { mutableLongStateOf(0L) }
    var sessionMeta by remember { mutableStateOf<SessionInfoMeta?>(null) }
    var activeViewerId by remember { mutableStateOf<String?>(null) }
    var displayChannel by remember(channel.id) { mutableStateOf(channel) }
    var displayNowTitle by remember(channel.id) { mutableStateOf(nowTitle) }
    var outOfWindowNotice by remember { mutableStateOf<String?>(null) }

    val viewModelLatest = rememberUpdatedState(playerViewModel)
    val onChannelChangedLatest = rememberUpdatedState(onChannelChanged)
    val channelsLatest = rememberUpdatedState(channels)
    val setBitrate = rememberUpdatedState { bps: Int? -> bitrateBps = bps }
    val setDropped = rememberUpdatedState { total: Long -> droppedFrames = total }
    val setJumpedToLive = rememberUpdatedState {
        outOfWindowNotice = PlayerViewModel.OUT_OF_WINDOW_NOTICE
    }

    val focusRequester = remember { FocusRequester() }
    val drawerFocusRequester = remember { FocusRequester() }
    val sleepWarningFocusRequester = remember { FocusRequester() }
    val keyHandler = remember { PlayerKeyHandler() }
    var pendingFocusRestore by remember { mutableStateOf(false) }
    val requestFocusRestore = rememberUpdatedState {
        pendingFocusRestore = true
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
                    // Media3 surface attach steals focus — re-request Compose ownership.
                    requestFocusRestore.value.invoke()
                }

                override fun onBitrate(bps: Int?) {
                    setBitrate.value.invoke(bps)
                }

                override fun onDroppedFrames(total: Long) {
                    setDropped.value.invoke(total)
                }

                override fun onJumpedToLive() {
                    setJumpedToLive.value.invoke()
                }

                override fun onTracksAvailable() {
                    tracksVersion++
                }
            },
        )
    }

    // Auto-dismiss out-of-window notice.
    LaunchedEffect(outOfWindowNotice) {
        if (outOfWindowNotice == null) return@LaunchedEffect
        kotlinx.coroutines.delay(4_000L)
        outOfWindowNotice = null
    }

    fun leave() {
        playerViewModel.stop()
        onBack()
    }

    // Sleep timer: fires the same leave as Back (stops the session, frees the
    // tuner). Un-keyed remember, so it survives zaps (route changes channel).
    val sleepTimer = rememberSleepTimer { leave() }
    val sleepStatus by sleepTimer.status.collectAsStateWithLifecycle()
    // A prompt with Keep watching is up: the sleep timer's last minute, or
    // "Still watching?" (which takes the same place and wins).
    val sleepWarning = sleepStatus.warning || idlePromptMs != null

    fun zap(delta: Int) {
        val list = channelsLatest.value
        if (list.isEmpty()) return
        val idx = list.indexOfFirst { it.id == displayChannel.id }
        if (idx < 0) return
        val nextIdx = (idx + delta).coerceIn(0, list.lastIndex)
        if (nextIdx == idx) return
        val next = list[nextIdx]
        displayChannel = next
        displayNowTitle = null
        playerViewModel.play(next)
        onChannelChangedLatest.value(next, null)
    }

    fun applyKeyAction(action: PlayerKeyHandler.Action) {
        when (action) {
            PlayerKeyHandler.Action.PlayPause -> engine.togglePlayPause()
            PlayerKeyHandler.Action.OpenDrawer -> {
                showDrawer = true
                keyHandler.reset()
            }
            PlayerKeyHandler.Action.ZapUp -> zap(-1)
            PlayerKeyHandler.Action.ZapDown -> zap(+1)
            PlayerKeyHandler.Action.SeekBack30 -> engine.seekBack30()
            PlayerKeyHandler.Action.SeekForward30 -> engine.seekForward30()
            PlayerKeyHandler.Action.Back -> {
                if (showDrawer) {
                    showDrawer = false
                } else {
                    leave()
                }
            }
        }
    }

    // Keep screen on.
    DisposableEffect(activity) {
        val window = activity?.window
        window?.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        onDispose {
            window?.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        }
    }

    DisposableEffect(engine) {
        onDispose { engine.release() }
    }

    // Home / another app on top: stop playback and free the tuner, then start
    // the same channel again on return. Fire TV and Google TV require that no
    // audio keeps playing after Home.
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
                    guard.onStop(inPictureInPicture = false)
                Lifecycle.Event.ON_START -> guard.onStart()
                else -> Unit
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

    // Request focus on entry.
    LaunchedEffect(Unit) {
        focusRequester.requestFocus()
    }

    // Re-request after STATE_READY / media source change (A1).
    LaunchedEffect(pendingFocusRestore, showDrawer) {
        if (!pendingFocusRestore) return@LaunchedEffect
        pendingFocusRestore = false
        if (!showDrawer && !sleepWarning) {
            focusRequester.requestFocus()
        }
    }

    // When drawer opens, move focus into it; when closed, restore container.
    LaunchedEffect(showDrawer) {
        if (showDrawer) {
            drawerFocusRequester.requestFocus()
        } else if (sleepWarning) {
            sleepWarningFocusRequester.requestFocus()
        } else {
            focusRequester.requestFocus()
        }
    }

    // "Still watching?": focus Keep watching; give it back when it goes.
    LaunchedEffect(sleepWarning) {
        runCatching {
            when {
                sleepWarning -> sleepWarningFocusRequester.requestFocus()
                showDrawer -> drawerFocusRequester.requestFocus()
                else -> focusRequester.requestFocus()
            }
        }
    }

    BackHandler {
        if (showDrawer) {
            showDrawer = false
        } else {
            leave()
        }
    }

    // Bind session → media.
    LaunchedEffect(state) {
        when (val s = state) {
            is PlayerViewModel.State.Playing -> {
                val session = s.s
                if (session.viewerId != activeViewerId) {
                    activeViewerId = session.viewerId
                    sessionMeta = session.session
                    droppedFrames = 0L
                    engine.loadPlaylist(session.playlistUrl, server)
                } else {
                    sessionMeta = session.session
                }
            }
            is PlayerViewModel.State.Starting -> Unit
            is PlayerViewModel.State.Idle -> {
                activeViewerId = null
                engine.stopAndClear()
            }
            is PlayerViewModel.State.Failed,
            is PlayerViewModel.State.TunersBusy,
            -> engine.stopDecoder()
            is PlayerViewModel.State.Stalled -> Unit
        }
    }

    // "Still watching?" clock: pause state and a tick once a second.
    LaunchedEffect(engine) {
        while (true) {
            kotlinx.coroutines.delay(1_000L)
            viewModelLatest.value.onPausedChanged(!engine.player.playWhenReady)
            if (engine.player.isPlaying) viewModelLatest.value.notePlaying()
            viewModelLatest.value.tickIdle()
        }
    }

    // Sync display channel if parent route changes without zap.
    LaunchedEffect(channel.id) {
        displayChannel = channel
        displayNowTitle = nowTitle
    }

    Box(
        modifier = modifier
            .fillMaxSize()
            .background(Color.Black)
            .focusRequester(focusRequester)
            .focusable()
            .onPreviewKeyEvent { event ->
                // Any remote press counts for "Still watching?" (not as an answer to it).
                playerViewModel.noteActivity()
                if (showDrawer || sleepWarning) {
                    // Let drawer / prompt children handle navigation; only intercept BACK.
                    if (event.nativeKeyEvent.keyCode == android.view.KeyEvent.KEYCODE_BACK &&
                        event.nativeKeyEvent.action == android.view.KeyEvent.ACTION_DOWN
                    ) {
                        if (showDrawer) showDrawer = false else leave()
                        return@onPreviewKeyEvent true
                    }
                    return@onPreviewKeyEvent false
                }
                val native = event.nativeKeyEvent
                val result = keyHandler.onKey(
                    keyCode = native.keyCode,
                    action = native.action,
                    isLongPress = native.isLongPress,
                    repeatCount = native.repeatCount,
                )
                result.action?.let { applyKeyAction(it) }
                result.handled
            },
    ) {
        AndroidView(
            factory = { ctx ->
                PlayerView(ctx).apply {
                    useController = false
                    keepScreenOn = true
                    isFocusable = false
                    isFocusableInTouchMode = false
                    descendantFocusability = ViewGroup.FOCUS_BLOCK_DESCENDANTS
                    layoutParams = ViewGroup.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.MATCH_PARENT,
                    )
                    this.player = engine.player
                }
            },
            update = { view ->
                view.player = engine.player
                view.isFocusable = false
                view.descendantFocusability = ViewGroup.FOCUS_BLOCK_DESCENDANTS
            },
            modifier = Modifier.fillMaxSize(),
        )

        // Channel chrome (always visible while playing — 10-foot glance)
        if (state !is PlayerViewModel.State.Failed &&
            state !is PlayerViewModel.State.TunersBusy
        ) {
            Column(
                modifier = Modifier
                    .align(Alignment.TopStart)
                    .padding(BowtieDimens.screenPadding),
            ) {
                Text(
                    text = displayChannel.guideNumber,
                    style = BowtieType.channelNumber,
                    color = BowtieColors.amber,
                )
                Spacer(Modifier.height(4.dp))
                Text(
                    text = displayChannel.name,
                    style = BowtieType.body,
                    color = BowtieColors.text,
                )
                if (!displayNowTitle.isNullOrBlank()) {
                    Spacer(Modifier.height(2.dp))
                    Text(
                        text = displayNowTitle!!,
                        style = BowtieType.label,
                        color = BowtieColors.dim,
                    )
                }
                weakNote?.let {
                    Spacer(Modifier.height(8.dp))
                    // Small and quiet; announced (politely) when it appears.
                    Text(
                        text = it,
                        style = BowtieType.label,
                        color = BowtieColors.amber,
                        modifier = Modifier
                            .semantics { liveRegion = LiveRegionMode.Polite }
                            .background(BowtieColors.bg.copy(alpha = 0.72f), RoundedCornerShape(6.dp))
                            .padding(horizontal = 10.dp, vertical = 4.dp),
                    )
                }
            }
        }

        if (showStats &&
            state !is PlayerViewModel.State.Failed &&
            state !is PlayerViewModel.State.TunersBusy
        ) {
            TvStatsOverlay(
                sessionMeta = sessionMeta,
                bitrateBps = bitrateBps,
                droppedFrames = droppedFrames,
                signalLine = signalLine,
                modifier = Modifier
                    .align(Alignment.TopEnd)
                    .padding(BowtieDimens.screenPadding)
                    .width(260.dp),
            )
        }

        if (outOfWindowNotice != null) {
            Text(
                text = outOfWindowNotice!!,
                style = BowtieType.body,
                color = BowtieColors.text,
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .padding(BowtieDimens.screenPadding)
                    .background(BowtieColors.bg.copy(alpha = 0.88f), RoundedCornerShape(8.dp))
                    .padding(horizontal = 20.dp, vertical = 14.dp),
            )
        }

        val idleLeft = idlePromptMs
        if (idleLeft != null) {
            TvSleepWarning(
                remainingMs = idleLeft,
                text = "${IdleWatch.PROMPT_TITLE} ${IdleWatch.promptText(idleLeft)}",
                focusRequester = sleepWarningFocusRequester,
                onKeepWatching = { playerViewModel.keepWatching() },
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .padding(bottom = 120.dp),
            )
        } else if (sleepWarning) {
            TvSleepWarning(
                remainingMs = sleepStatus.remainingMs ?: 0L,
                focusRequester = sleepWarningFocusRequester,
                onKeepWatching = { sleepTimer.extend() },
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .padding(bottom = 120.dp),
            )
        }

        when (state) {
            is PlayerViewModel.State.Starting,
            is PlayerViewModel.State.Stalled,
            -> {
                Box(
                    modifier = Modifier.fillMaxSize(),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        text = if (state is PlayerViewModel.State.Stalled) {
                            "Reconnecting…"
                        } else {
                            PlayerViewModel.startingText(slowStart, reconnecting)
                        },
                        textAlign = TextAlign.Center,
                        modifier = Modifier.padding(horizontal = 32.dp).semantics { liveRegion = LiveRegionMode.Polite },
                        style = BowtieType.body,
                        color = BowtieColors.dim,
                    )
                }
            }
            is PlayerViewModel.State.Failed -> {
                val failed = state as PlayerViewModel.State.Failed
                TvErrorPanel(
                    title = if (failed.idleStop) IdleWatch.STOPPED_TITLE else failed.message,
                    detail = if (failed.idleStop) failed.message else null,
                    retryLabel = if (failed.idleStop) IdleWatch.RESUME_LABEL else "Try again",
                    onRetry = { playerViewModel.play(displayChannel) },
                    onBack = { leave() },
                )
            }
            is PlayerViewModel.State.TunersBusy -> {
                val busy = state as PlayerViewModel.State.TunersBusy
                TvErrorPanel(
                    title = "All tuners are in use",
                    detail = (
                        listOfNotNull(TunersBusyCopy.otherAppsLine(busy.otherInUse)) +
                            busy.sessions.map { session ->
                                val watchers = session.viewers.joinToString { it.username }
                                    .ifEmpty { "—" }
                                "${session.channelName}: $watchers"
                            }
                        ).joinToString("\n"),
                    onRetry = { playerViewModel.play(displayChannel) },
                    onBack = { leave() },
                )
            }
            else -> Unit
        }

        if (showDrawer) {
            TransportDrawer(
                focusRequester = drawerFocusRequester,
                maxQuality = maxQuality,
                selectedProfile = playerViewModel.selectedProfile,
                showStats = showStats,
                onSelectProfile = { profile ->
                    showDrawer = false
                    if (playerViewModel.selectedProfile != profile) {
                        playerViewModel.setProfile(profile)
                    }
                },
                onToggleStats = { showStats = !showStats },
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
                    nextAudio(engine.audioOptions(), engine.selectedAudioId())?.let {
                        engine.selectAudio(it)
                    }
                },
                captionsOn = remember(tracksVersion) {
                    if (engine.hasCaptions()) engine.captionsOn() else null
                },
                onCaptions = { engine.setCaptions(!engine.captionsOn()) },
                sleepStatus = sleepStatus,
                sleepOptions = SleepTimer.options(programEndMs(displayChannel), System.currentTimeMillis()),
                onSelectSleep = { option ->
                    showDrawer = false
                    sleepTimer.start(option, programEndMs(displayChannel))
                },
                onClose = { showDrawer = false },
                modifier = Modifier
                    .align(Alignment.CenterEnd)
                    .fillMaxHeight()
                    .widthIn(min = 320.dp, max = 400.dp),
            )
        }
    }
}

@Composable
private fun TransportDrawer(
    focusRequester: FocusRequester,
    maxQuality: String,
    selectedProfile: String,
    showStats: Boolean,
    onSelectProfile: (String) -> Unit,
    onToggleStats: () -> Unit,
    audioLabel: String?,
    onAudio: () -> Unit,
    captionsOn: Boolean?,
    onCaptions: () -> Unit,
    sleepStatus: SleepTimer.Status,
    sleepOptions: List<SleepTimer.Option>,
    onSelectSleep: (SleepTimer.Option) -> Unit,
    onClose: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val profiles = remember(maxQuality) {
        listOf("") + GuideLogic.allowedProfiles(maxQuality)
    }

    Column(
        modifier = modifier
            .background(BowtieColors.surface.copy(alpha = 0.96f))
            .padding(BowtieDimens.rowPadding)
            .verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Text(
            text = "Controls",
            style = BowtieType.title,
            color = BowtieColors.text,
            modifier = Modifier.padding(bottom = 8.dp),
        )
        Text(
            text = "Quality (the most this player will use)",
            style = BowtieType.label,
            color = BowtieColors.dim,
        )
        profiles.forEachIndexed { index, profile ->
            val label = if (profile.isEmpty()) {
                "Auto"
            } else {
                profile.replaceFirstChar {
                    if (it.isLowerCase()) it.titlecase() else it.toString()
                }
            }
            val selected = selectedProfile == profile
            Button(
                onClick = { onSelectProfile(profile) },
                modifier = if (index == 0) {
                    Modifier
                        .fillMaxWidth()
                        .focusRequester(focusRequester)
                } else {
                    Modifier.fillMaxWidth()
                },
                colors = drawerButtonColors(selected),
            ) {
                Text(
                    text = if (selected) "✓ $label" else label,
                    style = BowtieType.body,
                    color = if (selected) BowtieColors.amber else BowtieColors.text,
                )
            }
        }
        Spacer(Modifier.height(12.dp))
        SleepTimerChoices(
            status = sleepStatus,
            options = sleepOptions,
            onSelect = onSelectSleep,
        )
        Spacer(Modifier.height(12.dp))
        audioLabel?.let { label ->
            Button(
                onClick = onAudio,
                modifier = Modifier.fillMaxWidth(),
                colors = drawerButtonColors(false),
            ) {
                Text(text = label, style = BowtieType.body, color = BowtieColors.text)
            }
        }
        captionsOn?.let { on ->
            Button(
                onClick = onCaptions,
                modifier = Modifier.fillMaxWidth(),
                colors = drawerButtonColors(on),
            ) {
                Text(
                    text = if (on) "Captions ✓" else "Captions",
                    style = BowtieType.body,
                    color = BowtieColors.text,
                )
            }
        }
        Button(
            onClick = onToggleStats,
            modifier = Modifier.fillMaxWidth(),
            colors = drawerButtonColors(showStats),
        ) {
            Text(
                text = if (showStats) "Stats ✓" else "Stats",
                style = BowtieType.body,
                color = BowtieColors.text,
            )
        }
        Button(
            onClick = onClose,
            modifier = Modifier.fillMaxWidth(),
            colors = drawerButtonColors(false),
        ) {
            Text(
                text = "Close",
                style = BowtieType.body,
                color = BowtieColors.amber,
            )
        }
    }
}

@Composable
internal fun drawerButtonColors(selected: Boolean) = ButtonDefaults.colors(
    containerColor = if (selected) BowtieColors.raised else BowtieColors.bg,
    contentColor = BowtieColors.text,
    focusedContainerColor = BowtieColors.raised,
    focusedContentColor = BowtieColors.amber,
    pressedContainerColor = BowtieColors.raised,
    pressedContentColor = BowtieColors.amber,
    disabledContainerColor = BowtieColors.surface,
    disabledContentColor = BowtieColors.dim,
)

@Composable
private fun TvErrorPanel(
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
            .padding(BowtieDimens.screenPadding),
        contentAlignment = Alignment.Center,
    ) {
        Column(
            horizontalAlignment = Alignment.CenterHorizontally,
            modifier = Modifier
                .widthIn(max = 640.dp)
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
                colors = ButtonDefaults.colors(
                    containerColor = BowtieColors.amber,
                    contentColor = BowtieColors.bg,
                    focusedContainerColor = BowtieColors.signal,
                    focusedContentColor = BowtieColors.bg,
                    pressedContainerColor = BowtieColors.amber,
                    pressedContentColor = BowtieColors.bg,
                    disabledContainerColor = BowtieColors.surface,
                    disabledContentColor = BowtieColors.dim,
                ),
            ) {
                Text(retryLabel, style = BowtieType.body)
            }
            Spacer(Modifier.height(12.dp))
            Button(
                onClick = onBack,
                colors = ButtonDefaults.colors(
                    containerColor = BowtieColors.surface,
                    contentColor = BowtieColors.amber,
                    focusedContainerColor = BowtieColors.raised,
                    focusedContentColor = BowtieColors.amber,
                    pressedContainerColor = BowtieColors.raised,
                    pressedContentColor = BowtieColors.amber,
                    disabledContainerColor = BowtieColors.surface,
                    disabledContentColor = BowtieColors.dim,
                ),
            ) {
                Text("Back", style = BowtieType.body, color = BowtieColors.amber)
            }
        }
    }
}

