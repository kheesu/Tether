import { MessageCircleIcon, QuoteIcon } from "lucide-react";
import { useEffect, useRef, useState, type RefObject } from "react";
import { tr } from "~/lib/i18n";

interface SelectionTarget {
  itemId: string;
  quote: string;
  x: number;
  y: number;
  below: boolean;
}

function findAssistantItemId(node: Node | null): string | null {
  let cur: Node | null = node;
  while (cur) {
    if (cur instanceof HTMLElement) {
      const id = cur.getAttribute("data-assistant-item-id");
      if (id) return id;
    }
    cur = cur.parentNode;
  }
  return null;
}

/**
 * Floating action bar shown when selecting text inside an assistant response:
 * sits above the selection on desktop and below on coarse touch screens to
 * avoid the OS native copy menu. The quote goes to the composer, or to the
 * side chat to ask about it there.
 */
export function SelectionMenu({
  containerRef,
  onQuote,
  onAskSide,
}: {
  containerRef: RefObject<HTMLDivElement | null>;
  onQuote?: (itemId: string, quote: string) => void;
  onAskSide?: (itemId: string, quote: string) => void;
}) {
  const [target, setTarget] = useState<SelectionTarget | null>(null);
  const menuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!onQuote) return;
    const readSelection = () => {
      const container = containerRef.current;
      const sel = window.getSelection();
      if (!container || !sel || sel.isCollapsed || sel.rangeCount === 0) {
        setTarget(null);
        return;
      }
      const quote = sel.toString().trim();
      if (quote.length < 2) {
        setTarget(null);
        return;
      }
      const range = sel.getRangeAt(0);
      if (!container.contains(range.commonAncestorContainer)) {
        setTarget(null);
        return;
      }
      const itemId = findAssistantItemId(range.startContainer) ?? findAssistantItemId(range.commonAncestorContainer);
      if (!itemId) {
        setTarget(null);
        return;
      }
      const rect = range.getBoundingClientRect();
      if (rect.width === 0 && rect.height === 0) return;
      const coarse = window.matchMedia("(pointer: coarse)").matches;
      const below = coarse || rect.top < 72;
      const x = Math.min(window.innerWidth - 140, Math.max(140, rect.left + rect.width / 2));
      const y = below ? Math.min(window.innerHeight - 64, rect.bottom + 10) : Math.max(12, rect.top - 44);
      setTarget({ itemId, quote, x, y, below });
    };

    const onPointerUp = () => requestAnimationFrame(readSelection);
    const onSelectionChange = () => {
      const sel = window.getSelection();
      if (!sel || sel.isCollapsed) setTarget(null);
    };
    const onPointerDown = (e: PointerEvent) => {
      if (menuRef.current?.contains(e.target as Node)) return;
      setTarget(null);
    };
    // The bar sits where the selection was, so the timeline scrolling it away closes the bar.
    const scroller = containerRef.current!;
    const onScroll = () => setTarget(null);

    document.addEventListener("pointerup", onPointerUp);
    document.addEventListener("selectionchange", onSelectionChange);
    document.addEventListener("pointerdown", onPointerDown);
    scroller.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      document.removeEventListener("pointerup", onPointerUp);
      document.removeEventListener("selectionchange", onSelectionChange);
      document.removeEventListener("pointerdown", onPointerDown);
      scroller.removeEventListener("scroll", onScroll);
    };
  }, [containerRef, onQuote]);

  if (!target || !onQuote) return null;

  const commit = (to: (itemId: string, quote: string) => void) => {
    to(target.itemId, target.quote);
    window.getSelection()?.removeAllRanges();
    setTarget(null);
  };

  const half = onAskSide ? 128 : 60;
  const clampedX =
    window.innerWidth <= half * 2 + 24
      ? window.innerWidth / 2
      : Math.min(window.innerWidth - half - 12, Math.max(half + 12, target.x));

  return (
    <div
      ref={menuRef}
      role="toolbar"
      aria-label={tr("Selection actions")}
      style={{ left: clampedX, top: target.y }}
      // Keep the selection intact when clicking the buttons.
      onPointerDown={(e) => e.preventDefault()}
      className="glass-surface fixed z-40 flex max-w-[calc(100vw-24px)] -translate-x-1/2 items-center gap-1 rounded-full border border-border/80 p-1 shadow-panel"
    >
      <button
        type="button"
        onClick={() => commit(onQuote)}
        className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-full px-3 text-foreground text-xs font-medium transition-colors hover:bg-accent"
      >
        <QuoteIcon className="size-3.5 text-clay" />
        <span>{tr("Add to conversation")}</span>
      </button>
      {onAskSide && (
        <>
          <span className="h-4 w-px bg-divider" aria-hidden />
          <button
            type="button"
            onClick={() => commit(onAskSide)}
            className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-full px-3 text-foreground text-xs font-medium transition-colors hover:bg-accent"
          >
            <MessageCircleIcon className="size-3.5 text-info-foreground" />
            <span>{tr("Ask in the side chat")}</span>
          </button>
        </>
      )}
    </div>
  );
}
