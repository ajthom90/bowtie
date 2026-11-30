package app.bowtie.tv

import android.app.Application
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.ViewModelStoreOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.tv.material3.Text
import app.bowtie.core.BowtieClient
import app.bowtie.core.Caps
import app.bowtie.core.Channel
import app.bowtie.core.ClientCaps
import app.bowtie.core.EncryptedTokenStore
import app.bowtie.core.GuideFilterPrefs
import app.bowtie.core.GuideFilterStore
import app.bowtie.core.GuideLogic
import app.bowtie.core.TokenStore
import app.bowtie.core.User
import app.bowtie.core.vm.AppViewModel
import app.bowtie.core.vm.ChannelListViewModel
import app.bowtie.core.vm.ContinueWatchingViewModel
import app.bowtie.core.vm.GuideGridViewModel
import app.bowtie.core.vm.PlayerViewModel
import app.bowtie.core.vm.RecordingsViewModel
import app.bowtie.tv.ui.ChannelRailScreen
import app.bowtie.tv.ui.ConnectScreen
import app.bowtie.tv.ui.LoginScreen
import app.bowtie.tv.ui.SettingsScreen
import app.bowtie.tv.ui.TvGuideScreen
import app.bowtie.tv.ui.TvPlayerScreen
import app.bowtie.tv.ui.TvRecordingPlayerScreen
import app.bowtie.tv.ui.TvRecordingsScreen
import app.bowtie.tv.ui.UnreachableScreen
import okhttp3.HttpUrl
import java.time.Instant

/** In-app routes once [AppViewModel.Phase.Ready]. */
private sealed class ReadyRoute {
    data object Channels : ReadyRoute()
    data object Settings : ReadyRoute()
    data class Player(
        val channel: Channel,
        val nowTitle: String?,
        /** Where Back goes: Channels, or the Guide when it started playback. */
        val returnTo: ReadyRoute = Channels,
    ) : ReadyRoute()
    data object Guide : ReadyRoute()
    data object Recordings : ReadyRoute()
    data class RecordingPlayer(
        val start: RecordingsViewModel.PlayStart,
        val startAtSec: Int,
        /** Where Back goes: Recordings, or Channels after Continue watching. */
        val returnTo: ReadyRoute = Recordings,
    ) : ReadyRoute()
}

/**
 * Root navigation driven by [AppViewModel.phase].
 * Mirrors phone [app.bowtie.BowtieRoot]; factories stay in this module.
 */
@Composable
fun TvRoot(
    appViewModel: AppViewModel,
    modifier: Modifier = Modifier,
) {
    val phase by appViewModel.phase.collectAsStateWithLifecycle()

    when (val p = phase) {
        is AppViewModel.Phase.Connect -> {
            ConnectScreen(appViewModel = appViewModel, modifier = modifier)
        }
        is AppViewModel.Phase.Checking -> {
            LaunchedEffect(Unit) { appViewModel.start() }
            Box(
                modifier = modifier
                    .fillMaxSize()
                    .background(BowtieColors.bg),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    text = "Loading…",
                    style = BowtieType.body,
                    color = BowtieColors.dim,
                )
            }
        }
        is AppViewModel.Phase.Unreachable -> {
            UnreachableScreen(appViewModel = appViewModel, modifier = modifier)
        }
        is AppViewModel.Phase.Login -> {
            LoginScreen(appViewModel = appViewModel, modifier = modifier)
        }
        is AppViewModel.Phase.Ready -> {
            ReadyShell(
                appViewModel = appViewModel,
                user = p.user,
                modifier = modifier,
            )
        }
    }
}

@Composable
private fun ReadyShell(
    appViewModel: AppViewModel,
    user: User,
    modifier: Modifier = Modifier,
) {
    val client = appViewModel.client
    if (client == null) {
        // Defensive — should not happen in Ready.
        Box(
            modifier = modifier
                .fillMaxSize()
                .background(BowtieColors.bg),
        )
        return
    }

    val context = LocalContext.current
    val caps = remember(client.server) { Caps.current(context) }
    val owner = context as ViewModelStoreOwner
    val factory = remember(client, caps) {
        ReadyViewModelFactory(client = client, caps = caps, filterPrefs = GuideFilterStore(context.applicationContext))
    }

    val channelListViewModel: ChannelListViewModel = viewModel(
        viewModelStoreOwner = owner,
        key = "channelList-${client.server}",
        factory = factory,
    )
    val playerViewModel: PlayerViewModel = viewModel(
        viewModelStoreOwner = owner,
        key = "player-${client.server}",
        factory = factory,
    )
    val recordingsViewModel: RecordingsViewModel = viewModel(
        viewModelStoreOwner = owner,
        key = "recordings-${client.server}",
        factory = factory,
    )
    val continueWatchingViewModel: ContinueWatchingViewModel = viewModel(
        viewModelStoreOwner = owner,
        key = "continueWatching-${client.server}",
        factory = factory,
    )

    val guideViewModel: GuideGridViewModel = viewModel(
        viewModelStoreOwner = owner,
        key = "guide-${client.server}",
        factory = factory,
    )

    var route by remember(client.server) { mutableStateOf<ReadyRoute>(ReadyRoute.Channels) }
    val listState by channelListViewModel.state.collectAsStateWithLifecycle()
    val channelList = when (val s = listState) {
        is ChannelListViewModel.LoadState.Loaded -> s.rows.map { it.channel }
        else -> emptyList()
    }

    when (val r = route) {
        is ReadyRoute.Channels -> {
            ChannelRailScreen(
                user = user,
                channelListViewModel = channelListViewModel,
                playerViewModel = playerViewModel,
                onOpenChannel = { channel ->
                    val nowTitle = when (val s = channelListViewModel.state.value) {
                        is ChannelListViewModel.LoadState.Loaded ->
                            s.rows.find { it.channel.id == channel.id }
                                ?.nowNext?.now?.title
                        else -> null
                    }
                    playerViewModel.play(channel)
                    route = ReadyRoute.Player(channel = channel, nowTitle = nowTitle)
                },
                onOpenSettings = { route = ReadyRoute.Settings },
                onOpenRecordings = { route = ReadyRoute.Recordings },
                onOpenGuide = { route = ReadyRoute.Guide },
                continueWatching = continueWatchingViewModel,
                onResumeRecording = { r ->
                    when (val res = recordingsViewModel.resume(r)) {
                        is RecordingsViewModel.Resume.Ready -> {
                            route = ReadyRoute.RecordingPlayer(res.start, res.startAtSec, returnTo = ReadyRoute.Channels)
                            null
                        }
                        is RecordingsViewModel.Resume.Failed -> res.message
                    }
                },
                awaitRecordingSaves = recordingsViewModel::awaitSaves,
                modifier = modifier,
            )
        }
        is ReadyRoute.Guide -> {
            TvGuideScreen(
                viewModel = guideViewModel,
                onWatch = { channel ->
                    val nowTitle = (guideViewModel.state.value as? GuideGridViewModel.LoadState.Loaded)
                        ?.rows?.find { it.channel.id == channel.id }
                        ?.programs?.let { GuideLogic.nowNext(it, Instant.now()).now?.title }
                    playerViewModel.play(channel)
                    route = ReadyRoute.Player(channel = channel, nowTitle = nowTitle, returnTo = ReadyRoute.Guide)
                },
                onBack = { route = ReadyRoute.Channels },
                modifier = modifier,
            )
        }
        is ReadyRoute.Recordings -> {
            TvRecordingsScreen(
                viewModel = recordingsViewModel,
                onPlay = { start, at -> route = ReadyRoute.RecordingPlayer(start, at) },
                onBack = { route = ReadyRoute.Channels },
                modifier = modifier,
            )
        }
        is ReadyRoute.RecordingPlayer -> {
            TvRecordingPlayerScreen(
                start = r.start,
                startAtSec = r.startAtSec,
                server = client.server,
                viewModel = recordingsViewModel,
                onBack = { route = r.returnTo },
                modifier = modifier,
            )
        }
        is ReadyRoute.Settings -> {
            SettingsScreen(
                appViewModel = appViewModel,
                user = user,
                onBack = { route = ReadyRoute.Channels },
                modifier = modifier,
            )
        }
        is ReadyRoute.Player -> {
            val zapList = channelList.ifEmpty { listOf(r.channel) }
            TvPlayerScreen(
                channel = r.channel,
                channels = zapList,
                playerViewModel = playerViewModel,
                server = client.server,
                maxQuality = user.maxQuality,
                nowTitle = r.nowTitle,
                onChannelChanged = { channel, nowTitle ->
                    route = ReadyRoute.Player(channel = channel, nowTitle = nowTitle, returnTo = r.returnTo)
                },
                onBack = { route = r.returnTo },
                modifier = modifier,
                programEndMs = { channel -> channelListViewModel.programEndMs(channel) },
            )
        }
    }
}

/**
 * Builds [AppViewModel] with [EncryptedTokenStore] and a real [BowtieClient] factory.
 * TV-module own copy — mirrors phone Nav.kt factory pattern.
 */
class AppViewModelFactory(
    private val application: Application,
    private val store: TokenStore = EncryptedTokenStore(application),
    private val clientFactory: (HttpUrl) -> BowtieClient = { url ->
        BowtieClient(server = url, store = store)
    },
) : ViewModelProvider.Factory {
    @Suppress("UNCHECKED_CAST")
    override fun <T : ViewModel> create(modelClass: Class<T>): T {
        if (modelClass.isAssignableFrom(AppViewModel::class.java)) {
            return AppViewModel(
                store = store,
                clientFactory = clientFactory,
            ) as T
        }
        error("Unknown ViewModel class: ${modelClass.name}")
    }
}

private class ReadyViewModelFactory(
    private val client: BowtieClient,
    private val caps: ClientCaps,
    private val filterPrefs: GuideFilterPrefs,
) : ViewModelProvider.Factory {
    @Suppress("UNCHECKED_CAST")
    override fun <T : ViewModel> create(modelClass: Class<T>): T {
        return when {
            modelClass.isAssignableFrom(ChannelListViewModel::class.java) ->
                ChannelListViewModel(client = client, filterPrefs = filterPrefs) as T
            modelClass.isAssignableFrom(PlayerViewModel::class.java) ->
                PlayerViewModel(client = client, caps = caps) as T
            modelClass.isAssignableFrom(RecordingsViewModel::class.java) ->
                RecordingsViewModel(client = client) as T
            modelClass.isAssignableFrom(GuideGridViewModel::class.java) ->
                GuideGridViewModel(client = client) as T
            modelClass.isAssignableFrom(ContinueWatchingViewModel::class.java) ->
                ContinueWatchingViewModel(client = client) as T
            else -> error("Unknown ViewModel class: ${modelClass.name}")
        }
    }
}
