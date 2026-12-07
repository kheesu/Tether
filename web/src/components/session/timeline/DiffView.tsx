// Diff stat after t3code apps/web/src/components/chat/DiffStatLabel.tsx (MIT, see web/LICENSE-t3code).

import { CheckIcon, CopyIcon } from "lucide-react";

import type { FileChange } from "@trizano/proto/node/v1/item";

import { useCopyToClipboard } from "~/hooks/useCopyToClipboard";
import { relativeTo } from "~/lib/git";
import { cn } from "~/lib/utils";
import { diffStat } from "~/lib/workLog";
import { panes, wsKey } from "~/state/panes";
import { timelineKey, useAppStore } from "~/state/store";

import { useTimelineCtx } from "./context";
import { tr } from "~/lib/i18n";

export function DiffStat({ adds, dels, aligned, className }: { adds: number; dels: number; aligned?: boolean; className?: string }) {
  return (
    <span
      aria-label={tr("{0} lines added, {1} deleted", adds, dels)}
      className={cn(
        "font-mono text-xs tabular-nums",
        aligned ? "inline-grid grid-cols-[4ch_4ch] gap-2 text-right" : "inline-flex gap-1",
        className,
      )}
    >
      <span className="text-diff-addition-foreground">+{adds}</span>
      <span className="text-diff-deletion-foreground">−{dels}</span>
    </span>
  );
}

export function DiffView({ change }: { change: FileChange }) {
  const { adds, dels } = diffStat(change.unifiedDiff);
  const { copyToClipboard, isCopied } = useCopyToClipboard();
  const CopyMark = isCopied ? CheckIcon : CopyIcon;
  const { nodeId, session, onOpenFile } = useTimelineCtx();
  const root = useAppStore((s) => (nodeId && session ? s.nodes[nodeId]?.workspaces[session.workspace]?.path : undefined));
  const openFile = onOpenFile
    ? () => onOpenFile(change.path)
    : root && nodeId && session
      ? () => panes.openFile(timelineKey(nodeId, session.name), wsKey(nodeId, session.workspace), relativeTo(root, change.path))
      : undefined;
  return (
    <div className="overflow-hidden rounded-lg border border-border bg-card">
      <div className="flex h-8 items-center gap-3 border-border border-b ps-3 pe-1.5">
        <span className="min-w-0 flex-1 truncate">
          {openFile ? (
            <button
              type="button"
              title={tr("Open {0} in the Files pane", change.path)}
              onClick={openFile}
              className="max-w-full cursor-pointer truncate font-mono text-muted-foreground text-xs underline decoration-dotted underline-offset-4 hover:text-foreground"
            >
              {change.path}
            </button>
          ) : (
            <span className="max-w-full truncate font-mono text-muted-foreground text-xs">{change.path}</span>
          )}
        </span>
        <DiffStat adds={adds} dels={dels} aligned />
        <button
          type="button"
          aria-label={isCopied ? tr("Copied") : tr("Copy patch")}
          onClick={() => copyToClipboard(change.unifiedDiff)}
          className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground"
        >
          <CopyMark className="size-3" />
        </button>
      </div>
      <div className="max-h-96 overflow-auto py-1">
        <div className="code-surface w-max min-w-full">
          {change.unifiedDiff.split("\n").map((line, i) => (
            <DiffLine key={i} line={line} />
          ))}
        </div>
      </div>
    </div>
  );
}

function DiffLine({ line }: { line: string }) {
  if (line.startsWith("+++") || line.startsWith("---") || line.startsWith("@@")) {
    return <div className="whitespace-pre px-3 text-muted-foreground">{line}</div>;
  }
  const sign = line[0];
  const added = sign === "+";
  const removed = sign === "-";
  return (
    <div
      className={cn(
        "flex min-h-5 whitespace-pre border-transparent border-s-2 pe-3",
        added && "border-diff-addition-foreground bg-diff-addition",
        removed && "border-diff-deletion-foreground bg-diff-deletion",
      )}
    >
      <span
        className={cn(
          "w-5 shrink-0 select-none text-center font-semibold",
          added && "text-(--diff-addition-sign)",
          removed && "text-(--diff-deletion-sign)",
        )}
      >
        {added ? "+" : removed ? "−" : ""}
      </span>
      <span className="text-foreground/85">{added || removed || sign === " " ? line.slice(1) : line}</span>
    </div>
  );
}
