import { beforeEach, describe, expect, it, vi } from "vitest";

const KEY = "tether:builtin-plugins:v1";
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

const load = () => import("./store");

describe("builtin plugin store", () => {
  const peers = [
    { id: "account-quota", defaultEnabled: true },
    { id: "account-quota-by-account", defaultEnabled: false },
  ];

  it("uses defaults when empty and switches exclusive peers on enable", async () => {
    const s = await load();
    expect(s.resolvePluginEnabled(s.getBuiltinPluginState(), "account-quota", true)).toBe(true);
    expect(s.resolvePluginEnabled(s.getBuiltinPluginState(), "account-quota-by-account", false)).toBe(false);

    // Enabling the new plugin automatically disables the default exclusive peer.
    s.setBuiltinPluginEnabled("account-quota-by-account", true, false, peers);
    expect(s.resolvePluginEnabled(s.getBuiltinPluginState(), "account-quota", true)).toBe(false);
    expect(s.resolvePluginEnabled(s.getBuiltinPluginState(), "account-quota-by-account", false)).toBe(true);

    // Enabling the default peer restores the default state and clears storage.
    s.setBuiltinPluginEnabled("account-quota", true, true, peers);
    expect(s.resolvePluginEnabled(s.getBuiltinPluginState(), "account-quota", true)).toBe(true);
    expect(s.resolvePluginEnabled(s.getBuiltinPluginState(), "account-quota-by-account", false)).toBe(false);
    expect(held.has(KEY)).toBe(false);
  });

  it("allows disabling all plugins in an exclusive group", async () => {
    const s = await load();
    s.setBuiltinPluginEnabled("account-quota", false, true, peers);
    expect(s.resolvePluginEnabled(s.getBuiltinPluginState(), "account-quota", true)).toBe(false);
    expect(s.resolvePluginEnabled(s.getBuiltinPluginState(), "account-quota-by-account", false)).toBe(false);
  });

  it("persists per-plugin config and syncs across tabs", async () => {
    const s = await load();
    const listener = vi.fn();
    const off = s.onBuiltinPluginsChange(listener);

    s.updateBuiltinPluginConfig("account-quota-by-account", { showSessions: false });
    expect(s.getBuiltinPluginConfig("account-quota-by-account")).toEqual({ showSessions: false });
    expect(listener).toHaveBeenCalledTimes(1);

    held.set(KEY, JSON.stringify({ enabled: { "account-quota-by-account": true }, config: { "account-quota-by-account": { showSessions: true } } }));
    onStorage!({ key: KEY });
    expect(s.resolvePluginEnabled(s.getBuiltinPluginState(), "account-quota-by-account", false)).toBe(true);
    expect(s.getBuiltinPluginConfig("account-quota-by-account")).toEqual({ showSessions: true });
    expect(listener).toHaveBeenCalledTimes(2);

    s.resetBuiltinPlugins();
    expect(held.has(KEY)).toBe(false);
    off();
  });
});
