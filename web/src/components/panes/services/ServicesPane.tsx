import { GlobeIcon, ServerIcon, SquareIcon } from "lucide-react";
import { useMemo, useState } from "react";

import type { ListeningPort } from "@tether/proto/node/v1/port";

import { openBrowserUrl } from "~/components/panes/browser/open";
import { PaneEmpty } from "~/components/panes/PaneEmpty";
import { PaneFrame } from "~/components/panes/PaneFrame";
import type { PaneProps } from "~/components/panes/registry";
import { Button } from "~/components/ui/button";
import { confirm } from "~/components/ui/confirm";
import { Spinner } from "~/components/ui/spinner";
import { nodeApi } from "~/rpc/client";
import { useNode } from "~/state/store";
import { attempt } from "~/state/toast";

import { portAddress, portNamed, portSecondaryLabel, sortListeningPorts, useListeningPorts } from "./usePorts";
import { tr } from "~/lib/i18n";

const EMPTY_WS: Record<string, { title: string }> = {};

export function ServicesPane({ scope, nodeId, workspace }: PaneProps) {
  const { ports, loading, error } = useListeningPorts(nodeId);
  const workspaces = useNode(nodeId)?.workspaces ?? EMPTY_WS;
  const sorted = useMemo(() => sortListeningPorts(ports, workspace.name), [ports, workspace.name]);
  const [busyKey, setBusyKey] = useState<string | null>(null);

  const openInBrowser = async (p: ListeningPort) => {
    const key = `open:${p.port}:${p.pid}`;
    setBusyKey(key);
    try {
      await openBrowserUrl(scope, nodeId, p.workspace || workspace.name, `http://127.0.0.1:${p.port}/`, {
        title: p.name,
      });
    } finally {
      setBusyKey(null);
    }
  };

  const stopPort = async (p: ListeningPort) => {
    const label = p.name && portNamed(p) ? `${p.name} (${portAddress(p)})` : portAddress(p);
    const ok = await confirm({
      title: tr("Stop {0}?", label),
      description: p.host
        ? tr("Sends a stop signal to process {0} (PID {1}) on {2}.", p.process || p.pid, p.pid, p.host)
        : tr("Sends a stop signal to process {0} (PID {1}).", p.process || p.pid, p.pid),
      action: tr("Stop"),
      destructive: true,
    });
    if (!ok) return;
    const key = `kill:${p.port}:${p.pid}`;
    setBusyKey(key);
    try {
      await attempt(tr("Couldn't stop the service"), () => nodeApi(nodeId).ports.killPort({ pid: p.pid, workspace: p.host ? p.workspace : "" }));
    } finally {
      setBusyKey(null);
    }
  };

  return (
    <PaneFrame scope={scope} kind="services">
      {error ? (
        <PaneEmpty icon={ServerIcon}>{error}</PaneEmpty>
      ) : loading ? (
        <div className="flex flex-1 items-center justify-center">
          <Spinner />
        </div>
      ) : sorted.length === 0 ? (
        <PaneEmpty icon={ServerIcon}>{tr("No dev servers are listening on this node")}</PaneEmpty>
      ) : (
        <ul aria-label={tr("Dev server list")} className="pane-scroll flex min-h-0 flex-1 flex-col divide-y divide-divider overflow-y-auto p-2">
          {sorted.map((p) => {
            const secondary = portSecondaryLabel(p, workspaces);
            const showPortSuffix = portNamed(p);
            const isMine = p.workspace === workspace.name;
            const opening = busyKey === `open:${p.port}:${p.pid}`;
            const killing = busyKey === `kill:${p.port}:${p.pid}`;
            return (
              <li
                key={`${p.port}-${p.pid}`}
                className="flex items-center gap-2 rounded-lg px-2.5 py-2 hover:bg-accent/50"
              >
                <div className="min-w-0 flex-1">
                  <div className="flex items-baseline gap-1.5">
                    <span className="truncate font-medium text-[13px] text-foreground">{p.name}</span>
                    {showPortSuffix && (
                      <span className="shrink-0 font-mono text-muted-foreground text-xs tabular-nums">{portAddress(p)}</span>
                    )}
                    {isMine && (
                      <span className="shrink-0 rounded bg-primary/12 px-1.5 py-0.5 font-medium text-[10px] text-primary">{tr("Current workspace")}</span>
                    )}
                  </div>
                  <div className="mt-0.5 flex items-center gap-2 text-[11px] text-muted-foreground">
                    <span className="truncate font-mono">{p.process || `PID ${p.pid}`}</span>
                    {secondary && <span className="ms-auto shrink-0 truncate">{secondary}</span>}
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    disabled={opening || killing}
                    onClick={() => void openInBrowser(p)}
                    className="gap-1"
                  >
                    {opening ? <Spinner className="size-3" /> : <GlobeIcon className="size-3" />}{tr("Open")}</Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    disabled={opening || killing}
                    onClick={() => void stopPort(p)}
                    className="gap-1 text-destructive hover:bg-destructive/10 hover:text-destructive"
                  >
                    {killing ? <Spinner className="size-3" /> : <SquareIcon className="size-3" />}{tr("Stop")}</Button>
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </PaneFrame>
  );
}
