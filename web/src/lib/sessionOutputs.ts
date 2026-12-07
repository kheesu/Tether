// The files a session produced, for the popover's 输出 section.

import { timestampDate } from "@bufbuild/protobuf/wkt";

import { FileChangeKind, ToolStatus, type Item } from "@tether/proto/node/v1/item";

export interface SessionOutput {
  path: string;
  time: Date;
}

/** Files the session's edits added or changed and did not delete later, most recently touched first. */
export function sessionOutputs(items: Item[]): SessionOutput[] {
  const touched = new Map<string, Date>();
  for (const item of items) {
    if (item.body.case !== "tool" || item.body.value.status === ToolStatus.FAILED) continue;
    const detail = item.body.value.detail;
    if (detail.case !== "fileChanges") continue;
    for (const change of detail.value.changes) {
      // Deleting and setting again moves the path to the end, so the map stays in order of last touch.
      touched.delete(change.path);
      if (change.kind !== FileChangeKind.DELETE) touched.set(change.path, timestampDate(item.createTime!));
    }
  }
  return [...touched].reverse().map(([path, time]) => ({ path, time }));
}
