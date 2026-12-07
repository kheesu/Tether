// After t3code apps/web/src/components/chat/MessagesTimeline.tsx and TimelineOverlays.tsx
// (MIT, see web/LICENSE-t3code).

import { Fragment, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";

import type { Agent } from "@trizano/proto/node/v1/agent";
import { WatchOutcome, type Item } from "@trizano/proto/node/v1/item";
import { SessionState, type Session, type Task } from "@trizano/proto/node/v1/session";

import { Spinner } from "~/components/ui/spinner";
import { useSetting } from "~/lib/settings";
import { cn } from "~/lib/utils";
import { deriveRows, type Row } from "~/lib/workLog";
import { useDelegatedChildren, useTasks } from "~/state/store";

import { AnsweredRow } from "./AnsweredRow";
import { ApprovalRow } from "./ApprovalRow";
import { AssistantRow } from "./AssistantRow";
import { BackToBottom } from "./BackToBottom";
import { runPlan, TimelineContext, useTimelineCtx, type TimelineCtx } from "./context";
import { DiscussionEntryRow } from "./DiscussionEntryRow";
import { DiscussionGraphCard } from "./DiscussionGraphCard";
import { DiscussionProgressRow } from "./DiscussionProgressRow";
import { HandoffBanner } from "./HandoffBanner";
import { NoticeRow } from "./NoticeRow";
import { PlanCard } from "./PlanCard";
import { SelectionMenu } from "./SelectionMenu";
import { SubagentCard } from "./SubagentCard";
import { TodosCard } from "./TodosCard";
import { StoppedRow, TurnFold, WatchTurnRow } from "./TurnFold";
import { anchorCache, anchorRow, restoreBy, type ScrollAnchor } from "./scrollAnchor";
import { extractMinimapTurns, TurnMinimap, useMinimapRoom } from "./TurnMinimap";
import { DisclosureContext, type DisclosureHost } from "./useDisclosureHold";
import { UserRow } from "./UserRow";
import { WorkGroup } from "./WorkGroup";
import { JumpContext } from "./WorkLog";
import { WorkingRow } from "./WorkingRow";
import { tr } from "~/lib/i18n";

/** Within this distance of the end the timeline follows new output. */
const FOLLOW_PX = 48;
/** Beyond this distance from the end the "back to bottom" pill shows. */
const FAR_PX = 200;
/** Where the reader left each conversation scrolled up, for when it shows again; one at the end keeps none. */
const anchors = anchorCache();

/** The row at the top of the scroller's view, and how far below that top it starts. */
function anchorOf(scroller: HTMLElement): ScrollAnchor | undefined {
  const rows = scroller.querySelectorAll<HTMLElement>("[data-item-id]");
  const viewTop = scroller.getBoundingClientRect().top;
  const box = (i: number) => {
    const r = rows[i]!.getBoundingClientRect();
    return { top: r.top - viewTop, bottom: r.bottom - viewTop };
  };
  const i = anchorRow(rows.length, box);
  return i === undefined ? undefined : { itemId: rows[i]!.dataset.itemId!, offset: box(i).top };
}

/** Scrolls the anchor's row back to its offset; false when the row is not there (any more, or not yet loaded). */
function restoreAnchor(scroller: HTMLElement, anchor: ScrollAnchor): boolean {
  const row = scroller.querySelector(`[data-item-id="${CSS.escape(anchor.itemId)}"]`);
  if (!row) return false;
  scroller.scrollTop += restoreBy(anchor, row.getBoundingClientRect().top - scroller.getBoundingClientRect().top);
  return true;
}

/**
 * Whether the view follows the end once it moved from `lastTop` to `top`, `gap` short of the end:
 * moving up lets go at once, coming within reach of the end takes hold again, anything else keeps what
 * it was. Content shrinking under a view at the end pulls it up without letting go.
 */
export function followsEnd(was: boolean, top: number, lastTop: number, gap: number): boolean {
  if (top < lastTop - 1 && gap > 1) return false;
  return gap < FOLLOW_PX || was;
}

export function Timeline(props: {
  nodeId: string;
  session: Session;
  agent: Agent | undefined;
  items: Item[] | undefined;
  /** Turns before the items that were not loaded. */
  earlier: number;
  /** Loads the earlier turns, settling once they are in or failed to come. */
  onLoadEarlier: () => Promise<unknown>;
  onAnswer: TimelineCtx["onAnswer"];
  onHandoff?: (cutoffTurn?: number) => void;
  onFork?: (cutoffTurn: number) => void;
  onRewind?: (toTurn: number) => void;
  onOpenFile?: (path: string, line?: number) => void;
  onRunCommand?: TimelineCtx["onRunCommand"];
  resolveMediaUrl?: TimelineCtx["resolveMediaUrl"];
  onOpenSubagent?: TimelineCtx["onOpenSubagent"];
  highlightedItemId?: string;
  scrollTarget?: { itemId: string; nonce: number };
  onQuote?: (itemId: string, quote: string) => void;
  onAskSide?: (itemId: string, quote: string) => void;
  /** Takes over the "back to bottom" pill: told how to go back while the view is far from the end. */
  onBackToBottom?: (back: (() => void) | undefined) => void;
  /** Whether top-level user messages stick to the top while collapsed (disabled in subagent views). */
  stickyUser?: boolean;
  bottomInset: number;
}) {
  const {
    nodeId,
    session,
    items,
    earlier,
    onLoadEarlier,
    onAnswer,
    onHandoff,
    onFork,
    onRewind,
    onOpenFile,
    onRunCommand,
    resolveMediaUrl,
    onOpenSubagent,
    highlightedItemId,
    scrollTarget,
    onQuote,
    onAskSide,
    onBackToBottom,
    bottomInset,
  } = props;
  const stickyUser = (props.stickyUser ?? true) && !session.parent;
  const scroller = useRef<HTMLDivElement | null>(null);
  const [scrollerEl, setScrollerEl] = useState<HTMLDivElement | null>(null);
  const [contentEl, setContentEl] = useState<HTMLDivElement | null>(null);
  const scrollerRef = useCallback((el: HTMLDivElement | null) => {
    scroller.current = el;
    setScrollerEl(el);
  }, []);
  const pinned = useRef(true);
  // The offset the timeline last saw or set, to tell the reader moving up from output arriving.
  const lastTop = useRef(0);
  const [far, setFar] = useState(false);
  const [activeTurn, setActiveTurn] = useState(0);
  const [loadingEarlier, setLoadingEarlier] = useState(false);
  const minimapRoom = useMinimapRoom(scrollerEl, contentEl);
  const [flashItemId, setFlashItemId] = useState<string>();
  const [localJumpTarget, setLocalJumpTarget] = useState<{ itemId: string; nonce: number }>();
  const effectiveScrollTarget =
    localJumpTarget && (!scrollTarget || localJumpTarget.nonce >= scrollTarget.nonce)
      ? localJumpTarget
      : scrollTarget;
  const showReasoning = useSetting("showReasoning");
  const tasks = useTasks(nodeId, session.name);
  const delegatedChildren = useDelegatedChildren(nodeId, session.name);
  const runningDelegated = useMemo(() => {
    const set = new Set<string>();
    for (const child of delegatedChildren) {
      if (child.session.state === SessionState.RUNNING) set.add(`${child.nodeId}/${child.session.name}`);
    }
    return set;
  }, [delegatedChildren]);

  const scrollKey = `${nodeId}/${session.name}`;

  const { childrenByParent, tasksByToolItem } = useMemo(() => {
    const byParent = new Map<string, Item[]>();
    for (const it of items ?? []) {
      if (!it.parentToolId) continue;
      const list = byParent.get(it.parentToolId);
      if (list) list.push(it);
      else byParent.set(it.parentToolId, [it]);
    }
    const byTool = new Map<string, Task>();
    for (const t of tasks) {
      if (t.toolItem && !byTool.has(t.toolItem)) byTool.set(t.toolItem, t);
    }
    return { childrenByParent: byParent, tasksByToolItem: byTool };
  }, [items, tasks]);
  const rows = useMemo(
    () =>
      items &&
      deriveRows(items, session, tasks, {
        nodeId,
        runningDelegated,
        showReasoning,
      }),
    [items, session, tasks, nodeId, runningDelegated, showReasoning],
  );
  const minimapTurns = useMemo(() => (items ? extractMinimapTurns(items, earlier) : []), [items, earlier]);
  // Numbered as the node numbers turns for rewind and fork.
  const turnIndices = useMemo(() => {
    const map = new Map<string, number>();
    let n = earlier;
    for (const it of items ?? []) {
      if (it.parentToolId || (!it.turn && it.body.case === "notice")) continue;
      const tid = it.turn || it.id;
      if (!map.has(tid)) map.set(tid, ++n);
    }
    return map;
  }, [items, earlier]);
  const runnablePlan = session.plan && session.state !== SessionState.RUNNING ? items?.findLast(isPlan)?.id : undefined;
  const latestNeedsInputByChild = useMemo(() => {
    const map = new Map<string, string>();
    for (const it of items ?? []) {
      if (it.body.case !== "user" || it.body.value.watchCallbacks.length === 0) continue;
      for (const cb of it.body.value.watchCallbacks) {
        const childKey = `${cb.nodeId || nodeId}/${cb.session}`;
        if (cb.outcome === WatchOutcome.NEEDS_INPUT) {
          map.set(childKey, it.id);
        } else if (
          cb.outcome === WatchOutcome.COMPLETED ||
          cb.outcome === WatchOutcome.FAILED ||
          cb.outcome === WatchOutcome.INTERRUPTED
        ) {
          map.delete(childKey);
        }
      }
    }
    return map;
  }, [items, nodeId]);
  const jumpToItem = useCallback((itemId: string, turnIdx?: number): boolean => {
    const el = scroller.current?.querySelector<HTMLElement>(`[data-item-id="${CSS.escape(itemId)}"]`);
    if (el) {
      pinned.current = false;
      el.scrollIntoView({ behavior: "smooth", block: turnIdx !== undefined ? "start" : "center" });
      setFlashItemId(itemId);
      setTimeout(() => setFlashItemId((cur) => (cur === itemId ? undefined : cur)), 1500);
    }
    if (turnIdx !== undefined) setActiveTurn(turnIdx);
    return el !== null;
  }, []);

  const requestJumpToItem = useCallback(
    (itemId: string) => {
      if (!jumpToItem(itemId)) {
        setLocalJumpTarget({ itemId, nonce: Date.now() });
      }
    },
    [jumpToItem],
  );

  const ctx = useMemo(
    () => ({
      nodeId,
      session,
      onAnswer,
      onHandoff,
      onFork,
      onRewind,
      onOpenFile,
      onRunCommand,
      onJumpToItem: requestJumpToItem,
      resolveMediaUrl,
      onOpenSubagent,
      byId: new Map(items?.map((it) => [it.id, it])),
      childrenByParent,
      tasksByToolItem,
      runnablePlan,
      latestNeedsInputByChild,
    }),
    [
      nodeId,
      session,
      onAnswer,
      onHandoff,
      onFork,
      onRewind,
      onOpenFile,
      onRunCommand,
      requestJumpToItem,
      resolveMediaUrl,
      onOpenSubagent,
      items,
      childrenByParent,
      tasksByToolItem,
      runnablePlan,
      latestNeedsInputByChild,
    ],
  );

  useEffect(() => {
    if (!effectiveScrollTarget) return;
    // The target may sit in folds that open for it through forceOpenItemId, a render each: look again for a few frames.
    let raf = 0;
    let frames = 0;
    const look = () => {
      if (!jumpToItem(effectiveScrollTarget.itemId) && ++frames < 10) raf = requestAnimationFrame(look);
    };
    look();
    return () => cancelAnimationFrame(raf);
  }, [effectiveScrollTarget, jumpToItem]);

  const restored = useRef(false);
  // The height and earlier turns the layout last saw, to keep the view in
  // place when earlier turns load above it.
  const laidOut = useRef({ height: 0, earlier });
  const foldedTurns = useRef<Set<string>>(new Set());
  const scrollRaf = useRef<number | null>(null);

  useEffect(
    () => () => {
      if (scrollRaf.current !== null) cancelAnimationFrame(scrollRaf.current);
    },
    [],
  );

  // What the frame after a scroll or a change shows: whether the pill is due, and which turn the rail marks.
  // The turn costs a layout read per turn from the end, so it waits for a frame, and for the rail to have room.
  const measure = (el: HTMLElement) => {
    const anchor = pinned.current ? undefined : anchorOf(el);
    if (anchor) anchors.set(scrollKey, anchor);
    else anchors.delete(scrollKey);
    setFar(!pinned.current && el.scrollHeight - el.scrollTop - el.clientHeight > FAR_PX);
    if (!minimapRoom || minimapTurns.length < 2) return;
    const top = el.getBoundingClientRect().top + 120;
    for (let i = minimapTurns.length - 1; i >= 0; i--) {
      const anchor = el.querySelector<HTMLElement>(`[data-item-id="${CSS.escape(minimapTurns[i]!.anchorItemId)}"]`);
      if (anchor && anchor.getBoundingClientRect().top <= top) {
        setActiveTurn(i);
        return;
      }
    }
    setActiveTurn(0);
  };
  const latestMeasure = useRef(measure);
  useLayoutEffect(() => {
    latestMeasure.current = measure;
  });

  const scheduleMeasure = (el: HTMLElement) => {
    if (scrollRaf.current !== null) return;
    scrollRaf.current = requestAnimationFrame(() => {
      scrollRaf.current = null;
      latestMeasure.current(el);
    });
  };

  // Following the end is decided on the scroll itself, before output arriving in the same frame can pull the view back.
  const handleScroll = (el: HTMLElement) => {
    const top = el.scrollTop;
    pinned.current = followsEnd(pinned.current, top, lastTop.current, el.scrollHeight - top - el.clientHeight);
    lastTop.current = top;
    scheduleMeasure(el);
  };

  // A fold the reader opens or closes keeps its toggle in place; it lets go of the end only when the end
  // went out of reach. It reads refs alone, so the first render's is every render's.
  const disclosure = useMemo<DisclosureHost>(
    () => ({
      scroller: () => scroller.current!,
      settled: () => {
        const el = scroller.current!;
        pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < FOLLOW_PX;
        lastTop.current = el.scrollTop;
        scheduleMeasure(el);
      },
    }),
    [],
  );

  useLayoutEffect(() => {
    const el = scroller.current;
    if (!el) return;
    const wasRestored = restored.current;
    const nextFolded = new Set<string>();
    let newlyFolded: Extract<Row, { kind: "turn-fold" | "subagents-finished" }> | undefined;
    for (const r of rows ?? []) {
      if (r.kind === "turn-fold" || (r.kind === "subagents-finished" && r.end)) {
        nextFolded.add(r.turn);
        if (wasRestored && !foldedTurns.current.has(r.turn)) newlyFolded = r;
      }
    }
    foldedTurns.current = nextFolded;

    if (!wasRestored) {
      restored.current = true;
      // Back where the reader left it; with the row it started at gone, at the end.
      const anchor = anchors.get(scrollKey);
      if (anchor && restoreAnchor(el, anchor)) pinned.current = false;
    } else if (!followsEnd(true, el.scrollTop, lastTop.current, el.scrollHeight - el.scrollTop - el.clientHeight)) {
      // The reader may have moved up since the timeline last looked, the scroll not yet reported. Taking hold
      // again is left to the scroll itself: a jump that let go may not have moved far yet.
      pinned.current = false;
    }
    if (pinned.current) {
      el.scrollTop = el.scrollHeight;
    } else if (earlier < laidOut.current.earlier) {
      el.scrollTop += el.scrollHeight - laidOut.current.height;
    } else if (wasRestored && earlier === laidOut.current.earlier && newlyFolded) {
      const anchor = anchors.get(scrollKey);
      if (!(anchor && restoreAnchor(el, anchor))) {
        const selector =
          newlyFolded.kind === "turn-fold"
            ? `[data-turn-fold="${CSS.escape(newlyFolded.turn)}"]`
            : `[data-item-id="${CSS.escape(newlyFolded.item.id)}"]`;
        const target = el.querySelector<HTMLElement>(selector)!;
        el.scrollTop += target.getBoundingClientRect().top - el.getBoundingClientRect().top - (stickyUser ? 64 : 16);
      }
    }
    laidOut.current = { height: el.scrollHeight, earlier };
    lastTop.current = el.scrollTop;
    scheduleMeasure(el);
  }, [rows, bottomInset, scrollKey, earlier, stickyUser]);

  // Content that changes height between renders (an image loading, a fold opened, async highlighting)
  // shifts earlier-turn anchoring and, while pinned, keeps the view at the end.
  useEffect(() => {
    if (!contentEl) return;
    const observer = new ResizeObserver(() => {
      const el = scroller.current!;
      if (pinned.current) {
        el.scrollTop = el.scrollHeight;
        lastTop.current = el.scrollTop;
        scheduleMeasure(el);
      }
      laidOut.current.height = el.scrollHeight;
    });
    observer.observe(contentEl);
    return () => observer.disconnect();
  }, [contentEl]);

  useEffect(() => {
    if (minimapRoom) scheduleMeasure(scroller.current!);
  }, [minimapRoom]);

  // Earlier turns arrive above what is on screen, which stays in place even when it was at the end.
  const loadEarlier = () => {
    pinned.current = false;
    setLoadingEarlier(true);
    void onLoadEarlier().finally(() => setLoadingEarlier(false));
  };

  const backToBottom = () => {
    // Output arriving while the view glides down keeps it headed for the end.
    const el = scroller.current!;
    pinned.current = true;
    anchors.delete(scrollKey);
    setFar(false);
    el.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
  };

  const back = useRef(backToBottom);
  back.current = backToBottom;
  useEffect(() => onBackToBottom?.(far ? () => back.current() : undefined), [far, onBackToBottom]);

  if (!rows) {
    return (
      <div className="flex flex-1 items-center justify-center">
        <Spinner />
      </div>
    );
  }
  return (
    <TimelineContext value={ctx}>
      <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
        <div
          ref={scrollerRef}
          className="chat-lane min-h-0 flex-1 overflow-x-hidden overflow-y-auto overscroll-y-contain [overflow-anchor:none]"
          style={{ paddingBottom: bottomInset + 16 }}
          onScroll={(e) => handleScroll(e.currentTarget)}
          onWheel={(e) => {
            // A wheel turned up lets go before the scroll it causes is reported, unless a block inside
            // that can still scroll up takes the wheel itself.
            if (e.deltaY >= 0 || e.currentTarget.scrollTop === 0) return;
            for (let el = e.target as Element | null; el && el !== e.currentTarget; el = el.parentElement) {
              if (el.scrollTop > 0) return;
            }
            pinned.current = false;
          }}
        >
          <div ref={setContentEl} className="chat-content flex min-w-0 flex-col pt-2">
            {session.handoff && <HandoffBanner nodeId={nodeId} handoff={session.handoff} />}
            {earlier > 0 && (
              <button
                type="button"
                disabled={loadingEarlier}
                onClick={loadEarlier}
                className="mx-auto mb-3 inline-flex cursor-pointer items-center gap-1.5 rounded-full border border-border px-3 py-1 text-muted-foreground text-xs hover:bg-accent hover:text-foreground disabled:cursor-default disabled:hover:bg-transparent disabled:hover:text-muted-foreground"
              >
                {loadingEarlier ? (
                  <>
                    <Spinner className="size-3" />{tr("Loading earlier messages…")}</>
                ) : (
                  tr("Show {0} earlier turns", earlier)
                )}
              </button>
            )}
            <DisclosureContext value={disclosure}>
              <JumpContext value={effectiveScrollTarget?.nonce ?? 0}>
                <TurnSections
                  rows={rows}
                  stickyUser={stickyUser}
                  turnIndices={turnIndices}
                  highlightedItemId={highlightedItemId}
                  flashItemId={flashItemId}
                  forceOpenItemId={effectiveScrollTarget?.itemId}
                />
              </JumpContext>
            </DisclosureContext>
          </div>
        </div>
        {minimapRoom && <TurnMinimap turns={minimapTurns} activeIndex={activeTurn} onJump={jumpToItem} />}
        <SelectionMenu containerRef={scroller} onQuote={onQuote} onAskSide={onAskSide} />
        {far && !onBackToBottom && (
          <BackToBottom
            attention={session.attention}
            onClick={backToBottom}
            className="absolute left-1/2 z-10 -translate-x-1/2"
            style={{ bottom: bottomInset + 14 }}
          />
        )}
      </div>
    </TimelineContext>
  );
}

/**
 * Splits top-level rows into sticky turn sections: each real user message starts
 * a new <section> and sticks at the top of the viewport until the next real user
 * message pushes it away (auto-resumed watch turns remain under the same user box).
 */
function TurnSections({
  rows,
  stickyUser,
  turnIndices,
  highlightedItemId,
  flashItemId,
  forceOpenItemId,
}: {
  rows: Row[];
  stickyUser: boolean;
  turnIndices: Map<string, number>;
  highlightedItemId?: string;
  flashItemId?: string;
  forceOpenItemId?: string;
}) {
  const sections: { key: string; rows: Row[] }[] = [];
  for (let i = 0; i < rows.length; i++) {
    const row = rows[i]!;
    if (row.kind === "user" || sections.length === 0) {
      sections.push({ key: keyOf(row, i), rows: [row] });
    } else {
      sections.at(-1)!.rows.push(row);
    }
  }
  return sections.map((section) => (
    <section key={section.key} className="flex min-w-0 flex-col">
      <RowList
        rows={section.rows}
        stickyUser={stickyUser}
        turnIndices={turnIndices}
        highlightedItemId={highlightedItemId}
        flashItemId={flashItemId}
        forceOpenItemId={forceOpenItemId}
      />
    </section>
  ));
}

function RowList({
  rows,
  stickyUser = false,
  turnIndices,
  highlightedItemId,
  flashItemId,
  forceOpenItemId,
}: {
  rows: Row[];
  stickyUser?: boolean;
  turnIndices: Map<string, number>;
  highlightedItemId?: string;
  flashItemId?: string;
  forceOpenItemId?: string;
}) {
  const ctx = useTimelineCtx();
  return rows.map((row, i) => {
    const id = itemIdOf(row);
    if (stickyUser && row.kind === "user" && row.item.body.case === "user") {
      return (
        <Fragment key={keyOf(row, i)}>
          {/* Non-sticky anchor keeps document-order coordinates monotonic for scroll anchoring and minimap jumps. */}
          <div data-item-id={id} className="h-0 scroll-mt-2" aria-hidden />
          <UserRow
            nodeId={ctx.nodeId}
            text={row.item.body.value.text}
            attachments={row.item.body.value.attachments}
            pinned={row.item.body.value.pinned}
            time={row.item.createTime}
            sticky
            className={cn("pt-2 pb-2", id && id === flashItemId && "animate-quote-flash")}
          />
        </Fragment>
      );
    }
    return (
      <div
        key={keyOf(row, i)}
        className={cn(spacing[row.kind], "min-w-0 scroll-mt-16", id && id === flashItemId && "animate-quote-flash")}
        data-item-id={id}
      >
        <RowView
          row={row}
          turnIndices={turnIndices}
          highlightedItemId={highlightedItemId}
          flashItemId={flashItemId}
          forceOpenItemId={forceOpenItemId}
        />
      </div>
    );
  });
}

function RowView({
  row,
  turnIndices,
  highlightedItemId,
  flashItemId,
  forceOpenItemId,
}: {
  row: Row;
  turnIndices: Map<string, number>;
  highlightedItemId?: string;
  flashItemId?: string;
  forceOpenItemId?: string;
}) {
  const ctx = useTimelineCtx();
  switch (row.kind) {
    case "user":
      return (
        row.item.body.case === "user" && (
          <UserRow
            nodeId={ctx.nodeId}
            text={row.item.body.value.text}
            attachments={row.item.body.value.attachments}
            pinned={row.item.body.value.pinned}
            time={row.item.createTime}
          />
        )
      );
    case "subagents-finished":
      return (
        <WatchTurnRow
          row={row}
          turnIndex={turnIndices.get(row.turn)}
          forceOpen={forceOpenItemId !== undefined && rowContainsItem(row, forceOpenItemId, ctx.childrenByParent)}
        >
          {row.rows && (
            <RowList
              rows={row.rows}
              turnIndices={turnIndices}
              highlightedItemId={highlightedItemId}
              flashItemId={flashItemId}
              forceOpenItemId={forceOpenItemId}
            />
          )}
        </WatchTurnRow>
      );
    case "assistant":
      return (
        row.item.body.case === "text" && (
          <AssistantRow
            itemId={row.item.id}
            text={row.item.body.value.text}
            streaming={row.item.body.value.streaming}
            final={row.final}
            turnIndex={turnIndices.get(row.item.turn || row.item.id)}
            highlighted={row.item.id === highlightedItemId}
            time={row.item.createTime}
          />
        )
      );
    case "plan":
      return (
        row.item.body.case === "text" && (
          <PlanCard text={row.item.body.value.text} onRun={row.item.id === ctx.runnablePlan ? () => runPlan(ctx) : undefined} />
        )
      );
    case "subagent":
      return (
        row.item.body.case === "tool" && (
<SubagentCard item={row.item} call={row.item.body.value} />
        )
      );
    case "work":
      return <WorkGroup row={row} forceOpenItemId={forceOpenItemId} />;
    case "approval":
      return row.item.body.case === "prompt" && <ApprovalRow item={row.item} prompt={row.item.body.value} />;
    case "answered":
      return row.item.body.case === "prompt" && <AnsweredRow item={row.item} prompt={row.item.body.value} />;
    case "todos":
      return row.item.body.case === "todos" && <TodosCard todos={row.item.body.value.todos} />;
    case "notice":
      return row.item.body.case === "notice" && <NoticeRow notice={row.item.body.value} />;
    case "discussion-entry":
      return (
        row.item.body.case === "discussion" && (
          <DiscussionEntryRow
            itemId={row.item.id}
            entry={row.item.body.value}
            highlighted={row.item.id === highlightedItemId}
            time={row.item.createTime}
          />
        )
      );
    case "discussion-progress":
      return row.item.body.case === "discussionProgress" && <DiscussionProgressRow progress={row.item.body.value} />;
    case "discussion-graph":
      return (
        row.item.body.case === "discussionGraph" && (
          <DiscussionGraphCard
            graph={row.item.body.value}
            nodeId={ctx.nodeId}
            onJumpToItem={ctx.onJumpToItem}
          />
        )
      );
    case "turn-fold":
      return (
        <TurnFold
          turn={row.turn}
          end={row.end}
          empty={row.rows.length === 0}
          turnIndex={turnIndices.get(row.turn)}
          forceOpen={forceOpenItemId !== undefined && rowContainsItem(row, forceOpenItemId, ctx.childrenByParent)}
        >
          <RowList
            rows={row.rows}
            turnIndices={turnIndices}
            highlightedItemId={highlightedItemId}
            flashItemId={flashItemId}
            forceOpenItemId={forceOpenItemId}
          />
        </TurnFold>
      );
    case "stopped":
      return <StoppedRow end={row.end} />;
    case "working":
      return <WorkingRow phase={row.phase} />;
  }
}

const spacing: Record<Row["kind"], string> = {
  user: "pb-2",
  "subagents-finished": "pb-2",
  assistant: "pb-3",
  plan: "pb-3",
  subagent: "pb-2",
  work: "pb-1",
  approval: "pb-2",
  answered: "pb-1",
  todos: "pb-3",
  notice: "pb-3",
  "discussion-entry": "pb-3.5",
  "discussion-progress": "pb-3",
  "discussion-graph": "pb-3",
  "turn-fold": "pb-2",
  stopped: "pb-2",
  working: "pb-1",
};

function keyOf(row: Row, i: number): string {
  switch (row.kind) {
    case "work":
      return `work:${row.id}`;
    case "turn-fold":
      return `fold:${row.turn}`;
    case "stopped":
    case "working":
      return `${row.kind}:${i}`;
    default:
      return row.item.id;
  }
}

/** The item a row stands for, so a view elsewhere can scroll it into sight; a work group goes by its first entry. */
function itemIdOf(row: Row): string | undefined {
  switch (row.kind) {
    case "work":
      return row.entries[0]!.id;
    case "turn-fold":
    case "stopped":
    case "working":
      return undefined;
    default:
      return row.item.id;
  }
}

function isPlan(it: Item): boolean {
  return it.body.case === "text" && it.body.value.plan;
}

function rowContainsItem(row: Row, itemId: string, childrenByParent: Map<string, Item[]>): boolean {
  switch (row.kind) {
    case "work":
      return row.entries.some((e) => e.id === itemId);
    case "subagent":
      return row.item.id === itemId || (childrenByParent.get(row.item.id)?.some((c) => c.id === itemId) ?? false);
    case "turn-fold":
      return row.rows.some((r) => rowContainsItem(r, itemId, childrenByParent));
    case "subagents-finished":
      return row.item.id === itemId || (row.rows?.some((r) => rowContainsItem(r, itemId, childrenByParent)) ?? false);
    case "stopped":
    case "working":
      return false;
    default:
      return row.item.id === itemId;
  }
}
