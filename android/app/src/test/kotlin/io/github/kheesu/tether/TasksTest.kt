package io.github.kheesu.tether

import com.google.protobuf.Struct
import com.google.protobuf.Timestamp
import com.google.protobuf.Value
import tether.node.v1.ContextCategoryKind
import tether.node.v1.Item
import tether.node.v1.Task
import tether.node.v1.TaskKind
import tether.node.v1.TaskState
import tether.node.v1.ToolKind
import tether.node.v1.ToolStatus
import tether.node.v1.assistantText
import tether.node.v1.contextCategory
import tether.node.v1.contextFile
import tether.node.v1.contextUsage
import tether.node.v1.item
import tether.node.v1.reasoning
import tether.node.v1.shellDetail
import tether.node.v1.subagentDetail
import tether.node.v1.task
import tether.node.v1.toolCall
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import io.github.kheesu.tether.state.ContextColorRole
import io.github.kheesu.tether.state.SubagentActivityKind
import io.github.kheesu.tether.state.SubagentVisualState
import io.github.kheesu.tether.state.breakdownContext
import io.github.kheesu.tether.state.childItems
import io.github.kheesu.tether.state.clearedThrough
import io.github.kheesu.tether.state.extractPromptFromInput
import io.github.kheesu.tether.state.finishedTasks
import io.github.kheesu.tether.state.formatElapsed
import io.github.kheesu.tether.state.formatPercent
import io.github.kheesu.tether.state.formatTaskElapsed
import io.github.kheesu.tether.state.formatTokens
import io.github.kheesu.tether.state.isSubagentItem
import io.github.kheesu.tether.state.liveSubagentActivity
import io.github.kheesu.tether.state.parentDirPath
import io.github.kheesu.tether.state.resolveSubagentResult
import io.github.kheesu.tether.state.resolveSubagentState
import io.github.kheesu.tether.state.sessionTasks
import io.github.kheesu.tether.state.stripAnsi
import io.github.kheesu.tether.state.tildifyPath
import io.github.kheesu.tether.ui.TimelineEntry
import io.github.kheesu.tether.ui.groupTimelineEntries

class TasksTest {
    private fun ts(sec: Long): Timestamp = Timestamp.newBuilder().setSeconds(sec).build()

    @Test
    fun sessionTasksAndClearedAtUseNodeClock() {
        val t1 = task {
            name = "sessions/s1/tasks/a1"
            kind = TaskKind.TASK_KIND_AGENT
            state = TaskState.TASK_STATE_COMPLETED
            createTime = ts(100)
            endTime = ts(110)
        }
        val t2 = task {
            name = "sessions/s1/tasks/b1"
            kind = TaskKind.TASK_KIND_SHELL
            state = TaskState.TASK_STATE_RUNNING
            createTime = ts(120)
        }
        val t3 = task {
            name = "sessions/s1/tasks/a2"
            kind = TaskKind.TASK_KIND_AGENT
            state = TaskState.TASK_STATE_FAILED
            createTime = ts(130)
            endTime = ts(150)
        }
        val other = task {
            name = "sessions/s2/tasks/x1"
            kind = TaskKind.TASK_KIND_SHELL
            state = TaskState.TASK_STATE_COMPLETED
            createTime = ts(200)
            endTime = ts(210)
        }

        val all = mapOf(t1.name to t1, t2.name to t2, t3.name to t3, other.name to other)
        val s1 = sessionTasks(all, "sessions/s1")
        assertEquals(listOf(t3.name, t2.name, t1.name), s1.map { it.name })

        val fin = finishedTasks(s1, clearedAt = 0L)
        assertEquals(listOf(t3.name, t1.name), fin.map { it.name })

        val mark = clearedThrough(fin)
        assertEquals(150_000L, mark)
        assertTrue(finishedTasks(s1, clearedAt = mark).isEmpty())
        assertEquals(listOf(t3.name), finishedTasks(s1, clearedAt = 110_000L).map { it.name })
    }

    @Test
    fun groupTimelineEntriesExcludesChildItemsAndKeepsSubagentsStandalone() {
        val readTool = item {
            id = "t-read"
            tool = toolCall {
                name = "Read"
                kind = ToolKind.TOOL_KIND_READ
                status = ToolStatus.TOOL_STATUS_COMPLETED
            }
        }
        val subTool = item {
            id = "t-sub"
            tool = toolCall {
                name = "Task"
                kind = ToolKind.TOOL_KIND_TASK
                title = "Audit auth"
                status = ToolStatus.TOOL_STATUS_RUNNING
                subagent = subagentDetail { subagentType = "Explore" }
            }
        }
        val childStep = item {
            id = "c-1"
            parentToolId = "t-sub"
            tool = toolCall {
                name = "Bash"
                kind = ToolKind.TOOL_KIND_SHELL
                status = ToolStatus.TOOL_STATUS_RUNNING
            }
        }
        val editTool = item {
            id = "t-edit"
            tool = toolCall {
                name = "Edit"
                kind = ToolKind.TOOL_KIND_EDIT
                status = ToolStatus.TOOL_STATUS_COMPLETED
            }
        }

        assertTrue(isSubagentItem(subTool))
        assertFalse(isSubagentItem(readTool))

        val entries = groupTimelineEntries(listOf(readTool, subTool, childStep, editTool))
        assertEquals(3, entries.size)
        assertTrue(entries[0] is TimelineEntry.Tools)
        assertTrue(entries[1] is TimelineEntry.Single)
        assertEquals("t-sub", (entries[1] as TimelineEntry.Single).item.id)
        assertTrue(entries[2] is TimelineEntry.Tools)
        assertEquals(listOf(childStep), childItems(listOf(readTool, subTool, childStep, editTool), "t-sub"))
    }

    @Test
    fun liveSubagentActivityPrioritizesStreamingThoughtThenRunningToolThenProgress() {
        val parentCall = toolCall {
            name = "Task"
            kind = ToolKind.TOOL_KIND_TASK
            status = ToolStatus.TOOL_STATUS_RUNNING
            subagent = subagentDetail { progress = "Scanning repository" }
        }
        val childThinking = item {
            id = "c-think"
            parentToolId = "p1"
            reasoning = reasoning {
                text = "**Checking** `auth.go`"
                streaming = true
            }
        }
        val childRunningTool = item {
            id = "c-tool"
            parentToolId = "p1"
            tool = toolCall {
                name = "Bash"
                kind = ToolKind.TOOL_KIND_SHELL
                status = ToolStatus.TOOL_STATUS_RUNNING
                shell = shellDetail { command = "go test ./..." }
            }
        }

        val actThink = liveSubagentActivity(listOf(childRunningTool, childThinking), parentCall)
        assertNotNull(actThink)
        assertEquals(SubagentActivityKind.THINKING, actThink!!.kind)
        assertEquals("思考中：Checking auth.go", actThink.text)
        assertTrue(actThink.live)

        val actTool = liveSubagentActivity(listOf(childRunningTool), parentCall)
        assertNotNull(actTool)
        assertEquals(SubagentActivityKind.TOOL, actTool!!.kind)
        assertEquals("正在运行 go test ./...", actTool.text)
        assertTrue(actTool.live)

        val actProgress = liveSubagentActivity(emptyList(), parentCall)
        assertNotNull(actProgress)
        assertEquals(SubagentActivityKind.SUMMARY, actProgress!!.kind)
        assertEquals("Scanning repository", actProgress.text)
        assertTrue(actProgress.live)
    }

    @Test
    fun resolveSubagentResultPrefersOutputAndDeduplicatesLastChildText() {
        val childText = item {
            id = "c-txt"
            parentToolId = "p1"
            text = assistantText { text = "Full answer here." }
        }
        val call = toolCall {
            name = "Task"
            kind = ToolKind.TOOL_KIND_TASK
            status = ToolStatus.TOOL_STATUS_COMPLETED
            output = "Full answer here."
        }
        val t = task {
            name = "sessions/s1/tasks/a1"
            state = TaskState.TASK_STATE_COMPLETED
            summary = "Short first line"
        }
        // Identical to last child text -> suppressed to avoid duplicate rendering.
        assertNull(resolveSubagentResult(listOf(childText), call, t, running = false))
        // Different from last child text -> prefers full output over 1-line summary.
        val callDifferent = call.toBuilder().setOutput("Detailed final report").build()
        assertEquals("Detailed final report", resolveSubagentResult(listOf(childText), callDifferent, t, running = false))
        // Empty output -> falls back to task summary.
        val callEmpty = call.toBuilder().setOutput("").build()
        assertEquals("Short first line", resolveSubagentResult(emptyList(), callEmpty, t, running = false))
    }

    @Test
    fun extractPromptAndResolveStateWork() {
        val struct = Struct.newBuilder()
            .putFields("Prompt", Value.newBuilder().setStringValue("  Audit security  ").build())
            .build()
        val call = toolCall {
            name = "invoke_subagent"
            kind = ToolKind.TOOL_KIND_TASK
            status = ToolStatus.TOOL_STATUS_FAILED
            input = struct
        }
        assertEquals("Audit security", extractPromptFromInput(call))
        assertEquals(SubagentVisualState.FAILED, resolveSubagentState(call, null))
        val stoppedTask = task { state = TaskState.TASK_STATE_STOPPED }
        assertEquals(SubagentVisualState.CANCELED, resolveSubagentState(call, stoppedTask))
    }

    @Test
    fun stripAnsiAndFormattersMatchWeb() {
        assertEquals(
            "> dev\nready on http://localhost:5173\n100%",
            stripAnsi("> dev\r\n\u001B[32mready\u001B[0m on http://localhost:5173\n50%\r100%"),
        )
        assertEquals("8,948", formatTokens(8_948))
        assertEquals("22.5万", formatTokens(225_000))
        assertEquals("80万", formatTokens(800_000))
        assertEquals("28.1%", formatPercent(0.281))
        assertEquals("12 秒", formatElapsed(12.4))
        assertEquals("1 分 05 秒", formatElapsed(65.0))
        assertEquals("1 小时 02 分", formatElapsed(3720.0))
        assertEquals("不到 1 秒", formatTaskElapsed(1000L, 1500L))
        assertEquals("~/code/app", tildifyPath("/root/code/app", "/root"))
        assertEquals("~", tildifyPath("/root", "/root"))
        assertEquals("/tmp/x", tildifyPath("/tmp/x", "/root"))
        assertEquals("/root/code", parentDirPath("/root/code/app"))
    }

    @Test
    fun breakdownContextFiltersDeferredAndMapsKnownCategories() {
        val usage = contextUsage {
            usedTokens = 26_088
            windowTokens = 800_000
            categories += listOf(
                contextCategory {
                    id = "messages"
                    name = "Messages"
                    tokens = 9_200
                    kind = ContextCategoryKind.CONTEXT_CATEGORY_KIND_USED
                },
                contextCategory {
                    id = "mcp_tools_deferred"
                    name = "MCP tools (deferred)"
                    tokens = 21_325
                    kind = ContextCategoryKind.CONTEXT_CATEGORY_KIND_DEFERRED
                    count = 99
                },
                contextCategory {
                    id = "memory_files"
                    name = "Memory files"
                    tokens = 114
                    kind = ContextCategoryKind.CONTEXT_CATEGORY_KIND_USED
                    count = 2
                    files += contextFile { path = "/w/CLAUDE.md"; tokens = 74 }
                },
                contextCategory {
                    id = "custom_unknown"
                    name = "Custom Bucket"
                    tokens = 500
                    kind = ContextCategoryKind.CONTEXT_CATEGORY_KIND_USED
                },
                contextCategory {
                    id = "autocompact_buffer"
                    name = "Autocompact buffer"
                    tokens = 33_000
                    kind = ContextCategoryKind.CONTEXT_CATEGORY_KIND_BUFFER
                },
                contextCategory {
                    id = "free_space"
                    name = "Free space"
                    tokens = 740_000
                    kind = ContextCategoryKind.CONTEXT_CATEGORY_KIND_FREE
                },
            )
        }
        val bd = breakdownContext(usage)
        assertEquals(listOf("消息", "记忆文件", "Custom Bucket"), bd.used.map { it.title })
        assertEquals(ContextColorRole.MESSAGES, bd.used[0].colorRole)
        assertEquals(ContextColorRole.OTHER, bd.used[2].colorRole)
        assertEquals(listOf("自动压缩缓冲区"), bd.buffer.map { it.title })
        assertEquals(listOf("可用空间"), bd.free.map { it.title })
        // Deferred category excluded from counted too!
        assertEquals(listOf("memory_files"), bd.counted.map { it.id })
        assertEquals(1, bd.counted[0].files.size)
    }
}
