// Bidirectional mapping between DeviceSettings and VS Code-style settings.json,
// plus the JSON Schema used by Monaco's lazy JSON validator.

import { isRecord, readJSON, removeItem, writeJSON } from "./safeStorage";
import { DEFAULT_SETTINGS, getSettings, updateSettings, type DeviceSettings } from "./settings";
import { tr } from "~/lib/i18n";

export const IDE_SETTINGS_URI = "trizano-settings://settings.json";
const EXTRA_STORAGE_KEY = "trizano:ide-settings-extra:v1";

export function isIdeSettingsPath(path: string): boolean {
  return path === IDE_SETTINGS_URI;
}

type IdeSettingKey =
  | "ideActivityBarLocation"
  | "ideSideBarLocation"
  | "ideStatusBarVisible"
  | "ideMenuBarVisibility"
  | "ideAuxDefaultVisible"
  | "idePanelDefaultVisible"
  | "editorTabSize"
  | "editorInsertSpaces"
  | "editorMinimap"
  | "editorStickyScroll"
  | "codeFontSize"
  | "codeFontFamily"
  | "codeWrap";

export type IdeSettingsPatch = Pick<DeviceSettings, IdeSettingKey>;

interface EntrySpec {
  jsonKey: string;
  settingKey: IdeSettingKey;
  schema: Record<string, unknown>;
  toJson: (s: DeviceSettings) => unknown;
  fromJson: (raw: unknown) => { ok: true; value: DeviceSettings[IdeSettingKey] } | { ok: false; error: string };
}

function enumEntry<K extends IdeSettingKey>(
  jsonKey: string,
  settingKey: K,
  values: readonly DeviceSettings[K][],
  description: string,
): EntrySpec {
  return {
    jsonKey,
    settingKey,
    schema: { enum: [...values], default: DEFAULT_SETTINGS[settingKey], description },
    toJson: (s) => s[settingKey],
    fromJson: (raw) =>
      values.includes(raw as DeviceSettings[K])
        ? { ok: true, value: raw as DeviceSettings[K] }
        : { ok: false, error: tr("{0} must be {1}", jsonKey, values.map((v) => JSON.stringify(v)).join(" / ")) },
  };
}

function boolEntry<K extends IdeSettingKey>(jsonKey: string, settingKey: K, description: string): EntrySpec {
  return {
    jsonKey,
    settingKey,
    schema: { type: "boolean", default: DEFAULT_SETTINGS[settingKey], description },
    toJson: (s) => s[settingKey],
    fromJson: (raw) => (typeof raw === "boolean" ? { ok: true, value: raw } : { ok: false, error: tr("{0} must be a boolean", jsonKey) }),
  };
}

const ENTRIES: readonly EntrySpec[] = [
  enumEntry("workbench.activityBar.location", "ideActivityBarLocation", ["top", "default", "hidden"], tr("Activity bar position: top (top), left (default) or hidden (hidden).")),
  enumEntry("workbench.sideBar.location", "ideSideBarLocation", ["left", "right"], tr("Primary sidebar position: left (left) or right (right).")),
  boolEntry("workbench.statusBar.visible", "ideStatusBarVisible", tr("Whether to show the status bar at the bottom of the window.")),
  enumEntry("window.menuBarVisibility", "ideMenuBarVisibility", ["classic", "compact", "hidden"], tr("How the menu bar shows: classic (classic), compact (compact) or hidden (hidden).")),
  boolEntry("ide.auxDefaultVisible", "ideAuxDefaultVisible", tr("Whether the agent chat shows by default when the IDE window opens.")),
  boolEntry("ide.panelDefaultVisible", "idePanelDefaultVisible", tr("Whether the bottom terminal panel shows by default when the IDE window opens.")),
  enumEntry("editor.tabSize", "editorTabSize", [2, 4, 8], tr("Spaces per tab stop (2, 4 or 8).")),
  boolEntry("editor.insertSpaces", "editorInsertSpaces", tr("Whether Tab inserts spaces.")),
  boolEntry("editor.minimap.enabled", "editorMinimap", tr("Whether to show the minimap on the right of the editor.")),
  boolEntry("editor.stickyScroll.enabled", "editorStickyScroll", tr("Whether to pin the current scope's heading at the top while scrolling.")),
  {
    jsonKey: "editor.fontSize",
    settingKey: "codeFontSize",
    schema: { type: "integer", minimum: 11, maximum: 16, default: DEFAULT_SETTINGS.codeFontSize, description: tr("Editor code font size (11–16).") },
    toJson: (s) => s.codeFontSize,
    fromJson: (raw) =>
      typeof raw === "number" && Number.isInteger(raw) && raw >= 11 && raw <= 16
        ? { ok: true, value: raw }
        : { ok: false, error: tr("editor.fontSize must be a whole number from 11 to 16") },
  },
  {
    jsonKey: "editor.fontFamily",
    settingKey: "codeFontFamily",
    schema: { type: "string", default: DEFAULT_SETTINGS.codeFontFamily, description: tr("Editor monospace font family; leave empty for the default.") },
    toJson: (s) => s.codeFontFamily,
    fromJson: (raw) => (typeof raw === "string" ? { ok: true, value: raw } : { ok: false, error: tr("editor.fontFamily must be a string") }),
  },
  {
    jsonKey: "editor.wordWrap",
    settingKey: "codeWrap",
    schema: { enum: ["off", "on"], default: DEFAULT_SETTINGS.codeWrap ? "on" : "off", description: tr("Wrap long lines in the editor: off (off) or on (on).") },
    toJson: (s) => (s.codeWrap ? "on" : "off"),
    fromJson: (raw) =>
      raw === "on" || raw === "off" ? { ok: true, value: raw === "on" } : { ok: false, error: tr("editor.wordWrap must be \"off\" / \"on\"") },
  },
];

const ENTRY_BY_JSON_KEY = new Map<string, EntrySpec>(ENTRIES.map((e) => [e.jsonKey, e]));

/** JSON Schema for Monaco's lazy JSON validator on trizano-settings://settings.json. */
export function ideSettingsSchema(): Record<string, unknown> {
  return {
    type: "object",
    additionalProperties: true,
    properties: Object.fromEntries(ENTRIES.map((e) => [e.jsonKey, e.schema])),
  };
}

export function readExtraIdeSettings(): Record<string, unknown> {
  return readJSON(EXTRA_STORAGE_KEY, (raw) => (isRecord(raw) ? raw : undefined)) ?? {};
}

export function writeExtraIdeSettings(extra: Record<string, unknown>) {
  if (Object.keys(extra).length === 0) removeItem(EXTRA_STORAGE_KEY);
  else writeJSON(EXTRA_STORAGE_KEY, extra);
}

export function clearExtraIdeSettings() {
  removeItem(EXTRA_STORAGE_KEY);
}

/** Converts DeviceSettings and preserved unknown keys into a settings.json object. */
export function toIdeSettingsObject(
  settings: DeviceSettings = getSettings(),
  extra: Record<string, unknown> = readExtraIdeSettings(),
): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const e of ENTRIES) {
    out[e.jsonKey] = e.toJson(settings);
  }
  for (const [k, v] of Object.entries(extra)) {
    if (!ENTRY_BY_JSON_KEY.has(k)) out[k] = v;
  }
  return out;
}

export function serializeIdeSettings(
  settings: DeviceSettings = getSettings(),
  extra: Record<string, unknown> = readExtraIdeSettings(),
): string {
  return `${JSON.stringify(toIdeSettingsObject(settings, extra), null, 2)}\n`;
}

export type ParseIdeSettingsResult =
  | { ok: true; settings: IdeSettingsPatch; extra: Record<string, unknown> }
  | { ok: false; error: string };

/** Parses and validates settings.json text; omitted known keys reset to defaults, unknown keys are kept verbatim. */
export function parseIdeSettingsJson(text: string): ParseIdeSettingsResult {
  let raw: unknown;
  try {
    raw = JSON.parse(text);
  } catch (err) {
    return { ok: false, error: tr("JSON syntax error: {0}", err instanceof Error ? err.message : String(err)) };
  }
  if (!isRecord(raw)) {
    return { ok: false, error: tr("The root of settings.json must be a JSON object") };
  }
  const next = Object.fromEntries(ENTRIES.map((e) => [e.settingKey, DEFAULT_SETTINGS[e.settingKey]])) as Record<string, unknown>;
  const extra: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(raw)) {
    const entry = ENTRY_BY_JSON_KEY.get(k);
    if (!entry) {
      extra[k] = v;
      continue;
    }
    const parsed = entry.fromJson(v);
    if (!parsed.ok) return parsed;
    next[entry.settingKey] = parsed.value;
  }
  return { ok: true, settings: next as unknown as IdeSettingsPatch, extra };
}

/** Validates and commits settings.json to DeviceSettings and localStorage; throws with a Chinese message when invalid. */
export function saveIdeSettingsJson(text: string): void {
  const parsed = parseIdeSettingsJson(text);
  if (!parsed.ok) throw new Error(parsed.error);
  writeExtraIdeSettings(parsed.extra);
  updateSettings(parsed.settings);
}
