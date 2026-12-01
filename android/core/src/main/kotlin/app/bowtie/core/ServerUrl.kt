package app.bowtie.core

import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.suspendCancellableCoroutine
import okhttp3.Call
import okhttp3.Callback
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import java.io.IOException
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resume

/**
 * Server base-URL helpers: normalize user input, probe /healthz, resolve relative
 * paths (preserving query — required for HLS `?token=`).
 */
object ServerUrl {

    /**
     * Normalize a user-entered server string into an [HttpUrl].
     * - Default scheme is `http` when missing (see [candidates] for what connecting tries)
     * - Trailing `/` is stripped from the path (root stays `/` in OkHttp form)
     * - Empty / unparseable input → null
     */
    fun normalize(raw: String): HttpUrl? {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return null

        val withScheme = if (trimmed.contains("://")) {
            trimmed
        } else {
            "http://$trimmed"
        }

        val parsed = withScheme.toHttpUrlOrNull() ?: return null
        if (parsed.host.isEmpty()) return null

        val strippedPath = parsed.encodedPath.trimEnd('/')
        return parsed.newBuilder()
            .encodedPath(if (strippedPath.isEmpty()) "/" else strippedPath)
            .build()
    }

    /**
     * The addresses to try for what the user typed: just [normalize] when it names a scheme,
     * otherwise `https://` first and then `http://`. Empty when unusable.
     */
    fun candidates(raw: String): List<HttpUrl> {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return emptyList()
        if (trimmed.contains("://")) return listOfNotNull(normalize(trimmed))
        return listOfNotNull(normalize("https://$trimmed"), normalize("http://$trimmed"))
    }

    /**
     * The first of [candidates] that [isServer] accepts, so https wins when a scheme-less
     * address answers on both. Probes run at once; null when none answers.
     */
    suspend fun resolve(raw: String, isServer: suspend (HttpUrl) -> Boolean): HttpUrl? = coroutineScope {
        val list = candidates(raw)
        val probes = list.map { url -> async { isServer(url) } }
        val index = probes.indexOfFirst { it.await() }
        probes.forEach { it.cancel() } // a preferred address answered: stop waiting on the rest
        list.getOrNull(index)
    }

    /**
     * GET `{url}/healthz` — returns true only on HTTP 200 within [timeoutMs].
     * Cancelling the caller cancels the request.
     */
    suspend fun validate(
        url: HttpUrl,
        client: OkHttpClient,
        timeoutMs: Long = 2000,
    ): Boolean {
        val health = url.resolve("/healthz") ?: return false
        val request = Request.Builder().url(health).get().build()
        val timed = client.newBuilder()
            .callTimeout(timeoutMs, TimeUnit.MILLISECONDS)
            .connectTimeout(timeoutMs, TimeUnit.MILLISECONDS)
            .readTimeout(timeoutMs, TimeUnit.MILLISECONDS)
            // Any failure is "not a server": OkHttp rethrows non-IO errors on its dispatcher thread.
            .addInterceptor { chain ->
                try {
                    chain.proceed(chain.request())
                } catch (e: IOException) {
                    throw e
                } catch (e: Exception) {
                    throw IOException(e)
                }
            }
            .build()
        val call = timed.newCall(request)
        return suspendCancellableCoroutine { cont ->
            cont.invokeOnCancellation { call.cancel() }
            call.enqueue(object : Callback {
                override fun onFailure(call: Call, e: IOException) {
                    if (cont.isActive) cont.resume(false)
                }

                override fun onResponse(call: Call, response: Response) {
                    val ok = response.use { it.code == 200 }
                    if (cont.isActive) cont.resume(ok)
                }
            })
        }
    }

    /**
     * Resolve [path] against [base], preserving any query string on [path]
     * (critical for HLS playlist URLs carrying `?token=`).
     */
    fun resolve(path: String, base: HttpUrl): HttpUrl {
        return base.resolve(path)
            ?: error("Failed to resolve path '$path' against $base")
    }
}
