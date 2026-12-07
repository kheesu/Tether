import { useEffect, useLayoutEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";

import { TurnOutcome, type Item } from "@trizano/proto/node/v1/item";

import { cn } from "~/lib/utils";
import { tr, trx } from "~/lib/i18n";

export interface MinimapTurn {
  index: number;
  turnId: string;
  anchorItemId: string;
  userSnippet: string;
  assistantSnippet: string;
  failed: boolean;
}

/** The rail's left offset and width (left-2, px-1.5 around a w-5 tick): the room it needs beside the conversation. */
export const MINIMAP_ROOM_PX = 48;
/** Each tick takes this much height (h-2), the ticks this much apart (gap-1.5), the rail this much padding (py-2.5). */
const TICK_PX = 8;
const GAP_PX = 6;
const PAD_PX = 10;

/** A message's first line of text, its Markdown marks left out, cut to fit a preview. */
export function plainSnippet(text: string, maxChars = 72): string {
  for (const raw of text.split("\n")) {
    const l = raw.trim();
    // Fence lines and rules carry no text.
    if (/^(`{3,}|~{3,})/.test(l) || /^([-*_]\s*){3,}$/.test(l)) continue;
    const line = l
      .replace(/^(>\s?)+/, "")
      .replace(/^#{1,6}\s+/, "")
      .replace(/^([-*+]|\d+[.)])\s+(\[[ xX]\]\s+)?/, "")
      .replace(/!\[([^\]]*)\]\([^)]*\)/g, "$1")
      .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
      .replace(/(\*\*|__)(\S(?:.*?\S)?)\1/g, "$2")
      .replace(/~~(\S(?:.*?\S)?)~~/g, "$1")
      .replace(/\*(\S(?:.*?\S)?)\*/g, "$1")
      .replace(/(^|\W)_(\S(?:.*?\S)?)_(?=\W|$)/g, "$1$2")
      .replace(/`+([^`]+)`+/g, "$1")
      .trim();
    if (line) return line.length > maxChars ? `${line.slice(0, maxChars - 1)}…` : line;
  }
  return "";
}

/** The turns of the items for the minimap rail, numbered on from the earlier turns not among them. */
export function extractMinimapTurns(items: Item[], earlier = 0): MinimapTurn[] {
  const byTurn = new Map<string, MinimapTurn>();
  const order: MinimapTurn[] = [];
  for (const it of items) {
    if (it.parentToolId) continue;
    if (!it.turn && it.body.case === "notice") continue;
    const tid = it.turn || it.id;
    let entry = byTurn.get(tid);
    if (!entry) {
      entry = {
        index: earlier + order.length + 1,
        turnId: tid,
        anchorItemId: it.id,
        userSnippet: "",
        assistantSnippet: "",
        failed: false,
      };
      byTurn.set(tid, entry);
      order.push(entry);
    }
    switch (it.body.case) {
      case "user":
        entry.anchorItemId = it.id;
        if (it.body.value.watchCallbacks.length > 0) {
          entry.userSnippet = tr("Callback: {0}", it.body.value.watchCallbacks.map((c) => c.title || c.session).join(tr(",")));
        } else if (!entry.userSnippet) {
          entry.userSnippet = plainSnippet(it.body.value.text);
        }
        break;
      case "text":
        if (it.body.value.text) {
          entry.assistantSnippet = plainSnippet(it.body.value.text, 96);
        }
        break;
      case "turnEnd":
        if (it.body.value.outcome === TurnOutcome.FAILED) {
          entry.failed = true;
        }
        break;
    }
  }
  return order;
}

/**
 * Whether the conversation leaves the rail its room on the left: the lane's margin, read whenever the
 * scroller resizes, rather than a fixed breakpoint that ignores the sidebar, the panes and a split.
 */
export function useMinimapRoom(scroller: HTMLElement | null, content: HTMLElement | null): boolean {
  const [room, setRoom] = useState(false);
  useEffect(() => {
    if (!scroller || !content) return;
    const observer = new ResizeObserver(() => {
      setRoom(content.getBoundingClientRect().left - scroller.getBoundingClientRect().left >= MINIMAP_ROOM_PX);
    });
    // The lane's width setting moves the content without resizing the scroller.
    observer.observe(scroller);
    observer.observe(content);
    return () => observer.disconnect();
  }, [scroller, content]);
  return room;
}

/** The tick under a point on the rail, the rail scrolled by `scrollTop`. */
export function tickAt(offsetY: number, scrollTop: number, count: number): number {
  const i = Math.floor((offsetY + scrollTop - PAD_PX + GAP_PX / 2) / (TICK_PX + GAP_PX));
  return Math.min(count - 1, Math.max(0, i));
}

/** Scrolls the rail just enough to show a tick whole. */
function showTick(rail: HTMLElement, idx: number) {
  const top = idx * (TICK_PX + GAP_PX);
  if (top < rail.scrollTop) rail.scrollTop = top;
  else if (top + TICK_PX + PAD_PX * 2 > rail.scrollTop + rail.clientHeight) rail.scrollTop = top + TICK_PX + PAD_PX * 2 - rail.clientHeight;
}

/**
 * Floating left-edge turn tick rail for multi-turn conversations: hover reveals a frosted turn preview
 * card; click or vertical pointer-drag scrubs to any turn. The ticks keep their pitch; past the rail's
 * height it scrolls, faded at the edge that has more.
 */
export function TurnMinimap({
  turns,
  activeIndex,
  onJump,
}: {
  turns: MinimapTurn[];
  activeIndex: number;
  onJump: (itemId: string, index: number) => void;
}) {
  const railRef = useRef<HTMLDivElement>(null);
  const [hovered, setHovered] = useState<number | null>(null);
  const [fade, setFade] = useState({ top: false, bottom: false });
  const dragging = useRef(false);
  const lastJumped = useRef<number | null>(null);

  const readFade = () => {
    const el = railRef.current;
    if (!el) return;
    const top = el.scrollTop > 0;
    const bottom = el.scrollTop + el.clientHeight < el.scrollHeight - 1;
    setFade((f) => (f.top === top && f.bottom === bottom ? f : { top, bottom }));
  };

  // Keeps the active tick in sight on a rail that scrolls. While the pointer drags, the tick under it leads instead,
  // so the timeline passing other turns on its way does not move the rail beneath the pointer.
  useLayoutEffect(() => {
    const el = railRef.current;
    if (!el) return;
    if (!dragging.current) showTick(el, activeIndex);
    readFade();
  }, [activeIndex, turns.length]);

  if (turns.length < 2) return null;

  const indexFromClientY = (clientY: number): number => {
    const el = railRef.current!;
    return tickAt(clientY - el.getBoundingClientRect().top, el.scrollTop, turns.length);
  };

  const jump = (idx: number) => {
    lastJumped.current = idx;
    onJump(turns[idx]!.anchorItemId, idx);
  };

  // Released off the rail, or by touch, no pointer stays over a tick to preview.
  const release = (e: ReactPointerEvent<HTMLDivElement>) => {
    dragging.current = false;
    lastJumped.current = null;
    const r = e.currentTarget.getBoundingClientRect();
    const inside = e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
    if (e.type === "pointercancel" || e.pointerType !== "mouse" || !inside) setHovered(null);
  };

  const previewTurn = hovered !== null ? turns[hovered] : undefined;
  const mask =
    fade.top || fade.bottom
      ? `linear-gradient(to bottom, ${fade.top ? "transparent" : "black"}, black 16px, black calc(100% - 16px), ${fade.bottom ? "transparent" : "black"})`
      : undefined;

  return (
    <div className="pointer-events-none absolute top-1/2 left-2 z-20 flex -translate-y-1/2 items-center" aria-label={tr("Turn navigation")}>
      <div
        ref={railRef}
        role="slider"
        tabIndex={0}
        aria-label={tr("Go to turn")}
        aria-valuemin={1}
        aria-valuemax={turns.length}
        aria-valuenow={activeIndex + 1}
        onScroll={readFade}
        onPointerDown={(e) => {
          dragging.current = true;
          e.currentTarget.setPointerCapture(e.pointerId);
          const idx = indexFromClientY(e.clientY);
          setHovered(idx);
          jump(idx);
        }}
        onPointerMove={(e) => {
          const idx = indexFromClientY(e.clientY);
          setHovered(idx);
          if (dragging.current && idx !== lastJumped.current) {
            showTick(e.currentTarget, idx);
            jump(idx);
          }
        }}
        onPointerUp={release}
        onPointerCancel={release}
        onPointerLeave={() => {
          if (!dragging.current) setHovered(null);
        }}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" && activeIndex < turns.length - 1) {
            e.preventDefault();
            jump(activeIndex + 1);
          } else if (e.key === "ArrowUp" && activeIndex > 0) {
            e.preventDefault();
            jump(activeIndex - 1);
          }
        }}
        style={{ maskImage: mask }}
        className="pointer-events-auto flex max-h-[55vh] cursor-pointer touch-none flex-col gap-1.5 overflow-y-auto overscroll-contain rounded-full px-1.5 py-2.5 outline-none [scrollbar-width:none] focus-visible:ring-2 focus-visible:ring-ring [&::-webkit-scrollbar]:hidden"
      >
        {turns.map((t, idx) => {
          const isActive = idx === activeIndex;
          const isHover = idx === hovered;
          return (
            <span key={t.turnId} aria-hidden className="flex h-2 w-5 shrink-0 items-center py-0.5">
              <span
                className={cn(
                  "block h-[2px] rounded-full transition-all duration-150",
                  t.failed ? "bg-destructive/80" : isActive || isHover ? "bg-clay" : "bg-muted-foreground/35",
                  isHover ? "w-5" : isActive ? "w-4" : "w-2.5",
                )}
              />
            </span>
          );
        })}
      </div>

      {previewTurn && (
        <div className="glass-surface pointer-events-none ms-2 w-64 rounded-xl border border-border/80 px-3 py-2 text-xs shadow-panel">
          <div className="mb-1 flex items-center justify-between gap-2">
            <span className="font-medium text-foreground tabular-nums">{trx("Turn {0}", previewTurn.index)}</span>
            {previewTurn.failed && <span className="text-destructive text-[11px]">{tr("Failed")}</span>}
          </div>
          {previewTurn.userSnippet && <p className="line-clamp-2 font-medium text-foreground/90">{previewTurn.userSnippet}</p>}
          {previewTurn.assistantSnippet && <p className="mt-1 line-clamp-2 text-muted-foreground">{previewTurn.assistantSnippet}</p>}
        </div>
      )}
    </div>
  );
}
