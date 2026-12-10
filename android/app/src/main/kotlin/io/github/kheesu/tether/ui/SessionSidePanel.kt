package io.github.kheesu.tether.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.automirrored.outlined.List
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.outlined.AccountTree
import androidx.compose.material.icons.outlined.Build
import androidx.compose.material.icons.outlined.Cancel
import androidx.compose.material.icons.outlined.Computer
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.DoNotDisturbOn
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Language
import androidx.compose.material.icons.outlined.MyLocation
import androidx.compose.material.icons.outlined.Psychology
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.SmartToy
import androidx.compose.material.icons.outlined.Stop
import androidx.compose.material.icons.outlined.TaskAlt
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import com.connectrpc.getOrThrow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.channels.consumeEach
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import tether.hub.v1.NodeState
import tether.node.v1.ContextUsage
import tether.node.v1.GitStatus
import tether.node.v1.Item
import tether.node.v1.ListeningPort
import tether.node.v1.PromptOption
import tether.node.v1.Session
import tether.node.v1.SessionState
import tether.node.v1.SlashCommand
import tether.node.v1.Task
import tether.node.v1.TaskKind
import tether.node.v1.TaskState
import tether.node.v1.Todo
import tether.node.v1.TodoState
import tether.node.v1.ToolCall
import tether.node.v1.Workspace
import tether.node.v1.getGitStatusRequest
import tether.node.v1.getTaskOutputRequest
import tether.node.v1.killPortRequest
import tether.node.v1.stopTaskRequest
import tether.node.v1.watchPortsRequest
import io.github.kheesu.tether.net.Hub
import io.github.kheesu.tether.state.ContextCategoryRow
import io.github.kheesu.tether.state.ContextColorRole
import io.github.kheesu.tether.state.NodeData
import io.github.kheesu.tether.state.SubagentActivityKind
import io.github.kheesu.tether.state.SubagentVisualState
import io.github.kheesu.tether.state.breakdownContext
import io.github.kheesu.tether.state.clearedThrough
import io.github.kheesu.tether.state.extractPromptFromInput
import io.github.kheesu.tether.state.finishedTasks
import io.github.kheesu.tether.state.formatPercent
import io.github.kheesu.tether.state.formatTaskElapsed
import io.github.kheesu.tether.state.formatTokens
import io.github.kheesu.tether.state.isSubagentItem
import io.github.kheesu.tether.state.liveSubagentActivity
import io.github.kheesu.tether.state.parentDirPath
import io.github.kheesu.tether.state.resolveSubagentResult
import io.github.kheesu.tether.state.resolveSubagentState
import io.github.kheesu.tether.state.runningTasks
import io.github.kheesu.tether.state.stripAnsi
import io.github.kheesu.tether.state.subagentRoleOf
import io.github.kheesu.tether.state.taskEndMs
import io.github.kheesu.tether.state.tildifyPath
import io.github.kheesu.tether.state.timestampMs
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import io.github.kheesu.tether.tr

private const val RECENT_FINISHED_CAP = 20
private const val OUTPUT_POLL_MS = 2_000L

/** Two-level in-panel navigation state machine (no global Nav route pushed). */
sealed interface SidePanelPage {
    data object Overview : SidePanelPage
    data class Detail(val taskName: String? = null, val toolItemId: String? = null) : SidePanelPage
}

private fun readClearedAt(context: Context, key: String): Long =
    context.getSharedPreferences("tether_tasks_cleared", Context.MODE_PRIVATE).getLong(key, 0L)

private fun writeClearedAt(context: Context, key: String, ts: Long) {
    context.getSharedPreferences("tether_tasks_cleared", Context.MODE_PRIVATE)
        .edit()
        .putLong(key, ts)
        .apply()
}

private fun copyToClipboard(context: Context, label: String, text: String) {
    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
    cm.setPrimaryClip(ClipData.newPlainText(label, text))
}

/** Mobile overlay drawer symmetric to [SessionDrawer], with swipe-right-to-close and layered BackHandler. */
@Composable
fun SessionSidePanelOverlay(
    open: Boolean,
    page: SidePanelPage,
    hub: Hub,
    nodeId: String,
    node: NodeData,
    session: Session,
    workspace: Workspace?,
    tasks: List<Task>,
    timelineItems: List<Item>,
    tasksByToolItem: Map<String, Task>,
    childrenByParent: Map<String, List<Item>>,
    commands: List<SlashCommand>,
    showThinking: Boolean,
    onNavigate: (SidePanelPage) -> Unit,
    onDismiss: () -> Unit,
    onOpenFiles: (relPath: String?) -> Unit,
    onOpenDiff: () -> Unit,
    onOpenPreview: (port: Int, title: String) -> Unit,
    onSendCompact: () -> Unit,
    onInspectTool: (ToolCall) -> Unit,
    onOpenSession: (targetNodeId: String, targetSession: String) -> Unit,
    onAnswerPrompt: (Item, PromptOption, List<List<String>>, String) -> Unit,
    onLocateInTimeline: (toolItemId: String) -> Unit,
) {
    val extra = LocalExtra.current
    BackHandler(enabled = open) {
        if (page is SidePanelPage.Detail) onNavigate(SidePanelPage.Overview) else onDismiss()
    }

    AnimatedVisibility(visible = open, enter = fadeIn(tween(200)), exit = fadeOut(tween(180))) {
        Box(
            Modifier
                .fillMaxSize()
                .background(Color.Black.copy(alpha = if (extra.isDark) 0.56f else 0.34f))
                .clickable(plainInteraction(), null, onClick = onDismiss),
        )
    }

    val closeThresholdPx = with(LocalDensity.current) { 72.dp.toPx() }
    BoxWithConstraints(Modifier.fillMaxSize()) {
        val drawerWidth = minOf(maxWidth * 0.90f, 400.dp)
        AnimatedVisibility(
            visible = open,
            modifier = Modifier.align(Alignment.CenterEnd),
            enter = slideInHorizontally(tween(260, easing = EaseSnap)) { it },
            exit = slideOutHorizontally(tween(200, easing = EaseOut)) { it },
        ) {
            var dragSum by remember { mutableFloatStateOf(0f) }
            val shape = RoundedCornerShape(topStart = 28.dp, bottomStart = 28.dp)
            Box(
                Modifier
                    .fillMaxHeight()
                    .width(drawerWidth)
                    .clip(shape)
                    .background(MaterialTheme.colorScheme.background)
                    .border(1.dp, extra.ring, shape)
                    .clickable(plainInteraction(), null) {}
                    .pointerInput(Unit) {
                        detectHorizontalDragGestures(
                            onDragStart = { dragSum = 0f },
                            onHorizontalDrag = { _, delta -> if (delta > 0f) dragSum += delta },
                            onDragEnd = { if (dragSum >= closeThresholdPx) onDismiss() },
                        )
                    }
                    .statusBarsPadding()
                    .navigationBarsPadding(),
            ) {
                SessionSidePanelContent(
                    page = page,
                    hub = hub,
                    nodeId = nodeId,
                    node = node,
                    session = session,
                    workspace = workspace,
                    tasks = tasks,
                    timelineItems = timelineItems,
                    tasksByToolItem = tasksByToolItem,
                    childrenByParent = childrenByParent,
                    commands = commands,
                    showThinking = showThinking,
                    onNavigate = onNavigate,
                    onClose = onDismiss,
                    onOpenFiles = { path ->
                        onDismiss()
                        onOpenFiles(path)
                    },
                    onOpenDiff = {
                        onDismiss()
                        onOpenDiff()
                    },
                    onOpenPreview = { port, title ->
                        onDismiss()
                        onOpenPreview(port, title)
                    },
                    onSendCompact = {
                        onDismiss()
                        onSendCompact()
                    },
                    onInspectTool = onInspectTool,
                    onOpenSession = onOpenSession,
                    onAnswerPrompt = onAnswerPrompt,
                    onLocateInTimeline = { id ->
                        onDismiss()
                        onLocateInTimeline(id)
                    },
                )
            }
        }
    }
}

/** Shared body used by both [SessionSidePanelOverlay] (phone) and the persistent tablet split column. */
@Composable
fun SessionSidePanelContent(
    page: SidePanelPage,
    hub: Hub,
    nodeId: String,
    node: NodeData,
    session: Session,
    workspace: Workspace?,
    tasks: List<Task>,
    timelineItems: List<Item>,
    tasksByToolItem: Map<String, Task>,
    childrenByParent: Map<String, List<Item>>,
    commands: List<SlashCommand>,
    showThinking: Boolean,
    onNavigate: (SidePanelPage) -> Unit,
    onClose: () -> Unit,
    onOpenFiles: (relPath: String?) -> Unit,
    onOpenDiff: () -> Unit,
    onOpenPreview: (port: Int, title: String) -> Unit,
    onSendCompact: () -> Unit,
    onInspectTool: (ToolCall) -> Unit,
    onOpenSession: (targetNodeId: String, targetSession: String) -> Unit,
    onAnswerPrompt: (Item, PromptOption, List<List<String>>, String) -> Unit,
    onLocateInTimeline: (toolItemId: String) -> Unit,
    modifier: Modifier = Modifier,
) {
    Box(modifier.fillMaxSize().background(MaterialTheme.colorScheme.background)) {
        when (page) {
            SidePanelPage.Overview -> SidePanelOverview(
                hub = hub,
                nodeId = nodeId,
                node = node,
                session = session,
                workspace = workspace,
                tasks = tasks,
                timelineItems = timelineItems,
                childrenByParent = childrenByParent,
                commands = commands,
                onClose = onClose,
                onOpenFiles = onOpenFiles,
                onOpenDiff = onOpenDiff,
                onOpenPreview = onOpenPreview,
                onSendCompact = onSendCompact,
                onOpenSession = onOpenSession,
                onOpenTask = { task ->
                    onNavigate(SidePanelPage.Detail(taskName = task.name, toolItemId = task.toolItem.ifBlank { null }))
                },
            )
            is SidePanelPage.Detail -> SidePanelDetail(
                taskName = page.taskName,
                toolItemId = page.toolItemId,
                hub = hub,
                nodeId = nodeId,
                node = node,
                session = session,
                timelineItems = timelineItems,
                tasksByToolItem = tasksByToolItem,
                childrenByParent = childrenByParent,
                showThinking = showThinking,
                onBack = { onNavigate(SidePanelPage.Overview) },
                onClose = onClose,
                onInspectTool = onInspectTool,
                onOpenSession = onOpenSession,
                onAnswerPrompt = onAnswerPrompt,
                onLocateInTimeline = onLocateInTimeline,
            )
        }
    }
}

@Composable
private fun SidePanelOverview(
    hub: Hub,
    nodeId: String,
    node: NodeData,
    session: Session,
    workspace: Workspace?,
    tasks: List<Task>,
    timelineItems: List<Item>,
    childrenByParent: Map<String, List<Item>>,
    commands: List<SlashCommand>,
    onClose: () -> Unit,
    onOpenFiles: (relPath: String?) -> Unit,
    onOpenDiff: () -> Unit,
    onOpenPreview: (port: Int, title: String) -> Unit,
    onSendCompact: () -> Unit,
    onOpenSession: (targetNodeId: String, targetSession: String) -> Unit,
    onOpenTask: (Task) -> Unit,
) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val attempt = rememberAttempt()
    val clearKey = "$nodeId/${session.name}"
    var clearedAt by remember(clearKey) { mutableLongStateOf(readClearedAt(context, clearKey)) }

    var gitStatus by remember(nodeId, session.workspace) { mutableStateOf<GitStatus?>(null) }
    var gitError by remember(nodeId, session.workspace) { mutableStateOf<String?>(null) }
    LaunchedEffect(nodeId, session.workspace) {
        gitStatus = null
        gitError = null
        try {
            gitStatus = hub.node(nodeId).git.getGitStatus(getGitStatusRequest {
                this.workspace = session.workspace
            }).getOrThrow().status
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            gitError = reason(e)
        }
    }

    val online = node.node.state == NodeState.NODE_STATE_ONLINE
    var ports by remember(nodeId) { mutableStateOf<List<ListeningPort>>(emptyList()) }
    var portsLoading by remember(nodeId) { mutableStateOf(true) }
    var portsError by remember(nodeId) { mutableStateOf<String?>(null) }
    var confirmStopPort by remember(nodeId) { mutableStateOf<ListeningPort?>(null) }
    var killingPid by remember(nodeId) { mutableStateOf<Int?>(null) }
    LaunchedEffect(nodeId, online, lifecycleOwner) {
        if (!online) {
            ports = emptyList()
            portsLoading = false
            portsError = tr("Node offline")
            return@LaunchedEffect
        }
        lifecycleOwner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            portsLoading = true
            portsError = null
            try {
                val stream = hub.node(nodeId).ports.watchPorts()
                stream.sendAndClose(watchPortsRequest {}).getOrThrow()
                stream.responseChannel().consumeEach { res ->
                    ports = res.portsList
                    portsLoading = false
                    portsError = null
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                portsLoading = false
                portsError = reason(e)
            }
        }
    }
    val sortedPorts = remember(ports, session.workspace) { sortListeningPorts(ports, session.workspace) }

    val running = remember(tasks) { runningTasks(tasks) }
    val finished = remember(tasks, clearedAt) { finishedTasks(tasks, clearedAt) }
    val latestTodos = remember(timelineItems) {
        timelineItems.lastOrNull { it.bodyCase == Item.BodyCase.TODOS }?.todos?.todosList.orEmpty()
    }

    var runningExpanded by remember { mutableStateOf(true) }
    var finishedExpanded by remember { mutableStateOf(true) }
    var showAllFinished by remember(clearKey) { mutableStateOf(false) }

    var nowMs by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(running.isNotEmpty()) {
        if (running.isEmpty()) return@LaunchedEffect
        while (true) {
            nowMs = System.currentTimeMillis()
            delay(1_000L)
        }
    }

    val itemsById = remember(timelineItems) { timelineItems.associateBy { it.id } }

    Column(Modifier.fillMaxSize()) {
        // Panel header
        Row(
            Modifier
                .fillMaxWidth()
                .padding(start = 16.dp, end = 8.dp, top = 10.dp, bottom = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Icon(
                Icons.AutoMirrored.Outlined.List,
                contentDescription = null,
                modifier = Modifier.size(18.dp),
                tint = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Text(tr("Environment and tasks"), style = MaterialTheme.typography.titleMedium, modifier = Modifier.weight(1f))
            IconButton(onClick = onClose, modifier = Modifier.size(34.dp)) {
                Icon(Icons.Filled.Close, contentDescription = tr("Close panel"), modifier = Modifier.size(18.dp))
            }
        }
        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

        LazyColumn(
            Modifier.weight(1f).fillMaxWidth(),
            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            // 1. Environment
            item(key = "env") {
                EnvironmentPanelSection(
                    node = node,
                    workspace = workspace,
                    worktreeBranch = session.worktreeBranch,
                    gitStatus = gitStatus,
                    gitError = gitError,
                    onOpenFiles = { onOpenFiles(null) },
                    onOpenDiff = onOpenDiff,
                )
            }

            // 1b. Services (dev servers listening on this node)
            item(key = "services") {
                ServicesPanelSection(
                    ports = sortedPorts,
                    loading = portsLoading,
                    error = portsError,
                    currentWorkspace = session.workspace,
                    workspaces = node.workspaces,
                    killingPid = killingPid,
                    onOpen = { p -> onOpenPreview(p.port, p.name) },
                    onRequestStop = { p -> confirmStopPort = p },
                )
            }

            // 2. Context
            if (session.hasContext() && session.context.windowTokens > 0L) {
                item(key = "ctx") {
                    ContextPanelSection(
                        usage = session.context,
                        workspaceRoot = workspace?.path.orEmpty(),
                        canCompact = commands.any { it.name == "compact" },
                        running = session.state == SessionState.SESSION_STATE_RUNNING,
                        onOpenFile = onOpenFiles,
                        onCompact = onSendCompact,
                    )
                }
            }

            // 3. Todos
            if (latestTodos.isNotEmpty()) {
                item(key = "todos") {
                    TodosPanelSection(latestTodos)
                }
            }

            // 3b. Discussion room participants (mapped into the Subagents & Tasks side panel)
            if (isDiscussionSession(session) && session.hasDiscussion() && session.discussion.participantsCount > 0) {
                item(key = "discussion-participants") {
                    DiscussionParticipantsPanelSection(
                        nodeId = nodeId,
                        node = node,
                        session = session,
                        timelineItems = timelineItems,
                        onOpenSession = onOpenSession,
                    )
                }
            }

            // 4. Tasks header
            item(key = "tasks-header") {
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        tr("Background tasks"),
                        style = MaterialTheme.typography.titleSmall,
                        modifier = Modifier.weight(1f),
                    )
                    IconButton(
                        enabled = finished.isNotEmpty(),
                        onClick = {
                            if (finished.isNotEmpty()) {
                                val ts = clearedThrough(finished)
                                clearedAt = ts
                                writeClearedAt(context, clearKey, ts)
                            }
                        },
                        modifier = Modifier.size(32.dp),
                    ) {
                        Icon(
                            Icons.Outlined.DeleteOutline,
                            contentDescription = tr("Clear finished tasks"),
                            modifier = Modifier.size(18.dp),
                            tint = if (finished.isNotEmpty()) MaterialTheme.colorScheme.onSurfaceVariant
                            else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.35f),
                        )
                    }
                }
            }

            if (running.isEmpty() && finished.isEmpty()) {
                item(key = "tasks-empty") {
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .padding(vertical = 28.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Icon(
                            Icons.AutoMirrored.Outlined.List,
                            contentDescription = null,
                            modifier = Modifier.size(26.dp),
                            tint = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.55f),
                        )
                        Muted(tr("Background tasks show up here"))
                    }
                }
            } else {
                if (running.isNotEmpty()) {
                    item(key = "grp-running-hdr") {
                        TaskGroupHeader(tr("In progress"), running.size, runningExpanded) { runningExpanded = !runningExpanded }
                    }
                    if (runningExpanded) {
                        items(running, key = { "run:${it.name}" }) { t ->
                            val parentCall = t.toolItem.takeIf { it.isNotEmpty() }?.let { itemsById[it]?.tool }
                            val children = t.toolItem.takeIf { it.isNotEmpty() }?.let { childrenByParent[it] }.orEmpty()
                            TaskCardRow(
                                task = t,
                                nowMs = nowMs,
                                parentCall = parentCall,
                                children = children,
                                onClick = { onOpenTask(t) },
                            )
                        }
                    }
                }
                if (finished.isNotEmpty()) {
                    val shown = if (showAllFinished) finished else finished.take(RECENT_FINISHED_CAP)
                    item(key = "grp-finished-hdr") {
                        TaskGroupHeader(tr("Done"), finished.size, finishedExpanded) { finishedExpanded = !finishedExpanded }
                    }
                    if (finishedExpanded) {
                        items(shown, key = { "fin:${it.name}" }) { t ->
                            val parentCall = t.toolItem.takeIf { it.isNotEmpty() }?.let { itemsById[it]?.tool }
                            val children = t.toolItem.takeIf { it.isNotEmpty() }?.let { childrenByParent[it] }.orEmpty()
                            TaskCardRow(
                                task = t,
                                nowMs = nowMs,
                                parentCall = parentCall,
                                children = children,
                                onClick = { onOpenTask(t) },
                            )
                        }
                        if (shown.size < finished.size) {
                            item(key = "fin-more") {
                                Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                                    TextButton(onClick = { showAllFinished = true }) {
                                        Text(tr("Show all ({0})", finished.size))
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    confirmStopPort?.let { p ->
        val label = if (p.name.isNotBlank() && portNamed(p)) "${p.name} (${portAddress(p)})" else portAddress(p)
        AlertDialog(
            onDismissRequest = { confirmStopPort = null },
            title = { Text(tr("Stop {0}?", label)) },
            text = {
                val process = p.process.ifBlank { p.pid.toString() }
                Text(
                    if (p.host.isNotEmpty()) tr("Sends a stop signal to process {0} (PID {1}) on {2}.", process, p.pid, p.host)
                    else tr("Sends a stop signal to process {0} (PID {1}).", process, p.pid),
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        confirmStopPort = null
                        killingPid = p.pid
                        attempt(tr("Couldn't stop the service")) {
                            try {
                                hub.node(nodeId).ports.killPort(killPortRequest {
                                    pid = p.pid
                                    if (p.host.isNotEmpty()) this.workspace = p.workspace
                                }).getOrThrow()
                            } finally {
                                killingPid = null
                            }
                        }
                    },
                ) { Text(tr("Stop"), color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton(onClick = { confirmStopPort = null }) { Text(tr("Cancel")) } },
        )
    }
}

internal fun sortListeningPorts(ports: List<ListeningPort>, currentWorkspace: String): List<ListeningPort> =
    ports.sortedWith(
        compareBy<ListeningPort> { if (it.workspace == currentWorkspace) 0 else 1 }
            .thenBy { it.port },
    )

/** Where the server listens: `:port` on the node, `host:port` on a remote workspace's host. */
internal fun portAddress(port: ListeningPort): String =
    if (port.host.isNotEmpty()) "${port.host}:${port.remotePort}" else ":${port.port}"

/** Whether the name says more than the address the server's port was named after. */
internal fun portNamed(port: ListeningPort): Boolean =
    port.name != ":${if (port.host.isNotEmpty()) port.remotePort else port.port}"

internal fun portSecondaryLabel(port: ListeningPort, workspaces: Map<String, Workspace>): String {
    if (port.workspace.isNotEmpty()) {
        workspaces[port.workspace]?.let { return it.title }
    }
    if (port.cwd.isEmpty()) return ""
    val trimmed = port.cwd.trimEnd('/')
    return trimmed.substringAfterLast('/', trimmed)
}

@Composable
private fun ServicesPanelSection(
    ports: List<ListeningPort>,
    loading: Boolean,
    error: String?,
    currentWorkspace: String,
    workspaces: Map<String, Workspace>,
    killingPid: Int?,
    onOpen: (ListeningPort) -> Unit,
    onRequestStop: (ListeningPort) -> Unit,
) {
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(tr("Services"), style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(bottom = 2.dp))
        SurfaceGroup {
            when {
                error != null -> {
                    Text(
                        error,
                        Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 10.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.error,
                    )
                }
                loading -> {
                    Row(
                        Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 1.6.dp)
                        Muted(tr("Scanning for dev servers…"))
                    }
                }
                ports.isEmpty() -> {
                    Muted(
                        tr("No dev servers are listening on this node"),
                        Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 12.dp),
                    )
                }
                else -> {
                    ports.forEachIndexed { idx, p ->
                        if (idx > 0) GroupDivider(12.dp)
                        val isMine = p.workspace.isNotEmpty() && p.workspace == currentWorkspace
                        val showPortSuffix = portNamed(p)
                        val secondary = portSecondaryLabel(p, workspaces)
                        val killing = killingPid == p.pid
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .padding(start = 12.dp, end = 6.dp, top = 8.dp, bottom = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Text(
                                        p.name,
                                        modifier = Modifier.weight(1f, fill = false),
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    if (showPortSuffix) {
                                        Text(
                                            portAddress(p),
                                            style = Mono,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        )
                                    }
                                    if (isMine) {
                                        Text(
                                            tr("Current workspace"),
                                            style = MaterialTheme.typography.labelSmall,
                                            color = MaterialTheme.colorScheme.primary,
                                            modifier = Modifier
                                                .clip(RoundedCornerShape(4.dp))
                                                .background(MaterialTheme.colorScheme.primaryContainer)
                                                .padding(horizontal = 5.dp, vertical = 1.dp),
                                        )
                                    }
                                }
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        p.process.ifBlank { "PID ${p.pid}" },
                                        modifier = Modifier.weight(1f, fill = false),
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    if (secondary.isNotEmpty()) {
                                        Text(
                                            secondary,
                                            style = MaterialTheme.typography.labelSmall,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                            }
                            TextButton(
                                enabled = !killing,
                                onClick = { onOpen(p) },
                                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 0.dp),
                            ) {
                                Icon(Icons.Outlined.Language, null, Modifier.size(14.dp))
                                Spacer(Modifier.width(3.dp))
                                Text(tr("Open"), style = MaterialTheme.typography.labelMedium)
                            }
                            TextButton(
                                enabled = !killing,
                                onClick = { onRequestStop(p) },
                                contentPadding = PaddingValues(horizontal = 6.dp, vertical = 0.dp),
                            ) {
                                if (killing) {
                                    CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp)
                                } else {
                                    Text(tr("Stop"), style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.error)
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
private fun EnvironmentPanelSection(
    node: NodeData,
    workspace: Workspace?,
    worktreeBranch: String,
    gitStatus: GitStatus?,
    gitError: String?,
    onOpenFiles: () -> Unit,
    onOpenDiff: () -> Unit,
) {
    val extra = LocalExtra.current
    val online = node.node.state == NodeState.NODE_STATE_ONLINE
    val homeDir = if (node.node.hasInfo()) node.node.info.homeDir else ""

    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(tr("Environment"), style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(bottom = 2.dp))
        SurfaceGroup {
            // Machine row
            Row(
                Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Icon(Icons.Outlined.Computer, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                Text(
                    node.node.title.ifBlank { node.node.name },
                    Modifier.weight(1f),
                    style = MaterialTheme.typography.bodyMedium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Dot(if (online) extra.success else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.4f), 7.dp)
            }

            // Folder row
            if (workspace != null) {
                GroupDivider(38.dp)
                val parent = tildifyPath(parentDirPath(workspace.path), homeDir)
                val label = if (workspace.title.isNotBlank()) "${workspace.title} · $parent" else tildifyPath(workspace.path, homeDir)
                Row(
                    Modifier
                        .fillMaxWidth()
                        .clickable(onClick = onOpenFiles)
                        .padding(horizontal = 12.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Icon(Icons.Outlined.Folder, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                    Text(
                        label,
                        Modifier.weight(1f),
                        style = MaterialTheme.typography.bodyMedium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Icon(
                        Icons.AutoMirrored.Filled.KeyboardArrowRight,
                        contentDescription = tr("Open file"),
                        modifier = Modifier.size(16.dp),
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }

            // Branch row
            GroupDivider(38.dp)
            val isRepo = gitStatus?.repository == true
            val branchText = when {
                isRepo -> gitStatus!!.branch.ifBlank { tr("Detached at {0}", gitStatus.head) }
                gitStatus != null -> tr("Not in a git repository")
                worktreeBranch.isNotBlank() -> worktreeBranch
                gitError != null -> tr("Couldn't read branches: {0}", gitError)
                else -> tr("Reading branches…")
            }
            Row(
                Modifier
                    .fillMaxWidth()
                    .then(if (isRepo) Modifier.clickable(onClick = onOpenDiff) else Modifier)
                    .padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Icon(Icons.Outlined.AccountTree, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                Text(
                    branchText,
                    Modifier.weight(1f),
                    style = MaterialTheme.typography.bodyMedium,
                    color = if (isRepo || worktreeBranch.isNotBlank()) MaterialTheme.colorScheme.onSurface
                    else MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (isRepo && gitStatus!!.filesCount > 0) {
                    Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                        if (gitStatus.insertions > 0) {
                            Text("+${gitStatus.insertions}", style = MaterialTheme.typography.labelSmall, color = extra.success)
                        }
                        if (gitStatus.deletions > 0) {
                            Text("−${gitStatus.deletions}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.error)
                        }
                    }
                }
                if (isRepo) {
                    Icon(
                        Icons.AutoMirrored.Filled.KeyboardArrowRight,
                        contentDescription = tr("Review changes"),
                        modifier = Modifier.size(16.dp),
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }
    }
}

@Composable
private fun contextRoleColor(role: ContextColorRole): Color {
    val extra = LocalExtra.current
    return when (role) {
        ContextColorRole.MESSAGES -> Color(0xFF338CED)
        ContextColorRole.MCP -> Color(0xFFE76624)
        ContextColorRole.TOOLS -> Color(0xFF00A888)
        ContextColorRole.SYSTEM -> Color(0xFFD28E05)
        ContextColorRole.OTHER -> if (extra.isDark) Color(0xFF959595) else Color(0xFF8E95A2)
        ContextColorRole.BUFFER -> if (extra.isDark) Color(0xFF5E5E5E) else Color(0xFFC4C8D0)
        ContextColorRole.TRACK -> extra.chip
    }
}

@Composable
private fun ContextPanelSection(
    usage: ContextUsage,
    workspaceRoot: String,
    canCompact: Boolean,
    running: Boolean,
    onOpenFile: (relPath: String) -> Unit,
    onCompact: () -> Unit,
) {
    val extra = LocalExtra.current
    val size = usage.windowTokens.toDouble()
    val used = usage.usedTokens
    val parts = remember(usage) { if (usage.categoriesCount > 0) breakdownContext(usage) else null }

    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(tr("Context"), style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(bottom = 2.dp))
        SurfaceGroup {
            Column(
                Modifier.fillMaxWidth().padding(12.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        tr("Used {0}", formatPercent(used / size)),
                        style = MaterialTheme.typography.bodyMedium,
                        fontWeight = FontWeight.SemiBold,
                    )
                    Text(
                        "${formatTokens(used)} / ${formatTokens(usage.windowTokens)}",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }

                // Stacked bar
                val segments = if (parts != null) {
                    (parts.used + parts.buffer).map { it.share to contextRoleColor(it.colorRole) }
                } else {
                    listOf((used / size) to contextRoleColor(ContextColorRole.MESSAGES))
                }
                Row(
                    Modifier
                        .fillMaxWidth()
                        .height(5.dp)
                        .clip(CircleShape)
                        .background(extra.chip),
                    horizontalArrangement = Arrangement.spacedBy(1.dp),
                ) {
                    var sum = 0.0
                    for ((share, color) in segments) {
                        val clamped = share.coerceIn(0.0, (1.0 - sum).coerceAtLeast(0.0))
                        if (clamped > 0.002) {
                            sum += clamped
                            Box(Modifier.fillMaxHeight().weight(clamped.toFloat()).background(color))
                        }
                    }
                    val rem = (1.0 - sum).coerceAtLeast(0.0)
                    if (rem > 0.002) {
                        Spacer(Modifier.weight(rem.toFloat()))
                    }
                }

                if (parts != null) {
                    Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
                        for (row in parts.used) {
                            ContextLegendRow(row)
                        }
                    }
                    val tail = parts.buffer + parts.free
                    if (tail.isNotEmpty()) {
                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
                            for (row in tail) {
                                ContextLegendRow(row)
                            }
                        }
                    }
                    if (parts.counted.isNotEmpty()) {
                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            for (row in parts.counted) {
                                ContextCountedRow(row, workspaceRoot, onOpenFile)
                            }
                        }
                    }
                }

                if (usage.costUsd > 0.0 || canCompact) {
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        if (usage.costUsd > 0.0) {
                            val cost = if (usage.costUsd < 0.01) "$%.3f".format(Locale.US, usage.costUsd)
                            else "$%.2f".format(Locale.US, usage.costUsd)
                            Muted(tr("This session cost {0}", cost))
                        } else {
                            Spacer(Modifier.width(1.dp))
                        }
                        if (canCompact) {
                            OutlinedButton(
                                onClick = onCompact,
                                enabled = !running,
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                modifier = Modifier.height(30.dp),
                            ) {
                                Text(tr("Compact context"), style = MaterialTheme.typography.labelSmall)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ContextLegendRow(row: ContextCategoryRow) {
    Row(
        Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Box(
            Modifier
                .size(10.dp)
                .clip(RoundedCornerShape(2.dp))
                .background(contextRoleColor(row.colorRole)),
        )
        Text(
            row.title,
            Modifier.weight(1f),
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurface.copy(alpha = 0.85f),
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            formatTokens(row.tokens),
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            formatPercent(row.share),
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.width(44.dp),
            textAlign = androidx.compose.ui.text.style.TextAlign.End,
        )
    }
}

@Composable
private fun ContextCountedRow(
    row: ContextCategoryRow,
    workspaceRoot: String,
    onOpenFile: (relPath: String) -> Unit,
) {
    var open by remember(row.id) { mutableStateOf(false) }
    val unfolds = row.files.isNotEmpty()
    Column(Modifier.animateContentSize()) {
        Row(
            Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(6.dp))
                .then(if (unfolds) Modifier.clickable { open = !open } else Modifier)
                .padding(vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Icon(
                if (open) Icons.Filled.KeyboardArrowDown else Icons.AutoMirrored.Filled.KeyboardArrowRight,
                contentDescription = null,
                modifier = Modifier.size(14.dp),
                tint = if (unfolds) MaterialTheme.colorScheme.onSurfaceVariant else Color.Transparent,
            )
            Text(
                row.title,
                Modifier.weight(1f),
                style = MaterialTheme.typography.bodySmall,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Text(
                row.count.toString(),
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        if (open) {
            val rootPrefix = workspaceRoot.trimEnd('/') + "/"
            for (f in row.files) {
                val rel = if (workspaceRoot.isNotBlank() && f.path.startsWith(rootPrefix)) {
                    f.path.removePrefix(rootPrefix)
                } else {
                    null
                }
                val base = f.path.substringAfterLast('/')
                Row(
                    Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(6.dp))
                        .then(if (rel != null) Modifier.clickable { onOpenFile(rel) } else Modifier)
                        .padding(start = 20.dp, end = 4.dp, top = 3.dp, bottom = 3.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Icon(Icons.Outlined.Description, null, Modifier.size(13.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                    Text(
                        base.ifBlank { f.path },
                        Modifier.weight(1f),
                        style = MaterialTheme.typography.labelSmall,
                        color = if (rel != null) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        formatTokens(f.tokens),
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }
    }
}

@Composable
private fun TodosPanelSection(todos: List<Todo>) {
    val done = todos.count { it.state == TodoState.TODO_STATE_COMPLETED }
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(tr("Steps this turn ({0}/{1})", done, todos.size), style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(bottom = 2.dp))
        SurfaceGroup {
            Column(
                Modifier.fillMaxWidth().padding(12.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                for (todo in todos) {
                    Row(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        when (todo.state) {
                            TodoState.TODO_STATE_COMPLETED -> Icon(
                                Icons.Filled.CheckCircle,
                                null,
                                Modifier.size(14.dp),
                                tint = LocalExtra.current.success,
                            )
                            TodoState.TODO_STATE_IN_PROGRESS -> CircularProgressIndicator(
                                Modifier.size(12.dp),
                                strokeWidth = 1.6.dp,
                            )
                            else -> Box(
                                Modifier
                                    .size(12.dp)
                                    .border(1.dp, MaterialTheme.colorScheme.outline, CircleShape),
                            )
                        }
                        Text(todo.text, style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
        }
    }
}

@Composable
private fun TaskGroupHeader(title: String, count: Int, expanded: Boolean, onToggle: () -> Unit) {
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(8.dp))
            .clickable(onClick = onToggle)
            .padding(vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Icon(
            if (expanded) Icons.Filled.KeyboardArrowDown else Icons.AutoMirrored.Filled.KeyboardArrowRight,
            contentDescription = null,
            modifier = Modifier.size(16.dp),
            tint = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            "$title $count",
            style = MaterialTheme.typography.labelLarge,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

@Composable
private fun TaskCardRow(
    task: Task,
    nowMs: Long,
    parentCall: ToolCall?,
    children: List<Item>,
    onClick: () -> Unit,
) {
    val extra = LocalExtra.current
    val running = task.state == TaskState.TASK_STATE_RUNNING
    val startMs = if (task.hasCreateTime()) timestampMs(task.createTime) else 0L
    val elapsed = if (startMs > 0L) {
        formatTaskElapsed(startMs, if (running) nowMs else taskEndMs(task))
    } else {
        ""
    }
    val liveActivity = remember(running, task, parentCall, children) {
        if (running && task.kind == TaskKind.TASK_KIND_AGENT) liveSubagentActivity(children, parentCall, task) else null
    }
    val kindIcon = when (task.kind) {
        TaskKind.TASK_KIND_AGENT -> Icons.Outlined.SmartToy
        TaskKind.TASK_KIND_SHELL -> Icons.Outlined.Terminal
        else -> Icons.Outlined.TaskAlt
    }
    val shape = RoundedCornerShape(10.dp)

    Column(
        Modifier
            .fillMaxWidth()
            .clip(shape)
            .border(1.dp, MaterialTheme.colorScheme.outlineVariant, shape)
            .background(MaterialTheme.colorScheme.surfaceContainer)
            .clickable(onClick = onClick)
            .padding(horizontal = 11.dp, vertical = 9.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Icon(kindIcon, contentDescription = null, modifier = Modifier.size(15.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
            Text(
                task.title.ifBlank { tr("Untitled task") },
                Modifier.weight(1f),
                style = MaterialTheme.typography.bodyMedium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            TaskStateIcon(task.state)
            if (elapsed.isNotEmpty()) {
                Text(elapsed, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        if (liveActivity != null) {
            Text(
                liveActivity.text,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.labelSmall,
                color = extra.shimmerInk,
                modifier = Modifier
                    .padding(start = 23.dp)
                    .shimmer(extra.shimmerInk, extra.shimmerPeak, on = true),
            )
        }
    }
}

@Composable
private fun TaskStateIcon(state: TaskState) {
    val extra = LocalExtra.current
    when (state) {
        TaskState.TASK_STATE_RUNNING -> CircularProgressIndicator(
            Modifier.size(13.dp),
            strokeWidth = 1.6.dp,
            color = MaterialTheme.colorScheme.primary,
        )
        TaskState.TASK_STATE_COMPLETED -> Icon(
            Icons.Filled.CheckCircle,
            contentDescription = tr("Done"),
            modifier = Modifier.size(15.dp),
            tint = extra.success,
        )
        TaskState.TASK_STATE_FAILED -> Icon(
            Icons.Outlined.Cancel,
            contentDescription = tr("Failed"),
            modifier = Modifier.size(15.dp),
            tint = MaterialTheme.colorScheme.error,
        )
        TaskState.TASK_STATE_STOPPED -> Icon(
            Icons.Outlined.DoNotDisturbOn,
            contentDescription = tr("Stopped"),
            modifier = Modifier.size(15.dp),
            tint = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        else -> {}
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun SidePanelDetail(
    taskName: String?,
    toolItemId: String?,
    hub: Hub,
    nodeId: String,
    node: NodeData,
    session: Session,
    timelineItems: List<Item>,
    tasksByToolItem: Map<String, Task>,
    childrenByParent: Map<String, List<Item>>,
    showThinking: Boolean,
    onBack: () -> Unit,
    onClose: () -> Unit,
    onInspectTool: (ToolCall) -> Unit,
    onOpenSession: (targetNodeId: String, targetSession: String) -> Unit,
    onAnswerPrompt: (Item, PromptOption, List<List<String>>, String) -> Unit,
    onLocateInTimeline: (toolItemId: String) -> Unit,
) {
    val context = LocalContext.current
    val extra = LocalExtra.current
    val attempt = rememberAttempt()
    val api = hub.node(nodeId).sessions

    val task = taskName?.let { node.tasks[it] } ?: toolItemId?.let { tasksByToolItem[it] }
    val resolvedToolId = toolItemId ?: task?.toolItem?.ifBlank { null }
    val parentItem = remember(timelineItems, resolvedToolId) {
        resolvedToolId?.let { id -> timelineItems.firstOrNull { it.id == id } }
    }
    val parentCall = parentItem?.takeIf { it.bodyCase == Item.BodyCase.TOOL }?.tool
    val sub = parentCall?.takeIf { it.hasSubagent() }?.subagent
    val children = remember(childrenByParent, resolvedToolId) {
        resolvedToolId?.let { childrenByParent[it] }.orEmpty()
    }
    val childEntries = remember(children) {
        // Group consecutive tool calls inside the subagent trace as well.
        val out = ArrayList<TimelineEntry>(children.size)
        val buf = ArrayList<Item>()
        fun flush() {
            if (buf.isNotEmpty()) {
                out += TimelineEntry.Tools(buf.toList())
                buf.clear()
            }
        }
        for (c in children) {
            if (c.bodyCase == Item.BodyCase.TOOL && !isSubagentItem(c)) {
                buf += c
            } else {
                flush()
                out += TimelineEntry.Single(c)
            }
        }
        flush()
        out
    }

    val isShell = task?.kind == TaskKind.TASK_KIND_SHELL
    val isAgent = task?.kind == TaskKind.TASK_KIND_AGENT || (parentItem != null && isSubagentItem(parentItem))
    val visualState = resolveSubagentState(parentCall, task)
    val running = visualState == SubagentVisualState.RUNNING
    val role = subagentRoleOf(parentCall)
    val title = task?.title.orEmpty()
        .ifBlank { parentCall?.title.orEmpty() }
        .ifBlank { role }
        .ifBlank { if (isShell) tr("Command task") else tr("Subagent") }

    val startMs = when {
        task != null && task.hasCreateTime() -> timestampMs(task.createTime)
        parentItem != null && parentItem.hasCreateTime() -> timestampMs(parentItem.createTime)
        else -> 0L
    }
    var nowMs by remember(taskName, toolItemId) { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(running, startMs) {
        if (!running || startMs <= 0L) return@LaunchedEffect
        while (true) {
            nowMs = System.currentTimeMillis()
            delay(1_000L)
        }
    }
    val elapsed = when {
        startMs <= 0L -> ""
        running -> formatTaskElapsed(startMs, nowMs)
        task != null && task.hasEndTime() -> formatTaskElapsed(startMs, taskEndMs(task))
        else -> ""
    }
    val startText = remember(startMs) {
        if (startMs > 0L) SimpleDateFormat("MM-dd HH:mm:ss", Locale.getDefault()).format(Date(startMs)) else ""
    }

    val childToolCount = children.count { it.bodyCase == Item.BodyCase.TOOL }
    val toolUses = maxOf(task?.toolUses ?: 0, sub?.toolUses ?: 0, childToolCount)
    val tokens = maxOf(task?.tokens ?: 0L, sub?.tokens ?: 0L)
    val model = sub?.model.orEmpty()
    val background = sub?.background == true || task?.background == true
    val subagentId = sub?.subagentId.orEmpty().ifBlank { task?.name?.substringAfterLast("/tasks/").orEmpty() }
    val promptText = remember(sub, parentCall) {
        sub?.prompt.orEmpty().ifBlank { parentCall?.let(::extractPromptFromInput).orEmpty() }
    }
    val liveActivity = remember(children, parentCall, task) {
        if (isAgent) liveSubagentActivity(children, parentCall, task) else null
    }
    val finalResult = remember(children, parentCall, task, running) {
        if (!isShell) resolveSubagentResult(children, parentCall, task, running) else null
    }

    // Shell task output polling (2s while running; stops on error & offers inline retry)
    var shellOutput by remember(task?.name) { mutableStateOf<String?>(null) }
    var shellError by remember(task?.name) { mutableStateOf<String?>(null) }
    var shellRetryNonce by remember(task?.name) { mutableIntStateOf(0) }
    LaunchedEffect(isShell, task?.name, running, shellRetryNonce) {
        if (!isShell) return@LaunchedEffect
        val shellTask = task!!
        while (true) {
            try {
                val res = api.getTaskOutput(getTaskOutputRequest { name = shellTask.name }).getOrThrow()
                shellOutput = stripAnsi(res.text)
                shellError = null
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                shellError = reason(e)
                return@LaunchedEffect
            }
            if (!running) return@LaunchedEffect
            delay(OUTPUT_POLL_MS)
        }
    }

    var promptExpanded by remember(taskName, toolItemId) { mutableStateOf(false) }
    var copiedTag by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(copiedTag) {
        if (copiedTag != null) {
            delay(1_400L)
            copiedTag = null
        }
    }
    var stopping by remember(task?.name) { mutableStateOf(false) }

    val listState = rememberLazyListState()
    var initialScrolled by remember(taskName, toolItemId) { mutableStateOf(false) }
    val atBottom = !listState.canScrollForward
    LaunchedEffect(taskName, toolItemId, children.size, children.lastOrNull(), running) {
        if (children.isEmpty()) return@LaunchedEffect
        if (!initialScrolled || (running && atBottom)) {
            val count = listState.layoutInfo.totalItemsCount.takeIf { it > 0 }
                ?: snapshotFlow { listState.layoutInfo.totalItemsCount }.first { it > 0 }
            listState.scrollToItem(count - 1, Int.MAX_VALUE)
            initialScrolled = true
        }
    }

    val screenHalfDp = (LocalConfiguration.current.screenHeightDp * 0.5f).coerceIn(200f, 440f).dp
    val canLocate = resolvedToolId != null && parentItem != null

    Column(Modifier.fillMaxSize()) {
        // Detail top bar
        Row(
            Modifier
                .fillMaxWidth()
                .padding(horizontal = 6.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            IconButton(onClick = onBack, modifier = Modifier.size(36.dp)) {
                Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = tr("Back to overview"), modifier = Modifier.size(19.dp))
            }
            Text(
                title,
                Modifier.weight(1f),
                style = MaterialTheme.typography.titleSmall,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            IconButton(onClick = onClose, modifier = Modifier.size(36.dp)) {
                Icon(Icons.Filled.Close, contentDescription = tr("Close panel"), modifier = Modifier.size(18.dp))
            }
        }
        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

        LazyColumn(
            Modifier.weight(1f).fillMaxWidth(),
            state = listState,
            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            // 1. Metadata header card
            item(key = "detail-header") {
                SurfaceGroup {
                    Column(
                        Modifier.fillMaxWidth().padding(12.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            DetailChip(
                                label = when {
                                    isAgent -> tr("Subagent")
                                    isShell -> tr("Command")
                                    else -> tr("Tasks")
                                },
                                bg = extra.chip,
                                fg = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                            if (role.isNotBlank()) {
                                DetailChip(role, MaterialTheme.colorScheme.primaryContainer, MaterialTheme.colorScheme.onPrimaryContainer)
                            }
                            val (statusLabel, statusBg, statusFg) = when (visualState) {
                                SubagentVisualState.RUNNING -> Triple(tr("Running"), MaterialTheme.colorScheme.primaryContainer, MaterialTheme.colorScheme.primary)
                                SubagentVisualState.COMPLETED -> Triple(tr("Done"), extra.success.copy(alpha = 0.16f), extra.success)
                                SubagentVisualState.FAILED -> Triple(tr("Failed"), MaterialTheme.colorScheme.error.copy(alpha = 0.16f), MaterialTheme.colorScheme.error)
                                SubagentVisualState.CANCELED -> Triple(tr("Stopped"), extra.chip, MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                            DetailChip(statusLabel, statusBg, statusFg)
                            DetailChip(
                                if (background) tr("Background") else tr("Foreground"),
                                extra.chip,
                                MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }

                        Text(
                            title,
                            style = MaterialTheme.typography.titleMedium,
                            maxLines = 3,
                            overflow = TextOverflow.Ellipsis,
                        )

                        // Key-value metadata
                        val metaPairs = buildList {
                            if (model.isNotBlank()) add(tr("Model") to model)
                            if (startText.isNotEmpty()) add(tr("Started") to startText)
                            if (elapsed.isNotEmpty()) add(tr("Duration") to elapsed)
                            if (tokens > 0L) add("Tokens" to formatTokens(tokens))
                            if (toolUses > 0) add(tr("tool calls") to tr("{0} times", toolUses))
                        }
                        if (metaPairs.isNotEmpty()) {
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                                verticalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                for ((k, v) in metaPairs) {
                                    Column {
                                        Text(k, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                        Text(v, style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.Medium)
                                    }
                                }
                            }
                        }

                        if (subagentId.isNotBlank()) {
                            Row(
                                Modifier
                                    .fillMaxWidth()
                                    .clip(RoundedCornerShape(8.dp))
                                    .background(extra.chip)
                                    .clickable {
                                        copyToClipboard(context, "ID", subagentId)
                                        copiedTag = "id"
                                    }
                                    .padding(horizontal = 8.dp, vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                Text(
                                    "ID: $subagentId",
                                    Modifier.weight(1f),
                                    style = Mono,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Icon(
                                    if (copiedTag == "id") Icons.Filled.Check else Icons.Outlined.ContentCopy,
                                    contentDescription = tr("Copy ID"),
                                    modifier = Modifier.size(14.dp),
                                    tint = if (copiedTag == "id") extra.success else MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }
                    }
                }
            }

            // 2. Prompt section
            if (promptText.isNotBlank()) {
                item(key = "detail-prompt") {
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(
                            Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(tr("Task instructions"), style = MaterialTheme.typography.titleSmall, modifier = Modifier.weight(1f))
                            IconButton(
                                onClick = {
                                    copyToClipboard(context, tr("Task instructions"), promptText)
                                    copiedTag = "prompt"
                                },
                                modifier = Modifier.size(30.dp),
                            ) {
                                Icon(
                                    if (copiedTag == "prompt") Icons.Filled.Check else Icons.Outlined.ContentCopy,
                                    contentDescription = tr("Copy instructions"),
                                    modifier = Modifier.size(15.dp),
                                    tint = if (copiedTag == "prompt") extra.success else MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            TextButton(
                                onClick = { promptExpanded = !promptExpanded },
                                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 0.dp),
                            ) {
                                Text(if (promptExpanded) tr("Collapse") else tr("Expand all"), style = MaterialTheme.typography.labelSmall)
                            }
                        }
                        SurfaceGroup {
                            Box(
                                Modifier
                                    .fillMaxWidth()
                                    .padding(12.dp)
                                    .animateContentSize(),
                            ) {
                                if (promptExpanded) {
                                    StreamingMd(
                                        text = promptText,
                                        streaming = false,
                                        modifier = Modifier.fillMaxWidth(),
                                        hub = hub,
                                        nodeId = nodeId,
                                        workspace = session.workspace,
                                    )
                                } else {
                                    Text(
                                        promptText,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 4,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }
                }
            }

            // 3. Live progress section
            if (running && liveActivity != null) {
                item(key = "detail-progress") {
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(10.dp))
                            .border(1.dp, MaterialTheme.colorScheme.primary.copy(alpha = 0.3f), RoundedCornerShape(10.dp))
                            .background(MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.25f))
                            .padding(horizontal = 12.dp, vertical = 9.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        val icon = when (liveActivity.kind) {
                            SubagentActivityKind.THINKING -> Icons.Outlined.Psychology
                            SubagentActivityKind.TOOL -> Icons.Outlined.Build
                            else -> Icons.Outlined.SmartToy
                        }
                        Icon(icon, null, Modifier.size(15.dp), tint = MaterialTheme.colorScheme.primary)
                        Text(
                            liveActivity.text,
                            Modifier
                                .weight(1f)
                                .shimmer(extra.shimmerInk, extra.shimmerPeak, on = true),
                            style = MaterialTheme.typography.bodySmall,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }

            // 4. Execution trace (agent / subagent)
            if (isAgent) {
                item(key = "detail-trace-hdr") {
                    Text(
                        if (children.isNotEmpty()) tr("Steps ({0})", children.size) else tr("Steps"),
                        style = MaterialTheme.typography.titleSmall,
                    )
                }
                if (childEntries.isNotEmpty()) {
                    items(childEntries, key = { "child:${it.key}" }) { entry ->
                        when (entry) {
                            is TimelineEntry.Tools -> ToolGroupCard(
                                tools = entry.items.map { it.tool },
                                onInspect = onInspectTool,
                            )
                            is TimelineEntry.Single -> TimelineItem(
                                hub = hub,
                                nodeId = nodeId,
                                item = entry.item,
                                workspace = session.workspace,
                                showThinking = showThinking,
                                onOpenSession = onOpenSession,
                                onInspectTool = onInspectTool,
                                onOpenSubagent = { onInspectTool(it.tool) },
                                answer = onAnswerPrompt,
                            )
                        }
                    }
                } else {
                    item(key = "detail-trace-empty") {
                        SurfaceGroup {
                            Row(
                                Modifier.fillMaxWidth().padding(12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                if (running) CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 1.6.dp)
                                Muted(
                                    when {
                                        running -> task?.summary.orEmpty().ifBlank { sub?.progress.orEmpty() }.ifBlank { tr("The subagent is working…") }
                                        else -> tr("No detailed record yet")
                                    },
                                )
                            }
                        }
                    }
                }
            }

            // 5. Final result (non-shell)
            if (!finalResult.isNullOrBlank()) {
                item(key = "detail-result") {
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(
                            Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(tr("Result"), style = MaterialTheme.typography.titleSmall, modifier = Modifier.weight(1f))
                            IconButton(
                                onClick = {
                                    copyToClipboard(context, tr("Result"), finalResult)
                                    copiedTag = "result"
                                },
                                modifier = Modifier.size(30.dp),
                            ) {
                                Icon(
                                    if (copiedTag == "result") Icons.Filled.Check else Icons.Outlined.ContentCopy,
                                    contentDescription = tr("Copy result"),
                                    modifier = Modifier.size(15.dp),
                                    tint = if (copiedTag == "result") extra.success else MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }
                        SurfaceGroup {
                            Box(Modifier.fillMaxWidth().padding(12.dp)) {
                                StreamingMd(
                                    text = finalResult,
                                    streaming = false,
                                    modifier = Modifier.fillMaxWidth(),
                                    hub = hub,
                                    nodeId = nodeId,
                                    workspace = session.workspace,
                                )
                            }
                        }
                    }
                }
            }

            // 6. Shell task output (with 2s polling, ANSI stripping, and inline error/retry)
            if (isShell) {
                item(key = "detail-shell") {
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Row(
                            Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(tr("Command output"), style = MaterialTheme.typography.titleSmall, modifier = Modifier.weight(1f))
                            if (!shellOutput.isNullOrEmpty()) {
                                IconButton(
                                    onClick = {
                                        copyToClipboard(context, tr("Command output"), shellOutput!!)
                                        copiedTag = "output"
                                    },
                                    modifier = Modifier.size(30.dp),
                                ) {
                                    Icon(
                                        if (copiedTag == "output") Icons.Filled.Check else Icons.Outlined.ContentCopy,
                                        contentDescription = tr("Copy output"),
                                        modifier = Modifier.size(15.dp),
                                        tint = if (copiedTag == "output") extra.success else MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                }
                            }
                        }
                        if (shellOutput == null && shellError == null) {
                            Box(Modifier.fillMaxWidth().padding(16.dp), contentAlignment = Alignment.Center) {
                                CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 1.8.dp)
                            }
                        } else if (shellOutput != null) {
                            Box(
                                Modifier
                                    .fillMaxWidth()
                                    .heightIn(min = 64.dp, max = screenHalfDp)
                                    .clip(RoundedCornerShape(10.dp))
                                    .border(1.dp, MaterialTheme.colorScheme.outlineVariant, RoundedCornerShape(10.dp))
                                    .background(MaterialTheme.colorScheme.surfaceContainer)
                                    .verticalScroll(rememberScrollState())
                                    .horizontalScroll(rememberScrollState())
                                    .padding(10.dp),
                            ) {
                                Text(
                                    shellOutput!!.ifEmpty { tr("(no output yet)") },
                                    style = Mono,
                                    color = if (shellOutput!!.isEmpty()) MaterialTheme.colorScheme.onSurfaceVariant
                                    else MaterialTheme.colorScheme.onSurface,
                                )
                            }
                        }
                        if (shellError != null) {
                            Row(
                                Modifier
                                    .fillMaxWidth()
                                    .clip(RoundedCornerShape(8.dp))
                                    .background(MaterialTheme.colorScheme.error.copy(alpha = 0.12f))
                                    .padding(horizontal = 10.dp, vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(
                                    shellError!!,
                                    Modifier.weight(1f),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.error,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                TextButton(
                                    onClick = { shellRetryNonce++ },
                                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 0.dp),
                                ) {
                                    Icon(Icons.Outlined.Refresh, null, Modifier.size(14.dp))
                                    Spacer(Modifier.width(4.dp))
                                    Text(tr("Retry"), style = MaterialTheme.typography.labelSmall)
                                }
                            }
                        }
                    }
                }
            }

            // 7. Actions bar
            if ((running && task != null) || canLocate) {
                item(key = "detail-actions") {
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        if (canLocate) {
                            OutlinedButton(
                                onClick = { onLocateInTimeline(resolvedToolId!!) },
                                modifier = Modifier.weight(1f),
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 8.dp),
                            ) {
                                Icon(Icons.Outlined.MyLocation, null, Modifier.size(15.dp))
                                Spacer(Modifier.width(6.dp))
                                Text(tr("Show in conversation"), maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelMedium)
                            }
                        }
                        if (running && task != null) {
                            OutlinedButton(
                                enabled = !stopping,
                                onClick = {
                                    stopping = true
                                    attempt(tr("Couldn't stop the task")) {
                                        try {
                                            api.stopTask(stopTaskRequest { name = task.name }).getOrThrow()
                                        } finally {
                                            stopping = false
                                        }
                                    }
                                },
                                colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error),
                                modifier = Modifier.weight(1f),
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 8.dp),
                            ) {
                                Icon(Icons.Outlined.Stop, null, Modifier.size(15.dp))
                                Spacer(Modifier.width(6.dp))
                                Text(if (stopping) tr("Stopping…") else tr("Stop this task"), maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelMedium)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun DetailChip(label: String, bg: Color, fg: Color) {
    Text(
        text = label,
        style = MaterialTheme.typography.labelSmall,
        color = fg,
        fontWeight = FontWeight.Medium,
        modifier = Modifier
            .clip(RoundedCornerShape(6.dp))
            .background(bg)
            .padding(horizontal = 7.dp, vertical = 2.dp),
    )
}
