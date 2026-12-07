import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { Workspace } from "@tether/proto/node/v1/workspace";

import {
  ancestors,
  baseName,
  charPositions,
  dirName,
  fileTarget,
  filesView,
  holdExternal,
  isRelativeRef,
  joinPath,
  listingKey,
  nextReviewFile,
  rawUrl,
  relativePath,
  takeExternal,
  useFilesView,
} from "./files";
import { isExternalPath, parentDir, slashPath } from "~/lib/paths";

const listDirectory = vi.fn();
vi.mock("~/rpc/client", () => ({ nodeApi: () => ({ files: { listDirectory } }) }));

const workspace = { name: "workspaces/w1", path: "/home/me/proj" } as Workspace;

describe("files outside the workspace", () => {
  it("are absolute or under the home directory", () => {
    expect(isExternalPath("/tmp/report.md")).toBe(true);
    expect(isExternalPath("~/.gemini/antigravity-cli/brain/b1/plan.md")).toBe(true);
    expect(isExternalPath("docs/a.md")).toBe(false);
    expect(isExternalPath("~notes.md")).toBe(false);
    expect(relativePath(workspace, "~/.claude/plans/p.md")).toBeNull();
  });

  it("open from the workspace, its worktree, or read-only outside both", () => {
    const worktree = "/home/me/proj.worktrees/fix";
    expect(fileTarget(workspace, "", "web/x.ts")).toEqual({ kind: "workspace", path: "web/x.ts" });
    expect(fileTarget(workspace, "", "/home/me/proj/web/x.ts")).toEqual({ kind: "workspace", path: "web/x.ts" });
    expect(fileTarget(workspace, "", "/tmp/out.md")).toEqual({ kind: "external", path: "/tmp/out.md" });
    expect(fileTarget(workspace, "", "~/.claude/plans/p.md")).toEqual({ kind: "external", path: "~/.claude/plans/p.md" });
    // A session in a worktree names its files relative to the worktree.
    expect(fileTarget(workspace, worktree, "./web/x.ts")).toEqual({ kind: "external", path: `${worktree}/web/x.ts` });
    expect(fileTarget(workspace, worktree, `${worktree}/web/x.ts`)).toEqual({ kind: "external", path: `${worktree}/web/x.ts` });
    expect(fileTarget(workspace, worktree, "/home/me/proj/README.md")).toEqual({ kind: "workspace", path: "README.md" });
  });

  it("resolve images relative to the Markdown file naming them", () => {
    expect(joinPath("docs", "./shot.png")).toBe("docs/shot.png");
    expect(joinPath("docs/guide", "../img/a.png")).toBe("docs/img/a.png");
    expect(joinPath("", "a.png")).toBe("a.png");
    expect(joinPath("/home/me/.gemini/brain/b1", "media/x.png")).toBe("/home/me/.gemini/brain/b1/media/x.png");
    expect(joinPath("~/.claude/plans", "../shots/a.png")).toBe("~/.claude/shots/a.png");
    expect(isRelativeRef("./a.png")).toBe(true);
    expect(isRelativeRef("https://x/a.png")).toBe(false);
    expect(isRelativeRef("data:image/png;base64,AA")).toBe(false);
    expect(isRelativeRef("/tmp/a.png")).toBe(false);
  });

  it("are read once for the tab that opens them", () => {
    const file = { $typeName: "tether.node.v1.ReadExternalFileResponse", mimeType: "text/markdown", text: "# hi", binary: false } as never;
    holdExternal("n1", "/tmp/a.md", file);
    expect(takeExternal("n1", "/tmp/a.md")).toBe(file);
    expect(takeExternal("n1", "/tmp/a.md")).toBeUndefined();
  });
});

describe("paths", () => {
  it("splits relative paths", () => {
    expect(baseName("docs/images/a.png")).toBe("a.png");
    expect(dirName("docs/images/a.png")).toBe("docs/images");
    expect(dirName("a.png")).toBe("");
    expect(ancestors("docs/images/a.png")).toEqual(["docs", "docs/images"]);
    expect(ancestors("a.png")).toEqual([]);
  });

  it("makes an agent's path relative to the workspace", () => {
    expect(relativePath(workspace, "/home/me/proj/web/x.ts")).toBe("web/x.ts");
    expect(relativePath(workspace, "./web/x.ts")).toBe("web/x.ts");
    expect(relativePath(workspace, "web/x.ts")).toBe("web/x.ts");
    expect(relativePath(workspace, "/home/me/proj")).toBe("");
    expect(relativePath(workspace, "/home/me/project/x.ts")).toBeNull();
    expect(relativePath(workspace, "/etc/passwd")).toBeNull();
  });

  it("takes no path climbing out of the workspace for one inside it", () => {
    expect(relativePath(workspace, "../other/x.ts")).toBeNull();
    expect(relativePath(workspace, "web/../../x.ts")).toBeNull();
    expect(relativePath(workspace, "/home/me/proj/../secret.txt")).toBeNull();
    expect(relativePath(workspace, "web/../docs/./a.md")).toBe("docs/a.md");
    expect(relativePath(workspace, "/home/me/proj/web/../a.md")).toBe("a.md");
    // Such a path opens read-only from where it leads.
    expect(fileTarget(workspace, "", "../other/x.ts")).toEqual({ kind: "external", path: "/home/me/other/x.ts" });
    expect(fileTarget(workspace, "/home/me/proj.worktrees/fix", "../y.ts")).toEqual({ kind: "external", path: "/home/me/proj.worktrees/y.ts" });
  });

  it("builds /raw URLs", () => {
    expect(rawUrl("n1", "workspaces/w1", "docs/a b.png")).toBe("/nodes/n1/raw?workspace=workspaces%2Fw1&path=docs%2Fa%20b.png");
    expect(rawUrl("n1", "workspaces/w1", "a", { download: true })).toBe("/nodes/n1/raw?workspace=workspaces%2Fw1&path=a&download=1");
  });

  it("turns UTF-8 byte offsets into character indexes", () => {
    expect(charPositions("src/main.go", [4, 5])).toEqual([4, 5]);
    // "文" is 3 bytes, "😀" 4 bytes and one character.
    expect(charPositions("文档/😀a.md", [0, 3, 7, 11])).toEqual([0, 1, 3, 4]);
  });
});

describe("filesView", () => {
  const key = "n1/workspaces/w1";

  beforeEach(() => {
    useFilesView.setState({ listings: {}, expanded: {}, cursor: {}, version: {} });
    listDirectory.mockReset();
  });

  it("lists a directory once per refresh", async () => {
    listDirectory.mockResolvedValue({ entries: [{ path: "a" }], truncated: false });
    await Promise.all([filesView.load("n1", key, "workspaces/w1", ""), filesView.load("n1", key, "workspaces/w1", "")]);
    await filesView.load("n1", key, "workspaces/w1", "");
    expect(listDirectory).toHaveBeenCalledTimes(1);
    expect(listDirectory).toHaveBeenCalledWith({ workspace: "workspaces/w1", path: "" });
    expect(useFilesView.getState().listings[listingKey(key, "")]).toEqual({ entries: [{ path: "a" }], truncated: false, version: 0 });

    filesView.refresh(key);
    await filesView.load("n1", key, "workspaces/w1", "");
    expect(listDirectory).toHaveBeenCalledTimes(2);
    expect(useFilesView.getState().listings[listingKey(key, "")]!.version).toBe(1);
  });

  it("keeps a later refresh's listing when an earlier one answers after it", async () => {
    let answerOld!: (v: unknown) => void;
    listDirectory.mockReturnValueOnce(new Promise((r) => (answerOld = r)));
    const old = filesView.load("n1", key, "workspaces/w1", "");
    filesView.refresh(key);
    listDirectory.mockResolvedValueOnce({ entries: [{ path: "new" }], truncated: false });
    await filesView.load("n1", key, "workspaces/w1", "");
    answerOld({ entries: [{ path: "old" }], truncated: false });
    await old;
    expect(useFilesView.getState().listings[listingKey(key, "")]).toEqual({ entries: [{ path: "new" }], truncated: false, version: 1 });
  });

  it("closes a directory that is gone", async () => {
    filesView.reveal(key, "a/b/c.txt");
    listDirectory.mockRejectedValue(new ConnectError("gone", Code.NotFound));
    await filesView.load("n1", key, "workspaces/w1", "a");
    expect(useFilesView.getState().expanded[key]).toEqual([]);
  });

  it("reveals a path by opening what holds it", () => {
    filesView.reveal(key, "a/b/c.txt");
    expect(useFilesView.getState().expanded[key]).toEqual(["a", "a/b"]);
    expect(useFilesView.getState().cursor[key]).toBe("a/b/c.txt");
    filesView.reveal(key, "d", true);
    expect(useFilesView.getState().expanded[key]).toEqual(["a", "a/b", "d"]);
    filesView.toggle(key, "a");
    expect(useFilesView.getState().expanded[key]).toEqual(["d"]);
    filesView.collapseAll(key);
    expect(useFilesView.getState().expanded[key]).toEqual([]);
  });
});

describe("filesView.expire", () => {
  it("lists a workspace's folders again but keeps them meanwhile", async () => {
    useFilesView.setState({ listings: {}, expanded: {}, cursor: {}, version: {} });
    listDirectory.mockReset().mockResolvedValue({ entries: [], truncated: false });
    await filesView.load("n1", "n1/workspaces/w1", "workspaces/w1", "");
    await filesView.load("n2", "n2/workspaces/w1", "workspaces/w1", "");
    filesView.expire("n1/workspaces/w1");
    const { listings } = useFilesView.getState();
    expect(listings["n1/workspaces/w1:"]!.version).toBe(-1);
    expect(listings["n2/workspaces/w1:"]!.version).toBe(0);
    await filesView.load("n1", "n1/workspaces/w1", "workspaces/w1", "");
    expect(listDirectory).toHaveBeenCalledTimes(3);
  });
});

describe("Windows paths", () => {
  const ws = { name: "workspaces/w", path: "C:/Users/me/app" } as Workspace;

  it("are absolute with a drive", () => {
    expect(isExternalPath("C:/Users/me/a.go")).toBe(true);
    expect(isExternalPath("src/a.go")).toBe(false);
  });

  it("are written as the node writes them", () => {
    expect(slashPath("c:\\Users\\me\\a.go")).toBe("C:/Users/me/a.go");
    expect(slashPath("C:/Users/me/a.go")).toBe("C:/Users/me/a.go");
    expect(slashPath("/home/me/a\\b")).toBe("/home/me/a\\b");
  });

  it("open in the workspace however the agent wrote them", () => {
    expect(fileTarget(ws, "", "C:\\Users\\me\\app\\src\\a.go")).toEqual({ kind: "workspace", path: "src/a.go" });
    expect(fileTarget(ws, "", "D:\\notes.md")).toEqual({ kind: "external", path: "D:/notes.md" });
  });

  it("have a drive's root as the parent of its folders", () => {
    expect(parentDir("C:/Users")).toBe("C:/");
    expect(parentDir("C:/Users/me")).toBe("C:/Users");
    expect(parentDir("/srv")).toBe("/");
  });
});

describe("nextReviewFile", () => {
  it("picks the next pending review file in list order and wraps around", () => {
    expect(nextReviewFile([], "a.ts")).toBeUndefined();
    expect(nextReviewFile(["a.ts"], "a.ts")).toBeUndefined();
    expect(nextReviewFile(["a.ts", "b.ts", "c.ts"], "a.ts")).toBe("b.ts");
    expect(nextReviewFile(["a.ts", "b.ts", "c.ts"], "b.ts")).toBe("c.ts");
    expect(nextReviewFile(["a.ts", "b.ts", "c.ts"], "c.ts")).toBe("a.ts");
    expect(nextReviewFile(["a.ts", "b.ts"], "other.ts")).toBe("a.ts");
  });
});
