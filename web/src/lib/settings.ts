// This device's preferences: one JSON object in localStorage holding only
// what differs from the defaults, so defaults can change and keys can be
// added without a migration.

import { useSyncExternalStore } from "react";

import type { Language } from "./i18n";
import { isRecord, readJSON, removeItem, writeJSON } from "./safeStorage";

export type EditorId = "vscode" | "cursor" | "windsurf" | "vscode-insiders" | "zed";

export interface DeviceSettings {
  /** Read once at start by lib/i18n; changing it reloads the page. */
  language: Language;
  notifications: "off" | "system" | "sound" | "both";
  inAppNotifications: boolean;
  sessionSort: "activity" | "created";
  runningShelf: boolean;
  hideChildSessions: boolean;
  confirmArchive: boolean;
  confirmDelete: boolean;
  confirmTerminalClose: boolean;
  timeFormat: "system" | "12h" | "24h";
  chatWidth: "comfortable" | "wide" | "full";
  uiFontSize: number; // 12..18
  codeFontSize: number; // 11..16
  codeFontFamily: string;
  codeWrap: boolean;
  sendShortcut: "enter" | "mod-enter";
  showReasoning: boolean;
  expandWorkGroups: boolean;
  terminalFontSize: number; // 10..20
  terminalFontFamily: string;
  terminalCursorStyle: "block" | "bar" | "underline";
  terminalCursorBlink: boolean;
  terminalScrollback: 1000 | 5000 | 10000 | 50000;
  diffLayout: "unified" | "split";
  diffIgnoreWhitespace: boolean;
  diffWordDiff: boolean;
  diffCollapsed: boolean;
  editorTabSize: 2 | 4 | 8;
  editorInsertSpaces: boolean;
  editorMinimap: boolean;
  editorStickyScroll: boolean;
  ideActivityBarLocation: "top" | "default" | "hidden";
  ideSideBarLocation: "left" | "right";
  ideStatusBarVisible: boolean;
  ideMenuBarVisibility: "classic" | "compact" | "hidden";
  ideAuxDefaultVisible: boolean;
  idePanelDefaultVisible: boolean;
  editor: EditorId;
  /** nodeId → the host name this device's ssh config reaches the node by. */
  editorHosts: Record<string, string>;
}

export const DEFAULT_SETTINGS: DeviceSettings = {
  language: "en",
  notifications: "both",
  inAppNotifications: true,
  sessionSort: "activity",
  runningShelf: true,
  hideChildSessions: false,
  confirmArchive: false,
  confirmDelete: true,
  confirmTerminalClose: true,
  timeFormat: "system",
  chatWidth: "comfortable",
  uiFontSize: 14,
  codeFontSize: 13,
  codeFontFamily: "",
  codeWrap: false,
  sendShortcut: "enter",
  showReasoning: true,
  expandWorkGroups: false,
  terminalFontSize: 13,
  terminalFontFamily: "",
  terminalCursorStyle: "block",
  terminalCursorBlink: true,
  terminalScrollback: 5000,
  diffLayout: "unified",
  diffIgnoreWhitespace: false,
  diffWordDiff: true,
  diffCollapsed: false,
  editorTabSize: 2,
  editorInsertSpaces: true,
  editorMinimap: false,
  editorStickyScroll: true,
  ideActivityBarLocation: "top",
  ideSideBarLocation: "left",
  ideStatusBarVisible: true,
  ideMenuBarVisibility: "classic",
  ideAuxDefaultVisible: true,
  idePanelDefaultVisible: false,
  editor: "vscode",
  editorHosts: {},
};

const STORAGE_KEY = "trizano:settings:v1";
const listeners = new Set<() => void>();
let current: DeviceSettings | undefined;

/** Tests render without a DOM; they see the defaults. */
function load(): DeviceSettings {
  return { ...DEFAULT_SETTINGS, ...readJSON(STORAGE_KEY, storedSettings) };
}

/** The stored settings this version knows, each of the type of its default. */
export function storedSettings(raw: unknown): Partial<DeviceSettings> | undefined {
  if (!isRecord(raw)) return undefined;
  const kind = (v: unknown) => (v === null ? "null" : Array.isArray(v) ? "array" : typeof v);
  return Object.fromEntries(
    Object.entries(raw).filter(([k, v]) => Object.hasOwn(DEFAULT_SETTINGS, k) && kind(v) === kind(DEFAULT_SETTINGS[k as keyof DeviceSettings])),
  ) as Partial<DeviceSettings>;
}

function settings(): DeviceSettings {
  return (current ??= load());
}

function same(a: unknown, b: unknown): boolean {
  return a === b || JSON.stringify(a) === JSON.stringify(b);
}

function save(next: DeviceSettings) {
  current = next;
  const changed = Object.entries(next).filter(([k, v]) => !same(v, DEFAULT_SETTINGS[k as keyof DeviceSettings]));
  if (changed.length === 0) removeItem(STORAGE_KEY);
  else writeJSON(STORAGE_KEY, Object.fromEntries(changed));
  for (const l of listeners) l();
}

// Another tab changed them.
function onStorage(e: StorageEvent) {
  if (e.key !== STORAGE_KEY && e.key !== null) return;
  current = load();
  for (const l of listeners) l();
}

/** Calls listener after any setting changed, here or in another tab, until the returned function is called. */
export function onSettingsChange(listener: () => void): () => void {
  if (listeners.size === 0) window.addEventListener("storage", onStorage);
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) window.removeEventListener("storage", onStorage);
  };
}

export function getSettings(): DeviceSettings {
  return settings();
}

export function getSetting<K extends keyof DeviceSettings>(key: K): DeviceSettings[K] {
  return settings()[key];
}

export function useSetting<K extends keyof DeviceSettings>(key: K): DeviceSettings[K] {
  return useSyncExternalStore(onSettingsChange, () => getSetting(key), () => getSetting(key));
}

/** All of them, for pages that look at many at once. */
export function useSettings(): DeviceSettings {
  return useSyncExternalStore(onSettingsChange, settings, settings);
}

export function setSetting<K extends keyof DeviceSettings>(key: K, value: DeviceSettings[K]) {
  save({ ...settings(), [key]: value });
}

export function updateSettings(patch: Partial<DeviceSettings>) {
  save({ ...settings(), ...patch });
}

export function isDefault(key: keyof DeviceSettings): boolean {
  return same(settings()[key], DEFAULT_SETTINGS[key]);
}

export function resetSettings() {
  save(DEFAULT_SETTINGS);
}
