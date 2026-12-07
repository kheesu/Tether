import { createContext, use } from "react";

import type { Item } from "@trizano/proto/node/v1/item";
import type { Session, Task } from "@trizano/proto/node/v1/session";

import type { MediaUrlResolver } from "~/components/Markdown";
import type { TerminalCommandMode } from "~/components/markdownCode";
import type { AnswerFn } from "~/components/session/composer/PendingPromptPanel";
import type { SubagentRef } from "~/lib/subagents";
import { nodeApi } from "~/rpc/client";
import { putSession } from "~/state/sync";
import { attempt } from "~/state/toast";
import { tr } from "~/lib/i18n";

export interface TimelineCtx {
  nodeId: string;
  session: Session;
  /** Items by id, to name the tool a prompt gated. */
  byId: Map<string, Item>;
  /** Native subagent child items grouped by their spawning parent tool item id. */
  childrenByParent: Map<string, Item[]>;
  /** Session tasks indexed by their spawning tool item id. */
  tasksByToolItem: Map<string, Task>;
  onAnswer: AnswerFn;
  /** Opens the Context Handoff modal, optionally cutting off at a 1-based turn index. */
  onHandoff?: (cutoffTurn?: number) => void;
  /** Forks the session from a 1-based completed turn index (0 = latest). */
  onFork?: (cutoffTurn: number) => void;
  /** Rewinds the session back to a 1-based completed turn index. */
  onRewind?: (toTurn: number) => void;
  /** Opens a workspace file in the Files pane at an optional 1-based line number. */
  onOpenFile?: (path: string, line?: number) => void;
  /** Inserts or runs a command in the workspace terminal pane. */
  onRunCommand?: (command: string, mode?: TerminalCommandMode) => void;
  /** Scrolls the timeline to the given item id (unfolding folds if needed). */
  onJumpToItem?: (itemId: string) => void;
  /** Resolves local/workspace/`file://` image paths to node URLs for inline preview & lightbox. */
  resolveMediaUrl?: MediaUrlResolver;
  /** Opens a subagent in the overlay above the conversation. */
  onOpenSubagent?: (ref: SubagentRef) => void;
  /** The plan item "按计划执行" applies to: the latest plan of a plan-mode session at rest. */
  runnablePlan: string | undefined;
  /** Latest NEEDS_INPUT watch callback item id per child key (`${nodeId}/${session}`). */
  latestNeedsInputByChild: Map<string, string>;
}

export const TimelineContext = createContext({} as TimelineCtx);

export function useTimelineCtx(): TimelineCtx {
  return use(TimelineContext);
}

/**
 * Leaves plan mode, then asks the agent to carry the plan out. The session
 * out of plan mode no longer offers the plan to run, so it runs once.
 */
export async function runPlan({ nodeId, session }: TimelineCtx) {
  await attempt(tr("Couldn't carry out the plan"), async () => {
    const api = nodeApi(nodeId).sessions;
    putSession(nodeId, (await api.updateSession({ name: session.name, plan: false })).session!);
    await api.sendMessage({ session: session.name, text: tr("Carry out this plan") });
  });
}

/** The tool call a prompt gated, if the timeline still holds it. */
export function useGatedTool(toolItem: string) {
  const tool = useTimelineCtx().byId.get(toolItem)?.body;
  return tool?.case === "tool" ? tool.value : undefined;
}
