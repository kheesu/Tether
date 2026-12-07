package top.onemolchuan.code.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.outlined.StarBorder
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import trizano.node.v1.Agent
import trizano.node.v1.DiscussionConfig
import trizano.node.v1.DiscussionEntry
import trizano.node.v1.DiscussionEntryKind
import trizano.node.v1.DiscussionGraph
import trizano.node.v1.DiscussionMode
import trizano.node.v1.DiscussionModeInfo
import trizano.node.v1.DiscussionProgress
import trizano.node.v1.DiscussionRole
import trizano.node.v1.DiscussionVoteStatus
import trizano.node.v1.Item
import trizano.node.v1.Session
import trizano.node.v1.SessionState
import trizano.node.v1.discussionConfig
import trizano.node.v1.discussionParticipant
import top.onemolchuan.code.net.Hub
import top.onemolchuan.code.state.NodeData
import top.onemolchuan.code.tr

const val DISCUSSION_AGENT_ID = "discussion"

val AUTHOR_MODE_PROMPT =
    tr("First run `\"\$TRIZANO_CLI\" discuss modes --guide` to learn the format, then add a discussion mode under `.trizano/`: (describe the format you want here). When done, run `\"\$TRIZANO_CLI\" discuss modes --check` and `\"\$TRIZANO_CLI\" discuss modes --dry-run <id>` until both pass.")

fun editDiscussionModePrompt(modeId: String, isBuiltin: Boolean): String = if (isBuiltin) {
    tr("First run `\"\$TRIZANO_CLI\" discuss modes --guide` to learn the format. Create an override with the same id for the built-in mode {0} under `.trizano/`, then change the discussion mode with id {1} under `.trizano/`: (describe what to change here). When done, run `\"\$TRIZANO_CLI\" discuss modes --check` and `\"\$TRIZANO_CLI\" discuss modes --dry-run {2}` until both pass.", modeId, modeId, modeId)
} else {
    tr("First run `\"\$TRIZANO_CLI\" discuss modes --guide` to learn the format, then change the discussion mode with id {0} under `.trizano/`: (describe what to change here). When done, run `\"\$TRIZANO_CLI\" discuss modes --check` and `\"\$TRIZANO_CLI\" discuss modes --dry-run {1}` until both pass.", modeId, modeId)
}

private val BUILTIN_FIELD_KEYS = setOf("STANCE", "CONFIDENCE", "STATUS")

fun isDiscussionSession(session: Session?): Boolean = session?.agent == DISCUSSION_AGENT_ID

fun discussionModeSourceLabel(source: String, overridesBuiltin: Boolean = false): String = when {
    source == "workspace" && overridesBuiltin -> tr("Customized")
    source == "builtin" -> tr("Built-in")
    source == "user" -> tr("User")
    source == "workspace" -> tr("Repo")
    else -> source
}

fun discussionModeCanEdit(mode: DiscussionMode): Boolean = mode.rolesList.any { it.canEdit }

fun discussionRoleLabel(mode: DiscussionMode, roleId: String): String =
    mode.rolesList.firstOrNull { it.id == roleId }?.label?.ifBlank { roleId } ?: roleId

fun discussionEntryKindLabel(kind: DiscussionEntryKind): String = when (kind) {
    DiscussionEntryKind.DISCUSSION_ENTRY_KIND_BLIND -> tr("Independent blind answers")
    DiscussionEntryKind.DISCUSSION_ENTRY_KIND_CROSS_EXAMINE -> tr("Cross-examination")
    DiscussionEntryKind.DISCUSSION_ENTRY_KIND_VOTE -> tr("Vote")
    DiscussionEntryKind.DISCUSSION_ENTRY_KIND_SYNTHESIS -> tr("Chair's summary")
    else -> tr("Speak")
}

fun discussionEntryStageLabel(entry: DiscussionEntry): String =
    entry.stageName.ifBlank { discussionEntryKindLabel(entry.kind) }

/** Returns parsed output fields other than the three dedicated stance/confidence/status capsules. */
fun discussionExtraFields(entry: DiscussionEntry): List<Pair<String, String>> =
    entry.fieldsMap.entries
        .filter { it.key.uppercase() !in BUILTIN_FIELD_KEYS }
        .sortedBy { it.key }
        .map { it.key to it.value }

fun discussionConfidenceLabel(confidence: String): String = when (confidence.lowercase()) {
    "high" -> tr("High confidence")
    "medium" -> tr("Medium confidence")
    "low" -> tr("Low confidence")
    else -> ""
}

fun discussionVoteStatusLabel(status: DiscussionVoteStatus): String = when (status) {
    DiscussionVoteStatus.DISCUSSION_VOTE_STATUS_PASS -> "PASS"
    DiscussionVoteStatus.DISCUSSION_VOTE_STATUS_BLOCKED -> tr("Blocked")
    else -> ""
}

fun discussionParticipantStateLabel(state: String): String = when (state) {
    "running" -> tr("Analyzing")
    "needs_input" -> tr("Awaiting approval")
    "stalled" -> tr("May be stuck")
    "done" -> tr("Done")
    "failed" -> tr("Failed")
    "skipped" -> tr("Skipped")
    else -> state.ifBlank { tr("idle") }
}

data class DraftDiscussionParticipant(
    val id: String,
    val name: String,
    val agent: String,
    val model: String,
    val role: String,
)

/** Builds the DiscussionConfig payload shared by CreateSession and PreviewDiscussion. */
fun buildDiscussionConfig(
    presetId: String,
    maxRounds: Int,
    chairId: String,
    participants: List<DraftDiscussionParticipant>,
): DiscussionConfig = discussionConfig {
    this.preset = presetId
    this.maxRounds = maxRounds
    this.chairParticipantId = chairId
    this.participants += participants.map { p ->
        discussionParticipant {
            this.id = p.id
            this.name = p.name.trim()
            this.agent = p.agent
            this.model = p.model
            this.role = p.role
        }
    }
}

fun minParticipantsForMode(mode: DiscussionMode): Int =
    maxOf(2, mode.rolesList.sumOf { it.minCount })

/** Sum of role maxCount limits, or null when any role has unlimited (0) capacity. */
fun maxParticipantsForMode(mode: DiscussionMode): Int? =
    if (mode.rolesList.any { it.maxCount == 0 }) null else mode.rolesList.sumOf { it.maxCount }

/**
 * Picks the next default role in declaration order: fills every role's minCount first,
 * then assigns extras to the first role still under maxCount (0 means unlimited).
 */
fun pickDefaultDiscussionRole(roles: List<DiscussionRole>, counts: Map<String, Int>): String {
    for (r in roles) {
        if ((counts[r.id] ?: 0) < r.minCount) return r.id
    }
    for (r in roles) {
        if (r.maxCount == 0 || (counts[r.id] ?: 0) < r.maxCount) return r.id
    }
    return roles.first().id
}

fun validateDiscussionParticipants(
    mode: DiscussionMode,
    participants: List<DraftDiscussionParticipant>,
): String? {
    if (participants.size < 2) return tr("Set up at least 2 available participants first")
    if (participants.any { it.agent.isBlank() }) return tr("Choose an available agent for each participant")
    val counts = HashMap<String, Int>()
    for (p in participants) counts[p.role] = (counts[p.role] ?: 0) + 1
    for (r in mode.rolesList) {
        val cnt = counts[r.id] ?: 0
        val label = r.label.ifBlank { r.id }
        if (cnt < r.minCount) return tr("\"{0}\" needs at least {1} participants (currently {2})", label, r.minCount, cnt)
        if (r.maxCount > 0 && cnt > r.maxCount) return tr("\"{0}\" allows at most {1} participants (currently {2})", label, r.maxCount, cnt)
    }
    return null
}

fun defaultDiscussionParticipants(mode: DiscussionMode, agents: List<Agent>): List<DraftDiscussionParticipant> {
    val enabled = agents.filter { it.unavailableReason.isEmpty() }
    val minTotal = minParticipantsForMode(mode)
    val maxTotal = maxParticipantsForMode(mode)
    val desired = maxOf(minTotal, enabled.size.coerceAtMost(3))
    val count = if (maxTotal == null) desired else minOf(maxTotal, desired)

    val roleCounts = HashMap<String, Int>()
    val roles = ArrayList<String>(count)
    repeat(count) {
        val role = pickDefaultDiscussionRole(mode.rolesList, roleCounts)
        roles += role
        roleCounts[role] = (roleCounts[role] ?: 0) + 1
    }

    val seen = HashMap<String, Int>()
    return roles.mapIndexed { idx, role ->
        val a = enabled.getOrNull(idx % enabled.size.coerceAtLeast(1))
        val base = a?.let { agentShortName(it.id, it.title) } ?: tr("Participant {0}", idx + 1)
        val n = (seen[base] ?: 0) + 1
        seen[base] = n
        DraftDiscussionParticipant(
            id = "p${idx + 1}",
            name = if (n > 1) "$base #$n" else base,
            agent = a?.id.orEmpty(),
            model = a?.defaultModel.orEmpty(),
            role = role,
        )
    }
}

fun defaultDiscussionChairId(mode: DiscussionMode, participants: List<DraftDiscussionParticipant>): String {
    val chairRoleIds = mode.rolesList.filter { it.isChair }.mapTo(HashSet()) { it.id }
    return participants.firstOrNull { it.role in chairRoleIds }?.id
        ?: participants.firstOrNull()?.id.orEmpty()
}

private fun isAsciiEmailLocalChar(ch: Char): Boolean =
    ch in 'a'..'z' || ch in 'A'..'Z' || ch in '0'..'9' || ch == '_' || ch == '.'

/**
 * Detects a trailing `@query` token at the end of [text] for participant mention completion.
 * Returns null when not currently typing an `@` mention (or inside an email address).
 */
fun mentionQueryOf(text: String): String? {
    val at = text.lastIndexOfAny(charArrayOf('@', '＠'))
    if (at < 0) return null
    if (at > 0 && isAsciiEmailLocalChar(text[at - 1])) return null
    val after = text.substring(at + 1)
    if (after.contains('\n')) return null
    // Stop completing after a space (user moved on).
    if (after.contains(' ')) return null
    return after
}

/** Replaces the trailing `@query` with `@name `. */
fun applyMentionCompletion(text: String, name: String): String {
    val at = text.lastIndexOfAny(charArrayOf('@', '＠'))
    if (at < 0) return text
    return text.substring(0, at) + "@$name "
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun DiscussionSetupSection(
    agents: List<Agent>,
    hasWorkspace: Boolean,
    modes: List<DiscussionModeInfo>,
    modesLoading: Boolean,
    selectedMode: DiscussionMode?,
    title: String,
    maxRounds: Int,
    chairId: String,
    participants: List<DraftDiscussionParticipant>,
    previewGraph: DiscussionGraph?,
    previewError: String?,
    previewLoading: Boolean,
    onSelectMode: (DiscussionMode) -> Unit,
    onAuthorMode: () -> Unit,
    onEditMode: (DiscussionModeInfo) -> Unit,
    onTitleChange: (String) -> Unit,
    onMaxRoundsChange: (Int) -> Unit,
    onChairChange: (String) -> Unit,
    onParticipantsChange: (List<DraftDiscussionParticipant>) -> Unit,
) {
    val extra = LocalExtra.current
    val enabled = agents.filter { it.unavailableReason.isEmpty() }

    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        SectionHeading(tr("Discussion mode"), Modifier.fillMaxWidth().padding(start = 0.dp))

        if (modesLoading && modes.isEmpty()) {
            Muted(tr("Loading discussion modes…"))
        } else {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                for (info in modes) {
                    val broken = info.error.isNotEmpty()
                    val mode = info.mode
                    val selected = !broken && selectedMode != null && mode.id == selectedMode.id
                    val canEdit = !broken && discussionModeCanEdit(mode)
                    val customized = info.source == "workspace" && info.overridesBuiltin
                    val modeTitle = mode.title.ifBlank { mode.id.ifBlank { info.path.ifBlank { tr("Couldn't parse the manifest") } } }
                    var menuOpen by remember(info.source, mode.id, info.path) { mutableStateOf(false) }
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .alpha(if (broken) 0.6f else 1f)
                            .clip(CardShape)
                            .background(
                                when {
                                    broken -> MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.55f)
                                    selected -> ClaudeClay.copy(alpha = 0.12f)
                                    else -> extra.raised
                                },
                            )
                            .border(
                                width = if (selected) 1.5.dp else 1.dp,
                                color = if (selected) ClaudeClay else extra.ring,
                                shape = CardShape,
                            )
                            .clickable(enabled = !broken) { onSelectMode(mode) }
                            .padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Row(
                            Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.Top,
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            FlowRow(
                                Modifier.weight(1f),
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                Text(
                                    text = modeTitle,
                                    style = MaterialTheme.typography.titleSmall,
                                    fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                                    color = when {
                                        broken -> MaterialTheme.colorScheme.onSurfaceVariant
                                        selected -> ClaudeClay
                                        else -> MaterialTheme.colorScheme.onSurface
                                    },
                                )
                                Text(
                                    text = discussionModeSourceLabel(info.source, info.overridesBuiltin),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = if (customized) ClaudeClay else MaterialTheme.colorScheme.onSurfaceVariant,
                                    modifier = Modifier
                                        .clip(CircleShape)
                                        .background(if (customized) ClaudeClay.copy(alpha = 0.12f) else MaterialTheme.colorScheme.surface)
                                        .border(
                                            1.dp,
                                            if (customized) ClaudeClay.copy(alpha = 0.35f) else extra.ring,
                                            CircleShape,
                                        )
                                        .padding(horizontal = 6.dp, vertical = 1.dp),
                                )
                                if (canEdit) {
                                    Text(
                                        text = tr("Can write"),
                                        style = MaterialTheme.typography.labelSmall,
                                        color = extra.warning,
                                        modifier = Modifier
                                            .clip(CircleShape)
                                            .background(extra.warning.copy(alpha = 0.14f))
                                            .border(1.dp, extra.warning.copy(alpha = 0.35f), CircleShape)
                                            .padding(horizontal = 6.dp, vertical = 1.dp),
                                    )
                                }
                            }
                            if (hasWorkspace && mode.id.isNotBlank()) {
                                Box {
                                    IconButton(
                                        onClick = { menuOpen = true },
                                        modifier = Modifier.size(26.dp),
                                    ) {
                                        Icon(
                                            Icons.Filled.MoreVert,
                                            contentDescription = tr("More actions"),
                                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                                            modifier = Modifier.size(16.dp),
                                        )
                                    }
                                    DropdownMenu(
                                        expanded = menuOpen,
                                        onDismissRequest = { menuOpen = false },
                                    ) {
                                        DropdownMenuItem(
                                            text = { Text(tr("Have an agent change this mode")) },
                                            onClick = {
                                                menuOpen = false
                                                onEditMode(info)
                                            },
                                        )
                                    }
                                }
                            }
                        }
                        if (broken) {
                            Text(
                                text = info.error,
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.error,
                            )
                        } else if (mode.description.isNotBlank()) {
                            Text(
                                text = mode.description,
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                }

                // Dashed card for authoring a new custom mode via an agent
                val dashColor = extra.ring
                Column(
                    Modifier
                        .fillMaxWidth()
                        .alpha(if (hasWorkspace) 1f else 0.55f)
                        .clip(CardShape)
                        .background(MaterialTheme.colorScheme.surface.copy(alpha = 0.5f))
                        .drawBehind {
                            val strokePx = 1.dp.toPx()
                            val dashPx = 6.dp.toPx()
                            val gapPx = 4.dp.toPx()
                            val radiusPx = 16.dp.toPx()
                            drawRoundRect(
                                color = dashColor,
                                cornerRadius = CornerRadius(radiusPx, radiusPx),
                                style = Stroke(
                                    width = strokePx,
                                    pathEffect = PathEffect.dashPathEffect(floatArrayOf(dashPx, gapPx), 0f),
                                ),
                            )
                        }
                        .clickable(enabled = hasWorkspace) { onAuthorMode() }
                        .padding(horizontal = 12.dp, vertical = 10.dp),
                    verticalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Icon(Icons.Filled.Add, contentDescription = null, modifier = Modifier.size(15.dp), tint = ClaudeClay)
                        Text(
                            text = tr("New custom mode"),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.Medium,
                            color = MaterialTheme.colorScheme.onSurface,
                        )
                    }
                    Text(
                        text = if (hasWorkspace) tr("Have an agent write a custom discussion mode") else tr("Choose a workspace first"),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }

        if (selectedMode != null) {
            val editable = discussionModeCanEdit(selectedMode)
            val minParticipants = minParticipantsForMode(selectedMode)
            val maxParticipants = maxParticipantsForMode(selectedMode)
            val roundsCap = maxOf(16, selectedMode.defaults.maxRounds)
            val validationError = validateDiscussionParticipants(selectedMode, participants)

            // Title + round cap row
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                OutlinedTextField(
                    value = title,
                    onValueChange = onTitleChange,
                    singleLine = true,
                    placeholder = { Text(tr("Discussion title (optional)"), style = MaterialTheme.typography.bodySmall) },
                    modifier = Modifier.weight(1f),
                    textStyle = MaterialTheme.typography.bodySmall,
                )
                Row(
                    Modifier
                        .clip(RoundedCornerShape(12.dp))
                        .background(extra.raised)
                        .border(1.dp, extra.ring, RoundedCornerShape(12.dp))
                        .padding(horizontal = 6.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Text(tr("Rounds"), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    IconButton(
                        onClick = { onMaxRoundsChange((maxRounds - 1).coerceAtLeast(1)) },
                        modifier = Modifier.size(26.dp),
                    ) { Text("-", style = MaterialTheme.typography.labelLarge) }
                    Text("$maxRounds", style = Mono, fontWeight = FontWeight.SemiBold)
                    IconButton(
                        onClick = { onMaxRoundsChange((maxRounds + 1).coerceAtMost(roundsCap)) },
                        modifier = Modifier.size(26.dp),
                    ) { Text("+", style = MaterialTheme.typography.labelLarge) }
                }
            }

            // Participants list
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                SectionHeading(
                    tr("Participants ({0} · {1})", if (editable) tr("Can write") else tr("All read-only"), participants.size),
                    Modifier.weight(1f).padding(start = 0.dp),
                )
                if ((maxParticipants == null || participants.size < maxParticipants) && enabled.isNotEmpty()) {
                    PillChip(
                        label = tr("Add participant"),
                        onClick = {
                            val idx = participants.size
                            val a = enabled[idx % enabled.size]
                            val counts = HashMap<String, Int>()
                            for (p in participants) counts[p.role] = (counts[p.role] ?: 0) + 1
                            val defaultRole = pickDefaultDiscussionRole(selectedMode.rolesList, counts)
                            val base = agentShortName(a.id, a.title)
                            val count = participants.count { it.agent == a.id } + 1
                            onParticipantsChange(
                                participants + DraftDiscussionParticipant(
                                    id = "p${idx + 1}",
                                    name = if (count > 1) "$base #$count" else base,
                                    agent = a.id,
                                    model = a.defaultModel,
                                    role = defaultRole,
                                ),
                            )
                        },
                        leading = { Icon(Icons.Filled.Add, null, Modifier.size(14.dp), tint = ClaudeClay) },
                        textColor = ClaudeClay,
                        containerColor = ClaudeClay.copy(alpha = 0.12f),
                        borderColor = ClaudeClay.copy(alpha = 0.35f),
                    )
                }
            }

            if (validationError != null) {
                Text(
                    text = validationError,
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.error,
                )
            }

            participants.forEachIndexed { idx, p ->
                val ag = enabled.firstOrNull { it.id == p.agent }
                val isChair = p.id == chairId
                Column(
                    Modifier
                        .fillMaxWidth()
                        .clip(CardShape)
                        .background(extra.raised)
                        .border(1.dp, if (isChair) ClaudeClay.copy(alpha = 0.45f) else extra.ring, CardShape)
                        .padding(10.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        IconButton(
                            onClick = { onChairChange(p.id) },
                            modifier = Modifier.size(28.dp),
                        ) {
                            Icon(
                                if (isChair) Icons.Filled.Star else Icons.Outlined.StarBorder,
                                contentDescription = if (isChair) tr("Current chair") else tr("Make chair"),
                                tint = if (isChair) ClaudeClay else MaterialTheme.colorScheme.onSurfaceVariant,
                                modifier = Modifier.size(18.dp),
                            )
                        }
                        AgentBrandIcon(p.agent, size = 18.dp)
                        OutlinedTextField(
                            value = p.name,
                            onValueChange = { nextName ->
                                onParticipantsChange(participants.mapIndexed { i, it -> if (i == idx) it.copy(name = nextName) else it })
                            },
                            singleLine = true,
                            placeholder = { Text(tr("Display name (for @)"), style = MaterialTheme.typography.bodySmall) },
                            modifier = Modifier.weight(1f),
                            textStyle = MaterialTheme.typography.bodySmall,
                        )
                        if (participants.size > minParticipants) {
                            IconButton(
                                onClick = {
                                    val next = participants.filterIndexed { i, _ -> i != idx }
                                    onParticipantsChange(next)
                                    if (isChair) onChairChange(next.firstOrNull()?.id.orEmpty())
                                },
                                modifier = Modifier.size(28.dp),
                            ) {
                                Icon(Icons.Filled.Close, contentDescription = tr("Remove participant"), modifier = Modifier.size(16.dp))
                            }
                        }
                    }

                    // Agent selector chips
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        for (a in enabled) {
                            val sel = a.id == p.agent
                            PillChip(
                                label = agentShortName(a.id, a.title),
                                onClick = {
                                    onParticipantsChange(
                                        participants.mapIndexed { i, it ->
                                            if (i == idx) it.copy(agent = a.id, model = a.defaultModel, name = agentShortName(a.id, a.title))
                                            else it
                                        },
                                    )
                                },
                                leading = { AgentBrandIcon(a.id, size = 14.dp) },
                                textColor = if (sel) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurface,
                                containerColor = if (sel) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surface,
                                borderColor = if (sel) MaterialTheme.colorScheme.primary else extra.ring,
                            )
                        }
                    }

                    // Role + Model pickers
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        if (selectedMode.rolesCount > 1) {
                            FlowRow(
                                Modifier.weight(1f),
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                for (r in selectedMode.rolesList) {
                                    val sel = r.id == p.role
                                    val roleText = r.label.ifBlank { r.id }
                                    PillChip(
                                        label = if (r.canEdit) tr("{0} (can write)", roleText) else roleText,
                                        onClick = {
                                            onParticipantsChange(
                                                participants.mapIndexed { i, it -> if (i == idx) it.copy(role = r.id) else it },
                                            )
                                        },
                                        textColor = if (sel) ClaudeClay else MaterialTheme.colorScheme.onSurfaceVariant,
                                        containerColor = if (sel) ClaudeClay.copy(alpha = 0.14f) else MaterialTheme.colorScheme.surface,
                                        borderColor = if (sel) ClaudeClay.copy(alpha = 0.45f) else extra.ring,
                                    )
                                }
                            }
                        } else {
                            Text(
                                tr("Role: {0}", discussionRoleLabel(selectedMode, p.role)),
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                modifier = Modifier.weight(1f),
                            )
                        }

                        val visibleModels = ag?.modelsList.orEmpty().filter { !it.hidden }
                        if (visibleModels.isNotEmpty()) {
                            val curModelTitle = visibleModels.firstOrNull { it.id == p.model }?.title?.ifBlank { p.model } ?: tr("Default model")
                            PillChip(
                                label = curModelTitle,
                                onClick = {
                                    val ids = listOf("") + visibleModels.map { it.id }
                                    val curIdx = ids.indexOf(p.model).coerceAtLeast(0)
                                    val nextModel = ids[(curIdx + 1) % ids.size]
                                    onParticipantsChange(
                                        participants.mapIndexed { i, it -> if (i == idx) it.copy(model = nextModel) else it },
                                    )
                                },
                                textColor = MaterialTheme.colorScheme.onSurfaceVariant,
                                containerColor = MaterialTheme.colorScheme.surface,
                                borderColor = extra.ring,
                            )
                        }
                    }
                }
            }

            DiscussionGraphCard(
                graph = previewGraph,
                title = tr("Flow preview"),
                note = tr("Illustrative; the actual discussion decides"),
                buttonLabel = tr("View flow chart"),
                dialogTitle = tr("Flow preview (illustrative)"),
                error = previewError,
                loading = previewLoading,
            )
        }
    }
}

/** Group-chat timeline card for a single participant's contribution in a discussion room. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun DiscussionEntryCard(
    hub: Hub,
    nodeId: String,
    workspace: String?,
    entry: DiscussionEntry,
    mode: DiscussionMode,
    onOpenSession: ((targetNodeId: String, targetSession: String) -> Unit)? = null,
) {
    val extra = LocalExtra.current
    val isSynthesis = entry.kind == DiscussionEntryKind.DISCUSSION_ENTRY_KIND_SYNTHESIS
    val roleText = discussionRoleLabel(mode, entry.role)
    val stageText = discussionEntryStageLabel(entry)
    val confText = discussionConfidenceLabel(entry.confidence)
    val statusText = discussionVoteStatusLabel(entry.status)
    val extraFields = discussionExtraFields(entry)
    val targetNode = entry.nodeId.ifBlank { nodeId }

    Column(
        Modifier
            .fillMaxWidth()
            .clip(CardShape)
            .background(if (isSynthesis) ClaudeClay.copy(alpha = 0.08f) else extra.raised)
            .border(
                width = if (isSynthesis) 1.5.dp else 1.dp,
                color = if (isSynthesis) ClaudeClay.copy(alpha = 0.45f) else extra.ring,
                shape = CardShape,
            )
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        // Header row: brand icon, participant name, role/round badges, jump to child session
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Box(
                Modifier
                    .size(28.dp)
                    .clip(CircleShape)
                    .background(if (isSynthesis) ClaudeClay.copy(alpha = 0.16f) else MaterialTheme.colorScheme.surfaceVariant),
                contentAlignment = Alignment.Center,
            ) {
                AgentBrandIcon(entry.agent, size = 16.dp)
            }
            Column(Modifier.weight(1f)) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        entry.participantName.ifBlank { entry.participantId },
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (isSynthesis) {
                        Text(
                            stageText,
                            style = MaterialTheme.typography.labelSmall,
                            color = ClaudeClay,
                            fontWeight = FontWeight.SemiBold,
                            modifier = Modifier
                                .clip(CircleShape)
                                .background(ClaudeClay.copy(alpha = 0.16f))
                                .padding(horizontal = 7.dp, vertical = 1.dp),
                        )
                    } else if (roleText.isNotBlank()) {
                        Text(
                            roleText,
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier
                                .clip(CircleShape)
                                .background(MaterialTheme.colorScheme.surfaceVariant)
                                .padding(horizontal = 7.dp, vertical = 1.dp),
                        )
                    }
                }
                val metaLine = buildString {
                    if (!isSynthesis) {
                        if (entry.round > 0) append(tr("Turn {0} · {1}", entry.round, stageText))
                        else append(stageText)
                    } else if (roleText.isNotBlank()) {
                        append(roleText)
                    }
                    if (entry.model.isNotBlank()) {
                        if (isNotEmpty()) append(" · ")
                        append(entry.model)
                    }
                    if (entry.durationMs >= 100L) {
                        if (isNotEmpty()) append(" · ")
                        append(String.format("%.1fs", entry.durationMs / 1000.0))
                    }
                }
                if (metaLine.isNotEmpty()) {
                    Text(
                        metaLine,
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            if (entry.session.isNotBlank() && onOpenSession != null) {
                Row(
                    Modifier
                        .clip(CircleShape)
                        .background(MaterialTheme.colorScheme.surface)
                        .border(1.dp, extra.ring, CircleShape)
                        .clickable { onOpenSession(targetNode, entry.session) }
                        .padding(horizontal = 8.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(tr("Child session"), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Icon(
                        Icons.AutoMirrored.Filled.KeyboardArrowRight,
                        contentDescription = null,
                        modifier = Modifier.size(14.dp),
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }

        // Stance, confidence, PASS/BLOCKED and custom output field capsules
        if (entry.stance.isNotBlank() || confText.isNotBlank() || statusText.isNotBlank() || extraFields.isNotEmpty()) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (entry.stance.isNotBlank()) {
                    Text(
                        tr("Position: {0}", entry.stance),
                        style = MaterialTheme.typography.labelSmall,
                        color = ClaudeClay,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier
                            .clip(CircleShape)
                            .background(ClaudeClay.copy(alpha = 0.12f))
                            .border(1.dp, ClaudeClay.copy(alpha = 0.30f), CircleShape)
                            .padding(horizontal = 8.dp, vertical = 2.dp),
                    )
                }
                if (confText.isNotBlank()) {
                    val confColor = when (entry.confidence.lowercase()) {
                        "high" -> extra.success
                        "medium" -> extra.warning
                        else -> MaterialTheme.colorScheme.onSurfaceVariant
                    }
                    Text(
                        confText,
                        style = MaterialTheme.typography.labelSmall,
                        color = confColor,
                        modifier = Modifier
                            .clip(CircleShape)
                            .background(confColor.copy(alpha = 0.12f))
                            .padding(horizontal = 8.dp, vertical = 2.dp),
                    )
                }
                if (statusText.isNotBlank()) {
                    val stColor = if (entry.status == DiscussionVoteStatus.DISCUSSION_VOTE_STATUS_BLOCKED) {
                        MaterialTheme.colorScheme.error
                    } else {
                        extra.success
                    }
                    Text(
                        statusText,
                        style = Mono,
                        color = stColor,
                        modifier = Modifier
                            .clip(CircleShape)
                            .background(stColor.copy(alpha = 0.12f))
                            .padding(horizontal = 8.dp, vertical = 2.dp),
                    )
                }
                for ((key, value) in extraFields) {
                    Text(
                        "$key: $value",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurface,
                        modifier = Modifier
                            .clip(CircleShape)
                            .background(MaterialTheme.colorScheme.surfaceVariant)
                            .border(1.dp, extra.ring, CircleShape)
                            .padding(horizontal = 8.dp, vertical = 2.dp),
                    )
                }
            }
        }

        StreamingMd(
            text = entry.text,
            streaming = false,
            modifier = Modifier.fillMaxWidth(),
            hub = hub,
            nodeId = nodeId,
            workspace = workspace,
        )
    }
}

/** Compact in-place progress card for the active discussion round. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun DiscussionProgressCard(
    nodeId: String,
    progress: DiscussionProgress,
    onOpenSession: ((targetNodeId: String, targetSession: String) -> Unit)? = null,
) {
    val extra = LocalExtra.current
    val doneCount = progress.participantsList.count { it.state == "done" }
    val totalCount = progress.participantsCount
    val anyActive = progress.participantsList.any { it.state == "running" || it.state == "needs_input" || it.state == "stalled" }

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
            Dot(if (anyActive) ClaudeClay else extra.success, 7.dp)
            Text(
                buildString {
                    if (progress.round > 0) append(tr("Turn {0} · ", progress.round))
                    append(progress.phaseName.ifBlank { tr("Discussion progress") })
                },
                style = MaterialTheme.typography.labelLarge,
                fontWeight = FontWeight.Medium,
                modifier = Modifier.weight(1f),
            )
            Text(
                tr("{0}/{1} complete", doneCount, totalCount),
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            for (p in progress.participantsList) {
                val targetNode = p.nodeId.ifBlank { nodeId }
                val stColor = when (p.state) {
                    "done" -> extra.success
                    "needs_input", "stalled" -> extra.warning
                    "failed" -> MaterialTheme.colorScheme.error
                    "running" -> ClaudeClay
                    else -> MaterialTheme.colorScheme.onSurfaceVariant
                }
                Row(
                    Modifier
                        .clip(CircleShape)
                        .background(MaterialTheme.colorScheme.surface)
                        .border(1.dp, stColor.copy(alpha = 0.40f), CircleShape)
                        .clickable(enabled = p.session.isNotBlank() && onOpenSession != null) {
                            onOpenSession?.invoke(targetNode, p.session)
                        }
                        .padding(horizontal = 9.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                ) {
                    AgentBrandIcon(p.agent, size = 14.dp)
                    Text(
                        p.participantName.ifBlank { p.participantId },
                        style = MaterialTheme.typography.labelSmall,
                        fontWeight = FontWeight.Medium,
                    )
                    when (p.state) {
                        "done" -> Icon(Icons.Filled.Check, null, Modifier.size(12.dp), tint = extra.success)
                        "needs_input", "stalled" -> Icon(Icons.Outlined.WarningAmber, null, Modifier.size(12.dp), tint = extra.warning)
                        else -> Dot(stColor, 6.dp)
                    }
                    Text(
                        discussionParticipantStateLabel(p.state),
                        style = MaterialTheme.typography.labelSmall,
                        color = stColor,
                    )
                }
            }
        }
    }
}

/**
 * Renders discussion room participants inside the Android Side Panel's
 * Subagents & Tasks section, syncing live state from both the latest
 * DiscussionProgress item and each bound child session in [node].
 */
@Composable
fun DiscussionParticipantsPanelSection(
    nodeId: String,
    node: NodeData,
    session: Session,
    timelineItems: List<Item>,
    onOpenSession: (targetNodeId: String, targetSession: String) -> Unit,
) {
    if (!session.hasDiscussion() || session.discussion.participantsCount == 0) return
    val extra = LocalExtra.current
    val cfg = session.discussion
    val mode = cfg.modeSnapshot
    val latestProgress = timelineItems.lastOrNull { it.bodyCase == Item.BodyCase.DISCUSSION_PROGRESS }?.discussionProgress
    val progressById = latestProgress?.participantsList?.associateBy { it.participantId }.orEmpty()

    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                tr("Discussion participant · {0}", mode.title),
                style = MaterialTheme.typography.titleSmall,
                modifier = Modifier.weight(1f),
            )
            Text(
                tr("{0} people", cfg.participantsCount),
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }

        SurfaceGroup {
            cfg.participantsList.forEachIndexed { idx, p ->
                if (idx > 0) GroupDivider(46.dp)
                val childSess = p.session.takeIf { it.isNotBlank() }?.let { node.sessions[it] }
                val progState = progressById[p.id]?.state.orEmpty()
                val liveState = when {
                    childSess?.attention == true -> "needs_input"
                    childSess?.state == SessionState.SESSION_STATE_RUNNING -> "running"
                    childSess?.state == SessionState.SESSION_STATE_FAILED -> "failed"
                    progState.isNotBlank() -> progState
                    p.session.isNotBlank() -> "done"
                    else -> ""
                }
                val stateColor = when (liveState) {
                    "running" -> ClaudeClay
                    "needs_input", "stalled" -> extra.warning
                    "failed" -> MaterialTheme.colorScheme.error
                    "done" -> extra.success
                    else -> MaterialTheme.colorScheme.onSurfaceVariant
                }
                val isChair = p.id == cfg.chairParticipantId
                val targetNode = p.nodeId.ifBlank { nodeId }

                Row(
                    Modifier
                        .fillMaxWidth()
                        .clickable(enabled = p.session.isNotBlank()) {
                            onOpenSession(targetNode, p.session)
                        }
                        .padding(horizontal = 12.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    AgentBrandIcon(p.agent, size = 20.dp)
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                p.name.ifBlank { p.id },
                                style = MaterialTheme.typography.bodyMedium,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            if (isChair) {
                                Text(
                                    tr("Chair"),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = ClaudeClay,
                                    modifier = Modifier
                                        .clip(CircleShape)
                                        .background(ClaudeClay.copy(alpha = 0.14f))
                                        .padding(horizontal = 6.dp, vertical = 1.dp),
                                )
                            }
                        }
                        val detail = listOfNotNull(
                            discussionRoleLabel(mode, p.role).takeIf { it.isNotBlank() },
                            p.model.takeIf { it.isNotBlank() },
                            discussionParticipantStateLabel(liveState).takeIf { liveState.isNotBlank() },
                        ).joinToString(" · ")
                        Text(
                            detail,
                            style = MaterialTheme.typography.labelSmall,
                            color = stateColor,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    if (p.session.isNotBlank()) {
                        Icon(
                            Icons.AutoMirrored.Filled.KeyboardArrowRight,
                            contentDescription = tr("Open child session"),
                            modifier = Modifier.size(18.dp),
                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
        }
    }
}
