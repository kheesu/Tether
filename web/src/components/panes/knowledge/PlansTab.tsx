// Plans tab: list with "## Steps" progress pills and hover-yield actions;
// detail opens in rendered Markdown preview first with "实施 ▾" (new / worktree
// session + SetPlanSession), edit mode with sha256 conflict handling, and the
// plan's linked project todos right below the document.

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { useNavigate } from "@tanstack/react-router";
import {
  ArrowLeftIcon,
  ArrowUpRightIcon,
  CheckIcon,
  ChevronDownIcon,
  CopyIcon,
  EllipsisIcon,
  EyeIcon,
  GitBranchIcon,
  PencilIcon,
  PinIcon,
  PinOffIcon,
  PlusIcon,
  SparklesIcon,
  Trash2Icon,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";

import type { Plan, ProjectTodo } from "@trizano/proto/node/v1/knowledge";
import type { Session } from "@trizano/proto/node/v1/session";

import { Markdown } from "~/components/Markdown";
import { copyText } from "~/components/session/SessionActions";
import { Button } from "~/components/ui/button";
import { Menu, MenuItem, MenuPopup, MenuSeparator, MenuTrigger } from "~/components/ui/menu";
import { Spinner } from "~/components/ui/spinner";
import { formatRelativeTime } from "~/lib/format";
import { cn, isComposing } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { scheduleKnowledgeDelete, toggleSessionPin } from "~/state/knowledge";
import { wsKey } from "~/state/panes";
import { sessionIdOf } from "~/state/store";
import { attempt, toast } from "~/state/toast";

import { sortTodos, stripLeadingPlanTitle } from "./logic";
import { createKnowledgeSession, implementPlanPrompt, improvePlanPrompt } from "./sessionLaunch";
import { ConflictBanner, HighlightText, KnowledgeComposer } from "./shared";
import { TodoRow } from "./TodosTab";
import { tr } from "~/lib/i18n";

export function PlansTab({
  nodeId,
  workspaceName,
  session,
  plans,
  todos,
  query,
  wide,
  selectedName,
  onSelect,
  pollTick,
  readOnly,
}: {
  nodeId: string;
  workspaceName: string;
  session?: Session;
  plans: Plan[];
  todos: ProjectTodo[];
  query: string;
  wide: boolean;
  selectedName: string | null;
  onSelect: (name: string | null) => void;
  pollTick: number;
  readOnly: boolean;
}) {
  const navigate = useNavigate();
  const key = wsKey(nodeId, workspaceName);
  const pinnedSet = new Set(session?.knowledgePins ?? []);
  const selected = selectedName ? (plans.find((p) => p.name === selectedName) ?? null) : null;

  const createPlan = async (title: string) => {
    const res = await attempt(tr("Couldn't create the plan"), () =>
      nodeApi(nodeId).knowledge.createPlan({ workspace: workspaceName, title, body: "" }),
    );
    if (!res?.plan) return false;
    onSelect(res.plan.name);
    return true;
  };

  const deletePlan = (p: Plan) => {
    if (selectedName === p.name) onSelect(null);
    scheduleKnowledgeDelete(nodeId, workspaceName, "plan", p.name, p.title);
  };

  const listPane = (
    <div
      className={cn(
        "pane-scroll flex min-h-0 flex-1 flex-col overflow-y-auto px-3 pt-2.5 pb-4",
        wide ? "w-[360px] flex-none border-divider border-r" : selected ? "hidden" : "flex",
      )}
    >
      <KnowledgeComposer
        draftScope={`knowledge:plan:${key}`}
        placeholder={tr("Enter a plan title to create it…")}
        readOnly={readOnly}
        onSubmit={createPlan}
      />
      {plans.length === 0 && query.trim() !== "" ? (
        <p className="py-8 text-center text-muted-foreground text-xs">{tr("No matching plans")}</p>
      ) : (
        <div className="flex flex-col">
          {plans.map((p) => {
            const pinned = pinnedSet.has(p.name);
            const allDone = p.progress !== undefined && p.progress.total > 0 && p.progress.done === p.progress.total;
            const time = p.updateTime ? formatRelativeTime(timestampDate(p.updateTime)) : "";
            const isSelected = selected?.name === p.name;
            return (
              <div
                key={p.name}
                role="button"
                tabIndex={0}
                onClick={() => onSelect(p.name)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    onSelect(p.name);
                  }
                }}
                className={cn(
                  "group relative flex h-[38px] cursor-pointer items-center gap-2 border-divider border-b px-2 outline-none last:border-b-0 hover:rounded-lg hover:border-transparent hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring",
                  isSelected && "rounded-lg border-transparent bg-selected",
                )}
              >
                <span className="min-w-0 flex-1 truncate font-medium text-[12.5px] text-foreground">
                  <HighlightText text={p.title} query={query} />
                </span>
                {p.progress && (
                  <span
                    className={cn(
                      "inline-flex shrink-0 items-center gap-0.5 rounded-full px-1.5 py-px font-mono text-[11px] tabular-nums",
                      allDone ? "bg-success-surface text-success-foreground" : "bg-accent text-muted-foreground",
                    )}
                  >
                    {allDone && <CheckIcon className="size-2.5" />}
                    {p.progress.done}/{p.progress.total}
                  </span>
                )}
                {pinned && <PinIcon className="size-3 shrink-0 text-muted-foreground" />}
                <span className="relative flex min-w-12 shrink-0 items-center justify-end" onClick={(e) => e.stopPropagation()}>
                  <span className="text-[11px] text-muted-foreground tabular-nums transition-opacity group-focus-within:opacity-0 group-hover:opacity-0">
                    {time}
                  </span>
                  <span className="pointer-events-none absolute right-0 flex items-center gap-0.5 opacity-0 transition-opacity group-focus-within:pointer-events-auto group-focus-within:opacity-100 group-hover:pointer-events-auto group-hover:opacity-100">
                    {session && !readOnly && (
                      <button
                        type="button"
                        title={pinned ? tr("Detach") : tr("Attach to this session")}
                        aria-label={pinned ? tr("Detach") : tr("Attach to this session")}
                        onClick={() => void toggleSessionPin(nodeId, session, p.name, !pinned)}
                        className="flex size-5 cursor-pointer items-center justify-center rounded-md text-muted-foreground hover:bg-selected hover:text-foreground"
                      >
                        <PinIcon className="size-3" />
                      </button>
                    )}
                    <PlanMenu
                      plan={p}
                      session={session}
                      pinned={pinned}
                      readOnly={readOnly}
                      onTogglePin={() => session && void toggleSessionPin(nodeId, session, p.name, !pinned)}
                      onOpenSession={() =>
                        p.session &&
                        void navigate({
                          to: "/s/$node/$session",
                          params: { node: nodeId, session: sessionIdOf(p.session) },
                        })
                      }
                      onDelete={() => deletePlan(p)}
                    />
                  </span>
                </span>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );

  return (
    <div className="flex min-h-0 flex-1 overflow-hidden">
      {listPane}
      {selected ? (
        <PlanDetail
          key={selected.name}
          nodeId={nodeId}
          workspaceName={workspaceName}
          plan={selected}
          plans={plans}
          allTodos={todos}
          session={session}
          pinned={pinnedSet.has(selected.name)}
          wide={wide}
          pollTick={pollTick}
          readOnly={readOnly}
          onBack={() => onSelect(null)}
          onDelete={() => deletePlan(selected)}
        />
      ) : (
        wide && (
          <div className="flex min-h-0 flex-1 items-center justify-center text-muted-foreground text-xs">{tr("Choose a plan to preview or carry out")}</div>
        )
      )}
    </div>
  );
}

function PlanDetail({
  nodeId,
  workspaceName,
  plan,
  plans,
  allTodos,
  session,
  pinned,
  wide,
  pollTick,
  readOnly,
  onBack,
  onDelete,
}: {
  nodeId: string;
  workspaceName: string;
  plan: Plan;
  plans: Plan[];
  allTodos: ProjectTodo[];
  session?: Session;
  pinned: boolean;
  wide: boolean;
  pollTick: number;
  readOnly: boolean;
  onBack: () => void;
  onDelete: () => void;
}) {
  const navigate = useNavigate();
  const [editing, setEditing] = useState(false);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string>();
  const [text, setText] = useState("");
  const [savedText, setSavedText] = useState("");
  const [sha256, setSha256] = useState("");
  const [saving, setSaving] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [launching, setLaunching] = useState(false);
  const [newTodoText, setNewTodoText] = useState("");

  const dirty = text !== savedText;
  const planTodos = sortTodos(allTodos.filter((t) => t.plan === plan.name));
  const doneInPlan = planTodos.filter((t) => t.done).length;
  const doneTotal = allTodos.filter((t) => t.done).length;
  const allStepsDone = plan.progress !== undefined && plan.progress.total > 0 && plan.progress.done === plan.progress.total;

  const loadPlan = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true);
      try {
        const res = await nodeApi(nodeId).knowledge.readPlan({ name: plan.name });
        setText(res.text);
        setSavedText(res.text);
        setSha256(res.sha256);
        setConflict(false);
        setLoadError(undefined);
      } catch (err) {
        if (!silent) setLoadError(ConnectError.from(err).rawMessage);
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [nodeId, plan.name],
  );

  useEffect(() => {
    void loadPlan(false);
  }, [loadPlan]);

  // Refresh open plan body on the 10s poll while viewing (not while editing dirty content).
  useEffect(() => {
    if (pollTick === 0 || editing || dirty) return;
    void loadPlan(true);
  }, [pollTick, editing, dirty, loadPlan]);

  const savePlan = async (overwrite = false) => {
    if (readOnly || saving) return;
    setSaving(true);
    try {
      let expected = sha256;
      if (overwrite) {
        const cur = await nodeApi(nodeId).knowledge.readPlan({ name: plan.name });
        expected = cur.sha256;
      }
      const res = await nodeApi(nodeId).knowledge.writePlan({
        name: plan.name,
        text,
        expectedSha256: expected,
      });
      setSavedText(text);
      setSha256(res.sha256);
      setConflict(false);
      toast(tr("Plan saved"), undefined, { tone: "success", duration: 1800 });
    } catch (err) {
      const ce = ConnectError.from(err);
      if (ce.code === Code.FailedPrecondition) {
        setConflict(true);
      } else {
        toast(tr("Couldn't save the plan"), ce.rawMessage, { tone: "error" });
      }
    } finally {
      setSaving(false);
    }
  };

  const launchPlan = async (kind: "implement" | "improve", worktree: boolean) => {
    if (launching || readOnly) return;
    setLaunching(true);
    try {
      const prompt = kind === "implement" ? implementPlanPrompt(plan) : improvePlanPrompt(plan);
      const created = await createKnowledgeSession(
        nodeId,
        workspaceName,
        prompt,
        worktree ? { worktreePrefix: "plan", worktreeTitle: plan.title } : {},
      );
      if (!created) return;
      await attempt(tr("Couldn't record the plan's linked session"), () =>
        nodeApi(nodeId).knowledge.setPlanSession({ name: plan.name, session: created.name }),
      );
      void navigate({ to: "/s/$node/$session", params: { node: nodeId, session: sessionIdOf(created.name) } });
    } finally {
      setLaunching(false);
    }
  };

  const addPlanTodo = async () => {
    const trimmed = newTodoText.trim();
    if (!trimmed || readOnly) return;
    const sent = newTodoText;
    const res = await attempt(tr("Couldn't add the plan to-do"), () =>
      nodeApi(nodeId).knowledge.createTodo({ workspace: workspaceName, text: trimmed, plan: plan.name }),
    );
    if (res) setNewTodoText((now) => (now === sent ? "" : now));
  };

  const clearDone = async () => {
    const res = await attempt(tr("Couldn't clear finished to-dos"), () =>
      nodeApi(nodeId).knowledge.clearDoneTodos({ workspace: workspaceName }),
    );
    if (res && res.removed > 0) {
      toast(tr("Cleared {0} finished to-dos", res.removed), undefined, { tone: "success", duration: 2200 });
    }
  };

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col">
      <div className="flex shrink-0 items-center gap-1.5 border-divider border-b px-3 py-2">
        {!wide && (
          <Button type="button" variant="ghost" size="icon-xs" aria-label={tr("Back to plan list")} onClick={onBack}>
            <ArrowLeftIcon className="size-3.5" />
          </Button>
        )}
        <span className="min-w-0 flex-1 truncate font-semibold text-[13px] text-foreground">{plan.title}</span>
        {plan.progress && (
          <span
            className={cn(
              "inline-flex shrink-0 items-center gap-0.5 rounded-full px-1.5 py-px font-mono text-[11px] tabular-nums",
              allStepsDone ? "bg-success-surface text-success-foreground" : "bg-accent text-muted-foreground",
            )}
          >
            {allStepsDone && <CheckIcon className="size-2.5" />}
            {plan.progress.done}/{plan.progress.total}
          </span>
        )}
        {!readOnly && !editing && (
          <Menu>
            <MenuTrigger
              render={<Button type="button" size="xs" disabled={launching} className="shrink-0 gap-1" />}
            >
              <span>{launching ? tr("Starting…") : tr("Carry out")}</span>
              <ChevronDownIcon className="size-3" />
            </MenuTrigger>
            <MenuPopup align="end" className="w-48">
              <MenuItem onClick={() => void launchPlan("implement", false)}>
                <PlusIcon />{tr("Carry out in a new session")}</MenuItem>
              <MenuItem onClick={() => void launchPlan("implement", true)}>
                <GitBranchIcon />{tr("Carry out in a new worktree")}</MenuItem>
            </MenuPopup>
          </Menu>
        )}
        {!readOnly && editing && (
          <Button
            type="button"
            size="xs"
            disabled={saving || !dirty}
            onClick={() => void savePlan(false)}
            className="shrink-0"
          >
            {saving ? tr("Saving…") : tr("Save")}
          </Button>
        )}
        {!readOnly && (
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={editing ? tr("Preview plan") : tr("Edit plan")}
            title={editing ? tr("Preview") : tr("Edit")}
            onClick={() => setEditing((v) => !v)}
          >
            {editing ? <EyeIcon className="size-3.5" /> : <PencilIcon className="size-3.5" />}
          </Button>
        )}
        <PlanMenu
          plan={plan}
          text={text}
          session={session}
          pinned={pinned}
          readOnly={readOnly}
          onTogglePin={() => session && void toggleSessionPin(nodeId, session, plan.name, !pinned)}
          onImprove={() => void launchPlan("improve", false)}
          onOpenSession={() =>
            plan.session &&
            void navigate({
              to: "/s/$node/$session",
              params: { node: nodeId, session: sessionIdOf(plan.session) },
            })
          }
          onDelete={onDelete}
        />
      </div>

      {conflict && (
        <ConflictBanner
          busy={saving}
          onReload={() => void loadPlan(false)}
          onOverwrite={() => void savePlan(true)}
        />
      )}

      {loading ? (
        <div className="flex flex-1 items-center justify-center">
          <Spinner />
        </div>
      ) : loadError ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-2 p-4 text-center text-xs">
          <p className="text-destructive-foreground">{loadError}</p>
          <Button type="button" variant="outline" size="xs" onClick={() => void loadPlan(false)}>{tr("Retry")}</Button>
        </div>
      ) : editing ? (
        <textarea
          value={text}
          readOnly={readOnly}
          autoFocus
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s") {
              e.preventDefault();
              void savePlan(false);
            }
          }}
          spellCheck={false}
          aria-label={tr("Edit plan Markdown")}
          className="pane-scroll min-h-0 flex-1 resize-none bg-transparent px-4 py-3 font-mono text-[12.5px] text-foreground leading-relaxed outline-none"
        />
      ) : (
        <div className="pane-scroll flex min-h-0 flex-1 flex-col overflow-y-auto">
          <div className="max-w-[720px] px-4 py-3.5">
            {stripLeadingPlanTitle(text).trim() ? (
              <Markdown text={stripLeadingPlanTitle(text)} className="text-[13px]" />
            ) : (
              <p className="text-muted-foreground text-xs">{tr("No body yet. Click the edit button at the top right to write the plan and its ## Steps.")}</p>
            )}
          </div>

          <div className="border-divider border-t px-4 py-3">
            <div className="mb-2 flex items-center gap-2 text-xs">
              <span className="font-semibold text-foreground">{tr("Project to-dos under this plan")}</span>
              <span className="font-mono text-[11px] text-muted-foreground tabular-nums">
                {doneInPlan}/{planTodos.length}
              </span>
            </div>
            {!readOnly && (
              <div className="mb-2 flex items-center gap-1.5 rounded-lg border border-input bg-card ps-2.5 pe-1 py-0.5 focus-within:border-ring">
                <input
                  type="text"
                  value={newTodoText}
                  onChange={(e) => setNewTodoText(e.target.value)}
                  onKeyDown={(e) => {
                    if (isComposing(e.nativeEvent)) return;
                    if (e.key === "Enter") {
                      e.preventDefault();
                      void addPlanTodo();
                    }
                  }}
                  placeholder={tr("Add a to-do to this plan…")}
                  aria-label={tr("Add a to-do to this plan")}
                  className="h-6 min-w-0 flex-1 bg-transparent text-xs text-foreground outline-none placeholder:text-muted-foreground"
                />
                <Button type="button" size="xs" variant="ghost" disabled={!newTodoText.trim()} onClick={() => void addPlanTodo()}>{tr("Add")}</Button>
              </div>
            )}
            <div className="flex flex-col">
              {planTodos.map((t) => (
                <TodoRow
                  key={t.name}
                  nodeId={nodeId}
                  workspaceName={workspaceName}
                  session={session}
                  todo={t}
                  allTodos={allTodos}
                  plans={plans}
                  doneCount={doneTotal}
                  readOnly={readOnly}
                  onClearDone={() => void clearDone()}
                />
              ))}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

function PlanMenu({
  plan,
  text,
  session,
  pinned,
  readOnly,
  onTogglePin,
  onImprove,
  onOpenSession,
  onDelete,
}: {
  plan: Plan;
  text?: string;
  session?: Session;
  pinned: boolean;
  readOnly: boolean;
  onTogglePin: () => void;
  onImprove?: () => void;
  onOpenSession: () => void;
  onDelete: () => void;
}) {
  return (
    <Menu>
      <MenuTrigger
        aria-label={tr("More plan actions")}
        className="flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-accent hover:text-foreground data-popup-open:bg-accent"
      >
        <EllipsisIcon className="size-3.5" />
      </MenuTrigger>
      <MenuPopup align="end" className="w-48">
        {session && !readOnly && (
          <MenuItem onClick={onTogglePin}>
            {pinned ? <PinOffIcon /> : <PinIcon />}
            {pinned ? tr("Detach") : tr("Attach to this session")}
          </MenuItem>
        )}
        {onImprove && !readOnly && (
          <MenuItem onClick={onImprove}>
            <SparklesIcon />{tr("Improve in a new session")}</MenuItem>
        )}
        {plan.session && (
          <MenuItem onClick={onOpenSession}>
            <ArrowUpRightIcon />{tr("View linked session")}</MenuItem>
        )}
        <MenuItem onClick={() => void copyText(plan.path, tr("Plan file path copied"))}>
          <CopyIcon />{tr("Copy path")}</MenuItem>
        {text !== undefined && (
          <MenuItem onClick={() => void copyText(text, tr("Plan content copied"))}>
            <CopyIcon />{tr("Copy content")}</MenuItem>
        )}
        {!readOnly && (
          <>
            <MenuSeparator />
            <MenuItem variant="destructive" onClick={onDelete}>
              <Trash2Icon />{tr("Delete")}</MenuItem>
          </>
        )}
      </MenuPopup>
    </Menu>
  );
}
