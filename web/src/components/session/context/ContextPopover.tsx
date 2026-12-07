// The environment and context popover over the composer: five sections on demand
// (context, cost, environment, quota, context sources) plus produced outputs.

import { CodeXmlIcon, HistoryIcon } from "lucide-react";
import { useMemo, useState, type ReactNode } from "react";
import { create } from "zustand";

import type { SlashCommand } from "@trizano/proto/node/v1/agent";
import type { Item } from "@trizano/proto/node/v1/item";
import type { Session } from "@trizano/proto/node/v1/session";
import { RateLimitStatus } from "@trizano/proto/node/v1/usage";

import { formatUsd } from "~/components/session/composer/TelemetryBar";
import { useSessionHandlers } from "~/components/session/useSessionHandlers";
import { PopoverPopup } from "~/components/ui/popover";
import { Spinner } from "~/components/ui/spinner";
import { PaceBar } from "~/components/usage/RateLimits";
import { breakdown, type CategoryRow } from "~/lib/contextCategories";
import { isExternalPath } from "~/lib/paths";
import { computePace, formatResetsIn, formatWindowLabel } from "~/lib/rateLimits";
import { sessionOutputs } from "~/lib/sessionOutputs";
import { useWorkspaceSkills } from "~/lib/skills";
import { cn } from "~/lib/utils";
import { wsKey } from "~/state/panes";
import { timelineKey, useAppStore, useNode, type NodeData } from "~/state/store";
import { loadTimeline } from "~/state/sync";
import { attempt } from "~/state/toast";

import { CountedRow } from "./ContextLegend";
import { ContextSection } from "./ContextSection";
import { EnvironmentSection } from "./EnvironmentSection";
import { tr, trx } from "~/lib/i18n";

/** Which composer's popover is open: a session's scope, or FOCUSED for the command palette's. */
export const useContextPopover = create<{ open: string | null }>(() => ({ open: null }));

/** The command palette's: the popover of the session shortcuts act on, the focused side of a split. */
export const FOCUSED = "focused";

export function showContext() {
  useContextPopover.setState({ open: FOCUSED });
}

/** Opens scope's popover, or closes whichever is open. */
export function setContextOpen(scope: string | null) {
  useContextPopover.setState({ open: scope });
}

/** What the popover's sections share: the session, where its panes open, and how to close it. */
export interface ContextScope {
  nodeId: string;
  session: Session;
  /** The panes' scope, the same as the session's timeline key. */
  scope: string;
  wsKey: string;
  /** The workspace's absolute directory, which paths shown relative are relative to. */
  root: string;
  /** Opens a file the session touched in its panes, from the worktree or outside the workspace too. */
  openFile: (path: string) => void;
  close: () => void;
}

export const ROW =
  "flex h-7 w-full min-w-0 cursor-pointer items-center gap-2 rounded-md px-2 text-start text-xs outline-none hover:bg-accent focus-visible:bg-accent";

/** path relative to the workspace root, which agents report either way; null when it lies outside. */
export function inWorkspace(path: string, root: string): string | null {
  if (!isExternalPath(path)) return path;
  return path.startsWith(`${root}/`) ? path.slice(root.length + 1) : null;
}

export function baseName(path: string): string {
  return path.slice(path.lastIndexOf("/") + 1);
}

interface Props {
  nodeId: string;
  session: Session;
  items: Item[] | undefined;
  commands: SlashCommand[];
  onSend: (text: string) => void;
}

/** The popup, for a Popover whose trigger is the composer's context ring: it stands over the composer. */
export function ContextPopover({ composer, ...props }: Props & { composer: () => Element | null }) {
  return (
    <PopoverPopup
      side="top"
      align="end"
      sideOffset={8}
      anchor={composer}
      // Over the composer whatever its height: below the page header, whose buttons it would cover, it scrolls instead.
      collisionPadding={{ top: 60, right: 8, bottom: 8, left: 8 }}
      collisionAvoidance={{ side: "none" }}
      className="w-[320px] rounded-menu bg-background shadow-panel before:hidden *:data-[slot=popover-viewport]:p-0"
    >
      <ContextBody {...props} />
    </PopoverPopup>
  );
}

function ContextBody({ nodeId, session, items, commands, onSend }: Props) {
  const root = useNode(nodeId)!.workspaces[session.workspace]!.path;
  const scope = timelineKey(nodeId, session.name);
  const { onOpenFile } = useSessionHandlers(nodeId, session.name, scope);
  const earlier = useAppStore((s) => s.timelines[scope]?.earlier ?? 0);
  const at: ContextScope = {
    nodeId,
    session,
    scope,
    wsKey: wsKey(nodeId, session.workspace),
    root,
    openFile: (path) => onOpenFile(path),
    close: () => setContextOpen(null),
  };
  return (
    <div className="pane-scroll max-h-[min(80vh,760px,var(--available-height))] divide-y divide-border overflow-y-auto p-2.5 [&>*]:py-2.5 [&>*:first-child]:pt-0.5 [&>*:last-child]:pb-0.5">
      <ContextSection at={at} commands={commands} onSend={onSend} />
      <CostSection at={at} />
      <EnvironmentSection at={at} />
      <QuotaSection at={at} />
      <SourcesSection at={at} />
      <Outputs at={at} items={items} earlier={earlier} />
    </div>
  );
}

export function Section({ title, trailing, children }: { title: string; trailing?: ReactNode; children?: ReactNode }) {
  return (
    <section>
      <div className="flex h-6 items-center justify-between gap-2 px-2 text-xs">
        <h3 className="font-semibold text-muted-foreground">{title}</h3>
        {trailing}
      </div>
      {children}
    </section>
  );
}

/** Accumulates cost across all delegated descendants of a session (same-node or cross-node). */
function subagentCosts(nodes: Record<string, NodeData>, rootNodeId: string, rootSessionName: string): { count: number; costUsd: number } {
  const queue: { nodeId: string; name: string }[] = [{ nodeId: rootNodeId, name: rootSessionName }];
  const seen = new Set<string>([`${rootNodeId}/${rootSessionName}`]);
  let count = 0;
  let costUsd = 0;
  while (queue.length > 0) {
    const parent = queue.shift()!;
    for (const [childNode, data] of Object.entries(nodes)) {
      for (const s of Object.values(data.sessions)) {
        if (s.parent?.session !== parent.name || (s.parent.nodeId || childNode) !== parent.nodeId) continue;
        const key = `${childNode}/${s.name}`;
        if (seen.has(key)) continue;
        seen.add(key);
        queue.push({ nodeId: childNode, name: s.name });
        const c = s.context?.costUsd ?? 0;
        if (c > 0) {
          count += 1;
          costUsd += c;
        }
      }
    }
  }
  return { count, costUsd };
}

function CostSection({ at }: { at: ContextScope }) {
  const nodes = useAppStore((s) => s.nodes);
  const selfCost = at.session.context?.costUsd ?? 0;
  const sub = useMemo(() => subagentCosts(nodes, at.nodeId, at.session.name), [nodes, at.nodeId, at.session.name]);
  const total = selfCost + sub.costUsd;
  if (total <= 0) return null;

  return (
    <Section title={tr("Cost")} trailing={<span className="font-medium text-foreground tabular-nums">{sub.costUsd > 0 ? tr("Total {0}", formatUsd(total)) : formatUsd(total)}</span>}>
      {sub.costUsd > 0 && (
        <div className="mt-0.5 flex flex-col gap-0.5 px-2 text-xs tabular-nums">
          <div className="flex items-center justify-between text-foreground/85">
            <span className="text-muted-foreground">{tr("This session")}</span>
            <span>{formatUsd(selfCost)}</span>
          </div>
          <div className="flex items-center justify-between text-foreground/85">
            <span className="text-muted-foreground">{trx("Subagents ({0})", sub.count)}</span>
            <span>{formatUsd(sub.costUsd)}</span>
          </div>
        </div>
      )}
    </Section>
  );
}

function QuotaSection({ at }: { at: ContextScope }) {
  const limits = useNode(at.nodeId)!.rateLimits[at.session.agent];
  const [nowMs] = useState(() => Date.now());
  if (!limits || limits.status === RateLimitStatus.USAGE_BILLED || limits.windows.length === 0) return null;

  return (
    <Section
      title={tr("Quota")}
      trailing={limits.accountLabel ? <span className="truncate text-[11px] text-muted-foreground">{limits.accountLabel}</span> : undefined}
    >
      <div className="mt-1 flex flex-col gap-2 px-2">
        {limits.windows.map((win) => {
          const label = formatWindowLabel(win);
          const reset = formatResetsIn(win.resetTime, nowMs);
          const warn = win.usedPercent >= 80 || computePace(win, nowMs).warn;
          return (
            <div key={win.id} className="flex flex-col gap-1">
              <div className="flex items-center justify-between gap-2 text-xs tabular-nums">
                <span className="truncate text-foreground/85">{label}</span>
                <span className="shrink-0">
                  <span className={cn("font-medium", warn ? "text-warning-foreground" : "text-foreground")}>
                    {Math.round(win.usedPercent)}%
                  </span>
                  {reset && <span className="text-muted-foreground"> · {reset}</span>}
                </span>
              </div>
              <PaceBar window={win} nowMs={nowMs} height={5} />
            </div>
          );
        })}
      </div>
    </Section>
  );
}

function SourcesSection({ at }: { at: ContextScope }) {
  const usage = at.session.context;
  const workspaceSkills = useWorkspaceSkills(at.nodeId, at.session.workspace);
  const rows = useMemo<CategoryRow[]>(() => {
    const counted = usage?.windowTokens && usage.categories.length > 0 ? breakdown(usage).counted : [];
    if (workspaceSkills.length > 0 && !counted.some((r) => r.id === "skills")) {
      return [
        { id: "skills", title: tr("Skills"), color: "var(--ctx-other)", tokens: 0, share: 0, count: workspaceSkills.length, files: [] },
        ...counted,
      ];
    }
    return counted;
  }, [usage, workspaceSkills]);
  if (rows.length === 0) return null;

  return (
    <Section title={tr("Context sources")}>
      {rows.map((r) => (
        <CountedRow key={r.id} at={at} row={r} />
      ))}
    </Section>
  );
}

/** The files the loaded turns produced; the earlier turns, not loaded until asked for, may hold more. */
function Outputs({ at, items, earlier }: { at: ContextScope; items: Item[] | undefined; earlier: number }) {
  const outputs = useMemo(() => sessionOutputs(items ?? []), [items]);
  const [loading, setLoading] = useState(false);
  if (outputs.length === 0 && earlier === 0) return null;
  const loadEarlier = () => {
    setLoading(true);
    void attempt(tr("Couldn't load earlier chats"), () => loadTimeline(at.nodeId, at.session.name, true)).finally(() => setLoading(false));
  };
  return (
    <Section title={tr("Output")}>
      {outputs.map(({ path }) => (
        <button
          key={path}
          type="button"
          title={path}
          className={ROW}
          onClick={() => {
            at.openFile(path);
            at.close();
          }}
        >
          <CodeXmlIcon className="size-3.5 shrink-0 text-subtle" />
          <span className="truncate">{baseName(path)}</span>
        </button>
      ))}
      {earlier > 0 && (
        <button type="button" disabled={loading} className={cn(ROW, "text-muted-foreground disabled:cursor-default")} onClick={loadEarlier}>
          {loading ? <Spinner className="size-3.5 shrink-0" /> : <HistoryIcon className="size-3.5 shrink-0 text-subtle" />}
          <span className="truncate">{loading ? tr("Loading earlier turns…") : tr("Load output from earlier turns")}</span>
        </button>
      )}
    </Section>
  );
}
