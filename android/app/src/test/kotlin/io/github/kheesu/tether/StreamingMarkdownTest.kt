package io.github.kheesu.tether

import tether.node.v1.item
import tether.node.v1.skill
import tether.node.v1.slashCommand
import tether.node.v1.toolCall
import tether.node.v1.userMessage
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import io.github.kheesu.tether.ui.DiffLineKind
import io.github.kheesu.tether.ui.MdSegment
import io.github.kheesu.tether.ui.TimelineEntry
import io.github.kheesu.tether.ui.closeOpenMarkup
import io.github.kheesu.tether.ui.groupTimelineEntries
import io.github.kheesu.tether.ui.isImagePathOrMime
import io.github.kheesu.tether.ui.mergeSlashMenuItems
import io.github.kheesu.tether.ui.parseUnifiedDiff
import io.github.kheesu.tether.ui.safeCut
import io.github.kheesu.tether.ui.settledLength
import io.github.kheesu.tether.ui.slashQueryOf
import io.github.kheesu.tether.ui.splitMarkdownSegments

class StreamingMarkdownTest {
    @Test
    fun safeCutAvoidsSplittingSurrogatePairs() {
        val s = "hi \uD83D\uDE80 ok"
        // Index 4 sits between high surrogate (3) and low surrogate (4).
        assertEquals(5, safeCut(s, 4))
        assertEquals(3, safeCut(s, 3))
    }

    @Test
    fun settledLengthSkipsBlankLinesInsideFences() {
        val md = "Intro\n\n```kotlin\nval a = 1\n\nval b = 2\n```\n\nTrailing"
        val cut = settledLength(md)
        assertEquals("Intro\n\n```kotlin\nval a = 1\n\nval b = 2\n```\n\n", md.substring(0, cut))
    }

    @Test
    fun closeOpenMarkupClosesUnterminatedFenceAndInlineMarkers() {
        assertEquals("```go\nfmt.Println()\n```", closeOpenMarkup("```go\nfmt.Println()"))
        assertEquals("hello **bold**", closeOpenMarkup("hello **bold"))
        assertEquals("run `cmd`", closeOpenMarkup("run `cmd"))
    }

    @Test
    fun splitMarkdownSegmentsParsesCodeBlocksAndTables() {
        val md = """
            Intro text

            ```bash
            echo hi
            ```

            | Name | Value |
            | --- | --- |
            | cpu | 12% |
            | mem | 40% |
        """.trimIndent()
        val segs = splitMarkdownSegments(md)
        assertEquals(3, segs.size)
        assertTrue(segs[0] is MdSegment.Prose)
        assertEquals(MdSegment.Code("bash", "echo hi"), segs[1])
        val table = segs[2] as MdSegment.Table
        assertEquals(listOf("Name", "Value"), table.headers)
        assertEquals(2, table.rows.size)
    }

    @Test
    fun groupTimelineEntriesFoldsConsecutiveTools() {
        val items = listOf(
            item { id = "u1"; user = userMessage { text = "hi" } },
            item { id = "t1"; tool = toolCall { name = "bash" } },
            item { id = "t2"; tool = toolCall { name = "read" } },
            item { id = "u2"; user = userMessage { text = "next" } },
        )
        val grouped = groupTimelineEntries(items)
        assertEquals(3, grouped.size)
        assertTrue(grouped[0] is TimelineEntry.Single)
        val tools = grouped[1] as TimelineEntry.Tools
        assertEquals(2, tools.items.size)
        assertTrue(grouped[2] is TimelineEntry.Single)
    }

    @Test
    fun slashQueryAndSkillMergeDeduplicate() {
        assertEquals("rev", slashQueryOf("/rev"))
        assertEquals("", slashQueryOf("/"))
        assertNull(slashQueryOf("/rev arg"))
        assertNull(slashQueryOf("hello"))

        val merged = mergeSlashMenuItems(
            sessionCommands = listOf(slashCommand { name = "compact"; description = "Compact" }),
            agentCommands = listOf(slashCommand { name = "compact"; description = "Dup" }),
            skills = listOf(
                skill { name = "compact"; description = "Skill dup" },
                skill { name = "deploy"; description = "Deploy app"; source = "workspace" },
            ),
        )
        assertEquals(2, merged.size)
        assertEquals("compact", merged[0].name)
        assertEquals("deploy", merged[1].name)
        assertTrue(merged[1].description.contains("[工作区 Skill]"))
    }

    @Test
    fun splitMarkdownSegmentsExtractsImagesAndParsesDiffLines() {
        val md = "Here is the chart:\n![Architecture](docs/arch.png)\nDone."
        val segs = splitMarkdownSegments(md)
        assertEquals(3, segs.size)
        assertEquals(MdSegment.Prose("Here is the chart:"), segs[0])
        assertEquals(MdSegment.Image("Architecture", "docs/arch.png"), segs[1])
        assertEquals(MdSegment.Prose("Done."), segs[2])

        assertTrue(isImagePathOrMime("screen.PNG"))
        assertTrue(isImagePathOrMime("blob", "image/webp"))
        assertFalse(isImagePathOrMime("Main.kt", "text/plain"))

        val patch = """
            diff --git a/a.kt b/a.kt
            --- a/a.kt
            +++ b/a.kt
            @@ -10,3 +10,3 @@
             val keep = 1
            -val old = 2
            +val next = 3
        """.trimIndent()
        val parsed = parseUnifiedDiff(patch)
        val del = parsed.first { it.kind == DiffLineKind.DELETE }
        val add = parsed.first { it.kind == DiffLineKind.ADD }
        assertEquals(11, del.oldLine)
        assertNull(del.newLine)
        assertNull(add.oldLine)
        assertEquals(11, add.newLine)
    }
}
