import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";

import { ItemsChangedSchema } from "@tether/proto/node/v1/event";
import { ItemSchema } from "@tether/proto/node/v1/item";

import { applyItems } from "./timeline";

const item = (id: string, at: number) => create(ItemSchema, { id, createTime: timestampFromMs(at), body: { case: "text", value: { text: id } } });

describe("applyItems", () => {
  const upsert = create(ItemsChangedSchema, { rev: 2n, upsert: [item("old", 5), item("new", 20)] });

  it("keeps out of a timeline without its earlier turns the items made before its first", () => {
    const step = applyItems({ rev: 1n, items: [item("first", 10)], earlier: 2 }, upsert);
    if (typeof step === "string") throw new Error(step);
    expect(step.timeline.items.map((it) => it.id)).toEqual(["first", "new"]);
    expect(step.timeline.earlier).toBe(2);
  });

  it("takes every item it lacks into a whole timeline", () => {
    const step = applyItems({ rev: 1n, items: [item("first", 10)], earlier: 0 }, upsert);
    if (typeof step === "string") throw new Error(step);
    expect(step.timeline.items.map((it) => it.id)).toEqual(["first", "old", "new"]);
  });
});
