// Binary split-pane tree for the Agents window: up to MAX_PANES leaves
// (sessions or inline new-session drafts), persisted in localStorage with the
// same debounced pattern as state/panes.ts. Single owner of the layout; the
// router mirrors whichever leaf is focused.

import { create } from "zustand";

import { isRecord, readJSON, removeItem, writeJSON } from "~/lib/safeStorage";

export const MAX_PANES = 4;
export const MIN_PANE_WIDTH = 320;
export const MIN_PANE_HEIGHT = 260;
export const SPLIT_MIN_STAGE_WIDTH = 900;
export const SPLIT_STORAGE_KEY = "tether:split:v1";

export type SplitDir = "row" | "col";
export type DropZone = "left" | "right" | "top" | "bottom" | "center";

export interface NewSessionHints {
  nodeHint?: string;
  workspaceHint?: string;
  worktreeHint?: string;
  kindHint?: "discussion";
  modeHint?: string;
}

export type LeafContent =
  | { kind: "session"; nodeId: string; sessionName: string }
  | ({ kind: "new" } & NewSessionHints);

export interface SplitLeaf {
  type: "leaf";
  id: string;
  content: LeafContent;
}

export interface SplitBranch {
  type: "branch";
  id: string;
  dir: SplitDir;
  /** Share of child `a`, kept within [0.15, 0.85] and each side's minimum size. */
  ratio: number;
  a: SplitNode;
  b: SplitNode;
}

export type SplitNode = SplitLeaf | SplitBranch;

export interface SplitState {
  root: SplitNode;
  focusedId: string;
}

let seq = 0;
function nextId(): string {
  return `p${++seq}`;
}

function syncSeq(node: SplitNode) {
  const m = /^p(\d+)$/.exec(node.id);
  if (m) seq = Math.max(seq, Number(m[1]));
  if (node.type === "branch") {
    syncSeq(node.a);
    syncSeq(node.b);
  }
}

function freshState(): SplitState {
  const id = nextId();
  return { root: { type: "leaf", id, content: { kind: "new" } }, focusedId: id };
}

export function leavesOf(node: SplitNode): SplitLeaf[] {
  return node.type === "leaf" ? [node] : [...leavesOf(node.a), ...leavesOf(node.b)];
}

export function countLeaves(node: SplitNode): number {
  return node.type === "leaf" ? 1 : countLeaves(node.a) + countLeaves(node.b);
}

export function firstLeaf(node: SplitNode): SplitLeaf {
  return node.type === "leaf" ? node : firstLeaf(node.a);
}

export function findLeaf(node: SplitNode, id: string): SplitLeaf | undefined {
  if (node.type === "leaf") return node.id === id ? node : undefined;
  return findLeaf(node.a, id) ?? findLeaf(node.b, id);
}

export function findSessionLeaf(node: SplitNode, nodeId: string, sessionName: string): SplitLeaf | undefined {
  if (node.type === "leaf") {
    return node.content.kind === "session" && node.content.nodeId === nodeId && node.content.sessionName === sessionName
      ? node
      : undefined;
  }
  return findSessionLeaf(node.a, nodeId, sessionName) ?? findSessionLeaf(node.b, nodeId, sessionName);
}

export function sessionKeysInTree(node: SplitNode): Set<string> {
  const keys = new Set<string>();
  for (const leaf of leavesOf(node)) {
    if (leaf.content.kind === "session") keys.add(`${leaf.content.nodeId}/${leaf.content.sessionName}`);
  }
  return keys;
}

export function focusedLeaf(state: SplitState): SplitLeaf {
  return findLeaf(state.root, state.focusedId) ?? firstLeaf(state.root);
}

/** Minimum pixel dimensions needed so every leaf in node stays at least MIN_PANE_WIDTH x MIN_PANE_HEIGHT. */
export function minSize(node: SplitNode): { width: number; height: number } {
  if (node.type === "leaf") return { width: MIN_PANE_WIDTH, height: MIN_PANE_HEIGHT };
  const a = minSize(node.a);
  const b = minSize(node.b);
  return node.dir === "row"
    ? { width: a.width + b.width, height: Math.max(a.height, b.height) }
    : { width: Math.max(a.width, b.width), height: a.height + b.height };
}

/** Clamps a split ratio to [0.15, 0.85] and, when pixel bounds are given, to each side's minimum size. */
export function clampRatio(ratio: number, minA?: number, minB?: number, total?: number): number {
  let lo = 0.15;
  let hi = 0.85;
  if (total !== undefined && total > 0 && minA !== undefined && minB !== undefined && total >= minA + minB) {
    lo = Math.max(lo, minA / total);
    hi = Math.min(hi, 1 - minB / total);
  }
  return lo <= hi ? Math.min(hi, Math.max(lo, ratio)) : Math.min(0.85, Math.max(0.15, ratio));
}

/**
 * Classifies a pointer position inside a leaf rect: the outer 25% along any
 * splittable edge targets a split in that direction (closest edge wins in
 * corners); everything else replaces the leaf.
 */
export function dropZoneAt(
  rect: { left: number; top: number; width: number; height: number },
  clientX: number,
  clientY: number,
  canRow: boolean,
  canCol: boolean,
): DropZone {
  if (rect.width <= 0 || rect.height <= 0) return "center";
  const x = (clientX - rect.left) / rect.width;
  const y = (clientY - rect.top) / rect.height;
  const hits: [DropZone, number][] = [];
  if (canRow && x < 0.25) hits.push(["left", x]);
  if (canRow && 1 - x < 0.25) hits.push(["right", 1 - x]);
  if (canCol && y < 0.25) hits.push(["top", y]);
  if (canCol && 1 - y < 0.25) hits.push(["bottom", 1 - y]);
  if (hits.length === 0) return "center";
  hits.sort((a, b) => a[1] - b[1]);
  return hits[0]![0];
}

function replaceNode(node: SplitNode, targetId: string, next: SplitNode): SplitNode {
  if (node.type === "leaf") return node.id === targetId ? next : node;
  const a = replaceNode(node.a, targetId, next);
  const b = replaceNode(node.b, targetId, next);
  return a === node.a && b === node.b ? node : { ...node, a, b };
}

function updateBranchRatio(node: SplitNode, branchId: string, ratio: number): SplitNode {
  if (node.type === "leaf") return node;
  if (node.id === branchId) return node.ratio === ratio ? node : { ...node, ratio };
  const a = updateBranchRatio(node.a, branchId, ratio);
  const b = updateBranchRatio(node.b, branchId, ratio);
  return a === node.a && b === node.b ? node : { ...node, a, b };
}

function removeMatching(
  node: SplitNode,
  pred: (leaf: SplitLeaf) => boolean,
): { node: SplitNode | null; fallbackFocus?: string } {
  if (node.type === "leaf") return pred(node) ? { node: null } : { node };
  const a = removeMatching(node.a, pred);
  const b = removeMatching(node.b, pred);
  if (a.node === null && b.node === null) return { node: null };
  if (a.node === null) return { node: b.node, fallbackFocus: firstLeaf(b.node!).id };
  if (b.node === null) return { node: a.node, fallbackFocus: firstLeaf(a.node).id };
  if (a.node === node.a && b.node === node.b) return { node };
  return { node: { ...node, a: a.node, b: b.node }, fallbackFocus: a.fallbackFocus ?? b.fallbackFocus };
}

function stripHints(node: SplitNode): SplitNode {
  if (node.type === "leaf") {
    return node.content.kind === "new" ? { type: "leaf", id: node.id, content: { kind: "new" } } : node;
  }
  return { ...node, a: stripHints(node.a), b: stripHints(node.b) };
}

function parseNode(raw: unknown, seenIds: Set<string>, seenSessions: Set<string>): SplitNode | undefined {
  if (!isRecord(raw) || typeof raw.id !== "string" || raw.id === "" || seenIds.has(raw.id)) return undefined;
  seenIds.add(raw.id);
  if (raw.type === "leaf") {
    if (!isRecord(raw.content)) return undefined;
    if (raw.content.kind === "new") return { type: "leaf", id: raw.id, content: { kind: "new" } };
    if (
      raw.content.kind === "session" &&
      typeof raw.content.nodeId === "string" &&
      raw.content.nodeId !== "" &&
      typeof raw.content.sessionName === "string" &&
      raw.content.sessionName !== ""
    ) {
      const key = `${raw.content.nodeId}/${raw.content.sessionName}`;
      if (seenSessions.has(key)) return undefined;
      seenSessions.add(key);
      return { type: "leaf", id: raw.id, content: { kind: "session", nodeId: raw.content.nodeId, sessionName: raw.content.sessionName } };
    }
    return undefined;
  }
  if (
    raw.type === "branch" &&
    (raw.dir === "row" || raw.dir === "col") &&
    typeof raw.ratio === "number" &&
    Number.isFinite(raw.ratio)
  ) {
    const a = parseNode(raw.a, seenIds, seenSessions);
    const b = parseNode(raw.b, seenIds, seenSessions);
    if (!a || !b) return undefined;
    return { type: "branch", id: raw.id, dir: raw.dir, ratio: clampRatio(raw.ratio), a, b };
  }
  return undefined;
}

/** Trust boundary for localStorage: accepts a valid tree within MAX_PANES with unique ids and sessions. */
export function splitOf(raw: unknown): SplitState | undefined {
  if (!isRecord(raw)) return undefined;
  const root = parseNode(raw.root, new Set(), new Set());
  if (!root || countLeaves(root) > MAX_PANES) return undefined;
  const focusedId = typeof raw.focusedId === "string" && findLeaf(root, raw.focusedId) ? raw.focusedId : firstLeaf(root).id;
  return { root, focusedId };
}

function load(): SplitState {
  const loaded = readJSON(SPLIT_STORAGE_KEY, splitOf);
  if (loaded) {
    syncSeq(loaded.root);
    return loaded;
  }
  return freshState();
}

export const useSplitSession = create<SplitState>(load);

let saving: ReturnType<typeof setTimeout> | undefined;
function save() {
  clearTimeout(saving);
  saving = undefined;
  const s = useSplitSession.getState();
  writeJSON(SPLIT_STORAGE_KEY, { root: stripHints(s.root), focusedId: s.focusedId });
}

useSplitSession.subscribe(() => {
  clearTimeout(saving);
  saving = setTimeout(save, 300);
});
if (typeof window !== "undefined") window.addEventListener("pagehide", () => saving !== undefined && save());

export const splitSession = {
  /** Focuses paneId if it exists in the tree. */
  focus(paneId: string) {
    const s = useSplitSession.getState();
    if (s.focusedId !== paneId && findLeaf(s.root, paneId)) useSplitSession.setState({ focusedId: paneId });
  },

  /**
   * Splits paneId along dir, placing a new leaf after (default) or before it,
   * and focuses the new leaf. If content is a session already open elsewhere in
   * the tree, focuses that leaf instead without duplicating.
   */
  split(paneId: string, dir: SplitDir, opts?: { content?: LeafContent; before?: boolean }): string | undefined {
    const s = useSplitSession.getState();
    const content: LeafContent = opts?.content ?? { kind: "new" };
    if (content.kind === "session") {
      const existing = findSessionLeaf(s.root, content.nodeId, content.sessionName);
      if (existing) {
        if (s.focusedId !== existing.id) useSplitSession.setState({ focusedId: existing.id });
        return existing.id;
      }
    }
    if (countLeaves(s.root) >= MAX_PANES) return undefined;
    const target = findLeaf(s.root, paneId);
    if (!target) return undefined;
    const added: SplitLeaf = { type: "leaf", id: nextId(), content };
    const branch: SplitBranch = {
      type: "branch",
      id: nextId(),
      dir,
      ratio: 0.5,
      a: opts?.before ? added : target,
      b: opts?.before ? target : added,
    };
    useSplitSession.setState({ root: replaceNode(s.root, paneId, branch), focusedId: added.id });
    return added.id;
  },

  /**
   * Replaces paneId's content and focuses it. If content is a session already
   * open in another leaf, focuses that leaf instead without duplicating.
   */
  replace(paneId: string, content: LeafContent): string {
    const s = useSplitSession.getState();
    if (content.kind === "session") {
      const existing = findSessionLeaf(s.root, content.nodeId, content.sessionName);
      if (existing) {
        if (s.focusedId !== existing.id) useSplitSession.setState({ focusedId: existing.id });
        return existing.id;
      }
    }
    const target = findLeaf(s.root, paneId);
    if (!target) return s.focusedId;
    const next: SplitLeaf = { ...target, content };
    useSplitSession.setState({ root: replaceNode(s.root, paneId, next), focusedId: paneId });
    return paneId;
  },

  /** Opens a session in the tree: focuses it if already open, else replaces the focused leaf. */
  openSession(nodeId: string, sessionName: string): string {
    return splitSession.replace(useSplitSession.getState().focusedId, { kind: "session", nodeId, sessionName });
  },

  /** Replaces the focused leaf with a new-session draft carrying optional route hints. */
  openNew(hints: NewSessionHints = {}): string {
    return splitSession.replace(useSplitSession.getState().focusedId, { kind: "new", ...hints });
  },

  /** Opens a session in a new right-hand split beside the focused pane, or focuses it if already open. */
  openBeside(nodeId: string, sessionName: string): string | undefined {
    return splitSession.split(useSplitSession.getState().focusedId, "row", {
      content: { kind: "session", nodeId, sessionName },
    });
  },

  /** Closes paneId and collapses its parent branch; no-op when only one pane remains. */
  close(paneId: string) {
    const s = useSplitSession.getState();
    if (s.root.type === "leaf") return;
    const res = removeMatching(s.root, (l) => l.id === paneId);
    if (!res.node || res.node === s.root) return;
    const focusedId = findLeaf(res.node, s.focusedId) ? s.focusedId : (res.fallbackFocus ?? firstLeaf(res.node).id);
    useSplitSession.setState({ root: res.node, focusedId });
  },

  /** Updates a branch's ratio, clamped to [0.15, 0.85]. */
  setRatio(branchId: string, ratio: number) {
    const s = useSplitSession.getState();
    const next = updateBranchRatio(s.root, branchId, clampRatio(ratio));
    if (next !== s.root) useSplitSession.setState({ root: next });
  },

  /**
   * Collapses every leaf showing a deleted session (or any session of a deleted
   * node); if the last pane is removed, falls back to a single new-session draft.
   */
  forget(nodeId: string, sessionName?: string) {
    const s = useSplitSession.getState();
    const res = removeMatching(
      s.root,
      (l) => l.content.kind === "session" && l.content.nodeId === nodeId && (sessionName === undefined || l.content.sessionName === sessionName),
    );
    if (res.node === s.root) return;
    if (res.node === null) {
      useSplitSession.setState(freshState());
      return;
    }
    const focusedId = findLeaf(res.node, s.focusedId) ? s.focusedId : (res.fallbackFocus ?? firstLeaf(res.node).id);
    useSplitSession.setState({ root: res.node, focusedId });
  },

  /** Resets to a single new-session leaf and clears persisted split layout (used on sign-out and in tests). */
  reset() {
    seq = 0;
    useSplitSession.setState(freshState());
    clearTimeout(saving);
    saving = undefined;
    removeItem(SPLIT_STORAGE_KEY);
  },
};

/** Whether paneId takes shortcuts and Esc; a view outside the split stage (undefined) or a single pane always does. */
export function usePaneFocused(paneId: string | undefined): boolean {
  return useSplitSession((s) => paneId === undefined || s.root.type === "leaf" || s.focusedId === paneId);
}

export function paneFocused(paneId: string | undefined): boolean {
  const s = useSplitSession.getState();
  return paneId === undefined || s.root.type === "leaf" || s.focusedId === paneId;
}

/** The focused leaf's content (referentially stable). */
export function useFocusedContent(): LeafContent {
  return useSplitSession((s) => focusedLeaf(s).content);
}
