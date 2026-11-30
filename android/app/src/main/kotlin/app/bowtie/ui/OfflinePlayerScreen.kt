package app.bowtie.ui

import android.app.Activity
import android.net.Uri
import android.view.ViewGroup
import android.view.WindowManager
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.ui.PlayerView
import app.bowtie.BowtieColors
import app.bowtie.BowtieType
import app.bowtie.core.Commercial
import app.bowtie.core.CommercialSkipper
import app.bowtie.core.RecordingLogic
import app.bowtie.core.player.AutoSkipAdsStore
import app.bowtie.core.player.PlaybackAudio
import app.bowtie.core.player.VodPlayer
import app.bowtie.core.vm.DownloadsViewModel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import java.io.File

private const val OFFLINE_AD_CHECK_MS = 500L

/**
 * Plays a downloaded recording from its file, with no server: starts at the
 * locally saved position, saves it every 15 s, when backgrounded and on exit,
 * and offers Skip ad on the recording's commercial breaks.
 */
@OptIn(UnstableApi::class)
@Composable
fun OfflinePlayerScreen(
    item: DownloadsViewModel.Item,
    file: File,
    viewModel: DownloadsViewModel,
    onBack: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val context = LocalContext.current
    val activity = context as? Activity
    val lifecycleOwner = LocalLifecycleOwner.current
    val d = item.download
    val player = remember {
        ExoPlayer.Builder(context)
            .setSeekBackIncrementMs(VodPlayer.SEEK_BACK_MS)
            .setSeekForwardIncrementMs(VodPlayer.SEEK_FORWARD_MS)
            .setAudioAttributes(PlaybackAudio.ATTRIBUTES, /* handleAudioFocus = */ true)
            .build()
            .apply { setHandleAudioBecomingNoisy(true) }
    }
    var error by remember { mutableStateOf<String?>(null) }
    var chromeVisible by remember { mutableStateOf(true) }
    var lastSavedMs by remember { mutableStateOf(-1L) }
    val skipper = remember { CommercialSkipper(d.recording.commercials) }
    val autoSkipAds = remember { AutoSkipAdsStore(context) }
    var activeAd by remember { mutableStateOf<Commercial?>(null) }
    var skippedNonce by remember { mutableIntStateOf(0) }
    var showSkipped by remember { mutableStateOf(false) }

    fun save() {
        if (player.playbackState == Player.STATE_IDLE && player.currentPosition == 0L) return
        val pos = player.currentPosition
        if (pos == lastSavedMs) return
        lastSavedMs = pos
        viewModel.savePosition(d.key, pos)
    }

    LaunchedEffect(player) {
        val startSec = if (RecordingLogic.shouldOfferResume(d.positionSec, d.recording.durationSec)) d.positionSec else 0
        player.setMediaItem(MediaItem.fromUri(Uri.fromFile(file)), startSec * 1000L)
        player.prepare()
        player.playWhenReady = true
    }

    DisposableEffect(player) {
        val listener = object : Player.Listener {
            override fun onPlayerError(e: PlaybackException) {
                error = "This download couldn't be played. Remove it and download it again."
            }

            override fun onPlaybackStateChanged(state: Int) {
                if (state == Player.STATE_ENDED) save()
            }
        }
        player.addListener(listener)
        onDispose {
            player.removeListener(listener)
            save()
            player.release()
        }
    }

    DisposableEffect(lifecycleOwner, player) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_STOP) {
                save()
                player.pause()
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

    LaunchedEffect(player) {
        while (isActive) {
            delay(RecordingLogic.POSITION_SAVE_INTERVAL_MS)
            if (player.isPlaying) save()
        }
    }

    LaunchedEffect(player) {
        if (skipper.segments.isEmpty()) return@LaunchedEffect
        while (isActive) {
            delay(OFFLINE_AD_CHECK_MS)
            val atSec = player.currentPosition / 1000.0
            if (autoSkipAds.enabled && player.isPlaying) {
                val target = skipper.autoSkipTarget(atSec)
                if (target != null) {
                    activeAd = null
                    player.seekTo((target * 1000).toLong())
                    skippedNonce++
                    continue
                }
            }
            activeAd = skipper.active(atSec)
        }
    }

    LaunchedEffect(skippedNonce) {
        if (skippedNonce == 0) return@LaunchedEffect
        showSkipped = true
        delay(SKIPPED_AD_TOAST_MS)
        showSkipped = false
    }

    DisposableEffect(activity) {
        val window = activity?.window
        window?.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        onDispose { window?.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON) }
    }

    BackHandler { onBack() }

    Box(modifier = modifier.fillMaxSize().background(Color.Black)) {
        AndroidView(
            factory = { ctx ->
                PlayerView(ctx).apply {
                    useController = true
                    setShowFastForwardButton(true)
                    setShowRewindButton(true)
                    setShowNextButton(false)
                    setShowPreviousButton(false)
                    setControllerVisibilityListener(
                        PlayerView.ControllerVisibilityListener { v ->
                            chromeVisible = v == android.view.View.VISIBLE
                        },
                    )
                    keepScreenOn = true
                    layoutParams = ViewGroup.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.MATCH_PARENT,
                    )
                    this.player = player
                }
            },
            modifier = Modifier.fillMaxSize(),
        )

        if (chromeVisible || error != null) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .align(Alignment.TopStart)
                    .background(BowtieColors.bg.copy(alpha = 0.6f))
                    .padding(horizontal = 8.dp, vertical = 8.dp),
            ) {
                TextButton(onClick = onBack) {
                    Text("‹ Downloads", color = BowtieColors.amber)
                }
                Text(
                    text = d.recording.title,
                    style = BowtieType.title,
                    color = BowtieColors.text,
                    modifier = Modifier.padding(horizontal = 12.dp),
                )
                Text(
                    text = "${d.recording.channelName} · Downloaded",
                    style = BowtieType.label,
                    color = BowtieColors.dim,
                    modifier = Modifier.padding(horizontal = 12.dp),
                )
            }
        }

        if (showSkipped) {
            SkippedAdToast(
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .padding(bottom = 96.dp, end = 16.dp),
            )
        } else if (activeAd != null && error == null) {
            SkipAdButton(
                onSkip = {
                    skipper.skip(player.currentPosition / 1000.0)?.let {
                        activeAd = null
                        player.seekTo((it * 1000).toLong())
                    }
                },
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .padding(bottom = 96.dp, end = 16.dp),
            )
        }

        error?.let { msg ->
            Column(
                modifier = Modifier.align(Alignment.Center),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Text(msg, style = BowtieType.body, color = BowtieColors.alert)
                Spacer(Modifier.height(12.dp))
                TextButton(onClick = onBack) {
                    Text("Back to Downloads", color = BowtieColors.amber)
                }
            }
        }
    }
}
