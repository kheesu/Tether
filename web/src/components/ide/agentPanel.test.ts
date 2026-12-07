import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";

import { SessionSchema, type Session } from "@tether/proto/node/v1/session";

import { agents, claude, codex } from "~/lib/__fixtures__/agents";

import { newChatChoice, workspaceSessions } from "./agentPanel";

function session(id: string, updated: number, more: MessageInitShape<typeof SessionSchema> = {}): Session {
  return create(SessionSchema, { name: `sessions/${id}`, workspace: "workspaces/w", agent: "claude", updateTime: timestampFromMs(updated), ...more });
}

describe("workspaceSessions", () => {
  it("lists the workspace's own conversations, most recently active first", () => {
    const list = [
      session("old", 1),
      session("new", 3),
      session("other", 4, { workspace: "workspaces/x" }),
      session("archived", 5, { archiveTime: timestampFromMs(5) }),
      session("child", 6, { parent: { session: "sessions/new" } }),
      session("mid", 2),
    ];
    expect(workspaceSessions(list, "workspaces/w").map((s) => s.name)).toEqual(["sessions/new", "sessions/mid", "sessions/old"]);
  });
});

describe("newChatChoice", () => {
  const prefs = { agent: "claude", model: "default", mode: "acceptEdits", plan: false, options: {} };

  it("starts with whom the workspace's latest conversation that is no discussion talks to", () => {
    const sessions = [
      session("room", 3, { agent: "discussion" }),
      session("codex", 2, { agent: "codex", model: "gpt-5.5", mode: "auto", plan: true, options: { serviceTier: "priority" } }),
      session("claude", 1),
    ];
    expect(newChatChoice(sessions, prefs, agents)).toEqual({ agent: "codex", model: "gpt-5.5", mode: "auto", plan: true, options: { serviceTier: "priority" } });
  });

  it("starts with the node's new-session choices in a workspace without conversations", () => {
    expect(newChatChoice([], prefs, agents)).toEqual(prefs);
    expect(newChatChoice([], undefined, [codex, claude])?.agent).toBe("codex");
  });

  it("starts with the first usable agent when the latest one is gone", () => {
    expect(newChatChoice([session("gone", 1, { agent: "copilot" })], prefs, agents)?.agent).toBe("claude");
  });
});
