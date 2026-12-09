import { ConnectError } from "@connectrpc/connect";
import { useEffect, useState } from "react";

import type { ListeningPort } from "@tether/proto/node/v1/port";

import { nodeApi } from "~/rpc/client";

export function useListeningPorts(nodeId: string): {
  ports: ListeningPort[];
  loading: boolean;
  error: string | null;
} {
  const [ports, setPorts] = useState<ListeningPort[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const abort = new AbortController();
    setLoading(true);
    setError(null);
    void (async () => {
      try {
        for await (const res of nodeApi(nodeId).ports.watchPorts({}, { signal: abort.signal })) {
          setPorts(res.ports);
          setLoading(false);
          setError(null);
        }
      } catch (err) {
        if (abort.signal.aborted) return;
        setLoading(false);
        setError(ConnectError.from(err).rawMessage);
      }
    })();
    return () => abort.abort();
  }, [nodeId]);

  return { ports, loading, error };
}

/** Sorts ports so those belonging to currentWorkspace come first, then by port ascending. */
export function sortListeningPorts(ports: ListeningPort[], currentWorkspace: string): ListeningPort[] {
  return [...ports].sort((a, b) => {
    const aMine = a.workspace === currentWorkspace ? 0 : 1;
    const bMine = b.workspace === currentWorkspace ? 0 : 1;
    if (aMine !== bMine) return aMine - bMine;
    return a.port - b.port;
  });
}

/** Right-hand secondary label: matched workspace title, or the final directory segment of cwd. */
/** Where the server listens: `:port` on the node, `host:port` on a remote workspace's host. */
export function portAddress(port: ListeningPort): string {
  return port.host ? `${port.host}:${port.remotePort}` : `:${port.port}`;
}

/** Whether the name says more than the address the server's port was named after. */
export function portNamed(port: ListeningPort): boolean {
  return port.name !== `:${port.host ? port.remotePort : port.port}`;
}

export function portSecondaryLabel(
  port: ListeningPort,
  workspaces: Record<string, { title: string }>,
): string {
  if (port.workspace && workspaces[port.workspace]) {
    return workspaces[port.workspace]!.title;
  }
  if (!port.cwd) return "";
  const trimmed = port.cwd.replace(/\/+$/, "");
  const idx = trimmed.lastIndexOf("/");
  return idx >= 0 ? trimmed.slice(idx + 1) : trimmed;
}
