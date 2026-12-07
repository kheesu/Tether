import { create } from "@bufbuild/protobuf";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import { SlashCommandSchema } from "@tether/proto/node/v1/agent";
import { ItemSchema, PromptKind, PromptOptionKind, PromptState } from "@tether/proto/node/v1/item";
import { QueuedMessageSchema, SessionSchema, SessionState } from "@tether/proto/node/v1/session";

import { claude, codex } from "~/lib/__fixtures__/agents";

import { menuKey } from "./CommandMenu";
import { draftOf, updateDraft } from "~/state/drafts";

import { Composer, isSendKey, SessionComposer } from "./Composer";
import { ModelPicker } from "./ModelPicker";
import { usePromptSlots, type PromptSlots } from "./PendingPromptPanel";
import { queueOf, releases, setQueue } from "./queue";

vi.mock("~/components/AgentIcon", () => ({ AgentIcon: (p: { agent: string }) => <i data-agent={p.agent} /> }));
vi.mock("~/rpc/client", () => ({ hub: {}, nodeApi: () => ({ sessions: {} }) }));
// Server rendering reads a zustand store's initial state, so the node's agents come from here.
vi.mock("~/state/store", async (actual) => ({ ...(await actual()), useNode: () => ({ agents: [claude, codex] }) }));
vi.mock("~/lib/fileIcon", () => ({ fileIcon: () => () => null }));
vi.mock("~/lib/git", () => ({}));

const stored = new Map<string, string>();
vi.stubGlobal("sessionStorage", {
  getItem: (k: string) => stored.get(k) ?? null,
  setItem: (k: string, v: string) => stored.set(k, v),
  removeItem: (k: string) => stored.delete(k),
});

const session = create(SessionSchema, {
  name: "sessions/s1",
  agent: "claude",
  model: "claude-opus-5-5[1m]",
  mode: "default",
  state: SessionState.RUNNING,
  options: { effort: "high", fast: "true" },
  context: { usedTokens: 13_600n, windowTokens: 800_000n, costUsd: 0.42 },
});

function prompt(kind: PromptKind, extra: object) {
  return create(ItemSchema, {
    id: "p1",
    body: {
      case: "prompt",
      value: {
        kind,
        state: PromptState.PENDING,
        title: "问题",
        options: [
          { id: "allow", label: "执行", kind: PromptOptionKind.ALLOW_ONCE },
          { id: "allow-always", label: "执行并自动接受编辑", kind: PromptOptionKind.ALLOW_ALWAYS },
          { id: "deny", label: "继续规划", kind: PromptOptionKind.DENY },
        ],
        ...extra,
      },
    },
  });
}

function renderComposer(items: ReturnType<typeof prompt>[]) {
  return renderToStaticMarkup(
    <SessionComposer nodeId="n1" session={session} agent={claude} items={items} onAnswer={async () => true} onReview={() => undefined} />,
  );
}

describe("ModelPicker", () => {
  it("names model, effort and fast on the trigger", () => {
    const html = renderToStaticMarkup(
      <ModelPicker nodeId="n1" agents={[claude, codex]} value={{ agent: "codex", model: "gpt-6-sol", options: {} }} onChange={() => undefined} />,
    );
    expect(html).toContain("GPT-6-Sol");
    expect(html).toContain("Medium");
    expect(html).toContain('aria-label="Fast"');
  });

  it("says when no model is chosen", () => {
    const html = renderToStaticMarkup(
      <ModelPicker nodeId="n1" agents={[]} value={{ agent: "x", model: "", options: {} }} onChange={() => undefined} />,
    );
    expect(html).toContain("默认模型");
  });
});

describe("SessionComposer", () => {
  it("shows the session's model, mode, plan toggle and context ring", () => {
    const html = renderComposer([]);
    expect(html).toContain("Opus 5.5");
    expect(html).toContain("High");
    expect(html).toContain("逐项询问");
    expect(html).toContain("执行");
    expect(html).toContain('aria-label="停止"');
  });

  it("turns a pending question into a panel and a next button", () => {
    const html = renderComposer([
      prompt(PromptKind.QUESTION, {
        questions: [
          { header: "认证", question: "用哪种认证？", choices: [{ label: "OAuth" }, { label: "Token", description: "简单" }] },
          { question: "要测试吗？", multiSelect: true, choices: [{ label: "单测" }] },
        ],
      }),
    ]);
    expect(html).toContain("认证");
    expect(html).toContain("1/2");
    expect(html).toContain("OAuth");
    expect(html).toContain("下一题");
    expect(html).toContain("选一个，或者直接写你的回答");
    expect(html).not.toContain('aria-label="停止"');
  });

  it("turns a pending plan into a panel with execute and keep planning", () => {
    const html = renderComposer([prompt(PromptKind.PLAN, { body: "1. 改代码" })]);
    expect(html).toContain("Claude Code 提出了计划");
    expect(html).toContain("继续规划");
    expect(html).toContain('aria-label="更多执行方式"');
  });

  it("docks a pending tool approval above the composer with single-command and session allow actions", () => {
    const html = renderComposer([
      prompt(PromptKind.TOOL_APPROVAL, {
        title: "允许运行 delegate 命令？",
        body: "```sh\necho hi\n```",
        options: [
          { id: "allow", label: "仅允许本次", kind: PromptOptionKind.ALLOW_ONCE },
          { id: "allow-session", label: "本会话内允许同类命令（git status …）", kind: PromptOptionKind.ALLOW_ALWAYS },
          { id: "deny", label: "拒绝", kind: PromptOptionKind.DENY },
        ],
      }),
    ]);
    expect(html).toContain("需要批准");
    expect(html).toContain("允许运行 delegate 命令？");
    expect(html).toContain("仅允许本次");
    expect(html).toContain("本会话内允许同类命令（git status …）");
    expect(html).toContain("拒绝");
    expect(html).not.toContain("更多");
    expect(html).not.toContain("项待处理");
  });

  it("shows the oldest of several pending tool approvals first, with a 1 / N switcher to the others", () => {
    const p1 = prompt(PromptKind.TOOL_APPROVAL, { title: "第一个命令" });
    const p2 = create(ItemSchema, {
      id: "p2",
      body: {
        case: "prompt",
        value: {
          kind: PromptKind.TOOL_APPROVAL,
          state: PromptState.PENDING,
          title: "第二个命令",
          options: [
            { id: "allow", label: "仅允许本次", kind: PromptOptionKind.ALLOW_ONCE },
            { id: "deny", label: "拒绝", kind: PromptOptionKind.DENY },
          ],
        },
      },
    });
    const html = renderComposer([p1, p2]);
    expect(html).toContain("第一个命令");
    expect(html).not.toContain("第二个命令");
    expect(html).toContain("1 / 2");
  });
});

describe("Composer", () => {
  const key = (k: string, mods: Partial<Record<"shiftKey" | "metaKey" | "ctrlKey", boolean>> = {}) => ({
    key: k,
    shiftKey: false,
    metaKey: false,
    ctrlKey: false,
    ...mods,
  });

  it("sends on Enter and breaks the line on Shift+Enter by default", () => {
    expect(isSendKey(key("Enter"), "enter")).toBe(true);
    expect(isSendKey(key("Enter", { ctrlKey: true }), "enter")).toBe(true);
    expect(isSendKey(key("Enter", { shiftKey: true }), "enter")).toBe(false);
    expect(isSendKey(key("a"), "enter")).toBe(false);
  });

  it("sends only on Ctrl+Enter when set to mod-enter (Node is not a Mac)", () => {
    expect(isSendKey(key("Enter"), "mod-enter")).toBe(false);
    expect(isSendKey(key("Enter", { ctrlKey: true }), "mod-enter")).toBe(true);
    expect(isSendKey(key("Enter", { metaKey: true }), "mod-enter")).toBe(false);
  });

  it("gives Enter to an open menu", () => {
    expect(menuKey("Enter", 2, 5)).toBe("pick");
    expect(menuKey("Tab", 0, 5)).toBe("pick");
    expect(menuKey("ArrowDown", 4, 5)).toBe(0);
    expect(menuKey("ArrowUp", 0, 5)).toBe(4);
    expect(menuKey("Escape", 0, 5)).toBe("close");
    expect(menuKey("a", 0, 5)).toBeNull();
  });

  it("opens the slash menu over a message starting with /", () => {
    const commands = [create(SlashCommandSchema, { name: "compact", description: "压缩对话" }), create(SlashCommandSchema, { name: "deploy", argumentHint: "<env>" })];
    const html = renderToStaticMarkup(
      <Composer placeholder="" running={false} onSend={async () => true} footer={null} text="/" onTextChange={() => undefined} menu={{ nodeId: "n1", workspace: "workspaces/w", commands }} />,
    );
    expect(html).toContain('role="listbox"');
    expect(html).toContain("/compact");
    expect(html).toContain("&lt;env&gt;");
  });

  it("lets a message be sent while running when it can queue it, and shows the queue", () => {
    const html = renderToStaticMarkup(
      <Composer
        placeholder=""
        running
        onSend={async () => true}
        onStop={() => undefined}
        footer={null}
        text="下一步"
        onTextChange={() => undefined}
        queued={{ items: [{ text: "先跑测试" }], onEdit: async () => undefined, onRemove: () => undefined }}
      />,
    );
    expect(html).toContain("排队中");
    expect(html).toContain("先跑测试");
    expect(html).toMatch(/aria-label="发送" aria-disabled="false"/);
  });

  it("shows the attach button and allows sending attachment-only drafts", () => {
    const html = renderToStaticMarkup(
      <Composer
        placeholder=""
        running={false}
        uploadNodeId="n1"
        onSend={async () => true}
        footer={null}
        text=""
        onTextChange={() => undefined}
        attachments={[
          {
            key: "a1",
            name: "shot.png",
            mimeType: "image/png",
            size: 1024,
            uploaded: { id: "att1", name: "shot.png", mimeType: "image/png", size: 1024 },
          },
        ]}
      />,
    );
    expect(html).toContain('aria-label="添加图片或文件"');
    expect(html).toContain("/nodes/n1/attachments/att1");
    expect(html).toMatch(/aria-label="发送" aria-disabled="false"/);
  });

  it("keeps send disabled while running without a queue", () => {
    const html = renderToStaticMarkup(
      <Composer placeholder="" running onSend={async () => true} footer={null} text="下一步" onTextChange={() => undefined} />,
    );
    expect(html).toMatch(/aria-label="发送" aria-disabled="true"/);
  });

  it("shows parsed delegation chips above the textarea", () => {
    const html = renderToStaticMarkup(
      <Composer
        placeholder=""
        running={false}
        onSend={async () => true}
        footer={null}
        text="请让 [#Codex · Mac](tether-delegate://mac/codex) 跑一下测试"
        onTextChange={() => undefined}
      />,
    );
    expect(html).toContain("#Codex · Mac");
    expect(html).toContain('aria-label="移除 Codex · Mac"');
  });
});

describe("queue", () => {
  it("releases a message when a turn ends well and holds it when the turn failed or was stopped", () => {
    expect(releases(SessionState.RUNNING, SessionState.IDLE, false)).toBe(true);
    expect(releases(SessionState.RUNNING, SessionState.IDLE, true)).toBe(false);
    expect(releases(SessionState.RUNNING, SessionState.FAILED, false)).toBe(false);
    expect(releases(SessionState.IDLE, SessionState.IDLE, false)).toBe(false);
    expect(releases(SessionState.RUNNING, SessionState.RUNNING, false)).toBe(false);
  });

  it("keeps each session's queue in sessionStorage", () => {
    setQueue("n1/sessions/a", [{ text: "一" }, { text: "二" }]);
    expect(stored.get("tether:queue:n1/sessions/a")).toBe('[{"text":"一"},{"text":"二"}]');
    expect(queueOf("n1/sessions/a")).toEqual([{ text: "一" }, { text: "二" }]);
    setQueue("n1/sessions/a", []);
    expect(stored.has("tether:queue:n1/sessions/a")).toBe(false);
    // Legacy string[] format in sessionStorage still upgrades cleanly.
    stored.set("tether:queue:n1/sessions/b", '["刷新前写的"]');
    expect(queueOf("n1/sessions/b")).toEqual([{ text: "刷新前写的" }]);
  });

  it("shows the session's server-side queue over its composer with steer action", () => {
    const withQueue = create(SessionSchema, {
      ...session,
      queuedMessages: [create(QueuedMessageSchema, { id: "q1", text: "跑一下测试" })],
    });
    const html = renderToStaticMarkup(
      <SessionComposer nodeId="n1" session={withQueue} agent={claude} items={[]} onAnswer={async () => true} onReview={() => undefined} />,
    );
    expect(html).toContain("跑一下测试");
    expect(html).toContain("立即插话");
    expect(html).toContain("继续输入（回车排队，Alt+Enter 立即插话）");
  });
});

/** The onClick of the first element in a React tree whose text is label. */
function clickable(node: unknown, label: string): (() => void) | undefined {
  if (Array.isArray(node)) {
    for (const n of node) {
      const found = clickable(n, label);
      if (found) return found;
    }
    return undefined;
  }
  if (typeof node !== "object" || node === null || !("props" in node)) return undefined;
  const props = (node as { props: { children?: unknown; onClick?: () => void } }).props;
  if (props.children === label && props.onClick) return props.onClick;
  return clickable(props.children, label);
}

describe("SessionComposer's draft", () => {
  it("is the one held for the session, so it outlives the view", () => {
    updateDraft("n1/sessions/s1", (d) => ({ ...d, text: "切走之前写的话" }));
    expect(renderComposer([])).toContain("切走之前写的话");
    updateDraft("n1/sessions/s1", (d) => ({ ...d, text: "" }));
  });

  it("stays when a tool call is approved", async () => {
    const approval = prompt(PromptKind.TOOL_APPROVAL, { title: "Bash", body: "rm -rf build" });
    let text = "批准之前写的草稿";
    let slots: PromptSlots = {};
    function Probe() {
      slots = usePromptSlots({
        item: approval,
        agentTitle: "Claude",
        text,
        setText: (t) => (text = t),
        held: undefined,
        setHeld: () => undefined,
        onAnswer: async () => (answered = true),
      });
      return null;
    }
    let answered = false;
    renderToStaticMarkup(<Probe />);
    clickable(slots.attached, "执行")!();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(answered).toBe(true);
    expect(text).toBe("批准之前写的草稿");
  });
});

describe("draft scope", () => {
  it("is per session", () => {
    updateDraft("n1/sessions/a", (d) => ({ ...d, text: "a" }));
    expect(draftOf("n1/sessions/b").text).toBe("");
    updateDraft("n1/sessions/a", (d) => ({ ...d, text: "" }));
  });
});
