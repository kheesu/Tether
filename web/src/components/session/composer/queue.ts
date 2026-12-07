// Messages written while the agent works, held per session until its turn
// ends. sessionStorage keeps them across a reload of this tab only: another
// tab does not send them twice.

import { useSyncExternalStore } from "react";

import { SessionState } from "@tether/proto/node/v1/session";

import { isRecord, readJSON, removeItem, writeJSON } from "~/lib/safeStorage";
import type { UploadedAttachment } from "~/lib/uploads";

export interface QueuedMessage {
  text: string;
  attachments?: UploadedAttachment[];
}

const queues = new Map<string, QueuedMessage[]>();
const listeners = new Set<() => void>();

const storageKey = (scope: string) => `tether:queue:${scope}`;

function normalize(raw: unknown): QueuedMessage[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  return raw.flatMap((item) =>
    typeof item === "string" ? [{ text: item }] : isRecord(item) && typeof item.text === "string" ? [item as unknown as QueuedMessage] : [],
  );
}

export function queueOf(scope: string): QueuedMessage[] {
  let items = queues.get(scope);
  if (!items) {
    items = readJSON(storageKey(scope), normalize, "session") ?? [];
    queues.set(scope, items);
  }
  return items;
}

export function setQueue(scope: string, items: QueuedMessage[]) {
  queues.set(scope, items);
  if (items.length > 0) writeJSON(storageKey(scope), items, "session");
  else removeItem(storageKey(scope), "session");
  for (const listener of listeners) listener();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useQueue(scope: string): QueuedMessage[] {
  const get = () => queueOf(scope);
  return useSyncExternalStore(subscribe, get, get);
}

/**
 * A turn that ended well lets the first queued message go; a failed one, or
 * one stopped here, leaves the queue for the person to reconsider.
 */
export function releases(prev: SessionState, next: SessionState, stopped: boolean): boolean {
  return prev === SessionState.RUNNING && next === SessionState.IDLE && !stopped;
}
