import type { AgentMemoryFile, Note, Plan, PlanProgress, ProjectTodo } from "@trizano/proto/node/v1/knowledge";

import { isWithin, slashPath } from "~/lib/paths";
import { tr } from "~/lib/i18n";

export type KnowledgeTab = "notes" | "todos" | "plans" | "memory";

export const KNOWLEDGE_TABS: readonly KnowledgeTab[] = ["notes", "todos", "plans", "memory"];

/** Extracts a note's title from its first non-empty line, stripping a leading Markdown heading prefix. */
export function noteTitle(body: string): string {
  for (const raw of body.split("\n")) {
    const line = raw.trim();
    if (!line) continue;
    const stripped = line.replace(/^#{1,6}[ \t]+/, "").trim();
    return stripped || line;
  }
  return tr("Untitled note");
}

/** Extracts the preview text of a note below its title line. */
export function notePreview(body: string): string {
  const lines = body.split("\n");
  let skippedTitle = false;
  const rest: string[] = [];
  for (const raw of lines) {
    const line = raw.trim();
    if (!skippedTitle) {
      if (line) skippedTitle = true;
      continue;
    }
    if (line) rest.push(line);
  }
  return rest.join(" ");
}

/** Strips the first `# Heading` line from a plan's Markdown body so preview does not repeat the toolbar title. */
export function stripLeadingPlanTitle(text: string): string {
  const lines = text.split("\n");
  let i = 0;
  while (i < lines.length && lines[i]!.trim() === "") i++;
  if (i < lines.length && /^#[ \t]+\S/.test(lines[i]!.trimStart())) {
    lines.splice(i, 1);
    while (i < lines.length && lines[i]!.trim() === "") lines.splice(i, 1);
  }
  return lines.join("\n");
}

/** Stable sort keeping relative order within unfinished and done todos, with done todos last. */
export function sortTodos(todos: readonly ProjectTodo[]): ProjectTodo[] {
  const active: ProjectTodo[] = [];
  const done: ProjectTodo[] = [];
  for (const t of todos) (t.done ? done : active).push(t);
  return [...active, ...done];
}

/** Unfinished dependency todos blocking `todo`. */
export function todoBlockers(todo: ProjectTodo, allTodos: readonly ProjectTodo[]): ProjectTodo[] {
  if (todo.done || todo.dependsOn.length === 0) return [];
  const byName = new Map(allTodos.map((t) => [t.name, t]));
  const blockers: ProjectTodo[] = [];
  for (const dep of todo.dependsOn) {
    const target = byName.get(dep);
    if (target && !target.done) blockers.push(target);
  }
  return blockers;
}

export function isTodoLocked(todo: ProjectTodo, allTodos: readonly ProjectTodo[]): boolean {
  return todoBlockers(todo, allTodos).length > 0;
}

export interface KnowledgeSearchResult {
  notes: Note[];
  todos: ProjectTodo[];
  plans: Plan[];
  memory: AgentMemoryFile[];
  counts: Record<KnowledgeTab, number>;
  total: number;
}

/** Filters notes, todos, plans and agent memory files by a case-insensitive substring query and reports hit counts. */
export function filterKnowledge(
  query: string,
  data: {
    notes: readonly Note[];
    todos: readonly ProjectTodo[];
    plans: readonly Plan[];
    memory: readonly AgentMemoryFile[];
  },
): KnowledgeSearchResult {
  const q = query.trim().toLowerCase();
  if (!q) {
    const notes = [...data.notes];
    const todos = [...data.todos];
    const plans = [...data.plans];
    const memory = [...data.memory];
    return {
      notes,
      todos,
      plans,
      memory,
      counts: { notes: notes.length, todos: todos.length, plans: plans.length, memory: memory.length },
      total: notes.length + todos.length + plans.length + memory.length,
    };
  }
  const has = (s: string) => s.toLowerCase().includes(q);
  const notes = data.notes.filter((n) => has(n.body));
  const todos = data.todos.filter((t) => has(t.text));
  const plans = data.plans.filter((p) => has(p.title) || has(p.path));
  const memory = data.memory.filter((f) => has(f.path) || has(f.agent));
  const counts: Record<KnowledgeTab, number> = {
    notes: notes.length,
    todos: todos.length,
    plans: plans.length,
    memory: memory.length,
  };
  return {
    notes,
    todos,
    plans,
    memory,
    counts,
    total: counts.notes + counts.todos + counts.plans + counts.memory,
  };
}

/** Jumps to the first tab with search hits when the current tab has 0 hits and query is non-empty. */
export function resolveSearchTab(current: KnowledgeTab, counts: Record<KnowledgeTab, number>, query: string): KnowledgeTab {
  if (!query.trim() || counts[current] > 0) return current;
  return KNOWLEDGE_TABS.find((t) => counts[t] > 0) ?? current;
}

export interface VisiblePin {
  name: string;
  kind: "note" | "plan";
  title: string;
  progress?: PlanProgress;
}

/** Resolves Session.knowledgePins against live GetKnowledge items, dropping any deleted entries. */
export function resolveVisiblePins(
  pinNames: readonly string[],
  notes: readonly Note[],
  plans: readonly Plan[],
): VisiblePin[] {
  if (pinNames.length === 0) return [];
  const noteByName = new Map(notes.map((n) => [n.name, n]));
  const planByName = new Map(plans.map((p) => [p.name, p]));
  const seen = new Set<string>();
  const out: VisiblePin[] = [];
  for (const name of pinNames) {
    if (seen.has(name)) continue;
    seen.add(name);
    const note = noteByName.get(name);
    if (note) {
      out.push({ name, kind: "note", title: noteTitle(note.body) });
      continue;
    }
    const plan = planByName.get(name);
    if (plan) {
      out.push({ name, kind: "plan", title: plan.title, progress: plan.progress });
    }
  }
  return out;
}

/** True when an AgentMemoryFile's absolute path lies inside the workspace directory. */
export function isMemoryFileInWorkspace(filePath: string, workspacePath: string): boolean {
  return isWithin(slashPath(filePath), slashPath(workspacePath));
}

/** Formats an AgentMemoryFile path for compact display (relative "./..." inside workspace, otherwise as-is). */
export function displayMemoryPath(filePath: string, workspacePath: string): string {
  const fp = slashPath(filePath);
  const wp = slashPath(workspacePath).replace(/\/+$/, "");
  if (fp.startsWith(`${wp}/`)) return `./${fp.slice(wp.length + 1)}`;
  return fp;
}

/** Builds a valid git branch name for a new worktree session launched from a todo or plan. */
export function makeWorktreeBranch(prefix: "todo" | "plan", title: string, suffix?: string): string {
  const slug = title
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 28)
    .replace(/-+$/, "");
  const rand = suffix ?? Math.random().toString(36).slice(2, 6);
  return `${prefix}/${slug || "task"}-${rand}`;
}
