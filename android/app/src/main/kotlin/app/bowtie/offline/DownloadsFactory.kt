package app.bowtie.offline

import android.content.Context
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import app.bowtie.core.BowtieClient
import app.bowtie.core.ServerUrl
import app.bowtie.core.offline.OfflineDownloads
import app.bowtie.core.vm.DownloadsViewModel
import java.io.File

/** Builds [DownloadsViewModel] for a signed-in [client], or for no server (null). */
class DownloadsFactory(
    private val context: Context,
    private val client: BowtieClient?,
) : ViewModelProvider.Factory {
    @Suppress("UNCHECKED_CAST")
    override fun <T : ViewModel> create(modelClass: Class<T>): T {
        require(modelClass.isAssignableFrom(DownloadsViewModel::class.java)) { "Unknown ViewModel class: ${modelClass.name}" }
        val app = context.applicationContext
        val root = downloadsRoot(app)
        val prefs = DownloadPrefs(app)
        val server = client?.let { c ->
            DownloadsViewModel.Server(
                baseUrl = c.server.toString(),
                prepare = { id -> c.prepareRecordingDownload(id) },
                savePosition = { id, sec -> c.saveRecordingPosition(id, sec) },
                resolve = { path -> ServerUrl.resolve(path, c.server).toString() },
            )
        }
        return DownloadsViewModel(
            store = OfflineDownloads(root),
            downloader = SystemDownloader(app),
            server = server,
            freeBytes = { SystemDownloader.freeBytes(root) },
            allowMobileData = { prefs.allowMobileData },
        ) as T
    }

    companion object {
        fun downloadsRoot(context: Context): File =
            SystemDownloader.root(context) ?: File(context.filesDir, "recordings")

        /** Whether any download exists (for the entry point on Connect and Login). */
        fun hasDownloads(context: Context): Boolean =
            OfflineDownloads(downloadsRoot(context.applicationContext)).list().isNotEmpty()
    }
}
