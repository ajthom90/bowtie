package app.bowtie.core.offline

import app.bowtie.core.BowtieClientRecordingsTest.Companion.recordingJson
import app.bowtie.core.BowtieJson
import app.bowtie.core.Recording
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File

class OfflineDownloadsTest {
    @get:Rule val tmp = TemporaryFolder()

    private fun rec(id: Long): Recording = BowtieJson.decodeFromString(Recording.serializer(), recordingJson(id = id, state = "ready"))

    @Test
    fun keyIsSafeAndPerServer() {
        assertEquals("192.168.1.5_8400-7", OfflineDownloads.keyFor("http://192.168.1.5:8400/", 7))
        assertEquals("tv.example.com-7", OfflineDownloads.keyFor("https://tv.example.com", 7))
    }

    @Test
    fun saveListUpdateDelete() {
        val store = OfflineDownloads(tmp.root)
        assertTrue(store.list().isEmpty())
        val a = OfflineDownload(key = "s-1", server = "http://s", recording = rec(1), addedAtMs = 1)
        val b = OfflineDownload(key = "s-2", server = "http://s", recording = rec(2), addedAtMs = 2)
        store.save(a)
        store.save(b)
        assertEquals(listOf("s-2", "s-1"), store.list().map { it.key })
        assertEquals("Jeopardy!", store.get("s-1")!!.recording.title)

        store.update("s-1") { it.copy(positionSec = 90, positionSynced = false) }
        assertEquals(90, store.get("s-1")!!.positionSec)
        assertFalse(store.get("s-1")!!.positionSynced)
        assertNull(store.update("gone") { it })

        store.videoFile("s-2").writeText("mp4")
        store.delete("s-2")
        assertFalse(store.folder("s-2").exists())
        assertEquals(listOf("s-1"), store.list().map { it.key })

        store.deleteAll()
        assertTrue(store.list().isEmpty())
    }

    @Test
    fun unreadableMetadataIsSkipped() {
        val store = OfflineDownloads(tmp.root)
        File(tmp.root, "junk").mkdirs()
        File(File(tmp.root, "junk"), OfflineDownloads.META).writeText("{not json")
        store.save(OfflineDownload(key = "s-1", server = "http://s", recording = rec(1)))
        assertEquals(listOf("s-1"), store.list().map { it.key })
    }

    @Test
    fun missingRootListsNothing() {
        assertTrue(OfflineDownloads(File(tmp.root, "nope")).list().isEmpty())
    }
}
