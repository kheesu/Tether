// After t3code apps/web/src/components/chat/ProposedPlanCard.tsx (MIT, see web/LICENSE-t3code).

import { PlayIcon } from "lucide-react";
import { useState, useTransition } from "react";

import { Markdown } from "~/components/Markdown";
import { Button } from "~/components/ui/button";
import { Spinner } from "~/components/ui/spinner";
import { cn } from "~/lib/utils";

import { CopyButton } from "./CopyButton";
import { useTimelineCtx } from "./context";
import { tr } from "~/lib/i18n";

const COLLAPSE_CHARS = 900;

/** A proposed plan; onRun, when given, starts carrying it out. */
export function PlanCard({ text, onRun }: { text: string; onRun?: (() => Promise<void>) | undefined }) {
  const { onOpenFile, onRunCommand, resolveMediaUrl } = useTimelineCtx();
  const [expanded, setExpanded] = useState(false);
  const [starting, startTransition] = useTransition();
  const long = text.length > COLLAPSE_CHARS;
  const collapsed = long && !expanded;
  return (
    <div className="rounded-card border border-border bg-card p-4">
      <div className="flex items-center justify-between gap-3">
        <h3 className="font-medium text-sm">{tr("Plan")}</h3>
        <CopyButton text={text} label={tr("Copy plan")} />
      </div>
      <div className={cn("relative mt-3", collapsed && "max-h-104 overflow-hidden")}>
        <Markdown text={text} onOpenFile={onOpenFile} onRunCommand={onRunCommand} resolveMediaUrl={resolveMediaUrl} />
        {collapsed && (
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-24 bg-linear-to-t from-card via-card/80 to-transparent" />
        )}
      </div>
      {(long || onRun) && (
        <div className="mt-3 flex items-center justify-between gap-2">
          {long ? (
            <Button variant="ghost" size="xs" onClick={() => setExpanded(!expanded)}>
              {expanded ? tr("Collapse plan") : tr("Expand plan")}
            </Button>
          ) : (
            <span />
          )}
          {onRun && (
            <Button size="xs" disabled={starting} onClick={() => startTransition(onRun)}>
              {starting ? <Spinner className="size-3.5" /> : <PlayIcon />}{tr("Carry out the plan")}</Button>
          )}
        </div>
      )}
    </div>
  );
}
