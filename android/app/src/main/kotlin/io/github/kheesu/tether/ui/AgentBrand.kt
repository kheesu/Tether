package io.github.kheesu.tether.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Forum
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.github.kheesu.tether.R
import io.github.kheesu.tether.tr

/** Brand terracotta clay used for Claude starburst and Clawd crab. */
val ClaudeClay = Color(0xFFD97757)
val ClaudeClayDeep = Color(0xFFC15F3C)

// Claude starburst mark (100 x 100 units, matching ccd-android Spark.kt & Web AgentIcon.tsx).
private const val CLAUDE_SPARK_PATH =
    "m19.6 66.5 19.7-11 .3-1-.3-.5h-1l-3.3-.2-11.2-.3L14 53l-9.5-.5-2.4-.5L0 49l.2-1.5 2-1.3 2.9.2 6.3.5 9.5.6 6.9.4L38 49.1h1.6l.2-.7-.5-.4-.4-.4L29 41l-10.6-7-5.6-4.1-3-2-1.5-2-.6-4.2 2.7-3 3.7.3.9.2 3.7 2.9 8 6.1L37 36l1.5 1.2.6-.4.1-.3-.7-1.1L33 25l-6-10.4-2.7-4.3-.7-2.6c-.3-1-.4-2-.4-3l3-4.2L28 0l4.2.6L33.8 2l2.6 6 4.1 9.3L47 29.9l2 3.8 1 3.4.3 1h.7v-.5l.5-7.2 1-8.7 1-11.2.3-3.2 1.6-3.8 3-2L61 2.6l2 2.9-.3 1.8-1.1 7.7L59 27.1l-1.5 8.2h.9l1-1.1 4.1-5.4 6.9-8.6 3-3.5L77 13l2.3-1.8h4.3l3.1 4.7-1.4 4.9-4.4 5.6-3.7 4.7-5.3 7.1-3.2 5.7.3.4h.7l12-2.6 6.4-1.1 7.6-1.3 3.5 1.6.4 1.6-1.4 3.4-8.2 2-9.6 2-14.3 3.3-.2.1.2.3 6.4.6 2.8.2h6.8l12.6 1 3.3 2 1.9 2.7-.3 2-5.1 2.6-6.8-1.6-16-3.8-5.4-1.3h-.8v.4l4.6 4.5 8.3 7.5L89 80.1l.5 2.4-1.3 2-1.4-.2-9.2-7-3.6-3-8-6.8h-.5v.7l1.8 2.7 9.8 14.7.5 4.5-.7 1.4-2.6 1-2.7-.6-5.8-8-6-9-4.7-8.2-.5.4-2.9 30.2-1.3 1.5-3 1.2-2.5-2-1.4-3 1.4-6.2 1.6-8 1.3-6.4 1.2-7.9.7-2.6v-.2H49L43 72l-9 12.3-7.2 7.6-1.7.7-3-1.5.3-2.8L24 86l10-12.8 6-7.9 4-4.6-.1-.5h-.3L17.2 77.4l-4.7.6-2-2 .2-3 1-1 8-5.5Z"

// OpenAI Codex knot mark (viewBox 100 100 411 411, from Web AgentIcon.tsx / t3code MIT).
private const val OPENAI_CODEX_PATH =
    "M252.794 108.802C289.191 99.0484 326.265 110.305 351.148 135.135C385.113 126.072 422.85 134.862 449.492 161.505C476.136 188.149 484.925 225.888 475.862 259.85V259.854C500.696 284.735 511.95 321.81 502.198 358.207C492.447 394.602 464.161 421.084 430.215 430.217C421.083 464.162 394.603 492.448 358.206 502.199C321.812 511.951 284.734 500.693 259.852 475.864C225.887 484.927 188.15 476.137 161.507 449.495C134.864 422.851 126.073 385.111 135.136 351.149C110.304 326.266 99.0496 289.192 108.801 252.795C118.552 216.4 146.84 189.918 180.784 180.785C189.917 146.841 216.396 118.553 252.794 108.802ZM374.292 407.145C374.292 411.271 372.092 415.086 368.517 417.148L283.723 466.102C302.487 480.585 327.555 486.459 352.217 479.852C386.997 470.532 410.068 439.312 410.555 405.006V317.717C410.555 315.08 409.125 312.621 406.843 311.303L374.292 292.509V407.145ZM251.868 415.897C248.296 417.959 243.893 417.959 240.317 415.897L155.526 366.942C152.366 390.436 159.811 415.08 177.866 433.136H177.863C203.325 458.594 241.896 462.962 271.85 446.232L347.449 402.586C349.735 401.268 351.148 398.8 351.148 396.163V358.579L251.868 415.897ZM368.602 220.628C366.319 219.309 363.474 219.318 361.191 220.637L328.641 239.431L427.921 296.749C431.496 298.811 433.697 302.627 433.697 306.752V404.661C455.622 395.654 473.244 376.881 479.851 352.218C489.169 317.442 473.668 281.85 444.201 264.274L368.602 220.628ZM177.303 206.34C155.377 215.348 137.756 234.122 131.148 258.783C121.832 293.561 137.331 329.153 166.799 346.727L242.398 390.373C244.68 391.692 247.525 391.684 249.807 390.366L282.357 371.572L183.078 314.253C179.504 312.189 177.303 308.375 177.303 304.251V206.34ZM259.849 279.145V331.858L305.5 358.213L351.15 331.858V279.145L305.5 252.789L259.849 279.145ZM327.276 144.9C308.512 130.418 283.445 124.543 258.782 131.15C224.002 140.471 200.931 171.691 200.445 205.995V293.286C200.445 295.923 201.875 298.381 204.158 299.7L236.707 318.493V203.856C236.707 199.731 238.909 195.916 242.483 193.853L327.276 144.9ZM433.137 177.867C407.675 152.407 369.103 148.038 339.149 164.769L263.55 208.415C261.265 209.734 259.852 212.202 259.852 214.838V252.423L359.132 195.105C362.703 193.041 367.108 193.041 370.682 195.105L455.473 244.06C458.635 220.567 451.189 195.922 433.135 177.867H433.137Z"

// Gemini four-pointed star (viewBox 0 0 24 24, from Web AgentIcon.tsx).
private const val GEMINI_STAR_PATH =
    "M12 1.5C12.6 7.2 16.8 11.4 22.5 12 16.8 12.6 12.6 16.8 12 22.5 11.4 16.8 7.2 12.6 1.5 12 7.2 11.4 11.4 7.2 12 1.5Z"

/** Normalizes agent ids so aliases like "agy" map cleanly to their product brand. */
fun canonicalAgentId(agentId: String): String = when (agentId.trim().lowercase()) {
    "claude", "claude-code", "claudecode" -> "claude"
    "codex", "openai-codex" -> "codex"
    "antigravity", "agy" -> "antigravity"
    "gemini", "gemini-cli" -> "gemini"
    "opencode", "open-code" -> "opencode"
    "copilot", "github-copilot" -> "copilot"
    "discussion" -> "discussion"
    else -> agentId.trim().lowercase()
}

/** True when the session runs on Claude Code (enables Claude starburst, Clawd crab & Claude menu). */
fun isClaudeAgent(agentId: String): Boolean = canonicalAgentId(agentId) == "claude"

/**
 * Human-facing product name for any AI coding agent, avoiding raw internal ids like "agy"
 * or generic labels. Falls back to the node's reported [fallbackTitle] or capitalized id.
 */
fun agentProductName(agentId: String, fallbackTitle: String = ""): String = when (canonicalAgentId(agentId)) {
    "claude" -> "Claude Code"
    "codex" -> "Codex"
    "antigravity" -> "Antigravity"
    "gemini" -> "Gemini"
    "opencode" -> "OpenCode"
    "copilot" -> "Copilot"
    "discussion" -> tr("Discussion room")
    else -> fallbackTitle.trim().ifBlank {
        agentId.trim().replaceFirstChar { if (it.isLowerCase()) it.titlecase() else it.toString() }
    }
}

/** Compact product label used in pills and session subtitles. */
fun agentShortName(agentId: String, fallbackTitle: String = ""): String = when (canonicalAgentId(agentId)) {
    "claude" -> "Claude"
    "codex" -> "Codex"
    "antigravity" -> "Antigravity"
    "gemini" -> "Gemini"
    "opencode" -> "OpenCode"
    "copilot" -> "Copilot"
    "discussion" -> tr("Discussion room")
    else -> agentProductName(agentId, fallbackTitle)
}

/** Signature brand accent color for progress bars, rings and shimmer highlights. */
@Composable
fun agentBrandTint(agentId: String): Color = when (canonicalAgentId(agentId)) {
    "claude" -> ClaudeClay
    "antigravity" -> Color(0xFF4F8BFF)
    "gemini" -> Color(0xFF6B7DF0)
    "codex" -> MaterialTheme.colorScheme.onSurface
    "opencode" -> Color(0xFF10B981)
    "copilot" -> Color(0xFF8B5CF6)
    "discussion" -> ClaudeClay
    else -> MaterialTheme.colorScheme.primary
}

/** Claude starburst ("菊花") icon in terracotta clay. */
@Composable
fun ClaudeSparkIcon(size: Dp = 18.dp, color: Color = ClaudeClay, modifier: Modifier = Modifier) {
    val path = remember { PathParser().parsePathString(CLAUDE_SPARK_PATH).toPath() }
    Canvas(modifier.size(size).semantics { contentDescription = "Claude Code" }) {
        scale(this.size.width / 100f, this.size.height / 100f, pivot = Offset.Zero) {
            drawPath(path, color)
        }
    }
}

/** OpenAI Codex knot vector mark. */
@Composable
fun CodexKnotIcon(size: Dp = 18.dp, color: Color = MaterialTheme.colorScheme.onSurface, modifier: Modifier = Modifier) {
    val path = remember { PathParser().parsePathString(OPENAI_CODEX_PATH).toPath() }
    Canvas(modifier.size(size).semantics { contentDescription = "Codex" }) {
        val factor = this.size.minDimension / 411f
        scale(factor, factor, pivot = Offset.Zero) {
            translate(-100f, -100f) {
                drawPath(path, color)
            }
        }
    }
}

/** Gemini four-pointed blue-to-violet gradient star. */
@Composable
fun GeminiStarIcon(size: Dp = 18.dp, modifier: Modifier = Modifier) {
    val path = remember { PathParser().parsePathString(GEMINI_STAR_PATH).toPath() }
    Canvas(modifier.size(size).semantics { contentDescription = "Gemini" }) {
        val brush = Brush.linearGradient(
            colors = listOf(Color(0xFF1C7DF0), Color(0xFFA77CF0)),
            start = Offset(0f, this.size.height),
            end = Offset(this.size.width, 0f),
        )
        scale(this.size.width / 24f, this.size.height / 24f, pivot = Offset.Zero) {
            drawPath(path, brush)
        }
    }
}

/** OpenCode square terminal code emblem (`>_` inside crisp rounded frame). */
@Composable
private fun OpenCodeIcon(size: Dp, color: Color, modifier: Modifier) {
    Canvas(modifier.size(size).semantics { contentDescription = "OpenCode" }) {
        val u = this.size.minDimension / 24f
        val stroke = Stroke(width = 2.1f * u, cap = StrokeCap.Round, join = StrokeJoin.Round)
        drawRoundRect(
            color = color,
            topLeft = Offset(2.5f * u, 2.5f * u),
            size = Size(19f * u, 19f * u),
            cornerRadius = CornerRadius(4.5f * u, 4.5f * u),
            style = stroke,
        )
        val chevron = Path().apply {
            moveTo(7.5f * u, 9f * u)
            lineTo(11f * u, 12f * u)
            lineTo(7.5f * u, 15f * u)
        }
        drawPath(chevron, color, style = stroke)
        drawLine(color, Offset(13f * u, 15f * u), Offset(16.5f * u, 15f * u), strokeWidth = 2.1f * u, cap = StrokeCap.Round)
    }
}

/** Copilot visor/bot geometric mark. */
@Composable
private fun CopilotIcon(size: Dp, color: Color, modifier: Modifier) {
    Canvas(modifier.size(size).semantics { contentDescription = "Copilot" }) {
        val u = this.size.minDimension / 24f
        val stroke = Stroke(width = 2.0f * u, cap = StrokeCap.Round, join = StrokeJoin.Round)
        drawRoundRect(
            color = color,
            topLeft = Offset(3f * u, 6.5f * u),
            size = Size(18f * u, 12f * u),
            cornerRadius = CornerRadius(5f * u, 5f * u),
            style = stroke,
        )
        drawLine(color, Offset(12f * u, 3f * u), Offset(12f * u, 6.5f * u), strokeWidth = 2.0f * u, cap = StrokeCap.Round)
        drawCircle(color, radius = 1.6f * u, center = Offset(9f * u, 12.5f * u))
        drawCircle(color, radius = 1.6f * u, center = Offset(15f * u, 12.5f * u))
    }
}

/**
 * Renders the authentic brand icon for any AI agent:
 * - `claude` -> Claude starburst ("菊花") in terracotta clay
 * - `antigravity` / `agy` -> official Antigravity emblem PNG
 * - `codex` -> OpenAI Codex knot vector
 * - `gemini` -> Gemini blue-violet 4-pointed star
 * - `opencode` -> crisp terminal code square
 * - `copilot` -> crisp geometric visor emblem
 * - other agents -> crisp monogram pill using the product's initial
 */
@Composable
fun AgentBrandIcon(agent: String, size: Dp = 18.dp, modifier: Modifier = Modifier) {
    when (canonicalAgentId(agent)) {
        "claude" -> ClaudeSparkIcon(size = size, modifier = modifier)
        "codex" -> CodexKnotIcon(size = size, modifier = modifier)
        "antigravity" -> Image(
            painter = painterResource(R.drawable.ic_agent_antigravity),
            contentDescription = "Antigravity",
            contentScale = ContentScale.Fit,
            modifier = modifier.size(size),
        )
        "gemini" -> GeminiStarIcon(size = size, modifier = modifier)
        "opencode" -> OpenCodeIcon(size = size, color = MaterialTheme.colorScheme.onSurface, modifier = modifier)
        "copilot" -> CopilotIcon(size = size, color = MaterialTheme.colorScheme.onSurface, modifier = modifier)
        "discussion" -> Icon(
            imageVector = Icons.Outlined.Forum,
            contentDescription = tr("Discussion room"),
            tint = ClaudeClay,
            modifier = modifier.size(size),
        )
        else -> {
            val label = agentProductName(agent)
            val initial = label.firstOrNull()?.uppercase() ?: "A"
            Box(
                modifier
                    .size(size)
                    .clip(RoundedCornerShape(size * 0.28f))
                    .background(MaterialTheme.colorScheme.primaryContainer)
                    .semantics { contentDescription = label },
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    initial,
                    color = MaterialTheme.colorScheme.onPrimaryContainer,
                    fontSize = (size.value * 0.56f).sp,
                    fontWeight = FontWeight.Bold,
                )
            }
        }
    }
}

internal fun parseClaudeSparkPath(): Path = PathParser().parsePathString(CLAUDE_SPARK_PATH).toPath()

internal fun parseCodexKnotPath(): Path = PathParser().parsePathString(OPENAI_CODEX_PATH).toPath()

internal fun parseGeminiStarPath(): Path = PathParser().parsePathString(GEMINI_STAR_PATH).toPath()

/** Draws an agent's brand mark directly on a Compose [DrawScope] (used inside the discussion tree canvas). */
internal fun DrawScope.drawAgentBrandMark(
    agentId: String,
    topLeft: Offset,
    sizePx: Float,
    onSurface: Color,
    primaryContainer: Color,
    claudePath: Path,
    codexPath: Path,
    geminiPath: Path,
    antigravityBitmap: ImageBitmap?,
) {
    translate(topLeft.x, topLeft.y) {
        when (canonicalAgentId(agentId)) {
            "claude" -> {
                scale(sizePx / 100f, sizePx / 100f, pivot = Offset.Zero) {
                    drawPath(claudePath, ClaudeClay)
                }
            }
            "codex" -> {
                val factor = sizePx / 411f
                scale(factor, factor, pivot = Offset.Zero) {
                    translate(-100f, -100f) {
                        drawPath(codexPath, onSurface)
                    }
                }
            }
            "antigravity" -> {
                if (antigravityBitmap != null) {
                    val px = sizePx.toInt().coerceAtLeast(1)
                    drawImage(
                        image = antigravityBitmap,
                        dstOffset = IntOffset.Zero,
                        dstSize = IntSize(px, px),
                    )
                } else {
                    drawCircle(Color(0xFF4F8BFF), radius = sizePx * 0.45f, center = Offset(sizePx / 2f, sizePx / 2f))
                }
            }
            "gemini" -> {
                val brush = Brush.linearGradient(
                    colors = listOf(Color(0xFF1C7DF0), Color(0xFFA77CF0)),
                    start = Offset(0f, sizePx),
                    end = Offset(sizePx, 0f),
                )
                scale(sizePx / 24f, sizePx / 24f, pivot = Offset.Zero) {
                    drawPath(geminiPath, brush)
                }
            }
            "opencode" -> {
                val u = sizePx / 24f
                val stroke = Stroke(width = 2.1f * u, cap = StrokeCap.Round, join = StrokeJoin.Round)
                drawRoundRect(
                    color = onSurface,
                    topLeft = Offset(2.5f * u, 2.5f * u),
                    size = Size(19f * u, 19f * u),
                    cornerRadius = CornerRadius(4.5f * u, 4.5f * u),
                    style = stroke,
                )
                val chevron = Path().apply {
                    moveTo(7.5f * u, 9f * u)
                    lineTo(11f * u, 12f * u)
                    lineTo(7.5f * u, 15f * u)
                }
                drawPath(chevron, onSurface, style = stroke)
                drawLine(onSurface, Offset(13f * u, 15f * u), Offset(16.5f * u, 15f * u), strokeWidth = 2.1f * u, cap = StrokeCap.Round)
            }
            "copilot" -> {
                val u = sizePx / 24f
                val stroke = Stroke(width = 2.0f * u, cap = StrokeCap.Round, join = StrokeJoin.Round)
                drawRoundRect(
                    color = onSurface,
                    topLeft = Offset(3f * u, 6.5f * u),
                    size = Size(18f * u, 12f * u),
                    cornerRadius = CornerRadius(5f * u, 5f * u),
                    style = stroke,
                )
                drawLine(onSurface, Offset(12f * u, 3f * u), Offset(12f * u, 6.5f * u), strokeWidth = 2.0f * u, cap = StrokeCap.Round)
                drawCircle(onSurface, radius = 1.6f * u, center = Offset(9f * u, 12.5f * u))
                drawCircle(onSurface, radius = 1.6f * u, center = Offset(15f * u, 12.5f * u))
            }
            else -> {
                drawRoundRect(
                    color = primaryContainer,
                    size = Size(sizePx, sizePx),
                    cornerRadius = CornerRadius(sizePx * 0.28f, sizePx * 0.28f),
                )
            }
        }
    }
}
