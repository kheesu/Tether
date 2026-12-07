// Prompts set aside for later, shared by every tab of this browser: a stash
// made or cleared in one shows in the others.

import { useSyncExternalStore } from "react";

import { onStorageChange, readJSON, writeJSON } from "./safeStorage";

export interface StashedPrompt {
  id: string;
  text: string;
  createdAt: number;
}

const STORAGE_KEY = "tether:prompt-stash:v1";
const MAX_STASH = 30;
const EMPTY: StashedPrompt[] = [];

const listeners = new Set<() => void>();
let cached: StashedPrompt[] | undefined;
let stopWatching: (() => void) | undefined;

function stashOf(raw: unknown): StashedPrompt[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  return raw.filter(
    (x): x is StashedPrompt => typeof x?.id === "string" && typeof x?.text === "string" && typeof x?.createdAt === "number",
  );
}

function read(): StashedPrompt[] {
  return (cached ??= readJSON(STORAGE_KEY, stashOf) ?? EMPTY);
}

function emit() {
  for (const l of listeners) l();
}

function write(next: StashedPrompt[]) {
  cached = next.slice(0, MAX_STASH);
  writeJSON(STORAGE_KEY, cached);
  emit();
}

function subscribe(listener: () => void) {
  if (listeners.size === 0) {
    stopWatching = onStorageChange(
      (key) => key === STORAGE_KEY,
      () => {
        cached = undefined;
        emit();
      },
    );
  }
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) stopWatching?.();
  };
}

export function stashPrompt(text: string): StashedPrompt | undefined {
  const trimmed = text.trim();
  if (!trimmed) return undefined;
  const entry: StashedPrompt = {
    id: `stash-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
    text: trimmed,
    createdAt: Date.now(),
  };
  write([entry, ...read()]);
  return entry;
}

export function removeStashedPrompt(id: string) {
  write(read().filter((x) => x.id !== id));
}

export function clearStashedPrompts() {
  write([]);
}

export function usePromptStash(): StashedPrompt[] {
  return useSyncExternalStore(subscribe, read, () => EMPTY);
}
