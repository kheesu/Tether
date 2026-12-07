// Per-workspace project knowledge (notes, project todos, plans) and native
// agent memory file listings, kept in sync by KnowledgeChanged events.
// Failed refreshes keep the last successful snapshot alongside an error banner.
// Deletes hide immediately and fire DELETE after an independent undo window.

import { ConnectError } from "@connectrpc/connect";
import { useEffect } from "react";
import { create } from "zustand";

import type { KnowledgeChanged } from "@trizano/proto/node/v1/event";
import type { AgentMemoryFile, Note, Plan, ProjectTodo } from "@trizano/proto/node/v1/knowledge";
import type { Session } from "@trizano/proto/node/v1/session";

import { resolveVisiblePins, type KnowledgeTab } from "~/components/panes/knowledge/logic";
import { nodeApi } from "~/rpc/client";
import { wsKey } from "~/state/panes";
import { onAppStoreReset, storeEpoch } from "~/state/store";
import { putSession } from "~/state/sync";
import { attempt } from "~/state/toast";
import { tr } from "~/lib/i18n";

export const UNDO_DELETE_MS = 5_000;

export interface KnowledgeEntry {
  notes: Note[];
  todos: ProjectTodo[];
  plans: Plan[];
  loaded: boolean;
  loading: boolean;
  error?: string;
}

export interface MemoryEntry {
  files: AgentMemoryFile[];
  loaded: boolean;
  loading: boolean;
  error?: string;
}

export type DeleteKind = "note" | "todo" | "plan";

export interface PendingDelete {
  id: number;
  key: string;
  kind: DeleteKind;
  name: string;
  label: string;
  startedAt: number;
  expiresAt: number;
}

const EMPTY_KNOWLEDGE: KnowledgeEntry = { notes: [], todos: [], plans: [], loaded: false, loading: false };
const EMPTY_MEMORY: MemoryEntry = { files: [], loaded: false, loading: false };

export interface KnowledgeFocus {
  tab: KnowledgeTab;
  item?: string;
  nonce: number;
}

interface KnowledgeStoreState {
  byWs: Record<string, KnowledgeEntry>;
  memoryByWs: Record<string, MemoryEntry>;
  pendingDeletes: PendingDelete[];
  focusByWs: Record<string, KnowledgeFocus>;
}

export const useKnowledgeStore = create<KnowledgeStoreState>(() => ({
  byWs: {},
  memoryByWs: {},
  pendingDeletes: [],
  focusByWs: {},
}));

let focusSeq = 0;

/** Requests the knowledge pane for a workspace to switch to `tab` and optionally open `item`. */
export function focusKnowledge(nodeId: string, workspace: string, tab: KnowledgeTab, item?: string): void {
  const key = wsKey(nodeId, workspace);
  useKnowledgeStore.setState((s) => ({
    focusByWs: { ...s.focusByWs, [key]: { tab, item, nonce: ++focusSeq } },
  }));
}

/** By wsKey: workspaces currently watched by a pane or pinned-bar, with refcounts. */
const watched = new Map<string, { nodeId: string; workspace: string; count: number }>();

/** Independent timers for scheduled deletes, keyed by PendingDelete.id. */
const deleteTimers = new Map<number, ReturnType<typeof setTimeout>>();
let deleteSeq = 0;

/** Monotonic request sequence per wsKey so stale in-flight fetches never overwrite newer ones. */
const knowledgeSeq = new Map<string, number>();
const memorySeq = new Map<string, number>();

export async function refreshKnowledge(nodeId: string, workspace: string): Promise<void> {
  const key = wsKey(nodeId, workspace);
  const epoch = storeEpoch();
  const seq = (knowledgeSeq.get(key) ?? 0) + 1;
  knowledgeSeq.set(key, seq);

  useKnowledgeStore.setState((s) => ({
    byWs: { ...s.byWs, [key]: { ...(s.byWs[key] ?? EMPTY_KNOWLEDGE), loading: true } },
  }));

  try {
    const res = await nodeApi(nodeId).knowledge.getKnowledge({ workspace });
    if (epoch !== storeEpoch() || knowledgeSeq.get(key) !== seq) return;
    useKnowledgeStore.setState((s) => ({
      byWs: {
        ...s.byWs,
        [key]: { notes: res.notes, todos: res.todos, plans: res.plans, loaded: true, loading: false },
      },
    }));
  } catch (err) {
    if (epoch !== storeEpoch() || knowledgeSeq.get(key) !== seq) return;
    const message = ConnectError.from(err).rawMessage;
    useKnowledgeStore.setState((s) => ({
      byWs: {
        ...s.byWs,
        [key]: { ...(s.byWs[key] ?? EMPTY_KNOWLEDGE), loading: false, error: message },
      },
    }));
  }
}

export async function refreshAgentMemory(nodeId: string, workspace: string): Promise<void> {
  const key = wsKey(nodeId, workspace);
  const epoch = storeEpoch();
  const seq = (memorySeq.get(key) ?? 0) + 1;
  memorySeq.set(key, seq);

  useKnowledgeStore.setState((s) => ({
    memoryByWs: { ...s.memoryByWs, [key]: { ...(s.memoryByWs[key] ?? EMPTY_MEMORY), loading: true } },
  }));

  try {
    const res = await nodeApi(nodeId).knowledge.listAgentMemory({ workspace });
    if (epoch !== storeEpoch() || memorySeq.get(key) !== seq) return;
    useKnowledgeStore.setState((s) => ({
      memoryByWs: {
        ...s.memoryByWs,
        [key]: { files: res.files, loaded: true, loading: false },
      },
    }));
  } catch (err) {
    if (epoch !== storeEpoch() || memorySeq.get(key) !== seq) return;
    const message = ConnectError.from(err).rawMessage;
    useKnowledgeStore.setState((s) => ({
      memoryByWs: {
        ...s.memoryByWs,
        [key]: { ...(s.memoryByWs[key] ?? EMPTY_MEMORY), loading: false, error: message },
      },
    }));
  }
}

export function applyKnowledgeChanged(nodeId: string, ev: KnowledgeChanged): void {
  const key = wsKey(nodeId, ev.workspace);
  if (watched.has(key)) void refreshKnowledge(nodeId, ev.workspace);
}

/** Keeps the workspace's knowledge synced until the returned unsubscribe runs. */
export function watchKnowledge(nodeId: string, workspace: string): () => void {
  const key = wsKey(nodeId, workspace);
  const w = watched.get(key) ?? { nodeId, workspace, count: 0 };
  watched.set(key, { ...w, count: w.count + 1 });
  if (w.count === 0) void refreshKnowledge(nodeId, workspace);
  return () => {
    const cur = watched.get(key);
    if (!cur) return;
    if (cur.count <= 1) watched.delete(key);
    else watched.set(key, { ...cur, count: cur.count - 1 });
  };
}

export function useKnowledge(nodeId: string, workspace: string, enabled = true): KnowledgeEntry {
  useEffect(() => (enabled ? watchKnowledge(nodeId, workspace) : undefined), [nodeId, workspace, enabled]);
  return useKnowledgeStore((s) => s.byWs[wsKey(nodeId, workspace)] ?? EMPTY_KNOWLEDGE);
}

export function useAgentMemory(nodeId: string, workspace: string, enabled = true): MemoryEntry {
  useEffect(() => {
    if (enabled) void refreshAgentMemory(nodeId, workspace);
  }, [nodeId, workspace, enabled]);
  return useKnowledgeStore((s) => s.memoryByWs[wsKey(nodeId, workspace)] ?? EMPTY_MEMORY);
}

/** Schedules a delayed DELETE: immediately hides the item, fires DELETE when the timer expires unless undone. */
export function scheduleKnowledgeDelete(
  nodeId: string,
  workspace: string,
  kind: DeleteKind,
  name: string,
  label: string,
): number {
  const key = wsKey(nodeId, workspace);
  const id = ++deleteSeq;
  const startedAt = Date.now();
  const entry: PendingDelete = {
    id,
    key,
    kind,
    name,
    label,
    startedAt,
    expiresAt: startedAt + UNDO_DELETE_MS,
  };
  useKnowledgeStore.setState((s) => ({
    pendingDeletes: [...s.pendingDeletes.filter((d) => !(d.key === key && d.name === name)), entry],
  }));
  const timer = setTimeout(() => {
    deleteTimers.delete(id);
    const active = useKnowledgeStore.getState().pendingDeletes.some((d) => d.id === id);
    if (!active) return;
    useKnowledgeStore.setState((s) => ({ pendingDeletes: s.pendingDeletes.filter((d) => d.id !== id) }));
    const api = nodeApi(nodeId).knowledge;
    const rpc: () => Promise<unknown> =
      kind === "note"
        ? () => api.deleteNote({ name })
        : kind === "todo"
          ? () => api.deleteTodo({ name })
          : () => api.deletePlan({ name });
    void attempt(tr("Delete failed"), rpc).then((res) => {
      if (!res) void refreshKnowledge(nodeId, workspace);
    });
  }, UNDO_DELETE_MS);
  deleteTimers.set(id, timer);
  return id;
}

/** Cancels a scheduled delete before its timer fires, restoring the hidden item untouched. */
export function undoKnowledgeDelete(id: number): void {
  const timer = deleteTimers.get(id);
  if (timer !== undefined) {
    clearTimeout(timer);
    deleteTimers.delete(id);
  }
  useKnowledgeStore.setState((s) => ({ pendingDeletes: s.pendingDeletes.filter((d) => d.id !== id) }));
}

/**
 * Toggles or removes a note/plan pin on a session. Drops stale deleted names from
 * Session.knowledgePins before calling UpdateSession so ValidatePins never rejects.
 */
export async function toggleSessionPin(nodeId: string, session: Session, targetName: string, pinned: boolean): Promise<void> {
  const entry = useKnowledgeStore.getState().byWs[wsKey(nodeId, session.workspace)];
  const currentValid = entry
    ? resolveVisiblePins(session.knowledgePins, entry.notes, entry.plans).map((p) => p.name)
    : session.knowledgePins;
  const next = pinned
    ? currentValid.includes(targetName)
      ? currentValid
      : [...currentValid, targetName]
    : currentValid.filter((n) => n !== targetName);
  const res = await attempt(pinned ? tr("Couldn't attach") : tr("Couldn't detach"), () =>
    nodeApi(nodeId).sessions.updateSession({ name: session.name, knowledgePins: { names: next } }),
  );
  if (res?.session) putSession(nodeId, res.session);
}

const shown = (nodeId: string, workspaces: Set<string>) =>
  [...watched.values()].filter((w) => w.nodeId === nodeId && workspaces.has(w.workspace));

function dropWhere(keep: (key: string) => boolean) {
  useKnowledgeStore.setState((s) => ({
    byWs: Object.fromEntries(Object.entries(s.byWs).filter(([k]) => keep(k))),
    memoryByWs: Object.fromEntries(Object.entries(s.memoryByWs).filter(([k]) => keep(k))),
  }));
}

/** A node that could not resume: drops removed/unwatched snapshots and reloads watched workspaces (preserving cached data on failure). */
export async function reloadNodeKnowledge(nodeId: string, workspaces: Set<string>): Promise<void> {
  const watchedKeys = new Set(shown(nodeId, workspaces).map((w) => wsKey(w.nodeId, w.workspace)));
  dropWhere((k) => !k.startsWith(`${nodeId}/`) || watchedKeys.has(k));
  await Promise.all(shown(nodeId, workspaces).map((w) => refreshKnowledge(nodeId, w.workspace)));
}

/** A node back after a failed load: fetches watched workspaces that still lack data or errored. */
export function loadMissingKnowledge(nodeId: string, workspaces: Set<string>): void {
  const { byWs } = useKnowledgeStore.getState();
  for (const w of shown(nodeId, workspaces)) {
    const entry = byWs[wsKey(nodeId, w.workspace)];
    if (!entry?.loaded || entry.error) void refreshKnowledge(nodeId, w.workspace);
  }
}

export function forgetWorkspaceKnowledge(nodeId: string, workspace: string): void {
  const key = wsKey(nodeId, workspace);
  dropWhere((k) => k !== key);
}

export function forgetNodeKnowledge(nodeId: string): void {
  dropWhere((k) => !k.startsWith(`${nodeId}/`));
}

export function resetKnowledge(): void {
  for (const timer of deleteTimers.values()) clearTimeout(timer);
  deleteTimers.clear();
  watched.clear();
  knowledgeSeq.clear();
  memorySeq.clear();
  useKnowledgeStore.setState({ byWs: {}, memoryByWs: {}, pendingDeletes: [], focusByWs: {} });
}

onAppStoreReset(resetKnowledge);
