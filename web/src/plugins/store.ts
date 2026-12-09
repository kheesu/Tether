// Persistent client state for built-in modular UI plugins.
// Stored separately from DeviceSettings so each plugin can hold its own
// structured configuration while syncing across browser tabs.

import { useSyncExternalStore } from "react";

import { isRecord, readJSON, removeItem, writeJSON } from "~/lib/safeStorage";

export interface BuiltinPluginState {
  /** Explicit enable/disable overrides keyed by plugin id. */
  enabled: Record<string, boolean>;
  /** Per-plugin configuration objects keyed by plugin id. */
  config: Record<string, Record<string, unknown>>;
}

const EMPTY_STATE: BuiltinPluginState = { enabled: {}, config: {} };
const STORAGE_KEY = "tether:builtin-plugins:v1";

const listeners = new Set<() => void>();
let current: BuiltinPluginState | undefined;

function parseState(raw: unknown): BuiltinPluginState | undefined {
  if (!isRecord(raw)) return undefined;
  const enabled: Record<string, boolean> = {};
  if (isRecord(raw.enabled)) {
    for (const [k, v] of Object.entries(raw.enabled)) {
      if (typeof v === "boolean") enabled[k] = v;
    }
  }
  const config: Record<string, Record<string, unknown>> = {};
  if (isRecord(raw.config)) {
    for (const [k, v] of Object.entries(raw.config)) {
      if (isRecord(v)) config[k] = v;
    }
  }
  return { enabled, config };
}

function load(): BuiltinPluginState {
  return readJSON(STORAGE_KEY, parseState) ?? EMPTY_STATE;
}

function state(): BuiltinPluginState {
  return (current ??= load());
}

function save(next: BuiltinPluginState) {
  const hasEnabled = Object.keys(next.enabled).length > 0;
  const hasConfig = Object.keys(next.config).length > 0;
  current = hasEnabled || hasConfig ? next : EMPTY_STATE;
  if (!hasEnabled && !hasConfig) removeItem(STORAGE_KEY);
  else writeJSON(STORAGE_KEY, current);
  for (const l of listeners) l();
}

function onStorage(e: StorageEvent) {
  if (e.key !== STORAGE_KEY && e.key !== null) return;
  current = load();
  for (const l of listeners) l();
}

export function onBuiltinPluginsChange(listener: () => void): () => void {
  if (listeners.size === 0 && typeof window !== "undefined") {
    window.addEventListener("storage", onStorage);
  }
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0 && typeof window !== "undefined") {
      window.removeEventListener("storage", onStorage);
    }
  };
}

export function getBuiltinPluginState(): BuiltinPluginState {
  return state();
}

export function useBuiltinPluginState(): BuiltinPluginState {
  return useSyncExternalStore(onBuiltinPluginsChange, state, () => EMPTY_STATE);
}

/** Resolves whether a built-in plugin is currently enabled, falling back to its default. */
export function resolvePluginEnabled(
  s: BuiltinPluginState,
  pluginId: string,
  defaultEnabled: boolean,
): boolean {
  return Object.hasOwn(s.enabled, pluginId) ? s.enabled[pluginId]! : defaultEnabled;
}

/**
 * Sets a built-in plugin's enablement. When enabling a plugin in an exclusive
 * group, pass `exclusivePeers` (with their defaults) so the other plugins in
 * that group are cleanly switched off.
 */
export function setBuiltinPluginEnabled(
  pluginId: string,
  enabled: boolean,
  defaultEnabled: boolean,
  exclusivePeers: readonly { id: string; defaultEnabled: boolean }[] = [],
) {
  const cur = state();
  const nextEnabled = { ...cur.enabled };

  if (enabled === defaultEnabled) delete nextEnabled[pluginId];
  else nextEnabled[pluginId] = enabled;

  if (enabled) {
    for (const peer of exclusivePeers) {
      if (peer.id === pluginId) continue;
      if (peer.defaultEnabled) nextEnabled[peer.id] = false;
      else delete nextEnabled[peer.id];
    }
  }

  save({ ...cur, enabled: nextEnabled });
}

export function getBuiltinPluginConfig(pluginId: string): Record<string, unknown> {
  return state().config[pluginId] ?? {};
}

export function setBuiltinPluginConfig(pluginId: string, config: Record<string, unknown>) {
  const cur = state();
  const nextConfig = { ...cur.config };
  if (Object.keys(config).length === 0) delete nextConfig[pluginId];
  else nextConfig[pluginId] = config;
  save({ ...cur, config: nextConfig });
}

export function updateBuiltinPluginConfig(pluginId: string, patch: Record<string, unknown>) {
  const cur = getBuiltinPluginConfig(pluginId);
  setBuiltinPluginConfig(pluginId, { ...cur, ...patch });
}

export function resetBuiltinPlugins() {
  save(EMPTY_STATE);
}
