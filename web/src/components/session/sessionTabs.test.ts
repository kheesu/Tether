import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { MAX_TABS, keyOf, readDismissed, readTabs, visited, writeDismissed, writeTabs, type SessionTabRef } from "./sessionTabs";

const tab = (name: string, nodeId = "local"): SessionTabRef => ({ nodeId, sessionName: `sessions/${name}` });
const names = (tabs: SessionTabRef[]) => tabs.map((t) => t.sessionName.slice("sessions/".length));

describe("visited", () => {
  it("keeps every tab where it is when switching among them", () => {
    const tabs = [tab("a"), tab("b"), tab("c")];
    expect(visited(tabs, [tab("b")], tab("b"), new Set())).toBe(tabs);
    expect(names(visited(tabs, [tab("c")], tab("c"), new Set()))).toEqual(["a", "b", "c"]);
  });

  it("puts a new session and its family after the tabs there, in tree order", () => {
    const tabs = [tab("a")];
    const next = visited(tabs, [tab("p"), tab("x"), tab("child")], tab("x"), new Set());
    expect(names(next)).toEqual(["a", "p", "x", "child"]);
  });

  it("brings no relative closed by hand back, but the session shown always", () => {
    const dismissed = new Set([keyOf(tab("child")), keyOf(tab("x"))]);
    expect(names(visited([tab("a")], [tab("x"), tab("child")], tab("x"), dismissed))).toEqual(["a", "x"]);
  });

  it("drops the oldest past the limit, never the current one", () => {
    const tabs = Array.from({ length: MAX_TABS }, (_, i) => tab(`s${i}`));
    const next = visited(tabs, [tab("new")], tab("new"), new Set());
    expect(next).toHaveLength(MAX_TABS);
    expect(names(next).at(0)).toBe("s1");
    expect(names(next).at(-1)).toBe("new");
    const crowded = visited([], Array.from({ length: MAX_TABS + 2 }, (_, i) => tab(`c${i}`)), tab("c0"), new Set());
    expect(names(crowded)).toContain("c0");
    expect(crowded).toHaveLength(MAX_TABS);
  });

  it("tells sessions of the same name on two machines apart", () => {
    expect(visited([tab("a", "mac")], [tab("a", "vps")], tab("a", "vps"), new Set())).toHaveLength(2);
  });
});

describe("tab storage", () => {
  let held: Map<string, string>;
  beforeEach(() => {
    held = new Map();
    vi.stubGlobal("sessionStorage", {
      getItem: (k: string) => held.get(k) ?? null,
      setItem: (k: string, v: string) => void held.set(k, v),
      removeItem: (k: string) => void held.delete(k),
    });
  });
  afterEach(() => vi.unstubAllGlobals());

  it("keeps the tabs and the closed ones for the browser tab", () => {
    writeTabs([tab("a"), tab("b")]);
    writeDismissed(new Set([keyOf(tab("c"))]));
    expect(names(readTabs())).toEqual(["a", "b"]);
    expect(readDismissed()).toEqual(new Set(["local/sessions/c"]));
  });

  it("reads nothing from what it does not recognize", () => {
    held.set("tether:mobile-session-tabs", "{oops");
    held.set("tether:mobile-session-tabs:dismissed", JSON.stringify([1, "local/sessions/a"]));
    expect(readTabs()).toEqual([]);
    expect(readDismissed()).toEqual(new Set(["local/sessions/a"]));
  });
});
