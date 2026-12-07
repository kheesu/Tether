import { ArrowRightIcon, GitForkIcon } from "lucide-react";
import { Fragment, useState } from "react";

import type { DiscussionGraph } from "@trizano/proto/node/v1/item";

import { Button } from "~/components/ui/button";
import { cn } from "~/lib/utils";

import { DiscussionGraphDialog } from "./DiscussionGraphDialog";
import { tr, trx } from "~/lib/i18n";

/**
 * Collapsed discussion tree card reused in both the timeline (per-run tree)
 * and the room setup page (debounced flow preview).
 */
export function DiscussionGraphCard({
  graph,
  nodeId,
  onJumpToItem,
  title = tr("Discussion tree"),
  note,
  buttonLabel = tr("View discussion tree"),
  dialogTitle = title,
  error,
  loading = false,
  className,
}: {
  graph: DiscussionGraph | undefined;
  nodeId?: string;
  onJumpToItem?: (itemId: string) => void;
  title?: string;
  note?: string;
  buttonLabel?: string;
  dialogTitle?: string;
  error?: string | null;
  loading?: boolean;
  className?: string;
}) {
  const [open, setOpen] = useState(false);
  const hasGraph = !error && graph !== undefined;
  const hasActive = hasGraph && graph.activeStage >= 0 && graph.activeStage < graph.stages.length;

  return (
    <>
      <div className={cn("rounded-card border border-border/75 bg-card/55 px-3.5 py-2.5 text-xs", className)}>
        <div className="flex flex-wrap items-center gap-2">
          <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
            <GitForkIcon className="size-3.5 shrink-0 text-clay" />
            <span>{title}</span>
          </span>
          {note && <span className="text-[11px] text-muted-foreground">{note}</span>}
          {hasGraph && (
            <>
              <span className="text-[11px] text-muted-foreground tabular-nums">{trx("{0} stages · {1} messages", graph.stages.length, graph.entryCount)}</span>
              <Button
                type="button"
                variant="outline"
                size="chip"
                onClick={() => setOpen(true)}
                className="ms-auto gap-1 border-clay/35 text-clay hover:bg-clay/10"
              >
                <span>{buttonLabel}</span>
              </Button>
            </>
          )}
        </div>

        {error ? (
          <p className="mt-2 break-words text-[11px] text-destructive">{error}</p>
        ) : hasGraph && graph.stages.length > 0 ? (
          <div className="mt-2 flex items-center gap-1 overflow-x-auto pb-0.5">
            {graph.stages.map((stage, idx) => {
              const active = hasActive && idx === graph.activeStage;
              const completed = !hasActive || idx < graph.activeStage;
              return (
                <Fragment key={`${idx}:${stage}`}>
                  {idx > 0 && <ArrowRightIcon className="size-3 shrink-0 text-muted-foreground/50" aria-hidden />}
                  <span
                    className={cn(
                      "inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-[11px]",
                      active
                        ? "border-clay/50 bg-clay/12 font-medium text-clay"
                        : completed
                          ? "border-border/80 bg-background/70 text-foreground"
                          : "border-border/60 bg-background/40 text-muted-foreground",
                    )}
                  >
                    {active && <span className="size-1.5 shrink-0 rounded-full bg-clay status-pulse" />}
                    <span>{stage}</span>
                  </span>
                </Fragment>
              );
            })}
          </div>
        ) : loading ? (
          <p className="mt-2 text-[11px] text-muted-foreground">{tr("Generating the flow preview…")}</p>
        ) : null}
      </div>

      {graph && (
        <DiscussionGraphDialog
          open={open}
          onOpenChange={setOpen}
          graph={graph}
          title={dialogTitle}
          nodeId={nodeId}
          onJumpToItem={onJumpToItem}
        />
      )}
    </>
  );
}
