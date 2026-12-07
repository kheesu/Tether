import { relativePath } from "~/components/panes/files/files";
import { useTimelineCtx } from "~/components/session/timeline/context";
import { cn } from "~/lib/utils";
import { panes, wsKey } from "~/state/panes";
import { timelineKey, useAppStore } from "~/state/store";
import { tr } from "~/lib/i18n";

/**
 * A file path in the timeline that opens the file in the files pane, at line
 * when given. A path outside the session's workspace stays plain text.
 */
export function FileLink({ path, line, className }: { path: string; line?: number; className?: string }) {
  const { nodeId, session, onOpenFile } = useTimelineCtx();
  const workspace = useAppStore((s) => (nodeId && session ? s.nodes[nodeId]?.workspaces[session.workspace] : undefined));
  const rel = workspace && relativePath(workspace, path);
  if (!onOpenFile && (!rel || !nodeId || !session)) return <span className={className}>{path}</span>;
  const open = () =>
    onOpenFile ? onOpenFile(path, line) : panes.openFile(timelineKey(nodeId, session.name), wsKey(nodeId, session.workspace), rel!, line);
  return (
    <button
      type="button"
      title={tr("Open in the Files pane")}
      onClick={open}
      className={cn("min-w-0 cursor-pointer truncate text-start underline decoration-dotted underline-offset-4 hover:text-foreground", className)}
    >
      {path}
    </button>
  );
}
