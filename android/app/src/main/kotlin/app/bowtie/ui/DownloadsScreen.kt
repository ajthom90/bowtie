package app.bowtie.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.repeatOnLifecycle
import app.bowtie.BowtieColors
import app.bowtie.BowtieDimens
import app.bowtie.BowtieType
import app.bowtie.core.RecordingLogic
import app.bowtie.core.offline.DownloadLogic
import app.bowtie.core.offline.TransferState
import app.bowtie.core.vm.DownloadsViewModel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import java.time.Instant

/** How often the list reads download progress while shown. */
private const val PROGRESS_POLL_MS = 1_000L

/**
 * Recordings saved on this device. Works with no server: plays the file,
 * shows download progress, and deletes. [canRetry] is false when there's no
 * signed-in server to ask for a fresh download.
 */
@Composable
fun DownloadsScreen(
    viewModel: DownloadsViewModel,
    onPlay: (DownloadsViewModel.Item) -> Unit,
    onBack: () -> Unit,
    backLabel: String,
    canRetry: Boolean,
    modifier: Modifier = Modifier,
) {
    val state by viewModel.state.collectAsStateWithLifecycle()
    val lifecycleOwner = LocalLifecycleOwner.current
    val scope = rememberCoroutineScope()
    val snackbar = remember { SnackbarHostState() }
    var confirmDelete by remember { mutableStateOf<DownloadsViewModel.Item?>(null) }

    BackHandler { onBack() }

    LaunchedEffect(viewModel, lifecycleOwner) {
        lifecycleOwner.lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            viewModel.syncPositions()
            while (isActive) {
                viewModel.refresh()
                delay(PROGRESS_POLL_MS)
            }
        }
    }

    LaunchedEffect(state.message) {
        val msg = state.message ?: return@LaunchedEffect
        snackbar.showSnackbar(msg)
        viewModel.clearMessage()
    }

    Box(modifier = modifier.fillMaxSize().background(BowtieColors.bg)) {
        Column(Modifier.fillMaxSize()) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 8.dp, vertical = 12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                TextButton(onClick = onBack) {
                    Text("‹ $backLabel", color = BowtieColors.amber)
                }
                Text(
                    text = "Downloads",
                    style = BowtieType.title,
                    color = BowtieColors.text,
                    modifier = Modifier.padding(start = 4.dp),
                )
            }
            HorizontalDivider(color = BowtieColors.line)
            LazyColumn(Modifier.fillMaxSize()) {
                if (state.items.isEmpty()) {
                    item {
                        Text(
                            text = "No downloads yet. In Recordings, choose Download on a recording to watch it without a connection.",
                            style = BowtieType.body,
                            color = BowtieColors.dim,
                            modifier = Modifier.padding(BowtieDimens.screenPadding),
                        )
                    }
                }
                items(state.items, key = { it.key }) { item ->
                    DownloadRow(
                        item = item,
                        canRetry = canRetry,
                        onPlay = { onPlay(item) },
                        onRetry = { viewModel.start(item.download.recording) },
                        onDelete = { confirmDelete = item },
                    )
                    HorizontalDivider(color = BowtieColors.line)
                }
            }
        }
        SnackbarHost(snackbar, modifier = Modifier.align(Alignment.BottomCenter))
    }

    confirmDelete?.let { item ->
        AlertDialog(
            onDismissRequest = { confirmDelete = null },
            title = { Text("Remove \"${item.download.recording.title}\" from this device?") },
            text = { Text("The recording stays on your Bowtie server.") },
            confirmButton = {
                TextButton(onClick = {
                    confirmDelete = null
                    scope.launch { viewModel.delete(item) }
                }) { Text("Remove", color = BowtieColors.alert) }
            },
            dismissButton = {
                TextButton(onClick = { confirmDelete = null }) {
                    Text("Keep it", color = BowtieColors.text)
                }
            },
            containerColor = BowtieColors.surface,
        )
    }
}

@Composable
private fun DownloadRow(
    item: DownloadsViewModel.Item,
    canRetry: Boolean,
    onPlay: () -> Unit,
    onRetry: () -> Unit,
    onDelete: () -> Unit,
) {
    val r = item.download.recording
    val failed = item.transfer is TransferState.Failed || item.transfer == TransferState.Missing
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clickable(enabled = item.playable, onClick = onPlay)
            .padding(horizontal = BowtieDimens.screenPadding, vertical = 12.dp),
    ) {
        Text(r.title, style = BowtieType.body, color = BowtieColors.text, maxLines = 2)
        if (r.subtitle.isNotEmpty()) {
            Text(r.subtitle, style = BowtieType.label, color = BowtieColors.dim, maxLines = 1)
        }
        Spacer(Modifier.height(4.dp))
        Text(
            text = "${r.channelName} · ${RecordingLogic.formatWhen(r.start, r.stop, Instant.now())}",
            style = BowtieType.label,
            color = BowtieColors.dim,
        )
        Text(
            text = DownloadLogic.statusLine(item.download, item.transfer),
            style = BowtieType.label,
            color = if (failed) BowtieColors.alert else if (item.playable) BowtieColors.dim else BowtieColors.amber,
        )
        Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            if (item.playable) {
                TextButton(onClick = onPlay) { Text("Play", color = BowtieColors.amber) }
            }
            if (canRetry && DownloadLogic.canRetry(item.download, item.transfer)) {
                TextButton(onClick = onRetry) { Text("Try again", color = BowtieColors.amber) }
            }
            TextButton(onClick = onDelete) {
                Text(if (item.playable) "Remove" else "Cancel", color = BowtieColors.alert)
            }
        }
    }
}
