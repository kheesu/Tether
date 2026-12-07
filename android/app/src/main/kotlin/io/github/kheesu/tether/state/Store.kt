package io.github.kheesu.tether.state

import com.connectrpc.Code
import com.connectrpc.ConnectException
import com.connectrpc.getOrThrow
import com.google.protobuf.ByteString
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.channels.BufferOverflow
import kotlinx.coroutines.channels.consumeEach
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import tether.hub.v1.Cursor
import tether.hub.v1.Event as HubEvent
import tether.hub.v1.Node
import tether.hub.v1.NodeEnrollment
import tether.hub.v1.NodeState
import tether.hub.v1.Pairing
import tether.hub.v1.copy
import tether.hub.v1.cursor
import tether.hub.v1.listEntriesRequest
import tether.hub.v1.listNodeEnrollmentsRequest
import tether.hub.v1.listNodesRequest
import tether.hub.v1.listPairingsRequest
import tether.hub.v1.watchRequest
import tether.node.v1.Agent
import tether.node.v1.AgentRateLimits
import tether.node.v1.Event as NodeEvent
import tether.node.v1.Session
import tether.node.v1.Task
import tether.node.v1.Workspace
import tether.node.v1.getKnowledgeRequest
import tether.node.v1.getRateLimitsRequest
import tether.node.v1.getSessionViewRequest
import tether.node.v1.listAgentsRequest
import tether.node.v1.listSessionsRequest
import tether.node.v1.listTasksRequest
import tether.node.v1.listWorkspacesRequest
import io.github.kheesu.tether.net.EntryMismatch
import io.github.kheesu.tether.net.EntryRef
import io.github.kheesu.tether.net.Hub

/** What the app knows about one node, all derived from the hub's API and event stream. */
data class NodeData(
    val node: Node,
    val agents: List<Agent> = emptyList(),
    val workspaces: Map<String, Workspace> = emptyMap(),
    val sessions: Map<String, Session> = emptyMap(),
    /** Tasks of every session, by Task.name. */
    val tasks: Map<String, Task> = emptyMap(),
    /** Latest account rate limits reported by each agent on this node, by agent id. */
    val rateLimits: Map<String, AgentRateLimits> = emptyMap(),
    /** How often the node has said hello: a screen loads its timeline again after one, if missing. */
    val hellos: Int = 0,
)

enum class Stream { CONNECTING, LIVE, RECONNECTING }

data class AppState(
    val stream: Stream = Stream.CONNECTING,
    /** By node id, the last segment of the node's name, in the hub's order. */
    val nodes: Map<String, NodeData> = emptyMap(),
    /** Timelines of opened sessions, by timelineKey. */
    val timelines: Map<String, Timeline> = emptyMap(),
    /** Pending web preview annotations waiting to be sent, by timelineKey. */
    val webAnnotations: Map<String, List<WebAnnotation>> = emptyMap(),
    /** Cached workspace knowledge (notes, project todos, plans), by workspaceKey. */
    val knowledge: Map<String, WorkspaceKnowledge> = emptyMap(),
    /** Devices waiting for the owner to let them in. */
    val pairings: List<Pairing> = emptyList(),
    /** Reverse nodes waiting for the owner to approve enrollment. */
    val nodeEnrollments: List<NodeEnrollment> = emptyList(),
)

fun nodeIdOf(nodeName: String) = nodeName.removePrefix("nodes/")

fun timelineKey(nodeId: String, sessionName: String) = "$nodeId/$sessionName"

/**
 * Keeps an AppState in step with the hub: one Watch stream for every node,
 * resumed after a reconnect, through the same entry or another, from where
 * the state stands in the entry's events and in each node's, reloading
 * whatever the entry or a node says it could not replay.
 */
class Store(private val hub: Hub) {
    private val _state = MutableStateFlow(AppState())
    val state: StateFlow<AppState> = _state.asStateFlow()

    private val _entrySwitched = MutableSharedFlow<EntryRef>(extraBufferCapacity = 1, onBufferOverflow = BufferOverflow.DROP_OLDEST)
    /** Emits the new entry when Watch connects to a different entry than the last one it connected to. */
    val entrySwitched: SharedFlow<EntryRef> = _entrySwitched.asSharedFlow()

    /** Key of the entry Watch last connected to; null before the first hello. */
    private var connectedEntry: ByteString? = null

    /** Where the state stands in the entry's own events. Like the state, it goes with the Store, made for one sign-in. */
    private var entryCursor: Cursor? = null

    /** Where the state stands in each node's events, by node name. */
    private val nodeCursors = mutableMapOf<String, Cursor>()

    /**
     * Syncs until cancelled, through the entry in use, switching to the next
     * entry as Failover.next says: the state and the cursors stay, only where
     * the requests go changes. Returns once every entry it reaches refuses
     * the ticket.
     */
    suspend fun sync(refused: () -> Unit) {
        var backoff = MIN_BACKOFF_MS
        var failover = Failover()
        while (true) {
            try {
                hub.race()
                val stream = hub.events.watch()
                stream.sendAndClose(watchRequest {
                    entryCursor?.let { entry = it }
                    nodes.putAll(nodeCursors)
                }).getOrThrow()
                // consumeEach cancels the channel however this ends, which closes the
                // call: one left open keeps its place among OkHttp's five per host.
                stream.responseChannel().consumeEach { res ->
                    apply(res.event)
                    backoff = MIN_BACKOFF_MS
                    failover = Failover()
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                val inUse = hub.entries.current
                when (val next = failover.next(hub.entries.list, inUse, attemptOf(e))) {
                    Next.Lock -> return refused()
                    is Next.Use -> {
                        failover = next.failover
                        if (next.entry != inUse) hub.entries.use(next.entry)
                    }
                }
            }
            _state.update { it.copy(stream = Stream.RECONNECTING) }
            delay(backoff)
            backoff = minOf(backoff * 2, MAX_BACKOFF_MS)
        }
    }

    /** How an attempt failed, by what failed it. */
    private fun attemptOf(e: Exception) = when {
        e is ConnectException && e.code == Code.UNAUTHENTICATED -> Attempt.REFUSED
        e is EntryMismatch || e.cause is EntryMismatch -> Attempt.MISMATCH
        else -> Attempt.UNREACHABLE
    }

    /** Takes the entries the entry in use lists: it lists them on connecting and when its roster changes. */
    private suspend fun refreshEntries() {
        hub.entries.listed(hub.devices.listEntries(listEntriesRequest {}).getOrThrow().entriesList)
    }

    /** Applies an event and moves the cursors past it; a heartbeat moves none. */
    private suspend fun apply(ev: HubEvent) {
        when (ev.kindCase) {
            HubEvent.KindCase.HELLO -> {
                if (!ev.hello.resumed) {
                    reloadEntry()
                    // A node removed meanwhile goes with where the state stood in its events.
                    nodeCursors.keys.retainAll { nodeIdOf(it) in _state.value.nodes }
                }
                refreshEntries()
                val entry = hub.entries.current
                if (connectedEntry != null && connectedEntry != entry.key) {
                    _entrySwitched.tryEmit(entry)
                }
                connectedEntry = entry.key
                entryCursor = cursor {
                    boot = ev.hello.boot
                    seq = ev.seq
                }
                _state.update { it.copy(stream = Stream.LIVE) }
                return
            }
            HubEvent.KindCase.NODE_EVENT -> {
                val node = ev.nodeEvent.node
                val event = ev.nodeEvent.event
                applyNodeEvent(nodeIdOf(node), event)
                nodeCursors[node] = if (event.hasHello()) {
                    cursor {
                        boot = event.hello.boot
                        seq = event.seq
                    }
                } else {
                    nodeCursors.getValue(node).copy { seq = event.seq }
                }
                return
            }
            HubEvent.KindCase.HEARTBEAT -> return
            HubEvent.KindCase.NODE -> nodeChanged(ev.node.node)
            HubEvent.KindCase.NODE_REMOVED -> {
                nodeRemoved(nodeIdOf(ev.nodeRemoved.name))
                nodeCursors.remove(ev.nodeRemoved.name)
            }
            HubEvent.KindCase.PAIRINGS -> _state.update { it.copy(pairings = ev.pairings.pairingsList) }
            HubEvent.KindCase.NODE_ENROLLMENTS -> _state.update { it.copy(nodeEnrollments = ev.nodeEnrollments.enrollmentsList) }
            HubEvent.KindCase.ROSTER -> refreshEntries()
            else -> {}
        }
        entryCursor = entryCursor!!.copy { seq = ev.seq }
    }

    /** Reloads the entry's state and every online node's on demand (e.g. pull-to-refresh). */
    suspend fun refresh() = coroutineScope {
        reloadEntry()
        _state.value.nodes.values.filter { it.node.state == NodeState.NODE_STATE_ONLINE }.forEach { launch { catchUp(nodeIdOf(it.node.name)) } }
    }

    /** Reloads the entry's own state: its nodes, pairings and enrollments. Each node's state goes by that node's hello. */
    private suspend fun reloadEntry() {
        val nodes = hub.nodes.listNodes(listNodesRequest {}).getOrThrow().nodesList
        val pairings = hub.devices.listPairings(listPairingsRequest {}).getOrThrow().pairingsList
        val enrollments = hub.nodes.listNodeEnrollments(listNodeEnrollmentsRequest {}).getOrThrow().enrollmentsList
        _state.update { s ->
            s.copy(
                pairings = pairings,
                nodeEnrollments = enrollments,
                nodes = nodes.associate { n ->
                    val id = nodeIdOf(n.name)
                    id to (s.nodes[id]?.copy(node = n) ?: NodeData(n))
                },
            )
        }
    }

    /**
     * Nodes the state does not reflect, as reloading them failed. A node says hello
     * whenever the hub reaches it again, which is when it is reloaded, whatever it
     * could replay.
     */
    private val behind = MutableStateFlow(emptySet<String>())

    /** Reloads a node. One that cannot be reached stays behind, and the stream goes on for the others. */
    private suspend fun catchUp(nodeId: String) {
        behind.update { it + nodeId }
        try {
            reloadNode(nodeId)
            behind.update { it - nodeId }
        } catch (e: ConnectException) {
            if (e.code == Code.UNAUTHENTICATED) throw e
        }
    }

    private fun nodeChanged(node: Node) {
        val id = nodeIdOf(node.name)
        _state.update { s -> s.copy(nodes = s.nodes + (id to (s.nodes[id]?.copy(node = node) ?: NodeData(node)))) }
    }

    private fun nodeRemoved(id: String) {
        behind.update { it - id }
        _state.update { s ->
            s.copy(
                nodes = s.nodes - id,
                timelines = s.timelines.filterKeys { !it.startsWith("$id/") },
                webAnnotations = s.webAnnotations.filterKeys { !it.startsWith("$id/") },
                knowledge = s.knowledge.filterKeys { !it.startsWith("$id/") },
            )
        }
    }

    /** Replaces everything known about a node and its opened timelines. */
    private suspend fun reloadNode(nodeId: String) = coroutineScope {
        val api = hub.node(nodeId)
        val agentsDef = async { api.agents.listAgents(listAgentsRequest {}).getOrThrow().agentsList }
        val workspacesDef = async { api.workspaces.listWorkspaces(listWorkspacesRequest {}).getOrThrow().workspacesList }
        val sessionsDef = async { api.sessions.listSessions(listSessionsRequest {}).getOrThrow().sessionsList }
        val tasksDef = async { api.sessions.listTasks(listTasksRequest {}).getOrThrow().tasksList }
        val rateLimitsDef = async { api.usage.getRateLimits(getRateLimitsRequest {}).getOrThrow().agentsList }
        val agents = agentsDef.await()
        val workspaces = workspacesDef.await()
        val sessions = sessionsDef.await()
        val tasks = tasksDef.await()
        val rateLimits = rateLimitsDef.await()
        updateNode(nodeId) {
            it.copy(
                agents = agents,
                workspaces = workspaces.associateBy { w -> w.name },
                sessions = sessions.associateBy { x -> x.name },
                tasks = tasks.associateBy { t -> t.name },
                rateLimits = rateLimits.associateBy { r -> r.agent },
            )
        }
        val prefix = "$nodeId/"
        val wsNames = workspaces.mapTo(HashSet()) { it.name }
        _state.update { s ->
            s.copy(
                knowledge = s.knowledge.filterKeys { k -> !k.startsWith(prefix) || k.removePrefix(prefix) in wsNames },
            )
        }
        _state.value.timelines.keys.filter { it.startsWith(prefix) }.forEach { loadTimeline(nodeId, it.removePrefix(prefix)) }
        _state.value.knowledge.keys.filter { it.startsWith(prefix) }.forEach { k ->
            launch { refreshKnowledge(nodeId, k.removePrefix(prefix)) }
        }
    }

    /**
     * Fetches a workspace's notes, project todos, and plans.
     * Failures keep any previously loaded snapshot intact and attach the error message.
     */
    suspend fun loadKnowledge(nodeId: String, workspace: String) {
        val key = workspaceKey(nodeId, workspace)
        try {
            val res = hub.node(nodeId).knowledge.getKnowledge(getKnowledgeRequest {
                this.workspace = workspace
            }).getOrThrow()
            _state.update { s ->
                s.copy(
                    knowledge = s.knowledge + (
                        key to WorkspaceKnowledge(
                            notes = res.notesList,
                            todos = res.todosList,
                            plans = res.plansList,
                            loaded = true,
                            error = null,
                        )
                        ),
                )
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            val msg = (e as? ConnectException)?.let { it.message ?: it.code.codeName } ?: e.message ?: e.javaClass.simpleName
            _state.update { s ->
                val prev = s.knowledge[key] ?: WorkspaceKnowledge()
                s.copy(knowledge = s.knowledge + (key to prev.copy(error = msg)))
            }
            throw e
        }
    }

    /** Reloads workspace knowledge, recording any non-auth failure on the entry without aborting callers. */
    suspend fun refreshKnowledge(nodeId: String, workspace: String) {
        try {
            loadKnowledge(nodeId, workspace)
        } catch (e: ConnectException) {
            if (e.code == Code.UNAUTHENTICATED) throw e
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            // Error is already recorded on the workspace entry so the stream continues.
        }
    }

    /**
     * Fetches a session's timeline, which the event stream then keeps current: all of it, or only
     * the last turns. Unless told, it fetches what the state holds, all when that is all, and the
     * last turns when it holds none: a long session's whole timeline is megabytes.
     */
    suspend fun loadTimeline(
        nodeId: String,
        sessionName: String,
        all: Boolean = _state.value.timelines[timelineKey(nodeId, sessionName)]?.earlier == 0,
    ) {
        val view = hub.node(nodeId).sessions.getSessionView(getSessionViewRequest {
            name = sessionName
            lastTurns = if (all) 0 else TAIL_TURNS
        }).getOrThrow()
        _state.update { s ->
            s.copy(
                timelines = s.timelines + (timelineKey(nodeId, sessionName) to Timeline(view.session.rev, view.itemsList, view.commandsList, view.earlierTurns)),
                nodes = s.nodes.withSession(nodeId, view.session),
            )
        }
    }

    /** Seeds a newly created or handed-off session into the store before the event stream echoes it. */
    fun putSession(nodeId: String, session: Session) {
        _state.update { s -> s.copy(nodes = s.nodes.withSession(nodeId, session)) }
    }

    /** Stops keeping a timeline current. */
    fun closeTimeline(nodeId: String, sessionName: String) {
        _state.update { s -> s.copy(timelines = s.timelines - timelineKey(nodeId, sessionName)) }
    }

    fun addWebAnnotation(nodeId: String, sessionName: String, annotation: WebAnnotation) {
        val key = timelineKey(nodeId, sessionName)
        _state.update { s ->
            s.copy(webAnnotations = s.webAnnotations + (key to (s.webAnnotations[key].orEmpty() + annotation)))
        }
    }

    fun removeWebAnnotation(nodeId: String, sessionName: String, annotationId: String) {
        val key = timelineKey(nodeId, sessionName)
        _state.update { s ->
            val next = s.webAnnotations[key].orEmpty().filterNot { it.id == annotationId }
            s.copy(webAnnotations = if (next.isEmpty()) s.webAnnotations - key else s.webAnnotations + (key to next))
        }
    }

    fun dropWebAnnotationScreenshot(nodeId: String, sessionName: String, annotationId: String) {
        val key = timelineKey(nodeId, sessionName)
        _state.update { s ->
            val current = s.webAnnotations[key] ?: return@update s
            val next = current.map {
                if (it.id == annotationId) it.copy(includeScreenshot = false, attachment = null, thumbnail = null) else it
            }
            s.copy(webAnnotations = s.webAnnotations + (key to next))
        }
    }

    fun clearWebAnnotations(nodeId: String, sessionName: String, ids: Set<String>? = null) {
        val key = timelineKey(nodeId, sessionName)
        _state.update { s ->
            if (ids == null) {
                s.copy(webAnnotations = s.webAnnotations - key)
            } else {
                val next = s.webAnnotations[key].orEmpty().filterNot { it.id in ids }
                s.copy(webAnnotations = if (next.isEmpty()) s.webAnnotations - key else s.webAnnotations + (key to next))
            }
        }
    }

    private suspend fun applyNodeEvent(nodeId: String, ev: NodeEvent) {
        when (ev.kindCase) {
            NodeEvent.KindCase.HELLO -> {
                if (!ev.hello.resumed || nodeId in behind.value) catchUp(nodeId)
                updateNode(nodeId) { it.copy(hellos = it.hellos + 1) }
            }
            NodeEvent.KindCase.WORKSPACE -> updateNode(nodeId) { it.copy(workspaces = it.workspaces + (ev.workspace.workspace.name to ev.workspace.workspace)) }
            NodeEvent.KindCase.WORKSPACE_REMOVED -> _state.update { s ->
                val held = s.nodes[nodeId]
                s.copy(
                    knowledge = s.knowledge - workspaceKey(nodeId, ev.workspaceRemoved.name),
                    nodes = if (held == null) s.nodes else s.nodes + (nodeId to held.copy(workspaces = held.workspaces - ev.workspaceRemoved.name)),
                )
            }
            NodeEvent.KindCase.SESSION -> _state.update { s -> s.copy(nodes = s.nodes.withSession(nodeId, ev.session.session)) }
            NodeEvent.KindCase.SESSION_REMOVED -> _state.update { s ->
                val held = s.nodes[nodeId]
                val taskPrefix = "${ev.sessionRemoved.name}/tasks/"
                s.copy(
                    timelines = s.timelines - timelineKey(nodeId, ev.sessionRemoved.name),
                    webAnnotations = s.webAnnotations - timelineKey(nodeId, ev.sessionRemoved.name),
                    nodes = if (held == null) s.nodes else s.nodes + (
                        nodeId to held.copy(
                            sessions = held.sessions - ev.sessionRemoved.name,
                            tasks = held.tasks.filterKeys { !it.startsWith(taskPrefix) },
                        )
                        ),
                )
            }
            NodeEvent.KindCase.AGENTS -> updateNode(nodeId) { it.copy(agents = ev.agents.agentsList) }
            NodeEvent.KindCase.ITEMS -> stepTimeline(nodeId, ev.items.session) { it.apply(ev.items) }
            NodeEvent.KindCase.DELTA -> stepTimeline(nodeId, ev.delta.session) { it.apply(ev.delta) }
            NodeEvent.KindCase.TASK -> updateNode(nodeId) { it.copy(tasks = it.tasks + (ev.task.task.name to ev.task.task)) }
            NodeEvent.KindCase.COMMANDS -> _state.update { s ->
                val key = timelineKey(nodeId, ev.commands.session)
                val tl = s.timelines[key] ?: return@update s
                s.copy(timelines = s.timelines + (key to tl.copy(commands = ev.commands.commandsList)))
            }
            NodeEvent.KindCase.RATE_LIMITS -> updateNode(nodeId) {
                val limits = ev.rateLimits.limits
                it.copy(rateLimits = it.rateLimits + (limits.agent to limits))
            }
            NodeEvent.KindCase.KNOWLEDGE -> {
                val ws = ev.knowledge.workspace
                if (workspaceKey(nodeId, ws) in _state.value.knowledge) {
                    refreshKnowledge(nodeId, ws)
                }
            }
            // Streaming browser tabs are web-only; Android uses local port-forwarded previews.
            NodeEvent.KindCase.BROWSER_TAB, NodeEvent.KindCase.BROWSER_TAB_REMOVED, NodeEvent.KindCase.REVIEW -> {}
            else -> {}
        }
    }

    private fun updateNode(nodeId: String, f: (NodeData) -> NodeData) {
        _state.update { s -> s.nodes[nodeId]?.let { s.copy(nodes = s.nodes + (nodeId to f(it))) } ?: s }
    }

    /** Applies a timeline event to an opened timeline; unopened sessions have none to update. */
    private suspend fun stepTimeline(nodeId: String, sessionName: String, step: (Timeline) -> Step) {
        val key = timelineKey(nodeId, sessionName)
        val timeline = _state.value.timelines[key] ?: return
        when (val next = step(timeline)) {
            Step.Stale -> {}
            Step.Gap -> loadTimeline(nodeId, sessionName)
            is Step.Next -> _state.update { it.copy(timelines = it.timelines + (key to next.timeline)) }
        }
    }

    private fun Map<String, NodeData>.withSession(nodeId: String, session: Session): Map<String, NodeData> {
        val held = this[nodeId] ?: return this
        if (!newer(held.sessions[session.name], session)) return this
        return this + (nodeId to held.copy(sessions = held.sessions + (session.name to session)))
    }

    private companion object {
        /** How many of a session's last turns a screen loads first; it loads the earlier ones when asked. */
        const val TAIL_TURNS = 2
        const val MIN_BACKOFF_MS = 1_000L
        const val MAX_BACKOFF_MS = 10_000L
    }
}
