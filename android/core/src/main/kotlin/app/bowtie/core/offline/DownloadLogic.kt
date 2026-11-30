package app.bowtie.core.offline

import app.bowtie.core.BowtieError
import app.bowtie.core.Recording
import app.bowtie.core.RecordingLogic

/** What a system download is doing. */
sealed class TransferState {
    data object Queued : TransferState()
    data class Running(val bytes: Long, val total: Long) : TransferState()
    /** Paused by the system: usually waiting for Wi-Fi or a connection. */
    data class Waiting(val bytes: Long, val total: Long, val forWifi: Boolean) : TransferState()
    data object Done : TransferState()
    data class Failed(val reason: String) : TransferState()
    /** The system no longer knows this download. */
    data object Missing : TransferState()
}

/** Wording and decisions for offline downloads (phone app). */
object DownloadLogic {
    /** Free space kept beyond the file itself. */
    const val SPACE_MARGIN_BYTES = 200L shl 20

    fun hasRoom(freeBytes: Long, sizeBytes: Long): Boolean = freeBytes >= sizeBytes + SPACE_MARGIN_BYTES

    fun noRoomMessage(sizeBytes: Long, freeBytes: Long): String =
        "Not enough space on this device: the download needs ${RecordingLogic.formatSize(sizeBytes)} " +
            "and ${RecordingLogic.formatSize(freeBytes.coerceAtLeast(0))} is free."

    /** Only ready recordings the caller may play can be downloaded. */
    fun canDownload(r: Recording): Boolean = r.state == Recording.READY && !r.locked

    /** Button text while the server prepares the file. */
    fun preparingLabel(progress: Double): String {
        val pct = (progress.coerceIn(0.0, 1.0) * 100).toInt()
        return if (pct > 0) "Preparing $pct%" else "Preparing…"
    }

    /** One line under a download in the Downloads list. */
    fun statusLine(d: OfflineDownload, t: TransferState?): String {
        if (d.complete) {
            val size = RecordingLogic.formatSize(d.sizeBytes)
            return if (d.positionSec > 10) "$size · Watched to ${RecordingLogic.formatClock(d.positionSec)}" else size
        }
        return when (t) {
            null, TransferState.Queued -> "Waiting to download"
            is TransferState.Running -> "Downloading ${percent(t.bytes, t.total)}"
            is TransferState.Waiting ->
                if (t.forWifi) "Waiting for Wi-Fi · ${percent(t.bytes, t.total)}" else "Waiting for a connection · ${percent(t.bytes, t.total)}"
            TransferState.Done -> "Finishing…"
            is TransferState.Failed -> "Download failed: ${t.reason}"
            TransferState.Missing -> "Download stopped"
        }
    }

    fun percent(bytes: Long, total: Long): String =
        if (total > 0) "${(bytes * 100 / total).coerceIn(0, 100)}%" else RecordingLogic.formatSize(bytes)

    /** Whether the row should offer Try again. */
    fun canRetry(d: OfflineDownload, t: TransferState?): Boolean =
        !d.complete && (t is TransferState.Failed || t == TransferState.Missing)

    /** Error text for preparing a download. The server's own words when it sent some. */
    fun errorMessage(e: Throwable): String = when {
        e is BowtieError.Server && e.status in setOf(409, 503, 507) && e.message.isNotBlank() -> e.message
        else -> RecordingLogic.errorMessage(e)
    }

    /** Sign-out and switching servers remove downloads. */
    const val SIGN_OUT_NOTE = "Signing out also removes downloaded recordings from this device."
}
