import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { EventSchema as HubEventSchema } from "@tether/proto/hub/v1/event";
import { NodeSchema, NodeState, type Node } from "@tether/proto/hub/v1/node";
import { EventSchema as NodeEventSchema } from "@tether/proto/node/v1/event";
import { SessionSchema } from "@tether/proto/node/v1/session";

import { resetAppStore, useAppStore } from "./store";
import { runSync } from "./sync";

/**
 * A hub that sends each event pushed once, as it comes, and ends the stream at a "drop", and nodes that hold one
 * session each unless away.
 */
const rpc = vi.hoisted(() => ({ events: [] as unknown[], nodes: [] as unknown[], away: new Set<string>(), watched: [] as unknown[] }));

vi.mock("~/rpc/client", async () => {
  const { create } = await import("@bufbuild/protobuf");
  const { SessionSchema } = await import("@tether/proto/node/v1/session");
  return {
    hub: {
      events: {
        async *watch(req: unknown, { signal }: { signal: AbortSignal }) {
          rpc.watched.push(structuredClone(req));
          for (; !signal.aborted; await new Promise((resolve) => setTimeout(resolve, 2))) {
            for (let event = rpc.events.shift(); event; event = rpc.events.shift()) {
              if (event === "drop") throw new ConnectError("the hub went away", Code.Unavailable);
              yield { event };
            }
          }
        },
      },
      nodes: {
        listNodes: async () => ({ nodes: rpc.nodes }),
        listNodeEnrollments: async () => ({ enrollments: [] }),
      },
      devices: { listPairings: async () => ({ pairings: [] }), listEntries: async () => ({ entries: [] }) },
    },
    nodeApi: (nodeId: string) => {
      const answer = <T>(value: T) => async () => {
        if (rpc.away.has(nodeId)) throw new ConnectError(`${nodeId} 不在线`, Code.Unavailable);
        return value;
      };
      return {
        agents: { listAgents: answer({ agents: [] }) },
        workspaces: { listWorkspaces: answer({ workspaces: [] }) },
        sessions: {
          listSessions: answer({ sessions: [create(SessionSchema, { name: "sessions/held", title: `held by ${nodeId}` })] }),
          listTasks: answer({ tasks: [] }),
        },
        terminals: { listTerminals: answer({ terminals: [] }) },
        browser: { listTabs: answer({ tabs: [] }) },
        system: { getSettings: answer({ settings: undefined }) },
        usage: { getRateLimits: answer({ agents: [] }) },
      };
    },
  };
});

const node = (id: string, state: NodeState): Node => create(NodeSchema, { name: `nodes/${id}`, state });
const hubEvent = (seq: bigint, kind: MessageInitShape<typeof HubEventSchema>["kind"]) => create(HubEventSchema, { seq, kind });
const nodeEvent = (seq: bigint, id: string, kind: MessageInitShape<typeof NodeEventSchema>["kind"]) =>
  hubEvent(0n, { case: "nodeEvent", value: { node: `nodes/${id}`, event: create(NodeEventSchema, { seq, kind }) } });
const sessions = (id: string) => Object.values(useAppStore.getState().nodes[id]?.sessions ?? {}).map((s) => s.title);

describe("a node the store is behind", () => {
  beforeEach(() => {
    resetAppStore();
    rpc.away.clear();
    rpc.nodes = [];
    rpc.watched = [];
  });

  it("does not hold up the other nodes' events when it cannot be reloaded", async () => {
    // The vps daemon restarted, so it is to be reloaded, but it is away again by then.
    rpc.away.add("vps");
    rpc.events = [
      hubEvent(1n, { case: "hello", value: { resumed: true } }),
      hubEvent(2n, { case: "node", value: { node: node("local", NodeState.ONLINE) } }),
      hubEvent(3n, { case: "node", value: { node: node("vps", NodeState.ONLINE) } }),
      nodeEvent(4n, "vps", { case: "hello", value: { resumed: false } }),
      hubEvent(5n, { case: "node", value: { node: node("vps", NodeState.OFFLINE) } }),
      nodeEvent(5n, "local", { case: "hello", value: { resumed: true } }),
      nodeEvent(6n, "local", { case: "session", value: { session: create(SessionSchema, { name: "sessions/s1", title: "local work" }) } }),
    ];
    const sync = new AbortController();
    void runSync(sync.signal);
    await vi.waitFor(() => expect(sessions("local")).toEqual(["local work"]));
    expect(rpc.watched).toHaveLength(1);

    // Back, it says hello: whatever it could replay, the store never had its state.
    rpc.away.clear();
    rpc.events.push(
      hubEvent(7n, { case: "node", value: { node: node("vps", NodeState.ONLINE) } }),
      nodeEvent(8n, "vps", { case: "hello", value: { resumed: true } }),
    );
    await vi.waitFor(() => expect(sessions("vps")).toEqual(["held by vps"]));
    expect(rpc.watched).toHaveLength(1);
    sync.abort();
  });
});

describe("the event stream", () => {
  beforeEach(() => {
    resetAppStore();
    rpc.away.clear();
    rpc.nodes = [];
    rpc.watched = [];
  });

  it("reloads only the entry's own state when the entry cannot resume, and each node by its own hello", async () => {
    rpc.nodes = [node("vps", NodeState.ONLINE)];
    // Events apply one at a time: once the pairings are in, the hello is done with.
    rpc.events = [hubEvent(1n, { case: "hello", value: { resumed: false } }), hubEvent(2n, { case: "pairings", value: { pairings: [{}] } })];
    const sync = new AbortController();
    void runSync(sync.signal);
    await vi.waitFor(() => expect(useAppStore.getState().pairings).toHaveLength(1));
    expect(useAppStore.getState().nodeOrder).toEqual(["vps"]);
    expect(sessions("vps")).toEqual([]);

    rpc.events.push(nodeEvent(1n, "vps", { case: "hello", value: { resumed: false } }));
    await vi.waitFor(() => expect(sessions("vps")).toEqual(["held by vps"]));
    sync.abort();
  });

  it("resumes from the last event applied of the entry and of each node, which a heartbeat does not move", async () => {
    rpc.nodes = [node("vps", NodeState.ONLINE), node("gone", NodeState.ONLINE)];
    rpc.events = [
      hubEvent(7n, { case: "hello", value: { resumed: false, boot: "entry-boot" } }),
      nodeEvent(40n, "vps", { case: "hello", value: { resumed: false, boot: "vps-boot" } }),
      nodeEvent(41n, "vps", { case: "session", value: { session: create(SessionSchema, { name: "sessions/s1", title: "vps work" }) } }),
      nodeEvent(90n, "gone", { case: "hello", value: { resumed: false, boot: "gone-boot" } }),
      hubEvent(8n, { case: "nodeRemoved", value: { name: "nodes/gone" } }),
      hubEvent(0n, { case: "heartbeat", value: {} }),
      "drop",
    ];
    const sync = new AbortController();
    void runSync(sync.signal);
    await vi.waitFor(() => expect(rpc.watched).toHaveLength(2), { timeout: 3_000 });
    sync.abort();
    expect(rpc.watched).toEqual([
      { entry: undefined, nodes: {} },
      { entry: { boot: "entry-boot", seq: 8n }, nodes: { "nodes/vps": { boot: "vps-boot", seq: 41n } } },
    ]);
  });
});
