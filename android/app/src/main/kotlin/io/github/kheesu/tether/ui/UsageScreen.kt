package io.github.kheesu.tether.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.connectrpc.getOrThrow
import com.google.protobuf.Timestamp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import tether.hub.v1.DailyUsage
import tether.hub.v1.GetUsageSummaryResponse
import tether.hub.v1.NodeState
import tether.hub.v1.UsageBucket
import tether.hub.v1.getUsageSummaryRequest
import tether.node.v1.AgentRateLimits
import tether.node.v1.RateLimitStatus
import tether.node.v1.RateLimitWindow
import tether.node.v1.getRateLimitsRequest
import io.github.kheesu.tether.net.Hub
import io.github.kheesu.tether.state.AppState
import io.github.kheesu.tether.state.NodeData
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlin.math.abs
import kotlin.math.roundToInt
import io.github.kheesu.tether.tr

private enum class UsageRange(val label: String, val durationMs: Long?) {
    DAY(tr("24 hours"), 24L * 3600_000L),
    WEEK(tr("7 days"), 7L * 24L * 3600_000L),
    MONTH(tr("30 days"), 30L * 24L * 3600_000L),
    ALL(tr("All"), null),
}

@Composable
fun UsageScreen(hub: Hub, state: AppState, route: Route.Usage, nav: Nav) {
    var tab by rememberSaveable(route.tab) { mutableStateOf(route.tab) }
    var range by remember { mutableStateOf(UsageRange.WEEK) }
    var summary by remember { mutableStateOf<GetUsageSummaryResponse?>(null) }
    var loading by remember { mutableStateOf(true) }
    var reloadNonce by remember { mutableStateOf(0) }
    var nowMs by remember { mutableStateOf(System.currentTimeMillis()) }
    var refreshingLimits by remember { mutableStateOf(false) }
    val snackbar = LocalSnackbar.current
    val scope = rememberCoroutineScope()
    val rateLimitAccounts = remember(state.nodes, nowMs) { mergeRateLimits(state.nodes, nowMs) }

    LaunchedEffect(tab, range, reloadNonce) {
        if (tab != UsageTab.USAGE) return@LaunchedEffect
        loading = true
        try {
            val sinceTs = range.durationMs?.let { dur ->
                val ms = System.currentTimeMillis() - dur
                Timestamp.newBuilder().setSeconds(ms / 1000L).setNanos(((ms % 1000L) * 1_000_000L).toInt()).build()
            }
            summary = hub.usage.getUsageSummary(getUsageSummaryRequest {
                if (sinceTs != null) since = sinceTs
            }).getOrThrow()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            snackbar.showSnackbar(tr("Couldn't load usage: {0}", reason(e)))
        } finally {
            loading = false
        }
    }

    Column(
        Modifier
            .fillMaxSize()
            .background(MaterialTheme.colorScheme.background)
            .statusBarsPadding()
            .navigationBarsPadding(),
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .padding(horizontal = 14.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            RoundIconBtn(
                icon = Icons.AutoMirrored.Filled.ArrowBack,
                contentDescription = tr("Back"),
                onClick = nav::back,
                size = 40.dp,
            )
            Box(Modifier.weight(1f), contentAlignment = Alignment.Center) {
                SegmentedPill(
                    options = listOf(UsageTab.USAGE to tr("Usage"), UsageTab.SERVERS to tr("Server")),
                    selected = tab,
                    onSelect = { tab = it },
                    modifier = Modifier.width(184.dp),
                    height = 38.dp,
                )
            }
            if (tab == UsageTab.USAGE) {
                RoundIconBtn(
                    icon = Icons.Filled.Refresh,
                    contentDescription = tr("Refresh"),
                    onClick = { reloadNonce++ },
                    size = 40.dp,
                )
            } else {
                Spacer(Modifier.size(40.dp))
            }
        }

        if (tab == UsageTab.SERVERS) {
            ServerTelemetryPane(
                hub = hub,
                state = state,
                initialNodeId = route.initialNodeId,
                modifier = Modifier.weight(1f).fillMaxWidth(),
            )
            return@Column
        }

        LazyColumn(
            Modifier.weight(1f),
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (rateLimitAccounts.isNotEmpty()) {
                item(key = "rate_limits") {
                    RateLimitsSection(
                        accounts = rateLimitAccounts,
                        nowMs = nowMs,
                        refreshing = refreshingLimits,
                        onRefresh = {
                            if (refreshingLimits) return@RateLimitsSection
                            scope.launch {
                                refreshingLimits = true
                                try {
                                    for ((nodeId, nodeData) in state.nodes) {
                                        if (nodeData.node.state != NodeState.NODE_STATE_ONLINE) continue
                                        try {
                                            hub.node(nodeId).usage.getRateLimits(getRateLimitsRequest { refresh = true }).getOrThrow()
                                        } catch (e: CancellationException) {
                                            throw e
                                        } catch (e: Exception) {
                                            snackbar.showSnackbar(tr("Couldn't refresh the quota: {0}", reason(e)))
                                        }
                                    }
                                } finally {
                                    nowMs = System.currentTimeMillis()
                                    refreshingLimits = false
                                }
                            }
                        },
                    )
                }
            }

            item(key = "ranges") {
                SegmentedPill(
                    options = UsageRange.entries.map { it to it.label },
                    selected = range,
                    onSelect = { range = it },
                    modifier = Modifier.fillMaxWidth(),
                    height = 38.dp,
                )
            }

            val data = summary
            if (loading && data == null) {
                item(key = "loading") {
                    Box(Modifier.fillMaxWidth().padding(48.dp), contentAlignment = Alignment.Center) {
                        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            Clawd("laptop", unit = ClawdSize.Inline)
                            Muted(tr("Totaling usage across machines…"))
                        }
                    }
                }
                return@LazyColumn
            }

            if (data != null && data.unavailableNodesCount > 0) {
                item(key = "offline") {
                    SurfaceGroup(color = MaterialTheme.colorScheme.primaryContainer) {
                        Text(
                            tr("Offline nodes not counted yet: {0}", data.unavailableNodesList.joinToString(tr(","))),
                            Modifier.fillMaxWidth().padding(14.dp),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onPrimaryContainer,
                        )
                    }
                }
            }

            if (data != null) {
                item(key = "kpi") {
                    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            UsageKpiCard(tr("Total cost"), formatUsageUsd(data.totalCostUsd), tr("{0} turns in total", data.totalTurns), Modifier.weight(1f))
                            UsageKpiCard(
                                tr("Total tokens"),
                                formatUsageTokens(data.totalInputTokens + data.totalOutputTokens),
                                tr("In {0} · out {1}", formatUsageTokens(data.totalInputTokens), formatUsageTokens(data.totalOutputTokens)),
                                Modifier.weight(1f),
                            )
                        }
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            UsageKpiCard(
                                tr("Cache hits"),
                                "${(data.cacheHitRate * 100.0).roundToInt()}%",
                                tr("Hits {0}", formatUsageTokens(data.totalCacheReadTokens)),
                                Modifier.weight(1f),
                            )
                            UsageKpiCard(
                                tr("Average speed"),
                                if (data.avgTokensPerSec > 0) "%.1f tok/s".format(data.avgTokensPerSec) else "—",
                                tr("Output-only throughput"),
                                Modifier.weight(1f),
                            )
                        }
                    }
                }

                if (data.byDayList.isNotEmpty()) {
                    item(key = "days") {
                        UsageDailyCard(data.byDayList, data.totalCostUsd > 0)
                    }
                }

                item(key = "agents") {
                    UsageSectionCard(tr("Share by agent")) {
                        if (data.byAgentList.isEmpty()) {
                            Muted(tr("No usage in the selected range"))
                        } else {
                            val maxVal = data.byAgentList.maxOf {
                                if (data.totalCostUsd > 0) it.costUsd else (it.inputTokens + it.outputTokens).toDouble()
                            }.coerceAtLeast(0.0001)
                            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                                for (b in data.byAgentList) {
                                    val basis = if (data.totalCostUsd > 0) b.costUsd else (b.inputTokens + b.outputTokens).toDouble()
                                    val frac = (basis / maxVal).toFloat().coerceIn(0.04f, 1f)
                                    val tint = agentBrandTint(b.key)
                                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                            AgentBrandIcon(b.key, size = 19.dp)
                                            Text(
                                                agentProductName(b.key, b.label),
                                                Modifier.weight(1f),
                                                style = MaterialTheme.typography.bodyMedium,
                                                fontWeight = FontWeight.Medium,
                                            )
                                            Muted(tr("{0} turns · {1}", b.turns, formatUsageTokens(b.inputTokens + b.outputTokens)))
                                            Text(formatUsageUsd(b.costUsd), style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.SemiBold)
                                        }
                                        LinearProgressIndicator(
                                            progress = { frac },
                                            color = tint,
                                            trackColor = LocalExtra.current.chip,
                                            modifier = Modifier.fillMaxWidth().height(6.dp).clip(CircleShape),
                                        )
                                    }
                                }
                            }
                        }
                    }
                }

                if (data.byModelList.isNotEmpty()) {
                    item(key = "models") {
                        UsageBucketCard(tr("By model"), data.byModelList)
                    }
                }

                if (data.byNodeList.isNotEmpty()) {
                    item(key = "nodes") {
                        UsageBucketCard(tr("By machine node"), data.byNodeList)
                    }
                }
            }
        }
    }
}

@Composable
private fun UsageKpiCard(title: String, value: String, subtitle: String, modifier: Modifier = Modifier) {
    Column(
        modifier
            .raisedSurface(CardShape, lift = 3.dp)
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(3.dp),
    ) {
        Muted(title)
        Text(value, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
        Text(
            subtitle,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

@Composable
private fun UsageSectionCard(title: String, content: @Composable () -> Unit) {
    SurfaceGroup {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(title, style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
            content()
        }
    }
}

@Composable
private fun UsageDailyCard(days: List<DailyUsage>, byCost: Boolean) {
    UsageSectionCard(tr("Daily trend")) {
        val recent = days.takeLast(14)
        val maxVal = recent.maxOf {
            if (byCost) it.costUsd else (it.inputTokens + it.outputTokens).toDouble()
        }.coerceAtLeast(0.0001)
        Column(verticalArrangement = Arrangement.spacedBy(9.dp)) {
            for (d in recent.asReversed()) {
                val basis = if (byCost) d.costUsd else (d.inputTokens + d.outputTokens).toDouble()
                val frac = (basis / maxVal).toFloat().coerceIn(0.04f, 1f)
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(d.date.removePrefix(d.date.substringBefore('-') + "-"), style = MaterialTheme.typography.labelMedium, fontWeight = FontWeight.Medium)
                        Muted(tr("{0} turns · {1}", d.turns, formatUsageTokens(d.inputTokens + d.outputTokens)), Modifier.weight(1f))
                        Text(formatUsageUsd(d.costUsd), style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.Medium)
                    }
                    LinearProgressIndicator(
                        progress = { frac },
                        trackColor = LocalExtra.current.chip,
                        modifier = Modifier.fillMaxWidth().height(5.dp).clip(RoundedCornerShape(3.dp)),
                    )
                }
            }
        }
    }
}

@Composable
private fun UsageBucketCard(title: String, buckets: List<UsageBucket>) {
    UsageSectionCard(title) {
        Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
            for (b in buckets) {
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(b.label, Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodySmall)
                    Muted(tr("{0} turns · {1}", b.turns, formatUsageTokens(b.inputTokens + b.outputTokens)))
                    Text(formatUsageUsd(b.costUsd), style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.SemiBold)
                }
            }
        }
    }
}

private fun formatUsageTokens(n: Long): String = when {
    n >= 1_000_000L -> "%.2fM".format(n / 1_000_000.0)
    n >= 1_000L -> "%.1fk".format(n / 1_000.0)
    else -> n.toString()
}

private fun formatUsageUsd(v: Double): String = when {
    v <= 0.0 -> "$0.00"
    v < 0.01 -> "$%.4f".format(v)
    else -> "$%.2f".format(v)
}

private const val RATE_LIMIT_STALE_MS = 72L * 3600_000L

private data class RateLimitAccount(
    val key: String,
    val nodeId: String,
    val nodeTitle: String,
    val limits: AgentRateLimits,
    val updatedAtMs: Long,
)

private fun rateLimitAgentRank(agent: String): Int = when (agent) {
    "claude" -> 0
    "codex" -> 1
    "antigravity" -> 2
    else -> 99
}

internal fun timestampToMs(ts: Timestamp): Long = ts.seconds * 1000L + ts.nanos / 1_000_000L

private fun mergeRateLimits(nodes: Map<String, NodeData>, nowMs: Long): List<RateLimitAccount> {
    val merged = LinkedHashMap<String, RateLimitAccount>()
    for ((nodeId, data) in nodes) {
        val nodeTitle = data.node.title.ifEmpty { nodeId }
        for (limits in data.rateLimits.values) {
            val updatedAtMs = if (limits.hasUpdateTime()) timestampToMs(limits.updateTime) else 0L
            if (updatedAtMs > 0L && nowMs - updatedAtMs > RATE_LIMIT_STALE_MS) continue
            val key = if (limits.accountKey.isNotEmpty()) "${limits.agent}\u0000${limits.accountKey}" else "${limits.agent}\u0000node:$nodeId"
            val prev = merged[key]
            if (prev == null || updatedAtMs > prev.updatedAtMs) {
                merged[key] = RateLimitAccount(key, nodeId, nodeTitle, limits, updatedAtMs)
            }
        }
    }
    return merged.values.sortedWith(
        compareBy<RateLimitAccount>(
            { rateLimitAgentRank(it.limits.agent) },
            { it.limits.agent },
            { it.limits.accountLabel.ifEmpty { it.limits.plan } },
            { it.key },
        ),
    )
}

@Composable
private fun RateLimitsSection(
    accounts: List<RateLimitAccount>,
    nowMs: Long,
    refreshing: Boolean,
    onRefresh: () -> Unit,
) {
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(tr("Account quota"), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
            RoundIconBtn(
                icon = Icons.Filled.Refresh,
                contentDescription = tr("Refresh quota"),
                onClick = onRefresh,
                enabled = !refreshing,
                size = 32.dp,
            )
        }
        for (account in accounts) {
            RateLimitAccountCard(account, nowMs)
        }
    }
}

@Composable
private fun RateLimitAccountCard(account: RateLimitAccount, nowMs: Long) {
    val limits = account.limits
    val extra = LocalExtra.current
    val title = limits.accountLabel.ifEmpty { agentShortName(limits.agent) }
    val showCredits = limits.hasCredits() && (limits.credits.hasCredits || limits.credits.unlimited)

    SurfaceGroup {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                AgentBrandIcon(limits.agent, size = 18.dp)
                Column(Modifier.weight(1f)) {
                    Text(
                        title,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.bodyMedium,
                        fontWeight = FontWeight.Medium,
                    )
                    Muted("${agentShortName(limits.agent)} · ${account.nodeTitle}")
                }
                if (limits.hasUpdateTime()) {
                    Muted(ago(limits.updateTime, nowMs))
                }
            }

            if (limits.status == RateLimitStatus.RATE_LIMIT_STATUS_ERROR) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(8.dp))
                        .background(extra.warning.copy(alpha = 0.14f))
                        .padding(horizontal = 10.dp, vertical = 6.dp),
                    verticalAlignment = Alignment.Top,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Icon(
                        imageVector = Icons.Outlined.WarningAmber,
                        contentDescription = null,
                        tint = extra.warning,
                        modifier = Modifier.padding(top = 1.dp).size(14.dp),
                    )
                    Text(
                        limits.error.ifEmpty { tr("Couldn't get the quota") },
                        style = MaterialTheme.typography.labelSmall,
                        color = extra.warning,
                    )
                }
            }

            if (limits.status == RateLimitStatus.RATE_LIMIT_STATUS_USAGE_BILLED) {
                Muted(tr("Pay as you go"))
            }

            if (limits.windowsList.isNotEmpty()) {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (win in limits.windowsList) {
                        val pct = win.usedPercent.coerceIn(0.0, 100.0)
                        val warn = pct >= 80.0
                        val reset = if (win.hasResetTime()) formatResetsIn(win.resetTime, nowMs) else ""
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Row(
                                Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(
                                    formatWindowLabel(win),
                                    Modifier.weight(1f),
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                                Text(
                                    "${pct.roundToInt()}%",
                                    style = MaterialTheme.typography.bodySmall,
                                    fontWeight = FontWeight.SemiBold,
                                    color = if (warn) extra.warning else MaterialTheme.colorScheme.onSurface,
                                )
                                if (reset.isNotEmpty()) {
                                    Muted(reset)
                                }
                            }
                            PaceBar(win, nowMs)
                        }
                    }
                }
            }

            if (showCredits) {
                HorizontalDivider(color = extra.rule)
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Muted(tr("Extra usage"))
                    Text(
                        if (limits.credits.unlimited) tr("Unlimited") else limits.credits.balance.ifEmpty { tr("Available") },
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.Medium,
                    )
                }
            }
        }
    }
}

@Composable
private fun PaceBar(window: RateLimitWindow, nowMs: Long) {
    val used = window.usedPercent.coerceIn(0.0, 100.0).toFloat()
    val expected = if (window.windowMinutes > 0 && window.hasResetTime()) {
        val windowMs = window.windowMinutes * 60_000L
        val remainingMs = timestampToMs(window.resetTime) - nowMs
        ((windowMs - remainingMs).coerceIn(0L, windowMs).toFloat() / windowMs.toFloat()) * 100f
    } else {
        null
    }
    val onSurface = MaterialTheme.colorScheme.onSurface
    val fillColor = if (used >= 80f) LocalExtra.current.warning else onSurface.copy(alpha = 0.60f)
    val leftTrack = onSurface.copy(alpha = 0.10f)
    val rightTrack = onSurface.copy(alpha = 0.03f)

    Canvas(Modifier.fillMaxWidth().height(5.dp).clip(CircleShape)) {
        val w = size.width
        val h = size.height
        if (expected == null || expected <= 0f || expected >= 100f) {
            drawRect(leftTrack, size = Size(w, h))
            if (used > 0f) drawRect(fillColor, size = Size(w * (used / 100f), h))
            return@Canvas
        }
        val gap = 2.dp.toPx()
        val usable = (w - gap).coerceAtLeast(0f)
        val leftW = usable * (expected / 100f)
        val rightW = usable - leftW
        val rightX = leftW + gap
        drawRect(leftTrack, topLeft = Offset.Zero, size = Size(leftW, h))
        drawRect(rightTrack, topLeft = Offset(rightX, 0f), size = Size(rightW, h))
        val leftFill = (used / expected).coerceIn(0f, 1f) * leftW
        if (leftFill > 0f) drawRect(fillColor, topLeft = Offset.Zero, size = Size(leftFill, h))
        if (used > expected) {
            val rightFill = ((used - expected) / (100f - expected)).coerceIn(0f, 1f) * rightW
            if (rightFill > 0f) drawRect(fillColor, topLeft = Offset(rightX, 0f), size = Size(rightFill, h))
        }
    }
}

internal fun formatResetsIn(resetTime: Timestamp, nowMs: Long): String {
    val resetMs = timestampToMs(resetTime)
    val diffMs = resetMs - nowMs
    if (diffMs <= 0L) {
        return SimpleDateFormat("HH:mm", Locale.getDefault()).format(Date(resetMs))
    }
    val totalMins = (diffMs / 60_000L).coerceAtLeast(1L)
    val days = totalMins / 1440L
    val hours = (totalMins % 1440L) / 60L
    val mins = totalMins % 60L
    return when {
        days >= 1L -> if (hours > 0L) "${days}d ${hours}h" else "${days}d"
        hours >= 1L -> if (mins > 0L) "${hours}h ${mins}m" else "${hours}h"
        else -> "${mins}m"
    }
}

private fun formatWindowDuration(mins: Int): String = when {
    mins <= 0 -> ""
    abs(mins - 300) <= 1 -> tr("5 hours")
    abs(mins - 10080) <= 1 -> tr("Weekly")
    mins >= 1440 && mins % 1440 == 0 -> if (mins == 1440) tr("Daily") else tr("{0} days", mins / 1440)
    mins >= 60 && mins % 60 == 0 -> tr("{0} hours", mins / 60)
    else -> tr("{0} minutes", mins)
}

private fun formatWindowLabel(window: RateLimitWindow): String {
    val duration = formatWindowDuration(window.windowMinutes)
    return when {
        window.name.isNotEmpty() && duration.isNotEmpty() -> "${window.name} · $duration"
        window.name.isNotEmpty() -> window.name
        duration.isNotEmpty() -> duration
        else -> window.id
    }
}
