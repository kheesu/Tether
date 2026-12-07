// Confirmation dialog for removing a linked git worktree: archives any bound
// unarchived sessions first, then calls RemoveWorktree and refreshes the list.

import { useState } from "react";

import type { Worktree } from "@trizano/proto/node/v1/git";
import type { Session } from "@trizano/proto/node/v1/session";

import { AgentIcon } from "~/components/AgentIcon";
import { StatusDot, useSessionStatus } from "~/components/SessionBits";
import {
  AlertDialog,
  AlertDialogClose,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogPopup,
  AlertDialogTitle,
} from "~/components/ui/alert-dialog";
import { Button } from "~/components/ui/button";
import { Checkbox } from "~/components/ui/checkbox";
import { Spinner } from "~/components/ui/spinner";
import { removeWorktree } from "~/lib/git";
import { nodeApi } from "~/rpc/client";
import { panes } from "~/state/panes";
import { putSession } from "~/state/sync";
import { attempt } from "~/state/toast";
import { tr, trx } from "~/lib/i18n";

export function RemoveWorktreeDialog({
  scope,
  nodeId,
  workspaceName,
  currentSession,
  viewedWorktree,
  worktree,
  sessions,
  onClose,
}: {
  scope: string;
  nodeId: string;
  workspaceName: string;
  currentSession: Session;
  viewedWorktree: string;
  worktree: Worktree | null;
  sessions: Session[];
  onClose: () => void;
}) {
  const [force, setForce] = useState(false);
  const [deleteBranch, setDeleteBranch] = useState(false);
  const [removing, setRemoving] = useState(false);

  const handleConfirm = async () => {
    if (!worktree) return;
    setRemoving(true);
    try {
      for (const s of sessions) {
        const res = await attempt(tr("Couldn't archive session \"{0}\"", s.title), () =>
          nodeApi(nodeId).sessions.updateSession({ name: s.name, archived: true }),
        );
        if (!res) return;
        putSession(nodeId, res.session!);
      }
      const ok = await removeWorktree(nodeId, workspaceName, worktree.path, { force, deleteBranch });
      if (!ok) return;
      if (viewedWorktree === worktree.path) {
        panes.showGit(scope, "worktrees", currentSession.worktreePath === worktree.path ? "" : currentSession.worktreePath);
      }
      onClose();
    } finally {
      setRemoving(false);
    }
  };

  return (
    <AlertDialog open={worktree !== null} onOpenChange={(open) => !open && !removing && onClose()}>
      {worktree && (
        <AlertDialogPopup>
          <AlertDialogHeader>
            <AlertDialogTitle>{tr("Remove worktree?")}</AlertDialogTitle>
            <AlertDialogDescription>
              {worktree.prunable ? tr("The directory is missing; removing cleans up the worktree's Git records.") : tr("The worktree directory will be removed from disk.")}
            </AlertDialogDescription>
          </AlertDialogHeader>

          <div className="flex flex-col gap-3 px-6 pb-5 text-sm">
            <div className="flex flex-col gap-1 rounded-xl border border-border bg-muted/40 px-3 py-2.5 text-xs">
              <div className="flex items-baseline gap-2">
                <span className="shrink-0 text-muted-foreground">{tr("Branch")}</span>
                <span className="min-w-0 truncate font-medium text-foreground">
                  {worktree.branch || (worktree.head ? tr("Detached at {0}", worktree.head.slice(0, 7)) : tr("No branch"))}
                </span>
              </div>
              <div className="flex items-baseline gap-2">
                <span className="shrink-0 text-muted-foreground">{tr("Path")}</span>
                <span className="min-w-0 break-all font-mono text-[11px] text-foreground/85">{worktree.path}</span>
              </div>
            </div>

            {sessions.length > 0 && (
              <div className="flex flex-col gap-1.5 rounded-xl border border-border bg-muted/30 px-3 py-2.5 text-xs">
                <span className="font-medium text-foreground">{trx("These {0} sessions will also be archived first:", sessions.length)}</span>
                <ul className="pane-scroll flex max-h-32 flex-col gap-1 overflow-y-auto">
                  {sessions.map((s) => (
                    <DialogSessionItem key={s.name} nodeId={nodeId} session={s} />
                  ))}
                </ul>
              </div>
            )}

            <div className="flex flex-col gap-2">
              <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-border bg-muted/40 px-3 py-2.5 text-xs transition-colors hover:bg-muted/65">
                <Checkbox checked={force} onCheckedChange={setForce} disabled={removing} className="mt-0.5" />
                <span className="flex min-w-0 flex-col gap-0.5">
                  <span className="font-medium text-foreground">{tr("Force-delete uncommitted changes")}</span>
                  <span className="text-muted-foreground">
                    {worktree.changedFiles > 0
                      ? tr("There are {0} uncommitted files; check this to discard them and delete the directory", worktree.changedFiles)
                      : tr("Remove even with uncommitted changes (git worktree remove --force)")}
                  </span>
                </span>
              </label>

              <label
                className={
                  worktree.branch
                    ? "flex cursor-pointer items-start gap-2.5 rounded-xl border border-border bg-muted/40 px-3 py-2.5 text-xs transition-colors hover:bg-muted/65"
                    : "flex cursor-not-allowed items-start gap-2.5 rounded-xl border border-border bg-muted/20 px-3 py-2.5 text-xs opacity-60"
                }
              >
                <Checkbox
                  checked={deleteBranch}
                  onCheckedChange={setDeleteBranch}
                  disabled={removing || !worktree.branch}
                  className="mt-0.5"
                />
                <span className="flex min-w-0 flex-col gap-0.5">
                  <span className="font-medium text-foreground">{tr("Also delete the local branch")}</span>
                  <span className="text-muted-foreground">
                    {worktree.branch
                      ? tr("Only deletes the branch \"{0}\" if it's merged (git branch -d)", worktree.branch)
                      : tr("Detached HEAD; there's no local branch to delete")}
                  </span>
                </span>
              </label>
            </div>
          </div>

          <AlertDialogFooter>
            <AlertDialogClose render={<Button variant="ghost" disabled={removing} />}>{tr("Cancel")}</AlertDialogClose>
            <Button variant="destructive" disabled={removing} onClick={() => void handleConfirm()}>
              {removing && <Spinner className="size-3.5" />}
              {removing ? tr("Removing…") : tr("Remove")}
            </Button>
          </AlertDialogFooter>
        </AlertDialogPopup>
      )}
    </AlertDialog>
  );
}

function DialogSessionItem({ nodeId, session }: { nodeId: string; session: Session }) {
  const status = useSessionStatus(nodeId, session);
  return (
    <li className="flex items-center gap-1.5 text-foreground/90">
      <AgentIcon agent={session.agent} className="size-3.5 shrink-0" />
      <span className="min-w-0 flex-1 truncate">{session.title || tr("Untitled session")}</span>
      {status && <StatusDot status={status} />}
    </li>
  );
}
