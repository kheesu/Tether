import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";

import { FileChangeKind, ItemSchema, ToolStatus, type Item } from "@tether/proto/node/v1/item";

import { sessionOutputs } from "./sessionOutputs";

function edit(ms: number, changes: [string, FileChangeKind][], status = ToolStatus.COMPLETED): Item {
  return create(ItemSchema, {
    id: `i${ms}`,
    createTime: timestampFromMs(ms),
    body: {
      case: "tool",
      value: { name: "Edit", status, detail: { case: "fileChanges", value: { changes: changes.map(([path, kind]) => ({ path, kind })) } } },
    },
  });
}

describe("sessionOutputs", () => {
  it("lists added and changed files once, last touched first", () => {
    const outputs = sessionOutputs([
      edit(1, [["a.md", FileChangeKind.ADD]]),
      edit(2, [["b.go", FileChangeKind.UPDATE]]),
      create(ItemSchema, { id: "u", body: { case: "user", value: { text: "hi" } } }),
      edit(3, [["a.md", FileChangeKind.UPDATE]]),
    ]);
    expect(outputs).toEqual([
      { path: "a.md", time: new Date(3) },
      { path: "b.go", time: new Date(2) },
    ]);
  });

  it("drops deleted files and failed edits", () => {
    const outputs = sessionOutputs([
      edit(1, [["a.md", FileChangeKind.ADD], ["c.ts", FileChangeKind.ADD]]),
      edit(2, [["a.md", FileChangeKind.DELETE]]),
      edit(3, [["d.ts", FileChangeKind.ADD]], ToolStatus.FAILED),
    ]);
    expect(outputs.map((o) => o.path)).toEqual(["c.ts"]);
  });
});
