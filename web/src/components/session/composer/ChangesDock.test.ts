import { create } from "@bufbuild/protobuf";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { FileChangeKind, ItemSchema, type Item } from "@tether/proto/node/v1/item";
import { ReviewAvailability, ReviewFileSchema, ReviewSchema } from "@tether/proto/node/v1/review";
import { FileChangeTotalsSchema } from "@tether/proto/node/v1/session";

import type { ReviewEntry } from "~/state/review";

import { ChangesDock, sessionChangedFiles, summarizeSessionChanges } from "./ChangesDock";

let currentReview: ReviewEntry | undefined;

vi.mock("~/rpc/client", () => ({ nodeApi: () => ({ review: {} }) }));
vi.mock("~/lib/fileIcon", () => ({ fileIcon: () => () => null }));
vi.mock("~/state/review", () => ({ useReview: () => currentReview }));

const edit = (path: string, unifiedDiff: string) =>
  create(ItemSchema, { id: path, body: { case: "tool", value: { detail: { case: "fileChanges", value: { changes: [{ path, unifiedDiff }] } } } } });

describe("sessionChangedFiles", () => {
  it("lists each file once, the one changed last first, with the counts of all its loaded changes", () => {
    const items = [edit("a.go", "+x\n+y\n"), edit("src/b.ts", "-z\n"), edit("a.go", "-w\n")];
    expect(sessionChangedFiles(items)).toEqual([
      { path: "a.go", adds: 2, dels: 1 },
      { path: "src/b.ts", adds: 0, dels: 1 },
    ]);
  });

  it("puts the files changed only in the earlier turns last, latest first, without counts", () => {
    const earlier = create(FileChangeTotalsSchema, { paths: ["old.go", "a.go", "older.md"], additions: 9, deletions: 9 });
    expect(sessionChangedFiles([edit("a.go", "+x\n")], earlier)).toEqual([
      { path: "a.go", adds: 1, dels: 0 },
      { path: "older.md", adds: 0, dels: 0 },
      { path: "old.go", adds: 0, dels: 0 },
    ]);
    expect(sessionChangedFiles(undefined)).toEqual([]);
  });
});

describe("summarizeSessionChanges", () => {
  it("adds the changes of the earlier turns not loaded to the items'", () => {
    const earlier = create(FileChangeTotalsSchema, { paths: ["a.go", "b.go"], additions: 3, deletions: 1 });
    expect(summarizeSessionChanges([edit("a.go", "+x\n"), edit("c.go", "-y\n")], earlier)).toEqual({ files: 3, adds: 4, dels: 2, latestFile: "c.go" });
    expect(summarizeSessionChanges([], earlier)).toEqual({ files: 2, adds: 3, dels: 1, latestFile: "b.go" });
  });
});

describe("ChangesDock", () => {
  const renderDock = (items?: Item[]) =>
    renderToStaticMarkup(
      createElement(ChangesDock, {
        nodeId: "n1",
        workspace: "workspaces/w1",
        items,
        earlier: undefined,
        running: false,
        onOpenDiff: () => undefined,
        onReview: () => undefined,
      }),
    );

  beforeEach(() => {
    currentReview = undefined;
  });

  it("shows the review summary bar when workspace files await review", () => {
    const review = create(ReviewSchema, {
      workspace: "workspaces/w1",
      rev: 2n,
      availability: ReviewAvailability.AVAILABLE,
      files: [
        create(ReviewFileSchema, { path: "src/a.ts", kind: FileChangeKind.UPDATE, added: 100, removed: 40 }),
        create(ReviewFileSchema, { path: "src/b.ts", kind: FileChangeKind.ADD, added: 20, removed: 5 }),
      ],
    });
    currentReview = { rev: 2n, files: 2, added: 120, removed: 45, review };

    const html = renderDock([edit("src/a.ts", "+x\n")]);
    expect(html).toContain("2 个文件待审阅");
    expect(html).toContain("+120");
    expect(html).toContain("−45");
    expect(html).toContain("查看");
    expect(html).toContain("全部拒绝");
    expect(html).toContain("全部接受");
    expect(html).not.toContain("个文件变更");
  });

  it("keeps the existing session changes bar when no files await review", () => {
    const review = create(ReviewSchema, { workspace: "workspaces/w1", rev: 1n, availability: ReviewAvailability.AVAILABLE, files: [] });
    currentReview = { rev: 1n, files: 0, added: 0, removed: 0, review };

    const html = renderDock([edit("a.go", "+x\n-y\n")]);
    expect(html).toContain("1 个文件变更");
    expect(html).not.toContain("待审阅");
    expect(renderDock([])).toBe("");
  });

  it("hides the summary bar when review availability is TOO_LARGE", () => {
    const review = create(ReviewSchema, { workspace: "workspaces/w1", rev: 1n, availability: ReviewAvailability.TOO_LARGE, files: [] });
    currentReview = { rev: 1n, files: 0, added: 0, removed: 0, review };

    expect(renderDock([edit("a.go", "+x\n")])).toBe("");
  });
});
