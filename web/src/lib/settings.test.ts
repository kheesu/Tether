import { beforeEach, describe, expect, it, vi } from "vitest";

const KEY = "tether:settings:v1";
let held: Map<string, string>;
let onStorage: ((e: { key: string | null }) => void) | undefined;

beforeEach(() => {
  held = new Map();
  onStorage = undefined;
  vi.stubGlobal("window", {
    localStorage: {
      getItem: (k: string) => held.get(k) ?? null,
      setItem: (k: string, v: string) => void held.set(k, v),
      removeItem: (k: string) => void held.delete(k),
    },
    addEventListener: (_: string, f: typeof onStorage) => (onStorage = f),
    removeEventListener: () => {},
  });
  vi.resetModules();
});

// Each test loads the module afresh, as a page load would.
const load = () => import("./settings");

describe("settings", () => {
  it("stores only what differs from the defaults", async () => {
    const s = await load();
    s.setSetting("chatWidth", "wide");
    s.setSetting("editorHosts", { local: "devbox" });
    expect(JSON.parse(held.get(KEY)!)).toEqual({ chatWidth: "wide", editorHosts: { local: "devbox" } });
    s.setSetting("chatWidth", "comfortable");
    expect(JSON.parse(held.get(KEY)!)).toEqual({ editorHosts: { local: "devbox" } });
    expect(s.isDefault("chatWidth")).toBe(true);
    expect(s.isDefault("editorHosts")).toBe(false);
    s.setSetting("editorHosts", {});
    expect(held.has(KEY)).toBe(false);
  });

  it("lays what is stored over the defaults", async () => {
    held.set(KEY, JSON.stringify({ uiFontSize: 16 }));
    const s = await load();
    expect(s.getSetting("uiFontSize")).toBe(16);
    expect(s.getSetting("codeFontSize")).toBe(s.DEFAULT_SETTINGS.codeFontSize);
  });

  it("follows another tab's changes", async () => {
    const s = await load();
    const listener = vi.fn();
    const unsubscribe = s.onSettingsChange(listener);
    expect(s.getSetting("sendShortcut")).toBe("enter");
    held.set(KEY, JSON.stringify({ sendShortcut: "mod-enter" }));
    onStorage!({ key: "unrelated" });
    expect(s.getSetting("sendShortcut")).toBe("enter");
    onStorage!({ key: KEY });
    expect(s.getSetting("sendShortcut")).toBe("mod-enter");
    expect(listener).toHaveBeenCalledOnce();
    unsubscribe();
  });

  it("resets everything", async () => {
    held.set(KEY, JSON.stringify({ codeWrap: true, diffLayout: "split" }));
    const s = await load();
    s.resetSettings();
    expect(held.has(KEY)).toBe(false);
    expect(s.getSetting("codeWrap")).toBe(false);
    expect(s.getSetting("diffLayout")).toBe("unified");
  });
});
