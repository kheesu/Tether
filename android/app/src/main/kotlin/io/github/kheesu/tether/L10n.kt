package io.github.kheesu.tether

import android.content.Context

/**
 * The app's text is written in English in the code, as tr("…"); Chinese
 * comes from L10nZh.kt. The language is read once at start (TetherApp), so
 * changing it restarts the app.
 *
 * scripts/i18n/kotlin.py wraps new hard-coded Chinese text (from upstream)
 * and regenerates L10nZh.kt.
 */
object L10n {
    private const val PREFS = "tether_l10n"
    private const val KEY = "language"

    /** "en" or "zh". */
    @Volatile
    var language: String = "en"
        private set

    val languages = listOf("en" to "English", "zh" to "中文") // i18n-ignore

    fun load(context: Context) {
        language = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(KEY, null) ?: "en"
    }

    /** Stores the language; it takes effect when the app starts again. */
    fun save(context: Context, value: String) {
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putString(KEY, value).commit()
    }
}

/** The text in the current language, with {0}, {1}… replaced by args. */
fun tr(text: String, vararg args: Any?): String {
    val s = if (L10n.language == "zh") zhText[text] ?: text else text
    if (args.isEmpty()) return s
    return Regex("""\{(\d+)\}""").replace(s) { m ->
        val i = m.groupValues[1].toInt()
        if (i < args.size) args[i].toString() else m.value
    }
}
