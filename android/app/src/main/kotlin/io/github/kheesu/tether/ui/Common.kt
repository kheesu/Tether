package io.github.kheesu.tether.ui

import android.graphics.BitmapFactory
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.size
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SnackbarHostState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import com.connectrpc.ConnectException
import com.google.protobuf.Timestamp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import tether.node.v1.Session
import tether.node.v1.SessionState
import io.github.kheesu.tether.state.SeenStore
import io.github.kheesu.tether.L10n
import io.github.kheesu.tether.tr

val LocalSnackbar = compositionLocalOf<SnackbarHostState> { error("no snackbar host") }
val LocalSeenStore = compositionLocalOf<SeenStore?> { null }
val LocalSeenRevs = compositionLocalOf<Map<String, Long>> { emptyMap() }

/** Runs [action] in this scope and reports any non-cancellation failure in [snackbar]. */
fun CoroutineScope.attempt(snackbar: SnackbarHostState, title: String, action: suspend () -> Unit) {
    launch {
        try {
            action()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            snackbar.showSnackbar(tr("{0}: {1}", title, reason(e)))
        }
    }
}

/**
 * Runs a user action and reports its failure in the snackbar, so every
 * button shows why it did not work.
 */
@Composable
fun rememberAttempt(): (title: String, action: suspend () -> Unit) -> Unit {
    val scope = rememberCoroutineScope()
    val snackbar = LocalSnackbar.current
    return { title, action -> scope.attempt(snackbar, title, action) }
}

/** What went wrong, in the words the hub or the phone gave. */
fun reason(e: Exception): String = when (e) {
    is ConnectException -> e.message ?: e.code.codeName
    else -> e.message ?: e.javaClass.simpleName
}

/** Tether CT4 chemical stereo wedge-bond emblem. */
@Composable
fun Logo(size: Dp = 24.dp) {
    Canvas(Modifier.size(size)) {
        val u = this.size.width / 64f
        val c = Offset(31.5f * u, 34.0f * u)
        val t0 = Offset(31.5f * u, 10.5f * u)
        val t1 = Offset(11.5f * u, 43.0f * u)
        val t2 = Offset(44.0f * u, 52.5f * u)
        val t3 = Offset(52.5f * u, 29.0f * u)

        // Rounded warm-ivory tile & subtle hairline border
        drawRoundRect(
            color = Color(0xFFFAF9F5),
            cornerRadius = CornerRadius(14f * u, 14f * u),
        )
        drawRoundRect(
            color = Color(0xFF141413).copy(alpha = 0.08f),
            topLeft = Offset(0.6f * u, 0.6f * u),
            size = Size(62.8f * u, 62.8f * u),
            cornerRadius = CornerRadius(13.4f * u, 13.4f * u),
            style = Stroke(width = 0.9f * u),
        )

        // Back tetrahedral wireframe edge (dashed)
        val backDash = PathEffect.dashPathEffect(floatArrayOf(1.6f * u, 2.2f * u), 0f)
        drawLine(
            color = Color(0xFF141413).copy(alpha = 0.14f),
            start = t1,
            end = t3,
            strokeWidth = 0.50f * u,
            cap = StrokeCap.Round,
            pathEffect = backDash,
        )

        // Front tetrahedral wireframe edges (dashed)
        val frontDash = PathEffect.dashPathEffect(floatArrayOf(1.8f * u, 2.1f * u), 0f)
        val frontEdgeColor = Color(0xFF141413).copy(alpha = 0.36f)
        for ((a, b) in listOf(t0 to t1, t0 to t2, t0 to t3, t1 to t2, t2 to t3)) {
            drawLine(
                color = frontEdgeColor,
                start = a,
                end = b,
                strokeWidth = 0.58f * u,
                cap = StrokeCap.Round,
                pathEffect = frontDash,
            )
        }

        // Receding hashed stereo bond
        val hashColor = Color(0xFF85847E)
        drawLine(hashColor, Offset(35.53f * u, 32.27f * u), Offset(35.87f * u, 33.73f * u), strokeWidth = 1.00f * u, cap = StrokeCap.Round)
        drawLine(hashColor, Offset(39.44f * u, 31.02f * u), Offset(39.94f * u, 33.08f * u), strokeWidth = 1.08f * u, cap = StrokeCap.Round)
        drawLine(hashColor, Offset(43.36f * u, 29.76f * u), Offset(44.00f * u, 32.44f * u), strokeWidth = 1.15f * u, cap = StrokeCap.Round)
        drawLine(hashColor, Offset(47.28f * u, 28.51f * u), Offset(48.06f * u, 31.79f * u), strokeWidth = 1.22f * u, cap = StrokeCap.Round)
        drawLine(hashColor, Offset(51.20f * u, 27.25f * u), Offset(52.12f * u, 31.15f * u), strokeWidth = 1.30f * u, cap = StrokeCap.Round)

        // Top in-plane bond (Claude gradient)
        val claudeBrush = Brush.linearGradient(
            colorStops = arrayOf(
                0.00f to Color(0xFFF29F7A),
                0.48f to Color(0xFFD97757),
                1.00f to Color(0xFFA94A27),
            ),
            start = t0,
            end = c,
        )
        drawLine(brush = claudeBrush, start = c, end = t0, strokeWidth = 1.75f * u, cap = StrokeCap.Round)

        // Bottom-left in-plane bond (Antigravity gradient)
        val agyBrush = Brush.linearGradient(
            colorStops = arrayOf(
                0.08f to Color(0xFFF05A3E),
                0.26f to Color(0xFFE8B938),
                0.46f to Color(0xFF3FC076),
                0.68f to Color(0xFF2E83FF),
                1.00f to Color(0xFF2673FA),
            ),
            start = c,
            end = t1,
        )
        drawLine(brush = agyBrush, start = c, end = t1, strokeWidth = 1.75f * u, cap = StrokeCap.Round)

        // Front solid stereo wedge bond (Codex gradient)
        val codexBrush = Brush.linearGradient(
            colorStops = arrayOf(
                0.00f to Color(0xFFB58FFF),
                0.38f to Color(0xFF6C56EB),
                0.76f to Color(0xFF4544D6),
                1.00f to Color(0xFF3A68E8),
            ),
            start = Offset(31.0f * u, 36.0f * u),
            end = Offset(45.6f * u, 51.4f * u),
        )
        val wedge = Path().apply {
            moveTo(31.19f * u, 34.21f * u)
            lineTo(31.81f * u, 33.79f * u)
            lineTo(45.53f * u, 51.46f * u)
            lineTo(42.47f * u, 53.54f * u)
            close()
        }
        drawPath(path = wedge, brush = codexBrush)
        drawPath(path = wedge, brush = codexBrush, style = Stroke(width = 0.4f * u, join = StrokeJoin.Round))

        // Central Carbon (C) chiral hub dot
        drawCircle(color = Color(0xFF141413), radius = 1.25f * u, center = c)
    }
}

@Composable
fun Dot(color: Color, size: Dp = 7.dp) {
    Canvas(Modifier.size(size)) {
        drawCircle(color, radius = this.size.minDimension / 2, center = Offset(this.size.width / 2, this.size.height / 2))
    }
}

/** Authentic brand mark for any AI agent (Claude starburst, Antigravity emblem, Codex knot, Gemini star, etc.). */
@Composable
fun AgentGlyph(agent: String, size: Dp = 18.dp, modifier: Modifier = Modifier) {
    AgentBrandIcon(agent = agent, size = size, modifier = modifier)
}

/** Running, waiting for an answer, or failed indicator. */
@Composable
fun SessionIndicator(session: Session) {
    val extra = LocalExtra.current
    when {
        session.attention -> WorkingMark(size = 15.dp, color = extra.warning, blocked = true)
        session.state == SessionState.SESSION_STATE_RUNNING -> WorkingMark(
            size = 15.dp,
            color = if (isClaudeAgent(session.agent)) extra.clay else MaterialTheme.colorScheme.primary,
        )
        session.state == SessionState.SESSION_STATE_FAILED -> Dot(MaterialTheme.colorScheme.error, 7.dp)
        else -> {}
    }
}

/** "just now", "5 min ago", "3 h ago", or the date. */
fun ago(time: Timestamp, now: Long = System.currentTimeMillis()): String {
    if (time.seconds <= 0L) return ""
    val seconds = (now / 1000 - time.seconds).coerceAtLeast(0)
    return when {
        seconds < 60 -> tr("just now")
        seconds < 3600 -> tr("{0} min ago", seconds / 60)
        seconds < 86400 -> tr("{0} h ago", seconds / 3600)
        seconds < 7 * 86400 -> tr("{0} d ago", seconds / 86400)
        else -> java.text.SimpleDateFormat(tr("MMM d"), if (L10n.language == "zh") java.util.Locale.CHINA else java.util.Locale.US)
            .format(java.util.Date(time.seconds * 1000))
    }
}

fun formatBytes(bytes: Long): String = when {
    bytes < 1024 -> "$bytes B"
    bytes < 1024 * 1024 -> String.format(java.util.Locale.US, "%.1f KB", bytes / 1024.0)
    else -> String.format(java.util.Locale.US, "%.1f MB", bytes / (1024.0 * 1024.0))
}

fun decodeSampledBitmap(bytes: ByteArray, maxDim: Int): ImageBitmap? {
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
    if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null
    var sample = 1
    while (bounds.outWidth / sample > maxDim || bounds.outHeight / sample > maxDim) sample *= 2
    val opts = BitmapFactory.Options().apply { inSampleSize = sample }
    return BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts)?.asImageBitmap()
}
