// The directory browser of WorkspaceDialog apart from React: its history, how
// it ranks and finds directories, and what keys do in it.

import type { DirectoryEntry } from "@tether/proto/node/v1/workspace";

import { fuzzyMatch } from "~/lib/fuzzy";
import { isWithin } from "~/lib/paths";

/** The directories browsed, as a browser's history: back and forward move along it. */
export interface History {
  paths: string[];
  at: number;
}

export const NO_HISTORY: History = { paths: [], at: -1 };

/**
 * The history after browsing to path, as the node gave it, from where it is:
 * the paths ahead are dropped, and the path it is at is not added again.
 */
export function visit(history: History, path: string): History {
  if (history.paths[history.at] === path) return history;
  const paths = [...history.paths.slice(0, history.at + 1), path];
  return { paths, at: paths.length - 1 };
}

/**
 * The entry on the way down to previous, the directory browsed before, when
 * it lies inside the one listed: the list highlights it after going up, so
 * going down again leads back.
 */
export function entryToward(entries: DirectoryEntry[], previous: string): DirectoryEntry | undefined {
  return entries.find((e) => e.directory && isWithin(previous, e.path));
}

/** A directory as the list shows it, with the characters of its name the filter matched. */
export interface Ranked {
  entry: DirectoryEntry;
  /** Indexes into the name, ascending. */
  positions: number[];
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });

/**
 * The directories among entries that match query, best first: those whose
 * names start with it (after a leading dot too), then those with a word that
 * does, then the others by fuzzy score, each by name. Without a query, all of
 * them by name.
 */
export function rankDirectories(entries: DirectoryEntry[], query: string): Ranked[] {
  const dirs = entries.filter((e) => e.directory);
  if (query.trim() === "") {
    return dirs.sort((a, b) => collator.compare(a.name, b.name)).map((entry) => ({ entry, positions: [] }));
  }
  const q = query.toLowerCase();
  const span = (from: number) => Array.from({ length: q.length }, (_, i) => from + i);
  const ranked: { entry: DirectoryEntry; positions: number[]; tier: number; score: number }[] = [];
  for (const entry of dirs) {
    const name = entry.name.toLowerCase();
    // ".config" starts with "conf" as "config" does.
    const from = name.startsWith(".") && !q.startsWith(".") ? 1 : 0;
    // Matched where the name or a word starts: fuzzyMatch matches from the end, so for "a" it would
    // mark the last "a" of "my-alpha" and score it as low as "beta".
    const word = name.startsWith(q, from) ? from : wordStart(entry.name, q);
    if (word >= 0) {
      ranked.push({ entry, positions: span(word), tier: word === from ? 0 : 1, score: 0 });
      continue;
    }
    const match = fuzzyMatch(q, entry.name);
    if (match) ranked.push({ entry, positions: match.positions, tier: 2, score: match.score });
  }
  ranked.sort((a, b) => a.tier - b.tier || b.score - a.score || collator.compare(a.entry.name, b.entry.name));
  return ranked.map(({ entry, positions }) => ({ entry, positions }));
}

/**
 * Where a word of name starting with q, in lower case, starts, as fuzzyMatch
 * tells words: after "-", "_", ".", a space, or at a capital after a small
 * letter. -1 when none does.
 */
function wordStart(name: string, q: string): number {
  const lower = name.toLowerCase();
  for (let i = 1; i < name.length; i++) {
    const prev = name[i - 1]!;
    const camel = prev !== prev.toUpperCase() && name[i] !== name[i]!.toLowerCase();
    if (("-_. ".includes(prev) || camel) && lower.startsWith(q, i)) return i;
  }
  return -1;
}

/** What was typed to find a name in the list, and when last. */
export interface TypeAhead {
  typed: string;
  /** Milliseconds, as the caller counts time. */
  at: number;
}

/** A pause this long starts what is typed afresh. */
export const TYPE_AHEAD_MS = 1000;

/**
 * Where typing key moves the highlight among names from current, as in
 * Finder: keys typed in quick succession make a prefix, found from the
 * current name on; one letter typed again and again goes from name to name
 * starting with it. The highlight stays when no name matches.
 */
export function typeAhead(
  names: string[],
  current: number,
  state: TypeAhead | null,
  key: string,
  now: number,
): { index: number; state: TypeAhead } {
  const typed = (state && now - state.at < TYPE_AHEAD_MS ? state.typed : "") + key.toLowerCase();
  const chars = [...typed];
  const find = (prefix: string, from: number) => {
    for (let i = 0; i < names.length; i++) {
      const at = (from + i) % names.length;
      if (names[at]!.toLowerCase().startsWith(prefix)) return at;
    }
    return -1;
  };
  const index = chars.every((c) => c === chars[0]) ? find(chars[0]!, current + 1) : find(typed, Math.max(current, 0));
  return { index: index === -1 ? current : index, state: { typed, at: now } };
}

/** Where a key was pressed: the list or a button about it, the filter box, or another text box. */
export type KeyPlace = "list" | "button" | "filter" | "text";

export type BrowserAction =
  /** To the parent directory. */
  | "up"
  /** Into the highlighted directory. */
  | "enter"
  /** The highlight up or down a row, or to the first or last. */
  | "previous"
  | "next"
  | "first"
  | "last"
  /** Typing to find a name; the key is what was typed. */
  | "type"
  /** Clearing the filter instead of closing the dialog. */
  | "clear"
  /** Editing the path as text. */
  | "edit"
  /** Adding the listed directory as the workspace. */
  | "use";

export interface KeyPress {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
}

/**
 * What a key does in the browser, by where it was pressed. "\" and "/", which
 * no directory name has, go up and down from the filter box too; there the
 * arrows do only while it is empty, and Backspace and letters edit it. Other
 * text boxes keep their keys but for mod+Enter and mod+L.
 */
export function browserKey(e: KeyPress, place: KeyPlace, query: string, mac: boolean): BrowserAction | null {
  const mod = mac ? e.metaKey : e.ctrlKey;
  if (mod && e.key === "Enter") return "use";
  if (mod && e.key.toLowerCase() === "l") return "edit";
  // Other shortcuts are not ours. AltGr reads as Ctrl+Alt on Windows and types "\" on many layouts.
  if (e.metaKey || (e.ctrlKey && !e.altKey) || place === "text") return null;
  const list = place === "list" || place === "button";
  const empty = query === "";
  switch (e.key) {
    case "\\":
      return "up";
    case "/":
      return "enter";
    case "ArrowLeft":
      return list || empty ? "up" : null;
    case "ArrowRight":
      return list || empty ? "enter" : null;
    case "Backspace":
      return list ? "up" : null;
    case "Enter":
      // A button takes Enter itself.
      return place === "button" ? null : "enter";
    case "ArrowUp":
      return "previous";
    case "ArrowDown":
      return "next";
    case "Home":
      return list ? "first" : null;
    case "End":
      return list ? "last" : null;
    case "Escape":
      return place === "filter" && !empty ? "clear" : null;
  }
  return list && [...e.key].length === 1 && e.key !== " " ? "type" : null;
}
