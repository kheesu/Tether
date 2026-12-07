import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { AgentSchema } from "@tether/proto/node/v1/agent";
import {
  DiscussionEntryKind,
  DiscussionVoteStatus,
  ItemSchema,
  NoticeLevel,
  TurnOutcome,
} from "@tether/proto/node/v1/item";
import { DiscussionModeSchema, SessionSchema, SessionState } from "@tether/proto/node/v1/session";

import { searchMatches } from "~/components/session/timeline/TimelineSearchBar";
import { defaultDiscussionForMode, entryKindLabel, isDiscussionSession, roleLabel } from "~/lib/discussion";
import { deriveRows } from "~/lib/workLog";

describe("discussion helpers", () => {
  const agents = [
    create(AgentSchema, { id: "claude", title: "Claude Code", defaultModel: "default" }),
    create(AgentSchema, { id: "codex", title: "Codex", defaultModel: "gpt-5" }),
    create(AgentSchema, { id: "opencode", title: "OpenCode", defaultModel: "big-pickle" }),
  ];

  const committeeMode = create(DiscussionModeSchema, {
    id: "committee",
    title: "圆桌会诊",
    roles: [{ id: "member", label: "成员", minCount: 2, maxCount: 6 }],
    defaults: { maxRounds: 3 },
  });

  const oxfordMode = create(DiscussionModeSchema, {
    id: "oxford",
    title: "正反辩论",
    roles: [
      { id: "pro", label: "正方", minCount: 1, maxCount: 2 },
      { id: "con", label: "反方", minCount: 1, maxCount: 2 },
      { id: "judge", label: "裁判", isChair: true, minCount: 1, maxCount: 1 },
    ],
    defaults: { maxRounds: 3 },
  });

  const reviewMode = create(DiscussionModeSchema, {
    id: "review",
    title: "方案评审",
    roles: [
      { id: "author", label: "主讲人", isChair: true, minCount: 1, maxCount: 1 },
      { id: "reviewer", label: "评审者", minCount: 1, maxCount: 4 },
    ],
    defaults: { maxRounds: 4 },
  });

  it("builds default participants and chair per mode", () => {
    const committee = defaultDiscussionForMode(committeeMode, agents);
    expect(committee.preset).toBe("committee");
    expect(committee.participants).toHaveLength(3);
    expect(committee.chairId).toBe("p1");

    const oxford = defaultDiscussionForMode(oxfordMode, agents);
    expect(oxford.participants.map((p) => p.role)).toEqual(["pro", "con", "judge"]);
    expect(oxford.chairId).toBe("p3");

    const review = defaultDiscussionForMode(reviewMode, agents);
    expect(review.participants.map((p) => p.role)).toEqual(["author", "reviewer", "reviewer"]);
    expect(review.chairId).toBe("p1");
  });

  it("generates default participants by general role count rules", () => {
    // Fills minCount in declaration order, then assigns remaining to the first role under maxCount (0 = unlimited).
    const customMode = create(DiscussionModeSchema, {
      id: "triage",
      title: "故障分诊",
      roles: [
        { id: "lead", label: "主责", minCount: 1, maxCount: 1 },
        { id: "investigator", label: "排查", minCount: 0, maxCount: 0 },
        { id: "scribe", label: "记录", isChair: true, minCount: 1, maxCount: 1 },
      ],
      defaults: { maxRounds: 6 },
    });

    const draft = defaultDiscussionForMode(customMode, agents);
    expect(draft.maxRounds).toBe(6);
    expect(draft.participants.map((p) => p.role)).toEqual(["lead", "scribe", "investigator"]);
    expect(draft.chairId).toBe("p2");

    // When no role is marked isChair, the first participant becomes chair; capped at total maxCount.
    const cappedNoChair = create(DiscussionModeSchema, {
      id: "duel",
      title: "双人对决",
      roles: [
        { id: "alpha", label: "甲方", minCount: 1, maxCount: 1 },
        { id: "beta", label: "乙方", minCount: 1, maxCount: 1 },
      ],
      defaults: { maxRounds: 2 },
    });
    const duel = defaultDiscussionForMode(cappedNoChair, agents);
    expect(duel.participants.map((p) => p.role)).toEqual(["alpha", "beta"]);
    expect(duel.chairId).toBe("p1");
  });

  it("formats role and entry kind labels", () => {
    expect(roleLabel(oxfordMode, "judge")).toBe("裁判");
    expect(roleLabel(reviewMode, "reviewer")).toBe("评审者");
    expect(entryKindLabel(DiscussionEntryKind.SYNTHESIS)).toBe("主席总结");
  });

  it("keeps discussion progress and entry rows unfolded in deriveRows and searchable", () => {
    const session = create(SessionSchema, {
      name: "sessions/d1",
      agent: "discussion",
      state: SessionState.IDLE,
    });
    expect(isDiscussionSession(session)).toBe(true);

    const items = [
      create(ItemSchema, {
        id: "u1",
        turn: "t1",
        body: { case: "user", value: { text: "比较方案 A 和 B" } },
      }),
      create(ItemSchema, {
        id: "p1",
        turn: "t1",
        body: {
          case: "discussionProgress",
          value: {
            round: 1,
            phaseName: "独立盲答",
            participants: [{ participantId: "p1", participantName: "Claude", agent: "claude", state: "done" }],
          },
        },
      }),
      create(ItemSchema, {
        id: "e1",
        turn: "t1",
        body: {
          case: "discussion",
          value: {
            participantId: "p1",
            participantName: "Claude",
            agent: "claude",
            role: "member",
            round: 1,
            kind: DiscussionEntryKind.BLIND,
            text: "推荐采用方案 B 的虚拟 Conn。",
            stance: "方案B",
            confidence: "high",
            status: DiscussionVoteStatus.CONTINUE,
          },
        },
      }),
      create(ItemSchema, {
        id: "n1",
        turn: "t1",
        body: { case: "notice", value: { level: NoticeLevel.INFO, text: "评分阶段结束" } },
      }),
      create(ItemSchema, {
        id: "end-t1",
        turn: "t1",
        body: { case: "turnEnd", value: { outcome: TurnOutcome.COMPLETED } },
      }),
    ];

    const rows = deriveRows(items, session);
    expect(rows.some((r) => r.kind === "discussion-progress")).toBe(true);
    expect(rows.some((r) => r.kind === "discussion-entry")).toBe(true);
    // A moderator notice from room.say stays in the chat after the entry instead of folding into the work summary.
    const entryRow = rows.findIndex((r) => r.kind === "discussion-entry");
    const noticeRow = rows.findIndex((r) => r.kind === "notice" && r.item.id === "n1");
    expect(noticeRow).toBeGreaterThan(entryRow);
    expect(searchMatches(items, "虚拟 Conn", false)).toEqual(["e1"]);
    expect(searchMatches(items, "方案B", false)).toEqual(["e1"]);
  });

  it("keeps discussion-graph rows unfolded in deriveRows", () => {
    const session = create(SessionSchema, {
      name: "sessions/d1",
      agent: "discussion",
      state: SessionState.IDLE,
    });
    const items = [
      create(ItemSchema, {
        id: "u1",
        turn: "t1",
        body: { case: "user", value: { text: "评审讨论树设计" } },
      }),
      create(ItemSchema, {
        id: "dgraph-r1",
        turn: "t1",
        body: {
          case: "discussionGraph",
          value: {
            runId: "r1",
            stages: ["独立盲答", "交叉质询", "主席总结"],
            activeStage: -1,
            entryCount: 3,
            width: 680,
            height: 220,
          },
        },
      }),
      create(ItemSchema, {
        id: "end-t1",
        turn: "t1",
        body: { case: "turnEnd", value: { outcome: TurnOutcome.COMPLETED } },
      }),
    ];

    const rows = deriveRows(items, session);
    expect(rows.some((r) => r.kind === "discussion-graph" && r.item.id === "dgraph-r1")).toBe(true);
  });
});
