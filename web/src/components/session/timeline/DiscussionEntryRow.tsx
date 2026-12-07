import { Link } from "@tanstack/react-router";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { ArrowUpRightIcon, CrownIcon } from "lucide-react";

import {
  DiscussionEntryKind,
  DiscussionVoteStatus,
  type DiscussionEntry,
} from "@trizano/proto/node/v1/item";

import { AgentIcon } from "~/components/AgentIcon";
import { Markdown } from "~/components/Markdown";
import {
  confidenceLabel,
  entryStageLabel,
  extraEntryFields,
  roleLabel,
  voteStatusLabel,
} from "~/lib/discussion";
import { formatElapsed } from "~/lib/format";
import { cn } from "~/lib/utils";
import { sessionIdOf } from "~/state/store";

import { CopyButton } from "./CopyButton";
import { useTimelineCtx } from "./context";
import { hoverReveal, RowTime } from "./WorkLog";
import { tr } from "~/lib/i18n";

export function DiscussionEntryRow({
  itemId,
  entry,
  highlighted = false,
  time,
}: {
  itemId: string;
  entry: DiscussionEntry;
  highlighted?: boolean;
  time: Timestamp | undefined;
}) {
  const { nodeId, session, onOpenFile, onRunCommand, resolveMediaUrl } = useTimelineCtx();
  const isSynthesis = entry.kind === DiscussionEntryKind.SYNTHESIS;
  const mode = session.discussion!.modeSnapshot!;
  const roleText = roleLabel(mode, entry.role);
  const stageText = entryStageLabel(entry);
  const confText = confidenceLabel(entry.confidence);
  const statusText = voteStatusLabel(entry.status);
  const extraFields = extraEntryFields(entry);
  const targetNode = entry.nodeId || nodeId;
  const targetSessionId = entry.session ? sessionIdOf(entry.session) : "";
  const durSeconds = Number(entry.durationMs) / 1000;

  return (
    <article
      tabIndex={-1}
      data-assistant-item-id={itemId}
      className={cn(
        "group/timeline-row relative min-w-0 rounded-card border px-4 py-3.5 outline-none transition-colors",
        isSynthesis
          ? "border-clay/40 bg-clay/[0.045] shadow-xs"
          : "border-border/80 bg-card/70",
        highlighted && "ring-1 ring-ring/60",
      )}
    >
      {/* Header: brand avatar, participant name, role & round pills, child session link */}
      <div className="mb-2.5 flex flex-wrap items-center gap-2">
        <span
          className={cn(
            "inline-flex size-7 shrink-0 items-center justify-center rounded-full border",
            isSynthesis ? "border-clay/40 bg-clay/12" : "border-border/80 bg-background/80",
          )}
        >
          <AgentIcon agent={entry.agent} className="size-4" />
        </span>

        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
          <span className="font-medium text-foreground text-sm">
            {entry.participantName || entry.participantId}
          </span>
          {isSynthesis && (
            <span className="inline-flex items-center gap-1 rounded-full bg-clay/15 px-2 py-0.5 font-medium text-[11px] text-clay">
              <CrownIcon className="size-3" />
              <span>{stageText}</span>
            </span>
          )}
          {roleText && (
            <span className="rounded-full border border-border/75 bg-background/70 px-2 py-0.5 text-[11px] text-muted-foreground">
              {roleText}
            </span>
          )}
          {!isSynthesis && (
            <span className="rounded-full bg-accent/80 px-2 py-0.5 text-[11px] text-muted-foreground">
              {entry.round > 0 ? tr("Turn {0} · {1}", entry.round, stageText) : stageText}
            </span>
          )}
          {entry.model && (
            <span className="hidden font-mono text-[11px] text-muted-foreground/75 sm:inline">
              {entry.model}
            </span>
          )}
        </div>

        {targetSessionId && (
          <Link
            to="/s/$node/$session"
            params={{ node: targetNode, session: targetSessionId }}
            title={tr("Go to this participant's child session for its full reasoning and tool calls")}
            className="inline-flex shrink-0 items-center gap-0.5 rounded-md border border-border/70 bg-background/60 px-2 py-0.5 text-[11px] text-muted-foreground transition-colors hover:border-clay/40 hover:bg-accent hover:text-foreground"
          >
            <span>{tr("Child session")}</span>
            <ArrowUpRightIcon className="size-3" />
          </Link>
        )}
      </div>

      {/* Stance, confidence, PASS/BLOCKED and custom output field capsules */}
      {(entry.stance || confText || statusText || extraFields.length > 0) && (
        <div className="mb-2.5 flex flex-wrap items-center gap-1.5">
          {entry.stance && (
            <span className="inline-flex items-center gap-1 rounded-full border border-clay/30 bg-clay/10 px-2.5 py-0.5 font-medium text-[11px] text-clay">
              <span>{tr("Position")}</span>
              <span className="text-foreground">{entry.stance}</span>
            </span>
          )}
          {confText && (
            <span
              className={cn(
                "rounded-full border px-2 py-0.5 text-[11px]",
                entry.confidence === "high"
                  ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300"
                  : entry.confidence === "medium"
                    ? "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300"
                    : "border-border bg-accent/60 text-muted-foreground",
              )}
            >
              {confText}
            </span>
          )}
          {statusText && (
            <span
              className={cn(
                "rounded-full border px-2 py-0.5 font-mono text-[11px]",
                entry.status === DiscussionVoteStatus.PASS
                  ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300"
                  : entry.status === DiscussionVoteStatus.BLOCKED
                    ? "border-destructive/40 bg-destructive/10 text-destructive"
                    : "border-border bg-accent text-muted-foreground",
              )}
            >
              {statusText}
            </span>
          )}
          {extraFields.map(([key, val]) => (
            <span
              key={key}
              className="inline-flex items-center gap-1 rounded-full border border-border/80 bg-accent/60 px-2 py-0.5 text-[11px]"
            >
              <span className="font-mono text-muted-foreground">{key}:</span>
              <span className="text-foreground">{val}</span>
            </span>
          ))}
        </div>
      )}

      {/* Markdown message body */}
      <Markdown
        text={entry.text}
        streaming={false}
        onOpenFile={onOpenFile}
        onRunCommand={onRunCommand}
        resolveMediaUrl={resolveMediaUrl}
      />

      {/* Footer hover chrome */}
      <div className={cn(hoverReveal, "-ms-1 mt-2 flex items-center gap-2")}>
        <CopyButton text={entry.text} />
        <RowTime time={time} className="opacity-100" />
        {durSeconds >= 0.1 && (
          <span className="text-[11px] text-muted-foreground tabular-nums">
            {formatElapsed(durSeconds)}
          </span>
        )}
      </div>
    </article>
  );
}
