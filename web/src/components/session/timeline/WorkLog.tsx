// Work-log row primitives. Adapted from t3code apps/web/src/components/chat/WorkLog.tsx
// and TimelineRowParts.tsx (MIT, see web/LICENSE-t3code).

import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt";
import { ChevronRightIcon } from "lucide-react";
import { createContext, use, useEffect, useState, type ReactNode } from "react";

import { formatClock, formatRelativeTime } from "~/lib/format";
import { useSetting } from "~/lib/settings";
import { cn } from "~/lib/utils";
import { tr } from "~/lib/i18n";

export interface LineProps {
  icon?: ReactNode;
  label: ReactNode;
  /** Rendered immediately after the label text (e.g. a hover-reveal disclosure chevron). */
  inlineTrailing?: ReactNode;
  /** Rendered flush to the trailing edge of the row. */
  trailing?: ReactNode;
  /** Wrap the label instead of truncating it to one line. */
  wrap?: boolean;
}

export function WorkLine({ icon, label, inlineTrailing, trailing, wrap }: LineProps) {
  return (
    <div className={cn("flex min-h-5 min-w-0 gap-1.5 text-sm leading-6", wrap ? "items-start" : "items-center")}>
      {icon && (
        <span className="flex size-4 shrink-0 items-center justify-center text-muted-foreground [&_svg]:size-3.5">{icon}</span>
      )}
      <div className={cn("inline-flex min-w-0 max-w-full items-center gap-1 text-subtle", wrap && "items-start")}>
        <span className={cn("min-w-0", !wrap && "truncate")}>{label}</span>
        {inlineTrailing}
      </div>
      {trailing && <div className="ms-auto flex shrink-0 items-center gap-1.5">{trailing}</div>}
    </div>
  );
}

const rowClass = "group/timeline-row relative w-full min-w-0 rounded-md py-0.5 text-left";
const focusRing = "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/70";

/**
 * Counts the reader's jumps: a fold closed by hand after one jump opens again
 * on the next to what it holds, though the target stayed the same.
 */
export const JumpContext = createContext(0);

/** An open state that starts as given, and opens from outside when it holds what the reader jumps to. */
export function useFold(forceOpen: boolean, initial = false): [open: boolean, toggle: () => void] {
  const jump = use(JumpContext);
  const [open, setOpen] = useState(initial || forceOpen);
  useEffect(() => {
    if (forceOpen) setOpen(true);
  }, [forceOpen, jump]);
  return [open, () => setOpen(!open)];
}

/** A work line; with details it toggles them open below itself, or runs onClick while keeping a chevron for details. */
export function LogRow({
  details,
  chevron,
  forceOpen = false,
  onClick,
  ...line
}: LineProps & { details?: ReactNode; chevron?: boolean; forceOpen?: boolean; onClick?: () => void }) {
  const [open, toggle] = useFold(forceOpen);
  if (details === undefined && !onClick) {
    return (
      <div className={rowClass}>
        <WorkLine {...line} />
      </div>
    );
  }
  if (onClick) {
    return (
      <div className={rowClass}>
        <div className="flex min-w-0 items-center">
          <button
            type="button"
            onClick={onClick}
            className={cn("min-w-0 flex-1 cursor-pointer rounded-md text-left hover:bg-accent/50", focusRing)}
          >
            <WorkLine {...line} />
          </button>
          {details !== undefined && (
            <button
              type="button"
              aria-expanded={open}
              aria-label={open ? tr("Hide details") : tr("Show details")}
              title={open ? tr("Hide details") : tr("Show details")}
              onClick={toggle}
              className={cn(
                "ms-0.5 flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground",
                focusRing,
              )}
            >
              <Chevron open={open} />
            </button>
          )}
        </div>
        {open && details}
      </div>
    );
  }
  const showChevron = chevron ?? true;
  return (
    <div className={rowClass}>
      <button type="button" aria-expanded={open} onClick={toggle} className={cn("w-full cursor-pointer rounded-md text-left", focusRing)}>
        <WorkLine
          {...line}
          inlineTrailing={
            <>
              {line.inlineTrailing}
              {showChevron && <Chevron open={open} hoverOnly />}
            </>
          }
        />
      </button>
      {open && details}
    </div>
  );
}

export function Chevron({ open, hoverOnly = false, className }: { open: boolean; hoverOnly?: boolean; className?: string }) {
  return (
    <ChevronRightIcon
      className={cn(
        "size-3.5 shrink-0 text-muted-foreground transition-[transform,opacity] duration-150",
        open && "rotate-90",
        hoverOnly &&
          !open &&
          "opacity-0 group-hover/timeline-row:opacity-100 group-focus-within/timeline-row:opacity-100 pointer-coarse:opacity-100",
        className,
      )}
    />
  );
}

/** Expanded content under a work line. */
export function WorkDetails({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn("max-h-96 overflow-auto py-1 select-text", className)}>{children}</div>;
}

/** The row's time, shown while the row is hovered or focused. */
export function RowTime({ time, className }: { time: Timestamp | undefined; className?: string }) {
  // formatClock reads the time format; the rows stay on screen when it changes.
  useSetting("timeFormat");
  if (!time) return null;
  const date = timestampDate(time);
  return (
    <time
      dateTime={date.toISOString()}
      title={date.toLocaleString()}
      className={cn(
        "shrink-0 whitespace-nowrap text-muted-foreground text-xs tabular-nums opacity-0 transition-opacity group-hover/timeline-row:opacity-100 group-focus-within/timeline-row:opacity-100 pointer-coarse:opacity-100",
        className,
      )}
    >
      {formatClock(date)}
    </time>
  );
}

/** Relative time ("刚刚", "3 分钟前") with full timestamp on hover; refreshes every minute. */
export function RelativeTime({ time, className }: { time: Timestamp | undefined; className?: string }) {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), 60_000);
    return () => clearInterval(id);
  }, []);
  if (!time) return null;
  const date = timestampDate(time);
  return (
    <time
      dateTime={date.toISOString()}
      title={date.toLocaleString()}
      className={cn("shrink-0 whitespace-nowrap text-muted-foreground/80 text-xs tabular-nums", className)}
    >
      {formatRelativeTime(date, now)}
    </time>
  );
}

/**
 * Chrome under a message that appears while the row is hovered or focused.
 * Touch screens have no hover: there it takes no room until a tap focuses
 * the row, which therefore takes tabIndex -1.
 */
export const hoverReveal =
  "flex items-center gap-1 opacity-0 transition-opacity duration-200 group-hover/timeline-row:opacity-100 group-focus-within/timeline-row:opacity-100 pointer-coarse:not-group-focus-within/timeline-row:hidden";
