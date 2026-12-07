import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { ItemSchema, ToolKind, ToolStatus } from "@tether/proto/node/v1/item";

import { matchIndex, searchMatches } from "./TimelineSearchBar";

type Body = MessageInitShape<typeof ItemSchema>["body"];
const item = (id: string, body: Body, parentToolId = "") => create(ItemSchema, { id, turn: "t1", parentToolId, body });

describe("searchMatches", () => {
  const items = [
    item("u", { case: "user", value: { text: "查一下 Token 用量" } }),
    item("r", { case: "reasoning", value: { text: "先看 token 统计" } }),
    item("sub", { case: "tool", value: { name: "Agent", kind: ToolKind.TASK, title: "子代理", status: ToolStatus.RUNNING } }),
    item("sr", { case: "reasoning", value: { text: "子代理在想 token" } }, "sub"),
    item("t", { case: "tool", value: { name: "Bash", kind: ToolKind.SHELL, title: "grep", output: "TOKEN=1" } }),
  ];

  it("finds the query in any case across messages, thoughts and tool output", () => {
    expect(searchMatches(items, " token ", true)).toEqual(["u", "r", "sr", "t"]);
  });

  it("leaves out the thoughts the timeline hides, but not a subagent's", () => {
    expect(searchMatches(items, "token", false)).toEqual(["u", "sr", "t"]);
  });

  it("finds nothing for a blank query", () => {
    expect(searchMatches(items, "  ", true)).toEqual([]);
  });
});

describe("matchIndex", () => {
  it("follows the selected match when earlier turns load in front of it", () => {
    expect(matchIndex(["a", "b", "c"], { id: "b", at: 1 })).toBe(1);
    expect(matchIndex(["x", "y", "a", "b", "c"], { id: "b", at: 1 })).toBe(3);
  });

  it("keeps the place within the matches once the selected one is gone", () => {
    expect(matchIndex(["a", "b"], { id: "z", at: 3 })).toBe(1);
    expect(matchIndex(["a", "b", "c"], { id: "z", at: 1 })).toBe(1);
  });

  it("is -1 with nothing selected or nothing matched", () => {
    expect(matchIndex(["a"], undefined)).toBe(-1);
    expect(matchIndex([], { id: "a", at: 0 })).toBe(-1);
  });
});
