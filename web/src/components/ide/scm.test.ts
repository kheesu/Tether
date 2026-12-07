import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { GitChange, GitFileSchema, type GitFile } from "@tether/proto/node/v1/git";

import { scmBadge, splitScmFiles, type ScmChange } from "./scm";

function gitFile(path: string, more: MessageInitShape<typeof GitFileSchema> = {}): GitFile {
  return create(GitFileSchema, { path, ...more });
}

describe("splitScmFiles", () => {
  it("splits GitFile entries by staged and unstaged, placing dual-changed files in both groups", () => {
    const files = [
      gitFile("staged-only.ts", { staged: GitChange.ADDED }),
      gitFile("unstaged-only.ts", { unstaged: GitChange.MODIFIED }),
      gitFile("untracked.md", { unstaged: GitChange.UNTRACKED }),
      gitFile("both.go", { staged: GitChange.MODIFIED, unstaged: GitChange.DELETED }),
      gitFile("renamed.ts", { fromPath: "old.ts", staged: GitChange.RENAMED, unstaged: GitChange.MODIFIED }),
      gitFile("clean.txt"),
    ];

    const { staged, unstaged } = splitScmFiles(files);
    expect(staged.map((e) => [e.file.path, e.change])).toEqual([
      ["staged-only.ts", GitChange.ADDED],
      ["both.go", GitChange.MODIFIED],
      ["renamed.ts", GitChange.RENAMED],
    ]);
    expect(unstaged.map((e) => [e.file.path, e.change])).toEqual([
      ["unstaged-only.ts", GitChange.MODIFIED],
      ["untracked.md", GitChange.UNTRACKED],
      ["both.go", GitChange.DELETED],
      ["renamed.ts", GitChange.MODIFIED],
    ]);
  });

  it("returns empty groups for an empty list", () => {
    expect(splitScmFiles([])).toEqual({ staged: [], unstaged: [] });
  });
});

describe("scmBadge", () => {
  it("maps every GitChange value to its single-letter status badge", () => {
    const cases: [ScmChange, string][] = [
      [GitChange.MODIFIED, "M"],
      [GitChange.ADDED, "A"],
      [GitChange.DELETED, "D"],
      [GitChange.RENAMED, "R"],
      [GitChange.COPIED, "C"],
      [GitChange.TYPE_CHANGED, "T"],
      [GitChange.UNTRACKED, "U"],
      [GitChange.CONFLICTED, "!"],
    ];
    for (const [change, letter] of cases) {
      const badge = scmBadge(change);
      expect(badge.letter).toBe(letter);
      expect(badge.label).not.toBe("");
      expect(badge.color).not.toBe("");
    }
  });
});
