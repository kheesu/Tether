import { useSyncExternalStore } from "react";

import {
  buildCustomCssVars,
  CUSTOM_THEME_CSS_VARS,
  normalizeHex,
  type CustomThemeColors,
} from "~/lib/colorTheme";
import { isRecord, readJSON, readText, removeItem, writeJSON, writeText } from "~/lib/safeStorage";

export type Theme = "light" | "dark" | "system";

/** Built-in palette presets spanning Codex, Pure Black OLED, Claude, Neutral, and T3code families. */
export type ThemeVariant =
  | "codex"
  | "oled"
  | "claude"
  | "claude-code"
  | "ocean"
  | "grove"
  | "iris"
  | "ember";

const VALID_VARIANTS: ReadonlySet<string> = new Set<ThemeVariant>([
  "codex",
  "oled",
  "claude",
  "claude-code",
  "ocean",
  "grove",
  "iris",
  "ember",
]);

type ThemeSnapshot = {
  theme: Theme;
  variant: ThemeVariant;
  custom: CustomThemeColors;
  systemDark: boolean;
};

const STORAGE_KEY = "tether:theme";
const VARIANT_STORAGE_KEY = "tether:theme-variant";
const CUSTOM_COLORS_KEY = "tether:custom-colors";
const MEDIA_QUERY = "(prefers-color-scheme: dark)";
const THEME_KEYS: ReadonlySet<string> = new Set([STORAGE_KEY, VARIANT_STORAGE_KEY, CUSTOM_COLORS_KEY]);
const EMPTY_CUSTOM: CustomThemeColors = {};
const DEFAULT_THEME_SNAPSHOT: ThemeSnapshot = {
  theme: "system",
  variant: "codex",
  custom: EMPTY_CUSTOM,
  systemDark: false,
};
const THEME_COLOR_META_NAME = "theme-color";
const DYNAMIC_THEME_COLOR_SELECTOR = `meta[name="${THEME_COLOR_META_NAME}"][data-dynamic-theme-color="true"]`;

let listeners: Array<() => void> = [];
let lastSnapshot: ThemeSnapshot | null = null;

function emitChange() {
  for (const listener of listeners) listener();
}

function getSystemDark() {
  return typeof window !== "undefined" && window.matchMedia(MEDIA_QUERY).matches;
}

function getStored(): Theme {
  const raw = readText(STORAGE_KEY);
  if (raw === "light" || raw === "dark" || raw === "system") return raw;
  return DEFAULT_THEME_SNAPSHOT.theme;
}

function getStoredVariant(): ThemeVariant {
  const raw = readText(VARIANT_STORAGE_KEY);
  if (raw && VALID_VARIANTS.has(raw)) return raw as ThemeVariant;
  return DEFAULT_THEME_SNAPSHOT.variant;
}

function getStoredCustom(): CustomThemeColors {
  return readJSON(CUSTOM_COLORS_KEY, customColorsOf) ?? EMPTY_CUSTOM;
}

function customColorsOf(raw: unknown): CustomThemeColors | undefined {
  if (!isRecord(raw)) return undefined;
  const background = typeof raw.background === "string" ? (normalizeHex(raw.background) ?? undefined) : undefined;
  const accent = typeof raw.accent === "string" ? (normalizeHex(raw.accent) ?? undefined) : undefined;
  if (!background && !accent) return undefined;
  return { ...(background ? { background } : {}), ...(accent ? { accent } : {}) };
}

function ensureThemeColorMetaTag(): HTMLMetaElement {
  let element = document.querySelector<HTMLMetaElement>(DYNAMIC_THEME_COLOR_SELECTOR);
  if (element) {
    return element;
  }

  element = document.createElement("meta");
  element.name = THEME_COLOR_META_NAME;
  element.setAttribute("data-dynamic-theme-color", "true");
  document.head.append(element);
  return element;
}

function normalizeThemeColor(value: string | null | undefined): string | null {
  const normalizedValue = value?.trim().toLowerCase();
  if (
    !normalizedValue ||
    normalizedValue === "transparent" ||
    normalizedValue === "rgba(0, 0, 0, 0)" ||
    normalizedValue === "rgba(0 0 0 / 0)"
  ) {
    return null;
  }

  return value?.trim() ?? null;
}

function resolveBrowserChromeSurface(): HTMLElement {
  return (
    document.querySelector<HTMLElement>("main[data-slot='sidebar-inset']") ??
    document.querySelector<HTMLElement>("[data-slot='sidebar-inner']") ??
    document.body
  );
}

export function syncBrowserChromeTheme() {
  if (typeof document === "undefined" || typeof getComputedStyle === "undefined") return;
  const surfaceColor = normalizeThemeColor(
    getComputedStyle(resolveBrowserChromeSurface()).backgroundColor,
  );
  const fallbackColor = normalizeThemeColor(getComputedStyle(document.body).backgroundColor);
  const backgroundColor = surfaceColor ?? fallbackColor;
  if (!backgroundColor) return;

  // Only the browser chrome follows the surface; the page background stays on
  // the CSS variables so later theme changes still reach <html> and <body>.
  ensureThemeColorMetaTag().setAttribute("content", backgroundColor);
}

function applyCustomOverrides(custom: CustomThemeColors, baseDark: boolean): boolean {
  const root = document.documentElement;
  for (const prop of CUSTOM_THEME_CSS_VARS) {
    root.style.removeProperty(prop);
  }
  const { effectiveDark, vars } = buildCustomCssVars(custom, baseDark);
  for (const [prop, value] of Object.entries(vars)) {
    root.style.setProperty(prop, value);
  }
  return effectiveDark;
}

function applyTheme(theme: Theme, suppressTransitions = false) {
  if (typeof document === "undefined" || typeof window === "undefined") return;
  if (suppressTransitions) {
    document.documentElement.classList.add("no-transitions");
  }
  const baseDark = theme === "dark" || (theme === "system" && getSystemDark());
  const custom = getStoredCustom();
  const effectiveDark = applyCustomOverrides(custom, baseDark);
  document.documentElement.classList.toggle("dark", effectiveDark);
  document.documentElement.dataset.theme = getStoredVariant();
  document.documentElement.style.colorScheme = effectiveDark ? "dark" : "light";
  // index.html paints the first frame's background inline, before the CSS loads; from here the variables do.
  document.documentElement.style.removeProperty("background-color");
  syncBrowserChromeTheme();
  if (suppressTransitions) {
    // Force a reflow so the no-transitions class takes effect before removal
    // oxlint-disable-next-line no-unused-expressions
    document.documentElement.offsetHeight;
    requestAnimationFrame(() => {
      document.documentElement.classList.remove("no-transitions");
    });
  }
}

function handleSystemChange() {
  if (getStored() === "system") applyTheme("system", true);
  emitChange();
}

function handleStorage(e: StorageEvent) {
  // A null key means another tab cleared the whole storage.
  if (e.key !== null && !THEME_KEYS.has(e.key)) return;
  applyTheme(getStored(), true);
  emitChange();
}

// Apply on module load to prevent a flash, and follow the system scheme and
// other tabs for the page's whole life rather than only while a hook is mounted.
if (typeof document !== "undefined") {
  applyTheme(getStored());
  window.matchMedia(MEDIA_QUERY).addEventListener("change", handleSystemChange);
  window.addEventListener("storage", handleStorage);
}

function getSnapshot(): ThemeSnapshot {
  const theme = getStored();
  const variant = getStoredVariant();
  const custom = getStoredCustom();
  const systemDark = theme === "system" ? getSystemDark() : false;

  if (
    lastSnapshot &&
    lastSnapshot.theme === theme &&
    lastSnapshot.variant === variant &&
    lastSnapshot.systemDark === systemDark &&
    lastSnapshot.custom.background === custom.background &&
    lastSnapshot.custom.accent === custom.accent
  ) {
    return lastSnapshot;
  }

  lastSnapshot = { theme, variant, custom, systemDark };
  return lastSnapshot;
}

function getServerSnapshot() {
  return DEFAULT_THEME_SNAPSHOT;
}

function subscribe(listener: () => void): () => void {
  listeners.push(listener);
  return () => {
    listeners = listeners.filter((l) => l !== listener);
  };
}

export function setTheme(next: Theme) {
  writeText(STORAGE_KEY, next);
  applyTheme(next, true);
  emitChange();
}

export function setVariant(next: ThemeVariant) {
  writeText(VARIANT_STORAGE_KEY, next);
  applyTheme(getStored(), true);
  emitChange();
}

export function setCustomColors(patch: Partial<{ background: string | null; accent: string | null }>) {
  const current = getStoredCustom();
  const next: CustomThemeColors = { ...current };
  if ("background" in patch) {
    const clean = patch.background ? normalizeHex(patch.background) : null;
    if (clean) next.background = clean;
    else delete next.background;
  }
  if ("accent" in patch) {
    const clean = patch.accent ? normalizeHex(patch.accent) : null;
    if (clean) next.accent = clean;
    else delete next.accent;
  }
  if (!next.background && !next.accent) removeItem(CUSTOM_COLORS_KEY);
  else writeJSON(CUSTOM_COLORS_KEY, next);
  applyTheme(getStored(), true);
  emitChange();
}

/** Resets theme mode, preset variant, and custom colors back to defaults. */
export function resetTheme() {
  removeItem(CUSTOM_COLORS_KEY);
  setVariant(DEFAULT_THEME_SNAPSHOT.variant);
  setTheme(DEFAULT_THEME_SNAPSHOT.theme);
}

export function isDefaultTheme(): boolean {
  const custom = getStoredCustom();
  return (
    getStored() === DEFAULT_THEME_SNAPSHOT.theme &&
    getStoredVariant() === DEFAULT_THEME_SNAPSHOT.variant &&
    !custom.background &&
    !custom.accent
  );
}

export function useTheme() {
  const snapshot = useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot);
  const { theme, variant, custom } = snapshot;

  const baseDark = theme === "dark" || (theme === "system" && snapshot.systemDark);
  const effectiveDark = buildCustomCssVars(custom, baseDark).effectiveDark;
  const resolvedTheme: "light" | "dark" = effectiveDark ? "dark" : "light";

  return {
    theme,
    setTheme,
    resolvedTheme,
    variant,
    setVariant,
    custom,
    setCustomColors,
    resetTheme,
  } as const;
}
