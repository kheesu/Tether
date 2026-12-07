import { describe, expect, it } from "vitest";

import type { DirectoryEntry } from "@tether/proto/node/v1/workspace";

import {
  NO_HISTORY,
  browserKey,
  entryToward,
  rankDirectories,
  typeAhead,
  visit,
  type KeyPlace,
  type KeyPress,
} from "./workspaceBrowser";

const dir = (path: string): DirectoryEntry =>
  ({ name: path.slice(path.replace(/\/$/, "").lastIndexOf("/") + 1).replace(/\/$/, ""), directory: true, gitRepository: false, path }) as DirectoryEntry;

describe("visit", () => {
  it("adds each new path and drops the ones ahead", () => {
    let h = visit(NO_HISTORY, "/home/me");
    h = visit(h, "/home/me/a");
    h = visit(h, "/home/me/a/b");
    expect(h).toEqual({ paths: ["/home/me", "/home/me/a", "/home/me/a/b"], at: 2 });
    // Back twice, then somewhere else: the paths ahead are gone.
    h = visit({ ...h, at: 0 }, "/srv");
    expect(h).toEqual({ paths: ["/home/me", "/srv"], at: 1 });
  });

  it("does not add the path it is at again", () => {
    const h = visit(NO_HISTORY, "/home/me");
    expect(visit(h, "/home/me")).toBe(h);
  });
});

describe("entryToward", () => {
  const entries = [dir("/home/me/a"), dir("/home/me/apps"), { ...dir("/home/me/notes.txt"), directory: false }];

  it("finds the entry leading to the directory browsed before", () => {
    expect(entryToward(entries, "/home/me/apps")?.path).toBe("/home/me/apps");
    expect(entryToward(entries, "/home/me/apps/web/src")?.path).toBe("/home/me/apps");
  });

  it("finds none after going down or sideways", () => {
    expect(entryToward(entries, "/home/me")).toBeUndefined();
    expect(entryToward(entries, "/home/you/apps")).toBeUndefined();
  });

  it("finds the drive above the drive's root on Windows", () => {
    expect(entryToward([dir("C:/"), dir("D:/")], "C:/")?.path).toBe("C:/");
    expect(entryToward([dir("C:/"), dir("D:/")], "D:/work")?.path).toBe("D:/");
  });
});

describe("rankDirectories", () => {
  const names = (ranked: ReturnType<typeof rankDirectories>) => ranked.map((r) => r.entry.name);
  const entries = ["beta", "Alpha", "file10", "file2", "my-alpha", ".agents", "zap-a"].map((n) => dir(`/p/${n}`));

  it("lists only directories, by name ignoring case and with numbers in order", () => {
    const withFile = [...entries, { ...dir("/p/a.txt"), directory: false }];
    expect(names(rankDirectories(withFile, ""))).toEqual([".agents", "Alpha", "beta", "file2", "file10", "my-alpha", "zap-a"]);
  });

  it("puts names that start with the query first, past a leading dot too, then those with a word that does", () => {
    expect(names(rankDirectories(entries, "a"))).toEqual([".agents", "Alpha", "my-alpha", "zap-a", "beta"]);
    expect(names(rankDirectories(entries, ".a"))[0]).toBe(".agents");
    expect(names(rankDirectories([dir("/p/ideas"), dir("/p/myIdeas"), dir("/p/id")], "id"))).toEqual(["id", "ideas", "myIdeas"]);
  });

  it("marks where the prefix matched, not where fuzzy matching would", () => {
    const [alpha] = rankDirectories([dir("/p/alpha-beta")], "a");
    expect(alpha!.positions).toEqual([0]);
    const [agents] = rankDirectories([dir("/p/.agents")], "ag");
    expect(agents!.positions).toEqual([1, 2]);
    const [word] = rankDirectories([dir("/p/my-alpha")], "a");
    expect(word!.positions).toEqual([3]);
  });

  it("ranks the rest by fuzzy score and leaves out what does not match", () => {
    // "web-ui" matches at the starts of its words, "swung" in the middle; "server" has no "w".
    const ranked = rankDirectories([dir("/p/swung"), dir("/p/web-ui"), dir("/p/server")], "wu");
    expect(names(ranked)).toEqual(["web-ui", "swung"]);
  });
});

describe("typeAhead", () => {
  const names = ["alpha", "apps", "beta", "build", "Bin"];

  it("finds what is typed in quick succession", () => {
    let r = typeAhead(names, 0, null, "b", 0);
    expect(r.index).toBe(2);
    r = typeAhead(names, r.index, r.state, "u", 300);
    expect(r.index).toBe(3);
  });

  it("goes from name to name on the same letter again and again", () => {
    let r = typeAhead(names, -1, null, "b", 0);
    expect(r.index).toBe(2);
    r = typeAhead(names, r.index, r.state, "b", 100);
    expect(r.index).toBe(3);
    r = typeAhead(names, r.index, r.state, "B", 200);
    expect(r.index).toBe(4);
    r = typeAhead(names, r.index, r.state, "b", 300);
    expect(r.index).toBe(2);
  });

  it("starts afresh after a pause", () => {
    const first = typeAhead(names, 0, null, "b", 0);
    const r = typeAhead(names, first.index, first.state, "a", 5000);
    expect(r.state.typed).toBe("a");
    expect(r.index).toBe(0);
  });

  it("keeps the highlight when nothing matches", () => {
    expect(typeAhead(names, 3, null, "z", 0).index).toBe(3);
  });
});

describe("browserKey", () => {
  const press = (key: string, mods: Partial<KeyPress> = {}): KeyPress => ({ key, ctrlKey: false, metaKey: false, altKey: false, ...mods });
  const act = (key: string, place: KeyPlace, query = "", mods: Partial<KeyPress> = {}, mac = false) => browserKey(press(key, mods), place, query, mac);

  it("goes up and down from the list", () => {
    for (const key of ["\\", "ArrowLeft", "Backspace"]) expect(act(key, "list")).toBe("up");
    for (const key of ["/", "ArrowRight", "Enter"]) expect(act(key, "list")).toBe("enter");
    expect(act("ArrowDown", "list")).toBe("next");
    expect(act("Home", "list")).toBe("first");
    expect(act("g", "list")).toBe("type");
    expect(act("é", "list")).toBe("type");
    expect(act(" ", "list")).toBeNull();
    expect(act("Escape", "list")).toBeNull();
  });

  it("leaves Enter to a focused button", () => {
    expect(act("Enter", "button")).toBeNull();
    expect(act("\\", "button")).toBe("up");
  });

  it("keeps the filter's editing keys while it has text", () => {
    expect(act("\\", "filter", "ab")).toBe("up");
    expect(act("/", "filter", "ab")).toBe("enter");
    expect(act("Enter", "filter", "ab")).toBe("enter");
    expect(act("ArrowUp", "filter", "ab")).toBe("previous");
    expect(act("ArrowLeft", "filter", "ab")).toBeNull();
    expect(act("ArrowLeft", "filter")).toBe("up");
    expect(act("ArrowRight", "filter")).toBe("enter");
    expect(act("Backspace", "filter")).toBeNull();
    expect(act("g", "filter")).toBeNull();
    expect(act("Escape", "filter", "ab")).toBe("clear");
    expect(act("Escape", "filter")).toBeNull();
  });

  it("leaves other text boxes alone but for mod+Enter and mod+L", () => {
    for (const key of ["\\", "/", "ArrowLeft", "Enter", "Escape", "a"]) expect(act(key, "text")).toBeNull();
    expect(act("Enter", "text", "", { ctrlKey: true })).toBe("use");
    expect(act("Enter", "text", "", { metaKey: true }, true)).toBe("use");
    expect(act("L", "list", "", { ctrlKey: true })).toBe("edit");
  });

  it("takes mod as ⌘ on a Mac and Ctrl elsewhere", () => {
    expect(act("Enter", "list", "", { ctrlKey: true }, true)).toBeNull();
    expect(act("l", "list", "", { metaKey: true }, false)).toBeNull();
  });

  it("takes AltGr's characters but no other shortcut", () => {
    expect(act("\\", "list", "", { ctrlKey: true, altKey: true })).toBe("up");
    expect(act("\\", "list", "", { ctrlKey: true })).toBeNull();
    expect(act("/", "list", "", { metaKey: true }, true)).toBeNull();
  });
});
