// Topology tree construction and 2D layout for the /machines overview.
// Follows the t3code environments map aesthetic (MIT License, see web/LICENSE-t3code):
// this device -> hub (local node) -> directly connected machines -> nested remote WSL distros.

import { NodeKind, NodeState, type Node } from "@trizano/proto/hub/v1/node";
import { tr } from "~/lib/i18n";

export const CLIENT = { w: 152, h: 64 };
export const CARD = { w: 236, h: 108 };
const GAP_X = 112;
const GAP_Y = 16;
/** Room above the cards for the column titles. */
export const HEAD = 28;
/** How far before a card its wire turns straight; the label sits on the straight part. */
const RUN_IN = 76;

export interface Box {
  x: number;
  y: number;
}

export type LinkState = "online" | "connecting" | "offline";

export const ENTRY_ROOT_ID = "__entry__";

export interface EntryRoot {
  title: string;
  origin: string;
}

export interface TopoNode {
  id: string;
  /** Real node backing this card; undefined for an entry-only root. */
  node?: Node;
  /** Set when node is undefined: the current entry roots the tree. */
  entry?: EntryRoot;
  /** Label shown on the incoming wire from its parent (empty for the root hub). */
  linkLabel: string;
  isHub: boolean;
  children: TopoNode[];
}

export interface PlacedTopoNode {
  id: string;
  node?: Node;
  entry?: EntryRoot;
  isHub: boolean;
  depth: number;
  at: Box;
}

export interface TopoEdge {
  id: string;
  from: string;
  to: string;
  state: LinkState;
  label: string;
  wire: Wire;
}

export interface TopoLayout {
  width: number;
  height: number;
  client: Box;
  nodes: PlacedTopoNode[];
  edges: TopoEdge[];
  columns: { title: string; x: number }[];
}

export interface FlatTopoRow {
  id: string;
  node?: Node;
  entry?: EntryRoot;
  isHub: boolean;
  depth: number;
  linkLabel: string;
  state: LinkState;
}

export interface Wire {
  d: string;
  /** Center point where the pill label sits. */
  label: { x: number; y: number };
}

/** A wire from the right edge of one card at sy to the left edge of the next at ty. */
export function wire(sx: number, sy: number, tx: number, ty: number): Wire {
  const bend = tx - RUN_IN;
  const mid = (sx + bend) / 2;
  return {
    d: `M${sx} ${sy}C${mid} ${sy} ${mid} ${ty} ${bend} ${ty}L${tx} ${ty}`,
    label: { x: tx - RUN_IN / 2, y: ty },
  };
}

export function linkState(state: NodeState): LinkState {
  switch (state) {
    case NodeState.ONLINE:
      return "online";
    case NodeState.CONNECTING:
      return "connecting";
    default:
      return "offline";
  }
}

/** How this device reaches the hub at url. */
export function routeLabel(url: URL): string {
  const host = url.hostname;
  if (host === "localhost" || host === "127.0.0.1" || host === "[::1]") return tr("This machine");
  if (host.endsWith(".ts.net")) return "Tailscale";
  return url.protocol === "https:" ? "HTTPS" : "HTTP";
}

/** Label on the wire connecting a machine to its parent in the topology tree. */
export function nodeLinkLabel(node: Node, nestedUnderHost: boolean): string {
  if (node.kind === NodeKind.LOCAL || node.entryHost) return tr("This machine");
  if (node.kind === NodeKind.REVERSE || node.transport === "reverse") return tr("← connected in");
  if (node.wslDistro) {
    if (!node.sshHost || nestedUnderHost) return "WSL";
    return "SSH · WSL";
  }
  return "SSH";
}

/**
 * Builds the topology tree rooted at the entry's local node, or at the current
 * entry itself when the entry runs without a local node.
 * Remote Windows WSL nodes whose ssh_host also exists as a non-WSL SSH node
 * nest underneath that host to form a third tier; standalone remote WSL nodes
 * attach directly under the hub with an "SSH · WSL" link label.
 */
export function buildTopology(nodesById: Record<string, Node>, order: string[], entry: EntryRoot): TopoNode {
  const hubId = order.find((id) => nodesById[id]?.entryHost);
  const rootId = hubId ?? ENTRY_ROOT_ID;

  // Map sshHost -> non-WSL SSH node id so remote WSL distros can nest under their Windows host.
  const hostNodeBySSH = new Map<string, string>();
  for (const id of order) {
    if (id === hubId) continue;
    const n = nodesById[id];
    if (!n) continue;
    if (n.kind === NodeKind.SSH && n.sshHost && !n.wslDistro && !hostNodeBySSH.has(n.sshHost)) {
      hostNodeBySSH.set(n.sshHost, id);
    }
  }

  const childrenByParent = new Map<string, { id: string; node: Node; nested: boolean }[]>();
  const pushChild = (parentId: string, item: { id: string; node: Node; nested: boolean }) => {
    const list = childrenByParent.get(parentId);
    if (list) list.push(item);
    else childrenByParent.set(parentId, [item]);
  };

  for (const id of order) {
    if (id === hubId) continue;
    const n = nodesById[id];
    if (!n) continue;
    const hostId = n.kind === NodeKind.SSH && n.sshHost && n.wslDistro ? hostNodeBySSH.get(n.sshHost) : undefined;
    if (hostId) {
      pushChild(hostId, { id, node: n, nested: true });
    } else {
      pushChild(rootId, { id, node: n, nested: false });
    }
  }

  const make = (id: string, node: Node, isHub: boolean, nested: boolean): TopoNode => ({
    id,
    node,
    isHub,
    linkLabel: isHub ? "" : nodeLinkLabel(node, nested),
    children: (childrenByParent.get(id) ?? []).map((c) => make(c.id, c.node, false, c.nested)),
  });

  if (hubId) return make(hubId, nodesById[hubId]!, true, false);
  return {
    id: ENTRY_ROOT_ID,
    entry,
    isHub: true,
    linkLabel: "",
    children: (childrenByParent.get(ENTRY_ROOT_ID) ?? []).map((c) => make(c.id, c.node, false, c.nested)),
  };
}

/** Computes 2D positions and wires for the wide-screen topology canvas. */
export function layoutTopology(root: TopoNode, clientToHubLabel: string): TopoLayout {
  const hubX = CLIENT.w + GAP_X;
  const colX = (depth: number) => hubX + depth * (CARD.w + GAP_X);

  const subtreeHeight = new Map<string, number>();
  const measure = (n: TopoNode): number => {
    if (n.children.length === 0) {
      subtreeHeight.set(n.id, CARD.h);
      return CARD.h;
    }
    let total = 0;
    for (let i = 0; i < n.children.length; i++) {
      if (i > 0) total += GAP_Y;
      total += measure(n.children[i]!);
    }
    const h = Math.max(CARD.h, total);
    subtreeHeight.set(n.id, h);
    return h;
  };

  const body = measure(root);
  const nodes: PlacedTopoNode[] = [];
  const edges: TopoEdge[] = [];
  let maxDepth = 0;

  const place = (n: TopoNode, depth: number, top: number) => {
    if (depth > maxDepth) maxDepth = depth;
    const span = subtreeHeight.get(n.id)!;
    const at: Box = { x: colX(depth), y: top + (span - CARD.h) / 2 };
    nodes.push({ id: n.id, node: n.node, entry: n.entry, isHub: n.isHub, depth, at });

    if (n.children.length === 0) return;
    let childrenTotal = 0;
    for (let i = 0; i < n.children.length; i++) {
      if (i > 0) childrenTotal += GAP_Y;
      childrenTotal += subtreeHeight.get(n.children[i]!.id)!;
    }
    let curY = top + (span - childrenTotal) / 2;
    for (const child of n.children) {
      const childSpan = subtreeHeight.get(child.id)!;
      const childY = curY + (childSpan - CARD.h) / 2;
      const childX = colX(depth + 1);
      edges.push({
        id: `${n.id}->${child.id}`,
        from: n.id,
        to: child.id,
        state: linkState(child.node!.state),
        label: child.linkLabel,
        wire: wire(at.x + CARD.w, at.y + CARD.h / 2, childX, childY + CARD.h / 2),
      });
      place(child, depth + 1, curY);
      curY += childSpan + GAP_Y;
    }
  };

  place(root, 0, HEAD);

  const client: Box = { x: 0, y: HEAD + (body - CLIENT.h) / 2 };
  const hubPlaced = nodes[0]!;
  edges.unshift({
    id: `client->${root.id}`,
    from: "client",
    to: root.id,
    state: "online",
    label: clientToHubLabel,
    wire: wire(CLIENT.w, client.y + CLIENT.h / 2, hubPlaced.at.x, hubPlaced.at.y + CARD.h / 2),
  });

  const columns: { title: string; x: number }[] = [
    { title: tr("This device"), x: 0 },
    { title: "Hub", x: colX(0) },
  ];
  if (maxDepth >= 1) columns.push({ title: tr("Machine"), x: colX(1) });
  if (maxDepth >= 2) columns.push({ title: tr("Sub-environment"), x: colX(2) });

  return {
    width: colX(maxDepth) + CARD.w,
    height: HEAD + body,
    client,
    nodes,
    edges,
    columns,
  };
}

/** Flattens the topology tree into depth-annotated rows for narrow screens. */
export function flattenTopology(root: TopoNode): FlatTopoRow[] {
  const out: FlatTopoRow[] = [];
  const walk = (n: TopoNode, depth: number) => {
    out.push({
      id: n.id,
      node: n.node,
      entry: n.entry,
      isHub: n.isHub,
      depth,
      linkLabel: n.linkLabel,
      state: n.node ? linkState(n.node.state) : "online",
    });
    for (const c of n.children) walk(c, depth + 1);
  };
  walk(root, 0);
  return out;
}
