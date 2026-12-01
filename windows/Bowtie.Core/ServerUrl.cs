namespace Bowtie.Core;

/// <summary>
/// Server base-URL helpers: normalize what the user typed, probe /healthz, and
/// resolve server-relative paths (keeping the query: HLS playlists carry
/// <c>?token=</c>).
/// </summary>
public static class ServerUrl
{
    /// <summary>
    /// Adds <c>http://</c> when there is no scheme, strips trailing slashes,
    /// rejects empty input and non-http(s) schemes. Null when unusable.
    /// </summary>
    public static Uri? Normalize(string? raw)
    {
        var trimmed = raw?.Trim() ?? "";
        if (trimmed.Length == 0) return null;
        if (!trimmed.Contains("://", StringComparison.Ordinal)) trimmed = "http://" + trimmed;

        if (!Uri.TryCreate(trimmed, UriKind.Absolute, out var parsed)) return null;
        if (parsed.Scheme != Uri.UriSchemeHttp && parsed.Scheme != Uri.UriSchemeHttps) return null;
        if (string.IsNullOrEmpty(parsed.Host)) return null;

        var path = parsed.AbsolutePath.TrimEnd('/');
        var builder = new UriBuilder(parsed)
        {
            Path = path.Length == 0 ? "/" : path,
            Query = "",
            Fragment = "",
        };
        return builder.Uri;
    }

    /// <summary>
    /// The addresses to try for what the user typed: just <see cref="Normalize"/> when it names
    /// a scheme, otherwise <c>https://</c> first and then <c>http://</c>. Empty when unusable.
    /// </summary>
    public static IReadOnlyList<Uri> Candidates(string? raw)
    {
        var trimmed = raw?.Trim() ?? "";
        if (trimmed.Length == 0) return [];
        if (trimmed.Contains("://", StringComparison.Ordinal))
        {
            return Normalize(trimmed) is { } explicitUrl ? [explicitUrl] : [];
        }
        var list = new List<Uri>(2);
        if (Normalize("https://" + trimmed) is { } https) list.Add(https);
        if (Normalize("http://" + trimmed) is { } http) list.Add(http);
        return list;
    }

    /// <summary>
    /// The first of <see cref="Candidates"/> that <paramref name="isServer"/> accepts, so https
    /// wins when a scheme-less address answers on both. Probes run at once; null when none answers.
    /// </summary>
    public static async Task<Uri?> ResolveAsync(
        string? raw,
        Func<Uri, CancellationToken, Task<bool>> isServer,
        CancellationToken ct = default)
    {
        var list = Candidates(raw);
        if (list.Count == 0) return null;
        using var cts = CancellationTokenSource.CreateLinkedTokenSource(ct);

        async Task<bool> Probe(Uri url)
        {
            try
            {
                return await isServer(url, cts.Token).ConfigureAwait(false);
            }
            catch (OperationCanceledException) when (cts.IsCancellationRequested && !ct.IsCancellationRequested)
            {
                return false; // a preferred address already answered
            }
        }

        var probes = list.Select(Probe).ToList();
        try
        {
            for (var i = 0; i < probes.Count; i++)
            {
                if (await probes[i].ConfigureAwait(false)) return list[i];
            }
            return null;
        }
        finally
        {
            cts.Cancel();
        }
    }

    /// <summary>The form saved to the token store and shown to the user ("http://host:8400").</summary>
    public static string Display(Uri server)
    {
        var s = server.GetLeftPart(UriPartial.Path);
        return s.EndsWith('/') ? s[..^1] : s;
    }

    /// <summary>GET <c>{url}/healthz</c>; true only for HTTP 200 within <paramref name="timeout"/>.</summary>
    public static async Task<bool> ValidateAsync(
        Uri url,
        HttpClient http,
        TimeSpan? timeout = null,
        CancellationToken ct = default)
    {
        using var cts = CancellationTokenSource.CreateLinkedTokenSource(ct);
        cts.CancelAfter(timeout ?? TimeSpan.FromSeconds(4));
        try
        {
            using var response = await http
                .GetAsync(Resolve("/healthz", url), HttpCompletionOption.ResponseHeadersRead, cts.Token)
                .ConfigureAwait(false);
            return (int)response.StatusCode == 200;
        }
        catch (Exception) when (!ct.IsCancellationRequested)
        {
            return false;
        }
    }

    /// <summary>
    /// Resolve <paramref name="path"/> (e.g. <c>/api/v1/stream/v1/index.m3u8?token=x</c>)
    /// against <paramref name="baseUri"/>, keeping the query. An absolute URL is returned as is.
    /// </summary>
    public static Uri Resolve(string path, Uri baseUri)
    {
        if (Uri.TryCreate(path, UriKind.Absolute, out var absolute) &&
            (absolute.Scheme == Uri.UriSchemeHttp || absolute.Scheme == Uri.UriSchemeHttps))
        {
            return absolute;
        }
        return new Uri(baseUri, path);
    }
}
