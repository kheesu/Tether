// Project Knowledge workbench pane (笔记 / 项目待办 / 计划 / 记忆与规则).
// Follows the active session's workspace, retains state across tab switches,
// floats search without shifting the list, splits list + detail at >= 1040px,
// polls plans every 10s while visible, and keeps cached snapshots on failure.

import { SearchIcon, XIcon } from "lucide-react";
import { use, useEffect, useMemo, useRef, useState } from "react";

import { NodeState } from "@trizano/proto/hub/v1/node";
import type { Session } from "@trizano/proto/node/v1/session";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { PaneButton, PaneFrame, PanePlacementContext } from "~/components/panes/PaneFrame";
import type { PaneProps } from "~/components/panes/registry";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { Dialog, DialogPopup, DialogTitle } from "~/components/ui/dialog";
import { Spinner } from "~/components/ui/spinner";
import { useWidth } from "~/hooks/useWidth";
import { cn, isComposing } from "~/lib/utils";
import {
  refreshKnowledge,
  useAgentMemory,
  useKnowledge,
  useKnowledgeStore,
} from "~/state/knowledge";
import { useOverlay } from "~/state/overlay";
import { wsKey } from "~/state/panes";
import { useNode } from "~/state/store";

import { filterKnowledge, resolveSearchTab, type KnowledgeTab } from "./logic";
import { MemoryTab } from "./MemoryTab";
import { NotesTab } from "./NotesTab";
import { PlansTab } from "./PlansTab";
import { UndoDeleteDock } from "./shared";
import { TodosTab } from "./TodosTab";
import { tr, trx } from "~/lib/i18n";

const SPLIT_BREAKPOINT = 1040;
const PLAN_POLL_MS = 10_000;

const TAB_LABELS: Record<KnowledgeTab, string> = {
  notes: tr("Notes"),
  todos: tr("Project to-dos"),
  plans: tr("Plan"),
  memory: tr("Memory and rules"),
};

const TABS: readonly KnowledgeTab[] = ["notes", "todos", "plans", "memory"];

export function KnowledgePane(p: PaneProps) {
  const placement = use(PanePlacementContext);
  const visible = placement.mode === "sheet" || placement.active;
  const [searchOpen, setSearchOpen] = useState(false);

  return (
    <KnowledgeShell
      nodeId={p.nodeId}
      workspace={p.workspace}
      session={p.session}
      visible={visible}
      searchOpen={searchOpen}
      onSearchOpenChange={setSearchOpen}
      renderFrame={({ tabs, body }) => (
        <PaneFrame
          scope={p.scope}
          kind="knowledge"
          tabs={tabs}
          actions={
            <PaneButton
              icon={SearchIcon}
              label={tr("Search {0}", p.workspace.title)}
              aria-pressed={searchOpen}
              className={cn(searchOpen && "bg-selected text-foreground")}
              onClick={() => setSearchOpen((o) => !o)}
            />
          }
        >
          {body}
        </PaneFrame>
      )}
    />
  );
}

/** Standalone modal host when opening "项目知识" from a workspace folder that has no sessions yet. */
export function KnowledgeDialog({
  nodeId,
  workspace,
  open,
  onOpenChange,
}: {
  nodeId: string;
  workspace: Workspace;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [searchOpen, setSearchOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup className="flex h-[min(82vh,760px)] w-[min(94vw,960px)] max-w-none flex-col overflow-hidden p-0">
        <DialogTitle className="sr-only">{trx("Project knowledge - {0}", workspace.title)}</DialogTitle>
        {open && (
          <KnowledgeShell
            nodeId={nodeId}
            workspace={workspace}
            visible={open}
            searchOpen={searchOpen}
            onSearchOpenChange={setSearchOpen}
            renderFrame={({ tabs, body }) => (
              <div className="flex min-h-0 flex-1 flex-col bg-background">
                <div className="hairline-b flex h-11 shrink-0 items-center gap-2 border-divider border-b px-3">
                  <span className="font-medium text-sm text-foreground">{tr("Project knowledge")}</span>
                  <span className="flex-1" />
                  <Button
                    type="button"
                    variant={searchOpen ? "secondary" : "ghost"}
                    size="icon-xs"
                    aria-label={tr("Search {0}", workspace.title)}
                    onClick={() => setSearchOpen((o) => !o)}
                  >
                    <SearchIcon className="size-3.5" />
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={tr("Close project knowledge")}
                    onClick={() => onOpenChange(false)}
                  >
                    <XIcon className="size-4" />
                  </Button>
                </div>
                <div className="hairline-b flex h-9 shrink-0 items-center border-divider border-b ps-1.5 pe-2">{tabs}</div>
                <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">{body}</div>
              </div>
            )}
          />
        )}
      </DialogPopup>
    </Dialog>
  );
}

function KnowledgeShell({
  nodeId,
  workspace,
  session,
  visible,
  searchOpen,
  onSearchOpenChange,
  renderFrame,
}: {
  nodeId: string;
  workspace: Workspace;
  session?: Session;
  visible: boolean;
  searchOpen: boolean;
  onSearchOpenChange: (open: boolean) => void;
  renderFrame: (parts: { tabs: React.ReactNode; body: React.ReactNode }) => React.ReactNode;
}) {
  const node = useNode(nodeId);
  const offline = node !== undefined && node.node.state !== NodeState.ONLINE;
  const key = wsKey(nodeId, workspace.name);

  const entry = useKnowledge(nodeId, workspace.name, true);
  const memory = useAgentMemory(nodeId, workspace.name, true);
  const pendingDeletes = useKnowledgeStore((s) => s.pendingDeletes);
  const focus = useKnowledgeStore((s) => s.focusByWs[key]);

  const [tab, setTab] = useState<KnowledgeTab>("notes");
  const [query, setQuery] = useState("");
  const [selectedNote, setSelectedNote] = useState<string | null>(null);
  const [selectedPlan, setSelectedPlan] = useState<string | null>(null);
  const [selectedMemory, setSelectedMemory] = useState<string | null>(null);
  const [pollTick, setPollTick] = useState(0);
  const [bodyEl, setBodyEl] = useState<HTMLDivElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const lastFocusNonce = useRef(0);

  const paneWidth = useWidth(bodyEl);
  const wide = paneWidth >= SPLIT_BREAKPOINT;

  // Reset detail selection when switching workspaces.
  useEffect(() => {
    setSelectedNote(null);
    setSelectedPlan(null);
    setSelectedMemory(null);
  }, [key]);

  // Apply external focus requests (e.g. clicking a composer pinned capsule).
  useEffect(() => {
    if (!focus || focus.nonce === lastFocusNonce.current) return;
    lastFocusNonce.current = focus.nonce;
    setTab(focus.tab);
    if (focus.tab === "notes" && focus.item) setSelectedNote(focus.item);
    if (focus.tab === "plans" && focus.item) setSelectedPlan(focus.item);
    if (focus.tab === "memory" && focus.item) setSelectedMemory(focus.item);
  }, [focus]);

  // Focus floating search input when toggled open; clear query when closed.
  useEffect(() => {
    if (searchOpen) {
      requestAnimationFrame(() => searchInputRef.current?.focus());
    } else {
      setQuery("");
    }
  }, [searchOpen]);

  // Poll plans every 10s while the "计划" sub-tab is visible (agents edit plan files without events).
  useEffect(() => {
    if (!visible || tab !== "plans" || offline) return;
    const poll = () => {
      if (document.visibilityState !== "visible") return;
      void refreshKnowledge(nodeId, workspace.name);
      setPollTick((n) => n + 1);
    };
    const timer = setInterval(poll, PLAN_POLL_MS);
    return () => clearInterval(timer);
  }, [visible, tab, offline, nodeId, workspace.name]);

  const wsPendingDeletes = useMemo(() => pendingDeletes.filter((d) => d.key === key), [pendingDeletes, key]);
  const hiddenNames = useMemo(() => new Set(wsPendingDeletes.map((d) => d.name)), [wsPendingDeletes]);

  const visibleNotes = useMemo(() => entry.notes.filter((n) => !hiddenNames.has(n.name)), [entry.notes, hiddenNames]);
  const visibleTodos = useMemo(() => entry.todos.filter((t) => !hiddenNames.has(t.name)), [entry.todos, hiddenNames]);
  const visiblePlans = useMemo(() => entry.plans.filter((p) => !hiddenNames.has(p.name)), [entry.plans, hiddenNames]);

  const filtered = useMemo(
    () =>
      filterKnowledge(query, {
        notes: visibleNotes,
        todos: visibleTodos,
        plans: visiblePlans,
        memory: memory.files,
      }),
    [query, visibleNotes, visibleTodos, visiblePlans, memory.files],
  );

  // Auto-jump to the first tab with hits when the active tab has 0 matches.
  useEffect(() => {
    const next = resolveSearchTab(tab, filtered.counts, query);
    if (next !== tab) setTab(next);
  }, [tab, filtered.counts, query]);

  const hasDetailOpen =
    (tab === "notes" && selectedNote !== null) ||
    (tab === "plans" && selectedPlan !== null) ||
    (tab === "memory" && selectedMemory !== null);

  // Esc closes floating search first, then returns from detail view to list.
  useOverlay(
    "bar",
    visible && (searchOpen || hasDetailOpen),
    () => {
      if (searchOpen) {
        onSearchOpenChange(false);
        return;
      }
      if (tab === "notes") setSelectedNote(null);
      else if (tab === "plans") setSelectedPlan(null);
      else if (tab === "memory") setSelectedMemory(null);
    },
    () => visible,
  );

  const openPlan = (planName: string) => {
    setTab("plans");
    setSelectedPlan(planName);
  };

  const ownerLabel = node ? `${node.node.title} / ${workspace.title}` : workspace.title;

  const tabsNode = (
    <div className="flex min-w-0 flex-1 items-center gap-1">
      <div role="tablist" aria-label={tr("Project knowledge view")} className="flex min-w-0 items-center gap-0.5 overflow-x-auto [scrollbar-width:none]">
        {TABS.map((t) => {
          const active = t === tab;
          const count = filtered.counts[t];
          return (
            <button
              key={t}
              type="button"
              role="tab"
              aria-selected={active}
              onClick={() => setTab(t)}
              className={cn(
                "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-md px-2 text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring",
                active ? "bg-selected font-medium text-foreground" : "text-muted-foreground hover:bg-accent/60 hover:text-foreground",
              )}
            >
              <span>{TAB_LABELS[t]}</span>
              <span className="font-mono text-[10px] text-muted-foreground tabular-nums">{count}</span>
            </button>
          );
        })}
      </div>
      <span className="flex-1" />
      {offline && (
        <Badge variant="outline" size="sm" className="shrink-0">{tr("Read-only cache")}</Badge>
      )}
      <span
        title={tr("Follows the current session's workspace")}
        className="max-w-36 shrink-0 truncate rounded bg-accent px-1.5 py-0.5 text-[10.5px] text-muted-foreground"
      >
        {ownerLabel}
      </span>
    </div>
  );

  const initialLoading = !entry.loaded && entry.loading && tab !== "memory";
  const initialError = !entry.loaded && entry.error && tab !== "memory";

  const bodyNode = (
    <div ref={setBodyEl} className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
      {/* Floating search bar: never pushes the list down */}
      {searchOpen && (
        <div className="absolute top-2 right-2.5 left-2.5 z-15 flex h-[34px] items-center gap-1.5 rounded-[10px] border border-border-strong bg-popover ps-2.5 pe-1.5 shadow-panel">
          <SearchIcon className="size-3.5 shrink-0 text-muted-foreground" />
          <input
            ref={searchInputRef}
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (isComposing(e.nativeEvent)) return;
              if (e.key === "Escape") {
                e.preventDefault();
                e.stopPropagation();
                onSearchOpenChange(false);
              }
            }}
            placeholder={tr("Search {0}'s notes, project to-dos, plans and memory…", workspace.title)}
            aria-label={tr("Search {0}'s project knowledge", workspace.title)}
            className="min-w-0 flex-1 bg-transparent text-xs text-foreground outline-none placeholder:text-muted-foreground"
          />
          {query.trim() !== "" && (
            <span className="shrink-0 font-mono text-[10.5px] text-muted-foreground tabular-nums">{trx("{0} hits", filtered.total)}</span>
          )}
          <button
            type="button"
            aria-label={tr("Close search")}
            onClick={() => onSearchOpenChange(false)}
            className="flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground"
          >
            <XIcon className="size-3.5" />
          </button>
        </div>
      )}

      {/* Refresh error banner: keeps previous snapshot visible underneath */}
      {entry.error && entry.loaded && tab !== "memory" && (
        <div
          role="alert"
          className="mx-3 mt-2.5 flex shrink-0 items-center gap-2 rounded-[10px] bg-error-surface px-2.5 py-2 text-[11.5px] text-destructive-foreground"
        >
          <span className="min-w-0 flex-1">{trx("Couldn't refresh project knowledge ({0}); kept the last content", entry.error)}</span>
          <Button type="button" variant="outline" size="xs" onClick={() => void refreshKnowledge(nodeId, workspace.name)}>{tr("Retry")}</Button>
        </div>
      )}

      {initialLoading ? (
        <div className="flex flex-1 items-center justify-center">
          <Spinner />
        </div>
      ) : initialError ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-2 p-4 text-center text-xs">
          <p className="text-destructive-foreground">{trx("Couldn't load project knowledge: {0}", entry.error)}</p>
          <Button type="button" variant="outline" size="xs" onClick={() => void refreshKnowledge(nodeId, workspace.name)}>{tr("Retry")}</Button>
        </div>
      ) : tab === "notes" ? (
        <NotesTab
          nodeId={nodeId}
          workspaceName={workspace.name}
          session={session}
          notes={filtered.notes}
          plans={visiblePlans}
          query={query}
          wide={wide}
          selectedName={selectedNote}
          onSelect={setSelectedNote}
          onOpenPlan={openPlan}
          readOnly={offline}
        />
      ) : tab === "todos" ? (
        <TodosTab
          nodeId={nodeId}
          workspaceName={workspace.name}
          session={session}
          todos={filtered.todos}
          allTodos={visibleTodos}
          plans={visiblePlans}
          query={query}
          onOpenPlan={openPlan}
          readOnly={offline}
        />
      ) : tab === "plans" ? (
        <PlansTab
          nodeId={nodeId}
          workspaceName={workspace.name}
          session={session}
          plans={filtered.plans}
          todos={visibleTodos}
          query={query}
          wide={wide}
          selectedName={selectedPlan}
          onSelect={setSelectedPlan}
          pollTick={pollTick}
          readOnly={offline}
        />
      ) : (
        <MemoryTab
          nodeId={nodeId}
          workspaceName={workspace.name}
          workspacePath={workspace.path}
          memory={memory}
          filteredFiles={filtered.memory}
          query={query}
          wide={wide}
          selectedPath={selectedMemory}
          onSelect={setSelectedMemory}
          readOnly={offline}
        />
      )}

      <UndoDeleteDock items={wsPendingDeletes} />
    </div>
  );

  return <>{renderFrame({ tabs: tabsNode, body: bodyNode })}</>;
}
