import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";

import { TaskSchema, TaskState } from "@tether/proto/node/v1/session";

import { clearedThrough, finishedTasks } from "./tasks";

const task = (name: string, end: number, state = TaskState.COMPLETED) =>
  create(TaskSchema, { name, state, createTime: timestampFromMs(end - 10), endTime: timestampFromMs(end) });

describe("clearing finished tasks", () => {
  it("lists the finished ones latest first", () => {
    const tasks = [task("a", 1000), task("b", 3000), task("c", 2000), task("r", 0, TaskState.RUNNING)];
    expect(finishedTasks(tasks, 0).map((t) => t.name)).toEqual(["b", "c", "a"]);
  });

  it("clears through the node's latest end, whatever this device's clock says", () => {
    // The node's clock runs an hour behind this device's.
    const before = [task("a", 1000), task("b", 2000)];
    const at = clearedThrough(finishedTasks(before, 0));
    expect(at).toBe(2000);
    expect(finishedTasks(before, at)).toEqual([]);
    // A task finishing right after the clear still shows, though it ended long before Date.now() here.
    const after = [...before, task("c", 2500)];
    expect(finishedTasks(after, at).map((t) => t.name)).toEqual(["c"]);
  });
});
