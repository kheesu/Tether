// Which revision of each session this device last showed, to tell finished
// work nobody has looked at yet.

import { useSyncExternalStore } from "react";

import { SessionState, type Session } from "@tether/proto/node/v1/session";

import { parseBigInt, readText, writeText } from "./safeStorage";

const listeners = new Set<() => void>();
let revision = 0;

function key(nodeId: string, sessionName: string): string {
  return `tether:seen:${nodeId}/${sessionName.slice("sessions/".length)}`;
}

function seenRev(nodeId: string, sessionName: string): bigint | undefined {
  return parseBigInt(readText(key(nodeId, sessionName)));
}

export function markSeen(nodeId: string, sessionName: string, rev: bigint) {
  const k = key(nodeId, sessionName);
  if (readText(k) === String(rev)) return;
  writeText(k, String(rev));
  revision += 1;
  for (const listener of listeners) listener();
}

/** Marks multiple sessions seen in a single notification pass. */
export function markManySeen(entries: ReadonlyArray<{ nodeId: string; sessionName: string; rev: bigint }>) {
  let changed = false;
  for (const { nodeId, sessionName, rev } of entries) {
    const k = key(nodeId, sessionName);
    if (readText(k) === String(rev)) continue;
    writeText(k, String(rev));
    changed = true;
  }
  if (!changed) return;
  revision += 1;
  for (const listener of listeners) listener();
}

/**
 * The session finished a turn after this device last showed it. A session
 * this device never opened counts as seen, so old history is not flagged.
 */
export function isUnseenCompletion(nodeId: string, session: Session): boolean {
  const seen = seenRev(nodeId, session.name);
  return session.state === SessionState.IDLE && seen !== undefined && session.rev > seen;
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => void listeners.delete(listener);
}

export function useUnseenCompletion(nodeId: string, session: Session): boolean {
  return useSyncExternalStore(subscribe, () => isUnseenCompletion(nodeId, session));
}

export function useSeenRevision(): number {
  return useSyncExternalStore(subscribe, () => revision);
}
