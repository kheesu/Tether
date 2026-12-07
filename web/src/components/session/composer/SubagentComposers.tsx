// The composer under a subagent's overlay: a delegated child session takes
// follow-ups like any session; a native subagent can only be stopped.

import { TaskState } from "@trizano/proto/node/v1/session";

import { ReadOnlySubagentComposer, SessionComposer } from "~/components/session/composer/Composer";
import { useSessionHandlers } from "~/components/session/useSessionHandlers";
import type { SubagentRef } from "~/lib/subagents";
import { nodeApi } from "~/rpc/client";
import { panes, wsKey } from "~/state/panes";
import { useNode, useSession, useTasks, useTimeline } from "~/state/store";
import { attempt } from "~/state/toast";
import { tr } from "~/lib/i18n";

export function DelegatedSubagentComposer({
  nodeId,
  sessionName,
  scope,
  paneId,
  onOpenSubagent,
  onHeightChange,
}: {
  nodeId: string;
  sessionName: string;
  scope: string;
  paneId?: string;
  onOpenSubagent: (ref: SubagentRef) => void;
  onHeightChange: (px: number) => void;
}) {
  const node = useNode(nodeId);
  const session = useSession(nodeId, sessionName);
  const timeline = useTimeline(nodeId, sessionName);
  const handlers = useSessionHandlers(nodeId, sessionName, scope);
  const agent = node?.agents.find((a) => a.id === session?.agent);

  if (!session) {
    return <ReadOnlySubagentComposer message={tr("The subagent session isn't available; close the overlay to continue in the main session")} onHeightChange={onHeightChange} />;
  }

  return (
    <SessionComposer
      key={`${nodeId}/${sessionName}`}
      nodeId={nodeId}
      session={session}
      agent={agent}
      items={timeline?.items}
      onAnswer={handlers.onAnswer}
      onReview={(path) => (path ? panes.openFile(scope, wsKey(nodeId, session.workspace), path) : panes.open(scope, "files"))}
      markdown={handlers}
      placeholder={tr("Keep talking to the subagent")}
      onOpenSubagent={onOpenSubagent}
      onHeightChange={onHeightChange}
      paneId={paneId}
    />
  );
}

export function NativeSubagentComposer({
  nodeId,
  sessionName,
  toolItemId,
  onHeightChange,
}: {
  nodeId: string;
  sessionName: string;
  toolItemId: string;
  onHeightChange: (px: number) => void;
}) {
  const tasks = useTasks(nodeId, sessionName);
  const task = tasks.find((t) => t.toolItem === toolItemId);
  const canStop = task?.state === TaskState.RUNNING && task.stoppable;

  return (
    <ReadOnlySubagentComposer
      message={tr("Native subagents can't take follow-ups directly; close the overlay to continue in the main session")}
      onStop={
        canStop
          ? async () => {
              await attempt(tr("Couldn't stop the subagent"), () => nodeApi(nodeId).sessions.stopTask({ name: task.name }));
            }
          : undefined
      }
      onHeightChange={onHeightChange}
    />
  );
}
