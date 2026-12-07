import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { ItemSchema, ToolKind, ToolStatus } from "@tether/proto/node/v1/item";

import { latestTurnSteps, subagentStatusLine } from "./subagentStatus";

describe("subagentStatusLine", () => {
  it("goes from starting up through the running step to how it ended", () => {
    expect(subagentStatusLine("running", [], false, "")).toBe("启动中");
    const thinking = create(ItemSchema, { id: "r1", body: { case: "reasoning", value: { text: "deciding", streaming: true } } });
    expect(subagentStatusLine("running", [thinking], false, "")).toBe("正在规划下一步");
    const shell = create(ItemSchema, {
      id: "sh1",
      body: {
        case: "tool",
        value: {
          name: "Bash",
          kind: ToolKind.SHELL,
          title: "List workspace root entries",
          status: ToolStatus.RUNNING,
          detail: { case: "shell", value: { command: "ls -la" } },
        },
      },
    });
    expect(subagentStatusLine("running", [thinking, shell], false, "")).toBe("正在运行 List workspace root entries");
    expect(subagentStatusLine("stopped", [shell], false, "")).toBe("已停止");

    const u1 = create(ItemSchema, { id: "u1", body: { case: "user", value: { text: "t1" } } });
    const u2 = create(ItemSchema, { id: "u2", body: { case: "user", value: { text: "t2" } } });
    expect(latestTurnSteps([u1, shell, u2, thinking])).toEqual([thinking]);
  });
});
