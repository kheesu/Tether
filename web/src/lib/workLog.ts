// Turns a session's items into timeline rows: consecutive same-bucket tools
// grouped with live tense & counts, running turns kept unfolded, and
// completed turns folded behind "已工作 …" or "已完成 N 个子代理".

import type { Duration } from "@bufbuild/protobuf/wkt";

import {
  NoticeLevel,
  PromptKind,
  PromptOptionKind,
  PromptState,
  TodoState,
  ToolKind,
  ToolStatus,
  TurnOutcome,
  WatchOutcome,
  type FileChange,
  type Item,
  type Prompt,
  type Todo,
  type ToolCall,
  type TurnEnd,
  type WatchCallback,
} from "@trizano/proto/node/v1/item";
import { SessionState, TaskKind, TaskState, type Session, type Task } from "@trizano/proto/node/v1/session";

import { isDiscussionSession } from "./discussion";
import { formatElapsed } from "./format";
import { tr } from "~/lib/i18n";

export type WorkBucket = "shell" | "explore" | "edit" | "fetch" | "skill" | "other" | "reasoning" | "misc";
export type ToolBucket = "shell" | "explore" | "edit" | "fetch" | "skill" | "other";
export type WorkingPhase = "thinking" | "planning" | "waiting-subagent";

/** A single work entry or group header: lighter-gray verb, darker-gray target. */
export interface EntryLabel {
  verb: string;
  target?: string;
  code?: boolean;
}

export type Row =
  | { kind: "user"; item: Item }
  | {
      kind: "subagents-finished";
      item: Item;
      turn: string;
      finishedCount: number;
      callbacks: WatchCallback[];
      end?: TurnEnd;
      rows?: Row[];
    }
  | { kind: "assistant"; item: Item; final: boolean }
  | { kind: "plan"; item: Item }
  | { kind: "subagent"; item: Item }
  | {
      kind: "work";
      id: string;
      bucket: WorkBucket;
      entries: Item[];
      live: boolean;
      summary: EntryLabel;
      failed: number;
      adds: number;
      dels: number;
    }
  | { kind: "approval"; item: Item }
  | { kind: "answered"; item: Item }
  | { kind: "todos"; item: Item }
  | { kind: "notice"; item: Item }
  | { kind: "discussion-entry"; item: Item }
  | { kind: "discussion-progress"; item: Item }
  | { kind: "discussion-graph"; item: Item }
  | { kind: "turn-fold"; turn: string; end: TurnEnd; rows: Row[] }
  | { kind: "stopped"; end: TurnEnd }
  | { kind: "working"; phase: WorkingPhase };

export type WorkRow = Extract<Row, { kind: "work" }>;
export type SubagentsFinishedRow = Extract<Row, { kind: "subagents-finished" }>;

export interface DeriveOptions {
  /** The shown session's node, which watch callbacks from the same node leave out. */
  nodeId: string;
  /** Running delegated child sessions, as `${nodeId}/${session}`. */
  runningDelegated: ReadonlySet<string>;
  /** Whether finished thoughts are rows. */
  showReasoning: boolean;
}

const SHOWN_ALONE: DeriveOptions = { nodeId: "", runningDelegated: new Set(), showReasoning: true };

/** The notice Claude's compact_boundary becomes; drawn as a divider, never grouped. */
export const COMPACTED = tr("Context compacted");

export function isTerminalWatchOutcome(outcome: WatchOutcome): boolean {
  return (
    outcome === WatchOutcome.COMPLETED ||
    outcome === WatchOutcome.FAILED ||
    outcome === WatchOutcome.INTERRUPTED ||
    outcome === WatchOutcome.TIMED_OUT
  );
}

export function deriveRows(items: Item[], session: Session, tasks: Task[] = [], options = SHOWN_ALONE): Row[] {
  const { nodeId, runningDelegated, showReasoning } = options;

  const rootItems = items.filter((it) => !it.parentToolId);
  const runningTaskTools = new Set<string>();
  for (const t of tasks) {
    if (t.state === TaskState.RUNNING && t.toolItem) runningTaskTools.add(t.toolItem);
  }
  const turns = splitTurns(rootItems);
  const finishedWatchChildren = new Set<string>();

  return turns.flatMap((turn, i) => {
    const turnId = turn[0]!.turn;
    const end = endOf(turn);
    const live = !end && i === turns.length - 1 && session.state === SessionState.RUNNING;

    const watchUser = turn.find((it) => it.body.case === "user" && it.body.value.watchCallbacks.length > 0);
    let finishedCount = 0;
    if (watchUser && watchUser.body.case === "user") {
      let sawTerminal = false;
      for (const cb of watchUser.body.value.watchCallbacks) {
        if (isTerminalWatchOutcome(cb.outcome)) {
          sawTerminal = true;
          finishedWatchChildren.add(`${cb.nodeId || nodeId}/${cb.session}`);
        }
      }
      if (sawTerminal) finishedCount = finishedWatchChildren.size;
    } else if (turn.some((it) => it.body.case === "user")) {
      finishedWatchChildren.clear();
    }

    const rows = turnRows(turn, live, end !== undefined, showReasoning, finishedCount, isDiscussionSession(session));

    if (live) {
      if (session.attention) return rows;
      const phase = workingPhaseOf(turn, tasks, runningTaskTools, runningDelegated);
      return [...rows, { kind: "working", phase }];
    }

    switch (end?.outcome) {
      case TurnOutcome.COMPLETED: {
        const watchHeader = rows.find((r): r is SubagentsFinishedRow => r.kind === "subagents-finished");
        if (watchHeader) {
          const rest = rows.filter((r) => r !== watchHeader);
          const kept = rest.filter((r) => stays(r, runningTaskTools, runningDelegated));
          const hidden = rest.filter((r) => !stays(r, runningTaskTools, runningDelegated));
          return [{ ...watchHeader, end, rows: hidden }, ...kept];
        }
        return fold(rows, runningTaskTools, runningDelegated, (hidden) => ({
          kind: "turn-fold",
          turn: turnId,
          end,
          rows: hidden,
        }));
      }
      case TurnOutcome.INTERRUPTED:
        return [...rows, { kind: "stopped", end }];
      default:
        return rows;
    }
  });
}

function workingPhaseOf(
  turn: Item[],
  tasks: Task[],
  runningTaskTools: Set<string>,
  runningDelegated: ReadonlySet<string>,
): WorkingPhase {
  if (turn.some((it) => it.body.case === "reasoning" && it.body.value.streaming)) return "thinking";

  const hasStreamingText = turn.some((it) => it.body.case === "text" && it.body.value.streaming);
  const hasRunningRegularTool = turn.some(
    (it) => it.body.case === "tool" && it.body.value.kind !== ToolKind.TASK && it.body.value.status === ToolStatus.RUNNING,
  );
  const hasRunningSubagent =
    runningDelegated.size > 0 ||
    tasks.some((t) => t.state === TaskState.RUNNING && t.kind === TaskKind.AGENT) ||
    turn.some((it) => isSubagentItem(it) && isSubagentRunning(it, runningTaskTools, runningDelegated));

  if (!hasStreamingText && !hasRunningRegularTool && hasRunningSubagent) return "waiting-subagent";

  const hasProgress = turn.some((it) => it.body.case !== "user" || it.body.value.watchCallbacks.length > 0);
  return hasProgress ? "planning" : "thinking";
}

function splitTurns(items: Item[]): Item[][] {
  const turns: Item[][] = [];
  for (const it of items) {
    const last = turns.at(-1);
    if (last?.[0]!.turn === it.turn) last.push(it);
    else turns.push([it]);
  }
  return turns;
}

function endOf(turn: Item[]): TurnEnd | undefined {
  for (const it of turn) if (it.body.case === "turnEnd") return it.body.value;
}

/**
 * The rows of one turn: consecutive tools in the same semantic bucket merge into
 * one group; reasoning sandwiched between same-bucket tools stays out of the group
 * and appears in order right after it, and adjacent reasoning rows merge into one.
 */
function turnRows(
  all: Item[],
  live: boolean,
  ended: boolean,
  showReasoning: boolean,
  finishedCount: number,
  discussion: boolean,
): Row[] {
  const turn = all.filter(standsAlone(all));
  const lastTodos = turn.findLastIndex((it) => it.body.case === "todos");
  const lastText = turn.findLastIndex((it) => it.body.case === "text" && !it.body.value.plan);
  const hasWorkAfterLastText =
    lastText !== -1 &&
    turn.slice(lastText + 1).some((it, off) => isWork(it, lastText + 1 + off === lastTodos, discussion) || isSubagentItem(it));
  const final = ended || !hasWorkAfterLastText ? lastText : -1;

  const rows: Row[] = [];
  let current: { bucket: ToolBucket; entries: Item[] } | undefined;
  let between: Item[] = [];
  let leadingApprovals: Item[] = [];

  const flushLeadingApprovals = () => {
    if (leadingApprovals.length === 0) return;
    rows.push(makeWorkRow(leadingApprovals, "misc"));
    leadingApprovals = [];
  };

  const pushReasoning = (entries: Item[]) => {
    const prev = rows.at(-1);
    if (prev?.kind === "work" && prev.bucket === "reasoning") {
      rows[rows.length - 1] = makeWorkRow([...prev.entries, ...entries], "reasoning");
    } else {
      rows.push(makeWorkRow(entries, "reasoning"));
    }
  };

  const flushCurrentAndBetween = () => {
    if (current) {
      rows.push(makeWorkRow(current.entries, current.bucket));
      current = undefined;
    }
    if (between.length > 0) {
      pushReasoning(between);
      between = [];
    }
  };

  turn.forEach((it, i) => {
    const b = it.body;

    // Live streaming reasoning is surfaced in the bottom WorkingRow instead of its own line.
    if (b.case === "reasoning") {
      if (live && b.value.streaming) return;
      if (!showReasoning) return;
      if (current) {
        between.push(it);
      } else {
        flushLeadingApprovals();
        pushReasoning([it]);
      }
      return;
    }

    // Regular tools merge by semantic bucket; sandwiched reasoning stays deferred after the group.
    if (b.case === "tool" && b.value.kind !== ToolKind.TASK) {
      const bucket = bucketOf(b.value);
      if (current && current.bucket === bucket) {
        if (leadingApprovals.length > 0) {
          current.entries.push(...leadingApprovals);
          leadingApprovals = [];
        }
        current.entries.push(it);
      } else {
        flushCurrentAndBetween();
        current = { bucket, entries: [...leadingApprovals, it] };
        leadingApprovals = [];
      }
      return;
    }

    // Answered tool approvals stay attached to their adjacent tool group.
    if (b.case === "prompt" && b.value.kind === PromptKind.TOOL_APPROVAL && b.value.state !== PromptState.PENDING) {
      if (current && between.length === 0) {
        current.entries.push(it);
      } else {
        leadingApprovals.push(it);
      }
      return;
    }

    // Standalone work entries (earlier todos, info notices).
    if (isWork(it, i === lastTodos, discussion)) {
      flushCurrentAndBetween();
      flushLeadingApprovals();
      rows.push(makeWorkRow([it], "misc"));
      return;
    }

    // Non-work rows break any open group.
    flushCurrentAndBetween();
    flushLeadingApprovals();
    const row = rowOf(it, i === final, finishedCount);
    if (row) rows.push(row);
  });

  flushCurrentAndBetween();
  flushLeadingApprovals();
  return rows;
}

function isSubagentItem(it: Item): boolean {
  return it.body.case === "tool" && it.body.value.kind === ToolKind.TASK;
}

function isSubagentRunning(
  it: Item,
  runningTaskTools: Set<string>,
  runningDelegated: ReadonlySet<string>,
): boolean {
  if (it.body.case !== "tool") return false;
  const call = it.body.value;
  if (call.detail.case === "subagent" && call.detail.value.session) {
    const sub = call.detail.value;
    return runningDelegated.has(`${sub.nodeId}/${sub.session}`);
  }
  return runningTaskTools.has(it.id) || call.status === ToolStatus.RUNNING;
}

/** A question or a plan stands for the tool call that asked it. */
function standsAlone(turn: Item[]): (it: Item) => boolean {
  const asked = new Set(
    turn.flatMap((it) => (it.body.case === "prompt" && it.body.value.kind !== PromptKind.TOOL_APPROVAL ? [it.body.value.toolItem] : [])),
  );
  return (it) => !asked.has(it.id);
}

// In a discussion room, info notices are the moderator speaking (room.say), so they stay in the chat.
function isWork(it: Item, lastTodos: boolean, discussion: boolean): boolean {
  const b = it.body;
  switch (b.case) {
    case "reasoning":
      return true;
    case "tool":
      return b.value.kind !== ToolKind.TASK;
    case "notice":
      return !discussion && b.value.level === NoticeLevel.INFO && b.value.text !== COMPACTED;
    case "prompt":
      return b.value.kind === PromptKind.TOOL_APPROVAL && b.value.state !== PromptState.PENDING;
    case "todos":
      return !lastTodos;
    default:
      return false;
  }
}

/** The row of an item that is not a work entry. Pending questions and plans
 * belong to the panel above the composer, so they only end a group. */
function rowOf(it: Item, final: boolean, finishedCount: number): Row | undefined {
  const b = it.body;
  switch (b.case) {
    case "user":
      if (b.value.watchCallbacks.length > 0) {
        return {
          kind: "subagents-finished",
          item: it,
          turn: it.turn,
          finishedCount,
          callbacks: b.value.watchCallbacks,
        };
      }
      return { kind: "user", item: it };
    case "text":
      return b.value.plan ? { kind: "plan", item: it } : { kind: "assistant", item: it, final };
    case "tool":
      return b.value.kind === ToolKind.TASK ? { kind: "subagent", item: it } : undefined;
    case "prompt":
      if (b.value.state !== PromptState.PENDING) return { kind: "answered", item: it };
      return b.value.kind === PromptKind.TOOL_APPROVAL ? { kind: "approval", item: it } : undefined;
    case "todos":
      return { kind: "todos", item: it };
    case "notice":
      return { kind: "notice", item: it };
    case "discussion":
      return { kind: "discussion-entry", item: it };
    case "discussionProgress":
      return { kind: "discussion-progress", item: it };
    case "discussionGraph":
      return { kind: "discussion-graph", item: it };
    default:
      return undefined;
  }
}

function makeWorkRow(entries: Item[], bucket: WorkBucket): WorkRow {
  const live = entries.some(
    (it) =>
      (it.body.case === "tool" && it.body.value.status === ToolStatus.RUNNING) ||
      (it.body.case === "reasoning" && it.body.value.streaming),
  );
  return {
    kind: "work",
    id: entries[0]!.id,
    bucket,
    entries,
    live,
    ...summarize(entries, bucket, live),
  };
}

/** A fold keeps the turn's final answer, active subagents, plans and errors in view; the rest goes behind it. */
function fold(
  rows: Row[],
  runningTaskTools: Set<string>,
  runningDelegated: ReadonlySet<string>,
  behind: (hidden: Row[]) => Row,
): Row[] {
  const kept = rows.filter((r) => stays(r, runningTaskTools, runningDelegated));
  return [
    ...kept.filter((r) => r.kind === "user"),
    behind(rows.filter((r) => !stays(r, runningTaskTools, runningDelegated))),
    ...kept.filter((r) => r.kind !== "user"),
  ];
}

function stays(
  r: Row,
  runningTaskTools: Set<string>,
  runningDelegated: ReadonlySet<string>,
): boolean {
  switch (r.kind) {
    case "user":
    case "subagents-finished":
    case "approval":
    case "plan":
    case "discussion-entry":
    case "discussion-progress":
    case "discussion-graph":
      return true;
    case "subagent":
      return isSubagentRunning(r.item, runningTaskTools, runningDelegated);
    case "assistant":
      return r.final;
    case "answered":
      return r.item.body.case === "prompt" && r.item.body.value.kind === PromptKind.PLAN;
    // Notices that are rows at all (warnings, errors, the compaction divider) say something the turn's sum does not.
    case "notice":
      return true;
    default:
      return false;
  }
}

export type Category = "shell" | "edit" | "read" | "search" | "fetch" | "task" | "other";

export function categoryOf(call: ToolCall): Category {
  switch (call.kind) {
    case ToolKind.SHELL:
      return "shell";
    case ToolKind.EDIT:
      return "edit";
    case ToolKind.READ:
      return "read";
    case ToolKind.SEARCH:
      return "search";
    case ToolKind.FETCH:
      return "fetch";
    case ToolKind.TASK:
      return "task";
    default:
      return "other";
  }
}

export function bucketOf(call: ToolCall): ToolBucket {
  switch (call.kind) {
    case ToolKind.SHELL:
      return "shell";
    case ToolKind.READ:
    case ToolKind.SEARCH:
      return "explore";
    case ToolKind.EDIT:
      return "edit";
    case ToolKind.FETCH:
      return "fetch";
    case ToolKind.SKILL:
      return "skill";
    default:
      return "other";
  }
}

function inferBucket(entries: Item[]): WorkBucket {
  const firstTool = toolsOf(entries)[0];
  if (firstTool) return bucketOf(firstTool);
  if (entries.every((it) => it.body.case === "reasoning")) return "reasoning";
  return "misc";
}

export function summarize(
  entries: Item[],
  bucket = inferBucket(entries),
  live = entries.some((it) => it.body.case === "tool" && it.body.value.status === ToolStatus.RUNNING),
): { summary: EntryLabel; failed: number; adds: number; dels: number } {
  const tools = toolsOf(entries);
  const failed = tools.filter((t) => t.status === ToolStatus.FAILED).length;
  const { adds, dels } = sumStats(tools.flatMap(changesOf));

  switch (bucket) {
    case "reasoning": {
      if (entries.length === 1) return { summary: entryLabel(entries[0]!), failed, adds, dels };
      if (live) return { summary: { verb: tr("Thinking") }, failed, adds, dels };
      const durations = entries.flatMap((it) =>
        it.body.case === "reasoning" && it.body.value.duration ? [seconds(it.body.value.duration)] : [],
      );
      const target = durations.length > 0 ? formatDuration(durations.reduce((a, b) => a + b)) : undefined;
      return { summary: target ? { verb: tr("Thought"), target } : { verb: tr("Thought") }, failed, adds, dels };
    }
    case "explore": {
      const reads = tools.filter((t) => t.kind === ToolKind.READ);
      const searches = tools.filter((t) => t.kind === ToolKind.SEARCH).length;
      const readPaths = distinctPaths(reads);
      const parts: string[] = [];
      if (readPaths.length === 1) parts.push(basename(readPaths[0]!));
      else if (readPaths.length > 1) parts.push(tr("{0} files", readPaths.length));
      else if (reads.length > 0) parts.push(tr("{0} files", reads.length));
      if (searches > 0) parts.push(tr("{0} searches", searches));
      return {
        summary: { verb: live ? tr("Exploring") : tr("Explored"), ...(parts.length > 0 ? { target: parts.join(tr(",")) } : {}) },
        failed,
        adds,
        dels,
      };
    }
    case "shell": {
      const verb = live ? tr("In progress") : tr("Ran");
      const target = tools.length === 1 ? shellTitle(tools[0]!) : tr("{0} commands", tools.length);
      return { summary: { verb, ...(target ? { target } : {}) }, failed, adds, dels };
    }
    case "edit": {
      const verb = live ? tr("Editing") : tr("Edited");
      const paths = distinctPaths(tools);
      const target = paths.length === 1 ? basename(paths[0]!) : tr("{0} files", paths.length || tools.length);
      return { summary: { verb, target }, failed, adds, dels };
    }
    case "fetch": {
      const verb = live ? tr("Fetching") : tr("Fetched");
      const target = tools.length === 1 ? tools[0]!.title : tr("{0} times", tools.length);
      return { summary: { verb, ...(target ? { target } : {}) }, failed, adds, dels };
    }
    case "skill": {
      const verb = live ? tr("Using") : tr("Used");
      const target = tools.length === 1 ? tools[0]!.title || tools[0]!.name : tr("{0} skills", tools.length);
      return { summary: { verb, target }, failed, adds, dels };
    }
    case "other": {
      const verb = live ? tr("Using") : tr("Used");
      const target = tools.length === 1 ? tools[0]!.title || tools[0]!.name : tr("{0} tools", tools.length);
      return { summary: { verb, target }, failed, adds, dels };
    }
    case "misc": {
      const summary = entries.length === 1 ? entryLabel(entries[0]!) : { verb: tr("Processed"), target: tr("{0} actions", entries.length) };
      return { summary, failed, adds, dels };
    }
  }
}

function shellTitle(call: ToolCall): string {
  return call.title || (call.detail.case === "shell" ? call.detail.value.command : "");
}

function distinctPaths(calls: ToolCall[]): string[] {
  return [...new Set(calls.flatMap(pathsOf).filter(Boolean))];
}

function toolsOf(entries: Item[]): ToolCall[] {
  return entries.flatMap((it) => (it.body.case === "tool" ? [it.body.value] : []));
}

export function changesOf(call: ToolCall): FileChange[] {
  return call.detail.case === "fileChanges" ? call.detail.value.changes : [];
}

function pathsOf(call: ToolCall): string[] {
  const changes = changesOf(call);
  return changes.length > 0 ? changes.map((c) => c.path) : [call.title];
}

/**
 * Lines added and removed. "+++ " and "--- " are file headers only outside a
 * hunk; inside one, as many old and new lines as its @@ header counts, they
 * are a line that began with "++" or "--".
 */
export function diffStat(unifiedDiff: string): { adds: number; dels: number } {
  let adds = 0;
  let dels = 0;
  // Old and new lines the current hunk still has; Infinity under a bare "@@" with no ranges.
  let oldLeft = 0;
  let newLeft = 0;
  for (const line of unifiedDiff.split("\n")) {
    const hunk = /^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@/.exec(line);
    if (hunk) {
      oldLeft = Number(hunk[1] ?? 1);
      newLeft = Number(hunk[2] ?? 1);
      continue;
    }
    if (line.startsWith("@@")) {
      oldLeft = newLeft = Infinity;
      continue;
    }
    const inHunk = oldLeft > 0 || newLeft > 0;
    if (line.startsWith("diff ") || (!inHunk && (line.startsWith("+++") || line.startsWith("---")))) {
      oldLeft = newLeft = 0;
    } else if (line.startsWith("+")) {
      adds++;
      newLeft--;
    } else if (line.startsWith("-")) {
      dels++;
      oldLeft--;
    } else if (line.startsWith(" ")) {
      oldLeft--;
      newLeft--;
    }
  }
  return { adds, dels };
}

export function sumStats(changes: FileChange[]): { adds: number; dels: number } {
  return changes
    .map((c) => diffStat(c.unifiedDiff))
    .reduce((a, b) => ({ adds: a.adds + b.adds, dels: a.dels + b.dels }), { adds: 0, dels: 0 });
}

const toolVerbs: Record<Category, [running: string, done: string]> = {
  shell: [tr("In progress"), tr("Ran")],
  read: [tr("Reading"), tr("Read")],
  edit: [tr("Editing"), tr("Edited")],
  search: [tr("Searching"), tr("Searched")],
  fetch: [tr("Fetching"), tr("Fetched")],
  task: [tr("Subagent:"), tr("Subagent finished:")],
  other: [tr("Using"), tr("Used")],
};

/** `tool` is the call a prompt gated, when the timeline still holds it. */
export function entryLabel(it: Item, tool?: ToolCall): EntryLabel {
  const b = it.body;
  switch (b.case) {
    case "tool":
      return toolLabel(b.value);
    case "reasoning": {
      if (b.value.streaming) return { verb: tr("Thinking") };
      const dur = b.value.duration ? formatDuration(seconds(b.value.duration)) : undefined;
      return dur ? { verb: tr("Thought"), target: dur } : { verb: tr("Thought") };
    }
    case "notice":
      return { verb: b.value.text };
    case "todos": {
      const done = b.value.todos.filter((t) => t.state === TodoState.COMPLETED).length;
      return { verb: tr("Updated this turn's steps ({0}/{1})", done, b.value.todos.length) };
    }
    case "prompt":
      return b.value.kind === PromptKind.TOOL_APPROVAL
        ? { verb: answerVerb(b.value), target: tool?.name ?? b.value.title }
        : { verb: answerVerb(b.value) };
    default:
      return { verb: "" };
  }
}

function toolLabel(call: ToolCall): EntryLabel {
  const running = call.status === ToolStatus.RUNNING;
  if (call.kind === ToolKind.SKILL) {
    return { verb: running ? tr("Using") : tr("Used"), target: call.title || call.name };
  }
  const category = categoryOf(call);
  const verb = toolVerbs[category][running ? 0 : 1];
  switch (category) {
    case "shell":
      return { verb, target: shellTitle(call) };
    case "search":
      return { verb, target: call.title };
    case "read":
    case "edit": {
      const paths = pathsOf(call);
      return { verb, target: paths.length > 1 ? tr("{0} files", paths.length) : basename(paths[0]!) };
    }
    case "other":
      return { verb, target: call.title || call.name };
    default:
      return { verb, target: call.title };
  }
}

function basename(path: string): string {
  return path.split(/[/\\]/).findLast(Boolean) ?? path;
}

/** First non-empty line of a reasoning trace, stripped of simple markdown markers, for a single-line row preview. */
export function thoughtPreview(text: string): string | undefined {
  for (const raw of text.split("\n")) {
    const line = raw
      .trim()
      .replace(/^#+\s*/, "")
      .replace(/^[-*>]\s+/, "")
      .replace(/\*\*(.*?)\*\*/g, "$1")
      .replace(/__(.*?)__/g, "$1")
      .replace(/`([^`]+)`/g, "$1")
      .trim();
    if (line) return line;
  }
  return undefined;
}

/** How an answered prompt was resolved, e.g. "已允许", "已回答问题", "已取消". */
function answerVerb(p: Prompt): string {
  if (p.state === PromptState.CANCELED) return tr("Cancelled");
  const chosen = p.options.find((o) => o.id === p.answerOption);
  const denied = chosen?.kind === PromptOptionKind.DENY;
  switch (p.kind) {
    case PromptKind.QUESTION:
      return denied ? tr("Question not answered") : tr("Question answered");
    case PromptKind.PLAN:
      return denied ? tr("Plan sent back") : tr("Plan approved");
  }
  switch (chosen?.kind) {
    case PromptOptionKind.ALLOW_ONCE:
      return tr("Allowed");
    case PromptOptionKind.ALLOW_ALWAYS:
      return tr("Always allowed");
    case PromptOptionKind.DENY:
      return tr("Denied");
    default:
      return tr("Chose \"{0}\"", chosen?.label ?? p.answerOption);
  }
}

/** The prompt was declined, sent back or never answered. */
export function refused(p: Prompt): boolean {
  return p.state === PromptState.CANCELED || p.options.find((o) => o.id === p.answerOption)?.kind === PromptOptionKind.DENY;
}

export function seconds(d: Duration | undefined): number {
  return Number(d?.seconds ?? 0n) + (d?.nanos ?? 0) / 1e9;
}

/** Like `formatElapsed`, but a blink counts as 1 秒, not 0. */
export function formatDuration(totalSeconds: number): string {
  return formatElapsed(Math.max(1, totalSeconds));
}

export interface SubagentActivity {
  kind: "thinking" | "tool" | "summary" | "text";
  text: string;
  live: boolean;
}

/**
 * Picks the single most informative live or latest activity line for a subagent
 * card header: active thinking > running tool > task/detail progress > latest child step.
 */
export function liveSubagentActivity(children: Item[], call?: ToolCall, task?: Task): SubagentActivity | undefined {
  for (let i = children.length - 1; i >= 0; i--) {
    const b = children[i]!.body;
    if (b.case === "reasoning" && b.value.streaming) {
      const preview = thoughtPreview(b.value.text);
      return { kind: "thinking", text: preview ? tr("Thinking: {0}", preview) : tr("Thinking it over…"), live: true };
    }
    if (b.case === "tool" && b.value.status === ToolStatus.RUNNING) {
      const l = entryLabel(children[i]!);
      return { kind: "tool", text: l.target ? `${l.verb} ${l.target}` : l.verb, live: true };
    }
  }
  const sub = call?.detail.case === "subagent" ? call.detail.value : undefined;
  const isRunning = task ? task.state === TaskState.RUNNING : call?.status === ToolStatus.RUNNING;
  const progress = (isRunning ? task?.summary || sub?.progress : sub?.progress || task?.summary)?.trim();
  if (progress) {
    return { kind: "summary", text: thoughtPreview(progress) ?? progress, live: isRunning };
  }
  for (let i = children.length - 1; i >= 0; i--) {
    const it = children[i]!;
    const b = it.body;
    if (b.case === "tool") {
      const l = entryLabel(it);
      return { kind: "tool", text: l.target ? `${l.verb} ${l.target}` : l.verb, live: false };
    }
    if (b.case === "reasoning") {
      const preview = thoughtPreview(b.value.text);
      if (preview) return { kind: "thinking", text: tr("Thought: {0}", preview), live: false };
    }
    if (b.case === "text") {
      const preview = thoughtPreview(b.value.text);
      if (preview) return { kind: "text", text: preview, live: b.value.streaming };
    }
  }
  if (call?.output) {
    const preview = thoughtPreview(call.output);
    if (preview) return { kind: "text", text: preview, live: false };
  }
  return undefined;
}

export interface ActiveTodos {
  todos: Todo[];
  label: string;
}

/**
 * Latest non-empty root-level todo list after the last real user message
 * (watch-callback turns remain under the same user section, matching TurnSections).
 */
export function activeTodos(items: Item[] | undefined): ActiveTodos | undefined {
  if (!items) return undefined;
  for (let i = items.length - 1; i >= 0; i--) {
    const it = items[i]!;
    if (it.parentToolId) continue;
    if (it.body.case === "user" && it.body.value.watchCallbacks.length === 0) return undefined;
    if (it.body.case === "todos") {
      const todos = it.body.value.todos;
      if (todos.length === 0) return undefined;
      const done = todos.filter((t) => t.state === TodoState.COMPLETED).length;
      const label = done === todos.length ? tr("Done {0}/{1}", done, todos.length) : tr("Steps this turn {0}/{1}", done, todos.length);
      return { todos, label };
    }
  }
  return undefined;
}
