// The background tasks pane, after Claude Desktop (research2/desktop-panes.md
// §5): the session's todos, then its running tasks and the finished ones,
// each as a card that opens in place.

import { ChevronDownIcon, ListIcon, Trash2Icon } from "lucide-react";
import { useMemo, useState, type ReactNode } from "react";

import { TaskState } from "@trizano/proto/node/v1/session";

import { PaneEmpty } from "~/components/panes/PaneEmpty";
import { PaneButton, PaneFrame } from "~/components/panes/PaneFrame";
import type { PaneProps } from "~/components/panes/registry";
import { TaskRow } from "~/components/panes/tasks/TaskRow";
import { clearedThrough, finishedTasks } from "~/components/panes/tasks/tasks";
import { TimelineContext, type TimelineCtx } from "~/components/session/timeline/context";
import { TodosCard } from "~/components/session/timeline/TodosCard";
import { useSessionHandlers } from "~/components/session/useSessionHandlers";
import { Button } from "~/components/ui/button";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "~/components/ui/collapsible";
import { cn } from "~/lib/utils";
import { panes, useTasksClearedAt } from "~/state/panes";
import { useTasks, useTimeline } from "~/state/store";
import { tr } from "~/lib/i18n";

/** Finished tasks shown before "显示全部". */
const RECENT = 20;

export function TasksPane({ scope, nodeId, session }: PaneProps) {
  const tasks = useTasks(nodeId, session.name);
  const clearedAt = useTasksClearedAt(scope);
  const items = useTimeline(nodeId, session.name)?.items;
  const todos = useMemo(() => items?.findLast((it) => it.body.case === "todos")?.body, [items]);
  const [all, setAll] = useState(false);
  // The traces' file and diff links read the timeline's context; no prompt, plan or nested card shows in a trace.
  const { onAnswer, onOpenFile, resolveMediaUrl, onRunCommand } = useSessionHandlers(nodeId, session.name, scope);
  const ctx = useMemo<TimelineCtx>(
    () => ({
      nodeId,
      session,
      onAnswer,
      onOpenFile,
      onRunCommand,
      resolveMediaUrl,
      byId: new Map(),
      childrenByParent: new Map(),
      tasksByToolItem: new Map(),
      runnablePlan: undefined,
      latestNeedsInputByChild: new Map(),
    }),
    [nodeId, session, onAnswer, onOpenFile, onRunCommand, resolveMediaUrl],
  );

  const running = tasks.filter((t) => t.state === TaskState.RUNNING);
  const finished = finishedTasks(tasks, clearedAt);
  const shown = all ? finished : finished.slice(0, RECENT);
  const row = (t: (typeof tasks)[number]) => <TaskRow key={t.name} task={t} nodeId={nodeId} scope={scope} items={items} />;

  return (
    <PaneFrame
      scope={scope}
      kind="tasks"
      title={tr("Background tasks")}
      actions={
        <PaneButton
          icon={Trash2Icon}
          label={tr("Clear finished tasks")}
          disabled={finished.length === 0}
          onClick={() => panes.clearCompletedTasks(scope, clearedThrough(finished))}
        />
      }
    >
      {todos?.case !== "todos" && running.length === 0 && finished.length === 0 ? (
        <PaneEmpty icon={ListIcon}>{tr("Background tasks show up here")}</PaneEmpty>
      ) : (
        <TimelineContext value={ctx}>
          <div className="absolute inset-0 overflow-y-auto px-3 py-2 pane-scroll">
            {todos?.case === "todos" && (
              <div className="mb-3">
                <TodosCard todos={todos.value.todos} />
              </div>
            )}
            {running.length > 0 && <Group title={tr("In progress")} count={running.length}>{running.map(row)}</Group>}
            {finished.length > 0 && (
              <Group title={tr("Done")} count={finished.length}>
                {shown.map(row)}
                {shown.length < finished.length && (
                  <Button size="xs" variant="ghost" className="mb-2 text-subtle" onClick={() => setAll(true)}>{tr("Show all")}</Button>
                )}
              </Group>
            )}
          </div>
        </TimelineContext>
      )}
    </PaneFrame>
  );
}

function Group({ title, count, children }: { title: string; count: number; children: ReactNode }) {
  const [open, setOpen] = useState(true);
  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <CollapsibleTrigger className="flex h-7 items-center gap-1 rounded-md text-[13px] text-subtle outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">
        <ChevronDownIcon className={cn("size-3.5 transition-transform", !open && "-rotate-90")} />
        {title}
        <span className="tabular-nums">{count}</span>
      </CollapsibleTrigger>
      <CollapsiblePanel className="ease-cds-out">
        <div className="pt-1">{children}</div>
      </CollapsiblePanel>
    </Collapsible>
  );
}
