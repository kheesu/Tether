package io.github.kheesu.tether.ui

import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import kotlin.math.PI
import kotlin.math.cos

private val ShimmerEase = CubicBezierEasing(0.714f, 0.121f, 0.211f, 0.888f)

/**
 * 3-second diagonal spotlight shimmer adapted from ccd-android's `Working.kt`.
 * Repaints opaque text with [ink] and sweeps a [peak] glint across it without recomposing.
 */
@Composable
fun Modifier.shimmer(ink: Color, peak: Color, on: Boolean = true): Modifier {
    if (!on) {
        return graphicsLayer { compositingStrategy = CompositingStrategy.Offscreen }.drawWithContent {
            drawContent()
            drawRect(ink, blendMode = BlendMode.SrcIn)
        }
    }
    val t = rememberInfiniteTransition(label = "shimmer").animateFloat(
        initialValue = 0f,
        targetValue = 1f,
        animationSpec = infiniteRepeatable(tween(3000, easing = LinearEasing)),
        label = "shimmerT",
    )
    return graphicsLayer { compositingStrategy = CompositingStrategy.Offscreen }.drawWithContent {
        drawContent()
        val w = size.width
        val x = -0.5f * w + 2f * w * ShimmerEase.transform(((t.value - 0.15f) / 0.7f).coerceIn(0f, 1f))
        val lean = size.height * 0.29f
        drawRect(
            Brush.linearGradient(
                0f to ink,
                0.5f to peak,
                1f to ink,
                start = Offset(x - 0.5f * w, lean),
                end = Offset(x + 0.5f * w, -lean),
            ),
            blendMode = BlendMode.SrcIn,
        )
    }
}

/**
 * Animated three-dot breathing indicator (or attention ring when [blocked] is true),
 * ported from ccd-android's `WorkingMark` for non-Claude agents and compact rows.
 */
@Composable
fun WorkingMark(
    size: Dp = 18.dp,
    color: Color = ClaudeClay,
    blocked: Boolean = false,
    modifier: Modifier = Modifier,
) {
    val ms = remember { mutableFloatStateOf(0f) }
    LaunchedEffect(blocked) {
        val start = withFrameNanos { it }
        var shown = -1
        while (true) withFrameNanos { now ->
            val t = (now - start) / 1_000_000f
            val frame = (t / 33.333f).toInt()
            if (frame != shown) {
                shown = frame
                ms.floatValue = t
            }
        }
    }
    Canvas(modifier.size(size).clearAndSetSemantics { }) {
        val t = ms.floatValue
        if (blocked) {
            val u = this.size.minDimension / 20f
            val pulse = 0.88f + 0.12f * ((1f + cos(2f * PI.toFloat() * t / 1400f)) / 2f)
            drawCircle(color, 7.2f * u * pulse, style = Stroke(1.4f * u))
            drawCircle(color, 2.8f * u)
        } else {
            drawBreathingDots(t, color)
        }
    }
}

private fun DrawScope.drawBreathingDots(ms: Float, color: Color) {
    val u = size.minDimension / 20f
    val cx = 10f * u
    val cy = 10f * u
    val open = 533f
    if (ms < 267f) {
        drawCircle(color, (3.1f + 1.5f * (ms / 267f)) / 2f * u, Offset(cx, cy))
        return
    }
    val p = if (ms < open) 1f else (1f - cos(2f * PI.toFloat() * (ms - open) / 1333f)) / 2f
    val spread = if (ms < open) (ms - 267f) / 266f else 1f
    val off = (6.8f - 2.1f * (if (ms < open) 0f else p)) * spread * u
    val side = (3.5f - 1.1f * (if (ms < open) 0f else p)) * u
    val mid = (2.4f + 1.0f * (if (ms < open) 1f - spread else p)) * u
    drawCircle(color, side / 2f, Offset(cx - off, cy))
    drawCircle(color, mid / 2f, Offset(cx, cy))
    drawCircle(color, side / 2f, Offset(cx + off, cy))
}
