package io.github.kheesu.tether.ui

import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowForward
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.FitScreen
import androidx.compose.material.icons.filled.Remove
import androidx.compose.material.icons.outlined.AccountTree
import androidx.compose.material3.Button
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.graphics.drawscope.withTransform
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.imageResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import tether.node.v1.DiscussionGraph
import tether.node.v1.GraphEdge
import tether.node.v1.GraphNode
import io.github.kheesu.tether.R
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt
import io.github.kheesu.tether.tr

private const val GRAPH_PAD = 24f
private const val GRAPH_MIN_SCALE = 0.25f
private const val GRAPH_MAX_SCALE = 3.0f
private const val GRAPH_INITIAL_MAX_SCALE = 1.15f
private const val GRAPH_NARROW_DP = 640f
private const val GRAPH_NARROW_MIN_INITIAL_SCALE = 0.7f

/**
 * Collapsed discussion tree card reused in both the timeline (per-run tree)
 * and the room setup page (debounced flow preview).
 */
@Composable
fun DiscussionGraphCard(
    graph: DiscussionGraph?,
    nodeId: String? = null,
    onJumpToItem: ((String) -> Unit)? = null,
    onOpenSession: ((targetNodeId: String, targetSession: String) -> Unit)? = null,
    title: String = tr("Discussion tree"),
    note: String? = null,
    buttonLabel: String = tr("View discussion tree"),
    dialogTitle: String = title,
    error: String? = null,
    loading: Boolean = false,
) {
    val extra = LocalExtra.current
    var dialogOpen by remember { mutableStateOf(false) }
    val hasGraph = error == null && graph != null
    val hasActive = hasGraph && graph!!.activeStage in 0 until graph.stagesCount

    Column(
        Modifier
            .fillMaxWidth()
            .clip(CardShape)
            .background(extra.raised.copy(alpha = 0.85f))
            .border(1.dp, extra.ring, CardShape)
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Icon(
                Icons.Outlined.AccountTree,
                contentDescription = null,
                tint = ClaudeClay,
                modifier = Modifier.size(16.dp),
            )
            Column(Modifier.weight(1f)) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        title,
                        style = MaterialTheme.typography.labelLarge,
                        fontWeight = FontWeight.Medium,
                    )
                    if (!note.isNullOrBlank()) {
                        Text(
                            note,
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
                if (hasGraph) {
                    Text(
                        tr("{0} stages · {1} messages", graph!!.stagesCount, graph.entryCount),
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
            if (hasGraph) {
                PillChip(
                    label = buttonLabel,
                    onClick = { dialogOpen = true },
                    textColor = ClaudeClay,
                    containerColor = ClaudeClay.copy(alpha = 0.12f),
                    borderColor = ClaudeClay.copy(alpha = 0.35f),
                )
            }
        }

        if (error != null) {
            Text(
                text = error,
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.error,
            )
        } else if (hasGraph && graph!!.stagesCount > 0) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState()),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                graph.stagesList.forEachIndexed { idx, stage ->
                    if (idx > 0) {
                        Icon(
                            Icons.AutoMirrored.Filled.ArrowForward,
                            contentDescription = null,
                            modifier = Modifier.size(12.dp),
                            tint = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.5f),
                        )
                    }
                    val active = hasActive && idx == graph.activeStage
                    val completed = !hasActive || idx < graph.activeStage
                    Row(
                        Modifier
                            .clip(CircleShape)
                            .background(
                                when {
                                    active -> ClaudeClay.copy(alpha = 0.14f)
                                    completed -> MaterialTheme.colorScheme.surface
                                    else -> MaterialTheme.colorScheme.surface.copy(alpha = 0.55f)
                                },
                            )
                            .border(
                                1.dp,
                                if (active) ClaudeClay.copy(alpha = 0.55f) else extra.ring,
                                CircleShape,
                            )
                            .padding(horizontal = 9.dp, vertical = 3.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(5.dp),
                    ) {
                        if (active) Dot(ClaudeClay, 6.dp)
                        Text(
                            stage,
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                            color = when {
                                active -> ClaudeClay
                                completed -> MaterialTheme.colorScheme.onSurface
                                else -> MaterialTheme.colorScheme.onSurfaceVariant
                            },
                            maxLines = 1,
                        )
                    }
                }
            }
        } else if (loading) {
            Muted(tr("Generating the flow preview…"))
        }
    }

    if (dialogOpen && graph != null) {
        DiscussionGraphDialog(
            graph = graph,
            onDismiss = { dialogOpen = false },
            title = dialogTitle,
            nodeId = nodeId,
            onJumpToItem = onJumpToItem,
            onOpenSession = onOpenSession,
        )
    }
}

private data class GraphNodeColors(
    val fill: Color,
    val stroke: Color,
    val strokeWidthDp: Float,
    val dashed: Boolean,
    val alpha: Float,
    val badgeText: String? = null,
    val badgeFill: Color = Color.Transparent,
    val badgeStroke: Color = Color.Transparent,
    val badgeTextColor: Color = Color.Transparent,
    val pulsing: Boolean = false,
)

@Composable
fun DiscussionGraphDialog(
    graph: DiscussionGraph,
    onDismiss: () -> Unit,
    title: String = tr("Discussion tree"),
    nodeId: String? = null,
    onJumpToItem: ((String) -> Unit)? = null,
    onOpenSession: ((targetNodeId: String, targetSession: String) -> Unit)? = null,
) {
    val extra = LocalExtra.current
    val cs = MaterialTheme.colorScheme
    val density = LocalDensity.current.density
    val textMeasurer = rememberTextMeasurer()

    val claudePath = remember { parseClaudeSparkPath() }
    val codexPath = remember { parseCodexKnotPath() }
    val geminiPath = remember { parseGeminiStarPath() }
    val antigravityBitmap = ImageBitmap.imageResource(R.drawable.ic_agent_antigravity)

    val hasActiveNode = remember(graph.nodesList) { graph.nodesList.any { it.state == "active" } }
    val pulseAlpha = if (hasActiveNode) {
        val transition = rememberInfiniteTransition(label = "graph-active-pulse")
        transition.animateFloat(
            initialValue = 0.25f,
            targetValue = 0.85f,
            animationSpec = infiniteRepeatable(
                animation = tween(900, easing = LinearEasing),
                repeatMode = RepeatMode.Reverse,
            ),
            label = "pulse-alpha",
        ).value
    } else {
        0f
    }

    var canvasSize by remember { mutableStateOf(IntSize.Zero) }
    var scale by remember { mutableFloatStateOf(1f) }
    var offset by remember { mutableStateOf(Offset.Zero) }
    var fitted by remember { mutableStateOf(false) }
    var selectedNodeId by remember { mutableStateOf<String?>(null) }

    fun fitToViewport(vw: Int, vh: Int) {
        if (vw <= 0 || vh <= 0) return
        val contentW = (max(graph.width, 1f) + GRAPH_PAD * 2f) * density
        val contentH = (max(graph.height, 1f) + GRAPH_PAD * 2f) * density
        if (vw / density < GRAPH_NARROW_DP) {
            val nextScale = min(max(vw / contentW, GRAPH_NARROW_MIN_INITIAL_SCALE), GRAPH_INITIAL_MAX_SCALE)
                .coerceIn(GRAPH_MIN_SCALE, GRAPH_MAX_SCALE)
            scale = nextScale
            offset = Offset(GRAPH_PAD * density * nextScale, GRAPH_PAD * density * nextScale)
            return
        }
        val nextScale = min(vw / contentW, GRAPH_INITIAL_MAX_SCALE).coerceIn(GRAPH_MIN_SCALE, GRAPH_MAX_SCALE)
        val tx = if (contentW * nextScale < vw) {
            (vw - contentW * nextScale) / 2f + GRAPH_PAD * density * nextScale
        } else {
            GRAPH_PAD * density * nextScale
        }
        val ty = if (contentH * nextScale < vh) {
            (vh - contentH * nextScale) / 2f + GRAPH_PAD * density * nextScale
        } else {
            GRAPH_PAD * density * nextScale
        }
        scale = nextScale
        offset = Offset(tx, ty)
    }

    LaunchedEffect(canvasSize) {
        if (!fitted && canvasSize.width > 0 && canvasSize.height > 0) {
            fitted = true
            fitToViewport(canvasSize.width, canvasSize.height)
        }
    }

    fun zoomAtCenter(factor: Float) {
        if (canvasSize.width <= 0 || canvasSize.height <= 0) return
        val center = Offset(canvasSize.width / 2f, canvasSize.height / 2f)
        val oldScale = scale
        val newScale = (oldScale * factor).coerceIn(GRAPH_MIN_SCALE, GRAPH_MAX_SCALE)
        val ratio = newScale / oldScale
        offset = center - (center - offset) * ratio
        scale = newScale
    }

    val nodeById = remember(graph.nodesList) { graph.nodesList.associateBy { it.id } }
    val selectedNode = selectedNodeId?.let { nodeById[it] }
    val treeEdges = remember(graph.edgesList) { graph.edgesList.filter { it.kind == "tree" } }
    val crossEdges = remember(graph.edgesList) { graph.edgesList.filter { it.kind != "tree" } }

    val titleStyle = TextStyle(fontSize = 12.sp, fontWeight = FontWeight.Medium, color = cs.onSurface)
    val strongTitleStyle = TextStyle(fontSize = 12.sp, fontWeight = FontWeight.SemiBold, color = cs.onSurface)
    val subStyle = TextStyle(fontSize = 10.5.sp, color = cs.onSurfaceVariant)
    val badgeTextStyle = TextStyle(fontSize = 9.5.sp, fontWeight = FontWeight.SemiBold)
    val edgeLabelStyle = TextStyle(fontSize = 10.sp, color = cs.onSurface)
    val askMarkStyle = TextStyle(fontSize = 11.sp, fontWeight = FontWeight.Bold, color = extra.warning)

    Dialog(
        onDismissRequest = onDismiss,
        properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false),
    ) {
        Column(
            Modifier
                .fillMaxSize()
                .background(cs.background)
                .statusBarsPadding()
                .navigationBarsPadding(),
        ) {
            // Top bar
            Row(
                Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 12.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Icon(
                    Icons.Outlined.AccountTree,
                    contentDescription = null,
                    tint = ClaudeClay,
                    modifier = Modifier.size(18.dp),
                )
                Column(Modifier.weight(1f)) {
                    Text(title, style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                    Text(
                        tr("{0} stages · {1} messages", graph.stagesCount, graph.entryCount),
                        style = MaterialTheme.typography.labelSmall,
                        color = cs.onSurfaceVariant,
                    )
                }
                IconButton(onClick = { zoomAtCenter(1f / 1.25f) }, modifier = Modifier.size(34.dp)) {
                    Icon(Icons.Filled.Remove, contentDescription = tr("Zoom out"), modifier = Modifier.size(18.dp))
                }
                PillChip(
                    label = "${(scale * 100f).roundToInt()}%",
                    onClick = { fitToViewport(canvasSize.width, canvasSize.height) },
                    leading = { Icon(Icons.Filled.FitScreen, null, Modifier.size(14.dp), tint = cs.onSurfaceVariant) },
                    containerColor = extra.raised,
                    borderColor = extra.ring,
                )
                IconButton(onClick = { zoomAtCenter(1.25f) }, modifier = Modifier.size(34.dp)) {
                    Icon(Icons.Filled.Add, contentDescription = tr("Zoom in"), modifier = Modifier.size(18.dp))
                }
                IconButton(onClick = onDismiss, modifier = Modifier.size(34.dp)) {
                    Icon(Icons.Filled.Close, contentDescription = tr("Close"), modifier = Modifier.size(20.dp))
                }
            }

            HorizontalDivider(color = extra.ring)

            // Interactive Canvas
            Box(
                Modifier
                    .weight(1f)
                    .fillMaxWidth()
                    .clipToBounds()
                    .onSizeChanged { canvasSize = it },
            ) {
                Canvas(
                    Modifier
                        .fillMaxSize()
                        .pointerInput(graph) {
                            detectTransformGestures { centroid, pan, zoom, _ ->
                                val oldScale = scale
                                val newScale = (oldScale * zoom).coerceIn(GRAPH_MIN_SCALE, GRAPH_MAX_SCALE)
                                val ratio = newScale / oldScale
                                offset = centroid - (centroid - offset) * ratio + pan
                                scale = newScale
                            }
                        }
                        .pointerInput(graph, density) {
                            detectTapGestures { tap ->
                                val gx = (tap.x - offset.x) / (scale * density)
                                val gy = (tap.y - offset.y) / (scale * density)
                                val hit = graph.nodesList.asReversed().firstOrNull { n ->
                                    gx >= n.x && gx <= n.x + n.w && gy >= n.y && gy <= n.y + n.h
                                }
                                selectedNodeId = hit?.id
                            }
                        },
                ) {
                    val u = density
                    val treeEdgeColor = cs.onSurfaceVariant.copy(alpha = 0.45f)
                    val replyEdgeColor = cs.onSurfaceVariant.copy(alpha = 0.68f)
                    val linkEdgeColor = cs.primary
                    val dashEffect = PathEffect.dashPathEffect(floatArrayOf(5f * u, 4f * u))
                    val groupDash = PathEffect.dashPathEffect(floatArrayOf(4f * u, 3f * u))

                    withTransform({
                        translate(offset.x, offset.y)
                        scale(scale, scale, Offset.Zero)
                    }) {
                        // 1. Parent-child tree edges
                        for (edge in treeEdges) {
                            val from = nodeById[edge.from] ?: continue
                            val to = nodeById[edge.to] ?: continue
                            val x1 = (from.x + from.w) * u
                            val y1 = (from.y + from.h / 2f) * u
                            val x2 = to.x * u
                            val y2 = (to.y + to.h / 2f) * u
                            val midX = (x1 + x2) / 2f
                            val p = Path().apply {
                                moveTo(x1, y1)
                                cubicTo(midX, y1, midX, y2, x2, y2)
                            }
                            drawPath(
                                path = p,
                                color = treeEdgeColor,
                                style = Stroke(width = 1.5f * u, cap = StrokeCap.Round),
                            )
                        }

                        // 2. Nodes
                        for (node in graph.nodesList) {
                            val style = resolveNodeColors(node, cs, extra)
                            val nx = node.x * u
                            val ny = node.y * u
                            val nw = node.w * u
                            val nh = node.h * u
                            val cr = CornerRadius(10f * u, 10f * u)

                            if (style.pulsing) {
                                drawRoundRect(
                                    color = ClaudeClay.copy(alpha = pulseAlpha * 0.55f),
                                    topLeft = Offset(nx - 2f * u, ny - 2f * u),
                                    size = Size(nw + 4f * u, nh + 4f * u),
                                    cornerRadius = CornerRadius(12f * u, 12f * u),
                                    style = Stroke(width = 2.5f * u),
                                )
                            }
                            if (node.id == selectedNodeId) {
                                drawRoundRect(
                                    color = cs.primary,
                                    topLeft = Offset(nx - 3f * u, ny - 3f * u),
                                    size = Size(nw + 6f * u, nh + 6f * u),
                                    cornerRadius = CornerRadius(13f * u, 13f * u),
                                    style = Stroke(width = 2f * u),
                                )
                            }

                            drawRoundRect(
                                color = style.fill.copy(alpha = style.fill.alpha * style.alpha),
                                topLeft = Offset(nx, ny),
                                size = Size(nw, nh),
                                cornerRadius = cr,
                            )
                            drawRoundRect(
                                color = style.stroke.copy(alpha = style.stroke.alpha * style.alpha),
                                topLeft = Offset(nx, ny),
                                size = Size(nw, nh),
                                cornerRadius = cr,
                                style = Stroke(
                                    width = style.strokeWidthDp * u,
                                    pathEffect = if (style.dashed) groupDash else null,
                                ),
                            )

                            clipRect(nx + 2f * u, ny + 2f * u, nx + nw - 2f * u, ny + nh - 2f * u) {
                                val hasAgentIcon = node.kind == "entry" && node.agent.isNotBlank()
                                val isAskUser = node.kind == "ask_user"
                                val hasIcon = hasAgentIcon || isAskUser
                                if (hasAgentIcon) {
                                    drawAgentBrandMark(
                                        agentId = node.agent,
                                        topLeft = Offset(nx + 10f * u, ny + (nh - 16f * u) / 2f),
                                        sizePx = 16f * u,
                                        onSurface = cs.onSurface.copy(alpha = style.alpha),
                                        primaryContainer = cs.primaryContainer.copy(alpha = style.alpha),
                                        claudePath = claudePath,
                                        codexPath = codexPath,
                                        geminiPath = geminiPath,
                                        antigravityBitmap = antigravityBitmap,
                                    )
                                } else if (isAskUser) {
                                    val cx = nx + 18f * u
                                    val cy = ny + nh / 2f
                                    drawCircle(
                                        color = extra.warning.copy(alpha = 0.2f * style.alpha),
                                        radius = 8f * u,
                                        center = Offset(cx, cy),
                                    )
                                    val qLayout = textMeasurer.measure("?", style = askMarkStyle.copy(color = extra.warning.copy(alpha = style.alpha)))
                                    drawText(
                                        qLayout,
                                        topLeft = Offset(cx - qLayout.size.width / 2f, cy - qLayout.size.height / 2f),
                                    )
                                }

                                val textLeft = nx + (if (hasIcon) 32f else 11f) * u
                                val topRightReserve = when {
                                    style.badgeText != null -> 46f * u
                                    style.pulsing -> 18f * u
                                    else -> 10f * u
                                }
                                val titleMaxPx = (nx + nw - textLeft - topRightReserve).toInt().coerceAtLeast(1)
                                val tBase = if (node.kind == "topic" || node.kind == "stage") strongTitleStyle else titleStyle
                                val titleLayout = textMeasurer.measure(
                                    text = node.title,
                                    style = tBase.copy(color = cs.onSurface.copy(alpha = style.alpha)),
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    constraints = Constraints(maxWidth = titleMaxPx),
                                )
                                val hasSub = node.subtitle.isNotBlank()
                                val titleTop = if (hasSub) {
                                    ny + nh * 0.2f
                                } else {
                                    ny + (nh - titleLayout.size.height) / 2f
                                }
                                drawText(titleLayout, topLeft = Offset(textLeft, titleTop))

                                if (hasSub) {
                                    val subMaxPx = (nx + nw - textLeft - 10f * u).toInt().coerceAtLeast(1)
                                    val subLayout = textMeasurer.measure(
                                        text = node.subtitle,
                                        style = subStyle.copy(color = cs.onSurfaceVariant.copy(alpha = style.alpha)),
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        constraints = Constraints(maxWidth = subMaxPx),
                                    )
                                    drawText(subLayout, topLeft = Offset(textLeft, ny + nh * 0.56f))
                                }
                            }

                            // Active pulsing live dot
                            if (style.pulsing) {
                                drawCircle(
                                    color = ClaudeClay.copy(alpha = pulseAlpha),
                                    radius = 3.5f * u,
                                    center = Offset(nx + nw - 10f * u, ny + 10f * u),
                                )
                            }

                            // Winner / failed badge
                            if (style.badgeText != null) {
                                val bw = 34f * u
                                val bh = 15f * u
                                val bx = nx + nw - bw - 6f * u
                                val by = ny + 6f * u
                                drawRoundRect(
                                    color = extra.raised.copy(alpha = style.alpha),
                                    topLeft = Offset(bx, by),
                                    size = Size(bw, bh),
                                    cornerRadius = CornerRadius(bh / 2f, bh / 2f),
                                )
                                drawRoundRect(
                                    color = style.badgeFill.copy(alpha = style.badgeFill.alpha * style.alpha),
                                    topLeft = Offset(bx, by),
                                    size = Size(bw, bh),
                                    cornerRadius = CornerRadius(bh / 2f, bh / 2f),
                                )
                                drawRoundRect(
                                    color = style.badgeStroke.copy(alpha = style.badgeStroke.alpha * style.alpha),
                                    topLeft = Offset(bx, by),
                                    size = Size(bw, bh),
                                    cornerRadius = CornerRadius(bh / 2f, bh / 2f),
                                    style = Stroke(width = 1f * u),
                                )
                                val bl = textMeasurer.measure(
                                    style.badgeText,
                                    style = badgeTextStyle.copy(color = style.badgeTextColor.copy(alpha = style.alpha)),
                                    maxLines = 1,
                                )
                                drawText(
                                    bl,
                                    topLeft = Offset(bx + (bw - bl.size.width) / 2f, by + (bh - bl.size.height) / 2f),
                                )
                            }
                        }

                        // 3. Cross edges (reply / link / advance) arching outside intermediate node boxes
                        for (edge in crossEdges) {
                            val from = nodeById[edge.from] ?: continue
                            val to = nodeById[edge.to] ?: continue
                            val x1 = from.x + from.w
                            val y1 = from.y + from.h / 2f
                            val x2 = to.x + to.w
                            val y2 = to.y + to.h / 2f
                            val yMin = min(y1, y2)
                            val yMax = max(y1, y2)
                            var baseRight = max(x1, x2)
                            for (n in graph.nodesList) {
                                if (n.y + n.h > yMin && n.y < yMax) {
                                    baseRight = max(baseRight, n.x + n.w)
                                }
                            }
                            val dy = abs(y2 - y1)
                            // Stays inside the right margin the node reserves (layout.go: min(160, 48 + 0.14 * span)).
                            val bow = min(140f, 28f + dy * 0.14f)
                            val cx = baseRight + bow

                            val edgeColor = when (edge.kind) {
                                "reply" -> replyEdgeColor
                                "advance" -> ClaudeClay
                                else -> linkEdgeColor
                            }
                            val edgeWidth = when (edge.kind) {
                                "advance" -> 2.2f * u
                                "link" -> 1.6f * u
                                else -> 1.5f * u
                            }
                            val edgePath = Path().apply {
                                moveTo(x1 * u, y1 * u)
                                cubicTo(cx * u, y1 * u, cx * u, y2 * u, x2 * u, y2 * u)
                            }
                            drawPath(
                                path = edgePath,
                                color = edgeColor,
                                style = Stroke(
                                    width = edgeWidth,
                                    cap = StrokeCap.Round,
                                    pathEffect = if (edge.kind == "reply") dashEffect else null,
                                ),
                            )

                            // Left-pointing arrowhead into target node's right edge
                            val arrow = Path().apply {
                                moveTo(x2 * u, y2 * u)
                                lineTo((x2 + 7f) * u, (y2 - 3.5f) * u)
                                lineTo((x2 + 7f) * u, (y2 + 3.5f) * u)
                                close()
                            }
                            drawPath(arrow, color = edgeColor)

                            if (edge.label.isNotBlank()) {
                                val apexX = (0.125f * x1 + 0.75f * cx + 0.125f * x2) * u
                                val apexY = ((y1 + y2) / 2f) * u
                                val labelLayout = textMeasurer.measure(
                                    text = edge.label,
                                    style = edgeLabelStyle,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    constraints = Constraints(maxWidth = (84f * u).toInt().coerceAtLeast(1)),
                                )
                                val lw = labelLayout.size.width + 12f * u
                                val lh = 18f * u
                                drawRoundRect(
                                    color = extra.raised,
                                    topLeft = Offset(apexX - lw / 2f, apexY - lh / 2f),
                                    size = Size(lw, lh),
                                    cornerRadius = CornerRadius(lh / 2f, lh / 2f),
                                )
                                drawRoundRect(
                                    color = edgeColor,
                                    topLeft = Offset(apexX - lw / 2f, apexY - lh / 2f),
                                    size = Size(lw, lh),
                                    cornerRadius = CornerRadius(lh / 2f, lh / 2f),
                                    style = Stroke(width = 1f * u),
                                )
                                drawText(
                                    labelLayout,
                                    topLeft = Offset(
                                        apexX - labelLayout.size.width / 2f,
                                        apexY - labelLayout.size.height / 2f,
                                    ),
                                )
                            }
                        }
                    }
                }
            }

            if (selectedNode != null) {
                HorizontalDivider(color = extra.ring)
                Column(
                    Modifier
                        .fillMaxWidth()
                        .background(extra.raised)
                        .padding(horizontal = 14.dp, vertical = 10.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.Top,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                text = selectedNode.title,
                                style = MaterialTheme.typography.titleSmall,
                                fontWeight = FontWeight.Medium,
                                color = cs.onSurface,
                            )
                            if (selectedNode.subtitle.isNotBlank()) {
                                Text(
                                    text = selectedNode.subtitle,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = cs.onSurfaceVariant,
                                )
                            }
                        }
                        IconButton(onClick = { selectedNodeId = null }, modifier = Modifier.size(28.dp)) {
                            Icon(Icons.Filled.Close, contentDescription = tr("Deselect"), modifier = Modifier.size(16.dp))
                        }
                    }
                    val canJump = selectedNode.itemId.isNotBlank() && onJumpToItem != null
                    val canOpenSession = selectedNode.session.isNotBlank() && onOpenSession != null && nodeId != null
                    if (canJump || canOpenSession) {
                        Row(
                            Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            if (canJump) {
                                Button(
                                    onClick = {
                                        onDismiss()
                                        onJumpToItem!!.invoke(selectedNode.itemId)
                                    },
                                    modifier = Modifier.weight(1f),
                                    shape = CircleShape,
                                ) {
                                    Text(tr("Go to message"))
                                }
                            }
                            if (canOpenSession) {
                                OutlinedButton(
                                    onClick = {
                                        onDismiss()
                                        onOpenSession!!.invoke(nodeId!!, selectedNode.session)
                                    },
                                    modifier = Modifier.weight(1f),
                                    shape = CircleShape,
                                ) {
                                    Text(tr("Open child session"))
                                }
                            }
                        }
                    }
                }
            }

            HorizontalDivider(color = extra.ring)

            // Footer legend
            Row(
                Modifier
                    .fillMaxWidth()
                    .background(extra.raised.copy(alpha = 0.7f))
                    .padding(horizontal = 14.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                LegendItem(ClaudeClay, tr("In progress/highlighted"))
                LegendItem(extra.success, tr("Winner"))
                LegendItem(cs.error, tr("Failed"))
                LegendItem(cs.onSurfaceVariant.copy(alpha = 0.48f), tr("Eliminated"))
            }
        }
    }
}

@Composable
private fun LegendItem(color: Color, label: String) {
    Row(
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Dot(color, 7.dp)
        Text(label, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

private fun resolveNodeColors(
    node: GraphNode,
    cs: androidx.compose.material3.ColorScheme,
    extra: Extra,
): GraphNodeColors {
    var fill = extra.raised
    var stroke = extra.ring
    var strokeWidth = 1.25f
    var dashed = false

    when (node.kind) {
        "topic" -> {
            fill = ClaudeClay.copy(alpha = 0.10f)
            stroke = ClaudeClay.copy(alpha = 0.45f)
            strokeWidth = 1.5f
        }
        "stage" -> {
            fill = cs.surfaceVariant
            stroke = extra.ring
        }
        "group" -> {
            fill = cs.surfaceVariant.copy(alpha = 0.65f)
            stroke = extra.ring
            dashed = true
        }
        "ask_user" -> {
            fill = extra.warning.copy(alpha = 0.12f)
            stroke = extra.warning
            strokeWidth = 1.5f
        }
    }

    var alpha = 1f
    var pulsing = false
    var badgeText: String? = null
    var badgeFill = Color.Transparent
    var badgeStroke = Color.Transparent
    var badgeTextColor = Color.Transparent

    when (node.state) {
        "active" -> {
            stroke = ClaudeClay
            strokeWidth = 2.2f
            dashed = false
            pulsing = true
        }
        "failed" -> {
            fill = cs.error.copy(alpha = 0.12f)
            stroke = cs.error
            strokeWidth = 1.8f
            dashed = false
            badgeText = tr("Failed")
            badgeFill = cs.error.copy(alpha = 0.16f)
            badgeStroke = cs.error.copy(alpha = 0.45f)
            badgeTextColor = cs.error
        }
        "winner" -> {
            fill = extra.success.copy(alpha = 0.14f)
            stroke = extra.success
            strokeWidth = 2.2f
            dashed = false
            badgeText = tr("Winner")
            badgeFill = extra.success.copy(alpha = 0.16f)
            badgeStroke = extra.success.copy(alpha = 0.45f)
            badgeTextColor = extra.success
        }
        "eliminated" -> {
            alpha = 0.48f
        }
        "highlight" -> {
            fill = ClaudeClay.copy(alpha = 0.12f)
            stroke = ClaudeClay
            strokeWidth = 2.2f
            dashed = false
        }
    }

    return GraphNodeColors(
        fill = fill,
        stroke = stroke,
        strokeWidthDp = strokeWidth,
        dashed = dashed,
        alpha = alpha,
        badgeText = badgeText,
        badgeFill = badgeFill,
        badgeStroke = badgeStroke,
        badgeTextColor = badgeTextColor,
        pulsing = pulsing,
    )
}
