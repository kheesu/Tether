// The browser's storage is input from outside the app: another version, the
// user or a full disk may have put anything there, and Safari's private mode
// or blocked cookies make touching it throw. This is the one place that
// reads and writes it; callers get parsed, shape-checked values or nothing.

import { tr } from "~/lib/i18n";

export type StorageArea = "local" | "session";

/** The storage area, or none where the page may not use it (no DOM, blocked by the browser). */
function areaOf(area: StorageArea): Storage | undefined {
  try {
    const scope: { localStorage?: Storage; sessionStorage?: Storage } = typeof window === "undefined" ? globalThis : window;
    return area === "local" ? scope.localStorage : scope.sessionStorage;
  } catch {
    return undefined;
  }
}

export function readText(key: string, area: StorageArea = "local"): string | null {
  try {
    return areaOf(area)?.getItem(key) ?? null;
  } catch {
    return null;
  }
}

/** Stores value; a full or blocked storage keeps it in memory only, as the caller already holds it. */
export function writeText(key: string, value: string, area: StorageArea = "local") {
  try {
    areaOf(area)?.setItem(key, value);
  } catch (err) {
    console.warn(tr("Couldn't save {0}", key), err);
  }
}

export function removeItem(key: string, area: StorageArea = "local") {
  try {
    areaOf(area)?.removeItem(key);
  } catch (err) {
    console.warn(tr("Couldn't delete {0}", key), err);
  }
}

/**
 * The JSON stored under key as shape accepts it: shape returns the value
 * typed, or undefined for anything else, as does malformed JSON.
 */
export function readJSON<T>(key: string, shape: (raw: unknown) => T | undefined, area: StorageArea = "local"): T | undefined {
  const raw = readText(key, area);
  return raw === null ? undefined : parseJSON(raw, shape);
}

export function parseJSON<T>(raw: string, shape: (raw: unknown) => T | undefined): T | undefined {
  try {
    return shape(JSON.parse(raw));
  } catch {
    return undefined;
  }
}

export function writeJSON(key: string, value: unknown, area: StorageArea = "local") {
  writeText(key, JSON.stringify(value), area);
}

export function parseBigInt(raw: string | null): bigint | undefined {
  if (raw === null || !/^-?\d+$/.test(raw)) return undefined;
  return BigInt(raw);
}

export function parseNumber(raw: string | null): number | undefined {
  if (raw === null || raw.trim() === "") return undefined;
  const n = Number(raw);
  return Number.isFinite(n) ? n : undefined;
}

export function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

/** Calls listener when another tab changes localStorage under a key keep accepts, or clears it; until the returned function is called. */
export function onStorageChange(keep: (key: string) => boolean, listener: () => void): () => void {
  if (typeof window === "undefined") return () => {};
  const handle = (e: StorageEvent) => {
    if (e.key === null || keep(e.key)) listener();
  };
  window.addEventListener("storage", handle);
  return () => window.removeEventListener("storage", handle);
}
