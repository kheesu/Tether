import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";

import { NodeSchema } from "@tether/proto/hub/v1/node";
import {
  DiscussionConfigSchema,
  DiscussionParticipantSchema,
  SessionSchema,
  SessionState,
  type Session,
} from "@tether/proto/node/v1/session";
import {
  AgentRateLimitsSchema,
  RateLimitStatus,
  RateLimitWindowSchema,
  type AgentRateLimits,
  type RateLimitWindow,
} from "@tether/proto/node/v1/usage";
import { WorkspaceSchema } from "@tether/proto/node/v1/workspace";

import { resolveUnifiedAccounts, selectUnifiedBarAccounts, type UnifiedNodeSlice } from "./accounts";
import { DEFAULT_ACCOUNT_QUOTA_CONFIG, type AccountQuotaPluginConfig } from "./config";

const NOW = Date.UTC(2026, 11, 9, 12, 0, 0);
const MIN = 60_000;
const HOUR = 60 * MIN;

const win = (usedPercent: number, more: MessageInitShape<typeof RateLimitWindowSchema> = {}): RateLimitWindow =>
  create(RateLimitWindowSchema, { id: "five_hour", windowMinutes: 300, usedPercent, ...more });

const limits = (
  agent: string,
  more: MessageInitShape<typeof AgentRateLimitsSchema> = {},
): AgentRateLimits =>
  create(AgentRateLimitsSchema, {
    agent,
    status: RateLimitStatus.OK,
    updateTime: timestampFromMs(NOW - 5 * MIN),
    ...more,
  });

const sess = (id: string, agent: string, more: MessageInitShape<typeof SessionSchema> = {}): Session =>
  create(SessionSchema, {
    name: `sessions/${id}`,
    workspace: "workspaces/w1",
    agent,
    title: `Session ${id}`,
    state: SessionState.IDLE,
    updateTime: timestampFromMs(NOW - 10 * MIN),
    ...more,
  });

const makeNode = (
  id: string,
  title: string,
  rateLimitsList: AgentRateLimits[],
  sessionsList: Session[] = [],
): UnifiedNodeSlice => ({
  node: create(NodeSchema, { name: `nodes/${id}`, title }),
  rateLimits: Object.fromEntries(rateLimitsList.map((r) => [r.agent, r])),
  sessions: Object.fromEntries(sessionsList.map((s) => [s.name, s])),
  workspaces: {
    "workspaces/w1": create(WorkspaceSchema, { name: "workspaces/w1", title: "trizano" }),
  },
});

const cfg = (patch: Partial<AccountQuotaPluginConfig> = {}): AccountQuotaPluginConfig => ({
  ...DEFAULT_ACCOUNT_QUOTA_CONFIG,
  ...patch,
});

describe("resolveUnifiedAccounts", () => {
  it("merges identical Antigravity accounts across machines by matching reset timestamps and attaches all their sessions", () => {
    const resetWeekly = timestampFromMs(NOW + 48 * HOUR);
    const reset5h = timestampFromMs(NOW + 2 * HOUR);
    const reset5hSkewed = timestampFromMs(NOW + 2 * HOUR + 25_000); // within 90s tolerance

    const nodes: Record<string, UnifiedNodeSlice> = {
      mac: makeNode(
        "mac",
        "MacBook",
        [
          limits("antigravity", {
            updateTime: timestampFromMs(NOW - 15 * MIN),
            windows: [
              win(32, { id: "gemini-weekly", name: "Gemini Models", windowMinutes: 10080, resetTime: resetWeekly }),
              win(40, { id: "gemini-5h", name: "Gemini Models", windowMinutes: 300, resetTime: reset5h }),
            ],
          }),
        ],
        [
          sess("s1", "antigravity", { title: "Mac task", state: SessionState.RUNNING, updateTime: timestampFromMs(NOW - MIN) }),
          sess("s-arch", "antigravity", { title: "Archived", archiveTime: timestampFromMs(NOW - HOUR) }),
        ],
      ),
      vps: makeNode(
        "vps",
        "VPS",
        [
          limits("antigravity", {
            updateTime: timestampFromMs(NOW - 2 * MIN),
            windows: [
              win(35, { id: "gemini-weekly", name: "Gemini Models", windowMinutes: 10080, resetTime: resetWeekly }),
              win(45, { id: "gemini-5h", name: "Gemini Models", windowMinutes: 300, resetTime: reset5hSkewed }),
            ],
          }),
        ],
        [
          sess("s2", "antigravity", { title: "VPS deploy", attention: true, updateTime: timestampFromMs(NOW - 3 * MIN) }),
        ],
      ),
    };

    const accounts = resolveUnifiedAccounts(nodes, ["mac", "vps"], cfg(), NOW);
    expect(accounts).toHaveLength(1);
    const acc = accounts[0]!;
    expect(acc.agent).toBe("antigravity");
    expect(acc.matchBasis).toBe("reset-window");
    expect(acc.sources.map((s) => s.nodeId)).toEqual(["mac", "vps"]);
    // Freshest snapshot wins (vps: 35% / 45%).
    expect(acc.limits.windows[1]!.usedPercent).toBe(45);
    // Both non-archived sessions are attached, attention first, then running.
    expect(acc.sessions.map((s) => s.id)).toEqual(["s2", "s1"]);
    expect(acc.runningCount).toBe(1);
    expect(acc.attentionCount).toBe(1);
  });

  it("keeps distinct Antigravity accounts separate when active reset timestamps conflict", () => {
    const nodes: Record<string, UnifiedNodeSlice> = {
      mac: makeNode(
        "mac",
        "MacBook",
        [
          limits("antigravity", {
            windows: [win(30, { id: "gemini-5h", name: "Gemini Models", resetTime: timestampFromMs(NOW + 2 * HOUR) })],
          }),
        ],
        [sess("s-mac", "antigravity")],
      ),
      work: makeNode(
        "work",
        "Work PC",
        [
          limits("antigravity", {
            windows: [win(60, { id: "gemini-5h", name: "Gemini Models", resetTime: timestampFromMs(NOW + 4 * HOUR) })],
          }),
        ],
        [sess("s-work", "antigravity")],
      ),
    };

    const accounts = resolveUnifiedAccounts(nodes, ["mac", "work"], cfg(), NOW);
    expect(accounts).toHaveLength(2);
    expect(accounts.map((a) => a.label)).toEqual(["Antigravity #1", "Antigravity #2"]);
    expect(accounts[0]!.sessions.map((s) => s.id)).toEqual(["s-mac"]);
    expect(accounts[1]!.sessions.map((s) => s.id)).toEqual(["s-work"]);
  });

  it("merges passive updates lacking accountKey into the matching email account and handles case-insensitive emails", () => {
    const reset = timestampFromMs(NOW + 3 * HOUR);
    const nodes: Record<string, UnifiedNodeSlice> = {
      mac: makeNode(
        "mac",
        "MacBook",
        [
          limits("claude", {
            accountKey: "Me@Example.com",
            accountLabel: "Me@Example.com",
            plan: "max",
            updateTime: timestampFromMs(NOW - 10 * MIN),
            windows: [win(20, { resetTime: reset })],
          }),
        ],
        [sess("s-mac", "claude")],
      ),
      linux: makeNode(
        "linux",
        "Linux Box",
        [
          limits("claude", {
            accountKey: "me@example.com",
            accountLabel: "me@example.com",
            updateTime: timestampFromMs(NOW - 4 * MIN),
            windows: [win(30, { resetTime: reset })],
          }),
        ],
        [sess("s-linux", "claude")],
      ),
      vps: makeNode(
        "vps",
        "VPS",
        [
          // Passive event with empty accountKey but matching reset window.
          limits("claude", {
            accountKey: "",
            accountLabel: "",
            updateTime: timestampFromMs(NOW - MIN),
            windows: [win(34, { resetTime: reset })],
          }),
        ],
        [sess("s-vps", "claude")],
      ),
    };

    const accounts = resolveUnifiedAccounts(nodes, ["mac", "linux", "vps"], cfg(), NOW);
    expect(accounts).toHaveLength(1);
    expect(accounts[0]!.label).toBe("Me@Example.com");
    expect(accounts[0]!.plan).toBe("max");
    expect(accounts[0]!.limits.windows[0]!.usedPercent).toBe(34);
    expect(accounts[0]!.sources).toHaveLength(3);
    expect(accounts[0]!.sessions.map((s) => s.id).sort()).toEqual(["s-linux", "s-mac", "s-vps"]);
  });

  it("supports manual machine overrides and custom display aliases", () => {
    const nodes: Record<string, UnifiedNodeSlice> = {
      mac: makeNode("mac", "MacBook", [limits("antigravity", { windows: [win(0)] })], [sess("s1", "antigravity")]),
      work: makeNode("work", "WorkBox", [limits("antigravity", { windows: [win(0)] })], [sess("s2", "antigravity")]),
    };

    const accounts = resolveUnifiedAccounts(
      nodes,
      ["mac", "work"],
      cfg({
        machineOverrides: {
          "mac/antigravity": "Personal",
          "work/antigravity": "Work",
        },
        aliases: {
          "antigravity\0manual:personal": "My Personal Google",
        },
      }),
      NOW,
    );

    expect(accounts).toHaveLength(2);
    expect(accounts.map((a) => [a.label, a.sessions.map((s) => s.id)])).toEqual([
      ["My Personal Google", ["s1"]],
      ["Work", ["s2"]],
    ]);
  });

  it("prefers healthy snapshots over ERROR snapshots within the same account and attributes discussion participants", () => {
    const nodes: Record<string, UnifiedNodeSlice> = {
      mac: makeNode(
        "mac",
        "MacBook",
        [
          limits("claude", {
            accountKey: "me@example.com",
            accountLabel: "me@example.com",
            updateTime: timestampFromMs(NOW - 5 * MIN),
            windows: [win(40)],
          }),
          limits("codex", {
            accountKey: "me@example.com",
            accountLabel: "me@example.com",
            updateTime: timestampFromMs(NOW - 5 * MIN),
            windows: [win(25)],
          }),
        ],
        [
          sess("disc-1", "discussion", {
            title: "Design review",
            discussion: create(DiscussionConfigSchema, {
              participants: [
                create(DiscussionParticipantSchema, { id: "p1", agent: "claude", nodeId: "mac" }),
                create(DiscussionParticipantSchema, { id: "p2", agent: "codex", nodeId: "mac" }),
              ],
            }),
          }),
        ],
      ),
      vps: makeNode("vps", "VPS", [
        limits("claude", {
          accountKey: "me@example.com",
          accountLabel: "me@example.com",
          status: RateLimitStatus.ERROR,
          error: "timeout",
          updateTime: timestampFromMs(NOW - MIN),
          windows: [],
        }),
      ]),
    };

    const accounts = resolveUnifiedAccounts(nodes, ["mac", "vps"], cfg(), NOW);
    expect(accounts).toHaveLength(2);
    const claude = accounts.find((a) => a.agent === "claude")!;
    const codex = accounts.find((a) => a.agent === "codex")!;
    expect(claude.limits.status).toBe(RateLimitStatus.OK);
    expect(claude.limits.windows[0]!.usedPercent).toBe(40);
    expect(claude.sessions.map((s) => s.id)).toEqual(["disc-1"]);
    expect(codex.sessions.map((s) => s.id)).toEqual(["disc-1"]);
  });

  it("selectUnifiedBarAccounts picks top 2 tightest accounts and restores stable order", () => {
    const nodes: Record<string, UnifiedNodeSlice> = {
      n1: makeNode("n1", "N1", [
        limits("claude", { accountKey: "a@x", accountLabel: "a@x", windows: [win(30)] }),
        limits("codex", { accountKey: "b@x", accountLabel: "b@x", windows: [win(70)] }),
        limits("antigravity", { windows: [win(85, { id: "g", name: "Gemini" })] }),
      ]),
    };
    const accounts = resolveUnifiedAccounts(nodes, ["n1"], cfg(), NOW);
    const bar = selectUnifiedBarAccounts(accounts);
    expect(bar.map((a) => a.agent)).toEqual(["codex", "antigravity"]);
  });
});
