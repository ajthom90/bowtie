package app.bowtie

import android.app.Application
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.CircularProgressIndicator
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
import app.bowtie.core.BowtieClient
import app.bowtie.core.Caps
import app.bowtie.core.Channel
import app.bowtie.core.ClientCaps
import app.bowtie.core.EncryptedTokenStore
import app.bowtie.core.GuideFilterPrefs
import app.bowtie.core.GuideFilterStore
import app.bowtie.core.TokenStore
import app.bowtie.core.User
import app.bowtie.core.vm.AppViewModel
import app.bowtie.core.vm.ChannelListViewModel
import app.bowtie.core.vm.ContinueWatchingViewModel
import app.bowtie.core.vm.PlayerViewModel
import app.bowtie.core.vm.RecordingsViewModel
import app.bowtie.core.vm.SearchViewModel
import app.bowtie.ui.ChannelListScreen
import app.bowtie.ui.ConnectScreen
import app.bowtie.ui.LoginScreen
import app.bowtie.ui.PlayerScreen
import app.bowtie.ui.RecordingPlayerScreen
import app.bowtie.ui.RecordingsScreen
import app.bowtie.ui.SearchScreen
import app.bowtie.ui.SettingsScreen
import app.bowtie.ui.UnreachableScreen
import okhttp3.HttpUrl

/** In-app routes once [AppViewModel.Phase.Ready]. */
private sealed class ReadyRoute {
    data object Channels : ReadyRoute()
    data object Settings : ReadyRoute()
    data class Player(val channel: Channel, val nowTitle: String?) : ReadyRoute()
    data object Recordings : ReadyRoute()
    data object Search : ReadyRoute()
    data class RecordingPlayer(
        val start: RecordingsViewModel.PlayStart,
        val startAtSec: Int,
        /** Where Back goes: Recordings, or Channels after Continue watching. */
        val returnTo: ReadyRoute = Recordings,
    ) : ReadyRoute()
}

/**
 * Root navigation driven by [AppViewModel.phase].
 * No Navigation-Compose dependency (global allowlist).
 */
@Composable
fun BowtieRoot(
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
                CircularProgressIndicator(color = BowtieColors.amber)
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
    val searchViewModel: SearchViewModel = viewModel(
        viewModelStoreOwner = owner,
        key = "search-${client.server}",
        factory = factory,
    )
    val continueWatchingViewModel: ContinueWatchingViewModel = viewModel(
        viewModelStoreOwner = owner,
        key = "continueWatching-${client.server}",
        factory = factory,
    )

    var route by remember(client.server) { mutableStateOf<ReadyRoute>(ReadyRoute.Channels) }

    when (val r = route) {
        is ReadyRoute.Channels -> {
            ChannelListScreen(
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
                onOpenSearch = { route = ReadyRoute.Search },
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
        is ReadyRoute.Search -> {
            SearchScreen(
                viewModel = searchViewModel,
                onWatch = { channel, title ->
                    playerViewModel.play(channel)
                    route = ReadyRoute.Player(channel = channel, nowTitle = title)
                },
                onBack = { route = ReadyRoute.Channels },
                modifier = modifier,
            )
        }
        is ReadyRoute.Recordings -> {
            RecordingsScreen(
                viewModel = recordingsViewModel,
                onPlay = { start, at -> route = ReadyRoute.RecordingPlayer(start, at) },
                onBack = { route = ReadyRoute.Channels },
                continueWatching = continueWatchingViewModel,
                modifier = modifier,
            )
        }
        is ReadyRoute.RecordingPlayer -> {
            RecordingPlayerScreen(
                start = r.start,
                startAtSec = r.startAtSec,
                server = client.server,
                viewModel = recordingsViewModel,
                onBack = { route = r.returnTo },
                modifier = modifier,
                backLabel = if (r.returnTo == ReadyRoute.Channels) "Channels" else "Recordings",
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
            PlayerScreen(
                channel = r.channel,
                playerViewModel = playerViewModel,
                server = client.server,
                maxQuality = user.maxQuality,
                nowTitle = r.nowTitle,
                onBack = { route = ReadyRoute.Channels },
                modifier = modifier,
                programEndMs = { channel -> channelListViewModel.programEndMs(channel) },
            )
        }
    }
}

/**
 * Builds [AppViewModel] with [EncryptedTokenStore] and a real [BowtieClient] factory.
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
            modelClass.isAssignableFrom(SearchViewModel::class.java) ->
                SearchViewModel(client = client) as T
            modelClass.isAssignableFrom(ContinueWatchingViewModel::class.java) ->
                ContinueWatchingViewModel(client = client) as T
            else -> error("Unknown ViewModel class: ${modelClass.name}")
        }
    }
}
