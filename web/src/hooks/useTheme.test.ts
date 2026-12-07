import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// A minimal browser: enough of window, document and storage for the theme
// module to apply itself and register its listeners on load.
function fakeBrowser() {
  const held = new Map<string, string>();
  const mqListeners: Array<() => void> = [];
  const storageListeners: Array<(e: Pick<StorageEvent, "key">) => void> = [];
  const mq = {
    matches: false,
    addEventListener: (_: string, l: () => void) => mqListeners.push(l),
  };
  const classes = new Set<string>();
  const html = {
    classList: {
      add: (c: string) => classes.add(c),
      remove: (c: string) => classes.delete(c),
      toggle: (c: string, on: boolean) => (on ? classes.add(c) : classes.delete(c)),
    },
    dataset: {} as Record<string, string>,
    style: { setProperty: () => {}, removeProperty: () => {}, colorScheme: "" } as Record<string, unknown>,
    offsetHeight: 0,
  };
  const body = { style: {} as Record<string, unknown> };
  const meta = { name: "", setAttribute: vi.fn() };
  vi.stubGlobal("window", {
    matchMedia: vi.fn(() => mq),
    addEventListener: (type: string, l: (e: Pick<StorageEvent, "key">) => void) => {
      if (type === "storage") storageListeners.push(l);
    },
    localStorage: {
      getItem: (k: string) => held.get(k) ?? null,
      setItem: (k: string, v: string) => void held.set(k, v),
      removeItem: (k: string) => void held.delete(k),
    },
  });
  vi.stubGlobal("document", {
    documentElement: html,
    body,
    head: { append: () => {} },
    querySelector: () => null,
    createElement: () => meta,
  });
  vi.stubGlobal("getComputedStyle", () => ({ backgroundColor: "rgb(1, 2, 3)" }));
  vi.stubGlobal("requestAnimationFrame", (cb: () => void) => cb());
  return { held, mq, mqListeners, storageListeners, classes, html, body, meta };
}

describe("useTheme module", () => {
  let b: ReturnType<typeof fakeBrowser>;

  beforeEach(() => {
    vi.resetModules();
    b = fakeBrowser();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("listens to the system scheme and other tabs once, from load, without a mounted hook", async () => {
    await import("./useTheme");
    expect(b.mqListeners).toHaveLength(1);
    expect(b.storageListeners).toHaveLength(1);

    b.mq.matches = true;
    b.mqListeners[0]!();
    expect(b.classes.has("dark")).toBe(true);
    b.mq.matches = false;
    b.mqListeners[0]!();
    expect(b.classes.has("dark")).toBe(false);
  });

  it("re-applies when another tab writes a theme key or clears the storage", async () => {
    await import("./useTheme");
    b.held.set("tether:theme", "dark");
    b.storageListeners[0]!({ key: "unrelated" });
    expect(b.classes.has("dark")).toBe(false);

    b.storageListeners[0]!({ key: "tether:theme" });
    expect(b.classes.has("dark")).toBe(true);

    b.held.clear();
    b.storageListeners[0]!({ key: null });
    expect(b.classes.has("dark")).toBe(false);
  });

  it("leaves the page background on the CSS variables and only tints the browser chrome", async () => {
    const { setTheme } = await import("./useTheme");
    setTheme("dark");
    expect(b.body.style.backgroundColor).toBeUndefined();
    expect(b.html.style.backgroundColor).toBeUndefined();
    expect(b.meta.setAttribute).toHaveBeenCalledWith("content", "rgb(1, 2, 3)");
  });
});
