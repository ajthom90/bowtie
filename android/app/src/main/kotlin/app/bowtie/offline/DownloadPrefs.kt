package app.bowtie.offline

import android.content.Context

/** "Download over mobile data" (off: Wi-Fi only). */
class DownloadPrefs(context: Context) {
    private val prefs = context.getSharedPreferences("bowtie.downloads", Context.MODE_PRIVATE)

    var allowMobileData: Boolean
        get() = prefs.getBoolean(KEY, false)
        set(value) {
            prefs.edit().putBoolean(KEY, value).apply()
        }

    private companion object {
        const val KEY = "allowMobileData"
    }
}
