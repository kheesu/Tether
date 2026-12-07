import { create } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SessionSchema } from "@tether/proto/node/v1/session";

import { archiveUndo, UNDO_MS, useArchiveUndo } from "./archiveUndo";

const session = (name: string) => create(SessionSchema, { name: `sessions/${name}`, title: name });
const pending = () => useArchiveUndo.getState().pending;

describe("archiveUndo", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => {
    archiveUndo.take();
    vi.useRealTimers();
  });

  it("offers the undo for UNDO_MS", () => {
    archiveUndo.offer("local", session("a"));
    expect(pending()).toMatchObject({ nodeId: "local", session: { title: "a" } });
    vi.advanceTimersByTime(UNDO_MS - 1);
    expect(pending()).not.toBeNull();
    vi.advanceTimersByTime(1);
    expect(pending()).toBeNull();
  });

  it("replaces an older offer, whose timer then leaves the newer one be", () => {
    archiveUndo.offer("local", session("a"));
    vi.advanceTimersByTime(UNDO_MS - 500);
    archiveUndo.offer("local", session("b"));
    vi.advanceTimersByTime(500);
    expect(pending()?.session.title).toBe("b");
    vi.advanceTimersByTime(UNDO_MS - 500);
    expect(pending()).toBeNull();
  });

  it("is taken once", () => {
    archiveUndo.offer("local", session("a"));
    expect(archiveUndo.take()?.session.title).toBe("a");
    expect(pending()).toBeNull();
    expect(archiveUndo.take()).toBeNull();
  });

  it("says whether a footer is on screen to show it", () => {
    expect(archiveUndo.offer("local", session("a"))).toBe(false);
    const hide = archiveUndo.show();
    expect(archiveUndo.offer("local", session("b"))).toBe(true);
    hide();
    expect(archiveUndo.offer("local", session("c"))).toBe(false);
  });
});
