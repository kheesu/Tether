// Project Todos tab (and reusable TodoRow for PlansTab): inline editing,
// dependency lock, plan tag, send menu (current / new / new worktree session),
// completed items sunk to the bottom, and "清除已完成" inside done rows' menu.

import { useNavigate } from "@tanstack/react-router";
import {
  ArrowDownIcon,
  ArrowUpIcon,
  CheckIcon,
  CornerDownRightIcon,
  EllipsisIcon,
  FileTextIcon,
  GitBranchIcon,
  Link2Icon,
  LockIcon,
  PencilIcon,
  PlusIcon,
  SendIcon,
  Trash2Icon,
} from "lucide-react";
import { useState } from "react";

import type { Plan, ProjectTodo } from "@trizano/proto/node/v1/knowledge";
import type { Session } from "@trizano/proto/node/v1/session";

import {
  ContextMenu,
  ContextMenuItem,
  ContextMenuPopup,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from "~/components/ui/context-menu";
import {
  Menu,
  MenuCheckboxItem,
  MenuItem,
  MenuPopup,
  MenuRadioGroup,
  MenuRadioItem,
  MenuSeparator,
  MenuSub,
  MenuSubPopup,
  MenuSubTrigger,
  MenuTrigger,
} from "~/components/ui/menu";
import { cn, isComposing } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { scheduleKnowledgeDelete } from "~/state/knowledge";
import { wsKey } from "~/state/panes";
import { sessionIdOf } from "~/state/store";
import { attempt, toast } from "~/state/toast";

import { sortTodos, todoBlockers } from "./logic";
import { createKnowledgeSession, sendToCurrentSession } from "./sessionLaunch";
import { HighlightText, KnowledgeComposer } from "./shared";
import { tr, trx } from "~/lib/i18n";

export function TodosTab({
  nodeId,
  workspaceName,
  session,
  todos,
  allTodos,
  plans,
  query,
  onOpenPlan,
  readOnly,
}: {
  nodeId: string;
  workspaceName: string;
  session?: Session;
  todos: ProjectTodo[];
  allTodos: ProjectTodo[];
  plans: Plan[];
  query: string;
  onOpenPlan: (planName: string) => void;
  readOnly: boolean;
}) {
  const key = wsKey(nodeId, workspaceName);
  const sorted = sortTodos(todos);
  const doneCount = allTodos.filter((t) => t.done).length;
  const planTitleByName = new Map(plans.map((p) => [p.name, p.title]));

  const addTodo = async (text: string) => {
    const res = await attempt(tr("Couldn't add the to-do"), () =>
      nodeApi(nodeId).knowledge.createTodo({ workspace: workspaceName, text }),
    );
    return res !== undefined;
  };

  const clearDone = async () => {
    const res = await attempt(tr("Couldn't clear finished to-dos"), () =>
      nodeApi(nodeId).knowledge.clearDoneTodos({ workspace: workspaceName }),
    );
    if (res && res.removed > 0) {
      toast(tr("Cleared {0} finished to-dos", res.removed), undefined, { tone: "success", duration: 2200 });
    }
  };

  const moveTodo = async (name: string, delta: -1 | 1) => {
    const names = allTodos.map((t) => t.name);
    const idx = names.indexOf(name);
    const target = idx + delta;
    if (idx < 0 || target < 0 || target >= names.length) return;
    [names[idx], names[target]] = [names[target]!, names[idx]!];
    await attempt(tr("Couldn't reorder the to-dos"), () => nodeApi(nodeId).knowledge.reorderTodos({ workspace: workspaceName, names }));
  };

  return (
    <div className="pane-scroll flex min-h-0 flex-1 flex-col overflow-y-auto px-3 pt-2.5 pb-4">
      <KnowledgeComposer
        draftScope={`knowledge:todo:${key}`}
        placeholder={tr("Add a project to-do…")}
        readOnly={readOnly}
        onSubmit={addTodo}
      />
      {sorted.length === 0 && query.trim() !== "" ? (
        <p className="py-8 text-center text-muted-foreground text-xs">{tr("No matching project to-dos")}</p>
      ) : (
        <div className="flex flex-col">
          {sorted.map((todo) => {
            const idx = allTodos.findIndex((t) => t.name === todo.name);
            const activeCount = allTodos.filter((t) => !t.done).length;
            return (
              <TodoRow
                key={todo.name}
                nodeId={nodeId}
                workspaceName={workspaceName}
                session={session}
                todo={todo}
                allTodos={allTodos}
                plans={plans}
                planTitle={todo.plan ? planTitleByName.get(todo.plan) : undefined}
                doneCount={doneCount}
                query={query}
                readOnly={readOnly}
                canMoveUp={!todo.done && idx > 0}
                canMoveDown={!todo.done && idx >= 0 && idx < activeCount - 1}
                onMoveUp={() => void moveTodo(todo.name, -1)}
                onMoveDown={() => void moveTodo(todo.name, 1)}
                onOpenPlan={onOpenPlan}
                onClearDone={() => void clearDone()}
              />
            );
          })}
        </div>
      )}
    </div>
  );
}

export function TodoRow({
  nodeId,
  workspaceName,
  session,
  todo,
  allTodos,
  plans,
  planTitle,
  doneCount,
  query = "",
  readOnly,
  canMoveUp = false,
  canMoveDown = false,
  onMoveUp,
  onMoveDown,
  onOpenPlan,
  onClearDone,
}: {
  nodeId: string;
  workspaceName: string;
  session?: Session;
  todo: ProjectTodo;
  allTodos: ProjectTodo[];
  plans: Plan[];
  planTitle?: string;
  doneCount: number;
  query?: string;
  readOnly: boolean;
  canMoveUp?: boolean;
  canMoveDown?: boolean;
  onMoveUp?: () => void;
  onMoveDown?: () => void;
  onOpenPlan?: (planName: string) => void;
  onClearDone?: () => void;
}) {
  const navigate = useNavigate();
  const [editing, setEditing] = useState(false);
  const [editText, setEditText] = useState(todo.text);
  const [showBlockerTip, setShowBlockerTip] = useState(false);

  const blockers = todoBlockers(todo, allTodos);
  const locked = blockers.length > 0;
  const samePlanPeers = todo.plan ? allTodos.filter((t) => t.plan === todo.plan && t.name !== todo.name) : [];

  const toggleDone = () => {
    if (readOnly) return;
    void attempt(tr("Couldn't update the to-do's status"), () =>
      nodeApi(nodeId).knowledge.updateTodo({ name: todo.name, done: !todo.done }),
    );
  };

  const startEdit = () => {
    if (readOnly) return;
    setEditText(todo.text);
    setEditing(true);
  };

  const commitEdit = () => {
    const trimmed = editText.trim();
    setEditing(false);
    if (!trimmed || trimmed === todo.text) return;
    void attempt(tr("Couldn't update the to-do"), () =>
      nodeApi(nodeId).knowledge.updateTodo({ name: todo.name, text: trimmed }),
    );
  };

  const sendCurrent = () => {
    if (session) void sendToCurrentSession(nodeId, session, todo.text);
  };

  const sendNew = async (worktree: boolean) => {
    const created = await createKnowledgeSession(
      nodeId,
      workspaceName,
      todo.text,
      worktree ? { worktreePrefix: "todo", worktreeTitle: todo.text } : {},
    );
    if (created) {
      void navigate({ to: "/s/$node/$session", params: { node: nodeId, session: sessionIdOf(created.name) } });
    }
  };

  const linkPlan = (planName: string) => {
    void attempt(tr("Couldn't update the linked plan"), () =>
      nodeApi(nodeId).knowledge.updateTodo({
        name: todo.name,
        plan: planName,
        ...(planName !== todo.plan ? { dependsOn: { names: [] } } : {}),
      }),
    );
  };

  const toggleDep = (depName: string) => {
    const next = todo.dependsOn.includes(depName)
      ? todo.dependsOn.filter((d) => d !== depName)
      : [...todo.dependsOn, depName];
    void attempt(tr("Couldn't update the prerequisites"), () =>
      nodeApi(nodeId).knowledge.updateTodo({ name: todo.name, dependsOn: { names: next } }),
    );
  };

  const removeTodo = () => {
    scheduleKnowledgeDelete(nodeId, workspaceName, "todo", todo.name, todo.text);
  };

  const rowInner = (
    <div
      className={cn(
        "group relative flex items-start gap-2 border-divider border-b px-1.5 py-2 last:border-b-0 hover:rounded-lg hover:bg-accent/70",
        todo.done && "opacity-75",
      )}
    >
      <button
        type="button"
        role="checkbox"
        aria-checked={todo.done}
        aria-label={todo.done ? tr("Mark {0} not done", todo.text) : tr("Mark {0} done", todo.text)}
        disabled={readOnly}
        onClick={toggleDone}
        className={cn(
          "mt-0.5 flex size-[15px] shrink-0 cursor-pointer items-center justify-center rounded-[4px] border transition-colors",
          todo.done
            ? "border-primary bg-primary text-primary-foreground"
            : locked
              ? "border-border-strong/60 bg-card opacity-50 hover:opacity-100"
              : "border-border-strong bg-card hover:border-foreground",
        )}
      >
        {todo.done && <CheckIcon className="size-2.5 stroke-[2.5]" />}
      </button>

      <div className="min-w-0 flex-1">
        {editing ? (
          <div>
            <input
              type="text"
              value={editText}
              autoFocus
              aria-label={tr("Edit project to-do")}
              onChange={(e) => setEditText(e.target.value)}
              onBlur={commitEdit}
              onKeyDown={(e) => {
                if (isComposing(e.nativeEvent)) return;
                if (e.key === "Enter") {
                  e.preventDefault();
                  commitEdit();
                } else if (e.key === "Escape") {
                  e.preventDefault();
                  e.stopPropagation();
                  setEditing(false);
                }
              }}
              className="h-[26px] w-full rounded-md border border-ring bg-card px-2 text-[12.5px] text-foreground outline-none"
            />
            <div className="mt-0.5 text-[10px] text-muted-foreground">{tr("Enter to save · Esc or clear to cancel")}</div>
          </div>
        ) : (
          <div className="flex items-start gap-1.5">
            <span
              role="button"
              tabIndex={0}
              onClick={startEdit}
              onKeyDown={(e) => {
                if (e.key === "Enter") startEdit();
              }}
              className={cn(
                "min-w-0 flex-1 cursor-text text-[12.5px] leading-snug break-words",
                todo.done ? "text-muted-foreground line-through" : "text-foreground",
              )}
            >
              <HighlightText text={todo.text} query={query} />
            </span>

            {locked && (
              <button
                type="button"
                title={tr("Waiting for prerequisites: {0}", blockers.map((b) => b.text).join(tr(",")))}
                aria-label={tr("View prerequisites")}
                onClick={() => setShowBlockerTip((v) => !v)}
                className="mt-0.5 flex shrink-0 cursor-pointer items-center text-warning-foreground"
              >
                <LockIcon className="size-3" />
              </button>
            )}

            {planTitle && (
              <button
                type="button"
                onClick={() => onOpenPlan?.(todo.plan)}
                className="mt-px max-w-28 shrink-0 cursor-pointer truncate rounded bg-accent px-1.5 py-0.5 text-[10px] text-muted-foreground hover:bg-selected hover:text-foreground"
                title={tr("Plan: {0}", planTitle)}
              >
                {planTitle}
              </button>
            )}
          </div>
        )}

        {locked && showBlockerTip && (
          <div className="mt-1 flex items-center gap-1.5 rounded-md bg-warning-surface px-2 py-1 text-[10.5px] text-warning-foreground">
            <LockIcon className="size-3 shrink-0" />
            <span className="truncate">{trx("Waiting for prerequisites: {0}", blockers.map((b) => b.text).join(tr(",")))}</span>
          </div>
        )}
      </div>

      {!editing && (
        <div className="flex shrink-0 items-center gap-0.5">
          {!readOnly && (
            <Menu>
              <MenuTrigger
                aria-label={tr("Send to session")}
                title={tr("Send to session")}
                className="flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground opacity-0 outline-none transition-opacity hover:bg-selected hover:text-foreground focus-visible:opacity-100 group-focus-within:opacity-100 group-hover:opacity-100 data-popup-open:bg-selected data-popup-open:opacity-100"
              >
                <SendIcon className="size-3" />
              </MenuTrigger>
              <MenuPopup align="end" className="w-52">
                {session && (
                  <MenuItem onClick={sendCurrent}>
                    <CornerDownRightIcon />{tr("Send to current session")}</MenuItem>
                )}
                <MenuItem onClick={() => void sendNew(false)}>
                  <PlusIcon />{tr("Send to new session")}</MenuItem>
                <MenuItem onClick={() => void sendNew(true)}>
                  <GitBranchIcon />{tr("Send to new worktree session")}</MenuItem>
              </MenuPopup>
            </Menu>
          )}

          {!readOnly && (
            <Menu>
              <MenuTrigger
                aria-label={tr("To-do actions")}
                className="flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground opacity-0 outline-none transition-opacity hover:bg-selected hover:text-foreground focus-visible:opacity-100 group-focus-within:opacity-100 group-hover:opacity-100 data-popup-open:bg-selected data-popup-open:opacity-100"
              >
                <EllipsisIcon className="size-3.5" />
              </MenuTrigger>
              <MenuPopup align="end" className="w-52">
                <MenuItem onClick={startEdit}>
                  <PencilIcon />{tr("Edit")}</MenuItem>
                <MenuSub>
                  <MenuSubTrigger>
                    <SendIcon />{tr("Send to a session")}</MenuSubTrigger>
                  <MenuSubPopup className="w-52">
                    {session && (
                      <MenuItem onClick={sendCurrent}>
                        <CornerDownRightIcon />{tr("Send to current session")}</MenuItem>
                    )}
                    <MenuItem onClick={() => void sendNew(false)}>
                      <PlusIcon />{tr("Send to new session")}</MenuItem>
                    <MenuItem onClick={() => void sendNew(true)}>
                      <GitBranchIcon />{tr("Send to new worktree session")}</MenuItem>
                  </MenuSubPopup>
                </MenuSub>
                {plans.length > 0 && (
                  <MenuSub>
                    <MenuSubTrigger>
                      <FileTextIcon />{tr("Linked plan")}</MenuSubTrigger>
                    <MenuSubPopup className="w-52">
                      <MenuRadioGroup value={todo.plan} onValueChange={linkPlan}>
                        <MenuRadioItem value="">{tr("No linked plan")}</MenuRadioItem>
                        {plans.map((p) => (
                          <MenuRadioItem key={p.name} value={p.name}>
                            <span className="truncate">{p.title}</span>
                          </MenuRadioItem>
                        ))}
                      </MenuRadioGroup>
                    </MenuSubPopup>
                  </MenuSub>
                )}
                {samePlanPeers.length > 0 && (
                  <MenuSub>
                    <MenuSubTrigger>
                      <Link2Icon />{tr("Prerequisites")}</MenuSubTrigger>
                    <MenuSubPopup className="w-52">
                      {samePlanPeers.map((peer) => (
                        <MenuCheckboxItem
                          key={peer.name}
                          checked={todo.dependsOn.includes(peer.name)}
                          onCheckedChange={() => toggleDep(peer.name)}
                        >
                          <span className="truncate">{peer.text}</span>
                        </MenuCheckboxItem>
                      ))}
                    </MenuSubPopup>
                  </MenuSub>
                )}
                {(canMoveUp || canMoveDown) && (
                  <>
                    <MenuSeparator />
                    {canMoveUp && (
                      <MenuItem onClick={onMoveUp}>
                        <ArrowUpIcon />{tr("Move up")}</MenuItem>
                    )}
                    {canMoveDown && (
                      <MenuItem onClick={onMoveDown}>
                        <ArrowDownIcon />{tr("Move down")}</MenuItem>
                    )}
                  </>
                )}
                <MenuSeparator />
                <MenuItem variant="destructive" onClick={removeTodo}>
                  <Trash2Icon />{tr("Delete")}</MenuItem>
                {todo.done && doneCount > 0 && onClearDone && (
                  <>
                    <MenuSeparator />
                    <MenuItem onClick={onClearDone}>
                      <CheckIcon />{trx("Clear finished ({0})", doneCount)}</MenuItem>
                  </>
                )}
              </MenuPopup>
            </Menu>
          )}
        </div>
      )}
    </div>
  );

  if (readOnly) return rowInner;
  return (
    <ContextMenu>
      <ContextMenuTrigger render={rowInner} />
      <ContextMenuPopup className="w-52">
        <ContextMenuItem onClick={startEdit}>
          <PencilIcon />{tr("Edit")}</ContextMenuItem>
        {session && (
          <ContextMenuItem onClick={sendCurrent}>
            <CornerDownRightIcon />{tr("Send to current session")}</ContextMenuItem>
        )}
        <ContextMenuItem onClick={() => void sendNew(false)}>
          <PlusIcon />{tr("Send to new session")}</ContextMenuItem>
        <ContextMenuItem onClick={() => void sendNew(true)}>
          <GitBranchIcon />{tr("Send to new worktree session")}</ContextMenuItem>
        <ContextMenuSeparator />
        <ContextMenuItem variant="destructive" onClick={removeTodo}>
          <Trash2Icon />{tr("Delete")}</ContextMenuItem>
        {todo.done && doneCount > 0 && onClearDone && (
          <>
            <ContextMenuSeparator />
            <ContextMenuItem onClick={onClearDone}>
              <CheckIcon />{trx("Clear finished ({0})", doneCount)}</ContextMenuItem>
          </>
        )}
      </ContextMenuPopup>
    </ContextMenu>
  );
}
