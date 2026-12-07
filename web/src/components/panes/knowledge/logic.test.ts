import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import {
  AgentMemoryFileSchema,
  AgentMemoryKind,
  AgentMemoryScope,
  NoteSchema,
  PlanProgressSchema,
  PlanSchema,
  ProjectTodoSchema,
} from "@tether/proto/node/v1/knowledge";

import {
  displayMemoryPath,
  filterKnowledge,
  isMemoryFileInWorkspace,
  isTodoLocked,
  makeWorktreeBranch,
  notePreview,
  noteTitle,
  resolveSearchTab,
  resolveVisiblePins,
  sortTodos,
  stripLeadingPlanTitle,
  todoBlockers,
} from "./logic";

const note = (id: string, body: string) => create(NoteSchema, { name: `workspaces/w1/notes/${id}`, body });
const todo = (id: string, text: string, opts: { done?: boolean; plan?: string; dependsOn?: string[] } = {}) =>
  create(ProjectTodoSchema, {
    name: `workspaces/w1/todos/${id}`,
    text,
    done: opts.done ?? false,
    plan: opts.plan ?? "",
    dependsOn: opts.dependsOn ?? [],
  });
const plan = (id: string, title: string, path = `/repo/.tether/plans/${id}.md`, progress?: { done: number; total: number }) =>
  create(PlanSchema, {
    name: `workspaces/w1/plans/${id}`,
    title,
    path,
    ...(progress ? { progress: create(PlanProgressSchema, progress) } : {}),
  });
const mem = (agent: string, path: string, scope = AgentMemoryScope.PROJECT) =>
  create(AgentMemoryFileSchema, { agent, path, scope, kind: AgentMemoryKind.INSTRUCTIONS, exists: true });

describe("knowledge pure logic", () => {
  it("extracts note title and preview, and strips leading plan heading", () => {
    expect(noteTitle("\n# Windows 锁文件方案\n正文第一行\n正文第二行")).toBe("Windows 锁文件方案");
    expect(notePreview("\n# Windows 锁文件方案\n正文第一行\n\n正文第二行")).toBe("正文第一行 正文第二行");
    expect(stripLeadingPlanTitle("# 计划标题\n\n简介\n## Steps\n- [ ] 第一步")).toBe("简介\n## Steps\n- [ ] 第一步");
    expect(stripLeadingPlanTitle("无一级标题\n## Steps")).toBe("无一级标题\n## Steps");
  });

  it("sorts completed project todos to the bottom while preserving relative order", () => {
    const t1 = todo("1", "未完成 A");
    const t2 = todo("2", "已完成 1", { done: true });
    const t3 = todo("3", "未完成 B");
    const t4 = todo("4", "已完成 2", { done: true });
    expect(sortTodos([t1, t2, t3, t4]).map((t) => t.name)).toEqual([t1.name, t3.name, t2.name, t4.name]);
  });

  it("detects dependency lock only while prerequisite todos remain unfinished", () => {
    const a = todo("a", "前置 A", { plan: "workspaces/w1/plans/p1" });
    const b = todo("b", "前置 B", { plan: "workspaces/w1/plans/p1", done: true });
    const c = todo("c", "下游 C", { plan: "workspaces/w1/plans/p1", dependsOn: [a.name, b.name] });
    const d = todo("d", "已完成的下游 D", { plan: "workspaces/w1/plans/p1", done: true, dependsOn: [a.name] });

    expect(isTodoLocked(c, [a, b, c, d])).toBe(true);
    expect(todoBlockers(c, [a, b, c, d]).map((t) => t.name)).toEqual([a.name]);
    // Once prerequisite A finishes, C unlocks.
    const aDone = todo("a", "前置 A", { plan: "workspaces/w1/plans/p1", done: true });
    expect(isTodoLocked(c, [aDone, b, c, d])).toBe(false);
    // Done todos are never shown as locked.
    expect(isTodoLocked(d, [a, b, c, d])).toBe(false);
  });

  it("counts cross-tab search hits and jumps to the first matching tab when current has 0 hits", () => {
    const data = {
      notes: [note("n1", "锁文件方案"), note("n2", "普通笔记")],
      todos: [todo("t1", "验证锁文件逻辑"), todo("t2", "修样式")],
      plans: [plan("p1", "M4 知识面板")],
      memory: [mem("claude", "/repo/CLAUDE.md"), mem("codex", "/home/u/.codex/AGENTS.md", AgentMemoryScope.GLOBAL)],
    };

    const res = filterKnowledge("锁文件", data);
    expect(res.counts).toEqual({ notes: 1, todos: 1, plans: 0, memory: 0 });
    expect(res.total).toBe(2);
    expect(resolveSearchTab("plans", res.counts, "锁文件")).toBe("notes");
    expect(resolveSearchTab("todos", res.counts, "锁文件")).toBe("todos");
    expect(resolveSearchTab("plans", res.counts, "")).toBe("plans");

    const memOnly = filterKnowledge("claude", data);
    expect(memOnly.counts).toEqual({ notes: 0, todos: 0, plans: 0, memory: 1 });
    expect(resolveSearchTab("notes", memOnly.counts, "claude")).toBe("memory");
  });

  it("filters Session.knowledgePins to only notes and plans present in GetKnowledge", () => {
    const n1 = note("n1", "# 笔记一\n内容");
    const p1 = plan("p1", "计划一", "/repo/.tether/plans/p1.md", { done: 2, total: 4 });
    const visible = resolveVisiblePins(
      [n1.name, "workspaces/w1/notes/deleted", p1.name, n1.name, "workspaces/w1/plans/gone"],
      [n1],
      [p1],
    );
    expect(visible).toEqual([
      { name: n1.name, kind: "note", title: "笔记一" },
      { name: p1.name, kind: "plan", title: "计划一", progress: p1.progress },
    ]);
  });

  it("distinguishes workspace memory files from external files and builds valid worktree branch names", () => {
    expect(isMemoryFileInWorkspace("/repo/CLAUDE.md", "/repo")).toBe(true);
    expect(isMemoryFileInWorkspace("/repo/.claude/rules/ui.md", "/repo")).toBe(true);
    expect(isMemoryFileInWorkspace("/home/u/.claude/CLAUDE.md", "/repo")).toBe(false);
    expect(isMemoryFileInWorkspace("/repo-other/CLAUDE.md", "/repo")).toBe(false);
    expect(displayMemoryPath("/repo/.claude/rules/ui.md", "/repo")).toBe("./.claude/rules/ui.md");
    expect(displayMemoryPath("/home/u/.claude/CLAUDE.md", "/repo")).toBe("/home/u/.claude/CLAUDE.md");

    expect(makeWorktreeBranch("plan", "M4 Knowledge Panel!", "ab12")).toBe("plan/m4-knowledge-panel-ab12");
    expect(makeWorktreeBranch("todo", "修复中文待办", "cd34")).toBe("todo/task-cd34");
  });
});
