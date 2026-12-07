import { create } from "@bufbuild/protobuf";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ItemSchema, PromptKind, PromptOptionKind, PromptState, type Item } from "@tether/proto/node/v1/item";

import type { PromptDraft } from "~/state/drafts";

import { pendingPrompts, shownIndex, usePromptSlots, type PromptSlots } from "./PendingPromptPanel";

function question(options = [
  { id: "allow", label: "提交", kind: PromptOptionKind.ALLOW_ONCE },
  { id: "deny", label: "跳过", kind: PromptOptionKind.DENY },
], questions = [
  { question: "用哪种认证？", choices: [{ label: "OAuth" }, { label: "Token" }] },
  { question: "要测试吗？", choices: [{ label: "要" }, { label: "不要" }] },
]): Item {
  return create(ItemSchema, {
    id: "q1",
    body: { case: "prompt", value: { kind: PromptKind.QUESTION, state: PromptState.PENDING, title: "问题", options, questions } },
  });
}

/** Renders the slots once and records what they do to the held draft, the text and the node. */
function probe(item: Item, text = "") {
  const state = { held: undefined as PromptDraft | undefined, text, answers: [] as unknown[][] };
  let slots: PromptSlots & { choose?: (i: number) => void; allow?: () => void; deny?: () => void } = {};
  function Probe() {
    slots = usePromptSlots({
      item,
      agentTitle: "Claude",
      text: state.text,
      setText: (t) => (state.text = t),
      held: state.held,
      setHeld: (f) => (state.held = f(state.held)),
      onAnswer: async (...args) => {
        state.answers.push(args.slice(1));
        return true;
      },
    });
    return null;
  }
  renderToStaticMarkup(<Probe />);
  return { state, slots: () => slots };
}

describe("a question's single choice", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("moves on to the next question after a moment", () => {
    const { state, slots } = probe(question());
    slots().choose!(1);
    expect(state.held?.chosen[0]).toEqual(["Token"]);
    expect(state.held?.index).toBe(0);
    vi.advanceTimersByTime(250);
    expect(state.held?.index).toBe(1);
  });

  it("does not move on once the question is skipped meanwhile", async () => {
    const { state, slots } = probe(question());
    slots().choose!(0);
    const [skip] = (slots().primary as { props: { children: { props: { onClick: () => void } }[] } }).props.children;
    skip!.props.onClick();
    await Promise.resolve();
    vi.advanceTimersByTime(250);
    expect(state.answers).toEqual([["deny"]]);
    expect(state.held?.index).toBe(0);
  });

  it("moves on once when the choice is changed meanwhile", () => {
    const { state, slots } = probe(question());
    slots().choose!(0);
    vi.advanceTimersByTime(100);
    slots().choose!(1);
    vi.advanceTimersByTime(150);
    expect(state.held?.index).toBe(0);
    vi.advanceTimersByTime(100);
    expect(state.held?.index).toBe(1);
  });
});

describe("a question prompt", () => {
  it("submits through the node's default option when it has no submit option", () => {
    const { state, slots } = probe(question([], [{ question: "随便说点？", choices: [] }]), "好的");
    slots().onSubmit!();
    expect(state.answers).toEqual([["", [["好的"]]]]);
  });

  it("with no questions takes the composer's text as its answer", () => {
    const { state, slots } = probe(question(undefined, []), "  用 Token  ");
    expect(slots().placeholder).toBe("写下你的回答");
    slots().onSubmit!();
    expect(state.answers).toEqual([["allow", [], "用 Token"]]);
  });

  it("with no questions does not spend the question on an empty answer", () => {
    const { state, slots } = probe(question(undefined, []), "   ");
    slots().onSubmit!();
    expect(state.answers).toEqual([]);
  });
});

function approval(id: string, state = PromptState.PENDING): Item {
  return create(ItemSchema, {
    id,
    body: {
      case: "prompt",
      value: {
        kind: PromptKind.TOOL_APPROVAL,
        state,
        title: `Bash ${id}`,
        options: [
          { id: "deny", label: "拒绝", kind: PromptOptionKind.DENY },
          { id: "once", label: "允许一次", kind: PromptOptionKind.ALLOW_ONCE },
          { id: "always", label: "始终允许", kind: PromptOptionKind.ALLOW_ALWAYS },
        ],
      },
    },
  });
}

describe("several pending prompts", () => {
  it("are taken oldest first, leaving answered ones out", () => {
    const items = [approval("a"), approval("b", PromptState.ANSWERED), approval("c")];
    expect(pendingPrompts(items).map((it) => it.id)).toEqual(["a", "c"]);
    expect(pendingPrompts(undefined)).toEqual([]);
  });

  it("show the one picked while it waits, then the one taking its place", () => {
    const pending = [approval("a"), approval("b"), approval("c")];
    expect(shownIndex(pending, undefined)).toBe(0);
    expect(shownIndex(pending, { id: "b", at: 1 })).toBe(1);
    // b answered: c moves into its place.
    expect(shownIndex([pending[0]!, pending[2]!], { id: "b", at: 1 })).toBe(1);
    // the last answered: the one before it.
    expect(shownIndex([pending[0]!], { id: "c", at: 2 })).toBe(0);
  });
});

describe("a tool approval", () => {
  it("allows once on Enter and denies on Esc, leaving the composer's text alone", async () => {
    const { state, slots } = probe(approval("a"), "下一条消息的草稿");
    slots().allow!();
    await Promise.resolve();
    expect(state.answers).toEqual([["once"]]);
    expect(state.text).toBe("下一条消息的草稿");
    const denied = probe(approval("b"));
    denied.slots().deny!();
    await Promise.resolve();
    expect(denied.state.answers).toEqual([["deny"]]);
  });

  it("shows where it stands among the approvals waiting, with the way to the others", () => {
    let html = "";
    function Probe() {
      const slots = usePromptSlots({
        item: approval("b"),
        nav: { index: 1, count: 3, go: () => {}, flash: 0 },
        agentTitle: "Claude",
        text: "",
        setText: () => {},
        held: undefined,
        setHeld: () => {},
        onAnswer: async () => true,
      });
      html = renderToStaticMarkup(<>{slots.attached}</>);
      return null;
    }
    renderToStaticMarkup(<Probe />);
    expect(html).toContain("2 / 3");
    expect(html).toContain('aria-label="上一项待处理"');
    expect(html).toContain('aria-label="下一项待处理"');
    expect(html).not.toContain("还有");
  });

  it("collapses to a single back-to-bottom bar without direct approval actions when scrolled away", () => {
    let html = "";
    let slots: PromptSlots & { allow?: () => void; deny?: () => void } = {};
    function Probe() {
      slots = usePromptSlots({
        item: approval("a"),
        nav: { index: 0, count: 2, go: () => {}, flash: 0 },
        agentTitle: "Claude",
        text: "",
        setText: () => {},
        held: undefined,
        setHeld: () => {},
        onAnswer: async () => true,
        onBackToBottom: () => {},
      });
      html = renderToStaticMarkup(<>{slots.attached}</>);
      return null;
    }
    renderToStaticMarkup(<Probe />);
    expect(html).toContain("待批准");
    expect(html).toContain("Bash a");
    expect(html).toContain("1 / 2");
    expect(html).toContain("回到底部并展开");
    expect(html).not.toContain("允许一次");
    expect(html).not.toContain("拒绝");
    expect(slots.allow).toBeUndefined();
    expect(slots.deny).toBeUndefined();
  });
});
