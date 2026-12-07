import { Link } from "@tanstack/react-router";
import { AlertTriangleIcon, CheckIcon, ClockIcon, XCircleIcon } from "lucide-react";

import type { DiscussionProgress } from "@trizano/proto/node/v1/item";

import { AgentIcon } from "~/components/AgentIcon";
import { participantStateLabel } from "~/lib/discussion";
import { cn } from "~/lib/utils";
import { sessionIdOf } from "~/state/store";

import { useTimelineCtx } from "./context";
import { tr, trx } from "~/lib/i18n";

export function DiscussionProgressRow({ progress }: { progress: DiscussionProgress }) {
  const { nodeId } = useTimelineCtx();
  const anyRunning = progress.participants.some(
    (p) => p.state === "running" || p.state === "needs_input" || p.state === "stalled",
  );

  return (
    <div className="rounded-card border border-border/75 bg-card/55 px-3.5 py-2.5 text-xs">
      <div className="mb-2 flex items-center gap-2">
        <span
          className={cn(
            "size-1.5 shrink-0 rounded-full",
            anyRunning ? "bg-clay status-pulse" : "bg-emerald-500",
          )}
        />
        <span className="font-medium text-foreground">
          {progress.round > 0 ? tr("Turn {0} · ", progress.round) : ""}
          {progress.phaseName || tr("Discussion progress")}
        </span>
        <span className="ms-auto text-[11px] text-muted-foreground tabular-nums">{trx("{0}/{1} complete", progress.participants.filter((p) => p.state === "done").length, progress.participants.length)}</span>
      </div>

      <div className="flex flex-wrap gap-1.5">
        {progress.participants.map((p) => {
          const targetNode = p.nodeId || nodeId;
          const targetSess = p.session ? sessionIdOf(p.session) : "";
          const badge = (
            <span
              className={cn(
                "inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 transition-colors",
                p.state === "needs_input"
                  ? "border-warning/50 bg-warning/10 text-warning"
                  : p.state === "stalled"
                    ? "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300"
                    : p.state === "failed"
                      ? "border-destructive/40 bg-destructive/10 text-destructive"
                      : p.state === "done"
                        ? "border-emerald-500/30 bg-emerald-500/8 text-foreground"
                        : "border-border/80 bg-background/70 text-foreground",
                targetSess && "hover:border-clay/45 hover:bg-accent",
              )}
            >
              <AgentIcon agent={p.agent} className="size-3.5 shrink-0" />
              <span className="font-medium">{p.participantName || p.participantId}</span>
              <StateIndicator state={p.state} />
              <span className="text-[11px] text-muted-foreground">{participantStateLabel(p.state)}</span>
            </span>
          );

          if (!targetSess) return <span key={p.participantId}>{badge}</span>;
          return (
            <Link
              key={p.participantId}
              to="/s/$node/$session"
              params={{ node: targetNode, session: targetSess }}
              title={tr("View {0}'s child session", p.participantName)}
            >
              {badge}
            </Link>
          );
        })}
      </div>
    </div>
  );
}

function StateIndicator({ state }: { state: string }) {
  switch (state) {
    case "running":
      return <span className="size-1.5 shrink-0 rounded-full bg-clay status-pulse" />;
    case "done":
      return <CheckIcon className="size-3 shrink-0 text-emerald-500" />;
    case "needs_input":
      return <AlertTriangleIcon className="size-3 shrink-0 text-warning" />;
    case "stalled":
      return <ClockIcon className="size-3 shrink-0 text-amber-500" />;
    case "failed":
      return <XCircleIcon className="size-3 shrink-0 text-destructive" />;
    default:
      return <span className="size-1.5 shrink-0 rounded-full bg-muted-foreground/50" />;
  }
}
