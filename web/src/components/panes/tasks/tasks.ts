import { timestampMs } from "@bufbuild/protobuf/wkt";

import { TaskState, type Task } from "@tether/proto/node/v1/session";

const endOf = (t: Task) => timestampMs(t.endTime!);

/**
 * The finished tasks that ended after clearedAt, latest first. clearedAt is
 * the latest end "清除已完成" saw, on the node's clock as the ends are, so a
 * node clock ahead of or behind this device's neither keeps the cleared tasks
 * nor hides the ones that finish next.
 */
export function finishedTasks(tasks: Task[], clearedAt: number): Task[] {
  return tasks.filter((t) => t.state !== TaskState.RUNNING && endOf(t) > clearedAt).sort((a, b) => endOf(b) - endOf(a));
}

/** What "清除已完成" clears through: the latest end among finished, which finishedTasks lists latest first. */
export function clearedThrough(finished: Task[]): number {
  return endOf(finished[0]!);
}
