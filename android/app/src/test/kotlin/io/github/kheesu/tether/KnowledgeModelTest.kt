package io.github.kheesu.tether

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import io.github.kheesu.tether.state.ResolvedPin
import io.github.kheesu.tether.state.WorkspaceKnowledge
import io.github.kheesu.tether.state.isTodoBlocked
import io.github.kheesu.tether.state.noteTitle
import io.github.kheesu.tether.state.parsePlanSteps
import io.github.kheesu.tether.state.resolveLivePins
import io.github.kheesu.tether.state.sortProjectTodos
import io.github.kheesu.tether.state.togglePlanStep
import io.github.kheesu.tether.state.workspaceRelativePath
import tether.node.v1.Note
import tether.node.v1.Plan
import tether.node.v1.ProjectTodo

class KnowledgeModelTest {
    private fun todo(name: String, done: Boolean = false, deps: List<String> = emptyList()): ProjectTodo =
        ProjectTodo.newBuilder()
            .setName(name)
            .setText(name)
            .setDone(done)
            .addAllDependsOn(deps)
            .build()

    @Test
    fun sortProjectTodosPlacesUndoneFirstAndPreservesRelativeOrder() {
        val list = listOf(
            todo("t1", done = true),
            todo("t2", done = false),
            todo("t3", done = true),
            todo("t4", done = false),
        )
        assertEquals(listOf("t2", "t4", "t1", "t3"), sortProjectTodos(list).map { it.name })
    }

    @Test
    fun isTodoBlockedTracksUnfinishedDependencies() {
        val t1 = todo("t1", done = false)
        val t2 = todo("t2", done = true)
        val t3 = todo("t3", done = false, deps = listOf("t1", "t2"))
        val t4 = todo("t4", done = false, deps = listOf("t2"))
        val byName = listOf(t1, t2, t3, t4).associateBy { it.name }

        assertTrue(isTodoBlocked(t3, byName))
        assertFalse(isTodoBlocked(t4, byName))
    }

    @Test
    fun resolveLivePinsDropsDeletedItemsAndDeduplicates() {
        val note = Note.newBuilder()
            .setName("workspaces/w1/notes/n1")
            .setBody("# Lock file note\nDetails")
            .build()
        val plan = Plan.newBuilder()
            .setName("workspaces/w1/plans/p1")
            .setTitle("Release Plan")
            .build()
        val knowledge = WorkspaceKnowledge(notes = listOf(note), plans = listOf(plan), loaded = true)

        val resolved = resolveLivePins(
            listOf(
                "workspaces/w1/notes/n1",
                "workspaces/w1/notes/deleted",
                "workspaces/w1/plans/p1",
                "workspaces/w1/notes/n1",
                "workspaces/w1/plans/deleted",
            ),
            knowledge,
        )
        assertEquals(
            listOf(
                ResolvedPin("workspaces/w1/notes/n1", "Lock file note", isPlan = false),
                ResolvedPin("workspaces/w1/plans/p1", "Release Plan", isPlan = true),
            ),
            resolved,
        )
        assertEquals(emptyList<ResolvedPin>(), resolveLivePins(listOf("workspaces/w1/notes/n1"), WorkspaceKnowledge(loaded = false)))
    }

    @Test
    fun parsePlanStepsOnlyCountsStepsSectionAndTogglesInPlace() {
        val md = """
            # Update Plan

            ## Background
            - [ ] Not a step

            ## Steps
            - [x] First step
            ```md
            - [ ] Ignored inside fence
            ```
            - [ ] Second step

            ## Notes
            - [x] Ignored after next heading
        """.trimIndent()

        val steps = parsePlanSteps(md)
        assertEquals(2, steps.size)
        assertTrue(steps[0].checked)
        assertEquals("First step", steps[0].text)
        assertFalse(steps[1].checked)
        assertEquals("Second step", steps[1].text)

        val toggled = togglePlanStep(md, steps[1].lineIndex)
        val after = parsePlanSteps(toggled)
        assertTrue(after[1].checked)
    }

    @Test
    fun noteTitleAndWorkspaceRelativePath() {
        assertEquals("Title Line", noteTitle("\n  ## Title Line \nBody"))
        assertEquals("Plain line", noteTitle("Plain line\nSecond"))
        assertEquals("CLAUDE.md", workspaceRelativePath("/srv/repo/CLAUDE.md", "/srv/repo"))
        assertEquals(".claude/rules/a.md", workspaceRelativePath("/srv/repo/.claude/rules/a.md", "/srv/repo/"))
        assertNull(workspaceRelativePath("/home/user/.claude/CLAUDE.md", "/srv/repo"))
    }
}
