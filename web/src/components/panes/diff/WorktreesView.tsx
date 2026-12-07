// The Git pane's Worktrees view: lists every work tree of the repository with
// its branch, HEAD commit, status, live unarchived sessions and quick actions.

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  AlertTriangleIcon,
  CornerUpLeftIcon,
  DiffIcon,
  GitBranchIcon,
  LockIcon,
  MessageSquarePlusIcon,
  RefreshCwIcon,
  Trash2Icon,
} from "lucide-react";
import { useEffect, useMemo, useState } from "react";

import type { Worktree } from "@trizano/proto/node/v1/git";
import type { Session } from "@trizano/proto/node/v1/session";

import { AgentIcon } from "~/components/AgentIcon";
import { GitTabs } from "~/components/panes/diff/GitTabs";
import { RemoveWorktreeDialog } from "~/components/panes/diff/RemoveWorktreeDialog";
import { removeDisabledReason, worktreeArg, worktreeSessions } from "~/components/panes/diff/worktrees";
import { PaneEmpty } from "~/components/panes/PaneEmpty";
import { PaneButton, PaneFrame } from "~/components/panes/PaneFrame";
import type { PaneProps } from "~/components/panes/registry";
import { STATUS, StatusDot, useSessionStatus } from "~/components/SessionBits";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { Hint } from "~/components/ui/hint";
import { Spinner } from "~/components/ui/spinner";
import { formatRelativeTime } from "~/lib/format";
import { useWorktrees, worktreeOf } from "~/lib/git";
import { cn } from "~/lib/utils";
import { panes } from "~/state/panes";
import { sessionIdOf, useAppStore } from "~/state/store";
import { tr, trx } from "~/lib/i18n";

const EMPTY_WORKTREES: Worktree[] = [];

export function WorktreesView({ scope, nodeId, session, workspace, worktree }: PaneProps & { worktree: string }) {
  const { list, error, refresh: refreshList } = useWorktrees(nodeId, workspace.name);
  const nodeSessions = useAppStore((s) => s.nodes[nodeId]?.sessions);
  const navigate = useNavigate();
  const [removingPath, setRemovingPath] = useState<string | null>(null);

  // Refresh when the window comes back to the foreground; no polling.
  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState === "visible") refreshList();
    };
    window.addEventListener("focus", refreshList);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.removeEventListener("focus", refreshList);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [refreshList]);

  const worktrees = list?.worktrees ?? EMPTY_WORKTREES;
  const sessionsByPath = useMemo(
    () => worktreeSessions(worktrees, Object.values(nodeSessions ?? {})),
    [worktrees, nodeSessions],
  );
  const sessionWt = worktreeOf(worktrees, session);
  const viewingOwn = worktree === session.worktreePath;
  const removingWt = removingPath ? (worktrees.find((w) => w.path === removingPath) ?? null) : null;

  return (
    <PaneFrame
      scope={scope}
      kind="diff"
      title="Git"
      tabs={<GitTabs scope={scope} tab="worktrees" />}
      actions={<PaneButton icon={RefreshCwIcon} label={tr("Refresh")} onClick={refreshList} />}
      toolbar={
        <div className="flex h-9 shrink-0 items-center gap-2 border-divider border-b px-3 text-[13px] text-subtle">
          <span className="min-w-0 truncate tabular-nums">
            {list ? tr("{0} worktrees", worktrees.length) : "Worktrees"}
          </span>
          <Button
            variant={viewingOwn ? "ghost" : "outline"}
            size="xs"
            disabled={viewingOwn}
            className="ms-auto shrink-0"
            onClick={() => panes.showGit(scope, "changes", session.worktreePath)}
          >
            <CornerUpLeftIcon className="size-3" />{tr("Back to this session's worktree")}</Button>
        </div>
      }
    >
      <div className="pane-scroll flex min-h-0 flex-1 flex-col overflow-y-auto" style={{ paddingBottom: "var(--composer-float, 0px)" }}>
        {!list && !error ? (
          <div className="flex flex-1 items-center justify-center">
            <Spinner />
          </div>
        ) : error && !list ? (
          <PaneEmpty icon={GitBranchIcon} action={{ label: tr("Retry"), run: refreshList }}>
            {error}
          </PaneEmpty>
        ) : worktrees.length === 0 ? (
          <PaneEmpty icon={GitBranchIcon}>{tr("This repo has no worktrees")}</PaneEmpty>
        ) : (
          <div className="flex flex-col gap-2.5 p-3">
            {error && (
              <div className="rounded-lg border border-destructive/30 bg-destructive/8 px-3 py-2 text-destructive-foreground text-xs">{trx("Refresh failed: {0}", error)}</div>
            )}
            {worktrees.map((wt) => {
              const wtSessions = sessionsByPath.get(wt.path) ?? [];
              const arg = worktreeArg(wt, workspace.name);
              const viewed = arg === worktree;
              const isOwn = sessionWt?.path === wt.path;
              const disabledReason = removeDisabledReason(wt, wtSessions);
              return (
                <WorktreeCard
                  key={wt.path}
                  nodeId={nodeId}
                  currentSessionName={session.name}
                  wt={wt}
                  sessions={wtSessions}
                  viewed={viewed}
                  isOwn={isOwn}
                  removeDisabledReason={disabledReason}
                  onViewChanges={() => panes.showGit(scope, "changes", arg)}
                  onNewSession={() =>
                    void navigate({
                      to: "/",
                      search: {
                        node: nodeId,
                        workspace: workspace.name,
                        ...(arg ? { worktree: arg } : {}),
                      },
                    })
                  }
                  onRemove={() => setRemovingPath(wt.path)}
                />
              );
            })}
          </div>
        )}
      </div>

      <RemoveWorktreeDialog
        key={removingPath}
        scope={scope}
        nodeId={nodeId}
        workspaceName={workspace.name}
        currentSession={session}
        viewedWorktree={worktree}
        worktree={removingWt}
        sessions={removingWt ? (sessionsByPath.get(removingWt.path) ?? []) : []}
        onClose={() => setRemovingPath(null)}
      />
    </PaneFrame>
  );
}

function WorktreeCard({
  nodeId,
  currentSessionName,
  wt,
  sessions,
  viewed,
  isOwn,
  removeDisabledReason,
  onViewChanges,
  onNewSession,
  onRemove,
}: {
  nodeId: string;
  currentSessionName: string;
  wt: Worktree;
  sessions: Session[];
  viewed: boolean;
  isOwn: boolean;
  removeDisabledReason: string | undefined;
  onViewChanges: () => void;
  onNewSession: () => void;
  onRemove: () => void;
}) {
  const shortSha = wt.head ? wt.head.slice(0, 7) : "";
  const detached = !wt.branch && shortSha !== "";

  return (
    <div
      className={cn(
        "flex flex-col gap-2 rounded-xl border p-3 transition-colors",
        viewed
          ? "border-primary/45 bg-accent/35 ring-1 ring-primary/15"
          : "border-border/80 bg-card/45 hover:border-border-strong",
      )}
    >
      {/* Branch, role/state badges, ahead/behind and dirty count */}
      <div className="flex flex-wrap items-center gap-1.5">
        <GitBranchIcon className="size-3.5 shrink-0 text-subtle" />
        <span
          className={cn("min-w-0 truncate font-medium text-[13px] text-foreground", detached && "font-mono")}
          title={wt.branch || wt.head}
        >
          {wt.branch || shortSha || tr("Nothing committed yet")}
        </span>
        {detached && (
          <Badge variant="outline" size="sm">{tr("HEAD detached")}</Badge>
        )}
        <Badge variant={wt.main ? "secondary" : "outline"} size="sm">
          {wt.main ? tr("Main worktree") : "linked"}
        </Badge>
        {viewed && (
          <Badge variant="info" size="sm">{tr("Viewing")}</Badge>
        )}
        {isOwn && !viewed && (
          <Badge variant="secondary" size="sm">{tr("This session")}</Badge>
        )}
        {wt.locked && (
          <Badge variant="warning" size="sm" title={wt.lockReason || tr("Locked")} className="max-w-44">
            <LockIcon className="size-2.5" />
            <span className="truncate">{wt.lockReason ? tr("Locked: {0}", wt.lockReason) : tr("Locked")}</span>
          </Badge>
        )}
        {wt.prunable && (
          <Badge variant="error" size="sm">
            <AlertTriangleIcon className="size-2.5" />{tr("Directory missing")}</Badge>
        )}

        <div className="ms-auto flex shrink-0 items-center gap-2 text-xs tabular-nums">
          {(wt.upstream || wt.ahead > 0 || wt.behind > 0) && (
            <span className="text-muted-foreground" title={wt.upstream || undefined}>
              ↑{wt.ahead} ↓{wt.behind}
            </span>
          )}
          {wt.changedFiles > 0 ? (
            <Badge variant="warning" size="sm" className="tabular-nums">{trx("{0} uncommitted files", wt.changedFiles)}</Badge>
          ) : (
            !wt.prunable && <span className="text-[11px] text-muted-foreground">{tr("Clean")}</span>
          )}
        </div>
      </div>

      {/* Path */}
      <div className="truncate font-mono text-[11px] text-muted-foreground" title={wt.path}>
        {wt.path}
      </div>

      {/* HEAD commit subject and time */}
      {(shortSha || wt.headSubject) && (
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          {shortSha && <span className="shrink-0 font-mono text-[11px] text-foreground/70">{shortSha}</span>}
          <span className="min-w-0 flex-1 truncate text-foreground/85">{wt.headSubject || tr("(no commit message)")}</span>
          {wt.headTime && (
            <span className="shrink-0 text-[11px] tabular-nums" title={timestampDate(wt.headTime).toLocaleString()}>
              {formatRelativeTime(timestampDate(wt.headTime))}
            </span>
          )}
        </div>
      )}

      {/* Bound unarchived sessions */}
      {sessions.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
          {sessions.map((s) => (
            <SessionCapsule key={s.name} nodeId={nodeId} session={s} active={s.name === currentSessionName} />
          ))}
        </div>
      )}

      {/* Row actions */}
      <div className="flex flex-wrap items-center gap-1.5 border-divider/70 border-t pt-2">
        <Button
          variant={viewed ? "secondary" : "outline"}
          size="xs"
          disabled={wt.prunable}
          title={wt.prunable ? tr("Directory missing; can't view changes") : undefined}
          onClick={onViewChanges}
        >
          <DiffIcon className="size-3" />{tr("View changes")}</Button>
        <Button
          variant="ghost"
          size="xs"
          disabled={wt.prunable}
          title={wt.prunable ? tr("Directory missing; can't create a session") : undefined}
          onClick={onNewSession}
        >
          <MessageSquarePlusIcon className="size-3" />{tr("New session here")}</Button>
        {removeDisabledReason ? (
          <Hint label={removeDisabledReason}>
            <span className="ms-auto inline-flex">
              <Button variant="ghost" size="xs" disabled className="text-muted-foreground">
                <Trash2Icon className="size-3" />{tr("Remove")}</Button>
            </span>
          </Hint>
        ) : (
          <Button
            variant="ghost"
            size="xs"
            className="ms-auto text-destructive-foreground hover:bg-destructive/10 hover:text-destructive-foreground"
            onClick={onRemove}
          >
            <Trash2Icon className="size-3" />{tr("Remove")}</Button>
        )}
      </div>
    </div>
  );
}

function SessionCapsule({ nodeId, session, active }: { nodeId: string; session: Session; active: boolean }) {
  const status = useSessionStatus(nodeId, session);
  return (
    <Link
      to="/s/$node/$session"
      params={{ node: nodeId, session: sessionIdOf(session.name) }}
      title={status ? tr("{0} ({1})", session.title, STATUS[status].label) : session.title}
      className={cn(
        "inline-flex max-w-52 items-center gap-1.5 rounded-full border px-2 py-0.5 text-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring",
        active
          ? "border-primary/40 bg-primary/10 font-medium text-foreground"
          : "border-border bg-background/80 text-foreground/85 hover:border-border-strong hover:bg-accent",
      )}
    >
      <AgentIcon agent={session.agent} className="size-3.5 shrink-0" />
      <span className="min-w-0 truncate">{session.title || tr("Untitled session")}</span>
      {status && <StatusDot status={status} />}
    </Link>
  );
}
