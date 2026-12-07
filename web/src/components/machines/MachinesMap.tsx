// Interactive machines topology view: wide-screen SVG tree canvas + narrow-screen indented list.
// Adapted from the t3code environments map (MIT License, see web/LICENSE-t3code).

import {
  AppWindowIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  GlobeIcon,
  MaximizeIcon,
  MinusIcon,
  MonitorIcon,
  PlusIcon,
  ServerIcon,
  type LucideIcon,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { NodeState, type Node } from "@trizano/proto/hub/v1/node";
import type { NodeHealth } from "@trizano/proto/node/v1/system";

import { PendingUpdateBadge } from "~/components/NodeUpdate";
import { Button } from "~/components/ui/button";
import { Spinner } from "~/components/ui/spinner";
import { desktopDeviceTitle, desktopVersion, isDesktop } from "~/lib/desktop";
import { formatBinaryRate, formatCompactUptime, percentOf, useNodeHealthStream } from "~/lib/health";
import { cn } from "~/lib/utils";
import { useAuth } from "~/state/auth";
import { useAppStore } from "~/state/store";

import {
  buildTopology,
  CARD,
  CLIENT,
  flattenTopology,
  layoutTopology,
  linkState,
  routeLabel,
  type Box,
  type EntryRoot,
  type FlatTopoRow,
  type LinkState,
  type TopoNode,
} from "./machinesLayout";
import { UsageBar } from "./TelemetryCharts";
import { tr, trx } from "~/lib/i18n";

const LINKS: Record<LinkState, { title: string; wire: string; width: number; dash?: string; pill: string; dot: string }> = {
  online: {
    title: tr("Online"),
    wire: "text-chart-usage",
    width: 1.75,
    pill: "border-chart-usage/70 font-medium text-foreground",
    dot: "bg-chart-usage",
  },
  connecting: {
    title: tr("Connecting"),
    wire: "text-warning",
    width: 1.25,
    dash: "1 4",
    pill: "border-warning/60 text-foreground",
    dot: "bg-warning",
  },
  offline: {
    title: tr("Offline"),
    wire: "text-muted-foreground/60",
    width: 1.25,
    dash: "4 4",
    pill: "border-dashed text-muted-foreground",
    dot: "bg-muted-foreground/50",
  },
};

const PAD = 20;
const FIT_MIN = 0.72;
const ZOOM_MIN = 0.45;
const ZOOM_MAX = 1.8;
const WIDE_BREAKPOINT = 720;

export function MachinesMap({ selectedId, onSelect }: { selectedId: string | null; onSelect: (id: string) => void }) {
  const stream = useAppStore((s) => s.stream);
  const order = useAppStore((s) => s.nodeOrder);
  const storeNodes = useAppStore((s) => s.nodes);
  const entries = useAppStore((s) => s.entries);
  const desktopState = useAppStore((s) => s.desktopState);

  const { currentOrigin, route } = useMemo(() => {
    if (!isDesktop()) {
      return { currentOrigin: window.location.origin, route: routeLabel(new URL(window.location.href)) };
    }
    if (!desktopState) return { currentOrigin: "", route: null };
    const active = desktopState.mode === "remote" ? desktopState.hubs.find((h) => h.id === desktopState.activeId) : undefined;
    if (desktopState.mode === "standalone" || !active) {
      return { currentOrigin: desktopState.standalone.url, route: tr("This machine") };
    }
    return { currentOrigin: active.currentOrigin, route: routeLabel(new URL(active.currentOrigin)) };
  }, [desktopState]);

  const entryRoot = useMemo<EntryRoot>(() => {
    const matched = entries.find((e) => e.origin === currentOrigin);
    return { title: matched?.title || tr("Entry"), origin: currentOrigin };
  }, [entries, currentOrigin]);

  const nodesById = useMemo(() => {
    const out: Record<string, Node> = {};
    for (const id of order) {
      const n = storeNodes[id]?.node;
      if (n) out[id] = n;
    }
    return out;
  }, [order, storeNodes]);

  const tree = useMemo(() => buildTopology(nodesById, order, entryRoot), [nodesById, order, entryRoot]);

  const containerRef = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const observer = new ResizeObserver(([entry]) => setWidth(entry!.contentRect.width));
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  if (stream === "connecting" && order.length === 0) {
    return (
      <section ref={containerRef} className="flex items-center justify-center gap-2 rounded-card border border-border bg-card py-12 text-muted-foreground text-sm">
        <Spinner className="size-4" />
        <span>{tr("Syncing the node topology…")}</span>
      </section>
    );
  }

  const narrow = width > 0 && width < WIDE_BREAKPOINT;

  return (
    <section ref={containerRef} className="overflow-hidden rounded-card border border-border bg-card">
      {narrow ? (
        <NarrowTopologyList tree={tree} selectedId={selectedId} onSelect={onSelect} route={route} />
      ) : (
        <WideTopologyCanvas tree={tree} width={width} route={route ?? ""} selectedId={selectedId} onSelect={onSelect} />
      )}
    </section>
  );
}

function WideTopologyCanvas({
  tree,
  width,
  route,
  selectedId,
  onSelect,
}: {
  tree: TopoNode;
  width: number;
  route: string;
  selectedId: string | null;
  onSelect: (id: string) => void;
}) {
  const layout = useMemo(() => layoutTopology(tree, route), [tree, route]);
  const [zoom, setZoom] = useState<number | null>(null);
  const fit = width > 0 ? Math.min(1, Math.max(FIT_MIN, (width - 2 * PAD) / layout.width)) : 1;
  const scale = zoom ?? fit;
  const overflows = layout.width * scale + 2 * PAD > width || zoom !== null;
  const drag = useRef<{ x: number; y: number; left: number; top: number } | null>(null);
  const zoomBy = (factor: number) => setZoom(Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, scale * factor)));

  return (
    <div>
      <div
        className={cn("overflow-auto", overflows && "cursor-grab active:cursor-grabbing")}
        onPointerDown={(e) => {
          if (!overflows || e.pointerType !== "mouse" || e.button !== 0) return;
          if ((e.target as Element).closest("button")) return;
          const f = e.currentTarget;
          drag.current = { x: e.clientX, y: e.clientY, left: f.scrollLeft, top: f.scrollTop };
          f.setPointerCapture(e.pointerId);
        }}
        onPointerMove={(e) => {
          const d = drag.current;
          if (!d) return;
          e.currentTarget.scrollLeft = d.left - (e.clientX - d.x);
          e.currentTarget.scrollTop = d.top - (e.clientY - d.y);
        }}
        onPointerUp={() => (drag.current = null)}
        onPointerCancel={() => (drag.current = null)}
        style={{
          backgroundImage: "radial-gradient(circle, var(--border) 1px, transparent 1.5px)",
          backgroundSize: `${24 * scale}px ${24 * scale}px`,
        }}
      >
        <div
          className="relative mx-auto"
          style={{ width: layout.width * scale + 2 * PAD, height: layout.height * scale + 2 * PAD }}
        >
          <div
            className="absolute origin-top-left"
            style={{ left: PAD, top: PAD, width: layout.width, height: layout.height, transform: `scale(${scale})` }}
          >
            {layout.columns.map((c) => (
              <p key={c.title} style={{ left: c.x }} className="absolute top-0 font-medium text-muted-foreground text-xs">
                {c.title}
              </p>
            ))}
            <svg width={layout.width} height={layout.height} className="absolute top-0 left-0 overflow-visible" fill="none" strokeLinecap="round">
              {layout.edges.map((e) => (
                <path
                  key={e.id}
                  d={e.wire.d}
                  stroke="currentColor"
                  strokeWidth={LINKS[e.state].width}
                  strokeDasharray={LINKS[e.state].dash}
                  className={LINKS[e.state].wire}
                />
              ))}
            </svg>
            <ClientCard at={layout.client} />
            {layout.nodes.map((placed) =>
              placed.node ? (
                <MachineCanvasCard
                  key={placed.id}
                  nodeId={placed.id}
                  node={placed.node}
                  at={placed.at}
                  hub={placed.isHub}
                  selected={placed.id === selectedId}
                  onSelect={() => onSelect(placed.id)}
                />
              ) : (
                <EntryCanvasCard key={placed.id} entry={placed.entry!} at={placed.at} />
              ),
            )}
            {layout.edges.map(
              (e) =>
                e.label && (
                  <span
                    key={e.id}
                    style={{ left: e.wire.label.x, top: e.wire.label.y }}
                    className={cn(
                      "pointer-events-none absolute -translate-x-1/2 -translate-y-1/2 whitespace-nowrap rounded-full border bg-background px-2 py-0.5 text-[11px] leading-4",
                      LINKS[e.state].pill,
                    )}
                  >
                    {e.label}
                  </span>
                ),
            )}
          </div>
        </div>
      </div>
      <div className="flex items-center justify-between gap-3 border-divider border-t px-3 py-1.5">
        <ul className="flex min-w-0 items-center gap-x-3 overflow-hidden whitespace-nowrap text-[11px] text-muted-foreground">
          {(Object.keys(LINKS) as LinkState[]).map((state) => (
            <li key={state} className="flex items-center gap-1.5">
              <svg aria-hidden viewBox="0 0 18 4" className={cn("h-1 w-4.5", LINKS[state].wire)}>
                <path d="M0 2H18" stroke="currentColor" strokeWidth={LINKS[state].width + 0.25} strokeDasharray={LINKS[state].dash} />
              </svg>
              {LINKS[state].title}
            </li>
          ))}
        </ul>
        <div className="flex shrink-0 items-center gap-1 rounded-lg border border-border/60 bg-popover/90 p-0.5 shadow-xs/5">
          <Button size="icon-xs" variant="ghost" aria-label={tr("Zoom out")} disabled={scale <= ZOOM_MIN} onClick={() => zoomBy(0.85)}>
            <MinusIcon />
          </Button>
          <Button size="icon-xs" variant="ghost" aria-label={tr("Zoom in")} disabled={scale >= ZOOM_MAX} onClick={() => zoomBy(1.2)}>
            <PlusIcon />
          </Button>
          <Button size="icon-xs" variant="ghost" aria-label={tr("Fit width")} disabled={zoom === null} onClick={() => setZoom(null)}>
            <MaximizeIcon />
          </Button>
        </div>
      </div>
    </div>
  );
}

function NarrowTopologyList({
  tree,
  selectedId,
  onSelect,
  route,
}: {
  tree: TopoNode;
  selectedId: string | null;
  onSelect: (id: string) => void;
  route: string | null;
}) {
  const rows = useMemo(() => flattenTopology(tree), [tree]);
  return (
    <div className="flex flex-col gap-2 p-3">
      {route && (
        <div className="flex items-center gap-2 px-1 text-[11px] text-muted-foreground">
          <span className="size-1.5 rounded-full bg-chart-usage" />
          <span>{trx("This device reaches the hub through {0}", route)}</span>
        </div>
      )}
      {rows.map((row) =>
        row.node ? (
          <NarrowMachineRow key={row.id} row={row} node={row.node} selected={row.id === selectedId} onSelect={() => onSelect(row.id)} />
        ) : (
          <NarrowEntryRow key={row.id} entry={row.entry!} />
        ),
      )}
    </div>
  );
}

function NarrowEntryRow({ entry }: { entry: EntryRoot }) {
  return (
    <div className="flex w-full flex-col gap-1 rounded-xl border border-border bg-background/70 p-3 text-left">
      <div className="flex items-center gap-2">
        <span className={cn("size-2 shrink-0 rounded-full", LINKS.online.dot)} />
        <span className="min-w-0 flex-1 truncate font-medium text-foreground text-sm">{entry.title}</span>
        <span className="rounded-sm bg-accent px-1.5 py-0.5 text-[10px] text-muted-foreground">{tr("Entry")}</span>
      </div>
      {entry.origin && <p className="truncate font-mono text-muted-foreground text-xs">{entry.origin}</p>}
    </div>
  );
}

function NarrowMachineRow({
  row,
  node,
  selected,
  onSelect,
}: {
  row: FlatTopoRow;
  node: Node;
  selected: boolean;
  onSelect: () => void;
}) {
  const online = node.state === NodeState.ONLINE;
  const { health } = useNodeHealthStream(row.id, online, false);
  const current = health ?? node.info?.health;

  return (
    <div style={{ paddingLeft: row.depth * 18 }} className="relative">
      {row.depth > 0 && (
        <span
          aria-hidden
          style={{ left: (row.depth - 1) * 18 + 8 }}
          className="absolute top-0 bottom-0 w-px bg-border"
        />
      )}
      <button
        type="button"
        onClick={onSelect}
        className={cn(
          "flex w-full cursor-pointer flex-col gap-2 rounded-xl border bg-background/70 p-3 text-left transition-colors hover:bg-accent/40",
          selected ? "border-primary ring-1 ring-primary" : row.state === "offline" ? "border-foreground/20 border-dashed" : "border-border",
        )}
      >
        <div className="flex items-center gap-2">
          <span className={cn("size-2 shrink-0 rounded-full", LINKS[row.state].dot)} />
          <span className="min-w-0 flex-1 truncate font-medium text-foreground text-sm">{node.title}</span>
          {row.isHub && <span className="rounded-sm bg-accent px-1.5 py-0.5 text-[10px] text-muted-foreground">Hub</span>}
          <PendingUpdateBadge node={node} />
          {row.linkLabel && (
            <span className={cn("rounded-full border bg-background px-2 py-0.5 text-[10px]", LINKS[row.state].pill)}>
              {row.linkLabel}
            </span>
          )}
          {online && current && current.uptimeSeconds > 0n && (
            <span className="shrink-0 font-mono text-[11px] text-muted-foreground tabular-nums">
              {formatCompactUptime(current.uptimeSeconds)}
            </span>
          )}
        </div>
        {online ? (
          current && current.memTotalBytes > 0n ? (
            <CardMeters health={current} />
          ) : (
            <p className="text-[11px] text-muted-foreground">{tr("Collecting telemetry…")}</p>
          )
        ) : (
          <p className="truncate text-muted-foreground text-xs">
            {row.state === "connecting" ? `${node.phase || tr("Connecting")}…` : node.error || tr("Offline")}
          </p>
        )}
      </button>
    </div>
  );
}

function ClientCard({ at }: { at: Box }) {
  const me = useAuth((s) => s.me);
  const desktop = isDesktop();
  const title = me?.title ?? (desktop ? desktopDeviceTitle() : tr("This browser"));
  const Icon: LucideIcon = desktop ? AppWindowIcon : GlobeIcon;
  return (
    <div
      style={{ left: at.x, top: at.y, width: CLIENT.w, height: CLIENT.h }}
      title={title}
      className="absolute flex items-center gap-2.5 rounded-xl border border-border bg-card px-3 shadow-xs/5"
    >
      <span className="relative flex size-8 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
        <Icon className="size-4" />
        <span className="absolute -right-0.5 -bottom-0.5 size-2 rounded-full bg-chart-usage ring-2 ring-card" />
      </span>
      <div className="min-w-0 flex-1">
        <div className="truncate font-medium text-foreground text-xs">{title}</div>
        <div className="truncate text-[11px] text-muted-foreground">
          {desktop ? tr("Desktop {0}", desktopVersion() ?? "") : tr("Browser")}
        </div>
      </div>
    </div>
  );
}

function EntryCanvasCard({ entry, at }: { entry: EntryRoot; at: Box }) {
  return (
    <div
      style={{ left: at.x, top: at.y, width: CARD.w, height: CARD.h }}
      title={entry.origin || entry.title}
      className="absolute flex flex-col justify-center gap-2 rounded-xl border border-border bg-card px-3 py-2.5 text-left shadow-xs/5"
    >
      <div className="flex min-w-0 items-center gap-2">
        <span className="relative flex size-7 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
          <ServerIcon className="size-3.5" />
          <span className={cn("absolute -right-0.5 -bottom-0.5 size-2 rounded-full ring-2 ring-card", LINKS.online.dot)} />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            <span className="truncate font-medium text-foreground text-xs">{entry.title}</span>
            <span className="shrink-0 rounded-sm bg-accent px-1 text-[10px] text-muted-foreground leading-4">{tr("Entry")}</span>
          </div>
          {entry.origin && <div className="truncate font-mono text-[10px] text-muted-foreground">{entry.origin}</div>}
        </div>
      </div>
    </div>
  );
}

function MachineCanvasCard({
  nodeId,
  node,
  at,
  hub,
  selected,
  onSelect,
}: {
  nodeId: string;
  node: Node;
  at: Box;
  hub?: boolean;
  selected: boolean;
  onSelect: () => void;
}) {
  const state = linkState(node.state);
  const online = state === "online";
  const { health } = useNodeHealthStream(nodeId, online, false);
  const current = health ?? node.info?.health;
  const info = node.info;
  const Icon: LucideIcon = hub ? ServerIcon : info?.os === "linux" ? ServerIcon : MonitorIcon;

  let sub: ReactNode;
  if (online) {
    sub = current && current.uptimeSeconds > 0n ? tr("Run {0}", formatCompactUptime(current.uptimeSeconds)) : `${info?.os ?? ""}/${info?.arch ?? ""}`;
  } else if (state === "connecting") {
    sub = `${node.phase || tr("Connecting")}…`;
  } else {
    sub = <span className="text-destructive-foreground">{node.error || tr("Offline")}</span>;
  }

  return (
    <button
      type="button"
      onClick={onSelect}
      style={{ left: at.x, top: at.y, width: CARD.w, height: CARD.h }}
      aria-pressed={selected}
      className={cn(
        "absolute flex cursor-pointer flex-col justify-between rounded-xl border bg-card px-3 py-2.5 text-left shadow-xs/5 outline-none transition-all hover:border-border-strong focus-visible:ring-2 focus-visible:ring-ring",
        selected
          ? "border-primary ring-2 ring-primary/80"
          : state === "offline"
            ? "border-foreground/25 border-dashed"
            : "border-border",
      )}
    >
      <div className="flex min-w-0 items-center gap-2">
        <span className="relative flex size-7 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
          <Icon className="size-3.5" />
          {state === "connecting" ? (
            <Spinner className="absolute -right-1 -bottom-1 size-3 rounded-full bg-card" />
          ) : (
            <span className={cn("absolute -right-0.5 -bottom-0.5 size-2 rounded-full ring-2 ring-card", LINKS[state].dot)} />
          )}
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            <span className="truncate font-medium text-foreground text-xs">{node.title}</span>
            {hub && <span className="shrink-0 rounded-sm bg-accent px-1 text-[10px] text-muted-foreground leading-4">{tr("This machine")}</span>}
            <PendingUpdateBadge node={node} />
          </div>
          <div className="truncate font-mono text-[10px] text-muted-foreground tabular-nums">{sub}</div>
        </div>
      </div>

      {online && current && current.memTotalBytes > 0n ? (
        <CardMeters health={current} compact />
      ) : (
        <div className="truncate text-[10px] text-muted-foreground">
          {online ? tr("Collecting telemetry…") : node.transport}
        </div>
      )}
    </button>
  );
}

function CardMeters({ health, compact = false }: { health: NodeHealth; compact?: boolean }) {
  const cpuPct = Math.min(100, Math.max(0, Math.round(health.cpuPercent)));
  const memPct = percentOf(health.memUsedBytes, health.memTotalBytes);
  const diskPct = percentOf(health.diskUsedBytes, health.diskTotalBytes);
  const hasNet = health.netRxBytesPerSec > 0 || health.netTxBytesPerSec > 0;

  return (
    <div className="flex flex-col gap-1.5 font-mono tabular-nums">
      <div className="grid grid-cols-3 gap-2">
        <MiniMeter label="CPU" pct={cpuPct} />
        <MiniMeter label={tr("RAM")} pct={memPct} />
        <MiniMeter label={tr("Disk")} pct={diskPct} />
      </div>
      {!compact && hasNet && (
        <div className="flex items-center gap-3 text-[10px] text-muted-foreground">
          <span className="inline-flex items-center gap-0.5">
            <ArrowDownIcon className="size-2.5 text-chart-net-down" />
            {formatBinaryRate(health.netRxBytesPerSec)}
          </span>
          <span className="inline-flex items-center gap-0.5">
            <ArrowUpIcon className="size-2.5 text-chart-net-up" />
            {formatBinaryRate(health.netTxBytesPerSec)}
          </span>
        </div>
      )}
    </div>
  );
}

function MiniMeter({ label, pct }: { label: string; pct: number }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <div className="flex items-baseline justify-between gap-1 text-[10px] leading-none">
        <span className="text-muted-foreground">{label}</span>
        <span className="text-foreground/85">{pct}%</span>
      </div>
      <UsageBar pct={pct} className="h-1" />
    </div>
  );
}
