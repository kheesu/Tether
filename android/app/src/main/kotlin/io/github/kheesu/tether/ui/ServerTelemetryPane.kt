package io.github.kheesu.tether.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import com.connectrpc.getOrThrow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.channels.consumeEach
import kotlinx.coroutines.launch
import tether.hub.v1.NodeState
import tether.node.v1.DiskUsage
import tether.node.v1.NetInterface
import tether.node.v1.NodeHealth
import tether.node.v1.NodeHealthDetail
import tether.node.v1.ProcessUsage
import tether.node.v1.watchHealthRequest
import io.github.kheesu.tether.net.Hub
import io.github.kheesu.tether.state.AppState
import io.github.kheesu.tether.state.NodeData
import kotlin.math.roundToInt
import io.github.kheesu.tether.tr

private const val MAX_TELEMETRY_POINTS = 150

private val BINARY_UNITS = arrayOf("B", "KiB", "MiB", "GiB", "TiB", "PiB")

/** Telemetry-only IEC binary byte formatter matching Moshi ("562 MiB", "4.3 GiB"). */
internal fun formatTelemetryBytes(bytes: Long): String {
    if (bytes <= 0L) return "0 B"
    var v = bytes.toDouble()
    var unit = 0
    while (v >= 1024.0 && unit < BINARY_UNITS.lastIndex) {
        v /= 1024.0
        unit++
    }
    if (unit == 0) return "$bytes B"
    val num = if (v >= 100.0) {
        v.roundToInt().toString()
    } else {
        val formatted = "%.1f".format(v)
        if (formatted.endsWith(".0")) formatted.dropLast(2) else formatted
    }
    return "$num ${BINARY_UNITS[unit]}"
}

/** Telemetry-only IEC binary rate formatter ("88.2 KiB/s", "112 KiB/s"). */
internal fun formatTelemetryRate(bytesPerSec: Double): String {
    if (!bytesPerSec.isFinite() || bytesPerSec <= 0.0) return "0 B/s"
    var v = bytesPerSec
    var unit = 0
    while (v >= 1024.0 && unit < BINARY_UNITS.lastIndex) {
        v /= 1024.0
        unit++
    }
    if (unit == 0) return "${v.roundToInt()} B/s"
    val num = if (v >= 100.0) {
        v.roundToInt().toString()
    } else {
        val formatted = "%.1f".format(v)
        if (formatted.endsWith(".0")) formatted.dropLast(2) else formatted
    }
    return "$num ${BINARY_UNITS[unit]}/s"
}

/** Compact uptime matching Moshi ("21d 22h 39m"). */
internal fun formatCompactUptime(seconds: Long): String {
    if (seconds <= 0L) return "—"
    val days = seconds / 86400L
    val hours = (seconds % 86400L) / 3600L
    val mins = (seconds % 3600L) / 60L
    return when {
        days > 0L -> "${days}d ${hours}h ${mins}m"
        hours > 0L -> "${hours}h ${mins}m"
        else -> "${maxOf(1L, mins)}m"
    }
}

internal fun telemetryPercent(used: Long, total: Long): Double {
    if (total <= 0L) return 0.0
    return ((used.toDouble() / total.toDouble()) * 100.0).coerceIn(0.0, 100.0)
}

@Composable
fun ServerTelemetryPane(
    hub: Hub,
    state: AppState,
    initialNodeId: String?,
    modifier: Modifier = Modifier,
) {
    val nodes = remember(state.nodes) { state.nodes.entries.toList() }
    if (nodes.isEmpty()) {
        Box(modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            Muted(tr("No machines connected"))
        }
        return
    }

    val startIdx = remember(nodes.size, initialNodeId) {
        val wanted = initialNodeId?.let { target -> nodes.indexOfFirst { it.key == target } } ?: -1
        when {
            wanted >= 0 -> wanted
            else -> nodes.indexOfFirst { it.value.node.state == NodeState.NODE_STATE_ONLINE }.coerceAtLeast(0)
        }
    }
    val pagerState = rememberPagerState(initialPage = startIdx) { nodes.size }
    val chipListState = rememberLazyListState()
    val scope = rememberCoroutineScope()
    val extra = LocalExtra.current

    LaunchedEffect(pagerState.currentPage, nodes.size) {
        if (nodes.size > 1 && pagerState.currentPage in nodes.indices) {
            chipListState.animateScrollToItem(pagerState.currentPage)
        }
    }

    Column(modifier.fillMaxSize()) {
        // Horizontal machine pills synchronized with HorizontalPager (hidden on single-machine setups).
        if (nodes.size > 1) {
            LazyRow(
                state = chipListState,
                contentPadding = PaddingValues(horizontal = 16.dp, vertical = 6.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                modifier = Modifier.fillMaxWidth(),
            ) {
                itemsIndexed(nodes, key = { _, entry -> entry.key }) { idx, (_, data) ->
                    val selected = idx == pagerState.currentPage
                    val dotColor = when (data.node.state) {
                        NodeState.NODE_STATE_ONLINE -> if (data.node.pendingBuild.isBlank()) extra.chartUsage else extra.warning
                        NodeState.NODE_STATE_CONNECTING -> extra.warning
                        else -> MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.4f)
                    }
                    PillChip(
                        label = data.node.title,
                        onClick = { scope.launch { pagerState.animateScrollToPage(idx) } },
                        leading = { Dot(dotColor, 7.dp) },
                        textColor = if (selected) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurface,
                        containerColor = if (selected) MaterialTheme.colorScheme.primaryContainer else extra.raised,
                        borderColor = if (selected) MaterialTheme.colorScheme.primary else extra.ring,
                    )
                }
            }
        }

        HorizontalPager(
            state = pagerState,
            beyondViewportPageCount = 0,
            key = { idx -> nodes[idx].key },
            modifier = Modifier.weight(1f).fillMaxWidth(),
        ) { idx ->
            val entry = nodes[idx]
            ServerNodePage(
                hub = hub,
                nodeId = entry.key,
                data = entry.value,
                active = pagerState.settledPage == idx,
            )
        }
    }
}

@Composable
private fun ServerNodePage(
    hub: Hub,
    nodeId: String,
    data: NodeData,
    active: Boolean,
) {
    val node = data.node
    val online = node.state == NodeState.NODE_STATE_ONLINE
    val connecting = node.state == NodeState.NODE_STATE_CONNECTING
    val lifecycleOwner = LocalLifecycleOwner.current

    var history by remember(nodeId) { mutableStateOf<List<NodeHealth>>(emptyList()) }
    var latest by remember(nodeId) { mutableStateOf<NodeHealth?>(null) }
    var detail by remember(nodeId) { mutableStateOf<NodeHealthDetail?>(null) }
    var streamError by remember(nodeId) { mutableStateOf<String?>(null) }

    // Subscribe to WatchHealth only while this page is visible, online, and lifecycle is STARTED.
    LaunchedEffect(nodeId, online, active) {
        if (!online || !active) return@LaunchedEffect
        lifecycleOwner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            streamError = null
            try {
                val stream = hub.node(nodeId).system.watchHealth()
                stream.sendAndClose(watchHealthRequest { this.detail = true }).getOrThrow()
                stream.responseChannel().consumeEach { res ->
                    if (res.historyList.isNotEmpty()) {
                        history = res.historyList.takeLast(MAX_TELEMETRY_POINTS)
                    } else if (res.hasHealth()) {
                        history = (history + res.health).takeLast(MAX_TELEMETRY_POINTS)
                    }
                    if (res.hasHealth()) latest = res.health
                    if (res.hasDetail()) detail = res.detail
                    streamError = null
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                streamError = reason(e)
            }
        }
    }

    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        if (!online) {
            item(key = "offline") {
                SurfaceGroup {
                    Column(Modifier.padding(18.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            if (connecting) {
                                CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp)
                            } else {
                                Dot(MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.45f), 8.dp)
                            }
                            Text(node.title, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                        }
                        Muted(
                            when {
                                connecting -> "${node.phase.ifBlank { tr("Establishing connection") }}…"
                                node.error.isNotBlank() -> node.error
                                node.hasLastSeenTime() -> tr("Offline · last online {0}", ago(node.lastSeenTime))
                                else -> tr("The node is offline")
                            },
                        )
                        val meta = listOfNotNull(
                            node.transport.takeIf { it.isNotBlank() },
                            node.keyFingerprint.takeIf { it.isNotBlank() },
                        ).joinToString(" · ")
                        if (meta.isNotBlank()) Muted(meta)
                    }
                }
            }
            return@LazyColumn
        }

        val err = streamError
        if (err != null) {
            item(key = "error") {
                SurfaceGroup(color = MaterialTheme.colorScheme.errorContainer) {
                    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(
                            tr("{0} · can't subscribe to the live probe", node.title),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = MaterialTheme.colorScheme.onErrorContainer,
                        )
                        Text(
                            err,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onErrorContainer,
                        )
                        pendingUpdate(node)?.let {
                            Text(it, style = MaterialTheme.typography.bodySmall, color = LocalExtra.current.warning)
                        }
                    }
                }
            }
            return@LazyColumn
        }

        val info = if (node.hasInfo()) node.info else null
        val current = latest ?: info?.takeIf { it.hasHealth() }?.health
        if (current == null || current.memTotalBytes <= 0L) {
            item(key = "loading") {
                Box(Modifier.fillMaxWidth().padding(48.dp), contentAlignment = Alignment.Center) {
                    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Clawd("laptop", unit = ClawdSize.Inline)
                        Muted(tr("Collecting system telemetry from {0}…", node.title))
                    }
                }
            }
            return@LazyColumn
        }

        val isWindows = info?.os == "windows"
        val cpuPct = current.cpuPercent.coerceIn(0.0, 100.0)
        val memPct = telemetryPercent(current.memUsedBytes, current.memTotalBytes)
        val swapPct = telemetryPercent(current.swapUsedBytes, current.swapTotalBytes)
        val cores = info?.cpuCores?.takeIf { it > 0 } ?: current.cpuCorePercentsCount

        val cpuSeries = history.map { it.cpuPercent.coerceIn(0.0, 100.0).toFloat() }
        val memSeries = history.map { telemetryPercent(it.memUsedBytes, it.memTotalBytes).toFloat() }
        val rxSeries = history.map { it.netRxBytesPerSec.coerceAtLeast(0.0).toFloat() }
        val txSeries = history.map { it.netTxBytesPerSec.coerceAtLeast(0.0).toFloat() }
        val netMax = maxOf(1024f, rxSeries.maxOrNull() ?: 0f, txSeries.maxOrNull() ?: 0f)

        // 1. Overview card
        item(key = "overview") {
            SurfaceGroup {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                        Text(
                            text = info?.hostname?.takeIf { it.isNotBlank() } ?: node.title,
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.Bold,
                        )
                        val sub = buildList {
                            val kernel = info?.kernel?.takeIf { it.isNotBlank() }
                                ?: info?.let { "${it.os}/${it.arch}" }
                            if (!kernel.isNullOrBlank()) add(kernel)
                            if (current.uptimeSeconds > 0L) add(tr("Run {0}", formatCompactUptime(current.uptimeSeconds)))
                        }.joinToString(" · ")
                        if (sub.isNotBlank()) Muted(sub)
                        pendingUpdate(node)?.let {
                            Text(it, style = MaterialTheme.typography.labelSmall, color = LocalExtra.current.warning)
                        }
                    }

                    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        OverviewMeterRow(tr("CPU"), cpuPct.roundToInt(), if (cores > 0) tr("{0} cores", cores) else "—")
                        OverviewMeterRow(tr("RAM"), memPct.roundToInt(), formatTelemetryBytes(current.memUsedBytes))
                        if (current.swapTotalBytes > 0L) {
                            OverviewMeterRow(tr("Swap"), swapPct.roundToInt(), formatTelemetryBytes(current.swapUsedBytes))
                        }
                    }

                    Row(
                        Modifier.fillMaxWidth().padding(top = 2.dp),
                        horizontalArrangement = Arrangement.spacedBy(16.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        if (!isWindows) {
                            Text(
                                text = tr("Load %.2f / %.2f / %.2f").format(current.load1M, current.load5M, current.load15M),
                                style = Mono.copy(fontFeatureSettings = "tnum"),
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        if (current.processCount > 0) {
                            Text(
                                text = tr("Processes {0}", current.processCount),
                                style = Mono.copy(fontFeatureSettings = "tnum"),
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                }
            }
        }

        // 2. CPU card
        item(key = "cpu") {
            val extra = LocalExtra.current
            SurfaceGroup {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.Top) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(tr("CPU"), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                            val model = info?.cpuModel?.takeIf { it.isNotBlank() }
                            if (model != null) {
                                Text(
                                    model,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        Text(
                            "%.1f%%".format(cpuPct),
                            style = MaterialTheme.typography.titleSmall.copy(fontFeatureSettings = "tnum"),
                            fontWeight = FontWeight.SemiBold,
                        )
                    }

                    TelemetrySparkCanvas(
                        values = cpuSeries,
                        max = 100f,
                        color = extra.chartUsage,
                        fill = false,
                        height = 72.dp,
                    )

                    if (current.cpuCorePercentsCount > 0) {
                        CoreBarsGrid(current.cpuCorePercentsList)
                    }
                }
            }
        }

        // 3. Memory card
        item(key = "memory") {
            val extra = LocalExtra.current
            SurfaceGroup {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.Top) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(tr("RAM"), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                            Text(
                                "${formatTelemetryBytes(current.memUsedBytes)} / ${formatTelemetryBytes(current.memTotalBytes)}",
                                style = Mono.copy(fontFeatureSettings = "tnum"),
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        Text(
                            "%.1f%%".format(memPct),
                            style = MaterialTheme.typography.titleSmall.copy(fontFeatureSettings = "tnum"),
                            fontWeight = FontWeight.SemiBold,
                        )
                    }

                    TelemetrySparkCanvas(
                        values = memSeries,
                        max = 100f,
                        color = extra.chartUsage,
                        fill = true,
                        height = 72.dp,
                    )

                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        KeyValueRow(tr("Available"), formatTelemetryBytes(current.memAvailableBytes))
                        if (current.memBuffersBytes > 0L) KeyValueRow(tr("Buffers"), formatTelemetryBytes(current.memBuffersBytes))
                        if (current.memCachedBytes > 0L) KeyValueRow(tr("Cache"), formatTelemetryBytes(current.memCachedBytes))
                        if (current.swapTotalBytes > 0L) {
                            KeyValueRow(
                                tr("Swap"),
                                "${formatTelemetryBytes(current.swapUsedBytes)} / ${formatTelemetryBytes(current.swapTotalBytes)}",
                            )
                        }
                    }
                }
            }
        }

        // 4. Network card
        item(key = "network") {
            val extra = LocalExtra.current
            SurfaceGroup {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Text(tr("Network"), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)

                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Dot(extra.chartNetDown, 8.dp)
                            Spacer(Modifier.width(6.dp))
                            Muted(tr("Inbound"), Modifier.weight(1f))
                            Text(
                                formatTelemetryRate(current.netRxBytesPerSec),
                                style = Mono.copy(fontFeatureSettings = "tnum"),
                                fontWeight = FontWeight.Medium,
                            )
                        }
                        TelemetrySparkCanvas(
                            values = rxSeries,
                            max = netMax,
                            color = extra.chartNetDown,
                            fill = false,
                            height = 54.dp,
                        )
                    }

                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Dot(extra.chartNetUp, 8.dp)
                            Spacer(Modifier.width(6.dp))
                            Muted(tr("Outbound"), Modifier.weight(1f))
                            Text(
                                formatTelemetryRate(current.netTxBytesPerSec),
                                style = Mono.copy(fontFeatureSettings = "tnum"),
                                fontWeight = FontWeight.Medium,
                            )
                        }
                        TelemetrySparkCanvas(
                            values = txSeries,
                            max = netMax,
                            color = extra.chartNetUp,
                            fill = false,
                            height = 54.dp,
                        )
                    }

                    val nics = detail?.netInterfacesList.orEmpty()
                    if (nics.isNotEmpty()) {
                        GroupDivider(0.dp)
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            for (nic in nics.take(6)) {
                                NetInterfaceRow(nic)
                            }
                        }
                    }
                }
            }
        }

        // 5. Disks card
        val disks: List<DiskUsage> = detail?.disksList?.takeIf { it.isNotEmpty() } ?: run {
            if (current.diskTotalBytes > 0L) {
                listOf(
                    DiskUsage.newBuilder()
                        .setMount(if (isWindows) tr("Main disk") else "/")
                        .setUsedBytes(current.diskUsedBytes)
                        .setAvailBytes((current.diskTotalBytes - current.diskUsedBytes).coerceAtLeast(0L))
                        .setTotalBytes(current.diskTotalBytes)
                        .build(),
                )
            } else {
                emptyList()
            }
        }
        if (disks.isNotEmpty()) {
            item(key = "disks") {
                SurfaceGroup {
                    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(tr("Disk"), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                        for (d in disks) {
                            val pct = telemetryPercent(d.usedBytes, d.totalBytes).roundToInt()
                            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                                    Text(
                                        d.mount,
                                        Modifier.weight(1f),
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    Text(
                                        tr("{0} free of {1}", formatTelemetryBytes(d.availBytes), formatTelemetryBytes(d.totalBytes)),
                                        style = Mono.copy(fontFeatureSettings = "tnum"),
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                }
                                Row(
                                    Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    TelemetryBar(pct, Modifier.weight(1f))
                                    Text(
                                        "$pct%",
                                        style = Mono.copy(fontFeatureSettings = "tnum"),
                                        textAlign = TextAlign.End,
                                        modifier = Modifier.width(38.dp),
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }

        // 6. Top processes card
        val topCpu = detail?.topCpuList.orEmpty()
        val topMem = detail?.topMemList.orEmpty()
        if (topCpu.isNotEmpty() || topMem.isNotEmpty()) {
            item(key = "processes") {
                SurfaceGroup {
                    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(tr("Top programs"), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                        if (topCpu.isNotEmpty()) {
                            Muted(tr("CPU"))
                            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                for (p in topCpu) {
                                    ProcessUsageRow(p, "%.1f%%".format(p.cpuPercent))
                                }
                            }
                        }
                        if (topMem.isNotEmpty()) {
                            if (topCpu.isNotEmpty()) GroupDivider(0.dp)
                            Muted(tr("RAM"))
                            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                for (p in topMem) {
                                    ProcessUsageRow(p, formatTelemetryBytes(p.rssBytes))
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun usageColorFor(pct: Int): Color {
    val extra = LocalExtra.current
    return when {
        pct >= 90 -> MaterialTheme.colorScheme.error
        pct >= 75 -> extra.warning
        else -> extra.chartUsage
    }
}

@Composable
private fun TelemetryBar(pct: Int, modifier: Modifier = Modifier, height: Dp = 6.dp) {
    val clamped = pct.coerceIn(0, 100)
    val frac = if (clamped == 0) 0f else (clamped / 100f).coerceAtLeast(0.03f)
    Box(
        modifier
            .height(height)
            .clip(CircleShape)
            .background(LocalExtra.current.chip),
    ) {
        if (frac > 0f) {
            Box(
                Modifier
                    .fillMaxWidth(frac)
                    .height(height)
                    .clip(CircleShape)
                    .background(usageColorFor(clamped)),
            )
        }
    }
}

@Composable
private fun OverviewMeterRow(label: String, pct: Int, rightText: String) {
    Row(
        Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Text(
            label,
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.width(48.dp),
        )
        TelemetryBar(pct, Modifier.weight(1f))
        Text(
            "$pct%",
            style = Mono.copy(fontFeatureSettings = "tnum"),
            textAlign = TextAlign.End,
            modifier = Modifier.width(36.dp),
        )
        Text(
            rightText,
            style = Mono.copy(fontFeatureSettings = "tnum"),
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            textAlign = TextAlign.End,
            maxLines = 1,
            modifier = Modifier.width(74.dp),
        )
    }
}

@Composable
private fun KeyValueRow(label: String, value: String) {
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Text(label, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(value, style = Mono.copy(fontFeatureSettings = "tnum"), fontWeight = FontWeight.Medium)
    }
}

@Composable
private fun NetInterfaceRow(nic: NetInterface) {
    val extra = LocalExtra.current
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(
            nic.name,
            Modifier.weight(1f),
            style = Mono,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            "↓ ${formatTelemetryRate(nic.rxBytesPerSec)}",
            style = Mono.copy(fontFeatureSettings = "tnum"),
            color = extra.chartNetDown,
        )
        Text(
            "↑ ${formatTelemetryRate(nic.txBytesPerSec)}",
            style = Mono.copy(fontFeatureSettings = "tnum"),
            color = extra.chartNetUp,
        )
    }
}

@Composable
private fun ProcessUsageRow(p: ProcessUsage, valueText: String) {
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(
            p.name,
            style = MaterialTheme.typography.bodySmall,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f, fill = false),
        )
        if (p.count > 1) {
            Text(
                "×${p.count}",
                style = MaterialTheme.typography.labelSmall.copy(fontFeatureSettings = "tnum"),
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        Spacer(Modifier.weight(1f))
        Text(valueText, style = Mono.copy(fontFeatureSettings = "tnum"), fontWeight = FontWeight.Medium)
    }
}

@Composable
private fun CoreBarsGrid(percents: List<Double>) {
    val extra = LocalExtra.current
    val columns = if (percents.size <= 4) percents.size else 4
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        percents.chunked(columns).forEach { row ->
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                for (pct in row) {
                    val clamped = pct.coerceIn(0.0, 100.0).roundToInt()
                    val frac = if (clamped == 0) 0f else (clamped / 100f).coerceAtLeast(0.08f)
                    Box(
                        Modifier
                            .weight(1f)
                            .height(22.dp)
                            .clip(RoundedCornerShape(6.dp))
                            .background(extra.chip)
                            .border(1.dp, extra.rule, RoundedCornerShape(6.dp)),
                    ) {
                        if (frac > 0f) {
                            Box(
                                Modifier
                                    .align(Alignment.BottomCenter)
                                    .fillMaxWidth()
                                    .height(22.dp * frac)
                                    .background(usageColorFor(clamped).copy(alpha = 0.78f)),
                            )
                        }
                        Text(
                            "$clamped%",
                            style = Mono.copy(fontSize = 10.sp, fontFeatureSettings = "tnum"),
                            color = MaterialTheme.colorScheme.onSurface.copy(alpha = 0.85f),
                            modifier = Modifier.align(Alignment.Center),
                        )
                    }
                }
                repeat(columns - row.size) { Spacer(Modifier.weight(1f)) }
            }
        }
    }
}

@Composable
private fun TelemetrySparkCanvas(
    values: List<Float>,
    max: Float,
    color: Color,
    fill: Boolean,
    height: Dp,
) {
    val ruleColor = LocalExtra.current.rule
    Canvas(Modifier.fillMaxWidth().height(height)) {
        val w = size.width
        val h = size.height
        val padY = 4.dp.toPx()
        val plotH = (h - padY * 2).coerceAtLeast(1f)
        drawLine(ruleColor, Offset(0f, h - 1f), Offset(w, h - 1f), strokeWidth = 1f)
        if (values.isEmpty()) return@Canvas

        val top = max.coerceAtLeast(1e-6f)
        val linePath = Path()
        val areaPath = Path()
        if (values.size == 1) {
            val y = padY + plotH * (1f - (values[0] / top).coerceIn(0f, 1f))
            linePath.moveTo(0f, y)
            linePath.lineTo(w, y)
            areaPath.moveTo(0f, h)
            areaPath.lineTo(0f, y)
            areaPath.lineTo(w, y)
            areaPath.lineTo(w, h)
            areaPath.close()
        } else {
            val step = w / (values.size - 1)
            values.forEachIndexed { i, v ->
                val x = i * step
                val y = padY + plotH * (1f - (v / top).coerceIn(0f, 1f))
                if (i == 0) {
                    linePath.moveTo(x, y)
                    areaPath.moveTo(x, h)
                    areaPath.lineTo(x, y)
                } else {
                    linePath.lineTo(x, y)
                    areaPath.lineTo(x, y)
                }
            }
            areaPath.lineTo(w, h)
            areaPath.close()
        }

        drawPath(
            path = areaPath,
            brush = Brush.verticalGradient(
                colors = listOf(color.copy(alpha = if (fill) 0.34f else 0.16f), color.copy(alpha = 0.02f)),
                startY = 0f,
                endY = h,
            ),
        )
        drawPath(
            path = linePath,
            color = color,
            style = Stroke(width = 2.dp.toPx(), cap = StrokeCap.Round, join = StrokeJoin.Round),
        )
    }
}
