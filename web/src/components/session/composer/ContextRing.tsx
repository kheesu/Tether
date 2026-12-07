import { useEffect, useRef } from "react";

import type { SlashCommand } from "@trizano/proto/node/v1/agent";
import type { Item } from "@trizano/proto/node/v1/item";
import type { Session } from "@trizano/proto/node/v1/session";

import { ContextPopover, FOCUSED, setContextOpen, useContextPopover } from "~/components/session/context/ContextPopover";
import { Popover, PopoverTrigger } from "~/components/ui/popover";
import { Tooltip, TooltipPopup, TooltipTrigger } from "~/components/ui/tooltip";
import { formatPercent, formatTokens } from "~/lib/format";
import { cn } from "~/lib/utils";
import { usePaneFocused } from "~/state/split";
import { timelineKey } from "~/state/store";
import { tr } from "~/lib/i18n";

const RADIUS = 2.75; // the pie's stroke runs from the center out to 5.5
const CIRCUMFERENCE = 2 * Math.PI * RADIUS;
/** The least slice drawn once anything is used: a thinner one reads as a line, the dial as a power button. */
const MIN_SLICE = 0.1;

/**
 * How full the context window is, as a dial that opens the environment and
 * context popover. It shows, hollow, before the agent says how big the window is.
 */
export function ContextRing({
  nodeId,
  session,
  items,
  commands,
  onSend,
  className,
  paneId,
}: {
  nodeId: string;
  session: Session;
  items: Item[] | undefined;
  commands: SlashCommand[];
  onSend: (text: string) => void;
  className?: string;
  paneId?: string;
}) {
  const scope = timelineKey(nodeId, session.name);
  const focused = usePaneFocused(paneId);
  // Each composer its own: of a split, one side's ring opens one popover.
  const open = useContextPopover((s) => s.open === scope || (s.open === FOCUSED && focused));
  const trigger = useRef<HTMLButtonElement>(null);
  // Left open, it would pop up again when the session shows next.
  useEffect(
    () => () => {
      if (useContextPopover.getState().open === scope) setContextOpen(null);
    },
    [scope],
  );
  const context = session.context;
  const size = Number(context?.windowTokens ?? 0n);
  const used = Number(context?.usedTokens ?? 0n);
  const share = size > 0 ? Math.min(1, used / size) : 0;
  const label = size > 0 ? tr("Context {0} / {1} ({2})", formatTokens(used), formatTokens(size), formatPercent(share)) : tr("Context");

  return (
    <Popover open={open} onOpenChange={(o) => setContextOpen(o ? scope : null)}>
      {/* Off rather than unwrapped while open, so the popover keeps the same trigger element. */}
      <Tooltip disabled={open}>
        <TooltipTrigger
          render={
            <PopoverTrigger
              ref={trigger}
              aria-label={tr("Context")}
              className={cn(
                "inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-full text-muted-foreground outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring",
                share >= 0.9 ? "text-destructive" : share >= 0.75 && "text-warning",
                className,
              )}
            />
          }
        >
          {/* A dial filling like a pie, so a little use reads as a slice rather than a spinner's arc. */}
          <svg viewBox="0 0 16 16" className="-rotate-90 size-4" fill="none" stroke="currentColor" aria-hidden>
            <circle cx="8" cy="8" r="7" strokeWidth="1.25" opacity="0.45" />
            {share > 0 && (
              <circle
                cx="8"
                cy="8"
                r={RADIUS}
                strokeWidth={2 * RADIUS}
                strokeDasharray={CIRCUMFERENCE}
                strokeDashoffset={CIRCUMFERENCE * (1 - Math.max(share, MIN_SLICE))}
              />
            )}
          </svg>
        </TooltipTrigger>
        <TooltipPopup side="top" className="max-w-64">
          {label}
        </TooltipPopup>
      </Tooltip>
      <ContextPopover
        nodeId={nodeId}
        session={session}
        items={items}
        commands={commands}
        onSend={onSend}
        composer={() => trigger.current!.closest("[data-composer]")}
      />
    </Popover>
  );
}
