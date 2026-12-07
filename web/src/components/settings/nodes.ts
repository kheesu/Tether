import { NodeState } from "@tether/proto/hub/v1/node";

import { useAppStore } from "~/state/store";

/** The ids of the machines that are online, in the sidebar's order. */
export function useOnlineNodes(): string[] {
  const nodes = useAppStore((s) => s.nodes);
  const order = useAppStore((s) => s.nodeOrder);
  return order.filter((id) => nodes[id]!.node.state === NodeState.ONLINE);
}

/** path with the home directory written as ~. */
export function tildePath(path: string, home: string | undefined): string {
  return home && (path === home || path.startsWith(`${home}/`)) ? `~${path.slice(home.length)}` : path;
}
