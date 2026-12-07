// The Git pane's commit graph view: all branches, remotes, tags and HEAD in
// --date-order with incremental swimlane layout, infinite-scroll pagination,
// worktree/session capsules, and click-through to commit diff.

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { useNavigate } from "@tanstack/react-router";
import { GitBranchIcon, GitForkIcon, RefreshCwIcon, TagIcon } from "lucide-react";
import { memo, useCallback, useEffect, useMemo, useRef, type UIEvent } from "react";
import { create } from "zustand";

import type { Commit, Worktree } from "@trizano/proto/node/v1/git";
import type { Session } from "@trizano/proto/node/v1/session";

import { AgentIcon } from "~/components/AgentIcon";
import { GitTabs } from "~/components/panes/diff/GitTabs";
import { worktreeSessions } from "~/components/panes/diff/worktrees";
import { PaneEmpty } from "~/components/panes/PaneEmpty";
import { PaneButton, PaneFrame } from "~/components/panes/PaneFrame";
import type { PaneProps } from "~/components/panes/registry";
import { StatusDot, useSessionStatus } from "~/components/SessionBits";
import { Spinner } from "~/components/ui/spinner";
import { laneColor, layoutCommits, type GraphRow, type GraphState } from "~/lib/commitGraph";
import { formatRelativeTime } from "~/lib/format";
import { gitKey, useGitStatus, useWorktrees } from "~/lib/git";
import { cn } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { panes, useDiffScope, wsKey } from "~/state/panes";
import { onAppStoreReset, sessionIdOf, useAppStore } from "~/state/store";
import { tr } from "~/lib/i18n";

const PAGE_SIZE = 100;
const ROW_HEIGHT = 32;
const LANE_WIDTH = 14;
const LANE_PAD = 10;
const LOAD_MORE_MARGIN_PX = 200;

interface GraphEntry {
  commits: Commit[];
  rows: GraphRow[];
  state: GraphState;
  seen: Set<string>;
  skip: number;
  hasMore: boolean;
  remoteBranches: ReadonlySet<string>;
  head: string;
  loaded: boolean;
  loading: boolean;
  error: string | undefined;
  reqId: number;
}

const useGraphCache = create<Record<string, GraphEntry>>(() => ({}));
/** Saved scrollTop per gitKey so switching Git tabs restores scroll without re-rendering on scroll. */
const scrollTopByKey = new Map<string, number>();

onAppStoreReset(() => {
  useGraphCache.setState(() => ({}), true);
  scrollTopByKey.clear();
});

const EMPTY_STATE: GraphState = { lanes: [] };
const EMPTY_REMOTES: ReadonlySet<string> = new Set();

async function fetchFirstPage(key: string, nodeId: string, workspace: string, worktree: string, head: string) {
  const reqId = (useGraphCache.getState()[key]?.reqId ?? 0) + 1;
  useGraphCache.setState({
    [key]: {
      commits: [],
      rows: [],
      state: EMPTY_STATE,
      seen: new Set(),
      skip: 0,
      hasMore: false,
      remoteBranches: EMPTY_REMOTES,
      head,
      loaded: false,
      loading: true,
      error: undefined,
      reqId,
    },
  });
  try {
    const [commitsRes, branchesRes] = await Promise.all([
      nodeApi(nodeId).git.listCommits({ workspace, worktree, allRefs: true, limit: PAGE_SIZE, skip: 0 }),
      nodeApi(nodeId).git.listBranches({ workspace, worktree }),
    ]);
    if (useGraphCache.getState()[key]?.reqId !== reqId) return;
    const seen = new Set<string>();
    const commits = commitsRes.commits.filter((c) => {
      if (seen.has(c.sha)) return false;
      seen.add(c.sha);
      return true;
    });
    const { rows, state } = layoutCommits(commits);
    const remoteBranches = new Set(branchesRes.branches.filter((b) => b.remote).map((b) => b.name));
    useGraphCache.setState({
      [key]: {
        commits,
        rows,
        state,
        seen,
        skip: commitsRes.commits.length,
        hasMore: commitsRes.hasMore,
        remoteBranches,
        head,
        loaded: true,
        loading: false,
        error: undefined,
        reqId,
      },
    });
  } catch (err) {
    const cur = useGraphCache.getState()[key];
    if (!cur || cur.reqId !== reqId) return;
    useGraphCache.setState({ [key]: { ...cur, loading: false, error: ConnectError.from(err).rawMessage } });
  }
}

async function fetchNextPage(key: string, nodeId: string, workspace: string, worktree: string) {
  const cur = useGraphCache.getState()[key];
  if (!cur || cur.loading || !cur.hasMore) return;
  const reqId = cur.reqId + 1;
  useGraphCache.setState({ [key]: { ...cur, loading: true, error: undefined, reqId } });
  try {
    const res = await nodeApi(nodeId).git.listCommits({
      workspace,
      worktree,
      allRefs: true,
      limit: PAGE_SIZE,
      skip: cur.skip,
    });
    const latest = useGraphCache.getState()[key];
    if (!latest || latest.reqId !== reqId) return;
    const seen = new Set(latest.seen);
    const fresh = res.commits.filter((c) => {
      if (seen.has(c.sha)) return false;
      seen.add(c.sha);
      return true;
    });
    const { rows: nextRows, state } = layoutCommits(fresh, latest.state);
    useGraphCache.setState({
      [key]: {
        ...latest,
        commits: [...latest.commits, ...fresh],
        rows: [...latest.rows, ...nextRows],
        state,
        seen,
        skip: latest.skip + res.commits.length,
        hasMore: res.hasMore,
        loading: false,
        error: undefined,
      },
    });
  } catch (err) {
    const latest = useGraphCache.getState()[key];
    if (!latest || latest.reqId !== reqId) return;
    useGraphCache.setState({ [key]: { ...latest, loading: false, error: ConnectError.from(err).rawMessage } });
  }
}

type RefKind = "head" | "local" | "remote" | "tag";

function parseRef(raw: string, remoteBranches: ReadonlySet<string>): { kind: RefKind; label: string } {
  if (raw === "HEAD") return { kind: "head", label: "HEAD" };
  if (raw.startsWith("HEAD -> ")) return { kind: "head", label: `HEAD → ${raw.slice("HEAD -> ".length)}` };
  if (raw.startsWith("tag: ")) return { kind: "tag", label: raw.slice("tag: ".length) };
  if (remoteBranches.has(raw) || raw.endsWith("/HEAD")) return { kind: "remote", label: raw };
  return { kind: "local", label: raw };
}

interface WorktreeItem {
  worktree: Worktree;
  sessions: Session[];
}

const EMPTY_WT_ITEMS: readonly WorktreeItem[] = [];
const EMPTY_WORKTREES: Worktree[] = [];

export function CommitGraphView({ scope, nodeId, workspace, worktree }: PaneProps & { worktree: string }) {
  const navigate = useNavigate();
  const key = gitKey(nodeId, workspace.name, worktree);
  const workspaceKey = wsKey(nodeId, workspace.name);
  const diffScope = useDiffScope(workspaceKey);
  const { status, error: gitError, refresh: refreshGit } = useGitStatus(nodeId, workspace.name, worktree);
  const { list: worktreeList, refresh: refreshWorktrees } = useWorktrees(nodeId, workspace.name);
  const nodeSessions = useAppStore((s) => s.nodes[nodeId]?.sessions);
  const entry = useGraphCache((s) => s[key]);
  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const attachScroller = useCallback(
    (el: HTMLDivElement | null) => {
      scrollerRef.current = el;
      if (el) el.scrollTop = scrollTopByKey.get(key) ?? 0;
    },
    [key],
  );

  const repository = status?.repository;
  const head = status?.head;

  // Fetch page 1 initially, or reset from page 1 whenever the viewed worktree's HEAD moves.
  useEffect(() => {
    if (!repository || head === undefined) return;
    const cur = useGraphCache.getState()[key];
    if (!cur || (!cur.loaded && !cur.loading && !cur.error)) {
      void fetchFirstPage(key, nodeId, workspace.name, worktree, head);
    } else if (cur.head !== head) {
      scrollTopByKey.set(key, 0);
      if (scrollerRef.current) scrollerRef.current.scrollTop = 0;
      void fetchFirstPage(key, nodeId, workspace.name, worktree, head);
    }
  }, [key, nodeId, workspace.name, worktree, repository, head]);

  const worktrees = worktreeList?.worktrees ?? EMPTY_WORKTREES;
  const viewedHead = useMemo(
    () => worktrees.find((wt) => (worktree ? wt.path === worktree : wt.workspaces.includes(workspace.name)))?.head,
    [worktrees, worktree, workspace.name],
  );

  const worktreesByHead = useMemo(() => {
    const byPath = worktreeSessions(worktrees, Object.values(nodeSessions ?? {}));
    const byHead = new Map<string, WorktreeItem[]>();
    for (const wt of worktrees) {
      if (!wt.head) continue;
      let list = byHead.get(wt.head);
      if (!list) {
        list = [];
        byHead.set(wt.head, list);
      }
      list.push({ worktree: wt, sessions: byPath.get(wt.path) ?? [] });
    }
    return byHead;
  }, [worktrees, nodeSessions]);

  const refresh = useCallback(() => {
    refreshGit();
    refreshWorktrees();
    if (repository) {
      scrollTopByKey.set(key, 0);
      if (scrollerRef.current) scrollerRef.current.scrollTop = 0;
      void fetchFirstPage(key, nodeId, workspace.name, worktree, head ?? "");
    }
  }, [refreshGit, refreshWorktrees, repository, key, nodeId, workspace.name, worktree, head]);

  const handleSelectCommit = useCallback(
    (sha: string) => {
      panes.setDiffScope(workspaceKey, `commit:${sha}`);
      panes.showGit(scope, "changes");
    },
    [workspaceKey, scope],
  );

  const handleOpenSession = useCallback(
    (sessionName: string) => {
      void navigate({ to: "/s/$node/$session", params: { node: nodeId, session: sessionIdOf(sessionName) } });
    },
    [navigate, nodeId],
  );

  const handleScroll = useCallback(
    (e: UIEvent<HTMLDivElement>) => {
      const el = e.currentTarget;
      scrollTopByKey.set(key, el.scrollTop);
      if (el.scrollHeight - el.scrollTop - el.clientHeight < LOAD_MORE_MARGIN_PX) {
        void fetchNextPage(key, nodeId, workspace.name, worktree);
      }
    },
    [key, nodeId, workspace.name, worktree],
  );

  const selectedSha = diffScope.startsWith("commit:") ? diffScope.slice("commit:".length) : undefined;
  // Every row's lanes take the width of the widest, so the subjects line up.
  const columns = useMemo(() => Math.max(1, ...(entry?.rows ?? []).map((r) => r.columns)), [entry?.rows]);

  let body;
  if (repository === false) {
    body = <PaneEmpty icon={GitBranchIcon}>{tr("This directory isn't in a Git repository")}</PaneEmpty>;
  } else if (gitError && !status) {
    body = (
      <PaneEmpty icon={GitBranchIcon} action={{ label: tr("Retry"), run: refresh }}>
        {gitError}
      </PaneEmpty>
    );
  } else if (!entry || (!entry.loaded && entry.loading)) {
    body = (
      <div className="flex flex-1 items-center justify-center">
        <Spinner className="size-4 text-muted-foreground" />
      </div>
    );
  } else if (entry.error && entry.commits.length === 0) {
    body = (
      <PaneEmpty icon={GitBranchIcon} action={{ label: tr("Retry"), run: refresh }}>
        {entry.error}
      </PaneEmpty>
    );
  } else if (entry.commits.length === 0) {
    body = <PaneEmpty icon={GitBranchIcon}>{tr("No commits yet")}</PaneEmpty>;
  } else {
    body = (
      <div ref={attachScroller} onScroll={handleScroll} className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden" style={{ paddingBottom: "var(--composer-float, 0px)" }}>
        <div role="list" aria-label={tr("Commit graph")}>
          {entry.commits.map((commit, i) => {
            const row = entry.rows[i]!;
            const isHead = viewedHead
              ? commit.sha === viewedHead
              : commit.refs.some((r) => r === "HEAD" || r.startsWith("HEAD -> "));
            return (
              <CommitRow
                key={commit.sha}
                nodeId={nodeId}
                commit={commit}
                row={row}
                columns={columns}
                isHead={isHead}
                selected={commit.sha === selectedSha}
                remoteBranches={entry.remoteBranches}
                worktrees={worktreesByHead.get(commit.sha) ?? EMPTY_WT_ITEMS}
                onSelect={handleSelectCommit}
                onOpenSession={handleOpenSession}
              />
            );
          })}
        </div>
        {entry.loading && (
          <div className="flex h-9 items-center justify-center gap-2 text-muted-foreground text-xs">
            <Spinner className="size-3.5" />{tr("Loading more commits…")}</div>
        )}
        {!entry.loading && entry.error && (
          <div className="flex h-9 items-center justify-center gap-2 text-destructive-foreground text-xs">
            <span>{entry.error}</span>
            <button
              type="button"
              onClick={() => void fetchNextPage(key, nodeId, workspace.name, worktree)}
              className="cursor-pointer underline hover:text-foreground"
            >{tr("Retry")}</button>
          </div>
        )}
        {!entry.loading && !entry.error && entry.hasMore && (
          <div className="flex h-9 items-center justify-center">
            <button
              type="button"
              onClick={() => void fetchNextPage(key, nodeId, workspace.name, worktree)}
              className="cursor-pointer rounded-md px-2.5 py-1 text-muted-foreground text-xs hover:bg-accent hover:text-foreground"
            >{tr("Load more")}</button>
          </div>
        )}
      </div>
    );
  }

  return (
    <PaneFrame
      scope={scope}
      kind="diff"
      title="Git"
      tabs={<GitTabs scope={scope} tab="graph" />}
      actions={<PaneButton icon={RefreshCwIcon} label={tr("Refresh commit graph")} onClick={refresh} />}
    >
      {body}
    </PaneFrame>
  );
}

const REF_STYLE: Record<RefKind, string> = {
  head: "border-info/40 bg-info-surface font-semibold text-info-foreground",
  local: "border-success/30 bg-success-surface font-medium text-success-foreground",
  remote: "border-border bg-muted text-muted-foreground",
  tag: "border-warning/35 bg-warning-surface text-warning-foreground",
};

const ROW_STYLE = { contentVisibility: "auto" as const, containIntrinsicSize: `0 ${ROW_HEIGHT}px` };

const CommitRow = memo(function CommitRow(p: {
  nodeId: string;
  commit: Commit;
  row: GraphRow;
  columns: number;
  isHead: boolean;
  selected: boolean;
  remoteBranches: ReadonlySet<string>;
  worktrees: readonly WorktreeItem[];
  onSelect: (sha: string) => void;
  onOpenSession: (sessionName: string) => void;
}) {
  const { nodeId, commit, row, columns, isHead, selected, remoteBranches, worktrees, onSelect, onOpenSession } = p;
  return (
    <div
      role="button"
      tabIndex={0}
      style={ROW_STYLE}
      onClick={() => onSelect(commit.sha)}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onSelect(commit.sha);
        }
      }}
      className={cn(
        "flex h-8 cursor-pointer items-center gap-1.5 pe-2.5 outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring",
        selected ? "bg-accent-selected" : "hover:bg-accent/60",
      )}
    >
      <LaneSvg row={row} columns={columns} isHead={isHead} />
      {worktrees.map(({ worktree: wt, sessions }) => (
        <span
          key={wt.path}
          title={wt.path}
          className="inline-flex shrink-0 items-center gap-1 rounded-full border border-border-strong bg-card px-1.5 py-0.5 text-[11px] leading-none text-foreground"
        >
          <GitForkIcon className="size-2.5 shrink-0 text-muted-foreground" />
          <span className="max-w-28 truncate">{wt.branch || tr("Detached HEAD")}</span>
          {wt.changedFiles > 0 && (
            <span className="size-1.5 shrink-0 rounded-full bg-warning" title={tr("{0} uncommitted files", wt.changedFiles)} />
          )}
          {sessions.map((s) => (
            <SessionChip key={s.name} nodeId={nodeId} session={s} onOpen={onOpenSession} />
          ))}
        </span>
      ))}
      {commit.refs.map((raw) => {
        const ref = parseRef(raw, remoteBranches);
        return (
          <span
            key={raw}
            className={cn(
              "inline-flex max-w-36 shrink-0 items-center gap-0.5 truncate rounded border px-1.5 py-0.5 text-[11px] leading-none",
              REF_STYLE[ref.kind],
            )}
          >
            {ref.kind === "tag" && <TagIcon className="size-2.5 shrink-0" />}
            <span className="truncate">{ref.label}</span>
          </span>
        );
      })}
      <span className="min-w-0 flex-1 truncate text-xs text-foreground" title={commit.subject}>
        {commit.subject}
      </span>
      <span className="shrink-0 font-mono text-[11px] text-muted-foreground tabular-nums">{commit.shortSha}</span>
      <span className="max-w-20 shrink-0 truncate text-[11px] text-muted-foreground" title={commit.author}>
        {commit.author}
      </span>
      {commit.time && (
        <span className="shrink-0 text-[11px] text-muted-foreground tabular-nums">
          {formatRelativeTime(timestampDate(commit.time))}
        </span>
      )}
    </div>
  );
});

function SessionChip({ nodeId, session, onOpen }: { nodeId: string; session: Session; onOpen: (name: string) => void }) {
  const status = useSessionStatus(nodeId, session);
  return (
    <button
      type="button"
      title={session.title || sessionIdOf(session.name)}
      onClick={(e) => {
        e.stopPropagation();
        onOpen(session.name);
      }}
      className="inline-flex cursor-pointer items-center gap-0.5 rounded-full p-0.5 hover:bg-accent focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
    >
      <AgentIcon agent={session.agent} className="size-3" />
      {status && <StatusDot status={status} className="size-1.5" />}
    </button>
  );
}

function LaneSvg({ row, columns, isHead }: { row: GraphRow; columns: number; isHead: boolean }) {
  const width = (columns - 1) * LANE_WIDTH + LANE_PAD * 2;
  const cy = ROW_HEIGHT / 2;
  const xOf = (col: number) => LANE_PAD + col * LANE_WIDTH;
  const nodeX = xOf(row.col);
  const nodeColor = laneColor(row.color);

  return (
    <svg width={width} height={ROW_HEIGHT} aria-hidden="true" className="shrink-0">
      {row.passThrough.map((l) => {
        const x = xOf(l.col);
        return <line key={`p-${l.col}`} x1={x} y1={0} x2={x} y2={ROW_HEIGHT} stroke={laneColor(l.color)} strokeWidth={1.75} />;
      })}
      {row.incoming.map((l) => {
        const x1 = xOf(l.fromCol);
        const color = laneColor(l.color);
        return l.fromCol === row.col ? (
          <line key={`i-${l.fromCol}`} x1={nodeX} y1={0} x2={nodeX} y2={cy} stroke={color} strokeWidth={1.75} />
        ) : (
          <path
            key={`i-${l.fromCol}`}
            d={`M ${x1} 0 C ${x1} ${cy * 0.65}, ${nodeX} ${cy * 0.35}, ${nodeX} ${cy}`}
            fill="none"
            stroke={color}
            strokeWidth={1.75}
          />
        );
      })}
      {row.outgoing.map((l) => {
        const x2 = xOf(l.toCol);
        const color = laneColor(l.color);
        return l.toCol === row.col ? (
          <line key={`o-${l.toCol}`} x1={nodeX} y1={cy} x2={nodeX} y2={ROW_HEIGHT} stroke={color} strokeWidth={1.75} />
        ) : (
          <path
            key={`o-${l.toCol}`}
            d={`M ${nodeX} ${cy} C ${nodeX} ${cy + cy * 0.65}, ${x2} ${cy + cy * 0.35}, ${x2} ${ROW_HEIGHT}`}
            fill="none"
            stroke={color}
            strokeWidth={1.75}
          />
        );
      })}
      {isHead ? (
        <>
          <circle cx={nodeX} cy={cy} r={6} fill="var(--background)" stroke={nodeColor} strokeWidth={1.75} />
          <circle cx={nodeX} cy={cy} r={3} fill={nodeColor} />
        </>
      ) : (
        <circle cx={nodeX} cy={cy} r={3.5} fill={nodeColor} stroke="var(--background)" strokeWidth={1.25} />
      )}
    </svg>
  );
}
