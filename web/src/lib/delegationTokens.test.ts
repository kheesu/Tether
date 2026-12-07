import { describe, expect, it } from "vitest";

import { extractDelegationTokens, parseDelegationSegments, removeDelegationToken } from "./delegationTokens";

describe("delegationTokens", () => {
  it("parses delegate and session chips alongside plain text", () => {
    const text =
      "请让 [#Codex · Mac](tether-delegate://mac/codex?ws=workspaces/1) 参考 [@排查日志](tether-session://n1/sessions/s9) 修复";
    const segs = parseDelegationSegments(text);
    expect(segs).toHaveLength(5);
    expect(segs[0]).toEqual({ kind: "text", text: "请让 " });
    expect(segs[1]).toMatchObject({
      kind: "delegate",
      label: "Codex · Mac",
      nodeId: "mac",
      agentId: "codex",
      workspace: "workspaces/1",
    });
    expect(segs[2]).toEqual({ kind: "text", text: " 参考 " });
    expect(segs[3]).toMatchObject({
      kind: "session",
      label: "排查日志",
      nodeId: "n1",
      sessionName: "sessions/s9",
    });
    expect(segs[4]).toEqual({ kind: "text", text: " 修复" });
  });

  it("extracts tokens and removes a chosen token cleanly", () => {
    const text = "[#Claude Code](tether-delegate://local-self/claude) 检查测试";
    const tokens = extractDelegationTokens(text);
    expect(tokens).toHaveLength(1);
    expect(removeDelegationToken(text, tokens[0]!)).toBe("检查测试");
  });
});
