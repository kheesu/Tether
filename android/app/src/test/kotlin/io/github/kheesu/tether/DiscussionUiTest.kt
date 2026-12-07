package io.github.kheesu.tether

import tether.node.v1.Agent
import tether.node.v1.DiscussionBudget
import tether.node.v1.DiscussionEntry
import tether.node.v1.DiscussionEntryKind
import tether.node.v1.DiscussionMode
import tether.node.v1.DiscussionProgress
import tether.node.v1.DiscussionRole
import tether.node.v1.Item
import tether.node.v1.ParticipantProgress
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import io.github.kheesu.tether.ui.TimelineEntry
import io.github.kheesu.tether.ui.agentProductName
import io.github.kheesu.tether.ui.agentShortName
import io.github.kheesu.tether.ui.applyMentionCompletion
import io.github.kheesu.tether.ui.defaultDiscussionChairId
import io.github.kheesu.tether.ui.defaultDiscussionParticipants
import io.github.kheesu.tether.ui.discussionRoleLabel
import io.github.kheesu.tether.ui.groupTimelineEntries
import io.github.kheesu.tether.ui.mentionQueryOf

class DiscussionUiTest {
    private val committeeMode = DiscussionMode.newBuilder()
        .setId("committee")
        .setTitle("圆桌会诊")
        .addRoles(DiscussionRole.newBuilder().setId("member").setLabel("成员").setMinCount(2).setMaxCount(6))
        .setDefaults(DiscussionBudget.newBuilder().setMaxRounds(3))
        .build()

    private val oxfordMode = DiscussionMode.newBuilder()
        .setId("oxford")
        .setTitle("正反辩论")
        .addRoles(DiscussionRole.newBuilder().setId("pro").setLabel("正方").setMinCount(1).setMaxCount(2))
        .addRoles(DiscussionRole.newBuilder().setId("con").setLabel("反方").setMinCount(1).setMaxCount(2))
        .addRoles(DiscussionRole.newBuilder().setId("judge").setLabel("裁判").setIsChair(true).setMinCount(1).setMaxCount(1))
        .setDefaults(DiscussionBudget.newBuilder().setMaxRounds(3))
        .build()

    private val reviewMode = DiscussionMode.newBuilder()
        .setId("review")
        .setTitle("方案评审")
        .addRoles(DiscussionRole.newBuilder().setId("author").setLabel("主讲人").setIsChair(true).setMinCount(1).setMaxCount(1))
        .addRoles(DiscussionRole.newBuilder().setId("reviewer").setLabel("评审者").setMinCount(1).setMaxCount(4))
        .setDefaults(DiscussionBudget.newBuilder().setMaxRounds(4))
        .build()

    @Test
    fun discussionBrandAndPresets() {
        assertEquals("讨论室", agentProductName("discussion"))
        assertEquals("讨论室", agentShortName("discussion"))
        assertEquals("裁判", discussionRoleLabel(oxfordMode, "judge"))
        assertEquals("主讲人", discussionRoleLabel(reviewMode, "author"))
    }

    @Test
    fun mentionQueryAndCompletion() {
        assertEquals("", mentionQueryOf("@"))
        assertEquals("Cla", mentionQueryOf("请 @Cla"))
        assertEquals("codex", mentionQueryOf("请＠codex"))
        assertNull(mentionQueryOf("foo@bar.com"))
        assertNull(mentionQueryOf("普通文本"))
        assertNull(mentionQueryOf("@Claude 已经结束了"))

        assertEquals("请 @Claude ", applyMentionCompletion("请 @Cla", "Claude"))
        assertEquals("@Codex ", applyMentionCompletion("@co", "Codex"))
    }

    @Test
    fun defaultParticipantsAndChairSelection() {
        val agents = listOf(
            Agent.newBuilder().setId("claude").setTitle("Claude Code").setDefaultModel("sonnet").build(),
            Agent.newBuilder().setId("codex").setTitle("Codex").setDefaultModel("gpt-5").build(),
            Agent.newBuilder().setId("opencode").setTitle("OpenCode").setDefaultModel("big-pickle").build(),
        )

        val oxford = defaultDiscussionParticipants(oxfordMode, agents)
        assertEquals(listOf("pro", "con", "judge"), oxford.map { it.role })
        assertEquals("p3", defaultDiscussionChairId(oxfordMode, oxford))

        val review = defaultDiscussionParticipants(reviewMode, agents)
        assertEquals(listOf("author", "reviewer", "reviewer"), review.map { it.role })
        assertEquals("p1", defaultDiscussionChairId(reviewMode, review))

        val committee = defaultDiscussionParticipants(committeeMode, agents)
        assertEquals(3, committee.size)
        assertEquals("p1", defaultDiscussionChairId(committeeMode, committee))
    }

    @Test
    fun timelineGroupsDiscussionItemsAsSingleEntries() {
        val progress = Item.newBuilder()
            .setId("prog-1")
            .setDiscussionProgress(
                DiscussionProgress.newBuilder()
                    .setRound(1)
                    .setPhaseName("独立盲答")
                    .addParticipants(
                        ParticipantProgress.newBuilder()
                            .setParticipantId("p1")
                            .setParticipantName("Claude")
                            .setAgent("claude")
                            .setState("done"),
                    ),
            )
            .build()
        val entry = Item.newBuilder()
            .setId("entry-1")
            .setDiscussion(
                DiscussionEntry.newBuilder()
                    .setParticipantId("p1")
                    .setParticipantName("Claude")
                    .setAgent("claude")
                    .setRole("member")
                    .setRound(1)
                    .setKind(DiscussionEntryKind.DISCUSSION_ENTRY_KIND_BLIND)
                    .setText("建议采用方案 A")
                    .setStance("方案A")
                    .setConfidence("high"),
            )
            .build()

        val grouped = groupTimelineEntries(listOf(progress, entry))
        assertEquals(2, grouped.size)
        assertTrue(grouped[0] is TimelineEntry.Single)
        assertTrue(grouped[1] is TimelineEntry.Single)
        assertEquals("prog-1", (grouped[0] as TimelineEntry.Single).item.id)
        assertEquals("entry-1", (grouped[1] as TimelineEntry.Single).item.id)
    }
}
