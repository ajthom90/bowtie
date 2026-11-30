package app.bowtie.core.vm

import app.bowtie.core.BowtieClientRecordingsTest.Companion.recordingJson
import app.bowtie.core.BowtieJson
import app.bowtie.core.Recording
import app.bowtie.core.RecordingDownload
import app.bowtie.core.offline.Downloader
import app.bowtie.core.offline.OfflineDownloads
import app.bowtie.core.offline.TransferState
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File

class DownloadsViewModelTest {
    @get:Rule val tmp = TemporaryFolder()

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    @After
    fun tearDown() = scope.cancel()

    private class FakeDownloader : Downloader {
        val enqueued = mutableListOf<Triple<String, File, Boolean>>()
        val removed = mutableListOf<Long>()
        var next: TransferState = TransferState.Running(10, 100)

        override fun enqueue(url: String, dest: File, title: String, description: String, allowMobileData: Boolean): Long {
            enqueued += Triple(url, dest, allowMobileData)
            return enqueued.size.toLong()
        }

        override fun state(id: Long): TransferState = next
        override fun remove(id: Long) {
            removed += id
        }
    }

    private val rec: Recording = BowtieJson.decodeFromString(Recording.serializer(), recordingJson(id = 7, state = "ready"))
    private val answers = ArrayDeque<RecordingDownload>()
    private val positions = mutableListOf<Pair<Long, Int>>()
    private var positionFails = false
    private val downloader = FakeDownloader()
    private var free = 100L shl 30

    private fun ready(size: Long = 1000) = RecordingDownload(
        state = RecordingDownload.READY, url = "/api/v1/recordings/7/download/original.mp4?token=t",
        sizeBytes = size, fileName = "Jeopardy!.mp4", positionSec = 60,
    )

    private fun vm(signedIn: Boolean = true) = DownloadsViewModel(
        store = OfflineDownloads(tmp.root),
        downloader = downloader,
        server = if (!signedIn) null else DownloadsViewModel.Server(
            baseUrl = "http://tv:8400/",
            prepare = { answers.removeFirst() },
            savePosition = { id, sec ->
                if (positionFails) error("offline")
                positions += id to sec
            },
            resolve = { "http://tv:8400$it" },
        ),
        freeBytes = { free },
        allowMobileData = { false },
        io = Dispatchers.IO,
        pollMs = 1,
        scope = scope,
    )

    @Test
    fun downloadPreparesThenEnqueuesIntoTheStore() = runBlocking {
        answers += RecordingDownload(state = RecordingDownload.PREPARING, progress = 0.5)
        answers += ready()
        val v = vm()
        assertTrue(v.download(rec))
        val (url, dest, mobile) = downloader.enqueued.single()
        assertEquals("http://tv:8400/api/v1/recordings/7/download/original.mp4?token=t", url)
        assertEquals(OfflineDownloads.VIDEO, dest.name)
        assertFalse(mobile)
        val item = v.state.value.items.single()
        assertEquals(OfflineDownloads.keyFor("http://tv:8400/", 7), item.key)
        assertEquals(60, item.download.positionSec)
        assertEquals(TransferState.Running(10, 100), item.transfer)
        assertFalse(item.playable)
        assertNotNull(v.itemFor(7))
        assertTrue(v.state.value.preparing.isEmpty())

        // The system finishes: the download becomes complete and playable.
        dest.writeText("mp4data")
        downloader.next = TransferState.Done
        v.refresh()
        val done = v.state.value.items.single()
        assertTrue(done.playable)
        assertEquals(7L, done.download.sizeBytes)
        assertEquals(-1L, done.download.systemId)
    }

    @Test
    fun failedPrepareShowsTheServersReason() = runBlocking {
        answers += RecordingDownload(state = RecordingDownload.FAILED, error = "Preparing the download failed. Try again.")
        val v = vm()
        assertFalse(v.download(rec))
        assertEquals("Preparing the download failed. Try again.", v.state.value.message)
        assertTrue(downloader.enqueued.isEmpty())
    }

    @Test
    fun noRoomOnTheDevice() = runBlocking {
        answers += ready(size = 2L shl 30)
        free = 1L shl 30
        val v = vm()
        assertFalse(v.download(rec))
        assertTrue(v.state.value.message!!.startsWith("Not enough space"))
        assertTrue(downloader.enqueued.isEmpty())
    }

    @Test
    fun deleteRemovesTheSystemDownloadAndFiles() = runBlocking {
        answers += ready()
        val v = vm()
        v.download(rec)
        v.delete(v.state.value.items.single())
        assertEquals(listOf(1L), downloader.removed)
        assertTrue(v.state.value.items.isEmpty())
    }

    @Test
    fun positionsSavedOfflineSyncLater() = runBlocking {
        answers += ready()
        val v = vm()
        v.download(rec)
        val key = v.state.value.items.single().key
        v.savePosition(key, 125_400)
        var tries = 0
        while (OfflineDownloads(tmp.root).get(key)?.positionSec != 125 && tries++ < 200) delay(10)
        positionFails = true
        v.syncPositions()
        assertTrue(positions.isEmpty())
        assertFalse(OfflineDownloads(tmp.root).get(key)!!.positionSynced)

        positionFails = false
        v.syncPositions()
        assertEquals(listOf(7L to 125), positions)
        assertTrue(OfflineDownloads(tmp.root).get(key)!!.positionSynced)
    }

    @Test
    fun withoutAServerListingAndDeletingStillWork() = runBlocking {
        answers += ready()
        vm().download(rec)
        val offline = vm(signedIn = false)
        offline.refresh()
        assertEquals(1, offline.state.value.items.size)
        assertFalse(offline.download(rec))
        assertNull(offline.itemFor(7))
        offline.deleteAll()
        assertTrue(offline.state.value.items.isEmpty())
    }
}
