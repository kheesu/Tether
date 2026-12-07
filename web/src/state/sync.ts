import { Code, ConnectError } from "@connectrpc/connect";

import type { Event as HubEvent } from "@trizano/proto/hub/v1/event";
import { NodeState, type Node } from "@trizano/proto/hub/v1/node";
import type { Event as NodeEvent } from "@trizano/proto/node/v1/event";
import type { GetSessionViewResponse, Session } from "@trizano/proto/node/v1/session";

import { getDesktopState, isDesktop } from "~/lib/desktop";
import { moveLocalPrefs } from "~/lib/prefs";
import { checkWebBuild } from "~/lib/webBuild";
import { hub, nodeApi } from "~/rpc/client";

import {
  applyKnowledgeChanged,
  forgetNodeKnowledge,
  forgetWorkspaceKnowledge,
  loadMissingKnowledge,
  reloadNodeKnowledge,
} from "./knowledge";
import {
  applyReviewChanged,
  forgetNodeReviews,
  forgetWorkspaceReview,
  loadMissingReviews,
  reloadNodeReviews,
} from "./review";
import { forgetNodeScripts, forgetWorkspaceScripts, reloadNodeScripts, reloadWorkspaceScripts } from "./scripts";
import { splitSession } from "./split";
import {
  behind,
  nodeIdOf,
  shownSessions,
  storeEpoch,
  timelineKey,
  timelineShown,
  useAppStore,
  type NodeData,
  type SessionTimeline,
} from "./store";
import { applyDelta, applyItems, newerSession, type TimelineStep } from "./timeline";
import { attempt, toast } from "./toast";
import { tr } from "~/lib/i18n";

/** The hub sends a heartbeat every 10 seconds, so a stream silent this long is dead. */
const STALL_TIMEOUT_MS = 25_000;
/** How many of a session's last turns a view loads first; it loads the earlier ones when asked. */
const TAIL_TURNS = 2;
const MIN_BACKOFF_MS = 1_000;
const MAX_BACKOFF_MS = 10_000;
/** How often in a row a timeline may come back behind the events about it before loading it gives up. */
const MAX_GAP_RETRIES = 3;

/** Where the store stands in an event log: the log's boot and the seq of the last event applied. */
interface Cursor {
  boot: string;
  seq: bigint;
}

/** Where the store stands in the entry's own events and in each node's, by node name. */
interface Cursors {
  entry: Cursor | undefined;
  nodes: Record<string, Cursor>;
}

/**
 * Keeps the store in step with the hub until signal aborts: one Watch stream
 * for every node, resumed after a reconnect from where the store stands in
 * the entry's events and in each node's, reloading whatever the entry or a
 * node says it could not replay. The cursors go with the run, which the
 * store's reset ends.
 */
export async function runSync(signal: AbortSignal) {
  // Timelines still being fetched were asked for by the device signing out.
  signal.addEventListener("abort", () => cancelFetches(() => true));
  const cursors: Cursors = { entry: undefined, nodes: {} };
  const desktop: { lastOrigin?: string } = {};
  let backoff = MIN_BACKOFF_MS;
  while (!signal.aborted) {
    const stalled = new AbortController();
    let stall = setTimeout(() => stalled.abort(), STALL_TIMEOUT_MS);
    try {
      for await (const res of hub.events.watch(cursors, { signal: AbortSignal.any([signal, stalled.signal]) })) {
        clearTimeout(stall);
        stall = setTimeout(() => stalled.abort(), STALL_TIMEOUT_MS);
        await applyHubEvent(res.event!, cursors, desktop);
        backoff = MIN_BACKOFF_MS;
      }
    } catch (err) {
      if (signal.aborted) return;
      // The client's interceptor has signed the device out.
      if (ConnectError.from(err).code === Code.Unauthenticated) return;
      console.warn("event stream ended", ConnectError.from(err).message);
    } finally {
      clearTimeout(stall);
    }
    useAppStore.setState({ stream: "reconnecting" });
    await new Promise((resolve) => setTimeout(resolve, backoff));
    backoff = Math.min(backoff * 2, MAX_BACKOFF_MS);
  }
}

/** Applies an event and moves the cursors past it; a heartbeat moves none. */
async function applyHubEvent(ev: HubEvent, cursors: Cursors, desktop: { lastOrigin?: string }) {
  switch (ev.kind.case) {
    case "hello": {
      // A hub that restarted may have been upgraded under this page.
      if (cursors.entry && cursors.entry.boot !== ev.kind.value.boot) void checkWebBuild();
      const tasks: Promise<unknown>[] = [refreshEntries()];
      if (!ev.kind.value.resumed) tasks.push(reloadEntry());
      if (isDesktop()) tasks.push(refreshDesktopState(desktop));
      await Promise.all(tasks);
      if (!ev.kind.value.resumed) {
        // A node removed meanwhile goes with where the store stood in its events.
        const { nodes } = useAppStore.getState();
        for (const name of Object.keys(cursors.nodes)) if (!nodes[nodeIdOf(name)]) delete cursors.nodes[name];
      }
      cursors.entry = { boot: ev.kind.value.boot, seq: ev.seq };
      useAppStore.setState({ stream: "live" });
      return;
    }
    case "nodeEvent": {
      const { node, event } = ev.kind.value;
      await applyNodeEvent(nodeIdOf(node), event!);
      if (event!.kind.case === "hello") cursors.nodes[node] = { boot: event!.kind.value.boot, seq: event!.seq };
      else cursors.nodes[node]!.seq = event!.seq;
      return;
    }
    case "heartbeat":
      return;
    case "node":
      nodeChanged(ev.kind.value.node!);
      break;
    case "nodeRemoved":
      nodeRemoved(nodeIdOf(ev.kind.value.name));
      delete cursors.nodes[ev.kind.value.name];
      break;
    case "pairings":
      useAppStore.setState({ pairings: ev.kind.value.pairings });
      break;
    case "nodeEnrollments":
      useAppStore.setState({ nodeEnrollments: ev.kind.value.enrollments });
      break;
    case "roster":
      await refreshEntries(true);
      break;
  }
  cursors.entry!.seq = ev.seq;
}

async function refreshEntries(bumpRev = false) {
  const epoch = storeEpoch();
  const { entries } = await hub.devices.listEntries({});
  if (epoch !== storeEpoch()) return;
  useAppStore.setState((s) => (bumpRev ? { entries, rosterRev: s.rosterRev + 1 } : { entries }));
}

async function refreshDesktopState(desktop: { lastOrigin?: string }) {
  const epoch = storeEpoch();
  const state = await getDesktopState();
  if (epoch !== storeEpoch()) return;
  useAppStore.setState({ desktopState: state });
  if (state.mode !== "remote") return;
  const active = state.hubs.find((h) => h.id === state.activeId);
  if (!active) return;
  if (desktop.lastOrigin !== undefined && active.currentOrigin !== desktop.lastOrigin) {
    toast(tr("Switched to entry \"{0}\"", active.currentTitle), tr("The previous entry is unreachable or slow for now; sessions are unaffected"), {
      tone: "info",
      duration: 5_000,
    });
  }
  desktop.lastOrigin = active.currentOrigin;
}

/** Reloads the entry's own state: its nodes, pairings and enrollments. Each node's state goes by that node's hello. */
async function reloadEntry() {
  const [{ nodes }, { pairings }, { enrollments }] = await Promise.all([
    hub.nodes.listNodes({}),
    hub.devices.listPairings({}),
    hub.nodes.listNodeEnrollments({}),
  ]);
  const entryHost = nodes.find((n) => n.entryHost);
  if (entryHost) moveLocalPrefs(nodeIdOf(entryHost.name));
  useAppStore.setState((s) => ({
    pairings,
    nodeEnrollments: enrollments,
    nodeOrder: nodes.map((n) => nodeIdOf(n.name)),
    nodes: Object.fromEntries(
      nodes.map((n) => {
        const id = nodeIdOf(n.name);
        return [id, { ...emptyNodeData(n), ...s.nodes[id], node: n }];
      }),
    ),
  }));
}

/** Reloads nodes, each on its own: one that cannot be reached stays behind, and the stream goes on for the others. */
async function catchUp(nodeIds: string[]) {
  for (const id of nodeIds) behind.add(id);
  const reloads = await Promise.allSettled(nodeIds.map((id) => reloadNode(id)));
  reloads.forEach((r, i) => {
    if (r.status === "fulfilled") behind.delete(nodeIds[i]!);
    else toast(tr("Couldn't load nodes"), ConnectError.from(r.reason).rawMessage, { tone: "error" });
  });
}

function emptyNodeData(node: Node): NodeData {
  return { node, agents: [], workspaces: {}, sessions: {}, terminals: {}, browserTabs: {}, tasks: {}, settings: undefined, rateLimits: {} };
}

function nodeChanged(node: Node) {
  const id = nodeIdOf(node.name);
  useAppStore.setState((s) => ({
    nodeOrder: s.nodeOrder.includes(id) ? s.nodeOrder : [...s.nodeOrder, id],
    nodes: { ...s.nodes, [id]: { ...(s.nodes[id] ?? emptyNodeData(node)), node } },
  }));
}

function nodeRemoved(id: string) {
  behind.delete(id);
  cancelFetches((k) => k.startsWith(`${id}/`));
  splitSession.forget(id);
  forgetNodeReviews(id);
  forgetNodeScripts(id);
  forgetNodeKnowledge(id);
  useAppStore.setState((s) => {
    const { [id]: _, ...nodes } = s.nodes;
    const kept = ([k]: [string, unknown]) => !k.startsWith(`${id}/`);
    return {
      nodes,
      timelines: Object.fromEntries(Object.entries(s.timelines).filter(kept)),
      commands: Object.fromEntries(Object.entries(s.commands).filter(kept)),
      nodeOrder: s.nodeOrder.filter((n) => n !== id),
    };
  });
}

/**
 * Replaces everything known about a node and the timelines views show of
 * the sessions it has. The other opened timelines are dropped rather than
 * fetched again, as each may be large: a view that shows one later loads it.
 */
export async function reloadNode(nodeId: string) {
  const epoch = storeEpoch();
  const api = nodeApi(nodeId);
  const [agents, workspaces, sessions, terminals, browserTabs, tasks, settings, rateLimits] = await Promise.all([
    api.agents.listAgents({}),
    api.workspaces.listWorkspaces({}),
    api.sessions.listSessions({}),
    api.terminals.listTerminals({}),
    api.browser.listTabs({}),
    api.sessions.listTasks({}),
    api.system.getSettings({}),
    api.usage.getRateLimits({}),
  ]);
  // The device signed out, or the hub forgot the node, while it answered.
  if (epoch !== storeEpoch() || !useAppStore.getState().nodes[nodeId]) return;
  useAppStore.setState((s) => {
    const held = s.nodes[nodeId]!;
    return {
      nodes: {
        ...s.nodes,
        [nodeId]: {
          ...held,
          agents: agents.agents,
          workspaces: Object.fromEntries(workspaces.workspaces.map((w) => [w.name, w])),
          sessions: Object.fromEntries(sessions.sessions.map((x) => [x.name, x])),
          terminals: Object.fromEntries(terminals.terminals.map((t) => [t.name, t])),
          browserTabs: Object.fromEntries(browserTabs.tabs.map((t) => [t.name, t])),
          tasks: Object.fromEntries(tasks.tasks.map((t) => [t.name, t])),
          settings: settings.settings,
          rateLimits: Object.fromEntries(rateLimits.agents.map((r) => [r.agent, r])),
        },
      },
    };
  });
  const prefix = `${nodeId}/`;
  const opened = Object.keys(useAppStore.getState().timelines).filter((k) => k.startsWith(prefix));
  const hidden = new Set(opened.filter((k) => !timelineShown(k)));
  useAppStore.setState((s) => ({
    timelines: Object.fromEntries(Object.entries(s.timelines).filter(([k]) => !hidden.has(k))),
    commands: Object.fromEntries(Object.entries(s.commands).filter(([k]) => !hidden.has(k))),
  }));
  const names = new Set(sessions.sessions.map((x) => x.name));
  // A timeline that fails to load leaves the node loaded; its view shows it missing until the node says hello again.
  const loads = await Promise.allSettled(shownSessions(nodeId).filter((name) => names.has(name)).map((name) => loadTimeline(nodeId, name)));
  for (const r of loads) if (r.status === "rejected") toast(tr("Couldn't open the session"), ConnectError.from(r.reason).rawMessage, { tone: "error" });
  const wsNames = new Set(workspaces.workspaces.map((w) => w.name));
  reloadNodeScripts(nodeId, wsNames);
  await Promise.all([reloadNodeReviews(nodeId, wsNames), reloadNodeKnowledge(nodeId, wsNames)]);
}

/**
 * Loads the timelines views show of a node's sessions that the store lacks,
 * like one whose loading failed while the node was away.
 */
function loadMissing(nodeId: string) {
  const node = useAppStore.getState().nodes[nodeId];
  const sessions = node?.sessions ?? {};
  for (const name of shownSessions(nodeId)) {
    if (sessions[name]) void attempt(tr("Couldn't open the session"), () => openTimeline(nodeId, name));
  }
  const wsNames = new Set(Object.keys(node?.workspaces ?? {}));
  loadMissingReviews(nodeId, wsNames);
  loadMissingKnowledge(nodeId, wsNames);
}

/** Asks the node to probe its agents' catalogs again; the answer and later changes land in the store. */
export async function refreshAgents(nodeId: string) {
  const { agents } = await nodeApi(nodeId).agents.listAgents({ refresh: true });
  updateNode(nodeId, (n) => ({ ...n, agents }));
}

/** Asks every online node to query its agents' account rate limits again; answers land in the store. */
export async function refreshRateLimits() {
  const { nodes, nodeOrder } = useAppStore.getState();
  const online = nodeOrder.filter((id) => nodes[id]?.node.state === NodeState.ONLINE);
  const results = await Promise.allSettled(
    online.map(async (id) => {
      const epoch = storeEpoch();
      const { agents } = await nodeApi(id).usage.getRateLimits({ refresh: true });
      if (epoch !== storeEpoch()) return;
      updateNode(id, (n) => ({ ...n, rateLimits: Object.fromEntries(agents.map((r) => [r.agent, r])) }));
    }),
  );
  for (const r of results) {
    if (r.status === "rejected") toast(tr("Couldn't refresh the quota"), ConnectError.from(r.reason).rawMessage, { tone: "error" });
  }
}

/** Takes a session snapshot an RPC answered with, unless the event stream already brought a newer one. */
export function putSession(nodeId: string, session: Session) {
  useAppStore.setState((s) => ({ nodes: withSession(s.nodes, nodeId, session) }));
}

type Step = (t: SessionTimeline) => TimelineStep;

/** A timeline being fetched. */
interface Fetch {
  /** All its turns, or only the last ones. */
  all: boolean;
  /** Timeline events that arrived meanwhile, applied on top of the answer. */
  missed: Step[];
  /** Aborted when the session, its node or the sign-in goes: the answer is dropped. */
  abort: AbortController;
  /** A view asked for all turns while only the last ones were being fetched; all are fetched next. */
  upgrade: boolean;
  /** Settles once the store holds what was asked for, upgrade included. */
  done: Promise<void>;
}

/** By timelineKey. */
const fetching = new Map<string, Fetch>();

/** Drops the answers of the fetches whose keys match. */
function cancelFetches(match: (key: string) => boolean) {
  for (const [key, f] of fetching) {
    if (!match(key)) continue;
    f.abort.abort();
    fetching.delete(key);
  }
}

/**
 * Loads a session's timeline for a view unless the store holds it: the
 * event stream keeps a held timeline current.
 */
export async function openTimeline(nodeId: string, sessionName: string) {
  if (!current(timelineKey(nodeId, sessionName))) await loadTimeline(nodeId, sessionName);
}

/**
 * Fetches a session's timeline, which the event stream then keeps current:
 * all of it, or only the last turns. Unless told, it fetches what the store
 * holds, all when that is all, and the last turns when it holds none. Events
 * that arrive meanwhile are applied on top of the answer.
 */
export function loadTimeline(nodeId: string, sessionName: string, all = current(timelineKey(nodeId, sessionName))?.earlier === 0): Promise<void> {
  const flight = fetching.get(timelineKey(nodeId, sessionName));
  if (!flight) return startFetch(nodeId, sessionName, all, 0);
  // One fetch at a time: one of the last turns is followed by one of all, when asked.
  if (all && !flight.all) flight.upgrade = true;
  return flight.done;
}

function startFetch(nodeId: string, sessionName: string, all: boolean, gaps: number): Promise<void> {
  const f: Fetch = { all, missed: [], abort: new AbortController(), upgrade: false, done: Promise.resolve() };
  fetching.set(timelineKey(nodeId, sessionName), f);
  f.done = fetchTimeline(nodeId, sessionName, f, gaps);
  return f.done;
}

async function fetchTimeline(nodeId: string, sessionName: string, f: Fetch, gaps: number): Promise<void> {
  const key = timelineKey(nodeId, sessionName);
  const epoch = storeEpoch();
  let view: GetSessionViewResponse;
  try {
    view = await nodeApi(nodeId).sessions.getSessionView(
      { name: sessionName, lastTurns: f.all ? 0 : TAIL_TURNS },
      { signal: f.abort.signal },
    );
  } catch (err) {
    if (f.abort.signal.aborted) return;
    throw err;
  } finally {
    if (fetching.get(key) === f) fetching.delete(key);
  }
  if (f.abort.signal.aborted || epoch !== storeEpoch()) return;
  const session = view.session!;
  let timeline: SessionTimeline = { rev: session.rev, items: view.items, earlier: view.earlierTurns, earlierChanges: view.earlierChanges };
  for (const step of f.missed) {
    const next = step(timeline);
    if (next === "gap") {
      if (gaps >= MAX_GAP_RETRIES) throw new ConnectError(tr("The session's timeline keeps disagreeing with its events; try opening it again later"), Code.Aborted);
      return startFetch(nodeId, sessionName, f.all || f.upgrade, gaps + 1);
    }
    if (next !== "stale") timeline = next.timeline;
  }
  useAppStore.setState((s) => ({
    timelines: { ...s.timelines, [key]: timeline },
    commands: { ...s.commands, [key]: view.commands },
    nodes: withSession(s.nodes, nodeId, session),
  }));
  if (f.upgrade && !f.all) return startFetch(nodeId, sessionName, true, 0);
}

function withSession(nodes: Record<string, NodeData>, nodeId: string, session: Session) {
  const held = nodes[nodeId];
  if (!held || !newerSession(held.sessions[session.name], session)) return nodes;
  return { ...nodes, [nodeId]: { ...held, sessions: { ...held.sessions, [session.name]: session } } };
}

async function applyNodeEvent(nodeId: string, ev: NodeEvent) {
  const kind = ev.kind;
  switch (kind.case) {
    case "hello":
      if (!kind.value.resumed || behind.has(nodeId)) await catchUp([nodeId]);
      else loadMissing(nodeId);
      return;
    case "workspace":
      updateNode(nodeId, (n) => ({
        ...n,
        workspaces: { ...n.workspaces, [kind.value.workspace!.name]: kind.value.workspace! },
      }));
      reloadWorkspaceScripts(nodeId, kind.value.workspace!.name);
      return;
    case "workspaceRemoved":
      forgetWorkspaceReview(nodeId, kind.value.name);
      forgetWorkspaceScripts(nodeId, kind.value.name);
      forgetWorkspaceKnowledge(nodeId, kind.value.name);
      updateNode(nodeId, (n) => {
        const { [kind.value.name]: _, ...workspaces } = n.workspaces;
        return { ...n, workspaces };
      });
      return;
    case "session":
      putSession(nodeId, kind.value.session!);
      return;
    case "sessionRemoved":
      sessionRemoved(nodeId, kind.value.name);
      return;
    case "agents":
      updateNode(nodeId, (n) => ({ ...n, agents: kind.value.agents }));
      return;
    case "terminal":
      updateNode(nodeId, (n) => ({
        ...n,
        terminals: { ...n.terminals, [kind.value.terminal!.name]: kind.value.terminal! },
      }));
      return;
    case "terminalRemoved":
      updateNode(nodeId, (n) => {
        const { [kind.value.name]: _, ...terminals } = n.terminals;
        return { ...n, terminals };
      });
      return;
    case "browserTab":
      updateNode(nodeId, (n) => ({
        ...n,
        browserTabs: { ...n.browserTabs, [kind.value.tab!.name]: kind.value.tab! },
      }));
      return;
    case "browserTabRemoved":
      updateNode(nodeId, (n) => {
        const { [kind.value.name]: _, ...browserTabs } = n.browserTabs;
        return { ...n, browserTabs };
      });
      return;
    case "items":
      stepTimeline(nodeId, kind.value.session, (t) => applyItems(t, kind.value));
      return;
    case "delta":
      stepTimeline(nodeId, kind.value.session, (t) => applyDelta(t, kind.value));
      return;
    case "task":
      updateNode(nodeId, (n) => ({ ...n, tasks: { ...n.tasks, [kind.value.task!.name]: kind.value.task! } }));
      return;
    case "commands":
      useAppStore.setState((s) => ({
        commands: { ...s.commands, [timelineKey(nodeId, kind.value.session)]: kind.value.commands },
      }));
      return;
    case "settings":
      updateNode(nodeId, (n) => ({ ...n, settings: kind.value.settings }));
      return;
    case "review":
      applyReviewChanged(nodeId, kind.value);
      return;
    case "knowledge":
      applyKnowledgeChanged(nodeId, kind.value);
      return;
    case "rateLimits": {
      const limits = kind.value.limits!;
      updateNode(nodeId, (n) => ({ ...n, rateLimits: { ...n.rateLimits, [limits.agent]: limits } }));
      return;
    }
  }
}

/** A session goes with its timeline, commands and tasks, the fetch of its timeline and the split side showing it. */
function sessionRemoved(nodeId: string, name: string) {
  const key = timelineKey(nodeId, name);
  cancelFetches((k) => k === key);
  splitSession.forget(nodeId, name);
  useAppStore.setState((s) => {
    const { [key]: _, ...timelines } = s.timelines;
    const { [key]: __, ...commands } = s.commands;
    const held = s.nodes[nodeId];
    if (!held) return { timelines, commands };
    const { [name]: ___, ...sessions } = held.sessions;
    const tasks = Object.fromEntries(Object.entries(held.tasks).filter(([t]) => !t.startsWith(`${name}/tasks/`)));
    return { timelines, commands, nodes: { ...s.nodes, [nodeId]: { ...held, sessions, tasks } } };
  });
}

function updateNode(nodeId: string, f: (n: NodeData) => NodeData) {
  useAppStore.setState((s) => {
    const held = s.nodes[nodeId];
    return held ? { nodes: { ...s.nodes, [nodeId]: f(held) } } : {};
  });
}

/** Applies a timeline event to an opened timeline, or holds it for one being fetched; unopened sessions have none to update. */
function stepTimeline(nodeId: string, sessionName: string, step: Step) {
  const key = timelineKey(nodeId, sessionName);
  const flight = fetching.get(key);
  if (flight) {
    flight.missed.push(step);
    return;
  }
  const timeline = current(key);
  if (!timeline) return;
  const next = step(timeline);
  if (next === "stale") return;
  if (next === "gap") {
    // Not awaited: the stream goes on for every other session while this one loads, and its failure is this session's alone.
    void attempt(tr("Couldn't load the session"), () => loadTimeline(nodeId, sessionName));
    return;
  }
  useAppStore.setState((s) => ({ timelines: { ...s.timelines, [key]: next.timeline } }));
}

function current(key: string) {
  return useAppStore.getState().timelines[key];
}
