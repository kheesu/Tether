// Read-only machines topology & live host telemetry overview (/machines).
// Machine add/remove stays exclusively in Settings -> Machines.

import { ServerIcon, Settings2Icon } from "lucide-react";
import { useEffect, useState } from "react";

import { NodeState } from "@trizano/proto/hub/v1/node";

import { IdeButton } from "~/components/ide/IdeButton";
import { useOpenSettings } from "~/components/settings/navigation";
import { Button } from "~/components/ui/button";
import { SidebarTrigger, useSidebar } from "~/components/ui/sidebar";
import { useSidebarSwipe } from "~/hooks/useSwipeDrawers";
import { hasCustomTitleBar, onDesktopDragMouseDown } from "~/lib/desktop";
import { cn } from "~/lib/utils";
import { useAppStore } from "~/state/store";

import { MachinesMap } from "./MachinesMap";
import { NodeTelemetryDetail } from "./NodeTelemetryDetail";
import { tr, trx } from "~/lib/i18n";

export function MachinesView() {
  const nodes = useAppStore((s) => s.nodes);
  const nodeOrder = useAppStore((s) => s.nodeOrder);
  const openSettings = useOpenSettings();
  const { open: sidebarOpen, isMobile } = useSidebar();
  const [page, setPage] = useState<HTMLDivElement | null>(null);
  useSidebarSwipe(page);

  const [selectedId, setSelectedId] = useState<string | null>(null);

  // Auto-select the first online node (typically local) when nothing is selected or the selected node was removed.
  useEffect(() => {
    if (selectedId && nodes[selectedId]) return;
    const firstOnline = nodeOrder.find((id) => nodes[id]?.node.state === NodeState.ONLINE);
    setSelectedId(firstOnline ?? nodeOrder[0] ?? null);
  }, [selectedId, nodes, nodeOrder]);

  const onlineCount = nodeOrder.filter((id) => nodes[id]?.node.state === NodeState.ONLINE).length;
  const selectedNode = selectedId ? nodes[selectedId]?.node : undefined;

  const sidebarAway = isMobile || !sidebarOpen;
  const titleBar = hasCustomTitleBar();

  return (
    <div ref={setPage} className="flex min-h-0 flex-1 flex-col bg-background">
      <header
        data-drag-region={titleBar ? "" : undefined}
        onMouseDown={titleBar ? onDesktopDragMouseDown : undefined}
        className={cn(
          "glass-header hairline-b flex h-(--workspace-topbar-height) shrink-0 items-center gap-2 border-divider border-b px-3 sm:px-4",
          titleBar && sidebarAway && "titlebar-inset-start",
          titleBar && "titlebar-inset-end",
        )}
      >
        {sidebarAway && <SidebarTrigger className="size-7 text-muted-foreground hover:text-foreground" />}
        <ServerIcon className="size-4 shrink-0 text-chart-usage" />
        <h1 className="font-medium text-sm">{tr("Machines")}</h1>
        {nodeOrder.length > 0 && (
          <span className="inline-flex items-center gap-1.5 rounded-full border border-border bg-card px-2 py-0.5 font-mono text-[11px] text-muted-foreground tabular-nums">
            <span className={cn("size-1.5 rounded-full", onlineCount > 0 ? "bg-chart-usage" : "bg-muted-foreground/40")} />{trx("{0}/{1} online", onlineCount, nodeOrder.length)}</span>
        )}
        <div className="ms-auto flex items-center gap-1.5">
          <Button variant="outline" size="xs" onClick={() => openSettings("machines")}>
            <Settings2Icon className="size-3.5" />
            <span>{tr("Manage machines")}</span>
          </Button>
          {!isMobile && <IdeButton />}
        </div>
      </header>

      <div className="pane-scroll min-h-0 flex-1 overflow-y-auto px-4 py-5 sm:px-8">
        <div className="mx-auto flex w-full max-w-6xl flex-col gap-5">
          <MachinesMap selectedId={selectedId} onSelect={setSelectedId} />
          {selectedId && selectedNode && <NodeTelemetryDetail key={selectedId} nodeId={selectedId} node={selectedNode} />}
        </div>
      </div>
    </div>
  );
}
