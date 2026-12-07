import { create } from "@bufbuild/protobuf";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { ReviewChangedSchema } from "@tether/proto/node/v1/event";
import { FileChangeKind } from "@tether/proto/node/v1/item";
import { ReviewAvailability, ReviewFileSchema, ReviewSchema, type Review } from "@tether/proto/node/v1/review";

import { wsKey } from "./panes";
import { applyReviewChanged, reloadNodeReviews, resetReviews, useReviewStore, watchReview } from "./review";

const rpc = vi.hoisted(() => ({
  reviews: new Map<string, Review>(),
  fetched: [] as string[],
}));

vi.mock("~/rpc/client", () => ({
  nodeApi: () => ({
    review: {
      getReview: async ({ workspace }: { workspace: string }) => {
        rpc.fetched.push(workspace);
        return { review: rpc.reviews.get(workspace) };
      },
    },
  }),
}));

const makeReview = (workspace: string, rev: bigint, files: { path: string; added: number; removed: number }[]): Review =>
  create(ReviewSchema, {
    workspace,
    rev,
    availability: ReviewAvailability.AVAILABLE,
    files: files.map((f) => create(ReviewFileSchema, { path: f.path, kind: FileChangeKind.UPDATE, added: f.added, removed: f.removed })),
  });

beforeEach(() => {
  resetReviews();
  rpc.reviews.clear();
  rpc.fetched = [];
});

describe("review state", () => {
  it("updates counts and rev on ReviewChanged and fetches the full review when watched", async () => {
    const ws = "workspaces/w1";
    const key = wsKey("n1", ws);

    applyReviewChanged("n1", create(ReviewChangedSchema, { workspace: ws, rev: 3n, files: 2, added: 15, removed: 4 }));
    expect(useReviewStore.getState().byWs[key]).toEqual({ rev: 3n, files: 2, added: 15, removed: 4 });
    expect(rpc.fetched).toEqual([]);

    rpc.reviews.set(ws, makeReview(ws, 4n, [{ path: "a.ts", added: 10, removed: 2 }, { path: "b.ts", added: 8, removed: 1 }]));
    const unwatch = watchReview("n1", ws);
    await vi.waitFor(() => expect(useReviewStore.getState().byWs[key]?.review?.rev).toBe(4n));
    expect(useReviewStore.getState().byWs[key]).toMatchObject({ rev: 4n, files: 2, added: 18, removed: 3 });

    rpc.reviews.set(ws, makeReview(ws, 5n, [{ path: "a.ts", added: 12, removed: 0 }]));
    applyReviewChanged("n1", create(ReviewChangedSchema, { workspace: ws, rev: 5n, files: 1, added: 12, removed: 0 }));
    expect(useReviewStore.getState().byWs[key]).toMatchObject({ rev: 5n, files: 1, added: 12, removed: 0 });
    await vi.waitFor(() => expect(useReviewStore.getState().byWs[key]?.review?.rev).toBe(5n));
    expect(useReviewStore.getState().byWs[key]!.review!.files.map((f) => f.path)).toEqual(["a.ts"]);
    unwatch();
  });

  it("replaces watched reviews on reload and drops unwatched ones", async () => {
    const watchedWs = "workspaces/w1";
    const hiddenWs = "workspaces/w2";
    rpc.reviews.set(watchedWs, makeReview(watchedWs, 1n, [{ path: "old.ts", added: 3, removed: 1 }]));
    const unwatch = watchReview("n1", watchedWs);
    await vi.waitFor(() => expect(useReviewStore.getState().byWs[wsKey("n1", watchedWs)]?.review?.rev).toBe(1n));

    applyReviewChanged("n1", create(ReviewChangedSchema, { workspace: hiddenWs, rev: 2n, files: 1, added: 5, removed: 0 }));
    expect(useReviewStore.getState().byWs[wsKey("n1", hiddenWs)]).toBeDefined();

    rpc.reviews.set(watchedWs, makeReview(watchedWs, 9n, [{ path: "new.ts", added: 20, removed: 7 }]));
    await reloadNodeReviews("n1", new Set([watchedWs, hiddenWs]));

    const state = useReviewStore.getState().byWs;
    expect(state[wsKey("n1", hiddenWs)]).toBeUndefined();
    expect(state[wsKey("n1", watchedWs)]).toMatchObject({ rev: 9n, files: 1, added: 20, removed: 7 });
    expect(state[wsKey("n1", watchedWs)]!.review!.files.map((f) => f.path)).toEqual(["new.ts"]);
    unwatch();
  });
});
