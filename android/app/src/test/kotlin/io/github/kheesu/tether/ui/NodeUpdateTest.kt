package io.github.kheesu.tether.ui

import tether.hub.v1.Node
import tether.hub.v1.NodeKind
import tether.hub.v1.NodeState
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class NodeUpdateTest {
    private fun node(state: NodeState, kind: NodeKind, pending: String): Node =
        Node.newBuilder().setState(state).setKind(kind).setPendingBuild(pending).build()

    @Test
    fun localAndSshNodesUpdateOnceTheirTurnsEnd() {
        assertEquals(
            "节点有新版本（13a8e8e1ab69），当前对话结束后自动更新",
            pendingUpdate(node(NodeState.NODE_STATE_ONLINE, NodeKind.NODE_KIND_SSH, "13a8e8e1ab69")),
        )
    }

    @Test
    fun reverseNodesUpdateOnceTheirTurnsEnd() {
        assertEquals(
            "节点有新版本（13a8e8e1ab69），当前对话结束后自动更新",
            pendingUpdate(node(NodeState.NODE_STATE_ONLINE, NodeKind.NODE_KIND_REVERSE, "13a8e8e1ab69")),
        )
    }

    @Test
    fun nothingForCurrentOrOfflineNodes() {
        assertNull(pendingUpdate(node(NodeState.NODE_STATE_ONLINE, NodeKind.NODE_KIND_SSH, "")))
        assertNull(pendingUpdate(node(NodeState.NODE_STATE_CONNECTING, NodeKind.NODE_KIND_SSH, "13a8e8e1ab69")))
    }
}
