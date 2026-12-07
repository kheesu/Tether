import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { NodeKind, NodeSchema, NodeState, type Node } from "@tether/proto/hub/v1/node";

import {
  buildTopology,
  CARD,
  CLIENT,
  ENTRY_ROOT_ID,
  flattenTopology,
  HEAD,
  layoutTopology,
  linkState,
  nodeLinkLabel,
  routeLabel,
  wire,
} from "./machinesLayout";

const defaultEntry = { title: "入口", origin: "https://hub.example.com" };

function makeNode(
  id: string,
  init: {
    title?: string;
    state?: NodeState;
    kind?: NodeKind;
    transport?: string;
    sshHost?: string;
    wslDistro?: string;
    entryHost?: boolean;
  } = {},
): Node {
  return create(NodeSchema, {
    name: `nodes/${id}`,
    title: id,
    state: NodeState.ONLINE,
    kind: NodeKind.SSH,
    transport: `ssh ${id}`,
    ...init,
  });
}

/** The node on the hub's own machine. */
function hubNode(id: string): Node {
  return makeNode(id, { kind: NodeKind.LOCAL, transport: "local", entryHost: true });
}

describe("buildTopology & layoutTopology", () => {
  it("builds a two-tier tree when only local and direct machines exist", () => {
    const nodes: Record<string, Node> = {
      "vps-89": hubNode("vps-89"),
      mac: makeNode("mac", { sshHost: "mac", kind: NodeKind.SSH }),
      home: makeNode("home", { kind: NodeKind.REVERSE, transport: "reverse" }),
    };
    const tree = buildTopology(nodes, ["vps-89", "mac", "home"], defaultEntry);
    expect(tree.children.map((c) => [c.id, c.linkLabel])).toEqual([
      ["mac", "SSH"],
      ["home", "← 主动接入"],
    ]);

    const layout = layoutTopology(tree, "Tailscale");
    expect(layout.columns.map((c) => c.title)).toEqual(["此设备", "Hub", "机器"]);
    expect(layout.edges.map((e) => [e.id, e.label])).toEqual([
      ["client->vps-89", "Tailscale"],
      ["vps-89->mac", "SSH"],
      ["vps-89->home", "← 主动接入"],
    ]);
    const body = 2 * CARD.h + 16;
    expect(layout.height).toBe(HEAD + body);
    expect(layout.client.y + CLIENT.h / 2).toBe(HEAD + body / 2);
  });

  it("nests remote Windows WSL distros as a third tier when their SSH host is also a node", () => {
    const nodes: Record<string, Node> = {
      mini: hubNode("mini"),
      win: makeNode("win", { sshHost: "win-pc", kind: NodeKind.SSH }),
      wsl1: makeNode("wsl1", { sshHost: "win-pc", wslDistro: "Ubuntu-24.04", kind: NodeKind.SSH }),
      wsl2: makeNode("wsl2", { sshHost: "win-pc", wslDistro: "Debian", kind: NodeKind.SSH }),
      orphanWsl: makeNode("orphanWsl", { sshHost: "other-win", wslDistro: "Ubuntu", kind: NodeKind.SSH }),
      localWsl: makeNode("localWsl", { sshHost: "", wslDistro: "Ubuntu-22.04", kind: NodeKind.SSH }),
    };
    const tree = buildTopology(nodes, ["mini", "win", "wsl1", "wsl2", "orphanWsl", "localWsl"], defaultEntry);
    expect(tree.children.map((c) => [c.id, c.linkLabel])).toEqual([
      ["win", "SSH"],
      ["orphanWsl", "SSH · WSL"],
      ["localWsl", "WSL"],
    ]);
    expect(tree.children[0]!.children.map((c) => [c.id, c.linkLabel])).toEqual([
      ["wsl1", "WSL"],
      ["wsl2", "WSL"],
    ]);

    const layout = layoutTopology(tree, "本机");
    expect(layout.columns.map((c) => c.title)).toEqual(["此设备", "Hub", "机器", "子环境"]);
    const wsl1Pos = layout.nodes.find((n) => n.id === "wsl1")!.at;
    const wsl2Pos = layout.nodes.find((n) => n.id === "wsl2")!.at;
    const winPos = layout.nodes.find((n) => n.id === "win")!.at;
    expect(wsl2Pos.y - wsl1Pos.y).toBe(CARD.h + 16);
    expect(winPos.y).toBe((wsl1Pos.y + wsl2Pos.y) / 2);

    // Narrow-screen flattened list preserves hierarchy depths and link labels.
    const rows = flattenTopology(tree);
    expect(rows.map((r) => [r.id, r.depth, r.linkLabel])).toEqual([
      ["mini", 0, ""],
      ["win", 1, "SSH"],
      ["wsl1", 2, "WSL"],
      ["wsl2", 2, "WSL"],
      ["orphanWsl", 1, "SSH · WSL"],
      ["localWsl", 1, "WSL"],
    ]);
  });

  it("omits remote columns when only the local hub node exists", () => {
    const tree = buildTopology({ mini: hubNode("mini") }, ["mini"], defaultEntry);
    const layout = layoutTopology(tree, "本机");
    expect(layout.columns.map((c) => c.title)).toEqual(["此设备", "Hub"]);
    expect(layout.nodes).toHaveLength(1);
  });

  it("roots the tree at the current entry with all machines underneath when no entryHost exists", () => {
    const nodes: Record<string, Node> = {
      mac: makeNode("mac", { sshHost: "mac", kind: NodeKind.SSH }),
      home: makeNode("home", { kind: NodeKind.REVERSE, transport: "reverse" }),
      win: makeNode("win", { sshHost: "win-pc", kind: NodeKind.SSH }),
      wsl: makeNode("wsl", { sshHost: "win-pc", wslDistro: "Ubuntu", kind: NodeKind.SSH }),
    };
    const entry = { title: "VPS 入口", origin: "https://vps.example.com" };
    const tree = buildTopology(nodes, ["mac", "home", "win", "wsl"], entry);
    expect(tree.id).toBe(ENTRY_ROOT_ID);
    expect(tree.node).toBeUndefined();
    expect(tree.entry).toEqual(entry);
    expect(tree.isHub).toBe(true);
    expect(tree.children.map((c) => [c.id, c.linkLabel])).toEqual([
      ["mac", "SSH"],
      ["home", "← 主动接入"],
      ["win", "SSH"],
    ]);
    expect(tree.children[2]!.children.map((c) => [c.id, c.linkLabel])).toEqual([["wsl", "WSL"]]);

    const layout = layoutTopology(tree, "HTTPS");
    expect(layout.columns.map((c) => c.title)).toEqual(["此设备", "Hub", "机器", "子环境"]);
    expect(layout.edges[0]).toMatchObject({ id: `client->${ENTRY_ROOT_ID}`, label: "HTTPS" });
    expect(flattenTopology(tree).map((r) => [r.id, r.depth, Boolean(r.node)])).toEqual([
      [ENTRY_ROOT_ID, 0, false],
      ["mac", 1, true],
      ["home", 1, true],
      ["win", 1, true],
      ["wsl", 2, true],
    ]);
  });
});

describe("wire and labels", () => {
  it("curves from source into straight run-in with centered pill", () => {
    const w = wire(100, 50, 400, 150);
    expect(w.d.startsWith("M100 50C")).toBe(true);
    expect(w.d.endsWith("L400 150")).toBe(true);
    expect(w.label.y).toBe(150);
    expect(w.label.x).toBeLessThan(400);
  });

  it("formats route, link, and state labels", () => {
    expect(routeLabel(new URL("http://localhost:5733/"))).toBe("本机");
    expect(routeLabel(new URL("https://mac.tail1234.ts.net:47900/"))).toBe("Tailscale");
    expect(routeLabel(new URL("https://code.example.com/"))).toBe("HTTPS");
    expect(nodeLinkLabel(makeNode("r", { kind: NodeKind.REVERSE, transport: "reverse" }), false)).toBe("← 主动接入");
    expect(linkState(NodeState.ONLINE)).toBe("online");
    expect(linkState(NodeState.CONNECTING)).toBe("connecting");
    expect(linkState(NodeState.OFFLINE)).toBe("offline");
  });
});
