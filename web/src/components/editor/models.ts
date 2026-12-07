// Editor model pool living outside React so switching tabs keeps models,
// undo history, unsaved edits, view states, and conflict state alive without
// statically importing Monaco.

import { Code, ConnectError } from "@connectrpc/connect";
import { useSyncExternalStore } from "react";

import type { EditorModels } from "~/components/editor/types";
import { isIdeSettingsPath, saveIdeSettingsJson } from "~/lib/ideSettings";
import { nodeApi } from "~/rpc/client";
import { reloadWorkspaceScripts } from "~/state/scripts";

export interface TextModelLike {
  getValue(): string;
  setValue(value: string): void;
  getAlternativeVersionId(): number;
  onDidChangeContent(listener: () => void): { dispose(): void };
  dispose(): void;
}

export type ConflictKind = "disk-changed" | "save-conflict";

export interface ModelEntry<M extends TextModelLike = TextModelLike> {
  key: string;
  nodeId: string;
  workspace: string;
  wsKey: string;
  path: string;
  model: M;
  baseModel: M | null;
  baseExists: boolean;
  baseSha256: string;
  sha256: string;
  savedVersionId: number;
  dirty: boolean;
  cursorLine: number;
  languageOverride: string | null;
  viewState: unknown;
  conflict: ConflictKind | null;
  saveError: string | null;
  diskText: string | null;
  diskSha256: string | null;
  lastUsed: number;
  subscription: { dispose(): void };
}

const DEFAULT_MAX_MODELS = 32;

export function modelKey(wsKey: string, path: string): string {
  return isIdeSettingsPath(path) ? path : `${wsKey}\0${path}`;
}

/** Stable URI encoding node, workspace, and relative path for future LSP wiring (docs/ide.md §7). */
export function editorUriString(scheme: "tether" | "tether-base", nodeId: string, workspace: string, path: string): string {
  const encodedPath = path.split("/").map(encodeURIComponent).join("/");
  return `${scheme}://${encodeURIComponent(nodeId)}/${encodeURIComponent(workspace)}/${encodedPath}`;
}

export class ModelPool<M extends TextModelLike = TextModelLike> {
  private readonly entries = new Map<string, ModelEntry<M>>();
  private readonly listeners = new Set<() => void>();
  private readonly saveListeners = new Set<(wsKey: string, path: string) => void>();
  private tick = 0;

  constructor(private readonly maxModels = DEFAULT_MAX_MODELS) {}

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  onSaved = (listener: (wsKey: string, path: string) => void): (() => void) => {
    this.saveListeners.add(listener);
    return () => {
      this.saveListeners.delete(listener);
    };
  };

  private emit() {
    for (const listener of this.listeners) listener();
  }

  get(wsKey: string, path: string): ModelEntry<M> | undefined {
    const entry = this.entries.get(modelKey(wsKey, path));
    if (entry) entry.lastUsed = ++this.tick;
    return entry;
  }

  register(opts: {
    nodeId: string;
    workspace: string;
    wsKey: string;
    path: string;
    model: M;
    sha256: string;
    baseModel?: M | null;
    baseExists?: boolean;
    baseSha256?: string;
  }): ModelEntry<M> {
    const key = modelKey(opts.wsKey, opts.path);
    const existing = this.entries.get(key);
    if (existing) {
      existing.lastUsed = ++this.tick;
      return existing;
    }
    this.evictIfNeeded();
    const savedVersionId = opts.model.getAlternativeVersionId();
    const entry: ModelEntry<M> = {
      key,
      nodeId: opts.nodeId,
      workspace: opts.workspace,
      wsKey: opts.wsKey,
      path: opts.path,
      model: opts.model,
      baseModel: opts.baseModel ?? null,
      baseExists: opts.baseExists ?? false,
      baseSha256: opts.baseSha256 ?? "",
      sha256: opts.sha256,
      savedVersionId,
      dirty: false,
      cursorLine: 1,
      languageOverride: null,
      viewState: null,
      conflict: null,
      saveError: null,
      diskText: null,
      diskSha256: null,
      lastUsed: ++this.tick,
      subscription: { dispose: () => {} },
    };
    entry.subscription = opts.model.onDidChangeContent(() => {
      const nextDirty = entry.model.getAlternativeVersionId() !== entry.savedVersionId;
      const hadError = entry.saveError !== null;
      entry.saveError = null;
      if (nextDirty !== entry.dirty || hadError) {
        entry.dirty = nextDirty;
        this.emit();
      }
    });
    this.entries.set(key, entry);
    this.emit();
    return entry;
  }

  private evictIfNeeded() {
    if (this.entries.size < this.maxModels) return;
    let oldest: ModelEntry<M> | undefined;
    for (const entry of this.entries.values()) {
      if (entry.dirty) continue;
      if (!oldest || entry.lastUsed < oldest.lastUsed) oldest = entry;
    }
    if (oldest) this.disposeEntry(oldest);
  }

  private disposeEntry(entry: ModelEntry<M>) {
    entry.subscription.dispose();
    entry.model.dispose();
    entry.baseModel?.dispose();
    this.entries.delete(entry.key);
  }

  isDirty(wsKey: string, path: string): boolean {
    return this.entries.get(modelKey(wsKey, path))?.dirty ?? false;
  }

  cursorLine(wsKey: string, path: string): number {
    return this.entries.get(modelKey(wsKey, path))?.cursorLine ?? 0;
  }

  setCursorLine(wsKey: string, path: string, line: number) {
    const entry = this.entries.get(modelKey(wsKey, path));
    if (entry) entry.cursorLine = line;
  }

  setLanguageOverride(wsKey: string, path: string, language: string | null) {
    const entry = this.entries.get(modelKey(wsKey, path));
    if (entry) entry.languageOverride = language;
  }

  conflictOf(wsKey: string, path: string): ConflictKind | null {
    return this.entries.get(modelKey(wsKey, path))?.conflict ?? null;
  }

  saveErrorOf(wsKey: string, path: string): string | null {
    return this.entries.get(modelKey(wsKey, path))?.saveError ?? null;
  }

  dirtyPaths(wsKey: string): string[] {
    const paths: string[] = [];
    for (const entry of this.entries.values()) {
      if ((entry.wsKey === wsKey || isIdeSettingsPath(entry.path)) && entry.dirty) paths.push(entry.path);
    }
    return paths;
  }

  /** Replaces a clean or reloaded model's text from disk and resets its saved version and conflict. */
  syncFromDisk(wsKey: string, path: string, text: string, sha256: string) {
    const entry = this.entries.get(modelKey(wsKey, path));
    if (!entry) return;
    if (entry.model.getValue() !== text) entry.model.setValue(text);
    entry.sha256 = sha256;
    entry.savedVersionId = entry.model.getAlternativeVersionId();
    entry.dirty = false;
    entry.conflict = null;
    entry.saveError = null;
    entry.diskText = null;
    entry.diskSha256 = null;
    this.emit();
  }

  setConflict(wsKey: string, path: string, conflict: ConflictKind | null, disk?: { text: string; sha256: string }) {
    const entry = this.entries.get(modelKey(wsKey, path));
    if (!entry) return;
    entry.conflict = conflict;
    if (disk) {
      entry.diskText = disk.text;
      entry.diskSha256 = disk.sha256;
    } else if (conflict === null) {
      entry.diskText = null;
      entry.diskSha256 = null;
    }
    this.emit();
  }

  async save(wsKey: string, path: string, force = false): Promise<void> {
    const entry = this.entries.get(modelKey(wsKey, path));
    if (!entry) return;
    const version = entry.model.getAlternativeVersionId();
    if (isIdeSettingsPath(entry.path)) {
      try {
        saveIdeSettingsJson(entry.model.getValue());
        entry.savedVersionId = version;
        entry.dirty = entry.model.getAlternativeVersionId() !== version;
        entry.saveError = null;
        this.emit();
        return;
      } catch (err) {
        entry.saveError = err instanceof Error ? err.message : String(err);
        this.emit();
        throw err;
      }
    }
    try {
      const res = await nodeApi(entry.nodeId).files.writeFile({
        workspace: entry.workspace,
        path: entry.path,
        text: entry.model.getValue(),
        expectedSha256: force ? "" : entry.sha256,
        force,
      });
      entry.sha256 = res.sha256;
      entry.savedVersionId = version;
      entry.dirty = entry.model.getAlternativeVersionId() !== version;
      entry.conflict = null;
      entry.diskText = null;
      entry.diskSha256 = null;
      this.emit();
      for (const listener of this.saveListeners) listener(wsKey, path);
      if (entry.path === ".tether/scripts.json") {
        reloadWorkspaceScripts(entry.nodeId, entry.workspace);
      }
    } catch (err) {
      if (ConnectError.from(err).code === Code.FailedPrecondition) {
        entry.conflict = "save-conflict";
        this.emit();
        return;
      }
      throw err;
    }
  }

  close(wsKey: string, path: string) {
    const entry = this.entries.get(modelKey(wsKey, path));
    if (!entry) return;
    this.disposeEntry(entry);
    this.emit();
  }
}

export const modelPool = new ModelPool();

export const editorModels: EditorModels = {
  useDirty(wsKey, path) {
    return useSyncExternalStore(
      modelPool.subscribe,
      () => modelPool.isDirty(wsKey, path),
      () => false,
    );
  },
  dirtyPaths(wsKey) {
    return modelPool.dirtyPaths(wsKey);
  },
  save(wsKey, path) {
    return modelPool.save(wsKey, path);
  },
  onSaved(listener) {
    return modelPool.onSaved(listener);
  },
  cursorLine(wsKey, path) {
    return modelPool.cursorLine(wsKey, path);
  },
  close(wsKey, path) {
    modelPool.close(wsKey, path);
  },
};
