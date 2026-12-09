package io.github.kheesu.tether.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.CloudOff
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.unit.dp
import io.github.kheesu.tether.tr
import tether.node.v1.Agent
import tether.node.v1.Workspace

// How a workspace on another machine shows, as on the web: its host next to
// its name, and one banner while the node can't reach the host.

/** The ssh host a workspace's files are on, "" for one on its node. */
fun Workspace.remoteHost(): String = if (target.startsWith("ssh:")) target.removePrefix("ssh:") else ""

/** Where the workspace is: host:path on another machine, else its path. */
fun Workspace.location(): String = remoteHost().let { if (it.isEmpty()) path else "$it:$path" }

/** Whether the node's last check found the workspace's machine unreachable. */
fun Workspace.hostUnreachable(): Boolean = hasTargetStatus() && !targetStatus.reachable

/** Why the agent can't start in workspace, or "" when it can. */
fun Agent.unavailableIn(workspace: Workspace?): String = when {
    unavailableReason.isNotEmpty() -> unavailableReason
    workspace != null && workspace.remoteHost().isNotEmpty() && !remoteWorkspaces ->
        tr("it can't work on a workspace on another machine yet")
    else -> ""
}

/** A banner while the node can't reach a remote workspace's host; nothing otherwise. */
@Composable
fun RemoteHostBanner(workspace: Workspace?, modifier: Modifier = Modifier) {
    if (workspace == null || !workspace.hostUnreachable()) return
    val host = workspace.remoteHost()
    val error = MaterialTheme.colorScheme.error
    Row(
        modifier
            .fillMaxWidth()
            .padding(horizontal = 14.dp, vertical = 4.dp)
            .clip(RoundedCornerShape(12.dp))
            .background(error.copy(alpha = 0.12f))
            .border(1.dp, error.copy(alpha = 0.35f), RoundedCornerShape(12.dp))
            .padding(horizontal = 12.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(Icons.Outlined.CloudOff, contentDescription = null, tint = error, modifier = Modifier.size(16.dp))
        Text(
            tr("{0} can't be reached: {1}. The session is kept; its tools fail until {0} is back.", host, workspace.targetStatus.error),
            style = MaterialTheme.typography.labelSmall,
            color = error,
        )
    }
}
