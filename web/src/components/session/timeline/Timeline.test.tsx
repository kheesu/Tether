import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { durationFromMs, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";

import { NodeSchema } from "@tether/proto/hub/v1/node";
import {
  ItemSchema,
  PromptKind,
  PromptOptionKind,
  PromptState,
  ToolKind,
  ToolStatus,
  TurnOutcome,
  WatchOutcome,
} from "@tether/proto/node/v1/item";
import { SessionSchema, SessionState, TaskSchema, TaskState } from "@tether/proto/node/v1/session";

import { resetSettings, setSetting } from "~/lib/settings";
import { resetAppStore, useAppStore } from "~/state/store";

import { followsEnd, Timeline } from "./Timeline";
import { WorkingRow } from "./WorkingRow";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children, to, params, className }: { children: React.ReactNode; to: string; params?: Record<string, string>; className?: string }) => (
    <a href={params ? `${to}:${params.node}/${params.session}` : to} className={className}>
      {children}
    </a>
  ),
}));
vi.mock("~/rpc/client", () => ({ nodeApi: () => ({ sessions: {} }) }));
vi.mock("~/state/store", async (importOriginal) => {
  const actual = await importOriginal<typeof import("~/state/store")>();
  return {
    ...actual,
    // renderToStaticMarkup invokes Zustand's getServerSnapshot (initialState); read live state in SSR tests.
    useAppStore: Object.assign(
      <T,>(selector: (s: ReturnType<typeof actual.useAppStore.getState>) => T): T => selector(actual.useAppStore.getState()),
      actual.useAppStore,
    ),
    useTasks: (nodeId: string, sessionName: string) =>
      Object.values(actual.useAppStore.getState().nodes[nodeId]?.tasks ?? {}).filter((t) => t.name.startsWith(`${sessionName}/tasks/`)),
    useDelegatedChildren: (nodeId: string, sessionName: string) => {
      const children: { nodeId: string; session: (typeof actual.useAppStore.getState extends () => infer S ? S : never)["nodes"][string]["sessions"][string] }[] = [];
      for (const [childNode, data] of Object.entries(actual.useAppStore.getState().nodes)) {
        for (const session of Object.values(data.sessions)) {
          const parent = session.parent;
          if (parent?.session === sessionName && (parent.nodeId || childNode) === nodeId) {
            children.push({ nodeId: childNode, session });
          }
        }
      }
      return children;
    },
  };
});

type Body = MessageInitShape<typeof ItemSchema>["body"];
let seq = 0;
const item = (turn: string, body: Body) =>
  create(ItemSchema, { id: `i${++seq}`, turn, createTime: timestampFromMs(Date.UTC(2026, 10, 29, 8, 0, seq)), body });

const render = (state: SessionState, items: ReturnType<typeof item>[], plan = false) =>
  renderToStaticMarkup(
    <Timeline
      nodeId="n1"
      session={create(SessionSchema, { name: "sessions/s1", state, plan })}
      agent={undefined}
      items={items}
      onAnswer={async () => true}
      earlier={0}
      onLoadEarlier={async () => undefined}
      bottomInset={120}
    />,
  );

describe("Timeline", () => {
  it("folds a finished turn behind its duration and keeps the answer", () => {
    const html = render(SessionState.IDLE, [
      item("t1", { case: "user", value: { text: "列出文件" } }),
      item("t1", { case: "tool", value: { name: "Bash", kind: ToolKind.SHELL, title: "ls", status: ToolStatus.COMPLETED } }),
      item("t1", { case: "text", value: { text: "有三个文件" } }),
      item("t1", { case: "turnEnd", value: { outcome: TurnOutcome.COMPLETED, duration: durationFromMs(83_000) } }),
    ]);
    expect(html).toContain("列出文件");
    expect(html).toContain("已工作 1 分 23 秒");
    expect(html).toContain("有三个文件");
    expect(html).not.toContain("运行了");
  });

  it("marks a pending approval as answered below, and shows the working row", () => {
    const html = render(SessionState.RUNNING, [
      item("t1", { case: "user", value: { text: "装依赖" } }),
      item("t1", {
        case: "tool",
        value: { name: "Bash", kind: ToolKind.SHELL, title: "pnpm i", status: ToolStatus.RUNNING, detail: { case: "shell", value: { command: "pnpm i" } } },
      }),
      item("t1", {
        case: "prompt",
        value: {
          kind: PromptKind.TOOL_APPROVAL,
          state: PromptState.PENDING,
          title: "允许使用 Bash？",
          body: "```sh\npnpm i\n```",
          options: [
            { id: "allow", label: "仅允许本次", kind: PromptOptionKind.ALLOW_ONCE },
            { id: "always", label: "本会话内总是允许", kind: PromptOptionKind.ALLOW_ALWAYS },
            { id: "exec", label: "总是允许同类命令（pnpm …）", kind: PromptOptionKind.ALLOW_ALWAYS },
            { id: "deny", label: "拒绝", kind: PromptOptionKind.DENY },
          ],
        },
      }),
    ]);
    expect(html).toContain("正在运行");
    expect(html).toContain("pnpm i");
    expect(html).toContain("需要批准：允许使用 Bash？");
    // Answered only in the card over the composer: here no buttons to answer it twice.
    expect(html).toContain("等待批准 · 前往下方确认");
    expect(html).not.toContain("仅允许本次");
    expect(html).not.toContain("本会话内总是允许");
    expect(html).toContain("正在规划下一步");
    expect(html).not.toContain("working-mark");
  });

  it("shows the shimmering working row for each phase", () => {
    expect(renderToStaticMarkup(<WorkingRow phase="thinking" />)).toContain("正在思考");
    expect(renderToStaticMarkup(<WorkingRow phase="planning" />)).toContain("正在规划下一步");
    expect(renderToStaticMarkup(<WorkingRow phase="waiting-subagent" />)).toContain("等待子代理");
  });

  it("leaves thoughts out when the settings say so", () => {
    const held = new Map<string, string>();
    vi.stubGlobal("window", {
      localStorage: { getItem: (k: string) => held.get(k) ?? null, setItem: (k: string, v: string) => void held.set(k, v), removeItem: () => {} },
    });
    const items = [
      item("t1", { case: "user", value: { text: "想一想" } }),
      item("t1", { case: "reasoning", value: { text: "先看目录结构", duration: durationFromMs(2_000) } }),
    ];
    const shown = render(SessionState.IDLE, items);
    expect(shown).toContain("已思考");
    expect(shown).toContain("2 秒");
    setSetting("showReasoning", false);
    expect(render(SessionState.IDLE, items)).not.toContain("已思考");
    resetSettings();
    vi.unstubAllGlobals();
  });

  it("keeps a running turn flat and groups consecutive explore tools with live tense", () => {
    const html = render(SessionState.RUNNING, [
      item("t1", { case: "user", value: { text: "检查代码" } }),
      item("t1", { case: "reasoning", value: { text: "**先看前端组件**\n检查 Composer 和 FilesPane", duration: durationFromMs(1_000) } }),
      item("t1", { case: "tool", value: { name: "Read", kind: ToolKind.READ, title: "Composer.tsx", status: ToolStatus.COMPLETED } }),
      item("t1", { case: "tool", value: { name: "Read", kind: ToolKind.READ, title: "FilesPane.tsx", status: ToolStatus.COMPLETED } }),
      item("t1", { case: "tool", value: { name: "Read", kind: ToolKind.READ, title: "raw.go", status: ToolStatus.RUNNING } }),
    ]);
    expect(html).toContain("已思考");
    expect(html).toContain("正在探索");
    expect(html).toContain("3 个文件");
    expect(html).toContain('aria-expanded="false"');
    expect(html).not.toContain("Composer.tsx");
    expect(html).toContain("正在规划下一步");
  });

  it("offers to carry out the latest plan once a plan-mode turn rests", () => {
    const items = [
      item("t1", { case: "user", value: { text: "先规划" } }),
      item("t1", { case: "text", value: { text: "1. 改 a.ts", plan: true } }),
      item("t1", { case: "turnEnd", value: { outcome: TurnOutcome.COMPLETED } }),
    ];
    expect(render(SessionState.IDLE, items, true)).toContain("按计划执行");
    expect(render(SessionState.IDLE, items, false)).not.toContain("按计划执行");
  });

  it("renders subagents-finished header for watch callback turns, handoff banner, and turn handoff action", () => {
    const html = renderToStaticMarkup(
      <Timeline
        nodeId="n1"
        session={create(SessionSchema, {
          name: "sessions/s2",
          state: SessionState.IDLE,
          handoff: {
            sourceNodeId: "mac",
            sourceSession: "sessions/s1",
            sourceAgent: "claude",
            targetAgent: "codex",
            cutoffTurn: 3,
            sourceTotalTurns: 5,
            includedTurns: 3,
            omittedTurns: 0,
            preview: "handoff preview",
          },
        })}
        agent={undefined}
        items={[
          item("t1", {
            case: "user",
            value: {
              text: "[tether watch] child done",
              watchCallbacks: [
                {
                  nodeId: "vps-89",
                  session: "sessions/c1",
                  title: "修复后端接口",
                  agent: "codex",
                  outcome: WatchOutcome.COMPLETED,
                  note: "tests passed",
                },
              ],
            },
          }),
          item("t1", { case: "text", value: { text: "已收到回调" } }),
          item("t1", { case: "turnEnd", value: { outcome: TurnOutcome.COMPLETED, duration: durationFromMs(5_000) } }),
        ]}
        onAnswer={async () => true}
        onHandoff={() => undefined}
        earlier={0}
        onLoadEarlier={async () => undefined}
        bottomInset={120}
      />,
    );
    expect(html).toContain("已交接第 3/5 轮上下文");
    expect(html).toContain("源会话");
    expect(html).toContain("已完成 1 个子代理");
    expect(html).toContain("修复后端接口");
    expect(html).not.toContain("已工作");
    expect(html).toContain("从第 1 轮交接上下文");
  });

  it("numbers turns on from the earlier turns it lacks, past notices outside turns", () => {
    const html = renderToStaticMarkup(
      <Timeline
        nodeId="n1"
        session={create(SessionSchema, { name: "sessions/s3", state: SessionState.IDLE })}
        agent={undefined}
        items={[
          create(ItemSchema, { id: "restart", createTime: timestampFromMs(Date.UTC(2026, 10, 29, 8, 0, 0)), body: { case: "notice", value: { text: "节点重启，上一轮对话已中断" } } }),
          item("t4", { case: "user", value: { text: "继续" } }),
          item("t4", { case: "turnEnd", value: { outcome: TurnOutcome.COMPLETED, duration: durationFromMs(1_000) } }),
        ]}
        earlier={3}
        onLoadEarlier={async () => undefined}
        onAnswer={async () => true}
        onHandoff={() => undefined}
        bottomInset={120}
      />,
    );
    expect(html).toContain("显示更早的 3 轮对话");
    expect(html).toContain("从第 4 轮交接上下文");
  });

  it("renders a native subagent as its title, type and what it does now, its steps kept for the overlay", () => {
    const subParent = create(ItemSchema, {
      id: "sub-card-1",
      turn: "t1",
      createTime: timestampFromMs(Date.UTC(2026, 10, 29, 8, 0, 1)),
      body: {
        case: "tool",
        value: {
          name: "Agent",
          kind: ToolKind.TASK,
          title: "排查权限审批流",
          status: ToolStatus.RUNNING,
          detail: {
            case: "subagent",
            value: {
              subagentType: "Explore",
              model: "claude-haiku-4-5",
              prompt: "检查 acp/permissions.go 与 PendingPromptPanel.tsx",
              tokens: 3400n,
              toolUses: 2,
              background: true,
            },
          },
        },
      },
    });
    const childThink = create(ItemSchema, {
      id: "sub-child-think",
      turn: "t1",
      parentToolId: "sub-card-1",
      createTime: timestampFromMs(Date.UTC(2026, 10, 29, 8, 0, 2)),
      body: { case: "reasoning", value: { text: "正在对比 ACP 和 Claude 的权限规则", streaming: true } },
    });
    const childTool = create(ItemSchema, {
      id: "sub-child-tool",
      turn: "t1",
      parentToolId: "sub-card-1",
      createTime: timestampFromMs(Date.UTC(2026, 10, 29, 8, 0, 3)),
      body: { case: "tool", value: { name: "Read", kind: ToolKind.READ, title: "permissions.go", status: ToolStatus.COMPLETED } },
    });

    const items = [item("t1", { case: "user", value: { text: "并行分析权限系统" } }), subParent, childThink, childTool];

    const html = render(SessionState.RUNNING, items);
    expect(html).toContain("Explore");
    expect(html).toContain("排查权限审批流");
    expect(html).toContain("正在规划下一步");
    expect(html).not.toContain("permissions.go");
  });

  describe("WatchTurnRow NEEDS_INPUT and STALLED live state", () => {
    afterEach(() => {
      resetAppStore();
    });

    const putChild = (nodeId: string, sessionName: string, attention: boolean, state = SessionState.RUNNING) => {
      const prev = useAppStore.getState();
      const existing = prev.nodes[nodeId];
      useAppStore.setState({
        nodes: {
          ...prev.nodes,
          [nodeId]: {
            node: existing?.node ?? create(NodeSchema, { name: `nodes/${nodeId}` }),
            agents: existing?.agents ?? [],
            workspaces: existing?.workspaces ?? {},
            terminals: existing?.terminals ?? {},
            browserTabs: existing?.browserTabs ?? {},
            tasks: existing?.tasks ?? {},
            settings: existing?.settings,
            rateLimits: existing?.rateLimits ?? {},
            sessions: {
              ...existing?.sessions,
              [sessionName]: create(SessionSchema, { name: sessionName, state, attention }),
            },
          },
        },
      });
    };

    const needsInputItem = (turn: string, nodeId: string, session: string, title: string, note: string) =>
      item(turn, {
        case: "user",
        value: {
          text: `[tether watch] ${note}`,
          watchCallbacks: [{ nodeId, session, title, agent: "claude", outcome: WatchOutcome.NEEDS_INPUT, note }],
        },
      });

    it("shows live waiting status only for the latest callback when child attention is true, and adapts when parent is running", () => {
      putChild("n1", "sessions/c1", true);
      const items = [needsInputItem("t1", "", "sessions/c1", "实现单测", "允许运行 pnpm test？")];

      const idleHtml = render(SessionState.IDLE, items);
      expect(idleHtml).toContain("等待回答");
      expect(idleHtml).toContain("text-warning-foreground");
      expect(idleHtml).not.toContain("已处理");

      const runningHtml = render(SessionState.RUNNING, items);
      expect(runningHtml).toContain("主代理处理中");
      expect(runningHtml).toContain("text-warning-foreground");
    });

    it("transitions to muted resolved state once child attention becomes false", () => {
      putChild("n1", "sessions/c1", false);
      const items = [needsInputItem("t1", "", "sessions/c1", "实现单测", "允许运行 pnpm test？")];

      const html = render(SessionState.IDLE, items);
      expect(html).toContain("已处理");
      expect(html).toContain("text-muted-foreground");
      expect(html).not.toContain("等待回答");
      expect(html).not.toContain("text-warning-foreground");
    });

    it("marks superseded NEEDS_INPUT callbacks as resolved while keeping only the latest live", () => {
      putChild("vps-89", "sessions/c2", true);
      const items = [
        needsInputItem("t1", "vps-89", "sessions/c2", "远端构建", "第一次确认"),
        item("t1", { case: "text", value: { text: "已代答第一次" } }),
        item("t1", { case: "turnEnd", value: { outcome: TurnOutcome.COMPLETED } }),
        needsInputItem("t2", "vps-89", "sessions/c2", "远端构建", "第二次确认"),
      ];

      const html = render(SessionState.IDLE, items);
      expect(html).toContain("第一次确认");
      expect(html).toContain("第二次确认");
      expect(html).toContain("已处理");
      expect(html).toContain("等待回答");
      expect(html.match(/等待回答/g)).toHaveLength(1);
      expect(html.match(/已处理/g)).toHaveLength(1);
    });

    it("resolves earlier NEEDS_INPUT once a subsequent COMPLETED callback exists for the same child", () => {
      putChild("n1", "sessions/c3", true);
      const items = [
        needsInputItem("t1", "", "sessions/c3", "后台任务", "请求执行命令"),
        item("t1", { case: "turnEnd", value: { outcome: TurnOutcome.COMPLETED } }),
        item("t2", {
          case: "user",
          value: {
            text: "[tether watch] done",
            watchCallbacks: [
              { nodeId: "", session: "sessions/c3", title: "后台任务", agent: "claude", outcome: WatchOutcome.COMPLETED, note: "ok" },
            ],
          },
        }),
      ];

      const html = render(SessionState.IDLE, items);
      expect(html).toContain("已处理");
      expect(html).toContain("已完成 1 个子代理");
      expect(html).not.toContain("等待回答");
      expect(html).not.toContain("text-warning-foreground");
    });

    it("shows neutral past-tense text when the child session no longer exists", () => {
      const items = [needsInputItem("t1", "vps-89", "sessions/deleted", "已删除子会话", "允许执行？")];

      const html = render(SessionState.IDLE, items);
      expect(html).toContain("已请求确认");
      expect(html).toContain("text-muted-foreground");
      expect(html).not.toContain("等待回答");
      expect(html).not.toContain("text-warning-foreground");
    });

    it("renders STALLED watch callbacks with warning tone and preserves note without leaking detail", () => {
      const items = [
        item("t1", {
          case: "user",
          value: {
            text: "[tether watch] stalled",
            watchCallbacks: [
              {
                nodeId: "",
                session: "sessions/c4",
                title: "长时间编译",
                agent: "claude",
                outcome: WatchOutcome.STALLED,
                note: "release-check",
                detail: "15 分钟没有新进展",
              },
            ],
          },
        }),
      ];

      const html = render(SessionState.IDLE, items);
      expect(html).toContain("长时间无进展");
      expect(html).toContain("text-warning-foreground");
      expect(html).toContain("release-check");
      expect(html).not.toContain("15 分钟没有新进展");
    });
  });

  describe("following the end", () => {
    it("lets go as soon as the reader moves up, however little", () => {
      expect(followsEnd(true, 990, 1000, 10)).toBe(false);
    });

    it("keeps hold while output pushes the end away and nothing moved", () => {
      expect(followsEnd(true, 1000, 1000, 300)).toBe(true);
    });

    it("keeps hold on the way down to the end after 回到底部, and takes it on reaching the end", () => {
      expect(followsEnd(true, 400, 200, 600)).toBe(true);
      expect(followsEnd(false, 400, 200, 600)).toBe(false);
      expect(followsEnd(false, 960, 900, 20)).toBe(true);
    });

    it("keeps hold when content shrinking under the view pulls it up to the end", () => {
      expect(followsEnd(true, 700, 1000, 0)).toBe(true);
    });
  });

  it("opens the work group and the entry a search jumps to, each entry addressable", () => {
    const items = [
      item("t1", { case: "user", value: { text: "跑测试" } }),
      item("t1", { case: "tool", value: { name: "Bash", kind: ToolKind.SHELL, title: "pnpm lint", status: ToolStatus.COMPLETED, output: "lint ok" } }),
      item("t1", {
        case: "tool",
        value: { name: "Bash", kind: ToolKind.SHELL, title: "pnpm test", status: ToolStatus.COMPLETED, output: "needle in the output" },
      }),
    ];
    const target = items[2]!.id;
    const html = renderToStaticMarkup(
      <Timeline
        nodeId="n1"
        session={create(SessionSchema, { name: "sessions/s4", state: SessionState.IDLE })}
        agent={undefined}
        items={items}
        onAnswer={async () => true}
        earlier={0}
        onLoadEarlier={async () => undefined}
        scrollTarget={{ itemId: target, nonce: 1 }}
        bottomInset={120}
      />,
    );
    expect(html).toContain(`data-item-id="${target}"`);
    expect(html).toContain(`data-item-id="${items[1]!.id}"`);
    expect(html).toContain("needle in the output");
    expect(html).not.toContain("lint ok");
  });

  it("never shows a disabled rewind on a turn at rest while the next turn runs", () => {
    const items = [
      item("t1", { case: "user", value: { text: "第一轮" } }),
      item("t1", { case: "turnEnd", value: { outcome: TurnOutcome.COMPLETED, duration: durationFromMs(1_000) } }),
      item("t2", { case: "user", value: { text: "第二轮" } }),
    ];
    const html = renderToStaticMarkup(
      <Timeline
        nodeId="n1"
        session={create(SessionSchema, { name: "sessions/s5", state: SessionState.RUNNING })}
        agent={undefined}
        items={items}
        onAnswer={async () => true}
        onRewind={() => undefined}
        earlier={0}
        onLoadEarlier={async () => undefined}
        bottomInset={120}
      />,
    );
    expect(html).toContain("回合运行中不可回滚");
    expect(html).not.toMatch(/(?<![:\w/-])disabled:opacity-40/);
    expect(html).toContain("group-hover/timeline-row:disabled:opacity-40");
  });

  it("offers to stop a running subagent its driver can stop", () => {
    const sub = create(ItemSchema, {
      id: "sub-stop",
      turn: "t1",
      createTime: timestampFromMs(Date.UTC(2026, 10, 29, 8, 0, 1)),
      body: { case: "tool", value: { name: "Agent", kind: ToolKind.TASK, title: "长任务", status: ToolStatus.RUNNING } },
    });
    useAppStore.setState({
      nodes: {
        n1: {
          node: create(NodeSchema, { name: "nodes/n1" }),
          agents: [],
          workspaces: {},
          terminals: {},
          browserTabs: {},
          tasks: {
            "sessions/s6/tasks/a1": create(TaskSchema, {
              name: "sessions/s6/tasks/a1",
              state: TaskState.RUNNING,
              toolItem: "sub-stop",
              stoppable: true,
              createTime: timestampFromMs(Date.UTC(2026, 10, 29, 8, 0, 1)),
            }),
          },
          sessions: {},
          settings: undefined,
          rateLimits: {},
        },
      },
    });
    const html = renderToStaticMarkup(
      <Timeline
        nodeId="n1"
        session={create(SessionSchema, { name: "sessions/s6", state: SessionState.RUNNING })}
        agent={undefined}
        items={[item("t1", { case: "user", value: { text: "派个子代理" } }), sub]}
        onAnswer={async () => true}
        earlier={0}
        onLoadEarlier={async () => undefined}
        bottomInset={120}
      />,
    );
    resetAppStore();
    expect(html).toContain("停止");
  });
});
