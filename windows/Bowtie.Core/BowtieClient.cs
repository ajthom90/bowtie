using System.Globalization;
using System.Net;
using System.Text;

namespace Bowtie.Core;

/// <summary>
/// Viewer API client (docs/api/openapi.yaml): auth, channels, guide,
/// favorites, recents, stream sessions and DVR recordings.
///
/// The access token is memory-only. Refresh is single-flight: concurrent 401s
/// share one <c>/auth/refresh</c> (refresh tokens are single-use, so a second
/// rotation would sign the user out), and the new refresh token is saved
/// before anything retries.
///
/// Stream URLs never get a Bearer header: their auth is the playlist's
/// <c>?token=</c> query. Heartbeats use that token too, so they never race a
/// refresh mid-session.
/// </summary>
public sealed class BowtieClient
{
    private const string JsonMedia = "application/json";

    /// <summary>HttpMethod.Patch is missing from .NET Standard 2.0; equal to it on .NET 8.</summary>
    private static readonly HttpMethod Patch = new("PATCH");
    public static readonly TimeSpan RequestTimeout = TimeSpan.FromSeconds(45);
    // Connect 5 + device answer 12 + probe 3 + playlist 15 + fallback 15 ≈ 50 seconds.
    public static readonly TimeSpan SessionStartTimeout = TimeSpan.FromSeconds(60);

    private readonly ITokenStore _store;
    private readonly HttpClient _http;
    private readonly TimeProvider _timeProvider;
    private readonly SemaphoreSlim _refreshLock = new(1, 1);
    private volatile string? _accessToken;
    private volatile User? _currentUser;

    public BowtieClient(Uri server, ITokenStore store, HttpClient? http = null, TimeProvider? timeProvider = null)
    {
        Server = server;
        _store = store;
        _http = http ?? CreateDefaultHttpClient();
        _timeProvider = timeProvider ?? TimeProvider.System;
    }

    /// <summary>Server base URL (normalized).</summary>
    public Uri Server { get; }

    /// <summary>The signed-in user, or null.</summary>
    public User? CurrentUser => _currentUser;

    /// <summary>Raised (on any thread) when a failed refresh ends the session.</summary>
    public event EventHandler? SessionEnded;

    public static HttpClient CreateDefaultHttpClient() =>
#if NETSTANDARD2_0
        // UWP: the platform handler (no SocketsHttpHandler on .NET Standard 2.0).
        new()
#else
        new(new SocketsHttpHandler
        {
            ConnectTimeout = TimeSpan.FromSeconds(10),
            PooledConnectionLifetime = TimeSpan.FromMinutes(5),
        })
#endif
        {
            // Each request gets its own deadline; session starts need longer.
            Timeout = Timeout.InfiniteTimeSpan,
        };

    // ── Auth ────────────────────────────────────────────────────────────────

    public async Task<User> LoginAsync(string username, string password, CancellationToken ct = default)
    {
        var body = await SendUnauthedAsync(
            HttpMethod.Post, "/api/v1/auth/login",
            BowtieJson.Serialize(new LoginRequest(username, password)), ct).ConfigureAwait(false);
        var pair = BowtieJson.Deserialize<TokenPair>(body);
        ApplyTokens(pair);
        return pair.User;
    }

    // ── Quick sign-in (TV apps) ─────────────────────────────────────────────

    /// <summary>Start a quick sign-in: a code and QR for a signed-in phone to approve.</summary>
    public async Task<DeviceSignIn> StartDeviceSignInAsync(string deviceName, CancellationToken ct = default) =>
        BowtieJson.Deserialize<DeviceSignIn>(await SendUnauthedAsync(
            HttpMethod.Post, "/api/v1/auth/device",
            BowtieJson.Serialize(new DeviceStartRequest(deviceName)), ct).ConfigureAwait(false));

    /// <summary>
    /// Poll a quick sign-in. On approval the tokens are applied exactly as
    /// <see cref="LoginAsync"/> does (refresh token saved, user published).
    /// </summary>
    public async Task<DevicePoll> PollDeviceSignInAsync(string deviceCode, CancellationToken ct = default)
    {
        const string path = "/api/v1/auth/device/token";
        using var request = JsonRequest(HttpMethod.Post, path, BowtieJson.Serialize(new DeviceTokenRequest(deviceCode)));
        try
        {
            using var response = await _http.SendAsync(request, ct).ConfigureAwait(false);
            var body = await response.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
            switch ((int)response.StatusCode)
            {
                case 200:
                    var pair = BowtieJson.Deserialize<TokenPair>(body);
                    ApplyTokens(pair);
                    return new DevicePoll.SignedIn(pair.User);
                case 428:
                    return new DevicePoll.Pending();
                case 410:
                    return new DevicePoll.Expired();
                default:
                    throw MapHttpError((int)response.StatusCode, body, path);
            }
        }
        catch (Exception e) when (IsTransport(e, ct))
        {
            throw new NetworkException(e);
        }
    }

    /// <summary>Absolute URL of the sign-in's QR code PNG (no auth needed); null when the server sent none.</summary>
    public Uri? DeviceQrUri(DeviceSignIn signIn) =>
        string.IsNullOrEmpty(signIn.QrUrl) ? null : ServerUrl.Resolve(signIn.QrUrl, Server);

    /// <summary>
    /// Rotate the stored refresh token into a live session. Throws
    /// <see cref="UnauthorizedException"/> when there is none or it was refused
    /// (the token is then cleared). No answer throws <see cref="NetworkException"/>
    /// and any other failure (5xx, a proxy's page) <see cref="ServerException"/>;
    /// both keep the token.
    /// </summary>
    public async Task<User> BootstrapFromStoredTokenAsync(CancellationToken ct = default)
    {
        var rt = _store.LoadRefreshToken() ?? throw new UnauthorizedException();
        await _refreshLock.WaitAsync(ct).ConfigureAwait(false);
        try
        {
            await PerformRefreshAsync(rt, ct).ConfigureAwait(false);
        }
        catch (NetworkException)
        {
            // Keep the token: the server may just be unreachable right now.
            throw;
        }
        finally
        {
            _refreshLock.Release();
        }
        return _currentUser ?? throw new UnauthorizedException();
    }

    /// <summary>Best-effort logout; always clears the session and the stored refresh token.</summary>
    public async Task LogoutAsync(CancellationToken ct = default)
    {
        var rt = _store.LoadRefreshToken();
        if (rt != null)
        {
            try
            {
                await SendUnauthedAsync(
                    HttpMethod.Post, "/api/v1/auth/logout",
                    BowtieJson.Serialize(new RefreshRequest(rt)), ct).ConfigureAwait(false);
            }
            catch (Exception) when (!ct.IsCancellationRequested)
            {
                // best-effort
            }
        }
        ClearSessionKeepServer();
    }

    public async Task<User> MeAsync(CancellationToken ct = default)
    {
        var user = BowtieJson.Deserialize<User>(await AuthedAsync(HttpMethod.Get, "/api/v1/me", null, ct).ConfigureAwait(false));
        _currentUser = user;
        return user;
    }

    // ── Channels, guide, favorites, recents ─────────────────────────────────

    public async Task<IReadOnlyList<Channel>> ChannelsAsync(CancellationToken ct = default) =>
        BowtieJson.Deserialize<List<Channel>>(
            await AuthedAsync(HttpMethod.Get, "/api/v1/channels", null, ct).ConfigureAwait(false));

    public async Task<IReadOnlyList<GuideChannel>> GuideAsync(
        DateTimeOffset start, DateTimeOffset stop, CancellationToken ct = default)
    {
        var path = $"/api/v1/guide?start={Uri.EscapeDataString(Rfc3339(start))}&stop={Uri.EscapeDataString(Rfc3339(stop))}";
        return BowtieJson.Deserialize<List<GuideChannel>>(
            await AuthedAsync(HttpMethod.Get, path, null, ct).ConfigureAwait(false));
    }

    /// <summary>Star (<paramref name="on"/>) or unstar a channel (PUT / DELETE, idempotent).</summary>
    public Task SetFavoriteAsync(long channelId, bool on, CancellationToken ct = default) =>
        AuthedAsync(on ? HttpMethod.Put : HttpMethod.Delete,
            $"/api/v1/me/favorites/{channelId.ToString(CultureInfo.InvariantCulture)}", null, ct);

    /// <summary>Recently watched channels, newest first (server caps <paramref name="limit"/> at 20).</summary>
    public async Task<IReadOnlyList<RecentChannel>> RecentsAsync(int limit = 8, CancellationToken ct = default) =>
        BowtieJson.Deserialize<List<RecentChannel>>(
            await AuthedAsync(HttpMethod.Get,
                $"/api/v1/me/recents?limit={limit.ToString(CultureInfo.InvariantCulture)}", null, ct).ConfigureAwait(false));

    // ── Stream sessions ─────────────────────────────────────────────────────

    public async Task<CreatedSession> CreateSessionAsync(long channelId, ClientCaps caps, CancellationToken ct = default) =>
        BowtieJson.Deserialize<CreatedSession>(
            await AuthedAsync(HttpMethod.Post, "/api/v1/sessions",
                BowtieJson.Serialize(new CreateSessionRequest(channelId, caps)), ct, SessionStartTimeout).ConfigureAwait(false));

    /// <summary>Best-effort DELETE; never throws.</summary>
    public async Task DeleteSessionAsync(string viewerId, CancellationToken ct = default)
    {
        try
        {
            await AuthedAsync(HttpMethod.Delete, $"/api/v1/sessions/{Uri.EscapeDataString(viewerId)}", null, ct)
                .ConfigureAwait(false);
        }
        catch (Exception)
        {
            // swallow
        }
    }

    /// <summary>
    /// Session liveness beat. Auth is the stream token query only (never
    /// Bearer). Asks for the tuner's reception (<c>signal=1</c>) and returns
    /// it; null when unknown (older servers answer an empty 204) or the beat
    /// failed. Best-effort; never throws.
    /// </summary>
    public async Task<ReceptionSignal?> HeartbeatAsync(string viewerId, string streamToken, CancellationToken ct = default) =>
        (await BeatAsync(viewerId, streamToken, ct).ConfigureAwait(false)).Signal;

    /// <summary>
    /// As <see cref="HeartbeatAsync"/>, but says whether the server answered:
    /// a beat lost to flaky Wi-Fi (no answer, or an error status) is not the
    /// same as "reception unknown", so the player can keep its last reading.
    /// </summary>
    public async Task<HeartbeatResult> BeatAsync(string viewerId, string streamToken, CancellationToken ct = default)
    {
        var path = $"/api/v1/sessions/{Uri.EscapeDataString(viewerId)}/heartbeat?signal=1&token={Uri.EscapeDataString(streamToken)}";
        try
        {
            using var request = new HttpRequestMessage(HttpMethod.Post, ServerUrl.Resolve(path, Server))
            {
                Content = new ByteArrayContent(Array.Empty<byte>()),
            };
            using var response = await SendHttpAsync(request, ct).ConfigureAwait(false);
            // 404: the server no longer knows this viewer (reaped, or restarted).
            if (response.StatusCode == System.Net.HttpStatusCode.NotFound) return HeartbeatResult.Gone;
            if (!response.IsSuccessStatusCode) return HeartbeatResult.NoAnswer;
            var body = await response.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
            return new HeartbeatResult(true, TryDeserialize<HeartbeatBody>(body)?.Signal);
        }
        catch (Exception) when (!ct.IsCancellationRequested)
        {
            // best-effort
            return HeartbeatResult.NoAnswer;
        }
    }

    // ── DVR recordings ──────────────────────────────────────────────────────

    public async Task<IReadOnlyList<RecordingRule>> RecordingRulesAsync(CancellationToken ct = default) =>
        BowtieJson.Deserialize<List<RecordingRule>>(
            await AuthedAsync(HttpMethod.Get, "/api/v1/recording-rules", null, ct).ConfigureAwait(false));

    public async Task<RecordingRule> UpdateRecordingRuleAsync(long id, RecordingRulePatch patch, CancellationToken ct = default) =>
        BowtieJson.Deserialize<RecordingRule>(
            await AuthedAsync(Patch, $"/api/v1/recording-rules/{Id(id)}",
                BowtieJson.Serialize(patch), ct).ConfigureAwait(false));

    /// <summary>Everyone's recordings; <paramref name="tab"/> filters (null = all).</summary>
    public async Task<IReadOnlyList<Recording>> RecordingsAsync(RecordingTab? tab = null, CancellationToken ct = default)
    {
        var path = tab is { } t ? $"/api/v1/recordings?state={t.Query()}" : "/api/v1/recordings";
        return BowtieJson.Deserialize<List<Recording>>(
            await AuthedAsync(HttpMethod.Get, path, null, ct).ConfigureAwait(false));
    }

    /// <summary>
    /// Record a guide program, found by its exact start. A tuner clash throws
    /// <see cref="RecordingConflictException"/>; <paramref name="force"/>
    /// (Record anyway) schedules it at lower priority.
    /// </summary>
    public async Task<ScheduledRecording> ScheduleRecordingAsync(
        long channelId, DateTimeOffset programStart, bool force = false, CancellationToken ct = default) =>
        BowtieJson.Deserialize<ScheduledRecording>(
            await AuthedAsync(HttpMethod.Post, "/api/v1/recordings",
                BowtieJson.Serialize(new ScheduleRecordingRequest(channelId, programStart, force)), ct).ConfigureAwait(false));

    /// <summary>
    /// Record series with the server's defaults (this channel, new episodes,
    /// keep all) from one of its airings; it schedules upcoming ones at once.
    /// </summary>
    public async Task<CreatedRecordingRule> CreateRecordingRuleAsync(
        long channelId, DateTimeOffset programStart, CancellationToken ct = default) =>
        BowtieJson.Deserialize<CreatedRecordingRule>(
            await AuthedAsync(HttpMethod.Post, "/api/v1/recording-rules",
                BowtieJson.Serialize(new CreateRuleRequest(channelId, programStart)), ct).ConfigureAwait(false));

    /// <summary>Cancel a scheduled recording, or delete a recording and its files.</summary>
    public Task DeleteRecordingAsync(long id, CancellationToken ct = default) =>
        AuthedAsync(HttpMethod.Delete, $"/api/v1/recordings/{Id(id)}", null, ct);

    /// <summary>Stop a recording now, keeping what was recorded.</summary>
    public Task StopRecordingAsync(long id, CancellationToken ct = default) =>
        AuthedAsync(HttpMethod.Post, $"/api/v1/recordings/{Id(id)}/stop", null, ct);

    /// <summary>Server-relative, token-signed VOD playlist plus the caller's resume position.</summary>
    public async Task<RecordingPlayback> PlayRecordingAsync(long id, CancellationToken ct = default) =>
        BowtieJson.Deserialize<RecordingPlayback>(
            await AuthedAsync(HttpMethod.Post, $"/api/v1/recordings/{Id(id)}/play", null, ct).ConfigureAwait(false));

    public Task SaveRecordingPositionAsync(long id, int positionSec, CancellationToken ct = default) =>
        AuthedAsync(HttpMethod.Put, $"/api/v1/recordings/{Id(id)}/position",
            BowtieJson.Serialize(new PositionRequest(Math.Max(0, positionSec))), ct);

    /// <summary>Keep a recording from automatic deletion, or stop keeping it.</summary>
    public async Task<Recording> SetRecordingProtectedAsync(long id, bool isProtected, CancellationToken ct = default) =>
        BowtieJson.Deserialize<Recording>(
            await AuthedAsync(Patch, $"/api/v1/recordings/{Id(id)}",
                BowtieJson.Serialize(new ProtectRequest(isProtected)), ct).ConfigureAwait(false));

    // ── Single-flight refresh ───────────────────────────────────────────────

    private void ApplyTokens(TokenPair pair)
    {
        _accessToken = pair.AccessToken;
        // Persist the new refresh token BEFORE any retry can fire.
        _store.Save(ServerUrl.Display(Server), pair.RefreshToken);
        _currentUser = pair.User;
    }

    private void ClearSessionKeepServer()
    {
        _accessToken = null;
        _currentUser = null;
        _store.Save(_store.LoadServer(), null);
    }

    private void EndSession()
    {
        ClearSessionKeepServer();
        SessionEnded?.Invoke(this, EventArgs.Empty);
    }

    /// <summary>
    /// <paramref name="failedAccessToken"/> is the Bearer that got 401. Waiters
    /// that get the lock after a successful rotation see a different token and
    /// skip refreshing again.
    /// </summary>
    private async Task SingleFlightRefreshAsync(string? failedAccessToken, CancellationToken ct)
    {
        await _refreshLock.WaitAsync(ct).ConfigureAwait(false);
        try
        {
            var current = _accessToken;
            if (current != null && current != failedAccessToken) return;

            var rt = _store.LoadRefreshToken();
            if (rt == null) throw new UnauthorizedException();
            // Only a refusal (UnauthorizedException, session already ended)
            // signs out. No answer or a server error keeps the token so the
            // next request can try again: a flaky link or a server reboot
            // must not lose the saved sign-in.
            await PerformRefreshAsync(rt, ct).ConfigureAwait(false);
        }
        finally
        {
            _refreshLock.Release();
        }
    }

    private async Task PerformRefreshAsync(string refreshToken, CancellationToken ct)
    {
        using var request = JsonRequest(HttpMethod.Post, "/api/v1/auth/refresh",
            BowtieJson.Serialize(new RefreshRequest(refreshToken)));
        HttpResponseMessage response;
        try
        {
            response = await SendHttpAsync(request, ct).ConfigureAwait(false);
        }
        catch (Exception e) when (IsTransport(e, ct))
        {
            throw new NetworkException(e);
        }
        using (response)
        {
            string body;
            try
            {
                body = await response.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
            }
            catch (Exception e) when (IsTransport(e, ct))
            {
                throw new NetworkException(e);
            }
            var status = (int)response.StatusCode;
            if (status == 401)
            {
                // The server refused the token: expired, revoked or reused.
                EndSession();
                throw new UnauthorizedException();
            }
            if (!response.IsSuccessStatusCode)
            {
                // 5xx, 429, a proxy's error page: the token may still be good.
                throw RefreshFailed(status, body);
            }
            TokenPair pair;
            try
            {
                pair = BowtieJson.Deserialize<TokenPair>(body);
            }
            catch (Exception e) when (e is not OperationCanceledException)
            {
                throw RefreshFailed(status, body);
            }
            ApplyTokens(pair);
        }
    }

    private static ServerException RefreshFailed(int status, string body) =>
        ErrorMessage(body) is { } message
            ? new ServerException(status, message)
            : new ServerException(status, body.Length > 0 ? $"HTTP {status}: {body}" : $"HTTP {status}", hasServerMessage: false);

    // ── HTTP helpers ────────────────────────────────────────────────────────

    private async Task<HttpResponseMessage> SendHttpAsync(HttpRequestMessage request, CancellationToken ct, TimeSpan? timeout = null)
    {
#if NET8_0_OR_GREATER
        using var deadline = new CancellationTokenSource(timeout ?? RequestTimeout, _timeProvider);
#else
        using var deadline = _timeProvider.CreateCancellationTokenSource(timeout ?? RequestTimeout);
#endif
        using var linked = CancellationTokenSource.CreateLinkedTokenSource(ct, deadline.Token);
        return await _http.SendAsync(request, linked.Token).ConfigureAwait(false);
    }

    private async Task<string> SendUnauthedAsync(HttpMethod method, string path, string? json, CancellationToken ct)
    {
        using var request = JsonRequest(method, path, json);
        try
        {
            using var response = await SendHttpAsync(request, ct).ConfigureAwait(false);
            return await HandleBodyAsync(response, path, ct).ConfigureAwait(false);
        }
        catch (Exception e) when (IsTransport(e, ct))
        {
            throw new NetworkException(e);
        }
    }

    /// <summary>Authenticated request. On 401: single-flight refresh, then one retry.</summary>
    private async Task<string> AuthedAsync(HttpMethod method, string path, string? json, CancellationToken ct, TimeSpan? timeout = null)
    {
        var attachAuth = !IsStreamPath(path);
        try
        {
            // Snapshot the token actually sent: a concurrent refresh may rotate
            // it before this request's late 401 is handled.
            var tokenUsed = _accessToken;
            using (var firstRequest = Build(tokenUsed))
            using (var first = await SendHttpAsync(firstRequest, ct, timeout).ConfigureAwait(false))
            {
                if (first.StatusCode != HttpStatusCode.Unauthorized || !attachAuth)
                {
                    return await HandleBodyAsync(first, path, ct).ConfigureAwait(false);
                }
            }

            await SingleFlightRefreshAsync(tokenUsed, ct).ConfigureAwait(false);

            using var retryRequest = Build(_accessToken);
            using var retry = await SendHttpAsync(retryRequest, ct, timeout).ConfigureAwait(false);
            if (retry.StatusCode == HttpStatusCode.Unauthorized)
            {
                EndSession();
                throw new UnauthorizedException();
            }
            return await HandleBodyAsync(retry, path, ct).ConfigureAwait(false);
        }
        catch (Exception e) when (IsTransport(e, ct))
        {
            throw new NetworkException(e);
        }

        HttpRequestMessage Build(string? token)
        {
            var request = JsonRequest(method, path, json);
            if (attachAuth && token != null)
            {
                request.Headers.Authorization = new System.Net.Http.Headers.AuthenticationHeaderValue("Bearer", token);
            }
            return request;
        }
    }

    private HttpRequestMessage JsonRequest(HttpMethod method, string path, string? json)
    {
        var request = new HttpRequestMessage(method, ServerUrl.Resolve(path, Server));
        if (json != null)
        {
            request.Content = new StringContent(json, Encoding.UTF8, JsonMedia);
        }
        else if (method == HttpMethod.Post || method == HttpMethod.Put || method == Patch)
        {
            request.Content = new StringContent("", Encoding.UTF8, JsonMedia);
        }
        return request;
    }

    private static async Task<string> HandleBodyAsync(HttpResponseMessage response, string path, CancellationToken ct)
    {
        var body = await response.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
        if (response.IsSuccessStatusCode) return body;
        throw MapHttpError((int)response.StatusCode, body, path);
    }

    internal static BowtieException MapHttpError(int code, string body, string path)
    {
        // The server's own `error` words are shown as-is; without them the
        // status (or a proxy's raw body) is kept for logs only.
        ServerException Other(int status) => ErrorMessage(body) is { } message
            ? new ServerException(status, message)
            : new ServerException(status, body.Length > 0 ? $"HTTP {status}: {body}" : $"HTTP {status}", hasServerMessage: false);

        switch (code)
        {
            case 401:
                return new UnauthorizedException();
            case 404:
                return new NotFoundException();
            case 409:
                // Only a schedule conflict carries `conflicts`; /play's 409 is a plain error.
                var conflict = TryDeserialize<RecordingConflictBody>(body);
                if (conflict?.Conflicts != null)
                {
                    return new RecordingConflictException(conflict.Error ?? "Not enough tuners", conflict.TunerCount, conflict.Conflicts);
                }
                return Other(409);
            case 422:
                return new NegotiationFailedException(ErrorMessage(body) ?? "This device can't play this channel.");
            case 503:
                // A recordings 503 means the DVR is off, not that tuners are busy.
                if (path.StartsWith("/api/v1/recordings", StringComparison.Ordinal))
                {
                    return Other(503);
                }
                var busy = TryDeserialize<TunersBusyBody>(body);
                if (busy?.Sessions != null)
                {
                    return new TunersBusyException(busy.Sessions, busy.OtherInUse);
                }
                return Other(503);
            default:
                return Other(code);
        }
    }

    private static string? ErrorMessage(string body) =>
        TryDeserialize<ErrorBody>(body)?.Error is { Length: > 0 } e ? e : null;

    private static T? TryDeserialize<T>(string body) where T : class
    {
        if (string.IsNullOrWhiteSpace(body)) return null;
        try
        {
            return System.Text.Json.JsonSerializer.Deserialize<T>(body, BowtieJson.Options);
        }
        catch (System.Text.Json.JsonException)
        {
            return null;
        }
    }

    /// <summary>A transport failure (or a timeout), not a caller cancellation or a mapped error.</summary>
    private static bool IsTransport(Exception e, CancellationToken ct) => e switch
    {
        BowtieException => false,
        OperationCanceledException => !ct.IsCancellationRequested,
        HttpRequestException => true,
        IOException => true,
        _ => false,
    };

    internal static bool IsStreamPath(string path) => path.Contains("/api/v1/stream/", StringComparison.Ordinal);

    private static string Id(long id) => id.ToString(CultureInfo.InvariantCulture);

    internal static string Rfc3339(DateTimeOffset t) =>
        t.ToUniversalTime().ToString("yyyy-MM-dd'T'HH:mm:ss'Z'", CultureInfo.InvariantCulture);
}

/// <summary>One heartbeat: whether the server answered, and its reception reading (null = unknown).</summary>
public sealed record HeartbeatResult(bool Answered, ReceptionSignal? Signal, bool ViewerGone = false)
{
    public static HeartbeatResult NoAnswer { get; } = new(false, null);
    /// <summary>404: the server no longer knows the viewer; open a new one.</summary>
    public static HeartbeatResult Gone { get; } = new(false, null, ViewerGone: true);
}
