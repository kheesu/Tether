import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { durationFromMs, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";

import {
  ItemSchema,
  NoticeLevel,
  PromptKind,
  PromptOptionKind,
  PromptState,
  TodoState,
  ToolKind,
  ToolStatus,
  TurnOutcome,
  WatchOutcome,
  type Item,
} from "@tether/proto/node/v1/item";
import { SessionSchema, SessionState, TaskKind, TaskSchema, TaskState } from "@tether/proto/node/v1/session";

import { activeTodos, COMPACTED, deriveRows, diffStat, entryLabel, formatDuration, liveSubagentActivity, summarize, type Row } from "./workLog";

type Body = MessageInitShape<typeof ItemSchema>["body"];

let seq = 0;
function item(turn: string, body: Body): Item {
  seq++;
  return create(ItemSchema, { id: `i${seq}`, turn, createTime: timestampFromMs(seq * 1000), body });
}

const user = (turn: string, text = "做点事") => item(turn, { case: "user", value: { text } });
const text = (turn: string, t = "好的", plan = false) => item(turn, { case: "text", value: { text: t, plan } });
const thought = (turn: string, ms?: number) =>
  item(turn, { case: "reasoning", value: { text: "想想", ...(ms ? { duration: durationFromMs(ms) } : {}) } });
const notice = (turn: string, level: NoticeLevel, t = "提示") => item(turn, { case: "notice", value: { level, text: t } });
const todos = (turn: string, done: number, total: number) =>
  item(turn, {
    case: "todos",
    value: {
      todos: Array.from({ length: total }, (_, i) => ({
        text: `第 ${i + 1} 步`,
        state: i < done ? TodoState.COMPLETED : TodoState.PENDING,
      })),
    },
  });
const end = (turn: string, outcome: TurnOutcome, ms = 83_000) =>
  item(turn, { case: "turnEnd", value: { outcome, duration: durationFromMs(ms) } });

function tool(turn: string, kind: ToolKind, title: string, status = ToolStatus.COMPLETED): Item {
  return item(turn, { case: "tool", value: { name: ToolKind[kind], kind, title, status } });
}

function edit(turn: string, path: string, diff: string): Item {
  return item(turn, {
    case: "tool",
    value: {
      name: "Edit",
      kind: ToolKind.EDIT,
      title: path,
      status: ToolStatus.COMPLETED,
      detail: { case: "fileChanges", value: { changes: [{ path, unifiedDiff: diff }] } },
    },
  });
}

function approval(turn: string, state: PromptState, answer = ""): Item {
  return item(turn, {
    case: "prompt",
    value: {
      kind: PromptKind.TOOL_APPROVAL,
      state,
      title: "允许使用 Bash？",
      options: [
        { id: "allow", label: "允许", kind: PromptOptionKind.ALLOW_ONCE },
        { id: "deny", label: "拒绝", kind: PromptOptionKind.DENY },
      ],
      answerOption: answer,
    },
  });
}

const idle = create(SessionSchema, { state: SessionState.IDLE });
const running = create(SessionSchema, { state: SessionState.RUNNING });

const kinds = (rows: Row[]) => rows.map((r) => r.kind);

describe("deriveRows", () => {
  it("merges consecutive same-bucket tools, moves sandwiched reasoning after the group, and breaks on text, different buckets, todos and pending prompts", () => {
    const rows = deriveRows(
      [
        user("t1"),
        thought("t1", 2_000),
        tool("t1", ToolKind.READ, "a.ts"),
        thought("t1", 1_000),
        tool("t1", ToolKind.SEARCH, "foo"),
        text("t1", "先看看"),
        tool("t1", ToolKind.SHELL, "列出文件"),
        thought("t1", 1_000),
        tool("t1", ToolKind.SHELL, "运行测试"),
        notice("t1", NoticeLevel.INFO),
        todos("t1", 1, 3),
        tool("t1", ToolKind.SHELL, "检查状态"),
        approval("t1", PromptState.PENDING),
      ],
      idle,
    );
    expect(kinds(rows)).toEqual(["user", "work", "work", "work", "assistant", "work", "work", "work", "todos", "work", "approval"]);
    const groups = rows.filter((r) => r.kind === "work");
    expect(groups.map((g) => [g.bucket, g.entries.length])).toEqual([
      ["reasoning", 1],
      ["explore", 2],
      ["reasoning", 1],
      ["shell", 2],
      ["reasoning", 1],
      ["misc", 1],
      ["shell", 1],
    ]);
    expect(groups[1]!.summary).toEqual({ verb: "探索了", target: "a.ts、1 次搜索" });
    expect(groups[3]!.summary).toEqual({ verb: "运行了", target: "2 条命令" });
  });

  it("moves sandwiched reasoning after its tool group in order while keeping leading and trailing reasoning standalone", () => {
    const leading = thought("t1", 1_000);
    const cmd1 = tool("t1", ToolKind.SHELL, "echo 1");
    const mid1 = thought("t1", 2_000);
    const cmd2 = tool("t1", ToolKind.SHELL, "echo 2");
    const mid2 = thought("t1", 3_000);
    const cmd3 = tool("t1", ToolKind.SHELL, "echo 3");
    const trailing = thought("t1", 4_000);
    const rows = deriveRows([user("t1"), leading, cmd1, mid1, cmd2, mid2, cmd3, trailing], idle);
    const groups = rows.filter((r) => r.kind === "work");
    expect(groups.map((g) => [g.bucket, g.entries.map((e) => e.id)])).toEqual([
      ["reasoning", [leading.id]],
      ["shell", [cmd1.id, cmd2.id, cmd3.id]],
      ["reasoning", [mid1.id, mid2.id, trailing.id]],
    ]);
  });

  it("merges adjacent reasoning rows after a tool group and sums their durations", () => {
    const cmd1 = tool("t1", ToolKind.SHELL, "echo 1");
    const t1 = thought("t1", 2_000);
    const cmd2 = tool("t1", ToolKind.SHELL, "echo 2");
    const t2 = thought("t1", 3_000);
    const cmd3 = tool("t1", ToolKind.SHELL, "echo 3");
    const t3 = thought("t1", 4_000);
    const rows = deriveRows([user("t1"), cmd1, t1, cmd2, t2, cmd3, t3], idle);
    expect(kinds(rows)).toEqual(["user", "work", "work"]);
    const groups = rows.filter((r) => r.kind === "work");
    expect(groups[0]).toMatchObject({
      bucket: "shell",
      entries: [cmd1, cmd2, cmd3],
      summary: { verb: "运行了", target: "3 条命令" },
    });
    expect(groups[1]).toMatchObject({
      bucket: "reasoning",
      entries: [t1, t2, t3],
      summary: { verb: "已思考", target: "9 秒" },
    });
  });

  it("breaks groups on warnings, errors and the compaction divider", () => {
    const rows = deriveRows(
      [
        user("t1"),
        tool("t1", ToolKind.READ, "a.ts"),
        notice("t1", NoticeLevel.WARNING),
        tool("t1", ToolKind.READ, "b.ts"),
        notice("t1", NoticeLevel.INFO, COMPACTED),
        tool("t1", ToolKind.READ, "c.ts"),
      ],
      idle,
    );
    expect(kinds(rows)).toEqual(["user", "work", "notice", "work", "notice", "work"]);
  });

  it("keeps answered approvals inside the work group", () => {
    const rows = deriveRows(
      [user("t1"), approval("t1", PromptState.ANSWERED, "allow"), tool("t1", ToolKind.SHELL, "ls")],
      idle,
    );
    expect(kinds(rows)).toEqual(["user", "work"]);
    expect(rows[1]).toMatchObject({ kind: "work", entries: { length: 2 } });
  });

  it("marks only a last text with no work after it as final", () => {
    const finished = deriveRows([user("t1"), text("t1", "一"), tool("t1", ToolKind.READ, "a.ts"), text("t1", "二")], idle);
    expect(finished.filter((r) => r.kind === "assistant").map((r) => r.final)).toEqual([false, true]);

    const trailingWork = deriveRows([user("t1"), text("t1", "一"), tool("t1", ToolKind.READ, "a.ts")], idle);
    expect(trailingWork.filter((r) => r.kind === "assistant").map((r) => r.final)).toEqual([false]);
  });

  it("keeps the last answer of an ended turn in view even when work followed it", () => {
    const rows = deriveRows(
      [user("t1"), text("t1", "echo: run ls"), tool("t1", ToolKind.SHELL, "ls"), approval("t1", PromptState.ANSWERED, "allow"), end("t1", TurnOutcome.COMPLETED)],
      idle,
    );
    expect(kinds(rows)).toEqual(["user", "turn-fold", "assistant"]);
    expect(rows[2]).toMatchObject({ kind: "assistant", final: true });
  });

  it("folds a completed turn, todos included, but keeps the prompt, final answer and errors in view", () => {
    const rows = deriveRows(
      [
        user("t1"),
        thought("t1"),
        text("t1", "中间"),
        todos("t1", 2, 2),
        notice("t1", NoticeLevel.ERROR, "出错了"),
        tool("t1", ToolKind.SHELL, "ls"),
        text("t1", "完成"),
        end("t1", TurnOutcome.COMPLETED),
      ],
      idle,
    );
    expect(kinds(rows)).toEqual(["user", "turn-fold", "notice", "assistant"]);
    const fold = rows[1] as Extract<Row, { kind: "turn-fold" }>;
    expect(fold.turn).toBe("t1");
    expect(kinds(fold.rows)).toEqual(["work", "assistant", "todos", "work"]);
  });

  it("keeps warnings and the compaction divider in view after the turn folds", () => {
    const rows = deriveRows(
      [
        user("t1"),
        tool("t1", ToolKind.READ, "a.ts"),
        notice("t1", NoticeLevel.WARNING, "快到上限了"),
        notice("t1", NoticeLevel.INFO, COMPACTED),
        tool("t1", ToolKind.READ, "b.ts"),
        text("t1", "完成"),
        end("t1", TurnOutcome.COMPLETED),
      ],
      idle,
    );
    expect(kinds(rows)).toEqual(["user", "turn-fold", "notice", "notice", "assistant"]);
    const fold = rows[1] as Extract<Row, { kind: "turn-fold" }>;
    expect(kinds(fold.rows)).toEqual(["work", "work"]);
  });

  it("does not fold interrupted or failed turns", () => {
    const stopped = deriveRows(
      [user("t1"), tool("t1", ToolKind.SHELL, "sleep 60", ToolStatus.CANCELED), end("t1", TurnOutcome.INTERRUPTED, 42_000)],
      idle,
    );
    expect(kinds(stopped)).toEqual(["user", "work", "stopped"]);

    const failed = deriveRows([user("t1"), text("t1"), end("t1", TurnOutcome.FAILED)], idle);
    expect(kinds(failed)).toEqual(["user", "assistant"]);
  });

  it("keeps a plan in view after the turn folds", () => {
    const rows = deriveRows([user("t1"), thought("t1"), text("t1", "1. 改", true), end("t1", TurnOutcome.COMPLETED)], idle);
    expect(kinds(rows)).toEqual(["user", "turn-fold", "plan"]);

    const asked = tool("t1", ToolKind.OTHER, "ExitPlanMode");
    const approved = item("t1", {
      case: "prompt",
      value: { kind: PromptKind.PLAN, state: PromptState.ANSWERED, toolItem: asked.id, body: "1. 改", answerOption: "allow" },
    });
    const accepted = deriveRows([user("t1"), text("t1"), asked, approved, end("t1", TurnOutcome.COMPLETED)], idle);
    expect(kinds(accepted)).toEqual(["user", "turn-fold", "assistant", "answered"]);
  });

  it("drops the tool call a pending question or plan stands for", () => {
    const asked = tool("t1", ToolKind.OTHER, "AskUserQuestion", ToolStatus.RUNNING);
    const question = item("t1", {
      case: "prompt",
      value: { kind: PromptKind.QUESTION, state: PromptState.PENDING, toolItem: asked.id },
    });
    const rows = deriveRows([user("t1"), text("t1"), asked, question], create(SessionSchema, { state: SessionState.RUNNING, attention: true }));
    expect(kinds(rows)).toEqual(["user", "assistant"]);
  });

  it("shows only the last todo list; earlier ones become work entries", () => {
    const rows = deriveRows([user("t1"), todos("t1", 0, 5), tool("t1", ToolKind.READ, "a.ts"), todos("t1", 3, 5)], idle);
    expect(kinds(rows)).toEqual(["user", "work", "work", "todos"]);
    const work = rows[1] as Extract<Row, { kind: "work" }>;
    expect(entryLabel(work.entries[0]!).verb).toBe("更新了本轮步骤（0/5）");
  });

  it("keeps a running turn unfolded with flat steps, intermediate text, and a bottom status phase", () => {
    const rows = deriveRows(
      [
        user("t0"),
        text("t0"),
        end("t0", TurnOutcome.COMPLETED),
        user("t1"),
        text("t1", "先看看"),
        tool("t1", ToolKind.READ, "a.ts"),
        text("t1", "看完了"),
      ],
      running,
    );
    expect(kinds(rows)).toEqual(["user", "turn-fold", "assistant", "user", "assistant", "work", "assistant", "working"]);
    expect(rows.at(-1)).toEqual({ kind: "working", phase: "planning" });
  });

  it("folds a just-finished turn immediately", () => {
    const rows = deriveRows(
      [
        user("t0"),
        tool("t0", ToolKind.READ, "old.ts"),
        text("t0", "旧答复"),
        end("t0", TurnOutcome.COMPLETED),
        user("t1"),
        tool("t1", ToolKind.READ, "new.ts"),
        text("t1", "新答复"),
        end("t1", TurnOutcome.COMPLETED),
      ],
      idle,
      [],
      { nodeId: "n1", runningDelegated: new Set(), showReasoning: true },
    );
    expect(kinds(rows)).toEqual(["user", "turn-fold", "assistant", "user", "turn-fold", "assistant"]);
  });

  it("emits cumulative subagents-finished headers for watch-callback turns and folds without a duplicate turn-fold", () => {
    const watchTurn = (turn: string, sessions: string[]) =>
      item(turn, {
        case: "user",
        value: {
          text: "[tether watch]",
          watchCallbacks: sessions.map((s) => ({
            nodeId: "n1",
            session: s,
            title: s,
            agent: "claude",
            outcome: WatchOutcome.COMPLETED,
          })),
        },
      });
    const rows = deriveRows(
      [
        user("t1", "启动三个子代理"),
        text("t1", "已启动"),
        end("t1", TurnOutcome.COMPLETED),
        watchTurn("t2", ["sessions/a", "sessions/b"]),
        thought("t2", 1_000),
        text("t2", "已完成两个"),
        end("t2", TurnOutcome.COMPLETED),
        watchTurn("t3", ["sessions/c"]),
        text("t3", "全部完成"),
        end("t3", TurnOutcome.COMPLETED),
      ],
      idle,
      [],
      { nodeId: "n1", runningDelegated: new Set(), showReasoning: true },
    );
    expect(kinds(rows)).toEqual(["user", "turn-fold", "assistant", "subagents-finished", "assistant", "subagents-finished", "assistant"]);
    const first = rows[3] as Extract<Row, { kind: "subagents-finished" }>;
    const second = rows[5] as Extract<Row, { kind: "subagents-finished" }>;
    expect(first.finishedCount).toBe(2);
    expect(kinds(first.rows!)).toEqual(["work"]);
    expect(second.finishedCount).toBe(3);
  });

  it("marks a group live while one of its tools runs", () => {
    const rows = deriveRows([user("t1"), tool("t1", ToolKind.SHELL, "make", ToolStatus.RUNNING), text("t1")], running);
    expect(rows[1]).toMatchObject({ kind: "work", live: true });

    const done = deriveRows([user("t1"), tool("t1", ToolKind.SHELL, "make"), text("t1")], running);
    expect(done[1]).toMatchObject({ kind: "work", live: false });
  });

  it("keeps native subagents as first-class cards, hides their children from top-level rows, and keeps running background subagents unfolded", () => {
    const parent = create(ItemSchema, {
      id: "sub1",
      turn: "t1",
      createTime: timestampFromMs(10_000),
      body: {
        case: "tool",
        value: {
          name: "Agent",
          kind: ToolKind.TASK,
          title: "调研子代理协议",
          status: ToolStatus.RUNNING,
          detail: { case: "subagent", value: { subagentType: "Explore", prompt: "检查协议", background: true } },
        },
      },
    });
    const childThink = create(ItemSchema, {
      id: "sub1-think",
      turn: "t1",
      parentToolId: "sub1",
      createTime: timestampFromMs(11_000),
      body: { case: "reasoning", value: { text: "先查看 ACP 驱动代码", streaming: true } },
    });
    const childRead = create(ItemSchema, {
      id: "sub1-read",
      turn: "t1",
      parentToolId: "sub1",
      createTime: timestampFromMs(12_000),
      body: { case: "tool", value: { name: "Read", kind: ToolKind.READ, title: "acp.go", status: ToolStatus.RUNNING } },
    });

    // While running, steps stay unfolded flat and working phase waits for subagent.
    const liveRows = deriveRows([user("t1"), tool("t1", ToolKind.READ, "a.ts"), parent, childThink, childRead], running);
    expect(kinds(liveRows)).toEqual(["user", "work", "subagent", "working"]);
    expect(liveRows[3]).toEqual({ kind: "working", phase: "waiting-subagent" });

    // Background subagent whose task is still running stays visible outside TurnFold after turn ends.
    const bgDoneTool = create(ItemSchema, {
      id: "sub1",
      turn: "t1",
      createTime: timestampFromMs(10_000),
      body: {
        case: "tool",
        value: {
          name: "Agent",
          kind: ToolKind.TASK,
          title: "调研子代理协议",
          status: ToolStatus.COMPLETED,
          detail: { case: "subagent", value: { subagentType: "Explore", prompt: "检查协议", background: true } },
        },
      },
    });
    const bgTask = create(TaskSchema, {
      name: "t-sub1",
      kind: TaskKind.AGENT,
      title: "调研子代理协议",
      toolItem: "sub1",
      state: TaskState.RUNNING,
      background: true,
    });
    const afterTurnEnd = deriveRows([user("t1"), bgDoneTool, childThink, text("t1", "已启动后台调研"), end("t1", TurnOutcome.COMPLETED)], idle, [bgTask]);
    expect(kinds(afterTurnEnd)).toEqual(["user", "turn-fold", "subagent", "assistant"]);

    // Once both tool and task complete, subagent folds into TurnFold cleanly.
    const finishedTask = create(TaskSchema, { ...bgTask, state: TaskState.COMPLETED });
    const folded = deriveRows([user("t1"), bgDoneTool, childThink, text("t1", "完成"), end("t1", TurnOutcome.COMPLETED)], idle, [finishedTask]);
    expect(kinds(folded)).toEqual(["user", "turn-fold", "assistant"]);
    const fold = folded[1] as Extract<Row, { kind: "turn-fold" }>;
    expect(kinds(fold.rows)).toEqual(["subagent"]);

    // liveSubagentActivity surfaces the most recent live step (streaming thought or running tool).
    const parentCall = parent.body.case === "tool" ? parent.body.value : undefined;
    expect(liveSubagentActivity([childThink], parentCall, bgTask)).toEqual({
      kind: "thinking",
      text: "思考中：先查看 ACP 驱动代码",
      live: true,
    });
    expect(liveSubagentActivity([childThink, childRead], parentCall, bgTask)).toEqual({
      kind: "tool",
      text: "正在读取 acp.go",
      live: true,
    });
  });
});

describe("summarize", () => {
  it("formats explore groups with file and search counts and switches tense when running", () => {
    const entries = [
      tool("t", ToolKind.READ, "a.ts"),
      tool("t", ToolKind.READ, "a.ts"),
      tool("t", ToolKind.READ, "b.ts"),
      tool("t", ToolKind.SEARCH, "foo"),
    ];
    expect(summarize(entries).summary).toEqual({ verb: "探索了", target: "2 个文件、1 次搜索" });
    expect(summarize([tool("t", ToolKind.READ, "dir/SKILL.md", ToolStatus.RUNNING)]).summary).toEqual({
      verb: "正在探索",
      target: "SKILL.md",
    });
  });

  it("counts an answered approval with the tool it let through", () => {
    const entries = [tool("t", ToolKind.SHELL, "列出当前目录"), approval("t", PromptState.ANSWERED, "allow")];
    expect(summarize(entries).summary).toEqual({ verb: "运行了", target: "列出当前目录" });
  });

  it("never says a turn took 0 seconds", () => {
    expect(formatDuration(0.3)).toBe("1 秒");
    expect(formatDuration(83)).toBe("1 分 23 秒");
  });

  it("formats reasoning with duration when present and without inventing one when absent", () => {
    expect(summarize([thought("t")]).summary).toEqual({ verb: "已思考" });
    expect(summarize([thought("t", 3_000)]).summary).toEqual({ verb: "已思考", target: "3 秒" });
  });

  it("sums diff lines and failures", () => {
    const entries = [
      edit("t", "a.ts", "--- a/a.ts\n+++ b/a.ts\n@@ -1,2 +1,3 @@\n-old\n+new\n+more\n ctx"),
      edit("t", "b.ts", "+x"),
    ];
    expect(summarize(entries)).toEqual({ summary: { verb: "修改了", target: "2 个文件" }, failed: 0, adds: 3, dels: 1 });
    expect(summarize([tool("t", ToolKind.SHELL, "false", ToolStatus.FAILED)]).failed).toBe(1);
  });

  it("formats skill calls and standalone approvals", () => {
    expect(summarize([tool("t", ToolKind.SKILL, "tether-delegation")]).summary).toEqual({
      verb: "使用了",
      target: "tether-delegation",
    });
    expect(summarize([approval("t", PromptState.ANSWERED, "allow")]).summary).toEqual({
      verb: "已允许",
      target: "允许使用 Bash？",
    });
  });
});

describe("diffStat", () => {
  it("counts lines whose text starts with ++ or -- inside a hunk", () => {
    const diff = "--- a/x.ts\n+++ b/x.ts\n@@ -1,3 +1,3 @@\n---i\n+++i\n ctx\n-a\n+b";
    expect(diffStat(diff)).toEqual({ adds: 2, dels: 2 });
  });

  it("skips the headers of each file of a multi-file diff", () => {
    const diff = [
      "diff --git a/a b/a",
      "--- a/a",
      "+++ b/a",
      "@@ -1 +1 @@",
      "-x",
      "+y",
      "diff --git a/b b/b",
      "--- a/b",
      "+++ b/b",
      "@@ -0,0 +1,2 @@",
      "+1",
      "+2",
    ].join("\n");
    expect(diffStat(diff)).toEqual({ adds: 3, dels: 1 });
  });

  it("counts bare added and removed lines with no headers", () => {
    expect(diffStat("+a\n-b\n+c")).toEqual({ adds: 2, dels: 1 });
  });
});

describe("activeTodos", () => {
  it("returns undefined when there are no todos or the latest list is empty", () => {
    expect(activeTodos(undefined)).toBeUndefined();
    expect(activeTodos([user("t1"), text("t1")])).toBeUndefined();
    expect(activeTodos([user("t1"), todos("t1", 1, 3), todos("t1", 0, 0)])).toBeUndefined();
  });

  it("ignores todos before the last real user message while keeping them across watch callbacks", () => {
    expect(activeTodos([user("t1"), todos("t1", 1, 3), user("t2")])).toBeUndefined();

    const watch = item("t2", {
      case: "user",
      value: {
        text: "[tether watch]",
        watchCallbacks: [{ nodeId: "n1", session: "sessions/c1", title: "c1", agent: "claude", outcome: WatchOutcome.COMPLETED }],
      },
    });
    expect(activeTodos([user("t1"), todos("t1", 3, 7), watch])?.label).toBe("本轮步骤 3/7");
  });

  it("ignores subagent todos with a parentToolId", () => {
    const subTodos = create(ItemSchema, {
      id: "sub-todos",
      turn: "t1",
      parentToolId: "sub1",
      body: { case: "todos", value: { todos: [{ text: "子任务", state: TodoState.PENDING }] } },
    });
    expect(activeTodos([user("t1"), subTodos])).toBeUndefined();
    expect(activeTodos([user("t1"), todos("t1", 2, 5), subTodos])?.label).toBe("本轮步骤 2/5");
  });

  it("labels completed lists as 已完成", () => {
    const res = activeTodos([user("t1"), todos("t1", 1, 7), todos("t1", 7, 7)]);
    expect(res?.label).toBe("已完成 7/7");
    expect(res?.todos).toHaveLength(7);
  });
});
