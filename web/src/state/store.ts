import { timestampMs } from "@bufbuild/protobuf/wkt";
import { useEffect, useMemo } from "react";
import { createStore, useStore, type StoreApi } from "zustand";

import type { Entry, Pairing } from "@tether/proto/hub/v1/auth";
import type { Node, NodeEnrollment } from "@tether/proto/hub/v1/node";
import type { Agent, SlashCommand } from "@tether/proto/node/v1/agent";
import type { BrowserTab } from "@tether/proto/node/v1/browser";
import type { Item } from "@tether/proto/node/v1/item";
import type { FileChangeTotals, Session, Task } from "@tether/proto/node/v1/session";
import type { NodeSettings } from "@tether/proto/node/v1/system";
import type { Terminal } from "@tether/proto/node/v1/terminal";
import type { AgentRateLimits } from "@tether/proto/node/v1/usage";
import type { Workspace } from "@tether/proto/node/v1/workspace";

import type { DesktopState } from "~/lib/desktop";
import { resetInterrupted } from "~/lib/notifications";

import { splitSession } from "./split";

/** What the client knows about one node, all derived from the hub's API and event stream. */
export interface NodeData {
  node: Node;
  agents: Agent[];
  workspaces: Record<string, Workspace>;
  sessions: Record<string, Session>;
  terminals: Record<string, Terminal>;
  browserTabs: Record<string, BrowserTab>;
  /** Tasks of every session, by Task.name. */
  tasks: Record<string, Task>;
  settings: NodeSettings | undefined;
  /** Latest account rate limits reported by each agent on this node, by agent id. */
  rateLimits: Record<string, AgentRateLimits>;
}

/** An opened session's timeline at revision rev. */
export interface SessionTimeline {
  rev: bigint;
  items: Item[];
  /** Turns before the items that were not loaded; the items start at turn earlier + 1. */
  earlier: number;
  /** The file changes of the items not loaded, summed. */
  earlierChanges?: FileChangeTotals;
}

export type StreamState = "connecting" | "live" | "reconnecting";

export interface AppState {
  stream: StreamState;
  /** Node data by node id, the last segment of the node's resource name. */
  nodes: Record<string, NodeData>;
  nodeOrder: string[];
  /** Timelines of opened sessions, by timelineKey. */
  timelines: Record<string, SessionTimeline>;
  /** Slash commands of opened sessions, by timelineKey, as their agents last told. */
  commands: Record<string, SlashCommand[]>;
  /** Devices waiting for the owner to let them in. */
  pairings: Pairing[];
  /** Reverse nodes waiting for the owner to approve enrollment. */
  nodeEnrollments: NodeEnrollment[];
  /** Reachable entries of the roster, cached from DeviceService.ListEntries. */
  entries: Entry[];
  /** Incremented on every roster change event so device settings reload. */
  rosterRev: number;
  /** Latest desktop bridge state snapshot, refreshed on entry hello. */
  desktopState: DesktopState | null;
}

const initialState: AppState = {
  stream: "connecting",
  nodes: {},
  nodeOrder: [],
  timelines: {},
  commands: {},
  pairings: [],
  nodeEnrollments: [],
  entries: [],
  rosterRev: 0,
  desktopState: null,
};

const store = createStore<AppState>(() => initialState);

/**
 * The store as views subscribe to it: they hear of changes once per task,
 * not once per change. The event stream often brings dozens of events at a
 * time, and each change would render every view of the store again. Plain
 * subscribers, like notifications, still hear every change as it happens.
 */
export function oncePerTask<S>(store: StoreApi<S>): StoreApi<S> {
  type Listener = (state: S, prev: S) => void;
  const listeners = new Set<Listener>();
  const nextTask = new MessageChannel();
  // The state before the changes the listeners have not heard of, while there are any.
  let unheard: { prev: S } | undefined;
  nextTask.port1.onmessage = () => {
    const { prev } = unheard!;
    unheard = undefined;
    for (const listener of listeners) listener(store.getState(), prev);
  };
  store.subscribe((_, prev) => {
    if (unheard) return;
    unheard = { prev };
    nextTask.port2.postMessage(null);
  });
  return {
    ...store,
    subscribe(listener: Listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

const views = oncePerTask(store);

export const useAppStore = Object.assign(<T>(selector: (s: AppState) => T): T => useStore(views, selector), store);

let epoch = 0;

/** Bumped by every reset: an answer fetched before it was for a device signed out since. */
export function storeEpoch(): number {
  return epoch;
}

/**
 * Nodes the store does not reflect, as reloading them failed. A node says
 * hello whenever the hub reaches it again, which is when it is reloaded,
 * whatever it could replay.
 */
export const behind = new Set<string>();

const resetListeners = new Set<() => void>();

/** Registers a module reset hook invoked whenever resetAppStore runs. */
export function onAppStoreReset(fn: () => void) {
  resetListeners.add(fn);
}

/** Forgets everything the signed-out device was shown. */
export function resetAppStore() {
  epoch += 1;
  useAppStore.setState(initialState);
  behind.clear();
  splitSession.reset();
  for (const fn of resetListeners) fn();
  resetInterrupted();
}

export function nodeIdOf(nodeName: string): string {
  return nodeName.slice("nodes/".length);
}

export function sessionIdOf(sessionName: string): string {
  return sessionName.slice("sessions/".length);
}

export function timelineKey(nodeId: string, sessionName: string): string {
  return `${nodeId}/${sessionName}`;
}

export function useNode(nodeId: string): NodeData | undefined {
  return useAppStore((s) => s.nodes[nodeId]);
}

export function useSession(nodeId: string, sessionName: string): Session | undefined {
  return useAppStore((s) => s.nodes[nodeId]?.sessions[sessionName]);
}

/**
 * The child sessions delegated from a session, on any node, oldest first. A child's
 * parent.nodeId is empty when the parent runs on the child's own node.
 */
export function useDelegatedChildren(nodeId: string, sessionName: string): { nodeId: string; session: Session }[] {
  const nodes = useAppStore((s) => s.nodes);
  return useMemo(() => {
    const children: { nodeId: string; session: Session }[] = [];
    for (const [childNode, data] of Object.entries(nodes)) {
      for (const session of Object.values(data.sessions)) {
        const parent = session.parent;
        if (parent?.session === sessionName && (parent.nodeId || childNode) === nodeId) children.push({ nodeId: childNode, session });
      }
    }
    return children.sort((a, b) => timestampMs(a.session.createTime!) - timestampMs(b.session.createTime!));
  }, [nodes, nodeId, sessionName]);
}

/** How many mounted views show each timeline, by timelineKey. */
const shown = new Map<string, number>();

/** Counts the timeline as shown until the returned function is called. */
export function showTimeline(key: string): () => void {
  shown.set(key, (shown.get(key) ?? 0) + 1);
  return () => {
    const n = shown.get(key)! - 1;
    if (n === 0) shown.delete(key);
    else shown.set(key, n);
  };
}

export function timelineShown(key: string): boolean {
  return shown.has(key);
}

/** The sessions of a node whose timelines views show. */
export function shownSessions(nodeId: string): string[] {
  const prefix = `${nodeId}/`;
  return [...shown.keys()].filter((k) => k.startsWith(prefix)).map((k) => k.slice(prefix.length));
}

/** The timeline of a session the calling view shows; none for "". */
export function useTimeline(nodeId: string, sessionName: string): SessionTimeline | undefined {
  const key = timelineKey(nodeId, sessionName);
  useEffect(() => (sessionName ? showTimeline(key) : undefined), [key]);
  return useAppStore((s) => s.timelines[key]);
}

const NONE: never[] = [];

/** A session's tasks, newest first. */
export function useTasks(nodeId: string, sessionName: string): Task[] {
  const tasks = useAppStore((s) => s.nodes[nodeId]?.tasks);
  return useMemo(() => {
    const prefix = `${sessionName}/tasks/`;
    return Object.values(tasks ?? {})
      .filter((t) => t.name.startsWith(prefix))
      .sort((a, b) => timestampMs(b.createTime!) - timestampMs(a.createTime!));
  }, [tasks, sessionName]);
}

/** The conversation's slash commands, or its agent's until the agent told them. */
export function useCommands(nodeId: string, session: Session, agent: Agent | undefined): SlashCommand[] {
  const told = useAppStore((s) => s.commands[timelineKey(nodeId, session.name)]);
  return told?.length ? told : (agent?.commands ?? NONE);
}
