// One background task as a card, after Claude Desktop (research2/desktop-panes.md
// §5.3–5.4): a 40px row that opens in place to the task's details, output and
// actions.

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { ChevronRightIcon, CircleSlashIcon, CircleXIcon, ListIcon, RotateCwIcon } from "lucide-react";
import { use, useEffect, useState } from "react";

import type { Item } from "@trizano/proto/node/v1/item";
import { TaskKind, TaskState, type Task } from "@trizano/proto/node/v1/session";

import { Markdown } from "~/components/Markdown";
import { PanePlacementContext } from "~/components/panes/PaneFrame";
import { useTimelineCtx } from "~/components/session/timeline/context";
import { CopyButton } from "~/components/session/timeline/CopyButton";
import { SubagentTrace } from "~/components/session/timeline/SubagentTrace";
import { Button } from "~/components/ui/button";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "~/components/ui/collapsible";
import { Spinner } from "~/components/ui/spinner";
import { formatElapsed, formatTokens } from "~/lib/format";
import { cn } from "~/lib/utils";
import { liveSubagentActivity } from "~/lib/workLog";
import { nodeApi } from "~/rpc/client";
import { panes } from "~/state/panes";
import { attempt } from "~/state/toast";
import { tr } from "~/lib/i18n";

/** How often a running command's output is fetched while shown; the agent keeps it, nothing pushes it. */
const OUTPUT_POLL_MS = 2_000;

const KIND: Record<TaskKind, string> = {
  [TaskKind.UNSPECIFIED]: tr("Tasks"),
  [TaskKind.SHELL]: tr("Command"),
  [TaskKind.AGENT]: tr("Subagent"),
};

export function TaskRow({ task, nodeId, scope, items }: { task: Task; nodeId: string; scope: string; items: Item[] | undefined }) {
  const [open, setOpen] = useState(false);
  const running = task.state === TaskState.RUNNING;
  const seconds = useSeconds(task, running);
  const elapsed = seconds < 1 ? tr("under 1 second") : formatElapsed(seconds);
  const isAgent = task.kind === TaskKind.AGENT;
  const parentTool = isAgent && task.toolItem ? items?.find((it) => it.id === task.toolItem) : undefined;
  const parentCall = parentTool?.body.case === "tool" ? parentTool.body.value : undefined;
  const childItems = isAgent && task.toolItem ? (items?.filter((it) => it.parentToolId === task.toolItem) ?? []) : [];
  const sub = parentCall?.detail.case === "subagent" ? parentCall.detail.value : undefined;
  const childToolCount = childItems.reduce((n, c) => (c.body.case === "tool" ? n + 1 : n), 0);
  const toolUses = Math.max(task.toolUses, sub?.toolUses ?? 0, childToolCount);
  const tokens = task.tokens > (sub?.tokens ?? 0n) ? task.tokens : (sub?.tokens ?? 0n);
  const liveActivity = isAgent ? liveSubagentActivity(childItems, parentCall, task) : undefined;
  const { onOpenFile, onRunCommand, resolveMediaUrl } = useTimelineCtx();

  return (
    <Collapsible open={open} onOpenChange={setOpen} className="mb-3 rounded-lg bg-card-fill transition-colors hover:bg-foreground/5">
      <CollapsibleTrigger className="flex w-full flex-col gap-0.5 rounded-lg px-3 py-2 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring">
        <div className="flex min-h-6 w-full items-center gap-2.5">
          <ChevronRightIcon className={cn("size-3.5 shrink-0 text-muted-foreground transition-transform", open && "rotate-90")} />
          <span className="min-w-0 flex-1 truncate text-[15px]">{task.title}</span>
          <StateMark state={task.state} />
          <span className="shrink-0 text-muted-foreground text-xs tabular-nums">{elapsed}</span>
        </div>
        {!open && running && liveActivity && (
          <div className="ps-6 truncate text-xs shimmer-text">{liveActivity.text}</div>
        )}
      </CollapsibleTrigger>
      <CollapsiblePanel className="ease-cds-out">
        <div className="space-y-2 px-3 pb-3">
          <p className="text-muted-foreground text-xs">
            {KIND[task.kind]}
            {sub?.subagentType ? ` · ${sub.subagentType}` : ""}
            {sub?.model ? ` · ${sub.model}` : ""}
            {` · ${elapsed}`}
            {isAgent && (tokens > 0n ? ` · ${formatTokens(tokens)} tokens` : "")}
            {isAgent && toolUses > 0 ? tr(" · {0} tool calls", toolUses) : ""}
          </p>
          {isAgent ? (
            <SubagentTrace
              childrenItems={childItems}
              running={running}
              summary={task.summary || sub?.progress}
              output={parentCall?.output}
              onOpenFile={onOpenFile}
              resolveMediaUrl={resolveMediaUrl}
              maxHeightClass="max-h-72"
            />
          ) : (
            task.summary && (
              <Markdown
                text={task.summary}
                onOpenFile={onOpenFile}
                onRunCommand={onRunCommand}
                resolveMediaUrl={resolveMediaUrl}
                className="text-sm"
              />
            )
          )}
          {task.kind === TaskKind.SHELL && open && <TaskOutput nodeId={nodeId} name={task.name} running={running} />}
          <div className="flex items-center gap-2">
            {task.toolItem && items?.some((it) => it.id === task.toolItem) && <ShowInTimeline scope={scope} id={task.toolItem} />}
            {running && task.stoppable && <StopButton nodeId={nodeId} name={task.name} />}
          </div>
        </div>
      </CollapsiblePanel>
    </Collapsible>
  );
}

function StateMark({ state }: { state: TaskState }) {
  switch (state) {
    case TaskState.RUNNING:
      return <Spinner aria-label={tr("In progress")} className="size-3.5 shrink-0 text-muted-foreground" />;
    case TaskState.FAILED:
      return <CircleXIcon aria-label={tr("Failed")} className="size-3.5 shrink-0 text-destructive-foreground" />;
    case TaskState.STOPPED:
      return <CircleSlashIcon aria-label={tr("Stopped")} className="size-3.5 shrink-0 text-muted-foreground" />;
    default:
      return null;
  }
}

/** How long the task ran, or has run so far, ticking each second while it runs. */
function useSeconds(task: Task, running: boolean): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!running) return;
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [running]);
  const end = running ? now : timestampMs(task.endTime!);
  return Math.max(0, (end - timestampMs(task.createTime!)) / 1000);
}

/**
 * The end of a command's output, fetched once and every 2 s while it runs. An
 * error (the process is gone, the agent keeps none, the node is unreachable)
 * ends the polling but keeps what was fetched, with a way to fetch again.
 */
function TaskOutput({ nodeId, name, running }: { nodeId: string; name: string; running: boolean }) {
  const [text, setText] = useState<string>();
  const [error, setError] = useState<string>();
  const [tries, setTries] = useState(0);
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const res = await nodeApi(nodeId).sessions.getTaskOutput({ name });
        if (!live) return;
        setText(stripAnsi(res.text));
        setError(undefined);
        if (running) timer = setTimeout(poll, OUTPUT_POLL_MS);
      } catch (err) {
        if (live) setError(ConnectError.from(err).rawMessage);
      }
    };
    void poll();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [nodeId, name, running, tries]);

  if (text === undefined && error === undefined) return <Spinner className="size-3.5 text-muted-foreground" />;
  return (
    <div className="space-y-1">
      {text !== undefined && (
        <div className="group/output relative">
          <pre className="code-surface max-h-60 overflow-auto rounded-md bg-code p-2 text-xs leading-[17px] whitespace-pre-wrap pane-scroll">
            {text || tr("(no output yet)")}
          </pre>
          {text && (
            <div className="absolute top-1 right-1 opacity-0 transition-opacity group-hover/output:opacity-100 focus-within:opacity-100 pointer-coarse:opacity-100">
              <CopyButton text={text} label={tr("Copy output")} />
            </div>
          )}
        </div>
      )}
      {error !== undefined && (
        <div className="flex items-center gap-2 text-muted-foreground text-xs">
          <span className="min-w-0 flex-1 truncate" title={error}>
            {error}
          </span>
          <Button size="xs" variant="ghost" onClick={() => setTries((n) => n + 1)}>
            <RotateCwIcon />{tr("Retry")}</Button>
        </div>
      )}
    </div>
  );
}

/** Output as a terminal would leave it on screen: escape sequences dropped, a line redrawn after \r keeps its last state. */
function stripAnsi(text: string): string {
  return text
    .replace(/\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]/g, "")
    .replace(/\r\n/g, "\n")
    .split("\n")
    .map((line) => line.split("\r").at(-1))
    .join("\n");
}

/**
 * Scrolls the conversation to the tool call that started the task, unfolding
 * the turn or work group it is in. Over the chat (a narrow screen, or a
 * maximized pane) the panes step aside first.
 */
function ShowInTimeline({ scope, id }: { scope: string; id: string }) {
  const placement = use(PanePlacementContext);
  const show = () => {
    if (placement.mode === "sheet") placement.onBack();
    else if (placement.mode === "overlay") panes.setAway(scope, true);
    else panes.maximize(scope, null);
    panes.showInTimeline(scope, id);
  };
  return (
    <Button size="xs" variant="outline" onClick={show}>
      <ListIcon />{tr("View in timeline")}</Button>
  );
}

function StopButton({ nodeId, name }: { nodeId: string; name: string }) {
  const [stopping, setStopping] = useState(false);
  const stop = async () => {
    setStopping(true);
    await attempt(tr("Couldn't stop the task"), () => nodeApi(nodeId).sessions.stopTask({ name }));
    setStopping(false);
  };
  return (
    <Button size="xs" variant="outline" className="ms-auto" disabled={stopping} onClick={() => void stop()}>{tr("Stop this task")}</Button>
  );
}
