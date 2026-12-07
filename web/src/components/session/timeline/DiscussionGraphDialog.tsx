import { Dialog as DialogPrimitive } from "@base-ui/react/dialog";
import { useNavigate } from "@tanstack/react-router";
import { ArrowUpRightIcon, GitForkIcon, LocateFixedIcon, Maximize2Icon, MinusIcon, PlusIcon, XIcon } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";

import type { DiscussionGraph, GraphEdge, GraphNode } from "@trizano/proto/node/v1/item";

import { AgentIcon } from "~/components/AgentIcon";
import { Button } from "~/components/ui/button";
import { Dialog, DialogBackdrop, DialogPortal, DialogTitle } from "~/components/ui/dialog";
import { sessionIdOf } from "~/state/store";
import { tr, trx } from "~/lib/i18n";

const CANVAS_PAD = 24;
const MIN_SCALE = 0.25;
const MAX_SCALE = 3;
const INITIAL_MAX_SCALE = 1.15;
const NARROW_WIDTH_PX = 640;
const NARROW_MIN_INITIAL_SCALE = 0.7;
const DESKTOP_FIT_ALL_MIN_SCALE = 0.6;
const DRAG_THRESHOLD_PX = 5;

interface ViewportTransform {
  tx: number;
  ty: number;
  scale: number;
}

function clamp(v: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, v));
}

function fitTransform(graph: DiscussionGraph, vw: number, vh: number): ViewportTransform {
  const contentW = Math.max(graph.width, 1) + CANVAS_PAD * 2;
  const contentH = Math.max(graph.height, 1) + CANVAS_PAD * 2;
  const fitW = vw / contentW;
  if (vw < NARROW_WIDTH_PX) {
    const scale = clamp(
      Math.min(Math.max(fitW, NARROW_MIN_INITIAL_SCALE), INITIAL_MAX_SCALE),
      MIN_SCALE,
      MAX_SCALE,
    );
    return { tx: CANVAS_PAD * scale, ty: CANVAS_PAD * scale, scale };
  }
  const fitAll = Math.min(fitW, vh / contentH);
  if (fitAll >= DESKTOP_FIT_ALL_MIN_SCALE) {
    const scale = clamp(Math.min(fitAll, INITIAL_MAX_SCALE), MIN_SCALE, MAX_SCALE);
    const tx = contentW * scale < vw ? (vw - contentW * scale) / 2 + CANVAS_PAD * scale : CANVAS_PAD * scale;
    const ty = contentH * scale < vh ? (vh - contentH * scale) / 2 + CANVAS_PAD * scale : CANVAS_PAD * scale;
    return { tx, ty, scale };
  }
  const scale = clamp(Math.min(fitW, INITIAL_MAX_SCALE), MIN_SCALE, MAX_SCALE);
  const tx = contentW * scale < vw ? (vw - contentW * scale) / 2 + CANVAS_PAD * scale : CANVAS_PAD * scale;
  return { tx, ty: CANVAS_PAD * scale, scale };
}

function useCoarsePointer(): boolean {
  const [coarse, setCoarse] = useState(
    () => typeof window !== "undefined" && window.matchMedia("(pointer: coarse)").matches,
  );
  useEffect(() => {
    const mq = window.matchMedia("(pointer: coarse)");
    const update = () => setCoarse(mq.matches);
    update();
    mq.addEventListener("change", update);
    return () => mq.removeEventListener("change", update);
  }, []);
  return coarse;
}

/** Rough visual character-unit width for sizing and truncating SVG labels. */
function visualUnits(text: string): number {
  let units = 0;
  for (const ch of text) units += ch.charCodeAt(0) > 0x2e7f ? 1.85 : 1;
  return units;
}

function truncateText(text: string, maxPx: number, charPx: number): string {
  const budget = Math.max(2, Math.floor(maxPx / charPx));
  let units = 0;
  let out = "";
  for (const ch of text) {
    const w = ch.charCodeAt(0) > 0x2e7f ? 1.85 : 1;
    if (units + w > budget) return `${out.trimEnd()}…`;
    units += w;
    out += ch;
  }
  return text;
}

interface EdgePath {
  key: string;
  edge: GraphEdge;
  d: string;
  arrowPoints?: string;
  labelPos?: { x: number; y: number };
}

function buildEdgePath(
  edge: GraphEdge,
  idx: number,
  nodeById: Map<string, GraphNode>,
  allNodes: readonly GraphNode[],
): EdgePath | null {
  const from = nodeById.get(edge.from);
  const to = nodeById.get(edge.to);
  if (!from || !to) return null;

  const key = `${edge.kind}:${edge.from}:${edge.to}:${idx}`;
  if (edge.kind === "tree") {
    const x1 = from.x + from.w;
    const y1 = from.y + from.h / 2;
    const x2 = to.x;
    const y2 = to.y + to.h / 2;
    const midX = (x1 + x2) / 2;
    return {
      key,
      edge,
      d: `M ${x1} ${y1} C ${midX} ${y1}, ${midX} ${y2}, ${x2} ${y2}`,
    };
  }

  // Cross edges (reply / link / advance) arc cleanly out to the right of any intermediate boxes.
  const x1 = from.x + from.w;
  const y1 = from.y + from.h / 2;
  const x2 = to.x + to.w;
  const y2 = to.y + to.h / 2;
  const yMin = Math.min(y1, y2);
  const yMax = Math.max(y1, y2);
  let baseRight = Math.max(x1, x2);
  for (const n of allNodes) {
    if (n.y + n.h > yMin && n.y < yMax) {
      baseRight = Math.max(baseRight, n.x + n.w);
    }
  }
  const dy = Math.abs(y2 - y1);
  // Stays inside the right margin the node reserves (layout.go: min(160, 48 + 0.14 * span)).
  const bow = Math.min(140, 28 + dy * 0.14);
  const cx = baseRight + bow;
  const d = `M ${x1} ${y1} C ${cx} ${y1}, ${cx} ${y2}, ${x2} ${y2}`;
  const apexX = 0.125 * x1 + 0.75 * cx + 0.125 * x2;
  const apexY = (y1 + y2) / 2;
  const arrowPoints = `${x2},${y2} ${x2 + 7},${y2 - 3.5} ${x2 + 7},${y2 + 3.5}`;
  return {
    key,
    edge,
    d,
    arrowPoints,
    ...(edge.label ? { labelPos: { x: apexX, y: apexY } } : {}),
  };
}

function edgeStroke(kind: string): { color: string; width: number; dash?: string } {
  switch (kind) {
    case "reply":
      return { color: "color-mix(in srgb, var(--muted-foreground) 68%, transparent)", width: 1.5, dash: "5 4" };
    case "link":
      return { color: "var(--info)", width: 1.6 };
    case "advance":
      return { color: "var(--clay)", width: 2.2 };
    default:
      return { color: "var(--border-strong)", width: 1.5 };
  }
}

interface NodeStyle {
  fill: string;
  stroke: string;
  strokeWidth: number;
  strokeDash?: string;
  opacity: number;
  titleColor: string;
  subtitleColor: string;
  badge?: { text: string; fill: string; stroke: string; textColor: string };
  pulsing: boolean;
}

function nodeVisualStyle(node: GraphNode): NodeStyle {
  let fill = "var(--card)";
  let stroke = "var(--border-strong)";
  let strokeWidth = 1.25;
  let strokeDash: string | undefined;

  switch (node.kind) {
    case "topic":
      fill = "color-mix(in srgb, var(--clay) 10%, var(--card))";
      stroke = "color-mix(in srgb, var(--clay) 42%, var(--border))";
      strokeWidth = 1.5;
      break;
    case "stage":
      fill = "var(--accent)";
      stroke = "var(--border-strong)";
      break;
    case "group":
      fill = "color-mix(in srgb, var(--muted) 65%, var(--card))";
      stroke = "var(--border-strong)";
      strokeDash = "4 3";
      break;
    case "ask_user":
      fill = "var(--warning-surface)";
      stroke = "var(--warning)";
      strokeWidth = 1.5;
      break;
    default:
      break;
  }

  let opacity = 1;
  let pulsing = false;
  let badge: NodeStyle["badge"];

  switch (node.state) {
    case "active":
      stroke = "var(--clay)";
      strokeWidth = 2.2;
      strokeDash = undefined;
      pulsing = true;
      break;
    case "failed":
      fill = "var(--error-surface)";
      stroke = "var(--destructive)";
      strokeWidth = 1.8;
      strokeDash = undefined;
      badge = {
        text: tr("Failed"),
        fill: "color-mix(in srgb, var(--destructive) 16%, var(--card))",
        stroke: "color-mix(in srgb, var(--destructive) 45%, transparent)",
        textColor: "var(--destructive-foreground)",
      };
      break;
    case "winner":
      fill = "var(--success-surface)";
      stroke = "var(--success)";
      strokeWidth = 2.2;
      strokeDash = undefined;
      badge = {
        text: tr("Winner"),
        fill: "color-mix(in srgb, var(--success) 16%, var(--card))",
        stroke: "color-mix(in srgb, var(--success) 45%, transparent)",
        textColor: "var(--success-foreground)",
      };
      break;
    case "eliminated":
      opacity = 0.48;
      break;
    case "highlight":
      fill = "color-mix(in srgb, var(--clay) 12%, var(--card))";
      stroke = "var(--clay)";
      strokeWidth = 2.2;
      strokeDash = undefined;
      break;
    default:
      break;
  }

  return {
    fill,
    stroke,
    strokeWidth,
    ...(strokeDash ? { strokeDash } : {}),
    opacity,
    titleColor: "var(--foreground)",
    subtitleColor: "var(--muted-foreground)",
    ...(badge ? { badge } : {}),
    pulsing,
  };
}

/**
 * Interactive full-tree dialog rendered with SVG, supporting mouse/touch pan,
 * wheel pan, Ctrl/Cmd+wheel and two-finger pinch zoom, timeline jump, and child
 * session navigation.
 */
export function DiscussionGraphDialog({
  open,
  onOpenChange,
  graph,
  title = tr("Discussion tree"),
  nodeId,
  onJumpToItem,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  graph: DiscussionGraph;
  title?: string;
  nodeId?: string;
  onJumpToItem?: (itemId: string) => void;
}) {
  const navigate = useNavigate();
  const coarse = useCoarsePointer();

  const [canvasEl, setCanvasEl] = useState<HTMLDivElement | null>(null);
  const [viewport, setViewport] = useState({ width: 0, height: 0 });
  const [xf, setXf] = useState<ViewportTransform>({ tx: CANVAS_PAD, ty: CANVAS_PAD, scale: 1 });
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const fittedForOpenRef = useRef(false);

  // Active pointers for single-finger pan and two-finger pinch zoom.
  const pointersRef = useRef(new Map<number, { x: number; y: number }>());
  const pinchRef = useRef<{ dist: number; mx: number; my: number } | null>(null);
  const dragDistRef = useRef(0);
  const draggingRef = useRef(false);
  const capturedPointerRef = useRef<number | null>(null);

  useEffect(() => {
    if (!open) {
      fittedForOpenRef.current = false;
      pointersRef.current.clear();
      pinchRef.current = null;
      setSelectedNodeId(null);
      return;
    }
    if (!canvasEl) return;
    const updateSize = () => {
      const rect = canvasEl.getBoundingClientRect();
      if (rect.width > 0 && rect.height > 0) {
        setViewport({ width: rect.width, height: rect.height });
      }
    };
    updateSize();
    const ro = new ResizeObserver(updateSize);
    ro.observe(canvasEl);
    return () => ro.disconnect();
  }, [open, canvasEl]);

  useEffect(() => {
    if (!open || fittedForOpenRef.current || viewport.width <= 0 || viewport.height <= 0) return;
    fittedForOpenRef.current = true;
    setXf(fitTransform(graph, viewport.width, viewport.height));
  }, [open, viewport.width, viewport.height, graph]);

  // Plain wheel pans the canvas; Ctrl/Cmd+wheel (including trackpad pinch) zooms around the cursor.
  useEffect(() => {
    if (!open || !canvasEl) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      if (e.ctrlKey || e.metaKey) {
        const rect = canvasEl.getBoundingClientRect();
        const mx = e.clientX - rect.left;
        const my = e.clientY - rect.top;
        const sensitivity = Math.abs(e.deltaY) < 40 ? 0.008 : 0.002;
        const factor = Math.exp(-e.deltaY * sensitivity);
        setXf((prev) => {
          const nextScale = clamp(prev.scale * factor, MIN_SCALE, MAX_SCALE);
          const ratio = nextScale / prev.scale;
          return {
            scale: nextScale,
            tx: mx - (mx - prev.tx) * ratio,
            ty: my - (my - prev.ty) * ratio,
          };
        });
        return;
      }
      const dx = e.shiftKey && e.deltaX === 0 ? e.deltaY : e.deltaX;
      const dy = e.shiftKey && e.deltaX === 0 ? 0 : e.deltaY;
      setXf((prev) => ({ ...prev, tx: prev.tx - dx, ty: prev.ty - dy }));
    };
    canvasEl.addEventListener("wheel", onWheel, { passive: false });
    return () => canvasEl.removeEventListener("wheel", onWheel);
  }, [open, canvasEl]);

  const zoomAtCenter = useCallback(
    (factor: number) => {
      const cx = viewport.width / 2;
      const cy = viewport.height / 2;
      setXf((prev) => {
        const nextScale = clamp(prev.scale * factor, MIN_SCALE, MAX_SCALE);
        const ratio = nextScale / prev.scale;
        return {
          scale: nextScale,
          tx: cx - (cx - prev.tx) * ratio,
          ty: cy - (cy - prev.ty) * ratio,
        };
      });
    },
    [viewport.width, viewport.height],
  );

  const resetFit = useCallback(() => {
    if (viewport.width <= 0 || viewport.height <= 0) return;
    setXf(fitTransform(graph, viewport.width, viewport.height));
  }, [graph, viewport.width, viewport.height]);

  const onPointerDown = (e: ReactPointerEvent<SVGSVGElement>) => {
    if (e.button !== 0 && e.pointerType === "mouse") return;
    pointersRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pointersRef.current.size === 1) {
      dragDistRef.current = 0;
      draggingRef.current = false;
      pinchRef.current = null;
    } else if (pointersRef.current.size === 2 && canvasEl) {
      const [p1, p2] = Array.from(pointersRef.current.values());
      const rect = canvasEl.getBoundingClientRect();
      pinchRef.current = {
        dist: Math.hypot(p2!.x - p1!.x, p2!.y - p1!.y),
        mx: (p1!.x + p2!.x) / 2 - rect.left,
        my: (p1!.y + p2!.y) / 2 - rect.top,
      };
      draggingRef.current = true;
      e.currentTarget.setPointerCapture(e.pointerId);
      capturedPointerRef.current = e.pointerId;
    }
  };

  const onPointerMove = (e: ReactPointerEvent<SVGSVGElement>) => {
    const prev = pointersRef.current.get(e.pointerId);
    if (!prev) return;
    pointersRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });

    if (pointersRef.current.size === 1) {
      const dx = e.clientX - prev.x;
      const dy = e.clientY - prev.y;
      dragDistRef.current += Math.hypot(dx, dy);
      if (!draggingRef.current && dragDistRef.current > DRAG_THRESHOLD_PX) {
        draggingRef.current = true;
        e.currentTarget.setPointerCapture(e.pointerId);
        capturedPointerRef.current = e.pointerId;
      }
      if (draggingRef.current) {
        setXf((cur) => ({ ...cur, tx: cur.tx + dx, ty: cur.ty + dy }));
      }
      return;
    }

    if (pointersRef.current.size === 2 && pinchRef.current && canvasEl) {
      const [p1, p2] = Array.from(pointersRef.current.values());
      const rect = canvasEl.getBoundingClientRect();
      const dist = Math.hypot(p2!.x - p1!.x, p2!.y - p1!.y);
      const mx = (p1!.x + p2!.x) / 2 - rect.left;
      const my = (p1!.y + p2!.y) / 2 - rect.top;
      const prevPinch = pinchRef.current;
      if (prevPinch.dist > 1) {
        const factor = dist / prevPinch.dist;
        setXf((cur) => {
          const nextScale = clamp(cur.scale * factor, MIN_SCALE, MAX_SCALE);
          const ratio = nextScale / cur.scale;
          return {
            scale: nextScale,
            tx: mx - (prevPinch.mx - cur.tx) * ratio,
            ty: my - (prevPinch.my - cur.ty) * ratio,
          };
        });
      }
      pinchRef.current = { dist, mx, my };
    }
  };

  const endPointer = (e: ReactPointerEvent<SVGSVGElement>) => {
    pointersRef.current.delete(e.pointerId);
    if (capturedPointerRef.current === e.pointerId) {
      if (e.currentTarget.hasPointerCapture(e.pointerId)) {
        e.currentTarget.releasePointerCapture(e.pointerId);
      }
      capturedPointerRef.current = null;
    }
    if (pointersRef.current.size < 2) {
      pinchRef.current = null;
    }
  };

  const { nodeById, treeEdges, crossEdges } = useMemo(() => {
    const byId = new Map(graph.nodes.map((n) => [n.id, n]));
    const tree: EdgePath[] = [];
    const cross: EdgePath[] = [];
    graph.edges.forEach((edge, idx) => {
      const built = buildEdgePath(edge, idx, byId, graph.nodes);
      if (!built) return;
      if (edge.kind === "tree") tree.push(built);
      else cross.push(built);
    });
    return { nodeById: byId, treeEdges: tree, crossEdges: cross };
  }, [graph.nodes, graph.edges]);

  const selectedNode = coarse && selectedNodeId ? nodeById.get(selectedNodeId) : undefined;
  const hasNavigableNode = useMemo(
    () => graph.nodes.some((n) => Boolean((n.itemId && onJumpToItem) || (n.session && nodeId))),
    [graph.nodes, onJumpToItem, nodeId],
  );

  const openChildSession = (sessionName: string) => {
    if (!nodeId) return;
    onOpenChange(false);
    void navigate({ to: "/s/$node/$session", params: { node: nodeId, session: sessionIdOf(sessionName) } });
  };

  const jumpToNodeItem = (itemId: string) => {
    if (!onJumpToItem) return;
    onOpenChange(false);
    onJumpToItem(itemId);
  };

  const handleNodeClick = (node: GraphNode) => {
    if (draggingRef.current) return;
    if (coarse) {
      setSelectedNodeId(node.id);
      return;
    }
    if (node.itemId && onJumpToItem) {
      jumpToNodeItem(node.itemId);
    } else if (node.session && nodeId) {
      openChildSession(node.session);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPortal>
        <DialogBackdrop className="bg-black/32 backdrop-blur-[2px] duration-150" />
        <DialogPrimitive.Popup className="fixed inset-0 z-50 flex flex-col overflow-hidden bg-popover pt-safe pb-safe text-popover-foreground outline-none transition-[opacity,scale] duration-150 data-[starting-style]:scale-[0.985] data-[ending-style]:opacity-0 data-[starting-style]:opacity-0 sm:inset-6 sm:mx-auto sm:my-auto sm:h-[84vh] sm:max-h-[calc(100dvh-3rem)] sm:max-w-[72rem] sm:rounded-2xl sm:border sm:border-border sm:pt-0 sm:pb-0 sm:shadow-2xl/40">
          {/* Top bar */}
          <div className="flex shrink-0 items-center justify-between gap-2 border-divider border-b px-4 py-2.5">
            <div className="flex min-w-0 items-center gap-2">
              <GitForkIcon className="size-4 shrink-0 text-clay" />
              <DialogTitle className="truncate font-medium text-sm">{title}</DialogTitle>
              <span className="hidden text-muted-foreground text-xs tabular-nums sm:inline">{trx("{0} stages · {1} messages", graph.stages.length, graph.entryCount)}</span>
            </div>
            <div className="flex shrink-0 items-center gap-1">
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={tr("Zoom out")}
                onClick={() => zoomAtCenter(1 / 1.25)}
              >
                <MinusIcon className="size-3.5" />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="xs"
                aria-label={tr("Fit to canvas")}
                onClick={resetFit}
                className="gap-1 px-2 text-xs tabular-nums"
              >
                <Maximize2Icon className="size-3" />
                <span>{Math.round(xf.scale * 100)}%</span>
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={tr("Zoom in")}
                onClick={() => zoomAtCenter(1.25)}
              >
                <PlusIcon className="size-3.5" />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={tr("Close")}
                onClick={() => onOpenChange(false)}
                className="ms-1"
              >
                <XIcon className="size-4" />
              </Button>
            </div>
          </div>

          {/* Interactive SVG canvas */}
          <div ref={setCanvasEl} className="relative min-h-0 flex-1 overflow-hidden bg-background/60 select-none">
            <svg
              className="size-full touch-none cursor-grab active:cursor-grabbing"
              onPointerDown={onPointerDown}
              onPointerMove={onPointerMove}
              onPointerUp={endPointer}
              onPointerCancel={endPointer}
              onClick={() => {
                if (coarse && !draggingRef.current) setSelectedNodeId(null);
              }}
            >
              <defs>
                {graph.nodes.map((node) => (
                  <clipPath key={`clip-${node.id}`} id={`dgraph-clip-${graph.runId}-${node.id}`}>
                    <rect
                      x={node.x + 2}
                      y={node.y + 2}
                      width={Math.max(node.w - 4, 0)}
                      height={Math.max(node.h - 4, 0)}
                      rx={8}
                    />
                  </clipPath>
                ))}
              </defs>

              <g transform={`translate(${xf.tx}, ${xf.ty}) scale(${xf.scale})`}>
                {/* Parent-child tree edges */}
                {treeEdges.map(({ key, edge, d }) => {
                  const st = edgeStroke(edge.kind);
                  return (
                    <path
                      key={key}
                      d={d}
                      fill="none"
                      stroke={st.color}
                      strokeWidth={st.width}
                      strokeLinecap="round"
                    />
                  );
                })}

                {/* Nodes */}
                {graph.nodes.map((node) => {
                  const st = nodeVisualStyle(node);
                  const canJump = Boolean(node.itemId && onJumpToItem);
                  const canOpenSession = Boolean(node.session && nodeId);
                  const clickable = coarse || canJump || canOpenSession;
                  const selected = coarse && node.id === selectedNodeId;
                  const hasIcon = (node.kind === "entry" && node.agent !== "") || node.kind === "ask_user";
                  const textLeft = node.x + (hasIcon ? 32 : 11);
                  const showSessionPill = !coarse && canOpenSession;
                  const rightReserve = st.badge ? 46 : st.pulsing ? 18 : 10;
                  const bottomRightReserve = showSessionPill ? 58 : 10;
                  const titleMaxW = Math.max(24, node.x + node.w - textLeft - rightReserve);
                  const subMaxW = Math.max(24, node.x + node.w - textLeft - bottomRightReserve);
                  const titleY = node.subtitle ? node.y + node.h * 0.4 : node.y + node.h * 0.54;
                  const subY = node.y + node.h * 0.74;

                  return (
                    <g
                      key={node.id}
                      opacity={st.opacity}
                      className={clickable ? "cursor-pointer" : undefined}
                      onClick={
                        clickable
                          ? (e) => {
                              e.stopPropagation();
                              handleNodeClick(node);
                            }
                          : undefined
                      }
                    >
                      {st.pulsing && (
                        <rect
                          x={node.x - 2}
                          y={node.y - 2}
                          width={node.w + 4}
                          height={node.h + 4}
                          rx={12}
                          fill="none"
                          stroke="var(--clay)"
                          strokeWidth={2.5}
                          opacity={0.45}
                          className="status-pulse"
                        />
                      )}
                      {selected && (
                        <rect
                          x={node.x - 3}
                          y={node.y - 3}
                          width={node.w + 6}
                          height={node.h + 6}
                          rx={13}
                          fill="none"
                          stroke="var(--ring)"
                          strokeWidth={2}
                        />
                      )}
                      <rect
                        x={node.x}
                        y={node.y}
                        width={node.w}
                        height={node.h}
                        rx={10}
                        fill={st.fill}
                        stroke={st.stroke}
                        strokeWidth={st.strokeWidth}
                        strokeDasharray={st.strokeDash}
                      />

                      <g clipPath={`url(#dgraph-clip-${graph.runId}-${node.id})`}>
                        {node.kind === "entry" && node.agent && (
                          <svg x={node.x + 10} y={node.y + (node.h - 16) / 2} width={16} height={16}>
                            <AgentIcon agent={node.agent} className="size-4" />
                          </svg>
                        )}
                        {node.kind === "ask_user" && (
                          <g>
                            <circle
                              cx={node.x + 18}
                              cy={node.y + node.h / 2}
                              r={8}
                              fill="var(--warning)"
                              opacity={0.2}
                            />
                            <text
                              x={node.x + 18}
                              y={node.y + node.h / 2 + 4}
                              textAnchor="middle"
                              fontSize={11}
                              fontWeight={700}
                              fill="var(--warning)"
                            >
                              ?
                            </text>
                          </g>
                        )}

                        <text
                          x={textLeft}
                          y={titleY}
                          fontSize={12}
                          fontWeight={node.kind === "topic" || node.kind === "stage" ? 600 : 500}
                          fill={st.titleColor}
                        >
                          {truncateText(node.title, titleMaxW, 6.8)}
                        </text>
                        {node.subtitle && (
                          <text x={textLeft} y={subY} fontSize={10.5} fill={st.subtitleColor}>
                            {truncateText(node.subtitle, subMaxW, 6)}
                          </text>
                        )}
                      </g>

                      {/* Active live dot */}
                      {st.pulsing && (
                        <circle
                          cx={node.x + node.w - 10}
                          cy={node.y + 10}
                          r={3.5}
                          fill="var(--clay)"
                          className="status-pulse"
                        />
                      )}

                      {/* Winner / failed badge */}
                      {st.badge && (
                        <g>
                          <rect
                            x={node.x + node.w - 40}
                            y={node.y + 6}
                            width={34}
                            height={15}
                            rx={7.5}
                            fill={st.badge.fill}
                            stroke={st.badge.stroke}
                            strokeWidth={1}
                          />
                          <text
                            x={node.x + node.w - 23}
                            y={node.y + 16.5}
                            textAnchor="middle"
                            fontSize={9.5}
                            fontWeight={600}
                            fill={st.badge.textColor}
                          >
                            {st.badge.text}
                          </text>
                        </g>
                      )}

                      {/* Child session jump pill (fine pointer only) */}
                      {showSessionPill && (
                        <g
                          className="cursor-pointer"
                          onClick={(e) => {
                            e.stopPropagation();
                            if (draggingRef.current) return;
                            openChildSession(node.session);
                          }}
                        >
                          <rect
                            x={node.x + node.w - 54}
                            y={node.y + node.h - 21}
                            width={48}
                            height={16}
                            rx={8}
                            fill="var(--background)"
                            stroke="var(--border-strong)"
                            strokeWidth={1}
                          />
                          <text
                            x={node.x + node.w - 30}
                            y={node.y + node.h - 10}
                            textAnchor="middle"
                            fontSize={9.5}
                            fill="var(--muted-foreground)"
                          >{tr("Child session ↗")}</text>
                        </g>
                      )}
                    </g>
                  );
                })}

                {/* Cross edges (reply / link / advance) drawn above nodes */}
                {crossEdges.map(({ key, edge, d, arrowPoints, labelPos }) => {
                  const st = edgeStroke(edge.kind);
                  return (
                    <g key={key}>
                      <path
                        d={d}
                        fill="none"
                        stroke={st.color}
                        strokeWidth={st.width}
                        strokeDasharray={st.dash}
                        strokeLinecap="round"
                      />
                      {arrowPoints && <polygon points={arrowPoints} fill={st.color} />}
                      {labelPos &&
                        edge.label &&
                        (() => {
                          const labelText = truncateText(edge.label, 84, 6);
                          const pillW = Math.min(98, Math.ceil(visualUnits(labelText) * 6) + 14);
                          return (
                            <g>
                              <rect
                                x={labelPos.x - pillW / 2}
                                y={labelPos.y - 9}
                                width={pillW}
                                height={18}
                                rx={9}
                                fill="var(--card)"
                                stroke={st.color}
                                strokeWidth={1}
                              />
                              <text
                                x={labelPos.x}
                                y={labelPos.y + 3.5}
                                textAnchor="middle"
                                fontSize={10}
                                fill="var(--foreground)"
                              >
                                {labelText}
                              </text>
                            </g>
                          );
                        })()}
                    </g>
                  );
                })}
              </g>
            </svg>
          </div>

          {/* Coarse-pointer bottom action bar for the tapped node */}
          {selectedNode && (() => {
            const canJump = Boolean(selectedNode.itemId && onJumpToItem);
            const canOpenSession = Boolean(selectedNode.session && nodeId);
            return (
              <div className="flex shrink-0 flex-col gap-2 border-divider border-t bg-card px-4 py-3">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0 flex-1">
                    <p className="break-words font-medium text-foreground text-sm">{selectedNode.title}</p>
                    {selectedNode.subtitle && (
                      <p className="mt-0.5 break-words text-muted-foreground text-xs">{selectedNode.subtitle}</p>
                    )}
                  </div>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={tr("Deselect")}
                    onClick={() => setSelectedNodeId(null)}
                    className="shrink-0"
                  >
                    <XIcon className="size-3.5" />
                  </Button>
                </div>
                {(canJump || canOpenSession) && (
                  <div className="flex flex-wrap items-center gap-2">
                    {canJump && (
                      <Button
                        type="button"
                        size="sm"
                        onClick={() => jumpToNodeItem(selectedNode.itemId)}
                        className="flex-1 gap-1.5"
                      >
                        <LocateFixedIcon className="size-3.5" />
                        <span>{tr("Go to message")}</span>
                      </Button>
                    )}
                    {canOpenSession && (
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() => openChildSession(selectedNode.session)}
                        className="flex-1 gap-1.5"
                      >
                        <span>{tr("Open child session")}</span>
                        <ArrowUpRightIcon className="size-3.5" />
                      </Button>
                    )}
                  </div>
                )}
              </div>
            );
          })()}

          {/* Footer legend / hint */}
          <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-divider border-t bg-card/70 px-4 py-2 text-[11px] text-muted-foreground">
            <div className="flex flex-wrap items-center gap-3">
              <span className="inline-flex items-center gap-1">
                <span className="size-2 rounded-full bg-clay" />{" "}{tr("In progress / highlighted")}</span>
              <span className="inline-flex items-center gap-1">
                <span className="size-2 rounded-full bg-success" />{" "}{tr("Winner")}</span>
              <span className="inline-flex items-center gap-1">
                <span className="size-2 rounded-full bg-destructive" />{" "}{tr("Failed")}</span>
              <span className="inline-flex items-center gap-1 opacity-55">
                <span className="size-2 rounded-full bg-muted-foreground" />{" "}{tr("Eliminated")}</span>
            </div>
            <span className="hidden sm:inline">
              {coarse
                ? hasNavigableNode
                  ? tr("Click a node for actions · drag to pan · pinch to zoom")
                  : tr("Click a node for its full title · drag to pan · pinch to zoom")
                : hasNavigableNode
                  ? tr("Click a node to go to its message · wheel/drag to pan · Ctrl/⌘+wheel to zoom")
                  : tr("Wheel/drag to pan · Ctrl/⌘+wheel to zoom")}
            </span>
          </div>
        </DialogPrimitive.Popup>
      </DialogPortal>
    </Dialog>
  );
}
