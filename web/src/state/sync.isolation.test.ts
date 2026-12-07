import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { EventSchema as HubEventSchema } from "@tether/proto/hub/v1/event";
import { NodeSchema, NodeState } from "@tether/proto/hub/v1/node";
import { EventSchema as NodeEventSchema } from "@tether/proto/node/v1/event";
import { ItemSchema } from "@tether/proto/node/v1/item";
import { GetSessionViewResponseSchema, SessionSchema, type GetSessionViewResponse } from "@tether/proto/node/v1/session";

import { findSessionLeaf, splitSession, useSplitSession } from "./split";
import { resetAppStore, showTimeline, useAppStore, type NodeData } from "./store";
import { loadTimeline, reloadNode, runSync } from "./sync";
import { useToastStore } from "./toast";

/** Each getSessionView call waits for the test to answer it; the hub streams the events pushed, as they come. */
const rpc = vi.hoisted(() => ({
  views: [] as { name: string; lastTurns: number; answer: (v: unknown) => void; fail: (err: unknown) => void }[],
  events: [] as unknown[],
  watched: 0,
  sessions: [] as unknown[],
  slow: undefined as Promise<void> | undefined,
}));

vi.mock("~/rpc/client", () => ({
  hub: {
    events: {
      async *watch(_req: unknown, { signal }: { signal: AbortSignal }) {
        rpc.watched += 1;
        for (let sent = 0; !signal.aborted; await new Promise((resolve) => setTimeout(resolve, 2))) {
          while (sent < rpc.events.length) yield { event: rpc.events[sent++] };
        }
      },
    },
    devices: { listEntries: async () => ({ entries: [] }) },
  },
  nodeApi: () => ({
    agents: { listAgents: async () => ({ agents: [] }) },
    workspaces: { listWorkspaces: async () => ({ workspaces: [] }) },
    sessions: {
      getSessionView: ({ name, lastTurns }: { name: string; lastTurns: number }) =>
        new Promise((answer, fail) => rpc.views.push({ name, lastTurns, answer, fail })),
      listSessions: async () => {
        await rpc.slow;
        return { sessions: rpc.sessions };
      },
      listTasks: async () => ({ tasks: [] }),
    },
    terminals: { listTerminals: async () => ({ terminals: [] }) },
    browser: { listTabs: async () => ({ tabs: [] }) },
    system: { getSettings: async () => ({ settings: undefined }) },
    usage: { getRateLimits: async () => ({ agents: [] }) },
  }),
}));

const name = "sessions/s1";
const key = `n1/${name}`;
const nodeData = (): NodeData => ({
  node: create(NodeSchema, { name: "nodes/n1", state: NodeState.ONLINE }),
  agents: [],
  workspaces: {},
  sessions: {},
  terminals: {},
  browserTabs: {},
  tasks: {},
  settings: undefined,
  rateLimits: {},
});
const view = (rev: bigint, earlierTurns = 0): GetSessionViewResponse =>
  create(GetSessionViewResponseSchema, {
    session: create(SessionSchema, { name, rev }),
    items: [create(ItemSchema, { id: `i${rev}`, body: { case: "text", value: { text: "" } } })],
    earlierTurns,
  });
const hubEvent = (seq: bigint, kind: MessageInitShape<typeof HubEventSchema>["kind"]) => create(HubEventSchema, { seq, kind });
const nodeEvent = (seq: bigint, kind: MessageInitShape<typeof NodeEventSchema>["kind"]) =>
  hubEvent(seq, { case: "nodeEvent", value: { node: "nodes/n1", event: create(NodeEventSchema, { kind }) } });
const hellos = [hubEvent(1n, { case: "hello", value: { resumed: true } }), nodeEvent(0n, { case: "hello", value: { resumed: true } })];
const items = (seq: bigint, rev: bigint) => nodeEvent(seq, { case: "items", value: { session: name, rev, upsert: [] } });
const lastView = () => rpc.views.at(-1)!;

beforeEach(() => {
  resetAppStore();
  rpc.views = [];
  rpc.events = [];
  rpc.watched = 0;
  rpc.slow = undefined;
  useToastStore.setState({ toasts: [] });
});

describe("loadTimeline", () => {
  it("fetches all turns after the last ones when asked meanwhile", async () => {
    useAppStore.setState({ nodes: { n1: nodeData() } });
    const tail = loadTimeline("n1", name);
    const all = loadTimeline("n1", name, true);
    expect(rpc.views.map((v) => v.lastTurns)).toEqual([2]);

    lastView().answer(view(1n, 4));
    await vi.waitFor(() => expect(rpc.views).toHaveLength(2));
    expect(lastView().lastTurns).toBe(0);
    // The last turns show while all of them load; both callers wait for all.
    expect(useAppStore.getState().timelines[key]!.earlier).toBe(4);

    lastView().answer(view(1n, 0));
    await Promise.all([tail, all]);
    expect(useAppStore.getState().timelines[key]!.earlier).toBe(0);
  });

  it("gives up on a timeline that keeps coming back behind its events", async () => {
    useAppStore.setState({ nodes: { n1: nodeData() } });
    rpc.events = [...hellos];
    const sync = new AbortController();
    void runSync(sync.signal);
    await vi.waitFor(() => expect(rpc.watched).toBe(1));
    const loading = loadTimeline("n1", name);
    const failed = expect(loading).rejects.toMatchObject({ code: Code.Aborted });

    // While each fetch is out an event comes that lies past the answer it gets.
    for (let i = 0; i < 4; i++) {
      await vi.waitFor(() => expect(rpc.views).toHaveLength(i + 1));
      rpc.events.push(items(BigInt(2 + i), BigInt(50 + i)));
      await new Promise((resolve) => setTimeout(resolve, 20));
      lastView().answer(view(1n));
    }
    await failed;
    expect(rpc.views).toHaveLength(4);
    sync.abort();
  });

  it("drops the answer for a session removed meanwhile", async () => {
    const node = nodeData();
    node.sessions = { [name]: create(SessionSchema, { name }) };
    useAppStore.setState({ nodes: { n1: node } });
    splitSession.openBeside("n1", name);
    const loading = loadTimeline("n1", name);
    rpc.events = [...hellos, nodeEvent(2n, { case: "sessionRemoved", value: { name } })];
    const sync = new AbortController();
    void runSync(sync.signal);
    await vi.waitFor(() => expect(useAppStore.getState().nodes.n1!.sessions[name]).toBeUndefined());

    rpc.views[0]!.answer(view(5n));
    await loading;
    sync.abort();
    expect(useAppStore.getState().timelines[key]).toBeUndefined();
    expect(useAppStore.getState().nodes.n1!.sessions[name]).toBeUndefined();
    expect(findSessionLeaf(useSplitSession.getState().root, "n1", name)).toBeUndefined();
  });

  it("drops the answer that comes after the device signed out", async () => {
    useAppStore.setState({ nodes: { n1: nodeData() } });
    const loading = loadTimeline("n1", name);
    resetAppStore();
    useAppStore.setState({ nodes: { n1: nodeData() } });
    lastView().answer(view(5n));
    await loading;
    expect(useAppStore.getState().timelines[key]).toBeUndefined();
    expect(useAppStore.getState().nodes.n1!.sessions[name]).toBeUndefined();
  });
});

describe("the event stream", () => {
  it("goes on past a timeline that fails to load again after a gap", async () => {
    const node = nodeData();
    node.sessions = { [name]: create(SessionSchema, { name }) };
    useAppStore.setState({ nodes: { n1: node }, timelines: { [key]: { rev: 1n, items: [], earlier: 0 } } });
    rpc.events = [
      ...hellos,
      items(2n, 5n),
      nodeEvent(3n, { case: "session", value: { session: create(SessionSchema, { name: "sessions/s2", title: "after" }) } }),
    ];
    const sync = new AbortController();
    void runSync(sync.signal);
    await vi.waitFor(() => expect(useAppStore.getState().nodes.n1!.sessions["sessions/s2"]?.title).toBe("after"));
    lastView().fail(new ConnectError("会话不在了", Code.NotFound));
    await vi.waitFor(() => expect(useToastStore.getState().toasts.map((t) => t.title)).toEqual(["无法加载会话"]));
    rpc.events.push(nodeEvent(4n, { case: "session", value: { session: create(SessionSchema, { name: "sessions/s3", title: "later" }) } }));
    await vi.waitFor(() => expect(useAppStore.getState().nodes.n1!.sessions["sessions/s3"]?.title).toBe("later"));
    expect(rpc.watched).toBe(1);
    sync.abort();
  });
});

describe("reloadNode", () => {
  it("leaves the store alone when the node went while it answered", async () => {
    useAppStore.setState({ nodes: { n1: nodeData() } });
    let release!: () => void;
    rpc.slow = new Promise((resolve) => (release = resolve));
    rpc.sessions = [create(SessionSchema, { name })];
    const reloading = reloadNode("n1");
    useAppStore.setState({ nodes: {} });
    release();
    await reloading;
    expect(useAppStore.getState().nodes).toEqual({});
  });

  it("keeps the node loaded when one of its timelines fails", async () => {
    useAppStore.setState({ nodes: { n1: nodeData() } });
    rpc.sessions = [create(SessionSchema, { name, title: "kept" })];
    const unshow = showTimeline(key);
    const reloading = reloadNode("n1");
    await vi.waitFor(() => expect(rpc.views).toHaveLength(1));
    lastView().fail(new ConnectError("超时", Code.DeadlineExceeded));
    await reloading;
    unshow();
    expect(useAppStore.getState().nodes.n1!.sessions[name]!.title).toBe("kept");
    expect(useToastStore.getState().toasts.map((t) => t.title)).toEqual(["无法打开会话"]);
  });
});
