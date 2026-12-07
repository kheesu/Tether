// The state and second line of a subagent row in the timeline, for native
// subagents (child items under the spawning tool, and its Task) and delegated
// child sessions (their own Session and timeline).

import { PromptState, ToolStatus, TurnOutcome, type Item, type ToolCall } from "@trizano/proto/node/v1/item";
import { SessionState, TaskState, type Session, type Task } from "@trizano/proto/node/v1/session";

import { entryLabel } from "./workLog";
import { tr } from "~/lib/i18n";

/** "gone": the delegated child session is not among the sessions the client knows. */
export type SubagentState = "running" | "completed" | "stopped" | "failed" | "gone";

const ENDED: Record<Exclude<SubagentState, "running">, string> = {
  completed: tr("Done"),
  stopped: tr("Stopped"),
  failed: tr("Failed"),
  gone: tr("Session unavailable"),
};

/** A native subagent's state: its Task's when the agent reports tasks, else its spawning call's. */
export function nativeSubagentState(call: ToolCall, task: Task | undefined): SubagentState {
  if (task) {
    switch (task.state) {
      case TaskState.RUNNING:
        return "running";
      case TaskState.FAILED:
        return "failed";
      case TaskState.STOPPED:
        return "stopped";
      default:
        return "completed";
    }
  }
  switch (call.status) {
    case ToolStatus.RUNNING:
      return "running";
    case ToolStatus.FAILED:
      return "failed";
    case ToolStatus.CANCELED:
      return "stopped";
    default:
      return "completed";
  }
}

/** A delegated child session's state, which is the child session's own. */
export function delegatedSubagentState(session: Session | undefined): SubagentState {
  if (!session) return "gone";
  if (session.state === SessionState.RUNNING) return "running";
  if (session.state === SessionState.FAILED || session.lastTurnOutcome === TurnOutcome.FAILED) return "failed";
  if (session.lastTurnOutcome === TurnOutcome.INTERRUPTED) return "stopped";
  return "completed";
}

/** The top-level items of a timeline's latest turn. */
export function latestTurnSteps(items: Item[]): Item[] {
  const root = items.filter((it) => !it.parentToolId);
  return root.slice(root.findLastIndex((it) => it.body.case === "user") + 1);
}

/**
 * The line under a subagent row. Ended: how it ended. Running: waiting on the person,
 * else the step running now, else planning once it has taken a step, else the progress
 * the agent reports, else starting up.
 */
export function subagentStatusLine(state: SubagentState, steps: Item[], attention: boolean, progress: string): string {
  if (state !== "running") return ENDED[state];
  if (attention || steps.some((it) => it.body.case === "prompt" && it.body.value.state === PromptState.PENDING)) return tr("Awaiting confirmation");
  const step = steps.findLast((it) => it.body.case === "tool" && it.body.value.status === ToolStatus.RUNNING);
  if (step) {
    const l = entryLabel(step);
    return l.target ? `${l.verb} ${l.target}` : l.verb;
  }
  if (steps.length > 0) return tr("Planning the next step");
  return progress.split("\n", 1)[0]!.trim() || tr("Starting");
}
