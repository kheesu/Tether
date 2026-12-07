import { beforeEach, describe, expect, it, vi } from "vitest";

let held: Map<string, string>;
let listeners: Map<string, () => void>;

beforeEach(() => {
  held = new Map();
  listeners = new Map();
  vi.stubGlobal("window", {
    localStorage: {
      getItem: (k: string) => held.get(k) ?? null,
      setItem: (k: string, v: string) => void held.set(k, v),
      removeItem: (k: string) => void held.delete(k),
    },
    addEventListener: (type: string, f: () => void) => void listeners.set(type, f),
  });
  vi.useFakeTimers();
  vi.resetModules();
});

// Each test loads the module afresh, as a page load would.
const load = () => import("./panes");

describe("panes", () => {
  it("opens panes as tabs of the last used column, each shown in turn with the whole height", async () => {
    const { panes, usePanes, layoutOf, isShown } = await load();
    const layout = () => layoutOf(usePanes.getState(), "a");
    panes.open("a", "tasks");
    panes.open("a", "files");
    expect(layout().columns).toEqual([{ id: 0, panes: ["tasks", "files"], active: "files", width: 0 }]);
    panes.open("a", "terminal");
    panes.open("a", "diff");
    panes.open("a", "sidechat");
    expect(layout().columns).toHaveLength(1);
    expect(layout().columns[0]).toMatchObject({ panes: ["tasks", "files", "terminal", "diff", "sidechat"], active: "sidechat" });
    expect(isShown("a", "sidechat")).toBe(true);
    expect(isShown("a", "files")).toBe(false);
    panes.open("a", "files");
    expect(layout().columns[0]!.active).toBe("files");
    expect(layout().columns[0]!.panes).toHaveLength(5);
  });

  it("splits a tab into a column of its own and moves tabs between the two", async () => {
    const { placed, moved, canMoveToOtherColumn, EMPTY_LAYOUT } = await load();
    const one = placed(placed(EMPTY_LAYOUT, "diff"), "terminal");
    expect(canMoveToOtherColumn(placed(EMPTY_LAYOUT, "diff"), "diff")).toBe(false);
    const two = moved(one, "terminal");
    expect(two.columns).toEqual([
      { id: 0, panes: ["diff"], active: "diff", width: 0 },
      { id: 1, panes: ["terminal"], active: "terminal", width: 0 },
    ]);
    expect(two.lastColumn).toBe(1);
    // A new pane joins the column last used.
    expect(placed(two, "files").columns[1]).toMatchObject({ panes: ["terminal", "files"], active: "files" });
    // Moving a column's last tab away merges the columns.
    const merged = moved(two, "diff");
    expect(merged.columns).toEqual([{ id: 1, panes: ["terminal", "diff"], active: "diff", width: 0 }]);
    expect(merged.lastColumn).toBe(0);
  });

  it("shows the next tab when the shown one closes, the one before at the end", async () => {
    const { panes, usePanes, layoutOf } = await load();
    const column = () => layoutOf(usePanes.getState(), "a").columns[0]!;
    panes.open("a", "tasks");
    panes.open("a", "files");
    panes.open("a", "diff");
    panes.open("a", "files");
    panes.close("a", "files");
    expect(column()).toMatchObject({ panes: ["tasks", "diff"], active: "diff" });
    panes.close("a", "diff");
    expect(column()).toMatchObject({ panes: ["tasks"], active: "tasks" });
  });

  it("reads layouts kept before columns had tabs, showing each column's bottom pane", async () => {
    held.set(
      "tether:panes:v1",
      JSON.stringify({
        layouts: {
          a: {
            columns: [
              { id: 0, panes: ["tasks", "files"], heights: [0.5, 0.5], width: 0 },
              { id: 1, panes: ["diff", "terminal"], heights: [0.3, 0.7], width: 420 },
            ],
            maximized: "diff",
            lastColumn: 1,
            touched: 5,
          },
          broken: { columns: "no", touched: 1 },
        },
        lastLayout: { columns: [{ id: 0, panes: ["terminal", "nonsense"], heights: [1, 0], width: 0 }], maximized: "terminal", lastColumn: 3 },
      }),
    );
    const { usePanes, layoutOf } = await load();
    const a = layoutOf(usePanes.getState(), "a");
    expect(a.columns).toEqual([
      { id: 0, panes: ["tasks", "files"], active: "files", width: 0 },
      { id: 1, panes: ["diff", "terminal"], active: "diff", width: 420 },
    ]);
    expect(a.maximized).toBe("diff");
    expect(usePanes.getState().layouts.broken).toBeUndefined();
    expect(usePanes.getState().lastLayout).toEqual({
      columns: [{ id: 0, panes: ["terminal"], active: "terminal", width: 0 }],
      maximized: null,
      lastColumn: 0,
    });
  });

  it("keeps one pane of a kind and remembers its column as the last used", async () => {
    const { panes, usePanes, layoutOf } = await load();
    panes.open("a", "terminal");
    panes.moveToOtherColumn("a", "terminal");
    expect(layoutOf(usePanes.getState(), "a").columns.map((c) => c.panes)).toEqual([["terminal"]]);
    panes.open("a", "files");
    panes.moveToOtherColumn("a", "files");
    expect(layoutOf(usePanes.getState(), "a").columns.map((c) => c.panes)).toEqual([["terminal"], ["files"]]);
    panes.open("a", "terminal");
    expect(layoutOf(usePanes.getState(), "a").lastColumn).toBe(0);
    panes.open("a", "diff");
    expect(layoutOf(usePanes.getState(), "a").columns.map((c) => c.panes)).toEqual([["terminal", "diff"], ["files"]]);
  });

  it("removes a column left empty and keeps the last used one pointing at the same column", async () => {
    const { panes, usePanes, layoutOf } = await load();
    panes.open("a", "tasks");
    panes.open("a", "files");
    panes.moveToOtherColumn("a", "files");
    panes.toggle("a", "tasks");
    const layout = layoutOf(usePanes.getState(), "a");
    expect(layout.columns.map((c) => c.panes)).toEqual([["files"]]);
    expect(layout.lastColumn).toBe(0);
    panes.close("a", "files");
    expect(layoutOf(usePanes.getState(), "a")).toEqual({ columns: [], maximized: null, lastColumn: 0, touched: expect.any(Number) });
  });

  it("keeps a column's id when the column before it goes, so its panes stay mounted", async () => {
    const { panes, usePanes, layoutOf } = await load();
    panes.open("a", "files");
    panes.open("a", "terminal");
    panes.moveToOtherColumn("a", "terminal");
    expect(layoutOf(usePanes.getState(), "a").columns.map((c) => c.id)).toEqual([0, 1]);
    panes.close("a", "files");
    expect(layoutOf(usePanes.getState(), "a").columns.map((c) => c.id)).toEqual([1]);
    panes.open("a", "diff");
    panes.moveToOtherColumn("a", "diff");
    expect(layoutOf(usePanes.getState(), "a").columns.map((c) => c.id)).toEqual([1, 0]);
  });

  it("keeps a maximized column maximized with the tab opened in it, and restores it for another column", async () => {
    const { panes, usePanes, layoutOf } = await load();
    const layout = () => layoutOf(usePanes.getState(), "a");
    panes.open("a", "terminal");
    panes.maximize("a", "terminal");
    panes.open("a", "terminal");
    expect(layout().maximized).toBe("terminal");
    panes.openFile("a", "local/w", "README.md");
    expect(layout()).toMatchObject({ maximized: "files", columns: [{ active: "files" }] });
    panes.moveToOtherColumn("a", "files");
    panes.maximize("a", "terminal");
    panes.open("a", "files");
    expect(layout().maximized).toBeNull();
  });

  it("toggles a pane that is open but off screen into view instead of closing it", async () => {
    const { panes, usePanes, layoutOf, setView } = await load();
    const layout = () => layoutOf(usePanes.getState(), "a");
    panes.open("a", "files");
    panes.open("a", "terminal");
    panes.moveToOtherColumn("a", "terminal");
    setView("a", { mode: "overlay" });
    panes.toggle("a", "files");
    expect(layout().columns.map((c) => c.panes)).toEqual([["files"], ["terminal"]]);
    expect(layout().lastColumn).toBe(0);
    panes.maximize("a", "files");
    panes.toggle("a", "terminal");
    expect(layout()).toMatchObject({ maximized: null, lastColumn: 1 });
    panes.toggle("a", "terminal");
    expect(layout().columns.map((c) => c.panes)).toEqual([["files"]]);
  });

  it("opens the transient launcher when empty, collapses open panes, and restores them on toggleArea", async () => {
    const { panes, usePanes, usePaneView, layoutOf, isShown } = await load();
    const layout = () => layoutOf(usePanes.getState(), "a");
    panes.toggleArea("a");
    expect(layout().columns).toEqual([]);
    expect(usePaneView.getState().a).toMatchObject({ launcher: true, away: false });
    // Toggling again collapses the launcher cleanly.
    panes.toggleArea("a");
    expect(usePaneView.getState().a).toMatchObject({ launcher: false, away: true });

    // Opening a pane clears the launcher and persists the layout.
    panes.open("a", "files");
    panes.open("a", "terminal");
    panes.maximize("a", "terminal");
    panes.toggleArea("a");
    expect(usePaneView.getState().a!.away).toBe(true);
    expect(layout()).toMatchObject({ columns: [{ panes: ["files", "terminal"] }], maximized: null });
    expect(isShown("a", "terminal")).toBe(false);
    // A pane's own toggle brings them back too, rather than closing it.
    panes.toggle("a", "files");
    expect(usePaneView.getState().a!.away).toBe(false);
    expect(isShown("a", "files")).toBe(true);
    // Opening the launcher while tabs exist hides the active tab in lastColumn so toggling switches back to it.
    panes.openLauncher("a");
    expect(isShown("a", "files")).toBe(false);
    panes.toggle("a", "files");
    expect(usePaneView.getState().a!.launcher).toBe(false);
    expect(isShown("a", "files")).toBe(true);
    panes.toggleArea("a");
    panes.toggleArea("a");
    expect(usePaneView.getState().a).toMatchObject({ away: false, latest: "files" });
    expect(layout().columns.map((c) => c.panes)).toEqual([["files", "terminal"]]);
  });

  it("maximizes the pane opened last, bringing the panes back, and restores it", async () => {
    const { panes, usePanes, usePaneView, layoutOf } = await load();
    panes.toggleMaximized("a");
    expect(layoutOf(usePanes.getState(), "a").maximized).toBeNull();
    panes.open("a", "diff");
    panes.open("a", "tasks");
    panes.setAway("a", true);
    panes.toggleMaximized("a");
    expect(layoutOf(usePanes.getState(), "a").maximized).toBe("tasks");
    expect(usePaneView.getState().a!.away).toBe(false);
    panes.toggleMaximized("a");
    expect(layoutOf(usePanes.getState(), "a").maximized).toBeNull();
  });

  it("maximizes and forgets it when the pane closes", async () => {
    const { panes, usePanes, layoutOf } = await load();
    panes.open("a", "terminal");
    panes.maximize("a", "terminal");
    expect(layoutOf(usePanes.getState(), "a").maximized).toBe("terminal");
    panes.close("a", "terminal");
    expect(layoutOf(usePanes.getState(), "a").maximized).toBeNull();
  });

  it("keeps the columns' widths a drag ends with", async () => {
    const { panes, usePanes, layoutOf } = await load();
    panes.open("a", "tasks");
    panes.open("a", "files");
    panes.moveToOtherColumn("a", "files");
    panes.resizeColumns("a", [380, 420]);
    expect(layoutOf(usePanes.getState(), "a").columns.map((c) => c.width)).toEqual([380, 420]);
  });

  it("opens a file once and switches to it; closing picks a neighbor", async () => {
    const { panes, usePanes, layoutOf } = await load();
    panes.openFile("a", "local/w", "README.md");
    panes.openFile("a", "local/w", "src/main.go", 3);
    panes.openFile("a", "local/w", "README.md");
    const files = () => usePanes.getState().files["local/w"]!;
    expect(files().tabs).toEqual(["README.md", "src/main.go"]);
    expect(files().active).toBe("README.md");
    expect(files().line).toBeUndefined();
    expect(layoutOf(usePanes.getState(), "a").columns[0]!.panes).toEqual(["files"]);
    panes.openFile("a", "local/w", "src/main.go", 3);
    expect(files().line).toBe(3);
    panes.closeFile("local/w", "src/main.go");
    expect(files()).toMatchObject({ tabs: ["README.md"], active: "README.md" });
    panes.closeFile("local/w", "README.md");
    expect(files()).toMatchObject({ tabs: [], active: null });
  });

  it("opens a new conversation with the last layout", async () => {
    const { panes, usePanes, layoutOf } = await load();
    panes.open("a", "terminal");
    panes.open("a", "diff");
    expect(layoutOf(usePanes.getState(), "b").columns[0]!.panes).toEqual(["terminal", "diff"]);
    panes.close("b", "diff");
    expect(layoutOf(usePanes.getState(), "a").columns[0]!.panes).toEqual(["terminal", "diff"]);
    expect(usePanes.getState().lastLayout.columns[0]!.panes).toEqual(["terminal"]);
    panes.maximize("b", "terminal");
    expect(layoutOf(usePanes.getState(), "c")).toMatchObject({ columns: [{ panes: ["terminal"] }], maximized: null });
  });

  it("keeps the 200 conversations touched last", async () => {
    const { panes, usePanes } = await load();
    for (let i = 0; i < 205; i++) {
      vi.setSystemTime(1_000 + i);
      panes.open(`s${i}`, "tasks");
    }
    const scopes = Object.keys(usePanes.getState().layouts);
    expect(scopes).toHaveLength(200);
    expect(scopes).not.toContain("s4");
    expect(scopes).toContain("s5");
  });

  it("saves once, 300ms after the changes, and loads it back", async () => {
    const { panes } = await load();
    panes.open("a", "terminal");
    panes.setDiffScope("local/w", "staged");
    expect(held.size).toBe(0);
    vi.advanceTimersByTime(300);
    const { usePanes, layoutOf } = await (vi.resetModules(), load());
    expect(layoutOf(usePanes.getState(), "a").columns[0]!.panes).toEqual(["terminal"]);
    expect(usePanes.getState().diffScope["local/w"]).toBe("staged");
  });

  it("saves at once when the page goes away within the 300ms", async () => {
    const { panes } = await load();
    panes.open("a", "files");
    listeners.get("pagehide")!();
    const { usePanes, layoutOf } = await (vi.resetModules(), load());
    expect(layoutOf(usePanes.getState(), "a").columns[0]!.panes).toEqual(["files"]);
  });

  it("tracks followAgent across followFile, manual tab switches in the IDE window, and re-enabling", async () => {
    const { panes, usePanes, followAgentOf } = await load();
    const key = "local/w";
    const leave = panes.showIde(key, "a");

    // Default on: following opens the file and keeps follow on.
    expect(followAgentOf(usePanes.getState(), "a")).toBe(true);
    panes.followFile("a", key, "a.ts");
    expect(usePanes.getState().files[key]).toMatchObject({ tabs: ["a.ts"], active: "a.ts", hunkNonce: 1 });
    expect(followAgentOf(usePanes.getState(), "a")).toBe(true);

    // Manually opening another file or switching tabs pauses follow.
    panes.openFile("a", key, "b.ts");
    expect(usePanes.getState().files[key]).toMatchObject({ tabs: ["a.ts", "b.ts"], active: "b.ts" });
    expect(followAgentOf(usePanes.getState(), "a")).toBe(false);
    panes.followFile("a", key, "c.ts");
    expect(usePanes.getState().files[key]!.active).toBe("b.ts");

    // Re-enabling follow lets followFile switch tabs again; selectFile pauses it again.
    panes.setFollowAgent("a", true);
    panes.followFile("a", key, "c.ts");
    expect(usePanes.getState().files[key]).toMatchObject({ tabs: ["a.ts", "b.ts", "c.ts"], active: "c.ts" });
    panes.selectFile(key, "a.ts");
    expect(usePanes.getState().files[key]!.active).toBe("a.ts");
    expect(followAgentOf(usePanes.getState(), "a")).toBe(false);
    leave();
  });

  it("reuses the preview tab until pinned by pinFile or showFile, and clears it when closed", async () => {
    const { panes, usePanes } = await load();
    const key = "local/w";
    const files = () => usePanes.getState().files[key]!;

    panes.showFile(key, "pinned.ts");
    panes.previewFile(key, "a.ts");
    expect(files()).toMatchObject({ tabs: ["pinned.ts", "a.ts"], active: "a.ts", preview: "a.ts" });

    // Next preview replaces the unpinned preview tab in place.
    panes.previewFile(key, "b.ts");
    expect(files()).toMatchObject({ tabs: ["pinned.ts", "b.ts"], active: "b.ts", preview: "b.ts" });

    // Previewing an already-pinned tab selects it without turning it into a preview or dropping the preview slot.
    panes.previewFile(key, "pinned.ts");
    expect(files()).toMatchObject({ tabs: ["pinned.ts", "b.ts"], active: "pinned.ts", preview: "b.ts" });

    // Pinning via pinFile keeps the tab and frees the preview slot for the next preview.
    panes.pinFile(key, "b.ts");
    expect(files()).toMatchObject({ tabs: ["pinned.ts", "b.ts"], preview: undefined });
    panes.previewFile(key, "c.ts");
    expect(files()).toMatchObject({ tabs: ["pinned.ts", "b.ts", "c.ts"], active: "c.ts", preview: "c.ts" });

    // Opening the preview tab explicitly via showFile pins it.
    panes.showFile(key, "c.ts");
    expect(files()).toMatchObject({ tabs: ["pinned.ts", "b.ts", "c.ts"], active: "c.ts", preview: undefined });

    // Closing the preview tab clears preview.
    panes.previewFile(key, "d.ts");
    panes.closeFile(key, "d.ts");
    expect(files()).toMatchObject({ tabs: ["pinned.ts", "b.ts", "c.ts"], active: "c.ts", preview: undefined });
  });
});
