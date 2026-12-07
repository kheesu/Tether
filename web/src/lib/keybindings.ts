// The app's keyboard shortcuts in one table, and one window listener that
// runs whichever command a shortcut names, last registered handler first.

import { useEffect, useRef } from "react";

import { isMac } from "./platform";
import { isComposing } from "./utils";
import { tr } from "~/lib/i18n";

export type CommandId =
  | "palette.toggle"
  | "file.picker"
  | "file.save"
  | "file.run"
  | "settings.open"
  | "shortcuts.show"
  | "sidebar.toggle"
  | "session.new"
  | "session.prev"
  | "session.next"
  | "pane.terminal"
  | "pane.files"
  | "pane.diff"
  | "pane.knowledge"
  | "pane.tasks"
  | "pane.sidechat"
  | "pane.services"
  | "pane.browser"
  | "pane.toggleArea"
  | "pane.closeAll"
  | "pane.maximize"
  | "split.right"
  | "split.down"
  | "split.close"
  | "editor.open"
  | "session.search"
  | "composer.model"
  | "composer.mode"
  | "composer.stash"
  | "terminal.new"
  | "nav.back"
  | "nav.forward";

export interface Binding {
  command: CommandId;
  /** "mod+k", "ctrl+`", "mod+shift+["; mod is ⌘ on a Mac and Ctrl elsewhere. */
  keys: string;
  title: string;
  group: string;
  when: "always" | "notTerminal" | "terminal";
}

// The browser keeps Ctrl+N/T/W, Ctrl+Shift+N/T/W and Ctrl+Tab to itself, and on a Mac ⌘⇧[ and ⌘⇧],
// which switch its tabs: none is used.
export const BINDINGS: Binding[] = [
  { command: "palette.toggle", keys: "mod+k", title: tr("Command palette"), group: tr("General"), when: "notTerminal" },
  { command: "file.picker", keys: "mod+p", title: tr("Go to file"), group: tr("General"), when: "notTerminal" },
  { command: "settings.open", keys: "mod+,", title: tr("Settings"), group: tr("General"), when: "always" },
  { command: "shortcuts.show", keys: "mod+/", title: tr("Keyboard shortcuts"), group: tr("General"), when: "always" },
  { command: "sidebar.toggle", keys: "mod+b", title: tr("Show/hide sidebar"), group: tr("General"), when: "notTerminal" },
  { command: "editor.open", keys: "mod+o", title: tr("Open the workspace in the preferred editor"), group: tr("General"), when: "notTerminal" },
  { command: "session.new", keys: "mod+shift+o", title: tr("New session"), group: tr("Sessions"), when: "notTerminal" },
  { command: "session.prev", keys: "mod+alt+[", title: tr("Previous session"), group: tr("Sessions"), when: "notTerminal" },
  { command: "session.next", keys: "mod+alt+]", title: tr("Next session"), group: tr("Sessions"), when: "notTerminal" },
  { command: "session.search", keys: "mod+f", title: tr("Search in session"), group: tr("Sessions"), when: "notTerminal" },
  { command: "pane.terminal", keys: "ctrl+`", title: tr("Terminal pane"), group: tr("Pane"), when: "always" },
  { command: "pane.files", keys: "mod+shift+e", title: tr("Files pane"), group: tr("Pane"), when: "notTerminal" },
  { command: "pane.diff", keys: "mod+shift+g", title: tr("Git pane"), group: tr("Pane"), when: "notTerminal" },
  { command: "pane.knowledge", keys: "mod+alt+k", title: tr("Project knowledge pane"), group: tr("Pane"), when: "notTerminal" },
  { command: "pane.tasks", keys: "mod+shift+b", title: tr("Background tasks pane"), group: tr("Pane"), when: "notTerminal" },
  { command: "pane.sidechat", keys: "mod+shift+k", title: tr("Side chat pane"), group: tr("Pane"), when: "notTerminal" },
  { command: "pane.services", keys: "mod+shift+v", title: tr("Services pane"), group: tr("Pane"), when: "notTerminal" },
  { command: "pane.browser", keys: "mod+alt+w", title: tr("Browser pane"), group: tr("Pane"), when: "notTerminal" },
  { command: "pane.toggleArea", keys: "mod+\\", title: tr("Show/hide workspace"), group: tr("Pane"), when: "always" },
  { command: "pane.closeAll", keys: "mod+alt+b", title: tr("Close all panes"), group: tr("Pane"), when: "always" },
  { command: "pane.maximize", keys: "mod+alt+e", title: tr("Maximize/restore current pane"), group: tr("Pane"), when: "always" },
  { command: "split.right", keys: "mod+alt+d", title: tr("Split right"), group: tr("Pane"), when: "notTerminal" },
  { command: "split.down", keys: "mod+alt+shift+d", title: tr("Split down"), group: tr("Pane"), when: "notTerminal" },
  { command: "split.close", keys: "mod+alt+x", title: tr("Close current pane"), group: tr("Pane"), when: "notTerminal" },
  { command: "file.save", keys: "mod+s", title: tr("Save current file"), group: tr("Pane"), when: "notTerminal" },
  { command: "file.run", keys: "mod+r", title: tr("Run current file script"), group: tr("Pane"), when: "notTerminal" },
  { command: "composer.model", keys: "mod+shift+m", title: tr("Model picker"), group: tr("Input box"), when: "notTerminal" },
  { command: "composer.mode", keys: "mod+shift+a", title: tr("Permission mode"), group: tr("Input box"), when: "notTerminal" },
  { command: "composer.stash", keys: "mod+shift+s", title: tr("Stash draft"), group: tr("Input box"), when: "notTerminal" },
  { command: "terminal.new", keys: "ctrl+shift+`", title: tr("Open a new terminal"), group: tr("Terminal"), when: "always" },
  { command: "nav.back", keys: "alt+arrowleft", title: tr("Back to the previous edit location"), group: tr("Pane"), when: "notTerminal" },
  { command: "nav.forward", keys: "alt+arrowright", title: tr("Forward to the next edit location"), group: tr("Pane"), when: "notTerminal" },
];

/** The keys a command's shortcut takes. */
export function keysOf(command: CommandId): string {
  return BINDINGS.find((b) => b.command === command)!.keys;
}

type Modifier = "ctrl" | "meta" | "alt" | "shift";
const MODIFIERS: Modifier[] = ["ctrl", "meta", "alt", "shift"];

function parse(keys: string): { mods: Set<Modifier>; key: string } {
  const parts = keys.split("+");
  const key = parts.pop()!;
  return { mods: new Set(parts.map((p) => (p === "mod" ? (isMac ? "meta" : "ctrl") : (p as Modifier)))), key };
}

// The physical key, for when Shift or Option changes what e.key says ("{" for "[", "∫" for "b").
const CODES: Record<string, string> = {
  "`": "Backquote",
  "[": "BracketLeft",
  "]": "BracketRight",
  ",": "Comma",
  ".": "Period",
  "/": "Slash",
  ";": "Semicolon",
  "'": "Quote",
  "\\": "Backslash",
  "-": "Minus",
  "=": "Equal",
  arrowleft: "ArrowLeft",
  arrowright: "ArrowRight",
  arrowup: "ArrowUp",
  arrowdown: "ArrowDown",
};

function codeOf(key: string): string {
  if (/^[a-z]$/.test(key)) return `Key${key.toUpperCase()}`;
  if (/^[0-9]$/.test(key)) return `Digit${key}`;
  return CODES[key] ?? key;
}

export function matches(e: KeyboardEvent, keys: string): boolean {
  // AltGr reads as Ctrl+Alt on Windows: it types €, [ or ] on European layouts and is no shortcut.
  // On a Mac, Option is a shortcut modifier and Firefox may report it as AltGraph.
  if (!isMac && e.getModifierState?.("AltGraph")) return false;
  const { mods, key } = parse(keys);
  const held = { ctrl: e.ctrlKey, meta: e.metaKey, alt: e.altKey, shift: e.shiftKey };
  if (MODIFIERS.some((m) => held[m] !== mods.has(m))) return false;
  if (e.key.toLowerCase() === key) return true;
  // The physical key only where e.key cannot name it: Option or Shift changed the character ("∫" for
  // b, "{" for [), or the layout types no ASCII there. Otherwise the layout's own letter wins, so ⌘X on
  // Dvorak, where X sits on QWERTY's B, cuts instead of toggling the sidebar.
  const changed = e.altKey || (e.shiftKey && !/^[a-z0-9]$/.test(key)) || !/^[\x20-\x7e]$/.test(e.key);
  return changed && e.code === codeOf(key);
}

/** Finding in a terminal: Ctrl+F is the shell's forward-char outside a Mac. */
export const TERMINAL_FIND_KEYS = isMac ? "mod+f" : "ctrl+shift+f";

const MAC_SYMBOLS: Record<string, string> = { mod: "⌘", ctrl: "⌃", alt: "⌥", shift: "⇧", meta: "⌘" };
const NAMES: Record<string, string> = { mod: "Ctrl", ctrl: "Ctrl", alt: "Alt", shift: "Shift", meta: "Win" };

const KEY_NAMES: Record<string, string> = {
  arrowleft: "←",
  arrowright: "→",
  arrowup: "↑",
  arrowdown: "↓",
};

/** The keys as caps: ["⌘", "⇧", "["] on a Mac, ["Ctrl", "Shift", "["] elsewhere. */
export function keyCaps(keys: string): string[] {
  const parts = keys.split("+");
  const key = parts.pop()!;
  const names = isMac ? MAC_SYMBOLS : NAMES;
  const cap = KEY_NAMES[key] ?? (key.length === 1 ? key.toUpperCase() : key[0]!.toUpperCase() + key.slice(1));
  return [...parts.map((p) => names[p]!), cap];
}

/** "⌘⇧[" on a Mac, "Ctrl+Shift+[" elsewhere. */
export function keysLabel(keys: string): string {
  return keyCaps(keys).join(isMac ? "" : "+");
}

/** Handlers by command; the last registered one runs. */
const handlers = new Map<CommandId, (() => void)[]>();

/** Makes run the command's handler until the returned function is called. */
export function register(command: CommandId, run: () => void): () => void {
  if (handlers.size === 0) window.addEventListener("keydown", onKeydown, { capture: true });
  handlers.set(command, [...(handlers.get(command) ?? []), run]);
  return () => {
    const rest = handlers.get(command)!.filter((h) => h !== run);
    if (rest.length > 0) handlers.set(command, rest);
    else handlers.delete(command);
    if (handlers.size === 0) window.removeEventListener("keydown", onKeydown, { capture: true });
  };
}

/** Does what the command's shortcut does, through whichever component registered it last. */
export function run(command: CommandId) {
  handlers.get(command)?.at(-1)?.();
}

/** Runs run on the command's shortcut while the component is mounted and enabled. */
export function useCommand(command: CommandId, run: () => void, enabled = true) {
  const latest = useRef(run);
  useEffect(() => {
    latest.current = run;
  });
  useEffect(() => {
    if (!enabled) return;
    return register(command, () => latest.current());
  }, [command, enabled]);
}

function inTerminal(): boolean {
  return document.activeElement?.closest("[data-terminal]") != null;
}

function inEditor(): boolean {
  return document.activeElement?.closest("[data-editor]") != null;
}

// Keys yielded to Monaco while focus is inside the editor (find/replace, comment, chord, goto line/symbol).
const EDITOR_KEYS = new Set(["mod+f", "mod+h", "mod+alt+f", "mod+/", "mod+k", "ctrl+g", "mod+shift+o"]);

// Popovers and sheets are dialogs too but leave the page usable (a sheet is the phone's sidebar or
// the narrow window's panes, which the shortcuts drive), so they do not count.
const MODAL = '[role="dialog"]:not([data-slot="popover-popup"]):not([data-slot="sheet-popup"]), [data-slot="alert-dialog-popup"]';

/**
 * A modal dialog over the page, or over el when given: the page's shortcuts stay
 * off while one is open, and the dialog gets the keys.
 */
export function modalOpen(el?: Element | null): boolean {
  return Array.from(document.querySelectorAll(MODAL)).some((modal) => !el || !modal.contains(el));
}

// Outside a Mac mod is Ctrl, and Ctrl with a letter, \ or / is the shell's: ^\ quits, ^/ undoes.
const TERMINAL_CTRL = /^[a-z\\/]$/;

/** Ctrl and one key the terminal reads as a control character. */
function terminalOwns(keys: string): boolean {
  if (isMac) return false;
  const { mods, key } = parse(keys);
  return mods.size === 1 && mods.has("ctrl") && TERMINAL_CTRL.test(key);
}

// In inputs too: mod+k in the composer opens the palette.
export function onKeydown(e: KeyboardEvent) {
  if (isComposing(e)) return;
  const modal = modalOpen();
  const terminal = inTerminal();
  const editor = inEditor();
  for (const b of BINDINGS) {
    const run = handlers.get(b.command)?.at(-1);
    if (!run || (b.when === "terminal" && !terminal) || (b.when === "notTerminal" && terminal) || !matches(e, b.keys)) continue;
    if (terminal && terminalOwns(b.keys)) continue;
    if (editor && EDITOR_KEYS.has(b.keys)) continue;
    // Under a modal the shortcut does nothing, and neither does what the browser has on its keys (⌘P prints);
    // the key still reaches the dialog, which may take it.
    e.preventDefault();
    if (modal) return;
    e.stopPropagation();
    run();
    return;
  }
}
