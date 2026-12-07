import { XIcon } from "lucide-react";
import { useEffect, useRef, useState, type ComponentType, type ReactNode } from "react";

import { cn } from "~/lib/utils";
import { tr } from "~/lib/i18n";

export interface PaneTab {
  id: string;
  label: ReactNode;
  /** The tooltip, e.g. a file's path. */
  title?: string;
  icon?: ComponentType<{ className?: string }>;
  /** Extra classes on the label, e.g. for an exited terminal. */
  className?: string;
}

const FADE = 24;

/** A mask fading out the edges that have more tabs beyond them. */
function fade(start: boolean, end: boolean): string | undefined {
  if (!start && !end) return undefined;
  return `linear-gradient(to right, ${start ? "transparent" : "#000"}, #000 ${FADE}px, #000 calc(100% - ${FADE}px), ${end ? "transparent" : "#000"})`;
}

/** Tab pills in a pane's header, scrolling sideways (the wheel too), faded where more lie beyond; a middle click closes one. */
export function PaneTabs(props: {
  tabs: PaneTab[];
  active: string | null;
  label: string;
  onSelect: (id: string) => void;
  onClose?: (id: string) => void;
}) {
  const list = useRef<HTMLDivElement>(null);
  const [more, setMore] = useState({ start: false, end: false });
  const measure = () => {
    const strip = list.current!;
    setMore({ start: strip.scrollLeft > 0, end: strip.scrollLeft + strip.clientWidth < strip.scrollWidth - 1 });
  };
  useEffect(() => {
    const observer = new ResizeObserver(measure);
    observer.observe(list.current!);
    return () => observer.disconnect();
  }, []);
  // The current tab scrolls into sight, say when a file opens from elsewhere; only the strip scrolls, not the header around it.
  useEffect(() => {
    const strip = list.current!;
    const tab = strip.querySelector("[data-selected]")?.getBoundingClientRect();
    if (!tab) return;
    const box = strip.getBoundingClientRect();
    // Clear of the faded edges too.
    const past = tab.right + FADE - box.right;
    const before = tab.left - FADE - box.left;
    strip.scrollLeft += past > 0 ? past : Math.min(0, before);
    measure();
  }, [props.active, props.tabs.length]);
  return (
    <div
      ref={list}
      role="tablist"
      aria-label={props.label}
      className="me-1 flex min-w-0 flex-1 items-center gap-1 overflow-x-auto [scrollbar-width:none]"
      style={{ maskImage: fade(more.start, more.end) }}
      onScroll={measure}
      onWheel={(e) => {
        if (e.deltaY !== 0 && e.deltaX === 0) e.currentTarget.scrollLeft += e.deltaY;
      }}
    >
      {props.tabs.map((tab) => {
        const selected = tab.id === props.active;
        return (
          <div
            key={tab.id}
            data-selected={selected || undefined}
            className={cn(
              "group flex h-7 shrink-0 items-center gap-1 rounded-lg ps-2.5 pe-1 text-[15px]",
              selected ? "bg-selected text-foreground" : "text-subtle hover:bg-accent",
              !props.onClose && "pe-2.5",
            )}
            onAuxClick={(e) => e.button === 1 && props.onClose?.(tab.id)}
          >
            <button
              type="button"
              role="tab"
              aria-selected={selected}
              title={tab.title}
              onClick={() => props.onSelect(tab.id)}
              className="flex min-w-0 items-center gap-1.5 outline-none focus-visible:underline"
            >
              {tab.icon && <tab.icon className="size-3.5 shrink-0 opacity-80" />}
              <span className={cn("max-w-48 truncate", tab.className)}>{tab.label}</span>
            </button>
            {props.onClose && (
              <button
                type="button"
                aria-label={tr("Close {0}", typeof tab.label === "string" ? tab.label : tab.id)}
                onClick={() => props.onClose!(tab.id)}
                className="flex size-5 items-center justify-center rounded-md opacity-70 hover:bg-accent hover:opacity-100 [&_svg]:size-3.5"
              >
                <XIcon />
              </button>
            )}
          </div>
        );
      })}
    </div>
  );
}
