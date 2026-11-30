package app.bowtie.core.vm

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import app.bowtie.core.Recording
import app.bowtie.core.RecordingDownload
import app.bowtie.core.offline.DownloadLogic
import app.bowtie.core.offline.Downloader
import app.bowtie.core.offline.OfflineDownload
import app.bowtie.core.offline.OfflineDownloads
import app.bowtie.core.offline.TransferState
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * Offline downloads: prepare a recording on the server, hand the file to the
 * system downloader, list what's on the device (also with no server), keep
 * the local resume position, and send it to the server when it's reachable.
 *
 * [server] and the server calls are null when there's no signed-in server
 * (the Downloads screen opened from Connect or Login): listing, playing and
 * deleting still work.
 */
class DownloadsViewModel(
    private val store: OfflineDownloads,
    private val downloader: Downloader,
    private val server: Server?,
    private val freeBytes: () -> Long,
    private val allowMobileData: () -> Boolean,
    private val now: () -> Long = System::currentTimeMillis,
    private val io: CoroutineDispatcher = Dispatchers.IO,
    private val pollMs: Long = PREPARE_POLL_MS,
    scope: CoroutineScope? = null,
) : ViewModel() {

    /** The signed-in server, for downloading and syncing positions. */
    class Server(
        /** Base URL, as stored with each download. */
        val baseUrl: String,
        val prepare: suspend (recordingId: Long) -> RecordingDownload,
        val savePosition: suspend (recordingId: Long, positionSec: Int) -> Unit,
        /** Server-relative URL → absolute. */
        val resolve: (String) -> String,
    )

    data class Item(val download: OfflineDownload, val transfer: TransferState?) {
        val key: String get() = download.key
        val playable: Boolean get() = download.complete
    }

    data class UiState(
        val items: List<Item> = emptyList(),
        /** Recording id → progress (0..1) while the server prepares it. */
        val preparing: Map<Long, Double> = emptyMap(),
        val message: String? = null,
    )

    private val workScope: CoroutineScope = scope ?: viewModelScope
    private val _state = MutableStateFlow(UiState())
    val state: StateFlow<UiState> = _state.asStateFlow()

    /** Reads the downloads and the system's progress; marks finished ones complete. */
    suspend fun refresh() {
        val items = withContext(io) {
            store.list().map { d ->
                if (d.complete) return@map Item(d, null)
                val t = if (d.systemId >= 0) downloader.state(d.systemId) else TransferState.Missing
                if (t == TransferState.Done && store.videoFile(d.key).isFile) {
                    val size = store.videoFile(d.key).length()
                    val done = store.update(d.key) { it.copy(complete = true, systemId = -1, sizeBytes = size) } ?: d
                    Item(done, null)
                } else {
                    Item(d, t)
                }
            }
        }
        _state.update { it.copy(items = items) }
    }

    /** The download for a recording on the signed-in server, if any. */
    fun itemFor(recordingId: Long): Item? {
        val s = server ?: return null
        val key = OfflineDownloads.keyFor(s.baseUrl, recordingId)
        return _state.value.items.firstOrNull { it.key == key }
    }

    /**
     * Prepares [r] on the server (following its progress), checks there's
     * room, and starts the system download. Returns false with [UiState.message] set.
     */
    suspend fun download(r: Recording): Boolean {
        val s = server ?: return false
        if (r.id in _state.value.preparing) return false
        _state.update { it.copy(preparing = it.preparing + (r.id to 0.0), message = null) }
        try {
            val ready = prepare(s, r.id)
            val free = withContext(io) { freeBytes() }
            if (!DownloadLogic.hasRoom(free, ready.sizeBytes)) {
                _state.update { it.copy(message = DownloadLogic.noRoomMessage(ready.sizeBytes, free)) }
                return false
            }
            val key = OfflineDownloads.keyFor(s.baseUrl, r.id)
            withContext(io) {
                store.get(key)?.let { old -> if (old.systemId >= 0) downloader.remove(old.systemId) }
                store.delete(key)
                val base = OfflineDownload(
                    key = key,
                    server = s.baseUrl,
                    recording = r,
                    fileName = ready.fileName,
                    sizeBytes = ready.sizeBytes,
                    positionSec = ready.positionSec,
                    addedAtMs = now(),
                )
                store.save(base) // the folder exists before the system writes into it
                val title = if (r.subtitle.isNotEmpty()) "${r.title} · ${r.subtitle}" else r.title
                val id = downloader.enqueue(
                    url = s.resolve(ready.url),
                    dest = store.videoFile(key),
                    title = title,
                    description = "Bowtie recording",
                    allowMobileData = allowMobileData(),
                )
                store.save(base.copy(systemId = id))
            }
            refresh()
            _state.update { it.copy(message = "Downloading \u201c${r.title}\u201d. It's in Downloads.") }
            return true
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            val msg = if (e is PrepareFailed) e.message else DownloadLogic.errorMessage(e)
            _state.update { it.copy(message = msg) }
            return false
        } finally {
            _state.update { it.copy(preparing = it.preparing - r.id) }
        }
    }

    /** [download] on the view model's scope, so leaving the screen doesn't stop it. */
    fun start(r: Recording) {
        workScope.launch { download(r) }
    }

    /** Download again after a failure (same recording, fresh link). */
    suspend fun retry(item: Item): Boolean = download(item.download.recording)

    suspend fun delete(item: Item) {
        withContext(io) {
            val d = store.get(item.key)
            if (d != null && d.systemId >= 0) downloader.remove(d.systemId)
            store.delete(item.key)
        }
        refresh()
    }

    /** Sign-out: every download on the device goes. */
    suspend fun deleteAll() {
        withContext(io) {
            store.list().forEach { if (it.systemId >= 0) downloader.remove(it.systemId) }
            store.deleteAll()
        }
        refresh()
    }

    /** Saves the local resume position (from the offline player; never blocks). */
    fun savePosition(key: String, positionMs: Long) {
        val sec = (positionMs / 1000).toInt().coerceAtLeast(0)
        workScope.launch {
            withContext(io) {
                store.update(key) { it.copy(positionSec = sec, positionSynced = false) }
            }
        }
    }

    /**
     * Sends positions saved offline to the signed-in server (best-effort;
     * the rest wait for next time).
     */
    suspend fun syncPositions() {
        val s = server ?: return
        val pending = withContext(io) { store.list() }.filter { !it.positionSynced && it.server == s.baseUrl }
        for (d in pending) {
            try {
                s.savePosition(d.recording.id, d.positionSec)
                withContext(io) {
                    store.update(d.key) { cur ->
                        // A newer local save while sending stays unsynced.
                        if (cur.positionSec == d.positionSec) cur.copy(positionSynced = true) else cur
                    }
                }
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                // Offline or the recording is gone on the server: try again later.
            }
        }
    }

    fun clearMessage() {
        _state.update { it.copy(message = null) }
    }

    private suspend fun prepare(s: Server, id: Long): RecordingDownload {
        while (true) {
            val d = s.prepare(id)
            when (d.state) {
                RecordingDownload.READY -> return d
                RecordingDownload.FAILED -> throw PrepareFailed(d.error.ifBlank { "Preparing the download failed. Try again." })
                else -> {
                    _state.update { it.copy(preparing = it.preparing + (id to d.progress.coerceIn(0.0, 1.0))) }
                    delay(pollMs)
                }
            }
        }
    }

    private class PrepareFailed(override val message: String) : Exception(message)

    companion object {
        const val PREPARE_POLL_MS = 1_500L
    }
}
