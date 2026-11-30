package app.bowtie.core.offline

import java.io.File

/** The system's background downloader (Android's DownloadManager in the app). */
interface Downloader {
    /**
     * Starts downloading [url] (no bearer; the URL carries its token) into
     * [dest]. Returns an id for [state] and [remove].
     */
    fun enqueue(url: String, dest: File, title: String, description: String, allowMobileData: Boolean): Long

    fun state(id: Long): TransferState

    /** Cancels a download and deletes its partial file. */
    fun remove(id: Long)
}
