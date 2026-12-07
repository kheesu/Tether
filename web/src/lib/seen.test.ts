import { create } from "@bufbuild/protobuf";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { SessionSchema, SessionState } from "@tether/proto/node/v1/session";

import { isUnseenCompletion, markManySeen, markSeen } from "./seen";

beforeEach(() => {
  const held = new Map<string, string>();
  vi.stubGlobal("window", {
    localStorage: {
      getItem: (k: string) => held.get(k) ?? null,
      setItem: (k: string, v: string) => void held.set(k, v),
    },
  });
});

const session = (state: SessionState, rev: bigint) => create(SessionSchema, { name: "sessions/s1", state, rev });

describe("isUnseenCompletion", () => {
  it("ignores sessions this device never opened", () => {
    expect(isUnseenCompletion("n1", session(SessionState.IDLE, 9n))).toBe(false);
  });

  it("flags an idle session that moved on since it was seen", () => {
    markSeen("n1", "sessions/s1", 3n);
    expect(isUnseenCompletion("n1", session(SessionState.IDLE, 9n))).toBe(true);
    expect(isUnseenCompletion("n1", session(SessionState.RUNNING, 9n))).toBe(false);
    expect(isUnseenCompletion("n2", session(SessionState.IDLE, 9n))).toBe(false);
    markSeen("n1", "sessions/s1", 9n);
    expect(isUnseenCompletion("n1", session(SessionState.IDLE, 9n))).toBe(false);
  });

  it("marks multiple unseen completions seen in one batch", () => {
    const s1 = create(SessionSchema, { name: "sessions/s1", state: SessionState.IDLE, rev: 5n });
    const s2 = create(SessionSchema, { name: "sessions/s2", state: SessionState.IDLE, rev: 8n });
    markSeen("n1", "sessions/s1", 2n);
    markSeen("n2", "sessions/s2", 3n);
    expect(isUnseenCompletion("n1", s1)).toBe(true);
    expect(isUnseenCompletion("n2", s2)).toBe(true);

    markManySeen([
      { nodeId: "n1", sessionName: "sessions/s1", rev: 5n },
      { nodeId: "n2", sessionName: "sessions/s2", rev: 8n },
    ]);
    expect(isUnseenCompletion("n1", s1)).toBe(false);
    expect(isUnseenCompletion("n2", s2)).toBe(false);
  });
});
