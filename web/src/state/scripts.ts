// Workspace scripts fetched via ListScripts (app + .trizano/scripts.json +
// node scripts.json), cached by wsKey and reloaded on WorkspaceChanged or after
// saving .trizano/scripts.json.

import { ConnectError } from "@connectrpc/connect";
import { useEffect } from "react";
import { create } from "zustand";

import type { ProjectScript } from "@trizano/proto/node/v1/workspace";

import { nodeApi } from "~/rpc/client";
import { wsKey } from "~/state/panes";
import { onAppStoreReset, storeEpoch, useAppStore } from "~/state/store";
import { toast } from "~/state/toast";
import { tr } from "~/lib/i18n";

export interface ScriptsEntry {
  scripts: ProjectScript[];
  error?: string;
}

export const useScriptsStore = create<{ byWs: Record<string, ScriptsEntry> }>(() => ({ byWs: {} }));

const watched = new Map<string, { nodeId: string; workspace: string; count: number }>();
const requestSeq = new Map<string, number>();
const EMPTY: ProjectScript[] = [];

function drop(keep: (key: string) => boolean) {
  useScriptsStore.setState((s) => ({ byWs: Object.fromEntries(Object.entries(s.byWs).filter(([k]) => keep(k))) }));
}

export async function loadWorkspaceScripts(nodeId: string, workspace: string): Promise<void> {
  const key = wsKey(nodeId, workspace);
  const epoch = storeEpoch();
  const gen = (requestSeq.get(key) ?? 0) + 1;
  requestSeq.set(key, gen);
  try {
    const { scripts } = await nodeApi(nodeId).workspaces.listScripts({ workspace });
    if (epoch !== storeEpoch() || requestSeq.get(key) !== gen) return;
    useScriptsStore.setState((s) => ({ byWs: { ...s.byWs, [key]: { scripts } } }));
  } catch (err) {
    if (epoch !== storeEpoch() || requestSeq.get(key) !== gen) return;
    const message = ConnectError.from(err).rawMessage;
    toast(tr("Couldn't load the script list"), message, { tone: "error" });
    useScriptsStore.setState((s) => ({ byWs: { ...s.byWs, [key]: { scripts: [], error: message } } }));
  }
}

/** Reloads scripts when a workspace is watched or already cached. */
export function reloadWorkspaceScripts(nodeId: string, workspace: string) {
  const key = wsKey(nodeId, workspace);
  if (watched.has(key) || key in useScriptsStore.getState().byWs) {
    void loadWorkspaceScripts(nodeId, workspace);
  }
}

export function reloadNodeScripts(nodeId: string, workspaces: Set<string>) {
  drop((k) => !k.startsWith(`${nodeId}/`));
  for (const w of watched.values()) {
    if (w.nodeId === nodeId && workspaces.has(w.workspace)) void loadWorkspaceScripts(nodeId, w.workspace);
  }
}

export function forgetWorkspaceScripts(nodeId: string, workspace: string) {
  const key = wsKey(nodeId, workspace);
  requestSeq.delete(key);
  drop((k) => k !== key);
}

export function forgetNodeScripts(nodeId: string) {
  for (const k of requestSeq.keys()) if (k.startsWith(`${nodeId}/`)) requestSeq.delete(k);
  drop((k) => !k.startsWith(`${nodeId}/`));
}

export function resetScripts() {
  requestSeq.clear();
  useScriptsStore.setState({ byWs: {} });
}

onAppStoreReset(resetScripts);

/** Lists all scripts of workspace (app, repository manifest, node manifest). */
export function useScripts(nodeId: string, workspace: string | undefined): ScriptsEntry {
  const key = workspace ? wsKey(nodeId, workspace) : "";
  useEffect(() => {
    if (!workspace) return;
    const w = watched.get(key) ?? { nodeId, workspace, count: 0 };
    watched.set(key, { ...w, count: w.count + 1 });
    if (w.count === 0) void loadWorkspaceScripts(nodeId, workspace);
    return () => {
      const count = watched.get(key)!.count - 1;
      if (count === 0) watched.delete(key);
      else watched.set(key, { ...w, count });
    };
  }, [nodeId, workspace, key]);

  const entry = useScriptsStore((s) => (key ? s.byWs[key] : undefined));
  const fallback = useAppStore((s) => (workspace ? s.nodes[nodeId]?.workspaces[workspace]?.scripts : undefined));
  return entry ?? { scripts: fallback ?? EMPTY };
}
