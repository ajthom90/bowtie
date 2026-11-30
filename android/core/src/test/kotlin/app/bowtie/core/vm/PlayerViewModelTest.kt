package app.bowtie.core.vm

import app.bowtie.core.BowtieClient
import app.bowtie.core.Channel
import app.bowtie.core.ClientCaps
import app.bowtie.core.IdleWatch
import app.bowtie.core.InMemoryTokenStore
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.delay
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import okhttp3.mockwebserver.SocketPolicy
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger

/**
 * PlayerViewModel tests: real [BowtieClient] over MockWebServer.
 *
 * Debounce uses virtual time (`advanceTimeBy`) — never wall-clock sleeps for
 * the 400ms window. After virtual debounce, a short pump loop drains
 * `Dispatchers.IO` completions from OkHttp/MockWebServer back onto the test
 * scheduler (advanceUntilIdle alone returns while IO is still in flight).
 */
@OptIn(ExperimentalCoroutinesApi::class)
class PlayerViewModelTest {

    private lateinit var server: MockWebServer
    private lateinit var store: InMemoryTokenStore

    private val sampleCaps = ClientCaps(
        videoCodecs = listOf("h264", "hevc"),
        audioCodecs = listOf("aac", "ac3", "eac3"),
        maxHeight = 1080,
        profile = "",
    )

    private val ch1 = Channel(id = 1, guideNumber = "1", name = "One", logoUrl = "")
    private val ch2 = Channel(id = 2, guideNumber = "2", name = "Two", logoUrl = "")
    private val ch3 = Channel(id = 3, guideNumber = "3", name = "Three", logoUrl = "")

    private val recorded = CopyOnWriteArrayList<BodyRequest>()
    private val createSeq = AtomicInteger(0)

    /** Scripted session POST status codes (empty → always 200). */
    private var createStatusCodes: List<Int> = emptyList()
    private var createBodies: List<String> = emptyList()

    /** Session POSTs get no answer (a slow start still in progress). */
    @Volatile
    private var createHangs = false

    /** When set, session POSTs wait for it before answering (a start in progress). */
    @Volatile
    private var createGate: java.util.concurrent.CountDownLatch? = null

    /** Heartbeat answer (status, body). */
    @Volatile
    private var heartbeatResponse: Pair<Int, String> = 204 to ""

    /** Wall clock for recovery and "Still watching?". */
    @Volatile
    private var clockMs: Long = 1_000_000L

    @Before
    fun setUp() {
        Dispatchers.setMain(StandardTestDispatcher())
        server = MockWebServer()
        store = InMemoryTokenStore()
        recorded.clear()
        createSeq.set(0)
        createStatusCodes = emptyList()
        createBodies = emptyList()
        heartbeatResponse = 204 to ""
        createHangs = false
        createGate = null

        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                // Snapshot body now — RecordedRequest body can only be read once.
                val bodyUtf8 = try {
                    request.body.readUtf8()
                } catch (_: Exception) {
                    ""
                }
                recorded.add(BodyRequest(request, bodyUtf8))
                val path = request.path.orEmpty()
                val method = request.method.orEmpty()

                if (method == "POST" && path == "/api/v1/auth/login") {
                    return MockResponse().setBody(tokenPairJson())
                }
                if (method == "POST" && path == "/api/v1/sessions") {
                    if (createHangs) {
                        return MockResponse().setSocketPolicy(SocketPolicy.NO_RESPONSE)
                    }
                    createGate?.await(10, java.util.concurrent.TimeUnit.SECONDS)
                    val n = createSeq.incrementAndGet()
                    val code = createStatusCodes.getOrElse(n - 1) { 200 }
                    if (code != 200) {
                        val errBody = when (code) {
                            422 -> """{"error":"profile not available"}"""
                            404 -> """{"error":"channel not found"}"""
                            403 -> PARENTAL_BODY
                            503 -> """{"error":"all tuners in use","sessions":[]}"""
                            else -> """{"error":"fail"}"""
                        }
                        return MockResponse().setResponseCode(code).setBody(errBody)
                    }
                    val body = createBodies.getOrElse(n - 1) {
                        createdSessionJson(viewerId = "viewer-$n")
                    }
                    return MockResponse().setBody(body)
                }
                if (method == "POST" && path.contains("/heartbeat")) {
                    val (code, body) = heartbeatResponse
                    return MockResponse().setResponseCode(code).setBody(body)
                }
                if (method == "DELETE" && path.startsWith("/api/v1/sessions/")) {
                    return MockResponse().setResponseCode(204)
                }
                return MockResponse().setResponseCode(500).setBody("""{"error":"unhandled $method $path"}""")
            }
        }
        server.start()
    }

    @After
    fun tearDown() {
        server.shutdown()
        Dispatchers.resetMain()
    }

    /** Captures method/path/body because MockWebServer bodies are one-shot. */
    private data class BodyRequest(
        val method: String?,
        val path: String?,
        val body: String,
    ) {
        constructor(req: RecordedRequest, body: String) : this(req.method, req.path, body)
    }

    private fun allRecorded(): List<BodyRequest> = recorded.toList()

    private fun tokenPairJson(
        access: String = "access-1",
        refresh: String = "refresh-1",
    ) = """
        {
          "accessToken":"$access",
          "refreshToken":"$refresh",
          "user":{"id":1,"username":"alice","role":"viewer","maxQuality":"high"}
        }
    """.trimIndent()

    private fun createdSessionJson(viewerId: String) =
        """{"viewerId":"$viewerId","playlistUrl":"/api/v1/stream/$viewerId/index.m3u8?token=t"}"""

    private suspend fun authedClient(): BowtieClient {
        val c = BowtieClient(server.url("/"), store, OkHttpClient())
        c.login("alice", "secret")
        return c
    }

    private fun sessionCreates(): List<BodyRequest> =
        allRecorded().filter { it.method == "POST" && it.path == "/api/v1/sessions" }

    private fun sessionDeletes(): List<BodyRequest> =
        allRecorded().filter {
            it.method == "DELETE" && it.path.orEmpty().startsWith("/api/v1/sessions/")
        }

    private fun heartbeats(): List<BodyRequest> =
        allRecorded().filter {
            it.method == "POST" && it.path.orEmpty().contains("/heartbeat")
        }

    private fun makeVm(
        client: BowtieClient,
        scope: kotlinx.coroutines.CoroutineScope,
        debounceMs: Long = 400,
        heartbeatIntervalMs: Long = PlayerViewModel.HEARTBEAT_INTERVAL_MS,
        /** When true, heartbeats use virtual [delay] so cadence tests can advance time. */
        enableHeartbeat: Boolean = false,
    ): PlayerViewModel = PlayerViewModel(
        nowMs = { clockMs },
        client = client,
        caps = sampleCaps,
        debounceMs = debounceMs,
        scope = scope,
        heartbeatIntervalMs = heartbeatIntervalMs,
        // Default: park forever without scheduling so advanceUntilIdle stays finite.
        heartbeatSleeper = if (enableHeartbeat) {
            { ms -> delay(ms) }
        } else {
            { awaitCancellation() }
        },
    )

    /**
     * Advance virtual debounce, then pump until [condition] (or timeout).
     * Pumping is required because [BowtieClient] uses [Dispatchers.IO].
     *
     * Uses stepped [advanceTimeBy] + [runCurrent] (not [advanceUntilIdle]) so an
     * open-ended heartbeat delay cannot keep the scheduler busy forever.
     * Stepping also covers the case where DELETE IO finishes *after* the first
     * advance and only then schedules the debounce sleep.
     */
    private fun TestScope.advanceDebounceAndPump(
        debounceMs: Long = 400,
        timeoutMs: Long = 20_000,
        condition: () -> Boolean = { true },
    ) {
        val deadline = System.nanoTime() + timeoutMs * 1_000_000L
        // At least one debounce step so a already-parked sleeper wakes.
        advanceTimeBy(debounceMs)
        runCurrent()
        while (!condition()) {
            if (System.nanoTime() > deadline) {
                error("timeout waiting for condition after debounce")
            }
            // Brief park so Dispatchers.IO / MockWebServer can finish (not debounce).
            Thread.sleep(2)
            runCurrent()
            if (condition()) break
            // Newly-scheduled debounce after DELETE IO — step virtual time again.
            advanceTimeBy(debounceMs)
            runCurrent()
        }
    }

    private fun TestScope.playThroughDebounce(
        vm: PlayerViewModel,
        channel: Channel = ch1,
        debounceMs: Long = 400,
    ) {
        vm.play(channel)
        advanceDebounceAndPump(debounceMs) {
            vm.state.value !is PlayerViewModel.State.Starting
        }
    }

    private fun TestScope.installMain() {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
    }

    // ── Debounced triple-play → one create ──────────────────────────────────

    @Test
    fun rapidTriplePlayCreatesExactlyOneSession() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)

        vm.play(ch1)
        vm.play(ch2)
        vm.play(ch3)

        advanceDebounceAndPump {
            vm.state.value is PlayerViewModel.State.Playing
        }

        assertEquals("exactly one create after triple-play debounce", 1, sessionCreates().count())
        assertEquals(3L, vm.currentChannel.value?.id)
        val state = vm.state.value
        assertTrue("expected Playing, got $state", state is PlayerViewModel.State.Playing)
        assertEquals("viewer-1", (state as PlayerViewModel.State.Playing).s.viewerId)

        val body = sessionCreates().single().body
        assertTrue("body=$body", body.contains("\"channelId\":3"))
    }

    // ── Slow start note ─────────────────────────────────────────────────────

    @Test
    fun slowStartNoteAfterFiveSecondsResetOnZap() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)
        createHangs = true

        vm.play(ch1)
        advanceTimeBy(4_900)
        runCurrent()
        assertTrue(vm.state.value is PlayerViewModel.State.Starting)
        assertFalse("not before 5 s", vm.slowStart.value)
        assertEquals("Starting…", PlayerViewModel.startingText(vm.slowStart.value))

        advanceTimeBy(200)
        runCurrent()
        assertTrue(vm.state.value is PlayerViewModel.State.Starting)
        assertTrue("after 5 s still starting", vm.slowStart.value)
        assertEquals(
            "Still starting — the stream is buffering. This can take a little while.",
            PlayerViewModel.startingText(vm.slowStart.value),
        )

        // A zap is a new start: back to "Starting…" and a fresh 5 s.
        vm.play(ch2)
        runCurrent()
        assertFalse(vm.slowStart.value)
        advanceTimeBy(4_900)
        runCurrent()
        assertFalse(vm.slowStart.value)
        advanceTimeBy(200)
        runCurrent()
        assertTrue(vm.slowStart.value)

        vm.stop()
        assertFalse("leaving clears it", vm.slowStart.value)
    }

    @Test
    fun slowStartNoteGoesWhenTheServerAnswers() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)
        val gate = java.util.concurrent.CountDownLatch(1)
        createGate = gate

        vm.play(ch1)
        advanceTimeBy(5_100)
        runCurrent()
        assertTrue(vm.state.value is PlayerViewModel.State.Starting)
        assertTrue("the note is up", vm.slowStart.value)

        // The server answers: the start is over, and so is the note.
        gate.countDown()
        advanceDebounceAndPump { vm.state.value is PlayerViewModel.State.Playing }
        assertFalse("note cleared once playing", vm.slowStart.value)
        vm.stop()
    }

    // ── Zap: delete old then create new ─────────────────────────────────────

    @Test
    fun zapDeletesOldThenCreatesNew() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)

        playThroughDebounce(vm, ch1)
        val first = vm.state.value
        assertTrue("expected Playing, got $first", first is PlayerViewModel.State.Playing)
        assertEquals("viewer-1", (first as PlayerViewModel.State.Playing).s.viewerId)
        assertEquals(1, sessionCreates().count())
        assertEquals(0, sessionDeletes().count())

        vm.play(ch2)
        advanceDebounceAndPump {
            val s = vm.state.value
            s is PlayerViewModel.State.Playing &&
                (s as PlayerViewModel.State.Playing).s.viewerId == "viewer-2"
        }

        val second = vm.state.value
        assertTrue("expected Playing, got $second", second is PlayerViewModel.State.Playing)
        assertEquals("viewer-2", (second as PlayerViewModel.State.Playing).s.viewerId)
        assertEquals(2, sessionCreates().count())

        val deletes = sessionDeletes()
        assertEquals(1, deletes.count())
        assertTrue(
            "zap must DELETE the old viewer: ${deletes[0].path}",
            deletes[0].path!!.endsWith("/viewer-1"),
        )

        val snapshot = allRecorded()
        val deleteIdx = snapshot.indexOfFirst {
            it.method == "DELETE" && it.path.orEmpty().contains("viewer-1")
        }
        val createIndices = snapshot.indices.filter {
            snapshot[it].method == "POST" && snapshot[it].path == "/api/v1/sessions"
        }
        assertEquals(2, createIndices.size)
        assertTrue("DELETE old before POST new", deleteIdx < createIndices[1])
    }

    // ── setProfile sends effectiveCaps ──────────────────────────────────────

    @Test
    fun setProfileSendsEffectiveCapsInRequestBody() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)

        playThroughDebounce(vm, ch1)
        assertEquals(1, sessionCreates().count())

        vm.setProfile("medium")
        advanceDebounceAndPump {
            sessionCreates().count() >= 2 &&
                vm.state.value is PlayerViewModel.State.Playing
        }

        assertEquals(ch1.id, vm.currentChannel.value?.id)
        assertEquals("medium", vm.selectedProfile)

        val creates = sessionCreates()
        assertEquals(2, creates.count())
        val body = creates[1].body
        assertTrue("body=$body", body.contains("\"channelId\":1"))
        assertTrue("body=$body", body.contains("\"profile\":\"medium\""))
        assertTrue("body=$body", body.contains("\"maxHeight\":1080"))
        assertTrue("body=$body", body.contains("\"h264\""))
        assertTrue("body=$body", body.contains("\"hevc\""))
    }

    // ── 422 fallback ────────────────────────────────────────────────────────

    @Test
    fun negotiation422RetriesOnceWithAutoProfile() = runTest {
        installMain()
        createStatusCodes = listOf(422, 200)
        createBodies = listOf(
            "",
            createdSessionJson("auto-ok"),
        )
        val client = authedClient()
        val vm = makeVm(client, this)
        vm.selectedProfile = "high"

        vm.play(ch1)
        advanceDebounceAndPump {
            vm.state.value is PlayerViewModel.State.Playing
        }

        val creates = sessionCreates()
        assertEquals(2, creates.count())
        val first = creates[0].body
        val second = creates[1].body
        assertTrue("first=$first", first.contains("\"profile\":\"high\""))
        assertTrue("second=$second", second.contains("\"profile\":\"\""))
        assertEquals("", vm.selectedProfile)

        val state = vm.state.value
        assertTrue("expected Playing, got $state", state is PlayerViewModel.State.Playing)
        assertEquals("auto-ok", (state as PlayerViewModel.State.Playing).s.viewerId)
    }

    @Test
    fun negotiation422TwiceFailsWithDeviceCantPlay() = runTest {
        installMain()
        createStatusCodes = listOf(422, 422)
        val client = authedClient()
        val vm = makeVm(client, this)
        vm.selectedProfile = "original"

        vm.play(ch1)
        advanceDebounceAndPump {
            vm.state.value is PlayerViewModel.State.Failed
        }

        val creates = sessionCreates()
        assertEquals(2, creates.count())
        val first = creates[0].body
        val second = creates[1].body
        assertTrue("first=$first", first.contains("\"profile\":\"original\""))
        assertTrue("second=$second", second.contains("\"profile\":\"\""))

        val state = vm.state.value
        assertTrue("expected Failed, got $state", state is PlayerViewModel.State.Failed)
        assertEquals(
            PlayerViewModel.DEVICE_CANT_PLAY_MESSAGE,
            (state as PlayerViewModel.State.Failed).message,
        )
        assertEquals("", vm.selectedProfile)
    }

    // ── stop ────────────────────────────────────────────────────────────────

    @Test
    fun stopDeletesSessionAndReturnsToIdle() = runTest {
        installMain()
        createBodies = listOf(createdSessionJson("to-stop"))
        val client = authedClient()
        val vm = makeVm(client, this)

        playThroughDebounce(vm, ch1)
        assertTrue(vm.state.value is PlayerViewModel.State.Playing)

        vm.stop()
        advanceDebounceAndPump(debounceMs = 0) {
            sessionDeletes().isNotEmpty() && vm.state.value is PlayerViewModel.State.Idle
        }

        assertEquals(PlayerViewModel.State.Idle, vm.state.value)
        assertNull(vm.currentChannel.value)
        val deletes = sessionDeletes()
        assertEquals(1, deletes.count())
        assertTrue(deletes[0].path!!.endsWith("/to-stop"))
    }

    // ── onPlaybackAuthError ─────────────────────────────────────────────────

    @Test
    fun authErrorOnceSilentlyReplaces() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)

        playThroughDebounce(vm, ch1)
        val first = vm.state.value
        assertTrue(first is PlayerViewModel.State.Playing)
        assertEquals("viewer-1", (first as PlayerViewModel.State.Playing).s.viewerId)

        vm.onPlaybackAuthError()
        advanceDebounceAndPump {
            val s = vm.state.value
            s is PlayerViewModel.State.Playing &&
                (s as PlayerViewModel.State.Playing).s.viewerId == "viewer-2"
        }

        val second = vm.state.value
        assertTrue("expected Playing after silent replace, got $second", second is PlayerViewModel.State.Playing)
        assertEquals("viewer-2", (second as PlayerViewModel.State.Playing).s.viewerId)
        assertEquals(2, sessionCreates().count())
        assertEquals(1, sessionDeletes().count())
    }

    @Test
    fun authErrorTwiceGoesToFailed() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)

        playThroughDebounce(vm, ch1)

        vm.onPlaybackAuthError()
        advanceDebounceAndPump {
            vm.state.value is PlayerViewModel.State.Playing &&
                sessionCreates().count() >= 2
        }
        assertTrue(
            "expected Playing after first auth failure, got ${vm.state.value}",
            vm.state.value is PlayerViewModel.State.Playing,
        )

        vm.onPlaybackAuthError()
        advanceUntilIdle()

        val state = vm.state.value
        assertTrue("expected Failed, got $state", state is PlayerViewModel.State.Failed)
        assertEquals(
            PlayerViewModel.PLAYBACK_AUTH_FAILED_MESSAGE,
            (state as PlayerViewModel.State.Failed).message,
        )
        assertEquals(2, sessionCreates().count())
    }

    // ── 404 → Failed + channelsStale ────────────────────────────────────────

    @Test
    fun create404FailsAndSignalsChannelsStale() = runTest {
        installMain()
        createStatusCodes = listOf(404)
        val client = authedClient()
        val vm = makeVm(client, this)

        assertFalse(vm.channelsStale.value)

        vm.play(ch1)
        advanceDebounceAndPump {
            vm.state.value is PlayerViewModel.State.Failed
        }

        val state = vm.state.value
        assertTrue("expected Failed, got $state", state is PlayerViewModel.State.Failed)
        assertEquals(
            PlayerViewModel.CHANNEL_NOT_FOUND_MESSAGE,
            (state as PlayerViewModel.State.Failed).message,
        )
        assertTrue("channelsStale should be true after 404", vm.channelsStale.value)
        assertEquals(1, sessionCreates().count())
    }

    // ── Parental controls (403 code "parental") ─────────────────────────────

    @Test
    fun create403ParentalShowsServerMessage() = runTest {
        installMain()
        createStatusCodes = listOf(403)
        val client = authedClient()
        val vm = makeVm(client, this)

        playThroughDebounce(vm, ch1)

        assertEquals(
            PlayerViewModel.State.Failed("Blocked by parental controls (rated TV-MA)"),
            vm.state.value,
        )
        assertEquals("no silent retry for a parental block", 1, sessionCreates().size)
        vm.stop()
        runCurrent()
    }

    @Test
    fun heartbeat403ParentalFailsWithMessageAndStopsBeating() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this, enableHeartbeat = true)

        playThroughDebounce(vm, ch1)
        assertTrue(vm.state.value is PlayerViewModel.State.Playing)

        heartbeatResponse = 403 to PARENTAL_BODY
        advanceTimeBy(PlayerViewModel.HEARTBEAT_INTERVAL_MS)
        advanceDebounceAndPump(debounceMs = 0) {
            vm.state.value is PlayerViewModel.State.Failed
        }
        assertEquals(
            PlayerViewModel.State.Failed("Blocked by parental controls (rated TV-MA)"),
            vm.state.value,
        )
        val beats = heartbeats().size

        advanceTimeBy(PlayerViewModel.HEARTBEAT_INTERVAL_MS * 3)
        runCurrent()
        Thread.sleep(50)
        runCurrent()
        assertEquals("beats stop after a parental block", beats, heartbeats().size)
        vm.stop()
        runCurrent()
    }

    @Test
    fun heartbeatOtherErrorKeepsPlaying() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this, enableHeartbeat = true)

        playThroughDebounce(vm, ch1)
        heartbeatResponse = 500 to """{"error":"boom"}"""
        advanceTimeBy(PlayerViewModel.HEARTBEAT_INTERVAL_MS)
        advanceDebounceAndPump(debounceMs = 0) { heartbeats().isNotEmpty() }
        Thread.sleep(50)
        runCurrent()
        assertTrue(vm.state.value is PlayerViewModel.State.Playing)
        vm.stop()
        runCurrent()
    }

    // ── Heartbeats (15s cadence + A6 through-stall) ─────────────────────────

    @Test
    fun heartbeatCadenceEvery15s() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this, enableHeartbeat = true)

        playThroughDebounce(vm, ch1)
        assertEquals("no immediate beat on start", 0, heartbeats().count())

        advanceTimeBy(PlayerViewModel.HEARTBEAT_INTERVAL_MS)
        advanceDebounceAndPump(debounceMs = 0) {
            heartbeats().count() >= 1
        }
        assertEquals(1, heartbeats().count())

        advanceTimeBy(PlayerViewModel.HEARTBEAT_INTERVAL_MS)
        advanceDebounceAndPump(debounceMs = 0) {
            heartbeats().count() >= 2
        }
        assertEquals(2, heartbeats().count())

        val beat = heartbeats()[0]
        assertTrue(
            "path must include token: ${beat.path}",
            beat.path!!.contains("token=t"),
        )
        vm.stop()
        runCurrent()
    }

    @Test
    fun heartbeatContinuesThroughStalled() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this, enableHeartbeat = true)

        playThroughDebounce(vm, ch1)

        advanceTimeBy(PlayerViewModel.HEARTBEAT_INTERVAL_MS)
        advanceDebounceAndPump(debounceMs = 0) {
            heartbeats().count() >= 1
        }
        assertEquals(1, heartbeats().count())

        // A6: stall mid-session; beats must continue.
        vm.onPlaybackStalled()
        assertTrue(vm.state.value is PlayerViewModel.State.Stalled)

        advanceTimeBy(PlayerViewModel.HEARTBEAT_INTERVAL_MS)
        advanceDebounceAndPump(debounceMs = 0) {
            heartbeats().count() >= 2
        }
        assertEquals("beats continue through Stalled", 2, heartbeats().count())

        vm.stop()
        runCurrent()
        val afterStop = heartbeats().count()
        advanceTimeBy(PlayerViewModel.HEARTBEAT_INTERVAL_MS * 2)
        runCurrent()
        Thread.sleep(20)
        runCurrent()
        assertEquals("beats stop on real leave", afterStop, heartbeats().count())
    }

    @Test
    fun streamTokenFromPlaylist() {
        assertEquals(
            "abc",
            PlayerViewModel.streamTokenFromPlaylist("/api/v1/stream/v1/index.m3u8?token=abc"),
        )
        assertEquals(
            "xyz",
            PlayerViewModel.streamTokenFromPlaylist(
                "http://host/api/v1/stream/v1/index.m3u8?token=xyz&other=1",
            ),
        )
        assertNull(PlayerViewModel.streamTokenFromPlaylist("/api/v1/stream/v1/index.m3u8"))
        assertEquals(
            "Jumped to live — paused longer than the buffer",
            PlayerViewModel.OUT_OF_WINDOW_NOTICE,
        )
    }

    // ── Weak signal (heartbeat ?signal=1) ───────────────────────────────────

    private fun signalBody(weak: Boolean) =
        """{"signal":{"strength":96,"quality":46,"symbolQuality":0,"weak":$weak}}"""

    private fun TestScope.beatOnce(vm: PlayerViewModel, expectBeats: Int) {
        advanceTimeBy(PlayerViewModel.HEARTBEAT_INTERVAL_MS)
        advanceDebounceAndPump(debounceMs = 0) { heartbeats().size >= expectBeats }
        // Let the beat's result land back on the test scheduler.
        Thread.sleep(50)
        runCurrent()
    }

    @Test
    fun weakSignalFollowsTheLatestHeartbeat() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this, enableHeartbeat = true)

        playThroughDebounce(vm, ch1)
        assertFalse("unknown until the first beat", vm.weakSignal.value)

        heartbeatResponse = 200 to signalBody(weak = true)
        beatOnce(vm, 1)
        assertTrue(vm.weakSignal.value)
        assertTrue(heartbeats()[0].path!!.contains("signal=1"))

        heartbeatResponse = 200 to signalBody(weak = false)
        beatOnce(vm, 2)
        assertFalse(vm.weakSignal.value)

        heartbeatResponse = 200 to signalBody(weak = true)
        beatOnce(vm, 3)
        assertTrue(vm.weakSignal.value)

        heartbeatResponse = 200 to """{"signal":null}"""
        beatOnce(vm, 4)
        assertFalse("null means unknown: hide", vm.weakSignal.value)

        heartbeatResponse = 200 to signalBody(weak = true)
        beatOnce(vm, 5)
        heartbeatResponse = 204 to ""
        beatOnce(vm, 6)
        assertFalse("older server: hide", vm.weakSignal.value)
        assertTrue(vm.state.value is PlayerViewModel.State.Playing)
        vm.stop()
        runCurrent()
    }

    @Test
    fun weakSignalClearsOnZapAndStop() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this, enableHeartbeat = true)

        playThroughDebounce(vm, ch1)
        heartbeatResponse = 200 to signalBody(weak = true)
        beatOnce(vm, 1)
        assertTrue(vm.weakSignal.value)

        vm.play(ch2)
        assertFalse("a new channel starts unknown", vm.weakSignal.value)
        advanceDebounceAndPump { vm.state.value is PlayerViewModel.State.Playing }
        beatOnce(vm, 2)
        assertTrue(vm.weakSignal.value)

        vm.stop()
        assertFalse(vm.weakSignal.value)
        runCurrent()
    }

    // ── Plain-words errors ──────────────────────────────────────────────────

    @Test
    fun unreachableServerOnStartSaysSoInPlainWords() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)
        server.shutdown()

        vm.play(ch1)
        advanceDebounceAndPump { vm.state.value is PlayerViewModel.State.Failed }

        assertEquals(
            PlayerViewModel.State.Failed(
                "Can't reach your Bowtie server. Check your connection and try again.",
            ),
            vm.state.value,
        )
    }

    @Test
    fun undecodableStartResponseSaysSomethingWentWrong() = runTest {
        installMain()
        createBodies = listOf("not json")
        val client = authedClient()
        val vm = makeVm(client, this)

        playThroughDebounce(vm, ch1)
        assertEquals(PlayerViewModel.State.Failed("Something went wrong. Try again."), vm.state.value)
    }

    @Test
    fun serverStartMessageIsShownAsIs() = runTest {
        installMain()
        createStatusCodes = listOf(500)
        val client = authedClient()
        val vm = makeVm(client, this)

        playThroughDebounce(vm, ch1)
        assertEquals(PlayerViewModel.State.Failed("fail"), vm.state.value)
    }

    @Test
    fun signalExposesTheLatestReading() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this, enableHeartbeat = true)

        playThroughDebounce(vm, ch1)
        assertNull(vm.signal.value)
        heartbeatResponse = 200 to signalBody(weak = true)
        beatOnce(vm, 1)
        assertEquals(
            app.bowtie.core.SignalReading(strength = 96, quality = 46, symbolQuality = 0, weak = true),
            vm.signal.value,
        )
        heartbeatResponse = 204 to ""
        beatOnce(vm, 2)
        assertNull(vm.signal.value)
        vm.stop()
        runCurrent()
    }

    // ── Automatic recovery and "Still watching?" ───────────────────────────

    @Test
    fun playbackFailureOpensANewSessionTwiceThenFailsAndFreesTheTuner() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)
        playThroughDebounce(vm, ch1)

        vm.onPlaybackFailed("stopped")
        assertTrue(vm.reconnecting.value)
        assertEquals("Reconnecting…", PlayerViewModel.startingText(false, vm.reconnecting.value))
        advanceDebounceAndPump { (vm.state.value as? PlayerViewModel.State.Playing)?.s?.viewerId == "viewer-2" }
        assertFalse(vm.reconnecting.value)

        vm.onPlaybackFailed("stopped")
        advanceDebounceAndPump { (vm.state.value as? PlayerViewModel.State.Playing)?.s?.viewerId == "viewer-3" }

        vm.onPlaybackFailed("stopped")
        assertEquals(PlayerViewModel.State.Failed("stopped"), vm.state.value)
        advanceDebounceAndPump(debounceMs = 0) {
            sessionDeletes().any { it.path == "/api/v1/sessions/viewer-3" }
        }
        assertEquals(3, sessionCreates().size)

        // Retry starts over with a fresh budget.
        playThroughDebounce(vm, ch1)
        vm.onPlaybackFailed("stopped")
        advanceDebounceAndPump { (vm.state.value as? PlayerViewModel.State.Playing)?.s?.viewerId == "viewer-5" }
        vm.stop()
        runCurrent()
    }

    @Test
    fun secondAuthErrorFailsAndDeletesTheViewer() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)
        playThroughDebounce(vm, ch1)
        vm.onPlaybackAuthError()
        advanceDebounceAndPump { (vm.state.value as? PlayerViewModel.State.Playing)?.s?.viewerId == "viewer-2" }
        vm.onPlaybackAuthError()
        assertTrue(vm.state.value is PlayerViewModel.State.Failed)
        advanceDebounceAndPump(debounceMs = 0) {
            sessionDeletes().any { it.path == "/api/v1/sessions/viewer-2" }
        }
    }

    @Test
    fun heartbeat404OpensANewSessionWithoutDeletingTheGoneOne() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this, enableHeartbeat = true)
        playThroughDebounce(vm, ch1)

        heartbeatResponse = 404 to """{"error":"viewer not found"}"""
        advanceTimeBy(PlayerViewModel.HEARTBEAT_INTERVAL_MS)
        // The beat goes out on IO: let the server answer it 404 before the new session's beats get 204.
        advanceDebounceAndPump(debounceMs = 0) { heartbeats().isNotEmpty() }
        heartbeatResponse = 204 to ""
        advanceDebounceAndPump {
            (vm.state.value as? PlayerViewModel.State.Playing)?.s?.viewerId == "viewer-2"
        }
        assertTrue(sessionDeletes().none { it.path == "/api/v1/sessions/viewer-1" })
        vm.stop()
        runCurrent()
    }

    @Test
    fun pausedFifteenMinutesAsksThenStopsAndFreesTheTuner() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)
        playThroughDebounce(vm, ch1)
        vm.onPausedChanged(true)

        clockMs += IdleWatch.PAUSED_PROMPT_MS - 1_000
        vm.tickIdle()
        assertNull(vm.idlePromptMs.value)

        clockMs += 1_000
        vm.tickIdle()
        assertEquals(60_000L, vm.idlePromptMs.value)

        // A stray touch doesn't answer it.
        vm.noteActivity()
        clockMs += 60_000
        vm.tickIdle()
        assertEquals(
            PlayerViewModel.State.Failed(IdleWatch.STOPPED_MESSAGE, idleStop = true),
            vm.state.value,
        )
        assertNull(vm.idlePromptMs.value)
        advanceDebounceAndPump(debounceMs = 0) {
            sessionDeletes().any { it.path == "/api/v1/sessions/viewer-1" }
        }
    }

    @Test
    fun keepWatchingAndInputStartTheClockOver() = runTest {
        installMain()
        val client = authedClient()
        val vm = makeVm(client, this)
        playThroughDebounce(vm, ch1)

        clockMs += 3 * 60 * 60_000L
        vm.noteActivity()
        clockMs += 3 * 60 * 60_000L
        vm.tickIdle()
        assertNull(vm.idlePromptMs.value)

        clockMs += 60 * 60_000L
        vm.tickIdle()
        assertTrue(vm.idlePromptMs.value != null)
        vm.keepWatching()
        assertNull(vm.idlePromptMs.value)
        clockMs += 5 * 60_000L
        vm.tickIdle()
        assertTrue(vm.state.value is PlayerViewModel.State.Playing)
        vm.stop()
        runCurrent()
    }

    private companion object {
        const val PARENTAL_BODY =
            """{"error":"Blocked by parental controls (rated TV-MA)","code":"parental"}"""
    }
}
