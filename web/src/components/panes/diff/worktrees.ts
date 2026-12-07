// Pure helpers for the Worktrees view: GitService argument resolution, live
// session grouping and removal guard checks.

import { timestampMs } from "@bufbuild/protobuf/wkt";

import type { Worktree } from "@trizano/proto/node/v1/git";
import { SessionState, type Session } from "@trizano/proto/node/v1/session";

import { worktreeOf } from "~/lib/git";
import { tr } from "~/lib/i18n";

/** The worktree argument GitService takes for wt: "" when it holds workspaceName, so review scope stays available. */
export function worktreeArg(wt: Worktree, workspaceName: string): string {
  return wt.workspaces.includes(workspaceName) ? "" : wt.path;
}

/** Groups unarchived sessions by their work tree path, running or waiting first and most recently updated first. */
export function worktreeSessions(worktrees: Worktree[], sessions: Iterable<Session>): Map<string, Session[]> {
  const byPath = new Map<string, Session[]>();
  for (const s of sessions) {
    if (s.archiveTime !== undefined) continue;
    const wt = worktreeOf(worktrees, s);
    if (!wt) continue;
    const list = byPath.get(wt.path);
    if (list) list.push(s);
    else byPath.set(wt.path, [s]);
  }
  for (const list of byPath.values()) {
    list.sort((a, b) => {
      const aBusy = a.state === SessionState.RUNNING || a.attention ? 1 : 0;
      const bBusy = b.state === SessionState.RUNNING || b.attention ? 1 : 0;
      if (aBusy !== bBusy) return bBusy - aBusy;
      return (b.updateTime ? timestampMs(b.updateTime) : 0) - (a.updateTime ? timestampMs(a.updateTime) : 0);
    });
  }
  return byPath;
}

/** Why wt cannot be removed right now, or undefined when removal is allowed. */
export function removeDisabledReason(wt: Worktree, sessions: readonly Session[]): string | undefined {
  if (wt.main) return tr("The main worktree can't be removed");
  if (wt.locked) return wt.lockReason ? tr("Locked ({0}); unlock it first", wt.lockReason) : tr("Locked; unlock it first");
  if (sessions.some((s) => s.archiveTime === undefined && s.state === SessionState.RUNNING)) {
    return tr("Has running sessions; stop them first");
  }
  return undefined;
}
