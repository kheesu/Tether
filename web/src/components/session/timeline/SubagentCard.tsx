// A subagent in the timeline, after Cursor's subagent list: two borderless lines,
// the subagent and what it does now. A press opens it in the subagent overlay;
// hovering one that runs and can be stopped shows 停止. Native subagents and
// delegated child sessions draw alike.

import { useEffect, useState } from "react";

import type { Item, ToolCall } from "@trizano/proto/node/v1/item";

import { SubagentSpinner } from "~/components/SubagentMarks";
import type { SubagentRef } from "~/lib/subagents";
import { markInterrupted } from "~/lib/notifications";
import { delegatedSubagentState, latestTurnSteps, nativeSubagentState, subagentStatusLine, type SubagentState } from "~/lib/subagentStatus";
import { cn } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { timelineKey, useAppStore, useNode, useSession, useTimeline } from "~/state/store";
import { openTimeline } from "~/state/sync";
import { attempt } from "~/state/toast";

import { useTimelineCtx } from "./context";
import { tr } from "~/lib/i18n";

const NONE: Item[] = [];

export function SubagentCard({ item, call }: { item: Item; call: ToolCall }) {
  const sub = call.detail.case === "subagent" ? call.detail.value : undefined;
  return sub?.session ? (
    <DelegatedRow call={call} nodeId={sub.nodeId} sessionName={sub.session} />
  ) : (
    <NativeRow item={item} call={call} />
  );
}

function NativeRow({ item, call }: { item: Item; call: ToolCall }) {
  const { nodeId, childrenByParent, tasksByToolItem } = useTimelineCtx();
  const task = tasksByToolItem.get(item.id);
  const sub = call.detail.case === "subagent" ? call.detail.value : undefined;
  const state = nativeSubagentState(call, task);
  const status = subagentStatusLine(state, childrenByParent.get(item.id) ?? NONE, false, task?.summary || sub?.progress || "");
  const stop =
    state === "running" && task?.stoppable
      ? () => attempt(tr("Couldn't stop the subagent"), () => nodeApi(nodeId).sessions.stopTask({ name: task.name }))
      : undefined;
  return (
    <SubagentRow
      title={call.title}
      role={sub?.subagentType ?? ""}
      state={state}
      status={status}
      open={{ kind: "native", toolItem: item.id }}
      stop={stop}
    />
  );
}

function DelegatedRow({ call, nodeId, sessionName }: { call: ToolCall; nodeId: string; sessionName: string }) {
  const live = useAppStore((s) => s.stream === "live");
  const session = useSession(nodeId, sessionName);
  const agent = useNode(nodeId)?.agents.find((a) => a.id === session?.agent);
  const state = delegatedSubagentState(session);
  const running = state === "running";
  // A running child's timeline is followed for the step it takes now.
  const timeline = useTimeline(nodeId, running ? sessionName : "");
  useEffect(() => {
    if (running && live) void attempt(tr("Couldn't load the subagent timeline"), () => openTimeline(nodeId, sessionName));
  }, [running, live, nodeId, sessionName]);
  const status = subagentStatusLine(state, latestTurnSteps(timeline?.items ?? NONE), session?.attention ?? false, "");
  const stop = running
    ? () => {
        markInterrupted(timelineKey(nodeId, sessionName));
        return attempt(tr("Couldn't stop the subagent"), () => nodeApi(nodeId).sessions.interrupt({ session: sessionName }));
      }
    : undefined;
  return (
    <SubagentRow
      title={call.title}
      role={agent?.title ?? session?.agent ?? ""}
      state={state}
      status={status}
      open={{ kind: "session", nodeId, session: sessionName }}
      stop={stop}
    />
  );
}

function SubagentRow({
  title,
  role,
  state,
  status,
  open,
  stop,
}: {
  title: string;
  role: string;
  state: SubagentState;
  status: string;
  open: SubagentRef;
  stop: (() => Promise<unknown>) | undefined;
}) {
  const { onOpenSubagent } = useTimelineCtx();
  const [stopping, setStopping] = useState(false);
  return (
    <div className="group/subagent-row flex items-start gap-2 rounded-md px-1 py-1 transition-colors hover:bg-accent/40">
      <button
        type="button"
        onClick={() => onOpenSubagent?.(open)}
        className="flex min-w-0 flex-1 cursor-pointer flex-col gap-0.5 rounded-md text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/70"
      >
        <div className="flex min-w-0 items-center gap-2 text-sm leading-snug">
          <span className="flex size-4 shrink-0 items-center justify-center">
            {state === "running" ? (
              <SubagentSpinner className="text-muted-foreground" />
            ) : (
              <span className={cn("size-1.5 rounded-full", state === "failed" ? "bg-destructive-foreground" : "bg-muted-foreground/60")} />
            )}
          </span>
          <span className="truncate font-medium text-foreground">{title}</span>
          {role && <span className="shrink-0 truncate text-muted-foreground">{role}</span>}
        </div>
        <div className={cn("truncate ps-6 text-muted-foreground text-xs leading-snug", state === "running" && "shimmer-text")}>{status}</div>
      </button>
      {stop && (
        <button
          type="button"
          disabled={stopping}
          onClick={() => {
            setStopping(true);
            void stop().finally(() => setStopping(false));
          }}
          className="mt-0.5 shrink-0 cursor-pointer rounded-full border border-border/80 bg-accent/80 px-2.5 py-0.5 text-foreground text-xs opacity-0 transition-opacity hover:bg-accent focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50 group-hover/subagent-row:opacity-100 group-focus-within/subagent-row:opacity-100 pointer-coarse:opacity-100"
        >{tr("Stop")}</button>
      )}
    </div>
  );
}
