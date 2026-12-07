import { CircleAlertIcon, TriangleAlertIcon } from "lucide-react";

import { NoticeLevel, type Notice } from "@tether/proto/node/v1/item";

import { cn } from "~/lib/utils";

/** Info notices that reach the timeline mark context compaction; warnings and errors are cards. */
export function NoticeRow({ notice }: { notice: Notice }) {
  if (notice.level === NoticeLevel.INFO) {
    return (
      <div className="flex items-center gap-3 py-1 text-muted-foreground text-xs">
        <span className="h-px flex-1 bg-divider" />
        {notice.text}
        <span className="h-px flex-1 bg-divider" />
      </div>
    );
  }
  const error = notice.level === NoticeLevel.ERROR;
  const Icon = error ? CircleAlertIcon : TriangleAlertIcon;
  return (
    <div
      role={error ? "alert" : "status"}
      className={cn(
        "flex items-start gap-2 rounded-card px-3.5 py-3 text-sm",
        error ? "bg-error-surface text-destructive-foreground" : "bg-warning-surface text-warning-foreground",
      )}
    >
      <Icon className="mt-0.5 size-4 shrink-0" />
      <p className="min-w-0 select-text whitespace-pre-wrap break-words">{notice.text}</p>
    </div>
  );
}
