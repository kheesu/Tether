// Adapted from t3code (MIT License, see web/LICENSE-t3code): apps/web/src/components/chat/ComposerPrimaryActions.tsx.

import { cn } from "~/lib/utils";

import { Hint } from "~/components/ui/hint";
import { tr } from "~/lib/i18n";

const ROUND = "inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-full outline-none transition-[opacity,scale,background-color] duration-120 starting:scale-60 starting:opacity-0 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1 focus-visible:ring-offset-background";

/**
 * Send, or stop while the agent works and nothing is typed. Typing during a
 * turn queues the message when the composer keeps a queue, else leaves send
 * disabled until the turn ends.
 */
export function SendButton({
  running,
  empty,
  disabled,
  queues,
  onSend,
  onStop,
}: {
  running: boolean;
  empty: boolean;
  disabled: boolean;
  queues?: boolean;
  onSend: () => void;
  onStop?: (() => void) | undefined;
}) {
  if (running && empty && onStop) {
    return (
      <Hint label={tr("Stop (Esc)")}>
        <button type="button" aria-label={tr("Stop")} onClick={onStop} className={cn(ROUND, "bg-primary text-primary-foreground hover:bg-primary/90")}>
          <svg viewBox="0 0 8 8" className="size-2" fill="currentColor" aria-hidden>
            <rect width="8" height="8" rx="1.5" />
          </svg>
        </button>
      </Hint>
    );
  }
  const off = disabled || empty || (running && !queues);
  return (
    <Hint label={running && !empty ? (queues ? tr("Queue; sent automatically when the turn ends") : tr("Send when this turn ends")) : ""}>
      <button
        type="button"
        aria-label={tr("Send")}
        aria-disabled={off}
        onClick={() => !off && onSend()}
        className={cn(ROUND, "bg-clay-emphasized text-white", off ? "cursor-default bg-clay-emphasized/40 dark:bg-foreground/10 dark:text-foreground/40" : "hover:bg-clay")}
      >
        <svg viewBox="0 0 14 14" className="size-3.5" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
          <path d="M7 11.5V2.5M7 2.5L3 6.5M7 2.5L11 6.5" />
        </svg>
      </button>
    </Hint>
  );
}
