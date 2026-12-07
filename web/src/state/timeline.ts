import type { Timestamp } from "@bufbuild/protobuf/wkt";

import type { ItemDelta, ItemsChanged } from "@tether/proto/node/v1/event";
import type { Item } from "@tether/proto/node/v1/item";
import type { Session } from "@tether/proto/node/v1/session";

import type { SessionTimeline } from "./store";

/** The outcome of applying a timeline event: the next timeline, or what to do instead. */
export type TimelineStep = { timeline: SessionTimeline } | "stale" | "gap";

/**
 * Applies an event that moves a timeline to ev.rev. Events at or below the
 * timeline's rev are already reflected ("stale"); events beyond rev+1 mean
 * some were missed and the timeline must be reloaded ("gap"). Of a timeline
 * without its earlier turns, an item it lacks that was created before its
 * first item is one of those turns and stays out.
 */
export function applyItems(timeline: SessionTimeline, ev: ItemsChanged): TimelineStep {
  const order = position(timeline, ev.rev);
  if (order !== "next") return order;
  const removed = new Set(ev.remove);
  const items = timeline.items.filter((it) => !removed.has(it.id));
  for (const it of ev.upsert) {
    const i = items.findIndex((existing) => existing.id === it.id);
    if (i !== -1) items[i] = it;
    else if (!(timeline.earlier > 0 && compareTime(it.createTime, items[0]?.createTime) < 0)) items.push(it);
  }
  return { timeline: { ...timeline, rev: ev.rev, items } };
}

export function applyDelta(timeline: SessionTimeline, ev: ItemDelta): TimelineStep {
  const order = position(timeline, ev.rev);
  if (order !== "next") return order;
  const items = timeline.items.map((it) => (it.id === ev.item ? appendText(it, ev.text) : it));
  return { timeline: { ...timeline, rev: ev.rev, items } };
}

function position(timeline: SessionTimeline, rev: bigint): "next" | "stale" | "gap" {
  if (rev <= timeline.rev) return "stale";
  return rev === timeline.rev + 1n ? "next" : "gap";
}

/** Streams text into the field each item type designates for deltas. */
function appendText(it: Item, text: string): Item {
  const body = it.body;
  switch (body.case) {
    case "text":
      return { ...it, body: { case: "text", value: { ...body.value, text: body.value.text + text } } };
    case "reasoning":
      return { ...it, body: { case: "reasoning", value: { ...body.value, text: body.value.text + text } } };
    case "tool":
      return { ...it, body: { case: "tool", value: { ...body.value, output: body.value.output + text } } };
    default:
      return it;
  }
}

/** Sessions are replaced whole; an older copy than the one held is ignored. */
export function newerSession(held: Session | undefined, incoming: Session): boolean {
  return held === undefined || compareTime(incoming.updateTime, held.updateTime) >= 0;
}

function compareTime(a: Timestamp | undefined, b: Timestamp | undefined): number {
  const as = a?.seconds ?? 0n;
  const bs = b?.seconds ?? 0n;
  if (as !== bs) return as < bs ? -1 : 1;
  return (a?.nanos ?? 0) - (b?.nanos ?? 0);
}
