import { XIcon } from "lucide-react";
import { useEffect, useState } from "react";

import { Button } from "~/components/ui/button";
import { useAppStore } from "~/state/store";
import { tr, trx } from "~/lib/i18n";

const SHOW_AFTER_MS = 10_000;
const MAX_LINKS = 3;

/**
 * Browser-only banner offering other cached entries when the current entry
 * stays unreachable for 10 seconds (decentralization-spec S18.4).
 */
export function EntryFallbackBanner() {
  const stream = useAppStore((s) => s.stream);
  const entries = useAppStore((s) => s.entries);
  const [delayed, setDelayed] = useState(false);
  const [dismissed, setDismissed] = useState(false);

  useEffect(() => {
    if (stream !== "reconnecting") {
      setDelayed(false);
      setDismissed(false);
      return;
    }
    const timer = setTimeout(() => setDelayed(true), SHOW_AFTER_MS);
    return () => clearTimeout(timer);
  }, [stream]);

  if (!delayed || dismissed) return null;
  const others = entries.filter((e) => e.origin !== window.location.origin).slice(0, MAX_LINKS);
  if (others.length === 0) return null;

  return (
    <div
      role="status"
      className="flex shrink-0 items-center justify-between gap-3 border-warning/30 border-b bg-warning/10 px-3 py-2 text-warning-foreground text-xs sm:px-4"
    >
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        <span>{tr("This entry can't be reached right now. You can use another entry:")}</span>
        {others.map((e) => (
          <a
            key={e.name}
            href={e.origin}
            target="_blank"
            rel="noreferrer"
            className="font-medium underline underline-offset-2 hover:text-foreground"
          >{trx("{0} ({1}) ↗", e.title, new URL(e.origin).host)}</a>
        ))}
      </div>
      <Button
        size="icon-xs"
        variant="ghost"
        aria-label={tr("Dismiss")}
        className="shrink-0 text-warning-foreground hover:text-foreground"
        onClick={() => setDismissed(true)}
      >
        <XIcon className="size-3.5" />
      </Button>
    </div>
  );
}
