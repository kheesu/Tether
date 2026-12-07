// The phone's session tabs: which sessions they hold and in what order, kept
// for the browser tab (sessionStorage) so a reload finds them as left.

import { readJSON, writeJSON } from "~/lib/safeStorage";

export interface SessionTabRef {
  nodeId: string;
  sessionName: string;
}

const TABS_KEY = "tether:mobile-session-tabs";
const DISMISSED_KEY = "tether:mobile-session-tabs:dismissed";
export const MAX_TABS = 8;

export const keyOf = (t: SessionTabRef) => `${t.nodeId}/${t.sessionName}`;

const refsOf = (raw: unknown) =>
  Array.isArray(raw) ? raw.filter((t): t is SessionTabRef => typeof t?.nodeId === "string" && typeof t?.sessionName === "string") : undefined;

const keysOf = (raw: unknown) => (Array.isArray(raw) ? raw.filter((k): k is string => typeof k === "string") : undefined);

export function readTabs(): SessionTabRef[] {
  return readJSON(TABS_KEY, refsOf, "session") ?? [];
}

export function writeTabs(tabs: SessionTabRef[]) {
  writeJSON(TABS_KEY, tabs, "session");
}

/** The tabs closed by hand, by key: a session's relatives do not come back as tabs once closed. */
export function readDismissed(): Set<string> {
  return new Set(readJSON(DISMISSED_KEY, keysOf, "session"));
}

export function writeDismissed(dismissed: Set<string>) {
  writeJSON(DISMISSED_KEY, [...dismissed], "session");
}

/**
 * The tabs once current is shown with its family (its parent, itself and its
 * children, in that order): the tabs there stay where they are and the new
 * ones go after them, but for relatives closed by hand. Past MAX_TABS the
 * oldest go, never current. The same array when nothing changed.
 */
export function visited(tabs: SessionTabRef[], family: SessionTabRef[], current: SessionTabRef, dismissed: ReadonlySet<string>): SessionTabRef[] {
  const held = new Set(tabs.map(keyOf));
  const added = family.filter((t) => {
    const k = keyOf(t);
    if (held.has(k) || (k !== keyOf(current) && dismissed.has(k))) return false;
    held.add(k);
    return true;
  });
  if (added.length === 0) return tabs;
  const next = [...tabs, ...added];
  while (next.length > MAX_TABS) next.splice(next.findIndex((t) => keyOf(t) !== keyOf(current)), 1);
  return next;
}
