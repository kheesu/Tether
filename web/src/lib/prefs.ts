// The new-session page remembers, per node, whom the last conversation was started with.

import { useMemo, useSyncExternalStore } from "react";

import type { Agent } from "@tether/proto/node/v1/agent";

import { modelOf, pruneOptions, type OptionValues } from "./agentOptions";
import { isRecord, parseJSON, readText, removeItem, writeJSON, writeText } from "./safeStorage";

export interface NewSessionPrefs {
  agent: string;
  model: string;
  mode: string;
  plan: boolean;
  options: OptionValues;
}

const keyOf = (nodeId: string) => `tether:new-session:${nodeId}`;
const listeners = new Set<() => void>();

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function writePrefs(nodeId: string, prefs: NewSessionPrefs) {
  writeJSON(keyOf(nodeId), prefs);
  for (const l of listeners) l();
}

/**
 * Moves the prefs of the node on the hub's machine from "local", its id
 * before it was named after its host, to its id now.
 */
export function moveLocalPrefs(nodeId: string) {
  const raw = readText(keyOf("local"));
  if (raw === null) return;
  removeItem(keyOf("local"));
  writeText(keyOf(nodeId), raw);
  for (const l of listeners) l();
}

export function usePrefs(nodeId: string): NewSessionPrefs | undefined {
  const raw = useSyncExternalStore(subscribe, () => readText(keyOf(nodeId)));
  return useMemo(() => (raw === null ? undefined : parseJSON(raw, prefsOf)), [raw]);
}

/** Stored prefs as this version reads them; an older copy lacking options starts without any. */
export function prefsOf(raw: unknown): NewSessionPrefs | undefined {
  if (!isRecord(raw) || typeof raw.agent !== "string") return undefined;
  return {
    agent: raw.agent,
    model: typeof raw.model === "string" ? raw.model : "",
    mode: typeof raw.mode === "string" ? raw.mode : "",
    plan: raw.plan === true,
    options: isRecord(raw.options) ? (raw.options as OptionValues) : {},
  };
}

/**
 * What a new session starts with on this node: the remembered choices as far
 * as the agents still offer them, else the first usable agent's defaults.
 */
export function resolvePrefs(prefs: NewSessionPrefs | undefined, agents: Agent[]): NewSessionPrefs | undefined {
  const usable = agents.filter((a) => a.unavailableReason === "");
  const agent = usable.find((a) => a.id === prefs?.agent) ?? usable[0];
  if (!agent) return undefined;
  const kept = prefs?.agent === agent.id ? prefs : undefined;
  const model = kept && (modelOf(agent, kept.model) || (agent.customModels && kept.model)) ? kept.model : agent.defaultModel;
  return {
    agent: agent.id,
    model,
    mode: kept && agent.modes.some((m) => m.id === kept.mode) ? kept.mode : agent.defaultMode,
    plan: (kept?.plan ?? false) && agent.supportsPlan,
    options: kept ? pruneOptions(agent, model, kept.options) : {},
  };
}
