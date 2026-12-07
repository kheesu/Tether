package io.github.kheesu.tether.ui

import tether.hub.v1.Node
import tether.hub.v1.NodeState
import io.github.kheesu.tether.tr

/**
 * What an online node running another build than the hub's waits for, or
 * null: the entry only sets pending_build when it will update the node once
 * its running turns end.
 */
internal fun pendingUpdate(node: Node): String? {
    if (node.state != NodeState.NODE_STATE_ONLINE || node.pendingBuild.isBlank()) return null
    return tr("A new node version ({0}) is available; it updates automatically when the current conversations end", node.pendingBuild)
}
