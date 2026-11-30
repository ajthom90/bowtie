package app.bowtie.core

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import okhttp3.Call
import okhttp3.Callback
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import java.io.IOException
import java.util.concurrent.TimeUnit
import java.time.Instant
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

/**
 * Viewer-allowlist HTTP client: login/refresh/logout/me/password/channels/guide/sessions.
 *
 * Access token is memory-only. Refresh is **single-flight** (Mutex-coalesced): concurrent
 * 401s share one `/auth/refresh`; the new refresh token is persisted **before** retries.
 *
 * No OkHttp auth interceptor — Media3 must use an unauthenticated data source;
 * stream auth is the playlist `?token=` query (Global Constraints).
 */
class BowtieClient(
    val server: HttpUrl,
    private val store: TokenStore,
    private val okHttp: OkHttpClient = OkHttpClient(),
) {
    /**
     * The same client with a longer read timeout, for [createSession]: the
     * server answers once the stream is ready, which can take ~50 s
     * (OkHttp's default 10 s gave up and said "can't reach").
     */
    private val sessionStartHttp: OkHttpClient by lazy {
        okHttp.newBuilder()
            .readTimeout(SESSION_START_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .build()
    }

    private val _currentUser = MutableStateFlow<User?>(null)
    val currentUser: StateFlow<User?> = _currentUser.asStateFlow()

    @Volatile
    private var accessToken: String? = null

    private val refreshMutex = Mutex()

    suspend fun login(username: String, password: String): User = withContext(Dispatchers.IO) {
        val pair = postUnauthed(
            path = "/api/v1/auth/login",
            bodyJson = BowtieJson.encodeToString(
                LoginRequest(username = username, password = password),
            ),
        )
        applyTokens(pair)
        pair.user
    }

    // ── Quick sign-in (TV apps) ─────────────────────────────────────────────

    /** Start a quick sign-in: a code and QR for a signed-in phone to approve. */
    suspend fun startDeviceSignIn(deviceName: String): DeviceSignIn = withContext(Dispatchers.IO) {
        val body = sendUnauthed(
            path = "/api/v1/auth/device",
            bodyJson = BowtieJson.encodeToString(DeviceStartRequest(deviceName = deviceName)),
        ) { code, text ->
            if (code != 200) throw mapHttpError(code, text)
            text
        }
        BowtieJson.decodeFromString(body)
    }

    /**
     * Poll a quick sign-in. On approval the tokens are applied exactly as
     * [login] does (refresh token persisted, user published).
     */
    suspend fun pollDeviceSignIn(deviceCode: String): DevicePoll = withContext(Dispatchers.IO) {
        sendUnauthed(
            path = "/api/v1/auth/device/token",
            bodyJson = BowtieJson.encodeToString(DeviceTokenRequest(deviceCode = deviceCode)),
        ) { code, text ->
            when (code) {
                200 -> {
                    val pair = BowtieJson.decodeFromString<TokenPair>(text)
                    applyTokens(pair)
                    DevicePoll.SignedIn(pair.user)
                }
                428 -> DevicePoll.Pending
                410 -> DevicePoll.Expired
                else -> throw mapHttpError(code, text)
            }
        }
    }

    /** The QR code PNG at the server-relative [qrUrl] (no auth). 404 once the code expires. */
    suspend fun deviceQrPng(qrUrl: String): ByteArray = withContext(Dispatchers.IO) {
        val request = Request.Builder().url(ServerUrl.resolve(qrUrl, server)).get().build()
        try {
            okHttp.newCall(request).await().use { response ->
                if (!response.isSuccessful) {
                    throw mapHttpError(response.code, response.body?.string().orEmpty())
                }
                response.body?.bytes() ?: ByteArray(0)
            }
        } catch (e: BowtieError) {
            throw e
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            throw BowtieError.Network(e)
        }
    }

    /**
     * Rotate the stored refresh token into a live session.
     * Throws [BowtieError.Unauthorized] when there is no stored token or the
     * server refuses it (the token is then cleared). Any other failure
     * (no connection, timeout, 5xx, a proxy error page) throws
     * [BowtieError.Network] or [BowtieError.Server] and keeps the stored token,
     * so a server reboot or flaky Wi-Fi doesn't sign the user out.
     */
    suspend fun bootstrapFromStoredToken(): User = withContext(Dispatchers.IO) {
        val rt = store.loadRefreshToken() ?: throw BowtieError.Unauthorized
        performRefresh(rt)
        _currentUser.value ?: throw BowtieError.Unauthorized
    }

    /** Best-effort logout; always clears in-memory session and stored refresh token. */
    suspend fun logout() = withContext(Dispatchers.IO) {
        val rt = store.loadRefreshToken()
        if (rt != null) {
            try {
                val request = Request.Builder()
                    .url(apiUrl("/api/v1/auth/logout"))
                    .post(jsonBody(BowtieJson.encodeToString(RefreshRequest(refreshToken = rt))))
                    .header("Content-Type", JSON_MEDIA)
                    .build()
                okHttp.newCall(request).execute().close()
            } catch (_: Exception) {
                // best-effort
            }
        }
        clearSessionKeepServer()
    }

    /**
     * Change the signed-in user's password. The server ends every session of
     * the account and returns a fresh token pair for this device, which is
     * applied so this device stays signed in. (Older servers reply 204 and
     * keep existing sessions; nothing to apply then.)
     */
    suspend fun changePassword(current: String, new: String): Unit = withContext(Dispatchers.IO) {
        val body = authed(
            method = "POST",
            path = "/api/v1/me/password",
            bodyJson = BowtieJson.encodeToString(
                ChangePasswordRequest(currentPassword = current, newPassword = new),
            ),
        )
        if (body.isNotBlank()) {
            applyTokens(BowtieJson.decodeFromString<TokenPair>(body))
        }
    }

    suspend fun channels(): List<Channel> = withContext(Dispatchers.IO) {
        val body = authed("GET", "/api/v1/channels")
        BowtieJson.decodeFromString(body)
    }

    suspend fun guide(start: Instant, stop: Instant): List<GuideChannel> =
        withContext(Dispatchers.IO) {
            val path = "/api/v1/guide?start=${start}&stop=${stop}"
            val body = authed("GET", path)
            BowtieJson.decodeFromString(body)
        }

    /**
     * Upcoming and on-now programs whose title, episode or description contains
     * [query] (case-insensitive); title matches first, then by start time.
     */
    suspend fun searchGuide(query: String, limit: Int = 50): List<GuideSearchResult> =
        withContext(Dispatchers.IO) {
            // Query is spliced as an encoded query: encode it, with %20 rather than '+'.
            val q = java.net.URLEncoder.encode(query, Charsets.UTF_8.name()).replace("+", "%20")
            BowtieJson.decodeFromString(authed("GET", "/api/v1/guide/search?q=$q&limit=$limit"))
        }

    /**
     * Star ([on]) or unstar a channel for the signed-in user (PUT / DELETE, 204, idempotent).
     * Throws [BowtieError.NotFound] when the channel is unknown or disabled.
     */
    suspend fun setFavorite(channelId: Long, on: Boolean): Unit = withContext(Dispatchers.IO) {
        authed(if (on) "PUT" else "DELETE", "/api/v1/me/favorites/$channelId")
        Unit
    }

    /**
     * Channels the user watched recently, newest first (server caps [limit] at 20).
     * A server without favorites/recents answers [BowtieError.NotFound].
     */
    suspend fun recents(limit: Int = 8): List<RecentChannel> = withContext(Dispatchers.IO) {
        val body = authed("GET", "/api/v1/me/recents?limit=$limit")
        BowtieJson.decodeFromString(body)
    }

    /** Clear the user's watch history (204). */
    suspend fun clearRecents(): Unit = withContext(Dispatchers.IO) {
        authed("DELETE", "/api/v1/me/recents")
        Unit
    }

    suspend fun createSession(channelId: Long, caps: ClientCaps): CreatedSession =
        withContext(Dispatchers.IO) {
            val body = authed(
                method = "POST",
                path = "/api/v1/sessions",
                bodyJson = BowtieJson.encodeToString(
                    CreateSessionRequest(channelId = channelId, caps = caps),
                ),
                http = sessionStartHttp,
            )
            BowtieJson.decodeFromString(body)
        }

    /** Best-effort delete; swallows all errors. */
    suspend fun deleteSession(viewerId: String): Unit = withContext(Dispatchers.IO) {
        try {
            authed("DELETE", "/api/v1/sessions/$viewerId")
        } catch (_: Exception) {
            // swallow
        }
    }

    /**
     * Session liveness beat (spec C). Auth is the stream token query param only —
     * never Bearer (avoids racing access-token refresh mid-session). Best-effort,
     * except that a viewer stopped by parental controls throws
     * [BowtieError.Parental] so the player can say why.
     *
     * Asks for antenna reception (`signal=1`): returns the reading, or null when
     * unknown (older servers answer an empty 204; errors are swallowed).
     */
    suspend fun heartbeat(viewerId: String, token: String): SignalReading? = withContext(Dispatchers.IO) {
        var parental: BowtieError.Parental? = null
        var gone = false
        var signal: SignalReading? = null
        try {
            val path = "/api/v1/sessions/$viewerId/heartbeat?signal=1&token=${java.net.URLEncoder.encode(token, Charsets.UTF_8.name())}"
            val request = Request.Builder()
                .url(apiUrl(path))
                .post("".toRequestBody(null))
                .build()
            okHttp.newCall(request).execute().use { response ->
                // Any 2xx is success; every other status is swallowed (best-effort) except parental.
                val body = response.body?.string().orEmpty()
                if (response.code == 403) parental = parentalError(body)
                // 404: the server no longer knows this viewer (reaped, or restarted).
                if (response.code == 404) gone = true
                if (response.isSuccessful && body.isNotBlank()) {
                    signal = BowtieJson.decodeFromString<HeartbeatResponse>(body).signal
                }
            }
        } catch (_: Exception) {
            // swallow
        }
        parental?.let { throw it }
        if (gone) throw BowtieError.NotFound
        signal
    }

    suspend fun me(): User = withContext(Dispatchers.IO) {
        val body = authed("GET", "/api/v1/me")
        val user = BowtieJson.decodeFromString<User>(body)
        _currentUser.value = user
        user
    }

    // ── DVR recordings ──────────────────────────────────────────────────────

    /** Everyone's recordings; [tab] filters upcoming / recorded / missed (null = all). */
    suspend fun recordings(tab: RecordingLogic.Tab? = null): List<Recording> =
        withContext(Dispatchers.IO) {
            val path = if (tab == null) "/api/v1/recordings" else "/api/v1/recordings?state=${tab.query}"
            BowtieJson.decodeFromString(authed("GET", path))
        }

    /**
     * Record the guide program on [channelId] starting exactly at [programStart].
     * Throws [BowtieError.RecordingConflict] (409) when the tuners are booked,
     * unless [force].
     */
    suspend fun scheduleRecording(
        channelId: Long,
        programStart: Instant,
        force: Boolean = false,
    ): ScheduledRecording = withContext(Dispatchers.IO) {
        val body = authed(
            method = "POST",
            path = "/api/v1/recordings",
            bodyJson = BowtieJson.encodeToString(
                ScheduleRecordingRequest(channelId = channelId, programStart = programStart, force = force),
            ),
        )
        BowtieJson.decodeFromString(body)
    }

    // ── Series rules ────────────────────────────────────────────────────────

    /** Everyone's series recording rules. */
    suspend fun recordingRules(): List<RecordingRule> = withContext(Dispatchers.IO) {
        BowtieJson.decodeFromString(authed("GET", "/api/v1/recording-rules"))
    }

    /**
     * Record the show of the guide program on [channelId] at [programStart]:
     * new episodes only by default, on that channel ([anyChannel] false),
     * keeping all ([keepLatest] 0). Upcoming airings are scheduled at once.
     */
    suspend fun createRecordingRule(
        channelId: Long,
        programStart: Instant,
        anyChannel: Boolean = false,
        newOnly: Boolean = true,
        keepLatest: Int = 0,
    ): CreatedRecordingRule = withContext(Dispatchers.IO) {
        val body = authed(
            method = "POST",
            path = "/api/v1/recording-rules",
            bodyJson = BowtieJson.encodeToString(
                CreateRuleRequest(channelId, programStart, anyChannel, newOnly, keepLatest),
            ),
        )
        BowtieJson.decodeFromString(body)
    }

    /** Updates a show and reconciles its upcoming recordings. */
    suspend fun updateRecordingRule(
        id: Long,
        newOnly: Boolean,
        channelId: Long,
        keepLatest: Int,
    ): RecordingRule = withContext(Dispatchers.IO) {
        BowtieJson.decodeFromString(
            authed("PATCH", "/api/v1/recording-rules/$id",
                bodyJson = BowtieJson.encodeToString(UpdateRuleRequest(newOnly, channelId, keepLatest)),
            ),
        )
    }

    /** Stop recording a show: cancels its upcoming recordings; recorded ones stay. */
    suspend fun deleteRecordingRule(id: Long): Unit = withContext(Dispatchers.IO) {
        authed("DELETE", "/api/v1/recording-rules/$id")
        Unit
    }

    /** Cancel a scheduled recording, or delete a recording and its files. */
    suspend fun deleteRecording(id: Long): Unit = withContext(Dispatchers.IO) {
        authed("DELETE", "/api/v1/recordings/$id")
    }

    /** Stop a recording now, keeping what was recorded. */
    suspend fun stopRecording(id: Long): Unit = withContext(Dispatchers.IO) {
        authed("POST", "/api/v1/recordings/$id/stop")
    }

    /** Server-relative, token-signed VOD playlist plus the caller's resume position. */
    suspend fun playRecording(id: Long): RecordingPlayback = withContext(Dispatchers.IO) {
        BowtieJson.decodeFromString(authed("POST", "/api/v1/recordings/$id/play"))
    }

    /** Prepare (or report on) a ready recording's MP4 for offline viewing; call again until ready. */
    suspend fun prepareRecordingDownload(id: Long): RecordingDownload = withContext(Dispatchers.IO) {
        BowtieJson.decodeFromString(
            authed(
                method = "POST",
                path = "/api/v1/recordings/$id/download",
                bodyJson = BowtieJson.encodeToString(DownloadRequest()),
            ),
        )
    }

    suspend fun saveRecordingPosition(id: Long, positionSec: Int): Unit = withContext(Dispatchers.IO) {
        authed(
            method = "PUT",
            path = "/api/v1/recordings/$id/position",
            bodyJson = BowtieJson.encodeToString(PositionRequest(positionSec = positionSec)),
        )
    }

    /** Keep (protect) a recording from automatic deletion, or stop keeping it. */
    suspend fun setRecordingProtected(id: Long, protected: Boolean): Recording =
        withContext(Dispatchers.IO) {
            val body = authed(
                method = "PATCH",
                path = "/api/v1/recordings/$id",
                bodyJson = BowtieJson.encodeToString(ProtectRequest(isProtected = protected)),
            )
            BowtieJson.decodeFromString(body)
        }

    // ── Auth / single-flight refresh ────────────────────────────────────────

    private fun applyTokens(pair: TokenPair) {
        accessToken = pair.accessToken
        // Persist new refresh BEFORE any retry can fire.
        store.save(server.toString(), pair.refreshToken)
        _currentUser.value = pair.user
    }

    private fun clearSessionKeepServer() {
        accessToken = null
        _currentUser.value = null
        store.save(store.loadServer(), null)
    }

    /**
     * Coalesce concurrent refresh attempts onto one network call.
     *
     * [failedAccessToken] is the Bearer that got 401. Waiters that acquire the
     * mutex after a successful rotation see a different access token and skip
     * (server refresh tokens are single-use — a second rotate would sign out).
     */
    private suspend fun singleFlightRefresh(failedAccessToken: String?) {
        refreshMutex.withLock {
            // Another coroutine already rotated past the token that failed.
            if (accessToken != null && accessToken != failedAccessToken) {
                return
            }
            // A prior refresh already cleared the session.
            if (store.loadRefreshToken() == null) {
                throw BowtieError.Unauthorized
            }
            val rt = store.loadRefreshToken()
                ?: throw BowtieError.Unauthorized
            // Only a server refusal (Unauthorized) clears the session; a
            // network or server error keeps the token for the next try.
            performRefresh(rt)
        }
    }

    private fun performRefresh(refreshToken: String) {
        val request = Request.Builder()
            .url(apiUrl("/api/v1/auth/refresh"))
            .post(jsonBody(BowtieJson.encodeToString(RefreshRequest(refreshToken = refreshToken))))
            .header("Content-Type", JSON_MEDIA)
            .build()
        try {
            okHttp.newCall(request).execute().use { response ->
                val body = response.body?.string().orEmpty()
                if (response.code == 401) {
                    // The server refused the token: it is expired, revoked or reused.
                    clearSessionKeepServer()
                    throw BowtieError.Unauthorized
                }
                if (!response.isSuccessful) {
                    // 5xx, 429, a proxy's error page…: the token may still be good.
                    throw serverError(response.code, body)
                }
                val pair = BowtieJson.decodeFromString<TokenPair>(body)
                // Persist before any waiter retries.
                applyTokens(pair)
            }
        } catch (e: BowtieError) {
            throw e
        } catch (e: Exception) {
            throw BowtieError.Network(e)
        }
    }

    // ── HTTP helpers ────────────────────────────────────────────────────────

    /** Unauthenticated JSON POST; [handle] gets the status and body text. Cancellable. */
    private suspend fun <T> sendUnauthed(
        path: String,
        bodyJson: String,
        handle: (code: Int, body: String) -> T,
    ): T {
        val request = Request.Builder()
            .url(apiUrl(path))
            .post(jsonBody(bodyJson))
            .header("Content-Type", JSON_MEDIA)
            .build()
        try {
            okHttp.newCall(request).await().use { response ->
                return handle(response.code, response.body?.string().orEmpty())
            }
        } catch (e: BowtieError) {
            throw e
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            throw BowtieError.Network(e)
        }
    }

    private fun postUnauthed(path: String, bodyJson: String): TokenPair {
        val request = Request.Builder()
            .url(apiUrl(path))
            .post(jsonBody(bodyJson))
            .header("Content-Type", JSON_MEDIA)
            .build()
        try {
            okHttp.newCall(request).execute().use { response ->
                val body = response.body?.string().orEmpty()
                if (!response.isSuccessful) {
                    throw mapHttpError(response.code, body)
                }
                return BowtieJson.decodeFromString(body)
            }
        } catch (e: BowtieError) {
            throw e
        } catch (e: Exception) {
            throw BowtieError.Network(e)
        }
    }

    /**
     * Authenticated request. On 401: single-flight refresh then one retry.
     * Never attaches Bearer to `/api/v1/stream/` paths.
     */
    private suspend fun authed(
        method: String,
        path: String,
        bodyJson: String? = null,
        retryOn401: Boolean = true,
        http: OkHttpClient = okHttp,
    ): String {
        val attachAuth = !isStreamPath(path)

        fun build(token: String?): Request {
            val b = Request.Builder().url(apiUrl(path))
            when (method) {
                "GET" -> b.get()
                "DELETE" -> b.delete()
                "POST", "PUT", "PATCH" -> {
                    val rb = (bodyJson ?: "").toRequestBody(JSON_MEDIA_TYPE)
                    b.method(method, rb)
                    b.header("Content-Type", JSON_MEDIA)
                }
                else -> error("unsupported method $method")
            }
            if (attachAuth && token != null) {
                b.header("Authorization", "Bearer $token")
            }
            return b.build()
        }

        try {
            // Snapshot the token actually sent — concurrent refresh may rotate
            // accessToken before we process a late 401 for the old token.
            val tokenUsed = accessToken
            val first = http.newCall(build(tokenUsed)).await()
            try {
                if (first.code == 401 && retryOn401 && attachAuth) {
                    first.close()
                    singleFlightRefresh(failedAccessToken = tokenUsed)
                    http.newCall(build(accessToken)).await().use { retry ->
                        if (retry.code == 401) {
                            clearSessionKeepServer()
                            throw BowtieError.Unauthorized
                        }
                        return handleBody(retry)
                    }
                }
                return handleBody(first)
            } finally {
                first.close()
            }
        } catch (e: BowtieError) {
            throw e
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            throw BowtieError.Network(e)
        }
    }

    /**
     * Runs the call, cancelling it (and closing its connection) when the
     * coroutine is cancelled. A blocking execute() would keep the request
     * alive after a zap, so the server would finish a start nobody wants —
     * an orphan viewer that counts against the account's stream limit.
     */
    private suspend fun Call.await(): Response = suspendCancellableCoroutine { cont ->
        cont.invokeOnCancellation { cancel() }
        enqueue(
            object : Callback {
                override fun onResponse(call: Call, response: Response) {
                    cont.resume(response) { _, value, _ -> value.close() }
                }

                override fun onFailure(call: Call, e: IOException) {
                    if (cont.isActive) cont.resumeWithException(e)
                }
            },
        )
    }

    private fun handleBody(response: Response): String {
        val body = response.body?.string().orEmpty()
        if (response.isSuccessful) {
            return body
        }
        throw mapHttpError(response.code, body, response.request.url.encodedPath)
    }

    private fun mapHttpError(code: Int, body: String, path: String = ""): BowtieError {
        return when (code) {
            401 -> BowtieError.Unauthorized
            403 -> parentalError(body)
                ?: serverError(403, body)
            404 -> BowtieError.NotFound
            409 -> {
                // Only a schedule conflict carries `conflicts`; /play's 409 is a plain error.
                try {
                    val payload = BowtieJson.decodeFromString<RecordingConflictPayload>(body)
                    BowtieError.RecordingConflict(payload.error, payload.tunerCount, payload.conflicts)
                } catch (_: Exception) {
                    serverError(409, body)
                }
            }
            422 -> BowtieError.NegotiationFailed(
                extractErrorMessage(body) ?: "negotiation failed",
            )
            503 -> {
                // A recordings 503 means the DVR is off, not that tuners are busy.
                if (path.startsWith("/api/v1/recordings") || path.startsWith("/api/v1/recording-rules")) {
                    return serverError(503, body)
                }
                try {
                    val payload = BowtieJson.decodeFromString<TunersBusyPayload>(body)
                    BowtieError.TunersBusy(payload.sessions, payload.otherInUse)
                } catch (_: Exception) {
                    serverError(503, body)
                }
            }
            else -> serverError(code, body)
        }
    }

    /**
     * The server's plain-words `error`, or a blank message when the body has
     * none (a proxy's HTML page, an empty body): viewers then get generic copy
     * ([ViewerErrors]) and the raw body goes to the log only.
     */
    private fun serverError(code: Int, body: String): BowtieError.Server {
        val message = extractErrorMessage(body)
        if (message == null) ViewerErrors.logDetail("HTTP $code: ${body.take(500)}")
        return BowtieError.Server(code, message.orEmpty())
    }

    /** A 403 body with `code: "parental"`, else null. */
    private fun parentalError(body: String): BowtieError.Parental? {
        if (body.isBlank()) return null
        return try {
            val e = BowtieJson.decodeFromString<ErrorBody>(body)
            if (e.code == "parental") BowtieError.Parental(e.error) else null
        } catch (_: Exception) {
            null
        }
    }

    private fun extractErrorMessage(body: String): String? {
        if (body.isBlank()) return null
        return try {
            BowtieJson.decodeFromString<ErrorBody>(body).error
        } catch (_: Exception) {
            null
        }
    }

    private fun apiUrl(path: String): HttpUrl {
        val qIndex = path.indexOf('?')
        return if (qIndex < 0) {
            ServerUrl.resolve(path, server)
        } else {
            val pathOnly = path.substring(0, qIndex)
            val query = path.substring(qIndex + 1)
            val base = ServerUrl.resolve(pathOnly, server)
            base.newBuilder().encodedQuery(query).build()
        }
    }

    private fun jsonBody(json: String) = json.toRequestBody(JSON_MEDIA_TYPE)

    companion object {
        /**
         * How long [createSession] waits for the server. Above the server's
         * own bound on a start (device connect 5 s + answer 12 s + track
         * probe 3 s + first playlist 15 s + one simpler layout 15 s ≈ 50 s),
         * so a slow start isn't "can't reach".
         */
        const val SESSION_START_TIMEOUT_SECONDS = 60L

        private const val JSON_MEDIA = "application/json"
        private val JSON_MEDIA_TYPE = JSON_MEDIA.toMediaType()

        fun isStreamPath(path: String): Boolean =
            path.contains("/api/v1/stream/")
    }
}

// ── Wire request / error envelopes (OpenAPI field names) ────────────────────

@Serializable
private data class LoginRequest(val username: String, val password: String)

@Serializable
private data class RefreshRequest(val refreshToken: String)

@Serializable
private data class DeviceStartRequest(val deviceName: String)

@Serializable
private data class DeviceTokenRequest(val deviceCode: String)

@Serializable
private data class ChangePasswordRequest(
    val currentPassword: String,
    val newPassword: String,
)

@Serializable
private data class CreateSessionRequest(
    val channelId: Long,
    val caps: ClientCaps,
)

/** `code` is set on some errors (e.g. "parental"). */
@Serializable
private data class ErrorBody(val error: String, val code: String? = null)

/** `force` is optional: false is omitted (BowtieJson has encodeDefaults = false). */
@Serializable
private data class ScheduleRecordingRequest(
    val channelId: Long,
    @Serializable(with = InstantIso8601Serializer::class)
    val programStart: Instant,
    val force: Boolean = false,
)

/** No defaults: every option is sent explicitly (BowtieJson omits defaults). */
@Serializable
private data class CreateRuleRequest(
    val channelId: Long,
    @Serializable(with = InstantIso8601Serializer::class)
    val programStart: Instant,
    val anyChannel: Boolean,
    val newOnly: Boolean,
    val keepLatest: Int,
)

/** No default: positionSec 0 (start over) must be sent. */
@Serializable
private data class PositionRequest(val positionSec: Int)

/** No default: protected false (stop keeping) must be sent. */
@Serializable
private data class ProtectRequest(
    @kotlinx.serialization.SerialName("protected")
    val isProtected: Boolean,
)

/** 409 from POST /recordings; `conflicts` is required so /play's plain 409 doesn't match. */
@Serializable
private data class RecordingConflictPayload(
    val error: String,
    val tunerCount: Int,
    val conflicts: List<Recording>,
)

@Serializable
private data class TunersBusyPayload(
    val error: String,
    val sessions: List<ActiveSessionSummary> = emptyList(),
    val otherInUse: Int = 0,
)
