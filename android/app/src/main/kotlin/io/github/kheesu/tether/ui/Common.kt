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
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.Path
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

/**
 * Tether emblem: a looped stem woven through a chain link to form a T, white on
 * a teal tile. Mirrors docs/assets/logo-*.svg; tile-coloured strokes under the
 * link and the crossing cut the over/under gaps.
 */
@Composable
fun Logo(size: Dp = 24.dp) {
    Canvas(Modifier.size(size)) {
        val u = this.size.width / 64f
        val tile = Color(0xFF0F766E)
        val mark = Color.White
        fun p(x: Float, y: Float) = Offset(x * u, y * u)
        fun box(cx: Float, cy: Float, r: Float) = Rect(p(cx - r, cy - r), p(cx + r, cy + r))
        val crossing = Path().apply {
            moveTo(26f * u, 42f * u)
            cubicTo(26f * u, 33f * u, 36f * u, 34f * u, 36f * u, 22f * u)
        }
        val strand = Path().apply {
            moveTo(39f * u, 29f * u)
            lineTo(39f * u, 42f * u)
            arcTo(box(32.5f, 42f, 6.5f), 0f, 180f, false)
            cubicTo(26f * u, 33f * u, 36f * u, 34f * u, 36f * u, 22f * u)
            cubicTo(36f * u, 18f * u, 33f * u, 15f * u, 28f * u, 13f * u)
        }
        val link = Path().apply {
            moveTo(21f * u, 13f * u)
            lineTo(43f * u, 13f * u)
            arcTo(box(43f, 21f, 8f), -90f, 180f, false)
            lineTo(21f * u, 29f * u)
            arcTo(box(21f, 21f, 8f), 90f, 180f, false)
            close()
        }
        val line = Stroke(width = 6f * u)
        val gap = Stroke(width = 10f * u)

        drawRoundRect(color = tile, cornerRadius = CornerRadius(14f * u, 14f * u))
        drawPath(strand, mark, style = line)
        drawPath(link, tile, style = gap)
        drawPath(link, mark, style = line)
        drawPath(crossing, tile, style = gap)
        drawPath(crossing, mark, style = line)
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
