// "运行中 N" above the composer, after Cursor's "Working N": the subagents running
// now, native ones by their Task and delegated child sessions. A press opens the one
// running in the subagent overlay, or lists them when several run.

import { useState } from "react";

import { SessionState, TaskKind, TaskState, type Session } from "@trizano/proto/node/v1/session";

import { SubagentSpinner } from "~/components/SubagentMarks";
import { Popover, PopoverPopup, PopoverTrigger } from "~/components/ui/popover";
import type { SubagentRef } from "~/lib/subagents";
import { useDelegatedChildren, useTasks } from "~/state/store";
import { tr, trx } from "~/lib/i18n";

export const pillClass =
  "glass-surface inline-flex cursor-pointer items-center gap-1.5 rounded-full border border-border/80 px-2.5 py-1 text-xs shadow-panel-sm transition-colors hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent";

export function SubagentsDock({
  nodeId,
  session,
  onOpenSubagent,
}: {
  nodeId: string;
  session: Session;
  onOpenSubagent: (ref: SubagentRef) => void;
}) {
  const [open, setOpen] = useState(false);
  const tasks = useTasks(nodeId, session.name);
  const delegated = useDelegatedChildren(nodeId, session.name);
  const running: { key: string; title: string; ref: SubagentRef }[] = [
    ...tasks
      .filter((t) => t.kind === TaskKind.AGENT && t.state === TaskState.RUNNING)
      .map((t) => ({ key: t.name, title: t.title, ref: { kind: "native", toolItem: t.toolItem } as const })),
    ...delegated
      .filter((c) => c.session.state === SessionState.RUNNING)
      .map((c) => ({
        key: `${c.nodeId}/${c.session.name}`,
        title: c.session.title,
        ref: { kind: "session", nodeId: c.nodeId, session: c.session.name } as const,
      })),
  ];
  if (running.length === 0) return null;
  const label = (
    <>
      <SubagentSpinner className="size-3 text-muted-foreground" />
      <span className="font-medium text-foreground tabular-nums">{trx("Running: {0}", running.length)}</span>
    </>
  );
  if (running.length === 1) {
    return (
      <button type="button" title={running[0]!.title} onClick={() => onOpenSubagent(running[0]!.ref)} className={pillClass}>
        {label}
      </button>
    );
  }
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger aria-label={tr("View {0} running subagents", running.length)} className={pillClass}>
        {label}
      </PopoverTrigger>
      <PopoverPopup side="top" align="start" className="w-72 max-w-[calc(100vw-2rem)] p-1">
        <ul aria-label={tr("Running subagents")} className="flex max-h-64 flex-col overflow-y-auto">
          {running.map((entry) => (
            <li key={entry.key}>
              <button
                type="button"
                onClick={() => {
                  setOpen(false);
                  onOpenSubagent(entry.ref);
                }}
                className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs outline-none hover:bg-accent focus-visible:bg-accent"
              >
                <SubagentSpinner className="size-3 text-muted-foreground" />
                <span className="min-w-0 flex-1 truncate font-medium text-foreground">{entry.title}</span>
              </button>
            </li>
          ))}
        </ul>
      </PopoverPopup>
    </Popover>
  );
}
