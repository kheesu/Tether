package io.github.kheesu.tether.state

import com.connectrpc.Code
import com.connectrpc.ConnectException
import com.connectrpc.getOrThrow
import tether.node.v1.*
import io.github.kheesu.tether.net.Hub
import io.github.kheesu.tether.tr

/** Cached knowledge snapshot for one workspace; previous lists stay visible when a reload fails. */
data class WorkspaceKnowledge(
    val notes: List<Note> = emptyList(),
    val todos: List<ProjectTodo> = emptyList(),
    val plans: List<Plan> = emptyList(),
    val loaded: Boolean = false,
    val error: String? = null,
)

fun workspaceKey(nodeId: String, workspace: String): String = "$nodeId/$workspace"

data class MemoryFileContent(
    val text: String,
    val sha256: String,
    val exists: Boolean,
)

/** Encapsulates all KnowledgeService / FileService / SessionService mutations for one workspace. */
class KnowledgeActions(
    private val store: Store,
    private val hub: Hub,
    val nodeId: String,
    val workspace: String,
) {
    private val knowledge get() = hub.node(nodeId).knowledge
    private val sessions get() = hub.node(nodeId).sessions
    private val files get() = hub.node(nodeId).files

    suspend fun refresh() = store.refreshKnowledge(nodeId, workspace)

    suspend fun createNote(body: String): Note = knowledge.createNote(createNoteRequest {
        workspace = this@KnowledgeActions.workspace
        this.body = body
        source = NoteSource.NOTE_SOURCE_MANUAL
    }).getOrThrow().note

    suspend fun updateNote(name: String, body: String): Note = knowledge.updateNote(updateNoteRequest {
        this.name = name
        this.body = body
    }).getOrThrow().note

    suspend fun deleteNote(name: String) {
        knowledge.deleteNote(deleteNoteRequest { this.name = name }).getOrThrow()
    }

    suspend fun createTodo(text: String, plan: String = ""): ProjectTodo = knowledge.createTodo(createTodoRequest {
        workspace = this@KnowledgeActions.workspace
        this.text = text
        if (plan.isNotEmpty()) this.plan = plan
    }).getOrThrow().todo

    suspend fun toggleTodo(todo: ProjectTodo): ProjectTodo = knowledge.updateTodo(updateTodoRequest {
        name = todo.name
        done = !todo.done
    }).getOrThrow().todo

    suspend fun updateTodoText(name: String, text: String): ProjectTodo = knowledge.updateTodo(updateTodoRequest {
        this.name = name
        this.text = text
    }).getOrThrow().todo

    suspend fun setTodoPlan(name: String, plan: String): ProjectTodo = knowledge.updateTodo(updateTodoRequest {
        this.name = name
        this.plan = plan
        if (plan.isEmpty()) dependsOn = projectTodoDependencies {}
    }).getOrThrow().todo

    suspend fun reorderTodos(names: List<String>) {
        knowledge.reorderTodos(reorderTodosRequest {
            workspace = this@KnowledgeActions.workspace
            this.names += names
        }).getOrThrow()
    }

    suspend fun clearDoneTodos() {
        knowledge.clearDoneTodos(clearDoneTodosRequest { workspace = this@KnowledgeActions.workspace }).getOrThrow()
    }

    suspend fun deleteTodo(name: String) {
        knowledge.deleteTodo(deleteTodoRequest { this.name = name }).getOrThrow()
    }

    suspend fun createPlan(title: String): Plan = knowledge.createPlan(createPlanRequest {
        workspace = this@KnowledgeActions.workspace
        this.title = title
    }).getOrThrow().plan

    suspend fun readPlan(name: String): ReadPlanResponse =
        knowledge.readPlan(readPlanRequest { this.name = name }).getOrThrow()

    suspend fun writePlan(name: String, text: String, expectedSha256: String, force: Boolean = false): WritePlanResponse {
        val expected = if (force) readPlan(name).sha256 else expectedSha256
        return knowledge.writePlan(writePlanRequest {
            this.name = name
            this.text = text
            this.expectedSha256 = expected
        }).getOrThrow()
    }

    suspend fun deletePlan(name: String) {
        knowledge.deletePlan(deletePlanRequest { this.name = name }).getOrThrow()
    }

    suspend fun listMemory(): List<AgentMemoryFile> =
        knowledge.listAgentMemory(listAgentMemoryRequest { workspace = this@KnowledgeActions.workspace }).getOrThrow().filesList

    suspend fun readMemoryFile(file: AgentMemoryFile, workspacePath: String): MemoryFileContent {
        val relPath = workspaceRelativePath(file.path, workspacePath)
        return try {
            if (relPath != null) {
                val res = files.readFile(readFileRequest {
                    workspace = this@KnowledgeActions.workspace
                    path = relPath
                }).getOrThrow()
                MemoryFileContent(res.text, res.sha256, exists = true)
            } else {
                val res = files.readExternalFile(readExternalFileRequest { path = file.path }).getOrThrow()
                MemoryFileContent(res.text, res.sha256, exists = true)
            }
        } catch (e: ConnectException) {
            if (e.code == Code.NOT_FOUND) MemoryFileContent("", "", exists = false) else throw e
        }
    }

    suspend fun writeMemoryFile(
        file: AgentMemoryFile,
        workspacePath: String,
        text: String,
        expectedSha256: String,
        force: Boolean,
    ): String {
        val relPath = workspaceRelativePath(file.path, workspacePath)
        if (relPath != null) {
            return files.writeFile(writeFileRequest {
                workspace = this@KnowledgeActions.workspace
                path = relPath
                this.text = text
                if (!force) this.expectedSha256 = expectedSha256
                this.force = force
            }).getOrThrow().sha256
        }
        val expected = if (force) readMemoryFile(file, workspacePath).sha256 else expectedSha256
        return files.writeExternalFile(writeExternalFileRequest {
            path = file.path
            this.text = text
            this.expectedSha256 = expected
        }).getOrThrow().sha256
    }

    suspend fun togglePin(session: Session, resourceName: String) {
        val current = session.knowledgePinsList
        val next = if (resourceName in current) current.filterNot { it == resourceName } else current + resourceName
        sessions.updateSession(updateSessionRequest {
            name = session.name
            knowledgePins = knowledgePins { names += next }
        }).getOrThrow()
    }

    suspend fun sendToSession(session: Session, text: String) {
        val mode = if (session.state == SessionState.SESSION_STATE_RUNNING) {
            SendMode.SEND_MODE_QUEUE
        } else {
            SendMode.SEND_MODE_UNSPECIFIED
        }
        sessions.sendMessage(sendMessageRequest {
            this.session = session.name
            this.text = text
            this.mode = mode
        }).getOrThrow()
    }

    suspend fun startSession(
        agentId: String,
        text: String,
        worktreeBranch: String = "",
        linkPlanName: String? = null,
    ): Session {
        val created = sessions.createSession(createSessionRequest {
            workspace = this@KnowledgeActions.workspace
            agent = agentId
            this.text = text
            if (worktreeBranch.isNotBlank()) this.worktreeBranch = worktreeBranch
        }).getOrThrow().session
        if (linkPlanName != null) {
            knowledge.setPlanSession(setPlanSessionRequest {
                name = linkPlanName
                session = created.name
            }).getOrThrow()
        }
        store.putSession(nodeId, created)
        return created
    }
}

/** Picks [preferredId] when available on the node, otherwise the first available agent. */
fun pickAvailableAgent(agents: List<Agent>, preferredId: String?): Agent? =
    preferredId?.let { id -> agents.firstOrNull { it.id == id && it.unavailableReason.isEmpty() } }
        ?: agents.firstOrNull { it.unavailableReason.isEmpty() }

/** First non-empty line of a note body with leading Markdown heading hashes stripped. */
fun noteTitle(body: String): String {
    for (raw in body.lineSequence()) {
        val s = raw.trimEnd('\r').trim()
        if (s.isEmpty()) continue
        val hashes = countLeading(s, '#')
        if (hashes in 1 until s.length && (s[hashes] == ' ' || s[hashes] == '\t')) {
            val heading = s.substring(hashes).trim()
            if (heading.isNotEmpty()) return heading
        }
        return s
    }
    return ""
}

/** Remaining note text after the title line, collapsed into a single preview line. */
fun noteExcerpt(body: String): String {
    var skippedTitle = false
    val parts = ArrayList<String>()
    for (raw in body.lineSequence()) {
        val s = raw.trimEnd('\r').trim()
        if (s.isEmpty()) continue
        if (!skippedTitle) {
            skippedTitle = true
            continue
        }
        parts += s
        if (parts.size >= 3) break
    }
    return parts.joinToString(" ")
}

/** Undone project todos first, done todos last, keeping each group's relative order. */
fun sortProjectTodos(todos: List<ProjectTodo>): List<ProjectTodo> {
    val undone = ArrayList<ProjectTodo>(todos.size)
    val done = ArrayList<ProjectTodo>()
    for (t in todos) {
        if (t.done) done += t else undone += t
    }
    undone.addAll(done)
    return undone
}

/** True when any dependency of [todo] is still undone. */
fun isTodoBlocked(todo: ProjectTodo, byName: Map<String, ProjectTodo>): Boolean =
    todo.dependsOnList.any { dep -> byName[dep]?.done == false }

/** A live note or plan pinned to a session (deleted resources are filtered out). */
data class ResolvedPin(
    val name: String,
    val title: String,
    val isPlan: Boolean,
)

/**
 * Resolves [pinNames] against loaded workspace knowledge, omitting notes or plans
 * that were deleted while still referenced by Session.knowledge_pins.
 */
fun resolveLivePins(pinNames: List<String>, knowledge: WorkspaceKnowledge?): List<ResolvedPin> {
    if (pinNames.isEmpty() || knowledge == null || !knowledge.loaded) return emptyList()
    val notesByName = knowledge.notes.associateBy { it.name }
    val plansByName = knowledge.plans.associateBy { it.name }
    val out = ArrayList<ResolvedPin>(pinNames.size)
    val seen = HashSet<String>(pinNames.size)
    for (name in pinNames) {
        if (!seen.add(name)) continue
        notesByName[name]?.let { note ->
            out += ResolvedPin(name = note.name, title = noteTitle(note.body).ifBlank { tr("Untitled note") }, isPlan = false)
            continue
        }
        plansByName[name]?.let { plan ->
            out += ResolvedPin(name = plan.name, title = plan.title, isPlan = true)
        }
    }
    return out
}

/** One checkbox item inside a plan's `## Steps` section. */
data class PlanStep(
    val lineIndex: Int,
    val checked: Boolean,
    val text: String,
)

/** Parses `- [ ]` / `- [x]` checkboxes strictly inside the `## Steps` section, skipping code fences. */
fun parsePlanSteps(text: String): List<PlanStep> {
    val out = ArrayList<PlanStep>()
    var inSteps = false
    var fenceChar = '\u0000'
    var fenceLen = 0
    val lines = text.split('\n')
    for (idx in lines.indices) {
        val line = lines[idx].trimEnd('\r')
        val trimmed = line.trimStart(' ', '\t')

        if (fenceChar != '\u0000') {
            val n = countLeading(trimmed, fenceChar)
            if (n >= fenceLen && trimmed.substring(n).trim().isEmpty()) {
                fenceChar = '\u0000'
                fenceLen = 0
            }
            continue
        }
        if (trimmed.length >= 3 && (trimmed[0] == '`' || trimmed[0] == '~')) {
            val n = countLeading(trimmed, trimmed[0])
            if (n >= 3) {
                fenceChar = trimmed[0]
                fenceLen = n
                continue
            }
        }

        val hashes = countLeading(trimmed, '#')
        if (hashes in 1..6 && (hashes == trimmed.length || trimmed[hashes] == ' ' || trimmed[hashes] == '\t')) {
            val heading = trimmed.substring(hashes).trimEnd('#', ' ', '\t').trim()
            if (hashes == 2 && heading.equals("Steps", ignoreCase = true)) {
                inSteps = true
            } else if (hashes <= 2) {
                inSteps = false
            }
            continue
        }

        if (!inSteps) continue
        if (trimmed.length >= 5 && trimmed[0] == '-' && trimmed[1] == ' ' && trimmed[2] == '[' && trimmed[4] == ']' &&
            (trimmed.length == 5 || trimmed[5] == ' ' || trimmed[5] == '\t')
        ) {
            val checked = when (trimmed[3]) {
                ' ' -> false
                'x', 'X' -> true
                else -> continue
            }
            out += PlanStep(
                lineIndex = idx,
                checked = checked,
                text = if (trimmed.length > 5) trimmed.substring(5).trim() else "",
            )
        }
    }
    return out
}

/** Toggles the checkbox marker (`[ ]` <-> `[x]`) on [lineIndex] of a plan file. */
fun togglePlanStep(text: String, lineIndex: Int): String {
    val lines = text.split('\n').toMutableList()
    if (lineIndex !in lines.indices) return text
    val raw = lines[lineIndex]
    val hasCr = raw.endsWith('\r')
    val line = if (hasCr) raw.dropLast(1) else raw
    val indent = line.indexOfFirst { it != ' ' && it != '\t' }
    if (indent < 0 || indent + 5 > line.length) return text
    val markerIdx = indent + 3
    val toggled = when (line[markerIdx]) {
        ' ' -> 'x'
        'x', 'X' -> ' '
        else -> return text
    }
    val next = line.substring(0, markerIdx) + toggled + line.substring(markerIdx + 1)
    lines[lineIndex] = if (hasCr) "$next\r" else next
    return lines.joinToString("\n")
}

/** Returns the slash path relative to [workspacePath] when [filePath] lies inside it, or null if external. */
fun workspaceRelativePath(filePath: String, workspacePath: String): String? {
    val file = filePath.replace('\\', '/')
    val ws = workspacePath.replace('\\', '/').trimEnd('/')
    if (ws.isEmpty() || !file.startsWith("$ws/")) return null
    return file.removePrefix("$ws/").takeIf { it.isNotEmpty() }
}

/** Compact display path for agent memory/rule files (workspace-relative or `~/.dir/...`). */
fun displayMemoryPath(filePath: String, workspacePath: String): String {
    workspaceRelativePath(filePath, workspacePath)?.let { return it }
    val norm = filePath.replace('\\', '/')
    val memIdx = norm.indexOf("/memory/")
    if (memIdx >= 0) return norm.substring(memIdx + 1)
    for (marker in HOME_MARKERS) {
        val i = norm.indexOf(marker)
        if (i >= 0) return "~${norm.substring(i)}"
    }
    return norm
}

private val HOME_MARKERS = listOf("/.claude/", "/.codex/", "/.gemini/", "/.agents/", "/.config/opencode/")

private fun countLeading(s: String, ch: Char): Int {
    var n = 0
    while (n < s.length && s[n] == ch) n++
    return n
}
