package app.bowtie.core.offline

import app.bowtie.core.BowtieClientRecordingsTest.Companion.recordingJson
import app.bowtie.core.BowtieError
import app.bowtie.core.BowtieJson
import app.bowtie.core.Recording
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DownloadLogicTest {
    private fun rec(state: String = "ready"): Recording =
        BowtieJson.decodeFromString(Recording.serializer(), recordingJson(state = state))

    private fun dl(complete: Boolean = false, pos: Int = 0) =
        OfflineDownload(key = "k", server = "http://s", recording = rec(), sizeBytes = 2L shl 30, complete = complete, positionSec = pos)

    @Test
    fun room() {
        assertTrue(DownloadLogic.hasRoom(3L shl 30, 2L shl 30))
        assertFalse(DownloadLogic.hasRoom((2L shl 30) + 1, 2L shl 30))
    }

    @Test
    fun onlyPlayableReadyRecordings() {
        assertTrue(DownloadLogic.canDownload(rec()))
        assertFalse(DownloadLogic.canDownload(rec(state = "converting")))
        assertFalse(DownloadLogic.canDownload(rec().copy(locked = true)))
    }

    @Test
    fun labels() {
        assertEquals("Preparing…", DownloadLogic.preparingLabel(0.0))
        assertEquals("Preparing 42%", DownloadLogic.preparingLabel(0.427))
        assertEquals("Downloading 50%", DownloadLogic.statusLine(dl(), TransferState.Running(50, 100)))
        assertEquals("Waiting for Wi-Fi · 10%", DownloadLogic.statusLine(dl(), TransferState.Waiting(10, 100, forWifi = true)))
        assertEquals("Download failed: no space", DownloadLogic.statusLine(dl(), TransferState.Failed("no space")))
        assertTrue(DownloadLogic.statusLine(dl(complete = true, pos = 125), null).endsWith("Watched to 2:05"))
    }

    @Test
    fun retryOnlyForStoppedDownloads() {
        assertTrue(DownloadLogic.canRetry(dl(), TransferState.Failed("x")))
        assertTrue(DownloadLogic.canRetry(dl(), TransferState.Missing))
        assertFalse(DownloadLogic.canRetry(dl(), TransferState.Running(1, 2)))
        assertFalse(DownloadLogic.canRetry(dl(complete = true), TransferState.Missing))
    }

    @Test
    fun serverReasonsShowAsSent() {
        val full = "the server doesn't have enough free space to prepare this download"
        assertEquals(full, DownloadLogic.errorMessage(BowtieError.Server(507, full)))
    }
}
