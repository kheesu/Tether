package io.github.kheesu.tether.ui

import android.content.Context
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.sp
import io.github.kheesu.tether.R
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlin.math.pow
import kotlin.math.roundToInt
import io.github.kheesu.tether.tr

enum class ThemeMode(val id: String, val label: String) {
    LIGHT("light", tr("Light")),
    DARK("dark", tr("Dark")),
    SYSTEM("system", tr("System")),
    ;

    companion object {
        fun fromId(id: String?): ThemeMode = entries.firstOrNull { it.id == id } ?: SYSTEM
    }
}

enum class SurfacePreset(
    val id: String,
    val label: String,
    val lightBg: Color,
    val darkBg: Color,
    val lightAccent: Color,
    val darkAccent: Color,
) {
    CODEX("codex", tr("starlight"), Color(0xFFF5F6F8), Color(0xFF111215), Color(0xFF2563EB), Color(0xFF5B8EF4)),
    OLED("oled", tr("Pure-black polar night"), Color(0xFFF5F6F8), Color(0xFF000000), Color(0xFF1D4ED8), Color(0xFF60A5FA)),
    CLAUDE("claude", tr("Warm paper"), Color(0xFFFAF9F5), Color(0xFF1C1B19), Color(0xFFD97757), Color(0xFFD97757)),
    OCEAN("ocean", tr("deep sea"), Color(0xFFF3F8FF), Color(0xFF0B1220), Color(0xFF0284C7), Color(0xFF38BDF8)),
    GROVE("grove", tr("forest"), Color(0xFFF3F8F5), Color(0xFF0D1612), Color(0xFF059669), Color(0xFF34D399)),
    IRIS("iris", tr("iris"), Color(0xFFF6F4FB), Color(0xFF13101D), Color(0xFF7C3AED), Color(0xFFA78BFA)),
    ;

    companion object {
        fun fromId(id: String?): SurfacePreset = entries.firstOrNull { it.id == id } ?: CODEX
    }
}

@Immutable
data class AppearanceConfig(
    val mode: ThemeMode = ThemeMode.SYSTEM,
    val preset: SurfacePreset = SurfacePreset.CODEX,
    /** Custom `#RRGGBB` background override, or null to use [preset]. */
    val customBackgroundHex: String? = null,
    /** Custom `#RRGGBB` system accent override, or null to use [preset]. */
    val customAccentHex: String? = null,
)

/** Persists free theme mode, surface preset, and custom system colors locally in SharedPreferences. */
class AppearanceStore(context: Context) {
    private val prefs = context.getSharedPreferences("tether_appearance", Context.MODE_PRIVATE)
    private val _config = MutableStateFlow(read())
    val config: StateFlow<AppearanceConfig> = _config.asStateFlow()

    private fun read(): AppearanceConfig = AppearanceConfig(
        mode = ThemeMode.fromId(prefs.getString(KEY_MODE, null)),
        preset = SurfacePreset.fromId(prefs.getString(KEY_PRESET, null)),
        customBackgroundHex = normalizeHexColor(prefs.getString(KEY_BG, null)),
        customAccentHex = normalizeHexColor(prefs.getString(KEY_ACCENT, null)),
    )

    private fun write(next: AppearanceConfig) {
        prefs.edit()
            .putString(KEY_MODE, next.mode.id)
            .putString(KEY_PRESET, next.preset.id)
            .apply {
                if (next.customBackgroundHex != null) putString(KEY_BG, next.customBackgroundHex) else remove(KEY_BG)
                if (next.customAccentHex != null) putString(KEY_ACCENT, next.customAccentHex) else remove(KEY_ACCENT)
            }
            .apply()
        _config.value = next
    }

    fun setMode(mode: ThemeMode) = write(_config.value.copy(mode = mode))

    fun setPreset(preset: SurfacePreset) = write(
        _config.value.copy(preset = preset, customBackgroundHex = null, customAccentHex = null),
    )

    fun setCustomBackground(hex: String?) = write(
        _config.value.copy(customBackgroundHex = normalizeHexColor(hex)),
    )

    fun setCustomAccent(hex: String?) = write(
        _config.value.copy(customAccentHex = normalizeHexColor(hex)),
    )

    fun reset() = write(AppearanceConfig())

    private companion object {
        const val KEY_MODE = "mode"
        const val KEY_PRESET = "preset"
        const val KEY_BG = "custom_bg"
        const val KEY_ACCENT = "custom_accent"
    }
}

private val HEX6_RE = Regex("^#?([0-9a-fA-F]{6})$")
private val HEX3_RE = Regex("^#?([0-9a-fA-F]{3})$")

/** Validates and normalizes `#rgb` / `#rrggbb` into uppercase `#RRGGBB`, or null if invalid. */
fun normalizeHexColor(raw: String?): String? {
    if (raw.isNullOrBlank()) return null
    val trimmed = raw.trim()
    HEX6_RE.matchEntire(trimmed)?.let { return "#${it.groupValues[1].uppercase()}" }
    HEX3_RE.matchEntire(trimmed)?.let {
        val s = it.groupValues[1].uppercase()
        return "#${s[0]}${s[0]}${s[1]}${s[1]}${s[2]}${s[2]}"
    }
    return null
}

fun parseHexColor(hex: String?): Color? {
    val norm = normalizeHexColor(hex) ?: return null
    val rgb = norm.substring(1).toLong(16)
    return Color((0xFF000000L or rgb).toInt())
}

fun colorToHex(color: Color): String {
    val rgb = color.toArgb() and 0xFFFFFF
    return "#%06X".format(rgb)
}

/** WCAG 2.1 relative luminance in `[0.0, 1.0]`. */
fun relativeLuminance(color: Color): Double {
    fun lin(c: Float): Double = if (c <= 0.03928f) c / 12.92 else ((c + 0.055) / 1.055).pow(2.4)
    return 0.2126 * lin(color.red) + 0.7152 * lin(color.green) + 0.0722 * lin(color.blue)
}

/** True when a surface color is dark enough that text rendered over it must be pure white. */
fun isDarkSurface(color: Color): Boolean = relativeLuminance(color) < 0.36

/** Picks pure white for dark/saturated surfaces and crisp obsidian for bright/light surfaces. */
fun contrastForeground(background: Color): Color =
    if (relativeLuminance(background) < 0.45) Color.White else Color(0xFF111318)

/** Linearly mixes [a] toward [b] by [weightB] in `[0f, 1f]`. */
fun mixColor(a: Color, b: Color, weightB: Float): Color {
    val w = weightB.coerceIn(0f, 1f)
    return Color(
        red = a.red + (b.red - a.red) * w,
        green = a.green + (b.green - a.green) * w,
        blue = a.blue + (b.blue - a.blue) * w,
        alpha = a.alpha + (b.alpha - a.alpha) * w,
    )
}

/** Converts HSV (`hue` in 0..360, `sat` & `value` in 0..1) to Compose [Color]. */
fun hsvToColor(hue: Float, sat: Float, value: Float): Color {
    val h = ((hue % 360f) + 360f) % 360f
    val s = sat.coerceIn(0f, 1f)
    val v = value.coerceIn(0f, 1f)
    val c = v * s
    val x = c * (1f - kotlin.math.abs((h / 60f) % 2f - 1f))
    val m = v - c
    val (r1, g1, b1) = when {
        h < 60f -> Triple(c, x, 0f)
        h < 120f -> Triple(x, c, 0f)
        h < 180f -> Triple(0f, c, x)
        h < 240f -> Triple(0f, x, c)
        h < 300f -> Triple(x, 0f, c)
        else -> Triple(c, 0f, x)
    }
    return Color(r1 + m, g1 + m, b1 + m, 1f)
}

/** Converts a Compose [Color] into `(hue 0..360, sat 0..1, value 0..1)`. */
fun colorToHsv(color: Color): Triple<Float, Float, Float> {
    val r = color.red
    val g = color.green
    val b = color.blue
    val max = maxOf(r, g, b)
    val min = minOf(r, g, b)
    val d = max - min
    val h = when {
        d < 1e-5f -> 0f
        max == r -> 60f * (((g - b) / d) % 6f)
        max == g -> 60f * (((b - r) / d) + 2f)
        else -> 60f * (((r - g) / d) + 4f)
    }.let { if (it < 0f) it + 360f else it }
    val s = if (max < 1e-5f) 0f else d / max
    return Triple(h, s, max)
}

/** Extended tactile surface, brand, and status tokens beyond Material3's base slots. */
@Immutable
data class Extra(
    val isDark: Boolean,
    val success: Color,
    val warning: Color,
    val diffAdd: Color,
    val diffRemove: Color,
    val raised: Color,
    val sheet: Color,
    val chip: Color,
    val bubble: Color,
    val bubbleText: Color,
    val ring: Color,
    val rule: Color,
    val clay: Color,
    val clayEmphasized: Color,
    val shimmerInk: Color,
    val shimmerPeak: Color,
    val chartUsage: Color,
    val chartNetDown: Color,
    val chartNetUp: Color,
)

@Immutable
data class ResolvedTheme(
    val isDark: Boolean,
    val colorScheme: ColorScheme,
    val extra: Extra,
)

/**
 * Resolves [AppearanceConfig] + system dark preference into a full contrast-safe Material3
 * [ColorScheme] and [Extra] palette. Dark/black backgrounds ALWAYS pair with pure white `#FFFFFF`
 * foreground typography; light backgrounds pair with crisp obsidian `#111318`.
 */
fun resolveTheme(config: AppearanceConfig, systemDark: Boolean): ResolvedTheme {
    val baseDark = when (config.mode) {
        ThemeMode.LIGHT -> false
        ThemeMode.DARK -> true
        ThemeMode.SYSTEM -> systemDark
    }
    val customBg = parseHexColor(config.customBackgroundHex)
    val bg = customBg ?: if (baseDark) config.preset.darkBg else config.preset.lightBg
    val isDark = if (customBg != null) isDarkSurface(customBg) else baseDark
    val customAccent = parseHexColor(config.customAccentHex)
    val accent = customAccent ?: if (isDark) config.preset.darkAccent else config.preset.lightAccent
    val onAccent = contrastForeground(accent)

    return if (isDark) {
        val pureBlack = bg.red < 0.02f && bg.green < 0.02f && bg.blue < 0.02f
        val raised = if (pureBlack) Color(0xFF121419) else mixColor(bg, Color.White, 0.075f)
        val sheet = if (pureBlack) Color(0xFF0C0E12) else mixColor(bg, Color.White, 0.045f)
        val chip = if (pureBlack) Color(0xFF1D2028) else mixColor(bg, Color.White, 0.125f)
        val surfaceHigh = if (pureBlack) Color(0xFF242833) else mixColor(bg, Color.White, 0.16f)
        val primaryContainer = mixColor(bg, accent, 0.28f)
        val onPrimaryContainer = Color.White
        val bubble = mixColor(bg, accent, 0.25f)
        val outline = Color.White.copy(alpha = 0.20f)
        val outlineVariant = Color.White.copy(alpha = 0.12f)

        val scheme = darkColorScheme(
            primary = accent,
            onPrimary = onAccent,
            primaryContainer = primaryContainer,
            onPrimaryContainer = onPrimaryContainer,
            secondaryContainer = primaryContainer,
            onSecondaryContainer = onPrimaryContainer,
            background = bg,
            onBackground = Color.White,
            surface = bg,
            onSurface = Color.White,
            surfaceVariant = chip,
            onSurfaceVariant = Color(0xFFB4BCCB),
            surfaceContainer = raised,
            surfaceContainerHigh = surfaceHigh,
            outline = outline,
            outlineVariant = outlineVariant,
            error = Color(0xFFF87171),
            onError = Color(0xFF1A0505),
        )
        val extra = Extra(
            isDark = true,
            success = Color(0xFF34D399),
            warning = Color(0xFFFBBF24),
            diffAdd = Color(0xFF183629),
            diffRemove = Color(0xFF3F2026),
            raised = raised,
            sheet = sheet,
            chip = chip,
            bubble = bubble,
            bubbleText = Color.White,
            ring = Color.White.copy(alpha = 0.16f),
            rule = Color.White.copy(alpha = 0.11f),
            clay = ClaudeClay,
            clayEmphasized = Color(0xFFC96846),
            shimmerInk = Color(0xFFB4BCCB),
            shimmerPeak = Color.White,
            chartUsage = Color(0xFF34D399),
            chartNetDown = Color(0xFF22D3EE),
            chartNetUp = Color(0xFFC084FC),
        )
        ResolvedTheme(isDark = true, colorScheme = scheme, extra = extra)
    } else {
        val ink = Color(0xFF111318)
        val raised = mixColor(bg, Color.White, 0.72f)
        val sheet = bg
        val chip = mixColor(bg, Color.Black, 0.055f)
        val surfaceHigh = mixColor(bg, Color.Black, 0.085f)
        val primaryContainer = mixColor(Color.White, accent, 0.15f)
        val onPrimaryContainer = mixColor(accent, Color.Black, 0.30f)
        val bubble = mixColor(bg, accent, 0.13f)
        val outline = Color(0xFF0F172A).copy(alpha = 0.16f)
        val outlineVariant = Color(0xFF0F172A).copy(alpha = 0.10f)

        val scheme = lightColorScheme(
            primary = accent,
            onPrimary = onAccent,
            primaryContainer = primaryContainer,
            onPrimaryContainer = onPrimaryContainer,
            secondaryContainer = primaryContainer,
            onSecondaryContainer = onPrimaryContainer,
            background = bg,
            onBackground = ink,
            surface = bg,
            onSurface = ink,
            surfaceVariant = chip,
            onSurfaceVariant = Color(0xFF5D6575),
            surfaceContainer = raised,
            surfaceContainerHigh = surfaceHigh,
            outline = outline,
            outlineVariant = outlineVariant,
            error = Color(0xFFDC2626),
            onError = Color.White,
        )
        val extra = Extra(
            isDark = false,
            success = Color(0xFF10B981),
            warning = Color(0xFFD97706),
            diffAdd = Color(0xFFE6F4EA),
            diffRemove = Color(0xFFFCE8E8),
            raised = raised,
            sheet = sheet,
            chip = chip,
            bubble = bubble,
            bubbleText = contrastForeground(bubble),
            ring = Color(0xFF141518).copy(alpha = 0.10f),
            rule = Color(0xFF141518).copy(alpha = 0.08f),
            clay = ClaudeClay,
            clayEmphasized = ClaudeClayDeep,
            shimmerInk = Color(0xFF5D6575),
            shimmerPeak = ink,
            chartUsage = Color(0xFF10B981),
            chartNetDown = Color(0xFF06B6D4),
            chartNetUp = Color(0xFF9333EA),
        )
        ResolvedTheme(isDark = false, colorScheme = scheme, extra = extra)
    }
}

private val defaultResolved = resolveTheme(AppearanceConfig(), systemDark = false)

val LocalExtra = staticCompositionLocalOf { defaultResolved.extra }
val LocalAppearanceConfig = staticCompositionLocalOf { AppearanceConfig() }
val LocalAppearanceStore = staticCompositionLocalOf<AppearanceStore?> { null }
val LocalOpenAppearance = staticCompositionLocalOf<() -> Unit> { {} }

/**
 * Cascadia Mono as patched by Nerd Fonts (CaskaydiaMono, https://github.com/ryanoasis/nerd-fonts, OFL-1.1), without
 * its icons — default typeface across the app. It has no Medium; SemiBold serves it so Medium text still stands out.
 */
val CascadiaFontFamily: FontFamily by lazy {
    FontFamily(
        Font(R.font.caskaydia_mono_regular, FontWeight.Normal),
        Font(R.font.caskaydia_mono_semibold, FontWeight.Medium),
        Font(R.font.caskaydia_mono_semibold, FontWeight.SemiBold),
        Font(R.font.caskaydia_mono_bold, FontWeight.Bold),
        Font(R.font.caskaydia_mono_italic, FontWeight.Normal, FontStyle.Italic),
    )
}

private val typography: Typography by lazy {
    val base = Typography()
    val ff = CascadiaFontFamily
    base.copy(
        displayLarge = base.displayLarge.copy(fontFamily = ff),
        displayMedium = base.displayMedium.copy(fontFamily = ff),
        displaySmall = base.displaySmall.copy(fontFamily = ff),
        headlineLarge = base.headlineLarge.copy(fontFamily = ff),
        headlineMedium = base.headlineMedium.copy(fontFamily = ff),
        headlineSmall = base.headlineSmall.copy(fontFamily = ff),
        titleLarge = base.titleLarge.copy(fontFamily = ff, fontSize = 20.sp, fontWeight = FontWeight.SemiBold, letterSpacing = (-0.2).sp),
        titleMedium = base.titleMedium.copy(fontFamily = ff, fontSize = 15.5.sp, fontWeight = FontWeight.SemiBold, letterSpacing = (-0.1).sp),
        titleSmall = base.titleSmall.copy(fontFamily = ff, fontSize = 13.5.sp, fontWeight = FontWeight.SemiBold),
        bodyLarge = base.bodyLarge.copy(fontFamily = ff, fontSize = 14.5.sp, lineHeight = 22.sp),
        bodyMedium = base.bodyMedium.copy(fontFamily = ff, fontSize = 13.5.sp, lineHeight = 20.sp),
        bodySmall = base.bodySmall.copy(fontFamily = ff, fontSize = 12.sp, lineHeight = 17.sp),
        labelLarge = base.labelLarge.copy(fontFamily = ff, fontSize = 12.5.sp, fontWeight = FontWeight.Medium),
        labelMedium = base.labelMedium.copy(fontFamily = ff, fontSize = 11.5.sp, fontWeight = FontWeight.Medium),
        labelSmall = base.labelSmall.copy(fontFamily = ff, fontSize = 10.5.sp),
    )
}

val Mono: TextStyle by lazy {
    TextStyle(fontFamily = CascadiaFontFamily, fontSize = 12.sp, lineHeight = 18.sp)
}

@Composable
fun TetherTheme(
    config: AppearanceConfig = AppearanceConfig(),
    store: AppearanceStore? = null,
    content: @Composable () -> Unit,
) {
    val systemDark = isSystemInDarkTheme()
    val resolved = resolveTheme(config, systemDark)
    MaterialTheme(
        colorScheme = resolved.colorScheme,
        typography = typography,
    ) {
        // Provide LocalContentColor explicitly so even non-Surface containers inherit crisp white
        // on dark/black backgrounds and crisp obsidian on light backgrounds.
        CompositionLocalProvider(
            LocalExtra provides resolved.extra,
            LocalAppearanceConfig provides config,
            LocalAppearanceStore provides store,
            LocalContentColor provides resolved.colorScheme.onBackground,
            content = content,
        )
    }
}
