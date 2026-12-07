// The side panes of each conversation: which are open, as tabs of which
// column, which tab each column shows and how wide it is, plus what each pane
// shows per workspace. A pane opens as a tab of the column last used, with the
// whole height to itself (t3code's right panel tabs, VS Code's panel); a
// second column beside it is there only when asked for. Everything is kept in
// localStorage so a reload, or another conversation, finds the panes as left.

import { create } from "zustand";

import { isRecord, readJSON, writeJSON } from "~/lib/safeStorage";

export type PaneKind = "tasks" | "terminal" | "diff" | "files" | "knowledge" | "sidechat" | "services" | "browser";
const PANE_KINDS: readonly PaneKind[] = ["tasks", "terminal", "diff", "files", "knowledge", "sidechat", "services", "browser"];
/**
 * A column's panes are its tabs, in order, active the one it shows; width
 * is px, 0 until the column is resized (the default is derived from the
 * room); id tells the columns apart as they come and go, so the panes of one
 * stay mounted when the other closes.
 */
export interface PaneColumn {
  id: number;
  panes: PaneKind[];
  active: PaneKind;
  width: number;
}
export interface PaneLayout {
  columns: PaneColumn[];
  maximized: PaneKind | null;
  lastColumn: number;
}
export type DiffScope = "all" | "staged" | "unstaged" | "session" | "branch" | `commit:${string}`;
/** The views of the Git pane. */
export type GitTab = "changes" | "worktrees" | "graph";
/** What a session's Git pane shows: worktree undefined is the session's own work tree, "" the workspace's. */
export interface GitView {
  tab: GitTab;
  worktree?: string;
}
export interface FilesState {
  tabs: string[];
  active: string | null;
  /** The one tab opened in preview mode (italic); replaced by the next preview until pinned. */
  preview?: string;
  tree: boolean;
  treeSide: "left" | "right";
  treeWidth: number;
  line?: number;
  lineNonce?: number;
  /** Bumped when opening or following a file without a line, so review mode scrolls to its first hunk. */
  hunkNonce?: number;
}

export interface PanesState {
  /** By scope, the newest MAX_LAYOUTS kept. */
  layouts: Record<string, PaneLayout & { touched: number }>;
  /** What a conversation never laid out opens with. */
  lastLayout: PaneLayout;
  /** By scope: whether the IDE window's editor follows the files the agent of that session changes (default true). */
  followAgent: Record<string, boolean>;
  /** By wsKey. */
  files: Record<string, FilesState>;
  /** By wsKey: the terminal shown. */
  terminals: Record<string, string | null>;
  /** By nodeId: the browser tab shown. */
  browserTabs: Record<string, string | null>;
  /** By nodeId: the shell id last chosen for new terminals. */
  terminalShells: Record<string, string>;
  /** By wsKey. */
  diffScope: Record<string, DiffScope>;
  /** By gitKey: the ref the "branch" diff scope compares with, ListWorktreesResponse.default_base_ref when unset. */
  diffBase: Record<string, string>;
  /** By scope: when finished tasks were cleared, in ms. */
  tasksClearedAt: Record<string, number>;
}

export const MAX_COLUMNS = 2;

/**
 * For this page only: what the IDE window shows, the workspace whose files,
 * terminal commands and diff jumps go to it instead of a session's panes, and
 * the scope of the agent panel's session, whose following picks made there pause.
 */
let ideWindow: { wsKey: string; scope: string | undefined } | null = null;

/** Pauses following the agent in the IDE window when it shows wsKey and a pick there switched files. */
function pausedFollow(s: PanesState, wsKey: string, switched: boolean): Partial<PanesState> {
  return switched && ideWindow?.wsKey === wsKey && ideWindow.scope ? { followAgent: { ...s.followAgent, [ideWindow.scope]: false } } : {};
}
const MAX_LAYOUTS = 200;
const STORAGE_KEY = "tether:panes:v1";

export const EMPTY_LAYOUT: PaneLayout = { columns: [], maximized: null, lastColumn: 0 };
export const DEFAULT_FILES: FilesState = { tabs: [], active: null, tree: true, treeSide: "right", treeWidth: 240 };

const initial: PanesState = {
  layouts: {},
  lastLayout: EMPTY_LAYOUT,
  followAgent: {},
  files: {},
  terminals: {},
  browserTabs: {},
  terminalShells: {},
  diffScope: {},
  diffBase: {},
  tasksClearedAt: {},
};

/** Tests render without a DOM; they start empty, as does a device whose stored panes do not parse. */
function load(): PanesState {
  return readJSON(STORAGE_KEY, panesOf) ?? initial;
}

const isNumber = (v: unknown): v is number => typeof v === "number" && Number.isFinite(v);
const isStrings = (v: unknown): v is string[] => Array.isArray(v) && v.every((x) => typeof x === "string");
const isKind = (v: unknown): v is PaneKind => PANE_KINDS.includes(v as PaneKind);

/** A stored column; one kept before columns had tabs (its panes stacked, with heights) shows its bottom pane. */
function columnFrom(v: unknown): PaneColumn | undefined {
  if (!isRecord(v) || !isNumber(v.id) || !isNumber(v.width) || !isStrings(v.panes)) return undefined;
  const panes = v.panes.filter(isKind);
  if (panes.length === 0) return undefined;
  return { id: v.id, panes, active: isKind(v.active) && panes.includes(v.active) ? v.active : panes.at(-1)!, width: v.width };
}

/** A stored layout, its maximized pane the one its column shows. */
function layoutFrom(v: unknown): PaneLayout | undefined {
  if (!isRecord(v) || !Array.isArray(v.columns) || !isNumber(v.lastColumn)) return undefined;
  const columns = v.columns.flatMap((c: unknown) => columnFrom(c) ?? []).slice(0, MAX_COLUMNS);
  const maximized = isKind(v.maximized) && columns.some((c) => c.panes.includes(v.maximized as PaneKind)) ? v.maximized : null;
  return {
    columns: columns.map((c) => (maximized && c.panes.includes(maximized) ? { ...c, active: maximized } : c)),
    maximized,
    lastColumn: Math.max(0, Math.min(v.lastColumn, columns.length - 1)),
  };
}

function isFiles(v: unknown): v is FilesState {
  return (
    isRecord(v) &&
    isStrings(v.tabs) &&
    (v.active === null || typeof v.active === "string") &&
    (v.preview === undefined || typeof v.preview === "string") &&
    typeof v.tree === "boolean" &&
    isNumber(v.treeWidth)
  );
}

/** The entries of a stored record that check accepts. */
function entriesOf<T>(v: unknown, check: (x: unknown) => x is T): Record<string, T> {
  return isRecord(v) ? (Object.fromEntries(Object.entries(v).filter(([, x]) => check(x))) as Record<string, T>) : {};
}

/** The stored panes, keeping what has the shape this version reads. */
function panesOf(raw: unknown): PanesState | undefined {
  if (!isRecord(raw)) return undefined;
  const layouts = Object.entries(isRecord(raw.layouts) ? raw.layouts : {}).flatMap(([scope, x]) => {
    const layout = layoutFrom(x);
    return layout && isRecord(x) && isNumber(x.touched) ? [[scope, { ...layout, touched: x.touched }] as const] : [];
  });
  return {
    layouts: Object.fromEntries(layouts),
    lastLayout: { ...(layoutFrom(raw.lastLayout) ?? EMPTY_LAYOUT), maximized: null },
    followAgent: entriesOf(raw.followAgent, (x): x is boolean => typeof x === "boolean"),
    files: entriesOf(raw.files, isFiles),
    terminals: entriesOf(raw.terminals, (x): x is string | null => x === null || typeof x === "string"),
    browserTabs: entriesOf(raw.browserTabs, (x): x is string | null => x === null || typeof x === "string"),
    terminalShells: entriesOf(raw.terminalShells, (x): x is string => typeof x === "string"),
    diffScope: entriesOf(raw.diffScope, (x): x is DiffScope => typeof x === "string"),
    diffBase: entriesOf(raw.diffBase, (x): x is string => typeof x === "string"),
    tasksClearedAt: entriesOf(raw.tasksClearedAt, isNumber),
  };
}

export const usePanes = create<PanesState>(load);

let saving: ReturnType<typeof setTimeout> | undefined;
function save() {
  clearTimeout(saving);
  saving = undefined;
  writeJSON(STORAGE_KEY, usePanes.getState());
}
usePanes.subscribe(() => {
  clearTimeout(saving);
  saving = setTimeout(save, 300);
});
// Leaving the page within those 300 ms keeps the last change too.
if (typeof window !== "undefined") window.addEventListener("pagehide", () => saving !== undefined && save());

/** A workspace's key in files, terminals and diffScope; workspaceName is the resource name. */
export function wsKey(nodeId: string, workspaceName: string): string {
  return `${nodeId}/${workspaceName}`;
}

export function layoutOf(state: PanesState, scope: string): PaneLayout {
  return state.layouts[scope] ?? state.lastLayout;
}

export function useLayout(scope: string): PaneLayout {
  return usePanes((s) => layoutOf(s, scope));
}

export function followAgentOf(state: PanesState, scope: string): boolean {
  return state.followAgent[scope] ?? true;
}

export function useFollowAgent(scope: string): boolean {
  return usePanes((s) => followAgentOf(s, scope));
}

export function useFiles(wsKey: string): FilesState {
  return usePanes((s) => s.files[wsKey] ?? DEFAULT_FILES);
}

export function useTerminal(wsKey: string): string | null {
  return usePanes((s) => s.terminals[wsKey] ?? null);
}

export function useBrowserTab(nodeId: string): string | null {
  return usePanes((s) => s.browserTabs[nodeId] ?? null);
}

export function useTerminalShell(nodeId: string): string {
  return usePanes((s) => s.terminalShells[nodeId] ?? "");
}

export function useDiffScope(wsKey: string): DiffScope {
  return usePanes((s) => s.diffScope[wsKey] ?? "all");
}

export function useDiffBase(gitKey: string): string | undefined {
  return usePanes((s) => s.diffBase[gitKey]);
}

/** By scope, for this page only: a work tree picked in another session's pane says nothing here. */
const useGitViews = create<Record<string, GitView>>(() => ({}));
const DEFAULT_GIT_VIEW: GitView = { tab: "changes" };

export function useGitView(scope: string): GitView {
  return useGitViews((s) => s[scope] ?? DEFAULT_GIT_VIEW);
}

export function useTasksClearedAt(scope: string): number {
  return usePanes((s) => s.tasksClearedAt[scope] ?? 0);
}

/**
 * By scope, for this page only: the pane last asked for, which is the one a
 * narrow screen shows, and whether the panes were sent away (the work rail's
 * toggle, a click on the chat, Esc, Back), still open but off screen.
 */
export interface PaneView {
  latest: PaneKind | null;
  away: boolean;
  /** Transient Codex-style "new tab" launcher shown in the right panel without persisting to localStorage. */
  launcher: boolean;
  /** The pane asked for until it takes the keyboard; one mounted again (another layout, a conversation come back to) leaves it be. */
  asked: PaneKind | null;
  /** How PaneArea places the panes now, which decides what is on screen. */
  mode: PaneMode;
}
export type PaneMode = "columns" | "overlay" | "sheet";
export const usePaneView = create<Record<string, PaneView>>(() => ({}));
const NO_VIEW: PaneView = { latest: null, away: false, launcher: false, asked: null, mode: "columns" };

export function usePaneViewOf(scope: string): PaneView {
  return usePaneView((s) => s[scope] ?? NO_VIEW);
}

export function setView(scope: string, view: Partial<PaneView>) {
  usePaneView.setState((s) => ({ [scope]: { ...(s[scope] ?? NO_VIEW), ...view } }));
}

/** The pane a narrow screen shows: the one last asked for while it is open, else the newest placed. */
export function currentPane(scope: string): PaneKind | null {
  const layout = layoutOf(usePanes.getState(), scope);
  const latest = usePaneView.getState()[scope]?.latest;
  return latest && isOpen(layout, latest) ? latest : latestPane(layout);
}

/**
 * Whether kind is on screen: open and not away, the tab its column shows,
 * neither under another pane that is maximized nor in the column a floating
 * one leaves out, and on a phone the one the sheet shows.
 */
export function isShown(scope: string, kind: PaneKind): boolean {
  const layout = layoutOf(usePanes.getState(), scope);
  const view = usePaneView.getState()[scope] ?? NO_VIEW;
  if (!isOpen(layout, kind) || view.away) return false;
  if (view.mode === "sheet") return currentPane(scope) === kind;
  if (layout.maximized) return !view.launcher && layout.maximized === kind;
  const at = columnOf(layout, kind);
  if (view.launcher && at === layout.lastColumn) return false;
  return layout.columns[at]!.active === kind && (view.mode === "columns" || at === layout.lastColumn);
}

/** The column holding kind, or -1. */
export function columnOf(layout: PaneLayout, kind: PaneKind): number {
  return layout.columns.findIndex((c) => c.panes.includes(kind));
}

export function isOpen(layout: PaneLayout, kind: PaneKind): boolean {
  return columnOf(layout, kind) !== -1;
}

/** The pane asked for last: the tab shown by the column panes last went to. */
export function latestPane(layout: PaneLayout): PaneKind | null {
  return layout.columns[layout.lastColumn]?.active ?? null;
}

/** Whether kind can go to a column of its own, beside the one it shares, or to the other one. */
export function canMoveToOtherColumn(layout: PaneLayout, kind: PaneKind): boolean {
  return layout.columns.length === MAX_COLUMNS || layout.columns[columnOf(layout, kind)]!.panes.length > 1;
}

function withPane(column: PaneColumn, kind: PaneKind): PaneColumn {
  return { ...column, panes: [...column.panes, kind], active: kind };
}

/** The column without kind; closing the tab it shows shows the one after it, or before it at the end. */
function withoutPane(column: PaneColumn, kind: PaneKind): PaneColumn {
  const i = column.panes.indexOf(kind);
  const panes = column.panes.filter((_, j) => j !== i);
  return { ...column, panes, active: column.active === kind ? panes[Math.min(i, panes.length - 1)]! : column.active };
}

/** A column beside the others, of which there is at most one. */
function newColumn(kind: PaneKind, others: PaneColumn[]): PaneColumn {
  return { id: others.some((c) => c.id === 0) ? 1 : 0, panes: [kind], active: kind, width: 0 };
}

/** The layout with kind shown: the tab it has, or a new one of the column last used. */
export function placed(layout: PaneLayout, kind: PaneKind): PaneLayout {
  const at = columnOf(layout, kind);
  const { columns, lastColumn } = layout;
  const replace = (i: number, column: PaneColumn) => columns.map((c, j) => (j === i ? column : c));
  if (at !== -1) return { ...layout, columns: replace(at, { ...columns[at]!, active: kind }), lastColumn: at };
  if (columns.length === 0) return { ...layout, columns: [newColumn(kind, columns)], lastColumn: 0 };
  return { ...layout, columns: replace(lastColumn, withPane(columns[lastColumn]!, kind)) };
}

/** The layout without kind; a column left empty goes. */
export function removed(layout: PaneLayout, kind: PaneKind): PaneLayout {
  const at = columnOf(layout, kind);
  if (at === -1) return layout;
  const left = layout.columns[at]!.panes.length === 1;
  const columns = left ? layout.columns.filter((_, j) => j !== at) : layout.columns.map((c, j) => (j === at ? withoutPane(c, kind) : c));
  const shifted = left && at < layout.lastColumn ? layout.lastColumn - 1 : layout.lastColumn;
  // A maximized column keeps covering the chat with the tab that takes the closed one's place.
  const maximized = layout.maximized === kind ? (left ? null : columns[at]!.active) : layout.maximized;
  return { columns, maximized, lastColumn: Math.max(0, Math.min(shifted, columns.length - 1)) };
}

/** Moves kind into a column of its own beside the one it shares, or into the other column, as its tab shown there. */
export function moved(layout: PaneLayout, kind: PaneKind): PaneLayout {
  if (!canMoveToOtherColumn(layout, kind)) return layout;
  if (layout.columns.length === 1) {
    return { ...layout, columns: [withoutPane(layout.columns[0]!, kind), newColumn(kind, layout.columns)], lastColumn: 1 };
  }
  const from = columnOf(layout, kind);
  const columns = layout.columns
    .map((c, j) => (j === from ? (c.panes.length > 1 ? withoutPane(c, kind) : undefined) : withPane(c, kind)))
    .filter((c) => c !== undefined);
  return { ...layout, columns, lastColumn: columns.findIndex((c) => c.panes.includes(kind)) };
}

function trimmed(layouts: PanesState["layouts"]): PanesState["layouts"] {
  const scopes = Object.keys(layouts);
  if (scopes.length <= MAX_LAYOUTS) return layouts;
  const kept = scopes.sort((a, b) => layouts[b]!.touched - layouts[a]!.touched).slice(0, MAX_LAYOUTS);
  return Object.fromEntries(kept.map((s) => [s, layouts[s]!]));
}

function setLayout(scope: string, change: (layout: PaneLayout) => PaneLayout) {
  usePanes.setState((s) => {
    const { touched: _, ...layout } = s.layouts[scope] ?? { ...s.lastLayout, touched: 0 };
    const next = change(layout);
    // A new conversation opens with these panes, but beside its chat, not over it.
    return { layouts: trimmed({ ...s.layouts, [scope]: { ...next, touched: Date.now() } }), lastLayout: { ...next, maximized: null } };
  });
}

function setFilesOf(wsKey: string, change: (files: FilesState) => Partial<FilesState>) {
  usePanes.setState((s) => {
    const files = s.files[wsKey] ?? DEFAULT_FILES;
    return { files: { ...s.files, [wsKey]: { ...files, ...change(files) } } };
  });
}

export const panes = {
  /** Closes a pane on screen; one open but off it is brought into view instead. */
  toggle(scope: string, kind: PaneKind) {
    if (isShown(scope, kind)) panes.close(scope, kind);
    else panes.open(scope, kind);
  },
  /** Places kind and shows it: a maximized column showing it instead stays maximized, another one is restored. */
  open(scope: string, kind: PaneKind) {
    setLayout(scope, (l) => {
      const next = placed(l, kind);
      const sameColumn = next.maximized !== null && columnOf(next, next.maximized) === columnOf(next, kind);
      return { ...next, maximized: sameColumn ? kind : null };
    });
    setView(scope, { latest: kind, away: false, launcher: false, asked: kind });
  },
  /** Opens the transient "new tab" launcher in the right panel. */
  openLauncher(scope: string) {
    setView(scope, { launcher: true, away: false });
  },
  /** Closes the transient "new tab" launcher without altering open pane tabs. */
  closeLauncher(scope: string) {
    setView(scope, { launcher: false });
  },
  /** The pane asked for has taken the keyboard. */
  focused(scope: string) {
    setView(scope, { asked: null });
  },
  close(scope: string, kind: PaneKind) {
    setLayout(scope, (l) => removed(l, kind));
  },
  /** Sending the panes away also restores a maximized one and closes any open launcher tab. */
  setAway(scope: string, away: boolean) {
    setView(scope, away ? { away: true, launcher: false } : { away: false });
    if (away && layoutOf(usePanes.getState(), scope).maximized) panes.maximize(scope, null);
  },
  /** Brings the panes back with the one a narrow screen shows in front; with none open, opens the files pane. */
  reveal(scope: string) {
    const view = usePaneView.getState()[scope] ?? NO_VIEW;
    const hasCols = layoutOf(usePanes.getState(), scope).columns.length > 0;
    if (hasCols) {
      panes.open(scope, currentPane(scope) ?? "files");
    } else if (view.mode === "sheet") {
      panes.open(scope, "files");
    } else {
      panes.openLauncher(scope);
    }
  },
  /** Right-panel toggle: collapses the visible panel as-is, restores parked panes, or opens the new-tab launcher when empty. */
  toggleArea(scope: string) {
    const view = usePaneView.getState()[scope] ?? NO_VIEW;
    const hasCols = layoutOf(usePanes.getState(), scope).columns.length > 0;
    if ((hasCols || view.launcher) && !view.away) panes.setAway(scope, true);
    else if (hasCols) panes.setAway(scope, false);
    else panes.openLauncher(scope);
  },
  closeAll(scope: string) {
    setLayout(scope, () => EMPTY_LAYOUT);
    setView(scope, { launcher: false });
  },
  /** Maximizes kind's column showing kind, or with null restores it. */
  maximize(scope: string, kind: PaneKind | null) {
    setLayout(scope, (l) => (kind ? { ...placed(l, kind), maximized: kind } : { ...l, maximized: null }));
  },
  /** Maximizes the pane opened last, bringing the panes back if they were away, or restores the maximized one. */
  toggleMaximized(scope: string) {
    const kind = currentPane(scope);
    if (layoutOf(usePanes.getState(), scope).maximized) return panes.maximize(scope, null);
    if (!kind) return;
    panes.open(scope, kind);
    panes.maximize(scope, kind);
  },
  moveToOtherColumn(scope: string, kind: PaneKind) {
    setLayout(scope, (l) => moved(l, kind));
  },
  /** The columns' widths after a drag, one per column. */
  resizeColumns(scope: string, widths: number[]) {
    setLayout(scope, (l) => ({ ...l, columns: l.columns.map((c, j) => ({ ...c, width: widths[j]! })) }));
  },
  setFollowAgent(scope: string, on: boolean) {
    usePanes.setState((s) => (followAgentOf(s, scope) === on ? s : { followAgent: { ...s.followAgent, [scope]: on } }));
  },
  /** Shows a file the agent of scope changed in the IDE window's editor, unless following it is paused. */
  followFile(scope: string, wsKey: string, path: string) {
    if (!followAgentOf(usePanes.getState(), scope)) return;
    setFilesOf(wsKey, (f) => ({
      tabs: f.tabs.includes(path) ? f.tabs : [...f.tabs, path],
      active: path,
      preview: f.preview === path ? undefined : f.preview,
      line: undefined,
      hunkNonce: (f.hunkNonce ?? 0) + 1,
    }));
  },
  /** Opens path in the workspace's single preview tab (italic), replacing any previous unpinned preview tab. */
  previewFile(wsKey: string, path: string) {
    usePanes.setState((s) => {
      const f = s.files[wsKey] ?? DEFAULT_FILES;
      const switched = f.active !== null && f.active !== path;
      const existing = f.tabs.includes(path);
      const replaceAt = !existing && f.preview !== undefined ? f.tabs.indexOf(f.preview) : -1;
      const tabs = existing
        ? f.tabs
        : replaceAt !== -1
          ? f.tabs.map((t, i) => (i === replaceAt ? path : t))
          : [...f.tabs, path];
      return {
        files: {
          ...s.files,
          [wsKey]: {
            ...f,
            tabs,
            active: path,
            preview: existing ? f.preview : path,
            line: undefined,
            hunkNonce: (f.hunkNonce ?? 0) + 1,
          },
        },
        ...pausedFollow(s, wsKey, switched),
      };
    });
  },
  /** Pins the preview tab if it currently holds path. */
  pinFile(wsKey: string, path: string) {
    usePanes.setState((s) => {
      const f = s.files[wsKey];
      if (!f || f.preview !== path) return s;
      return { files: { ...s.files, [wsKey]: { ...f, preview: undefined } } };
    });
  },
  /** Switches to an open tab by hand, which in the IDE window pauses following the agent. */
  selectFile(wsKey: string, path: string) {
    usePanes.setState((s) => {
      const f = s.files[wsKey] ?? DEFAULT_FILES;
      return {
        files: { ...s.files, [wsKey]: { ...f, active: path, line: undefined } },
        ...pausedFollow(s, wsKey, f.active !== path),
      };
    });
  },
  /** Opens a file in the files pane of scope, or in the IDE window's editor while that shows the workspace. */
  openFile(scope: string, wsKey: string, path: string, line?: number) {
    if (ideWindow?.wsKey !== wsKey) panes.open(scope, "files");
    panes.showFile(wsKey, path, line);
  },
  /** Makes path the workspace's file shown, at line; in the IDE window, showing another than the one shown pauses following the agent. */
  showFile(wsKey: string, path: string, line?: number) {
    usePanes.setState((s) => {
      const f = s.files[wsKey] ?? DEFAULT_FILES;
      const switched = f.active !== null && f.active !== path;
      return {
        files: {
          ...s.files,
          [wsKey]: {
            ...f,
            tabs: f.tabs.includes(path) ? f.tabs : [...f.tabs, path],
            active: path,
            preview: f.preview === path ? undefined : f.preview,
            line,
            lineNonce: line !== undefined ? (f.lineNonce ?? 0) + 1 : f.lineNonce,
            hunkNonce: line === undefined ? (f.hunkNonce ?? 0) + 1 : f.hunkNonce,
          },
        },
        ...pausedFollow(s, wsKey, switched),
      };
    });
  },
  /** The IDE window shows the workspace of wsKey, and the session of scope in its agent panel, until the returned function is called. */
  showIde(wsKey: string, scope: string | undefined): () => void {
    ideWindow = { wsKey, scope };
    return () => {
      ideWindow = null;
    };
  },
  /** Whether the IDE window currently shows the workspace of wsKey. */
  isIde(wsKey: string): boolean {
    return ideWindow?.wsKey === wsKey;
  },
  closeFiles(wsKey: string, paths: readonly string[]) {
    const drop = new Set(paths);
    setFilesOf(wsKey, (f) => {
      const tabs = f.tabs.filter((t) => !drop.has(t));
      let active = f.active;
      if (active !== null && drop.has(active)) {
        const i = f.tabs.indexOf(active);
        active = f.tabs.slice(i + 1).find((t) => !drop.has(t)) ?? tabs.at(-1) ?? null;
      }
      const preview = f.preview !== undefined && drop.has(f.preview) ? undefined : f.preview;
      return { tabs, active, preview, line: active === f.active ? f.line : undefined };
    });
  },
  closeFile(wsKey: string, path: string) {
    panes.closeFiles(wsKey, [path]);
  },
  setFiles(wsKey: string, patch: Partial<FilesState>) {
    setFilesOf(wsKey, () => patch);
  },
  openTerminal(scope: string, wsKey: string, name: string) {
    panes.open(scope, "terminal");
    panes.setTerminal(wsKey, name);
  },
  setTerminal(wsKey: string, name: string | null) {
    usePanes.setState((s) => ({ terminals: { ...s.terminals, [wsKey]: name } }));
  },
  openBrowserTab(scope: string, nodeId: string, name: string) {
    panes.open(scope, "browser");
    panes.setBrowserTab(nodeId, name);
  },
  setBrowserTab(nodeId: string, name: string | null) {
    usePanes.setState((s) => ({ browserTabs: { ...s.browserTabs, [nodeId]: name } }));
  },
  setTerminalShell(nodeId: string, shell: string) {
    usePanes.setState((s) => ({ terminalShells: { ...s.terminalShells, [nodeId]: shell } }));
  },
  setDiffScope(wsKey: string, scope: DiffScope) {
    usePanes.setState((s) => ({ diffScope: { ...s.diffScope, [wsKey]: scope } }));
  },
  setDiffBase(gitKey: string, ref: string) {
    usePanes.setState((s) => ({ diffBase: { ...s.diffBase, [gitKey]: ref } }));
  },
  /** Switches the Git pane of scope to tab, and to another work tree when worktree is given. */
  showGit(scope: string, tab: GitTab, worktree?: string) {
    useGitViews.setState((s) => ({ [scope]: { tab, worktree: worktree ?? s[scope]?.worktree } }));
  },
  /** Hides the finished tasks that ended at or before through, a time on the node's clock (see finishedTasks). */
  clearCompletedTasks(scope: string, through: number) {
    usePanes.setState((s) => ({ tasksClearedAt: { ...s.tasksClearedAt, [scope]: through } }));
  },
  /** Runs or inserts command in the workspace's terminal: in the terminal pane of scope, or the IDE window's panel while it shows the workspace. */
  runTerminalCommand(scope: string, wsKey: string, command: string, mode: TerminalCommandMode = "run") {
    if (ideWindow?.wsKey !== wsKey) panes.open(scope, "terminal");
    usePendingTerminalCmd.setState((s) => ({ [wsKey]: { command, mode, nonce: (s[wsKey]?.nonce ?? 0) + 1 } }));
  },
  consumeTerminalCommand(wsKey: string) {
    usePendingTerminalCmd.setState({ [wsKey]: null });
  },
  /** Asks the conversation of scope to scroll to itemId, unfolding the turn or work group it is in. */
  showInTimeline(scope: string, itemId: string) {
    useTimelineJump.setState((s) => ({ [scope]: { itemId, nonce: (s[scope]?.nonce ?? 0) + 1 } }));
  },
  consumeTimelineJump(scope: string) {
    useTimelineJump.setState({ [scope]: null });
  },
  /** Opens the diff pane of scope at line of path, a path as the pane shows it; in the IDE window, its source control. */
  showDiffLine(scope: string, wsKey: string, path: string, line: number) {
    if (ideWindow?.wsKey !== wsKey) panes.open(scope, "diff");
    useDiffJump.setState((s) => ({ [wsKey]: { path, line, nonce: (s[wsKey]?.nonce ?? 0) + 1 } }));
  },
  /** Opens the diff pane of scope at the top of path: as the pane shows it, or as a tool wrote it (absolute or relative); in the IDE window, its source control. */
  showDiffFile(scope: string, wsKey: string, path: string) {
    if (ideWindow?.wsKey !== wsKey) panes.open(scope, "diff");
    useDiffJump.setState((s) => ({ [wsKey]: { path, nonce: (s[wsKey]?.nonce ?? 0) + 1 } }));
  },
  consumeDiffJump(wsKey: string) {
    useDiffJump.setState({ [wsKey]: null });
  },
};

/** By wsKey, for this page only: the file, and the line of it, the diff pane is asked to show, until it takes it. */
export const useDiffJump = create<Record<string, { path: string; line?: number; nonce: number } | null>>(() => ({}));

export type TerminalCommandMode = "run" | "insert";

export interface PendingTerminalCommand {
  command: string;
  mode: TerminalCommandMode;
  nonce: number;
}

export const usePendingTerminalCmd = create<Record<string, PendingTerminalCommand | null>>(() => ({}));

export function usePendingTerminalCommand(wsKey: string): PendingTerminalCommand | null {
  return usePendingTerminalCmd((s) => s[wsKey] ?? null);
}

/** By scope, for this page only: the item a pane asked the conversation to scroll to, until the conversation takes it. */
export const useTimelineJump = create<Record<string, { itemId: string; nonce: number } | null>>(() => ({}));
