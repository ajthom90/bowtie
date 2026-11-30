package app.bowtie.core.offline

import app.bowtie.core.BowtieJson
import app.bowtie.core.Recording
import kotlinx.serialization.Serializable
import java.io.File

/**
 * A recording saved on this device for offline viewing: what's needed to
 * list and play it with no server (the recording as the server described it,
 * including commercial breaks), plus the local resume position.
 */
@Serializable
data class OfflineDownload(
    /** Folder name: server and recording id. */
    val key: String,
    /** The server it came from (its base URL). */
    val server: String,
    val recording: Recording,
    /** Readable name the server suggested, e.g. "Show - Episode (2026-11-28).mp4". */
    val fileName: String = "",
    val sizeBytes: Long = 0,
    /** The system download's id while it is in progress (-1 when none). */
    val systemId: Long = -1,
    /** The file is complete. */
    val complete: Boolean = false,
    /** Resume position, saved locally while watching. */
    val positionSec: Int = 0,
    /** The position has been sent to the server. */
    val positionSynced: Boolean = true,
    /** When it was added (epoch ms), for ordering. */
    val addedAtMs: Long = 0,
)

/**
 * Downloads on disk: one folder per download under [root], holding
 * `meta.json` and `video.mp4`. Pure file I/O, so it works with no server.
 */
class OfflineDownloads(private val root: File) {

    fun folder(key: String): File = File(root, key)

    fun videoFile(key: String): File = File(folder(key), VIDEO)

    /** Every download, newest first. Folders with unreadable metadata are skipped. */
    @Synchronized
    fun list(): List<OfflineDownload> {
        val dirs = root.listFiles { f -> f.isDirectory } ?: return emptyList()
        return dirs.mapNotNull { read(it.name) }.sortedByDescending { it.addedAtMs }
    }

    @Synchronized
    fun get(key: String): OfflineDownload? = read(key)

    @Synchronized
    fun save(d: OfflineDownload) {
        val dir = folder(d.key)
        dir.mkdirs()
        val tmp = File(dir, "$META.tmp")
        tmp.writeText(BowtieJson.encodeToString(OfflineDownload.serializer(), d))
        if (!tmp.renameTo(File(dir, META))) {
            File(dir, META).writeText(tmp.readText())
            tmp.delete()
        }
    }

    /** Applies [change] to the stored download (no-op when it's gone). */
    @Synchronized
    fun update(key: String, change: (OfflineDownload) -> OfflineDownload): OfflineDownload? {
        val d = read(key) ?: return null
        val next = change(d)
        save(next)
        return next
    }

    @Synchronized
    fun delete(key: String) {
        folder(key).deleteRecursively()
    }

    @Synchronized
    fun deleteAll() {
        root.listFiles()?.forEach { it.deleteRecursively() }
    }

    private fun read(key: String): OfflineDownload? {
        val meta = File(folder(key), META)
        if (!meta.isFile) return null
        return try {
            BowtieJson.decodeFromString(OfflineDownload.serializer(), meta.readText())
        } catch (_: Exception) {
            null
        }
    }

    companion object {
        const val META = "meta.json"
        const val VIDEO = "video.mp4"

        /** Folder name for a recording on a server: "<host>_<port>-<id>". */
        fun keyFor(server: String, recordingId: Long): String {
            val host = server.substringAfter("://").substringBefore('/')
            val safe = host.replace(Regex("[^A-Za-z0-9.-]"), "_")
            return "$safe-$recordingId"
        }
    }
}
