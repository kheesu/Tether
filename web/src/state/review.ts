// What awaits review in each workspace, by wsKey (docs/ide.md §4). The
// ReviewChanged events carry the counts; the list of files is fetched for the
// workspaces a pane shows, when it starts showing one and whenever the review
// changes.

import { useEffect } from "react";
import { create } from "zustand";

import type { ReviewChanged } from "@trizano/proto/node/v1/event";
import type { Review } from "@trizano/proto/node/v1/review";

import { nodeApi } from "~/rpc/client";
import { wsKey } from "~/state/panes";
import { onAppStoreReset, storeEpoch } from "~/state/store";
import { attempt } from "~/state/toast";
import { tr } from "~/lib/i18n";

export interface ReviewEntry {
  rev: bigint;
  files: number;
  added: number;
  removed: number;
  /** The files, for a workspace a pane shows. */
  review?: Review;
}

export const useReviewStore = create<{ byWs: Record<string, ReviewEntry> }>(() => ({ byWs: {} }));

/** By wsKey: the workspaces panes show, and how many panes show each. */
const watched = new Map<string, { nodeId: string; workspace: string; count: number }>();

function drop(keep: (key: string) => boolean) {
  useReviewStore.setState((s) => ({ byWs: Object.fromEntries(Object.entries(s.byWs).filter(([k]) => keep(k))) }));
}

function putReview(nodeId: string, workspace: string, review: Review) {
  const key = wsKey(nodeId, workspace);
  const held = useReviewStore.getState().byWs[key]?.review;
  if (held && held.rev > review.rev) return;
  const sum = (f: (x: Review["files"][number]) => number) => review.files.reduce((n, x) => n + f(x), 0);
  useReviewStore.setState((s) => ({
    byWs: { ...s.byWs, [key]: { rev: review.rev, files: review.files.length, added: sum((x) => x.added), removed: sum((x) => x.removed), review } },
  }));
}

/** Fetches a workspace's files; an answer older than what the store holds, or for a device signed out since, is dropped. */
async function loadReview(nodeId: string, workspace: string) {
  const epoch = storeEpoch();
  const review = (await nodeApi(nodeId).review.getReview({ workspace })).review!;
  if (epoch !== storeEpoch()) return;
  putReview(nodeId, workspace, review);
}

/** Paths currently awaiting review in workspace; reuses the store when up to date, otherwise fetches once. */
// Asks the node every time: it recomputes the review on request, so a file changed on disk outside a turn counts too.
export async function pendingReviewPaths(nodeId: string, workspace: string): Promise<Set<string>> {
  const { review } = await nodeApi(nodeId).review.getReview({ workspace });
  putReview(nodeId, workspace, review!);
  return new Set(review!.files.map((f) => f.path));
}

/** Accepts touched workspace paths that were not already awaiting review before the operation. */
export async function acceptUnreviewedPaths(
  nodeId: string,
  workspace: string,
  pendingBefore: ReadonlySet<string>,
  touchedPaths: readonly string[],
): Promise<void> {
  const paths = [...new Set(touchedPaths.filter((p) => p !== "" && !pendingBefore.has(p)))];
  if (paths.length === 0) return;
  const { review } = await nodeApi(nodeId).review.acceptFiles({ workspace, paths });
  if (review) putReview(nodeId, workspace, review);
}

const load = (nodeId: string, workspace: string) => void attempt(tr("Couldn't load the changes to review"), () => loadReview(nodeId, workspace));

export function applyReviewChanged(nodeId: string, ev: ReviewChanged) {
  const key = wsKey(nodeId, ev.workspace);
  useReviewStore.setState((s) => ({ byWs: { ...s.byWs, [key]: { ...s.byWs[key], rev: ev.rev, files: ev.files, added: ev.added, removed: ev.removed } } }));
  if (watched.has(key)) load(nodeId, ev.workspace);
}

/** Keeps the workspace's files loaded until the returned function is called. */
export function watchReview(nodeId: string, workspace: string): () => void {
  const key = wsKey(nodeId, workspace);
  const w = watched.get(key) ?? { nodeId, workspace, count: 0 };
  watched.set(key, { ...w, count: w.count + 1 });
  if (w.count === 0) load(nodeId, workspace);
  return () => {
    const count = watched.get(key)!.count - 1;
    if (count === 0) watched.delete(key);
    else watched.set(key, { ...w, count });
  };
}

export function useReview(nodeId: string, workspace: string): ReviewEntry | undefined {
  useEffect(() => watchReview(nodeId, workspace), [nodeId, workspace]);
  return useReviewStore((s) => s.byWs[wsKey(nodeId, workspace)]);
}

const shown = (nodeId: string, workspaces: Set<string>) => [...watched.values()].filter((w) => w.nodeId === nodeId && workspaces.has(w.workspace));

/** A node that could not resume: forgets its reviews and loads those shown again. */
export async function reloadNodeReviews(nodeId: string, workspaces: Set<string>) {
  drop((k) => !k.startsWith(`${nodeId}/`));
  await Promise.all(shown(nodeId, workspaces).map((w) => attempt(tr("Couldn't load the changes to review"), () => loadReview(nodeId, w.workspace))));
}

/** A node back after a failed load: loads the shown reviews it lacks. */
export function loadMissingReviews(nodeId: string, workspaces: Set<string>) {
  const { byWs } = useReviewStore.getState();
  for (const w of shown(nodeId, workspaces)) if (!byWs[wsKey(nodeId, w.workspace)]?.review) load(nodeId, w.workspace);
}

export function forgetWorkspaceReview(nodeId: string, workspace: string) {
  const key = wsKey(nodeId, workspace);
  drop((k) => k !== key);
}

export function forgetNodeReviews(nodeId: string) {
  drop((k) => !k.startsWith(`${nodeId}/`));
}

export function resetReviews() {
  useReviewStore.setState({ byWs: {} });
}

onAppStoreReset(resetReviews);
