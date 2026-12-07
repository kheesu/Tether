// After t3code apps/web/src/components/chat/TimelineAssistantRows.tsx (MIT, see web/LICENSE-t3code).

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { GitForkIcon } from "lucide-react";

import { Markdown } from "~/components/Markdown";
import { Button } from "~/components/ui/button";
import { cn } from "~/lib/utils";

import { CopyButton } from "./CopyButton";
import { useTimelineCtx } from "./context";
import { RelativeTime } from "./WorkLog";
import { tr } from "~/lib/i18n";

export function AssistantRow({
  itemId,
  text,
  streaming,
  final,
  turnIndex,
  highlighted = false,
  time,
}: {
  itemId?: string;
  text: string;
  streaming: boolean;
  final: boolean;
  turnIndex?: number;
  highlighted?: boolean;
  time: Timestamp | undefined;
}) {
  const { onOpenFile, onRunCommand, resolveMediaUrl, onOpenSubagent, onFork } = useTimelineCtx();
  return (
    <div
      tabIndex={-1}
      data-assistant-item-id={itemId}
      className={cn(
        "group/timeline-row min-w-0 rounded-lg px-0.5 outline-none transition-colors",
        highlighted && "bg-info-surface/55 ring-1 ring-ring/50",
      )}
      data-streaming={streaming || undefined}
    >
      {/* Blocks fade in as they stream. */}
      <Markdown
        text={text}
        streaming={streaming}
        onOpenFile={onOpenFile}
        onRunCommand={onRunCommand}
        resolveMediaUrl={resolveMediaUrl}
        onOpenSubagent={onOpenSubagent}
        className={cn(streaming && "*:transition-opacity *:duration-600 *:starting:opacity-0")}
      />
      {final && !streaming && (
        <div className="-ms-1 mt-1.5 flex items-center gap-1 text-muted-foreground/75">
          <CopyButton text={text} />
          {onFork && turnIndex !== undefined && (
            <Button
              variant="ghost"
              size="icon-xs"
              title={tr("Fork a new session from turn {0}", turnIndex)}
              aria-label={tr("Fork a new session from turn {0}", turnIndex)}
              onClick={() => onFork(turnIndex)}
            >
              <GitForkIcon className="size-3" />
            </Button>
          )}
          <RelativeTime time={time} className="ms-0.5" />
        </div>
      )}
    </div>
  );
}
