import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it, vi } from "vitest";

import { WorktreeSchema, type Worktree } from "@tether/proto/node/v1/git";
import { SessionSchema, SessionState, type Session } from "@tether/proto/node/v1/session";

vi.mock("~/rpc/client", () => ({}));

const { removeDisabledReason, worktreeSessions } = await import("./worktrees");

function wt(init: MessageInitShape<typeof WorktreeSchema>): Worktree {
  return create(WorktreeSchema, init);
}

function sess(init: MessageInitShape<typeof SessionSchema>): Session {
  return create(SessionSchema, { workspace: "workspaces/w1", state: SessionState.IDLE, ...init });
}

describe("worktreeSessions", () => {
  const main = wt({ path: "/repo", main: true, workspaces: ["workspaces/w1"] });
  const linked = wt({ path: "/repo/.wt/feat", workspaces: [] });

  it("joins unarchived sessions via worktreeOf and sorts active before idle", () => {
    const idleNew = sess({ name: "sessions/idle-new", updateTime: timestampFromMs(300) });
    const runningOld = sess({ name: "sessions/run-old", state: SessionState.RUNNING, updateTime: timestampFromMs(100) });
    const archived = sess({ name: "sessions/arch", worktreePath: "/repo/.wt/feat", archiveTime: timestampFromMs(500) });
    const onLinked = sess({ name: "sessions/linked", worktreePath: "/repo/.wt/feat", updateTime: timestampFromMs(200) });

    const grouped = worktreeSessions([main, linked], [idleNew, runningOld, archived, onLinked]);
    expect(grouped.get("/repo")?.map((s) => s.name)).toEqual(["sessions/run-old", "sessions/idle-new"]);
    expect(grouped.get("/repo/.wt/feat")?.map((s) => s.name)).toEqual(["sessions/linked"]);
  });
});

describe("removeDisabledReason", () => {
  it("blocks main, locked, and worktrees with running unarchived sessions", () => {
    expect(removeDisabledReason(wt({ path: "/repo", main: true }), [])).toBe("主工作区不能移除");
    expect(removeDisabledReason(wt({ path: "/repo/.wt/a", locked: true }), [])).toBe("已锁定，请先解锁");
    expect(removeDisabledReason(wt({ path: "/repo/.wt/a", locked: true, lockReason: "发版中" }), [])).toBe("已锁定（发版中），请先解锁");
    expect(
      removeDisabledReason(wt({ path: "/repo/.wt/a" }), [sess({ name: "sessions/1", state: SessionState.RUNNING })]),
    ).toBe("有运行中的会话，请先停止");
  });

  it("allows linked worktrees with only idle, failed, archived, or missing directory", () => {
    const linked = wt({ path: "/repo/.wt/a", prunable: true });
    expect(
      removeDisabledReason(linked, [
        sess({ name: "sessions/idle", state: SessionState.IDLE }),
        sess({ name: "sessions/failed", state: SessionState.FAILED }),
        sess({ name: "sessions/arch-run", state: SessionState.RUNNING, archiveTime: timestampFromMs(100) }),
      ]),
    ).toBeUndefined();
  });
});
