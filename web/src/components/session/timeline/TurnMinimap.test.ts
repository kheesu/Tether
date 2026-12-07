import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { ItemSchema } from "@tether/proto/node/v1/item";

import { extractMinimapTurns, plainSnippet, tickAt } from "./TurnMinimap";

type Body = MessageInitShape<typeof ItemSchema>["body"];
const item = (id: string, turn: string, body: Body) => create(ItemSchema, { id, turn, body });

describe("plainSnippet", () => {
  it("drops headings, emphasis, inline code and link targets", () => {
    expect(plainSnippet("## **修复** `Timeline.tsx` 的 [滚动](https://x.dev/a) 问题")).toBe("修复 Timeline.tsx 的 滚动 问题");
  });

  it("skips fences and rules for the first line with text", () => {
    expect(plainSnippet("```ts\nconst a = 1;\n```")).toBe("const a = 1;");
    expect(plainSnippet("---\n\n> - [x] 已完成第一步")).toBe("已完成第一步");
  });

  it("keeps underscores inside words and images by their alt text", () => {
    expect(plainSnippet("改 snake_case_name 与 _重点_")).toBe("改 snake_case_name 与 重点");
    expect(plainSnippet("![截图](shot.png) 见上")).toBe("截图 见上");
  });

  it("cuts long lines with an ellipsis", () => {
    expect(plainSnippet("一".repeat(10), 5)).toBe("一一一一…");
  });
});

describe("extractMinimapTurns", () => {
  it("previews each turn's message and answer as plain text", () => {
    const turns = extractMinimapTurns(
      [
        item("u1", "t1", { case: "user", value: { text: "**看看** `a.ts`" } }),
        item("a1", "t1", { case: "text", value: { text: "# 结论\n没问题" } }),
      ],
      2,
    );
    expect(turns).toEqual([
      { index: 3, turnId: "t1", anchorItemId: "u1", userSnippet: "看看 a.ts", assistantSnippet: "结论", failed: false },
    ]);
  });
});

describe("tickAt", () => {
  // Ticks are 8px tall, 6px apart, under 10px of padding.
  it("maps a point to the nearest tick", () => {
    expect(tickAt(0, 0, 50)).toBe(0);
    expect(tickAt(14, 0, 50)).toBe(0);
    expect(tickAt(24, 0, 50)).toBe(1);
    expect(tickAt(10 + 14 * 7 + 4, 0, 50)).toBe(7);
  });

  it("counts the ticks scrolled past", () => {
    expect(tickAt(24, 14 * 20, 50)).toBe(21);
  });

  it("stays within the ticks", () => {
    expect(tickAt(-40, 0, 5)).toBe(0);
    expect(tickAt(5000, 0, 5)).toBe(4);
  });
});
