package app.bowtie.offline

import android.app.DownloadManager
import android.content.Context
import android.net.Uri
import android.os.Environment
import android.os.StatFs
import app.bowtie.core.player.PlayerEngine
import app.bowtie.core.offline.Downloader
import app.bowtie.core.offline.TransferState
import java.io.File

/**
 * Android's [DownloadManager]: downloads in the background with a progress
 * notification, survives the app closing, and resumes after a dropped
 * connection. Files go to the app's own external files folder (no storage
 * permission; removed with the app).
 */
class SystemDownloader(context: Context) : Downloader {
    private val dm = context.getSystemService(Context.DOWNLOAD_SERVICE) as DownloadManager

    override fun enqueue(url: String, dest: File, title: String, description: String, allowMobileData: Boolean): Long {
        dest.parentFile?.mkdirs()
        dest.delete()
        val req = DownloadManager.Request(Uri.parse(url))
            .setTitle(title)
            .setDescription(description)
            .setDestinationUri(Uri.fromFile(dest))
            .setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE)
            .setAllowedOverMetered(allowMobileData)
            .setAllowedOverRoaming(false)
            .addRequestHeader("User-Agent", PlayerEngine.USER_AGENT)
        return dm.enqueue(req)
    }

    override fun state(id: Long): TransferState {
        dm.query(DownloadManager.Query().setFilterById(id))?.use { c ->
            if (!c.moveToFirst()) return TransferState.Missing
            val status = c.getInt(c.getColumnIndexOrThrow(DownloadManager.COLUMN_STATUS))
            val bytes = c.getLong(c.getColumnIndexOrThrow(DownloadManager.COLUMN_BYTES_DOWNLOADED_SO_FAR))
            val total = c.getLong(c.getColumnIndexOrThrow(DownloadManager.COLUMN_TOTAL_SIZE_BYTES))
            val reason = c.getInt(c.getColumnIndexOrThrow(DownloadManager.COLUMN_REASON))
            return when (status) {
                DownloadManager.STATUS_PENDING -> TransferState.Queued
                DownloadManager.STATUS_RUNNING -> TransferState.Running(bytes, total)
                DownloadManager.STATUS_PAUSED -> TransferState.Waiting(
                    bytes,
                    total,
                    forWifi = reason == DownloadManager.PAUSED_QUEUED_FOR_WIFI,
                )
                DownloadManager.STATUS_SUCCESSFUL -> TransferState.Done
                DownloadManager.STATUS_FAILED -> TransferState.Failed(failureText(reason))
                else -> TransferState.Queued
            }
        }
        return TransferState.Missing
    }

    override fun remove(id: Long) {
        dm.remove(id)
    }

    private fun failureText(reason: Int): String = when (reason) {
        DownloadManager.ERROR_INSUFFICIENT_SPACE -> "not enough space on this device"
        DownloadManager.ERROR_DEVICE_NOT_FOUND -> "storage isn't available"
        DownloadManager.ERROR_CANNOT_RESUME, DownloadManager.ERROR_HTTP_DATA_ERROR -> "the connection dropped"
        // 403/404: the link expired or the server dropped its copy; Try again asks for a fresh one.
        403, 404 -> "the link expired"
        else -> "couldn't reach your server"
    }

    companion object {
        /** Where downloads live (null when the device's storage isn't available). */
        fun root(context: Context): File? =
            context.getExternalFilesDir(Environment.DIRECTORY_MOVIES)?.let { File(it, "recordings") }

        fun freeBytes(dir: File): Long = try {
            dir.mkdirs()
            StatFs(dir.path).availableBytes
        } catch (_: IllegalArgumentException) {
            0
        }
    }
}
