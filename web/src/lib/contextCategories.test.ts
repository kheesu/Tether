import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { ContextCategoryKind, ContextUsageSchema } from "@tether/proto/node/v1/session";

import { breakdown, categoryLook } from "./contextCategories";

describe("categoryLook", () => {
  it("titles the ids it knows and keeps the agent's name for others", () => {
    expect(categoryLook({ id: "messages", name: "Messages" })).toMatchObject({ title: "消息", color: "var(--ctx-messages)" });
    expect(categoryLook({ id: "compact_buffer", name: "" }).title).toBe("自动压缩缓冲区");
    expect(categoryLook({ id: "plugins", name: "Plugins" })).toEqual({ title: "Plugins", color: "var(--ctx-other)" });
  });
});

describe("breakdown", () => {
  const usage = create(ContextUsageSchema, {
    usedTokens: 324_000n,
    windowTokens: 800_000n,
    categories: [
      { id: "messages", tokens: 225_000n, kind: ContextCategoryKind.USED },
      { id: "mcp_tools", tokens: 60_000n, kind: ContextCategoryKind.USED, count: 117 },
      { id: "mcp_tools_deferred", name: "MCP tools (deferred)", tokens: 9_000n, kind: ContextCategoryKind.DEFERRED, count: 3 },
      { id: "free_space", tokens: 443_000n, kind: ContextCategoryKind.FREE },
      { id: "autocompact_buffer", tokens: 33_000n, kind: ContextCategoryKind.BUFFER },
      { id: "memory_files", tokens: 114n, kind: ContextCategoryKind.USED, count: 2, files: [{ path: "/w/CLAUDE.md", tokens: 100n }] },
    ],
  });

  it("groups used categories, the buffer and the free space, and leaves deferred out", () => {
    const b = breakdown(usage);
    expect(b.used.map((r) => r.title)).toEqual(["消息", "MCP工具", "记忆文件"]);
    expect(b.buffer.map((r) => r.title)).toEqual(["自动压缩缓冲区"]);
    expect(b.free.map((r) => r.title)).toEqual(["可用空间"]);
    expect(b.counted.map((r) => [r.title, r.count])).toEqual([
      ["MCP工具", 117],
      ["记忆文件", 2],
    ]);
  });

  it("measures each category against the window", () => {
    const messages = breakdown(usage).used[0]!;
    expect(messages.tokens).toBe(225_000);
    expect(messages.share).toBeCloseTo(0.28125);
  });
});
