package app.bowtie.core.vm

import app.bowtie.core.BowtieClient
import app.bowtie.core.BowtieClientRecordingsTest.Companion.TOKEN_PAIR
import app.bowtie.core.BowtieClientRecordingsTest.Companion.recordingJson
import app.bowtie.core.GuideRecordingMark
import app.bowtie.core.InMemoryTokenStore
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.time.Instant
import java.util.concurrent.CopyOnWriteArrayList

/** The grid guide: one GET /guide for the window, and Record from any program. */
class GuideGridViewModelTest {

    private lateinit var server: MockWebServer
    private val guidePaths = CopyOnWriteArrayList<String>()
    private val posts = CopyOnWriteArrayList<String>()
    private var guideCode = 200
    private var createCode = 201
    private var createBody = """{"recording":${recordingJson(id = 9, state = "scheduled")},"warnings":[]}"""
    private var guideBody = """[
        {"channelId":5,"guideNumber":"5.1","name":"KSTP","logoUrl":"","favorite":false,"watchable":true,"programs":[
            {"start":"2026-10-04T01:00:00Z","stop":"2026-10-04T02:00:00Z","title":"Late","subtitle":"","description":"","category":""},
            {"start":"2026-10-04T00:00:00Z","stop":"2026-10-04T01:00:00Z","title":"Early","subtitle":"","description":"","category":""}
        ]},
        {"channelId":9,"guideNumber":"9.1","name":"KMSP","logoUrl":"","favorite":true,"watchable":false,"programs":[]},
        {"channelId":4,"guideNumber":"4.1","name":"WCCO","logoUrl":"","favorite":true,"programs":[]}
    ]"""

    private val clock = Instant.parse("2026-10-04T00:10:00Z")

    @Before
    fun setUp() {
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.path.orEmpty()
                val method = request.method.orEmpty()
                return when {
                    method == "POST" && path == "/api/v1/auth/login" -> MockResponse().setBody(TOKEN_PAIR)
                    method == "GET" && path.startsWith("/api/v1/guide") -> {
                        guidePaths += path
                        MockResponse().setResponseCode(guideCode).setBody(if (guideCode == 200) guideBody else """{"error":"boom"}""")
                    }
                    method == "POST" && path == "/api/v1/recordings" -> {
                        posts += request.body.readUtf8()
                        MockResponse().setResponseCode(createCode).setBody(createBody)
                    }
                    else -> MockResponse().setResponseCode(500).setBody("""{"error":"unhandled"}""")
                }
            }
        }
        server.start()
    }

    @After
    fun tearDown() {
        server.shutdown()
    }

    private suspend fun vm(): GuideGridViewModel {
        val client = BowtieClient(server.url("/"), InMemoryTokenStore())
        client.login("alice", "secret")
        return GuideGridViewModel(client = client, now = { clock })
    }

    private fun GuideGridViewModel.loaded() = state.value as GuideGridViewModel.LoadState.Loaded

    @Test
    fun refresh_loadsTwelveHoursFromTheHalfHour_favoritesFirst() = runBlocking {
        val vm = vm()
        vm.refresh()
        assertEquals(
            "/api/v1/guide?start=2026-10-04T00:00:00Z&stop=2026-10-04T12:00:00Z",
            guidePaths.single(),
        )
        val s = vm.loaded()
        assertEquals(Instant.parse("2026-10-04T00:00:00Z"), s.windowStart)
        assertEquals(listOf(4L, 9L, 5L), s.rows.map { it.channel.id })
        assertFalse(s.rows[1].channel.watchable)
        assertTrue(s.rows[0].channel.watchable)
        assertEquals(listOf("Early", "Late"), s.rows[2].programs.map { it.title })
    }

    @Test
    fun refresh_emptyAndFailed() = runBlocking {
        guideBody = "[]"
        val vm = vm()
        vm.refresh()
        assertEquals(GuideGridViewModel.LoadState.Empty, vm.state.value)

        guideCode = 500
        vm.refresh()
        assertTrue(vm.state.value is GuideGridViewModel.LoadState.Failed)
    }

    @Test
    fun quietRefresh_keepsTheGridWhenItFails() = runBlocking {
        val vm = vm()
        vm.refresh()
        guideCode = 500
        vm.refresh(showLoading = false)
        assertTrue(vm.state.value is GuideGridViewModel.LoadState.Loaded)
    }

    @Test
    fun record_marksTheProgramInTheGrid() = runBlocking {
        val vm = vm()
        vm.refresh()
        val late = vm.loaded().rows.first { it.channel.id == 5L }.programs[1]
        val result = vm.record(channelId = 5, program = late)
        assertTrue(result is ChannelListViewModel.ScheduleResult.Scheduled)
        assertEquals("""{"channelId":5,"programStart":"2026-10-04T01:00:00Z"}""", posts.single())
        val programs = vm.loaded().rows.first { it.channel.id == 5L }.programs
        assertNull(programs[0].recording)
        assertEquals(GuideRecordingMark(id = 9, state = "scheduled"), programs[1].recording)
    }

    @Test
    fun record_409_isConflict() = runBlocking {
        createCode = 409
        createBody = """{"error":"not enough tuners","tunerCount":2,"conflicts":[${recordingJson(state = "scheduled")}]}"""
        val vm = vm()
        vm.refresh()
        val p = vm.loaded().rows.first { it.channel.id == 5L }.programs[0]
        assertTrue(vm.record(channelId = 5, program = p) is ChannelListViewModel.ScheduleResult.Conflict)
        assertNull(vm.loaded().rows.first { it.channel.id == 5L }.programs[0].recording)
    }
}
