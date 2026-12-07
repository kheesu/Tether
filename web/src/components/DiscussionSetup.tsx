import { ConnectError } from "@connectrpc/connect";
import { useNavigate } from "@tanstack/react-router";
import { AlertCircleIcon, CrownIcon, EllipsisIcon, PlusIcon, Trash2Icon, UsersIcon } from "lucide-react";
import { useEffect, useMemo, useState } from "react";

import type { Agent } from "@trizano/proto/node/v1/agent";
import type { DiscussionGraph } from "@trizano/proto/node/v1/item";
import type { DiscussionMode, DiscussionModeInfo } from "@trizano/proto/node/v1/session";

import { AgentIcon } from "~/components/AgentIcon";
import { DiscussionModeCreateDialog, type CreateModeTab } from "~/components/DiscussionModeCreateDialog";
import { ideLink } from "~/components/ide/route";
import { closeFileTab } from "~/components/panes/files/FileEditor";
import { DiscussionGraphCard } from "~/components/session/timeline/DiscussionGraphCard";
import { Button } from "~/components/ui/button";
import { confirm } from "~/components/ui/confirm";
import { Menu, MenuItem, MenuPopup, MenuSeparator, MenuTrigger } from "~/components/ui/menu";
import {
  brokenModeEditTarget,
  defaultDiscussionForMode,
  maxParticipantsForMode,
  minParticipantsForMode,
  modeHasEditableRole,
  modeSourceLabel,
  pickDefaultRole,
  toDiscussionConfig,
  validateDiscussionParticipants,
  workspaceModeScriptPath,
  type DraftDiscussion,
  type DraftParticipant,
} from "~/lib/discussion";
import { cn } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { wsKey } from "~/state/panes";
import { acceptUnreviewedPaths, pendingReviewPaths, watchReview } from "~/state/review";
import { attempt } from "~/state/toast";
import { tr, trx } from "~/lib/i18n";

const PREVIEW_DEBOUNCE_MS = 400;

/**
 * Compact Claude-warm configuration surface for launching a multi-agent
 * discussion room from the New Session page.
 */
export function DiscussionSetup({
  nodeId,
  workspace,
  agents,
  modes,
  modesVersion,
  loading,
  selectedMode,
  value,
  onSelectMode,
  onChange,
  onModesChanged,
}: {
  nodeId: string | undefined;
  workspace: string | undefined;
  agents: Agent[];
  modes: DiscussionModeInfo[];
  modesVersion: number;
  loading: boolean;
  selectedMode: DiscussionMode | undefined;
  value: DraftDiscussion | null;
  onSelectMode: (mode: DiscussionMode) => void;
  onChange: (next: DraftDiscussion) => void;
  onModesChanged: () => void;
}) {
  const navigate = useNavigate();
  const enabledAgents = agents.filter((a) => a.unavailableReason === "");
  const editable = selectedMode ? modeHasEditableRole(selectedMode) : false;
  const minParticipants = selectedMode ? minParticipantsForMode(selectedMode) : 2;
  const maxParticipants = selectedMode ? maxParticipantsForMode(selectedMode) : null;
  const validationError =
    selectedMode && value ? validateDiscussionParticipants(selectedMode, value.participants) : null;

  const validModes = useMemo(
    () =>
      modes
        .filter((info): info is DiscussionModeInfo & { mode: DiscussionMode } => info.error === "" && info.mode !== undefined)
        .map((info) => info.mode),
    [modes],
  );
  const hasWorkspaceManifest = modes.some((m) => m.source === "workspace");

  const [createDialog, setCreateDialog] = useState<{ open: boolean; tab: CreateModeTab; template: string }>({
    open: false,
    tab: "agent",
    template: "",
  });

  const [preview, setPreview] = useState<{
    graph: DiscussionGraph | undefined;
    error: string | null;
    loading: boolean;
  }>({ graph: undefined, error: null, loading: false });

  const previewPayload = useMemo(
    () => (nodeId && workspace && value ? toDiscussionConfig(value) : null),
    [nodeId, workspace, value?.preset, value?.maxRounds, value?.chairId, value?.participants],
  );
  const previewKey = useMemo(
    () => (previewPayload ? JSON.stringify({ nodeId, workspace, modesVersion, discussion: previewPayload }) : ""),
    [nodeId, workspace, modesVersion, previewPayload],
  );

  // Keep the workspace's pending review list loaded so mode create/delete only auto-accepts newly touched files.
  useEffect(() => (nodeId && workspace ? watchReview(nodeId, workspace) : undefined), [nodeId, workspace]);

  // Clear stale preview when switching machine or workspace.
  useEffect(() => {
    setPreview({ graph: undefined, error: null, loading: false });
  }, [nodeId, workspace]);

  // Debounce PreviewDiscussion requests by 400ms while preserving the previous graph during loads.
  useEffect(() => {
    if (!previewKey || !nodeId || !workspace || !previewPayload) {
      setPreview({ graph: undefined, error: null, loading: false });
      return;
    }
    let cancelled = false;
    setPreview((prev) => ({ ...prev, loading: true }));
    const timer = setTimeout(() => {
      void nodeApi(nodeId)
        .sessions.previewDiscussion({ workspace, discussion: previewPayload })
        .then((res) => {
          if (cancelled) return;
          setPreview({ graph: res.graph!, error: null, loading: false });
        })
        .catch((err) => {
          if (cancelled) return;
          setPreview((prev) => ({ ...prev, error: ConnectError.from(err).rawMessage, loading: false }));
        });
    }, PREVIEW_DEBOUNCE_MS);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [previewKey]);

  const switchMode = (mode: DiscussionMode) => {
    onSelectMode(mode);
    const fresh = defaultDiscussionForMode(mode, agents);
    onChange({ ...fresh, title: value?.title ?? "" });
  };

  const updateParticipant = (idx: number, patch: Partial<DraftParticipant>) => {
    if (!value) return;
    const next = value.participants.map((p, i) => (i === idx ? { ...p, ...patch } : p));
    onChange({ ...value, participants: next });
  };

  const addParticipant = () => {
    if (!selectedMode || !value) return;
    const nextIdx = value.participants.length;
    const picked = enabledAgents[nextIdx % Math.max(enabledAgents.length, 1)];
    const roleCounts = new Map<string, number>();
    for (const p of value.participants) roleCounts.set(p.role, (roleCounts.get(p.role) ?? 0) + 1);
    const defaultRole = pickDefaultRole(selectedMode.roles, roleCounts);
    const id = `p${nextIdx + 1}`;
    const baseName = picked?.title ?? picked?.id ?? tr("Participant {0}", nextIdx + 1);
    const existingCount = value.participants.filter((p) => p.agent === picked?.id).length;
    onChange({
      ...value,
      participants: [
        ...value.participants,
        {
          id,
          name: existingCount > 0 ? `${baseName} #${existingCount + 1}` : baseName,
          agent: picked?.id ?? "",
          model: picked?.defaultModel ?? "",
          role: defaultRole,
        },
      ],
    });
  };

  const removeParticipant = (idx: number) => {
    if (!value || value.participants.length <= minParticipants) return;
    const removed = value.participants[idx];
    const next = value.participants.filter((_, i) => i !== idx);
    const chairId = removed && value.chairId === removed.id ? (next[0]?.id ?? "") : value.chairId;
    onChange({ ...value, participants: next, chairId });
  };

  const overrideMode = async (mode: DiscussionMode, fromUser: boolean) => {
    if (!nodeId || !workspace) return;
    const name = mode.title || mode.id;
    const yes = await confirm(
      fromUser
        ? {
            title: tr("Copy into this repo to edit"),
            description: tr("Creates a copy of the user-level mode \"{0}\" in this repo's .trizano/, replacing the user-level version in this repo. Later changes to the user-level version won't reach the copy; delete the copy to go back to the user-level version. Existing discussion rooms are unaffected.", name),
            action: tr("Create and edit"),
          }
        : {
            title: tr("Customize this mode"),
            description: tr("Creates an override copy of \"{0}\" in this repo's .trizano/. Later updates to the built-in mode won't be merged automatically; you can \"Restore default\" at any time. Existing discussion rooms are unaffected.", name),
            action: tr("Create and edit"),
          },
    );
    if (!yes) return;
    const res = await attempt(tr("Couldn't create the override copy"), async () => {
      const pendingBefore = await pendingReviewPaths(nodeId, workspace);
      const created = await nodeApi(nodeId).sessions.createDiscussionMode({ workspace, from: mode.id, override: true });
      await acceptUnreviewedPaths(nodeId, workspace, pendingBefore, [created.manifestPath, created.scriptPath]);
      return created;
    });
    if (!res) return;
    onModesChanged();
    void navigate(ideLink(nodeId, workspace, undefined, { file: res.scriptPath, mode: res.id }));
  };

  const restoreDefaultMode = async (mode: DiscussionMode) => {
    if (!nodeId || !workspace) return;
    const yes = await confirm({
      title: tr("Restore default"),
      description: tr("Removes the override of \"{0}\" from .trizano/discussion-modes.json and restores the built-in version. Existing discussion rooms are unaffected.", mode.title || mode.id),
      action: tr("Restore default"),
      destructive: true,
    });
    if (!yes) return;
    const res = await attempt(tr("Couldn't restore the default"), async () => {
      const pendingBefore = await pendingReviewPaths(nodeId, workspace);
      const deleted = await nodeApi(nodeId).sessions.deleteDiscussionMode({ workspace, id: mode.id });
      await acceptUnreviewedPaths(nodeId, workspace, pendingBefore, deleted.paths);
      return deleted;
    });
    if (!res) return;
    await closeRemovedTabs(res.paths);
    onModesChanged();
  };

  // The node removes the script, and the manifest too once the workspace has no mode left: close their editor tabs.
  const closeRemovedTabs = async (paths: readonly string[]) => {
    const lastWorkspaceMode = modes.filter((m) => m.source === "workspace").length === 1;
    for (const p of paths) {
      if (p.endsWith(".star") || lastWorkspaceMode) await closeFileTab(wsKey(nodeId!, workspace!), p);
    }
  };

  const deleteCustomMode = async (mode: DiscussionMode) => {
    if (!nodeId || !workspace) return;
    const yes = await confirm({
      title: tr("Delete mode"),
      description: tr("Deletes \"{0}\" and its unreferenced script files from .trizano/discussion-modes.json. Existing discussion rooms are unaffected.", mode.title || mode.id),
      action: tr("Delete"),
      destructive: true,
    });
    if (!yes) return;
    const res = await attempt(tr("Couldn't delete the mode"), async () => {
      const pendingBefore = await pendingReviewPaths(nodeId, workspace);
      const deleted = await nodeApi(nodeId).sessions.deleteDiscussionMode({ workspace, id: mode.id });
      await acceptUnreviewedPaths(nodeId, workspace, pendingBefore, deleted.paths);
      return deleted;
    });
    if (!res) return;
    await closeRemovedTabs(res.paths);
    onModesChanged();
  };

  return (
    <div className="surface-card mb-3 rounded-card border border-clay/25 bg-card/85 p-3.5 shadow-xs">
      <div className="flex flex-wrap items-center justify-between gap-2 pb-2.5">
        <div className="flex items-center gap-2">
          <span className="inline-flex size-6 items-center justify-center rounded-lg bg-clay/12 text-clay">
            <UsersIcon className="size-3.5" />
          </span>
          <span className="font-medium text-foreground text-sm">{tr("Multi-agent discussion room")}</span>
          {selectedMode && (
            <span
              className={cn(
                "rounded-full px-2 py-0.5 text-[11px]",
                editable
                  ? "border border-amber-500/35 bg-amber-500/12 text-amber-700 dark:text-amber-300"
                  : "bg-clay/10 text-clay",
              )}
            >
              {editable ? tr("Can write") : tr("All read-only")}
            </span>
          )}
        </div>
      </div>

      {loading && modes.length === 0 ? (
        <p className="py-3 text-center text-muted-foreground text-xs">{tr("Loading discussion modes…")}</p>
      ) : (
        <div className="mb-3 grid grid-cols-1 gap-1.5 sm:grid-cols-2">
          {modes.map((info, idx) => {
            const broken = info.error !== "";
            const mode = info.mode;
            const active = !broken && mode !== undefined && mode.id === selectedMode?.id;
            const canEdit = !broken && mode !== undefined && modeHasEditableRole(mode);
            const title = mode?.title || mode?.id || info.path || tr("Couldn't parse the manifest");
            const customized = info.source === "workspace" && info.overridesBuiltin;
            return (
              <div
                key={`${info.source}:${mode?.id ?? ""}:${idx}`}
                className={cn(
                  "group relative flex flex-col rounded-lg border transition-colors",
                  broken
                    ? "border-border/60 bg-muted/40 opacity-75"
                    : active
                      ? "border-clay/50 bg-clay/10"
                      : "border-border/80 bg-background/60 hover:bg-accent",
                )}
              >
                <button
                  type="button"
                  disabled={broken}
                  onClick={() => {
                    if (!broken && mode) switchMode(mode);
                  }}
                  className={cn(
                    "flex w-full flex-1 flex-col items-start gap-1 px-2.5 py-2 text-left outline-none",
                    !broken && nodeId && workspace && "pe-8",
                    broken ? "cursor-not-allowed" : "cursor-pointer",
                  )}
                >
                  <div className="flex w-full flex-wrap items-center gap-1.5">
                    <span
                      className={cn(
                        "font-medium text-xs",
                        broken ? "text-muted-foreground" : active ? "text-clay" : "text-foreground",
                      )}
                    >
                      {title}
                    </span>
                    <span
                      className={cn(
                        "rounded-full border px-1.5 py-0.5 text-[10px]",
                        customized
                          ? "border-clay/35 bg-clay/10 text-clay"
                          : "border-border/80 bg-background/70 text-muted-foreground",
                      )}
                    >
                      {modeSourceLabel(info.source, info.overridesBuiltin)}
                    </span>
                    {canEdit && (
                      <span className="rounded-full border border-amber-500/35 bg-amber-500/12 px-1.5 py-0.5 text-[10px] text-amber-700 dark:text-amber-300">{tr("Can write")}</span>
                    )}
                  </div>
                  {broken ? (
                    <p className="flex items-start gap-1 break-all text-[11px] text-destructive">
                      <AlertCircleIcon className="mt-0.5 size-3 shrink-0" />
                      <span>{info.error}</span>
                    </p>
                  ) : (
                    mode?.description && (
                      <p className="line-clamp-2 text-[11px] text-muted-foreground">{mode.description}</p>
                    )
                  )}
                </button>

                {broken && info.source === "workspace" && nodeId && workspace && (
                  <div className="px-2.5 pb-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="chip"
                      onClick={() => {
                        const target = brokenModeEditTarget(info.error);
                        void navigate(
                          ideLink(nodeId, workspace, undefined, {
                            file: target.file,
                            line: target.line,
                            mode: mode?.id || undefined,
                          }),
                        );
                      }}
                      className="h-6 border-destructive/35 px-2 text-destructive text-[11px] hover:bg-destructive/10"
                    >{tr("Fix in IDE")}</Button>
                  </div>
                )}

                {!broken && mode && nodeId && workspace && (
                  <div className="absolute end-1.5 top-1.5">
                    <Menu>
                      <MenuTrigger
                        aria-label={tr("{0} more actions", title)}
                        className={cn(
                          "flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground outline-none transition-opacity hover:bg-accent hover:text-foreground focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent data-popup-open:text-foreground data-popup-open:opacity-100",
                          active ? "opacity-90" : "opacity-40 group-hover:opacity-100",
                        )}
                      >
                        <EllipsisIcon className="size-3.5" />
                      </MenuTrigger>
                      <MenuPopup align="end" className="w-48">
                        {info.source === "builtin" && (
                          <>
                            <MenuItem onClick={() => void overrideMode(mode, false)}>{tr("Customize this mode")}</MenuItem>
                            <MenuItem
                              onClick={() =>
                                setCreateDialog({ open: true, tab: "manual", template: mode.id })
                              }
                            >{tr("New mode based on this")}</MenuItem>
                          </>
                        )}
                        {info.source === "workspace" && (
                          <>
                            <MenuItem
                              onClick={() =>
                                void navigate(
                                  ideLink(nodeId, workspace, undefined, {
                                    file: workspaceModeScriptPath(mode.script),
                                    mode: mode.id,
                                  }),
                                )
                              }
                            >{tr("Edit in IDE")}</MenuItem>
                            <MenuItem
                              onClick={() =>
                                setCreateDialog({ open: true, tab: "manual", template: mode.id })
                              }
                            >{tr("New mode based on this")}</MenuItem>
                            <MenuSeparator />
                            {info.overridesBuiltin ? (
                              <MenuItem variant="destructive" onClick={() => void restoreDefaultMode(mode)}>{tr("Restore default")}</MenuItem>
                            ) : (
                              <MenuItem variant="destructive" onClick={() => void deleteCustomMode(mode)}>{tr("Delete mode")}</MenuItem>
                            )}
                          </>
                        )}
                        {info.source === "user" && (
                          <>
                            <MenuItem onClick={() => void overrideMode(mode, true)}>{tr("Copy into this repo to edit")}</MenuItem>
                            <MenuSeparator />
                            <p className="px-2 py-1 text-[11px] text-muted-foreground">{tr("User-level config is outside the workspace")}</p>
                          </>
                        )}
                      </MenuPopup>
                    </Menu>
                  </div>
                )}
              </div>
            );
          })}

          <button
            type="button"
            disabled={!nodeId || !workspace}
            title={!workspace ? tr("Choose a workspace first") : undefined}
            onClick={() => setCreateDialog({ open: true, tab: "agent", template: "" })}
            className={cn(
              "flex flex-col items-start justify-center gap-1 rounded-lg border border-dashed px-2.5 py-2 text-left transition-colors",
              nodeId && workspace
                ? "cursor-pointer border-border/80 bg-background/40 hover:border-clay/50 hover:bg-clay/5"
                : "cursor-not-allowed border-border/60 bg-muted/30 opacity-60",
            )}
          >
            <span className="inline-flex items-center gap-1.5 font-medium text-foreground text-xs">
              <PlusIcon className="size-3.5 text-clay" />
              <span>{tr("New custom mode")}</span>
            </span>
            <span className="text-[11px] text-muted-foreground">
              {workspace ? tr("Have an agent write it, or create it by hand in the IDE") : tr("Choose a workspace first")}
            </span>
          </button>
        </div>
      )}

      {selectedMode && value && (
        <>
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <input
              type="text"
              value={value.title}
              onChange={(e) => onChange({ ...value, title: e.target.value })}
              placeholder={tr("Discussion title (leave empty to name it after the first topic)")}
              className="min-w-44 flex-1 rounded-lg border border-border/80 bg-background/70 px-2.5 py-1 text-foreground text-xs outline-none placeholder:text-placeholder focus:border-clay/50"
            />
            <label className="inline-flex items-center gap-1.5 rounded-lg border border-border/80 bg-background/70 px-2.5 py-1 text-muted-foreground text-xs">
              <span>{tr("Round limit")}</span>
              <input
                type="number"
                min={1}
                max={Math.max(16, selectedMode.defaults!.maxRounds)}
                value={value.maxRounds}
                onChange={(e) => {
                  const cap = Math.max(16, selectedMode.defaults!.maxRounds);
                  const n = Math.max(1, Math.min(cap, Number(e.target.value) || 1));
                  onChange({ ...value, maxRounds: n });
                }}
                className="w-10 bg-transparent text-center font-mono text-foreground outline-none"
              />
            </label>
          </div>

          <div className="space-y-1.5">
            {value.participants.map((p, idx) => {
              const ag = enabledAgents.find((a) => a.id === p.agent);
              const isChair = value.chairId === p.id;
              return (
                <div
                  key={p.id}
                  className="flex flex-wrap items-center gap-1.5 rounded-lg border border-border/70 bg-background/60 px-2 py-1.5 text-xs"
                >
                  <button
                    type="button"
                    title={isChair ? tr("Current chair (writes the summary)") : tr("Make chair")}
                    onClick={() => onChange({ ...value, chairId: p.id })}
                    className={cn(
                      "inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md transition-colors",
                      isChair
                        ? "bg-clay/15 text-clay"
                        : "text-muted-foreground/45 hover:bg-accent hover:text-foreground",
                    )}
                  >
                    <CrownIcon className="size-3.5" />
                  </button>

                  <AgentIcon agent={p.agent} className="size-4 shrink-0" />

                  <select
                    aria-label={tr("Participant {0} agent", idx + 1)}
                    value={p.agent}
                    onChange={(e) => {
                      const nextAgent = enabledAgents.find((a) => a.id === e.target.value);
                      updateParticipant(idx, {
                        agent: e.target.value,
                        model: nextAgent?.defaultModel ?? "",
                        name: nextAgent?.title ?? e.target.value,
                      });
                    }}
                    className="rounded-md border border-border/70 bg-card px-2 py-1 text-foreground text-xs outline-none focus:border-clay/50"
                  >
                    {enabledAgents.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.title}
                      </option>
                    ))}
                  </select>

                  <select
                    aria-label={tr("Participant {0} model", idx + 1)}
                    value={p.model}
                    onChange={(e) => updateParticipant(idx, { model: e.target.value })}
                    className="max-w-40 truncate rounded-md border border-border/70 bg-card px-2 py-1 text-foreground text-xs outline-none focus:border-clay/50"
                  >
                    <option value="">{tr("Default model")}</option>
                    {(ag?.models ?? []).map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.title || m.id}
                      </option>
                    ))}
                  </select>

                  <select
                    aria-label={tr("Participant {0} role", idx + 1)}
                    value={p.role}
                    onChange={(e) => updateParticipant(idx, { role: e.target.value })}
                    className="rounded-md border border-border/70 bg-card px-2 py-1 text-foreground text-xs outline-none focus:border-clay/50"
                  >
                    {selectedMode.roles.map((r) => (
                      <option key={r.id} value={r.id}>
                        {r.canEdit ? tr("{0} (can write)", r.label || r.id) : r.label || r.id}
                      </option>
                    ))}
                  </select>

                  <input
                    type="text"
                    aria-label={tr("Participant {0} name", idx + 1)}
                    value={p.name}
                    onChange={(e) => updateParticipant(idx, { name: e.target.value })}
                    placeholder={tr("Display name (for @)")}
                    className="min-w-24 flex-1 rounded-md border border-border/70 bg-card px-2 py-1 text-foreground text-xs outline-none focus:border-clay/50"
                  />

                  {value.participants.length > minParticipants && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label={tr("Remove participant")}
                      onClick={() => removeParticipant(idx)}
                      className="size-6 shrink-0 text-muted-foreground hover:text-destructive"
                    >
                      <Trash2Icon className="size-3.5" />
                    </Button>
                  )}
                </div>
              );
            })}
          </div>

          {validationError && (
            <p className="mt-2 text-[11px] text-destructive">{validationError}</p>
          )}

          <div className="mt-2.5 flex items-center justify-between gap-2">
            <span className="text-[11px] text-muted-foreground">{trx("Click a crown to pick the chair · {0} participants", value.participants.length)}</span>
            {(maxParticipants === null || value.participants.length < maxParticipants) && (
              <Button
                type="button"
                variant="outline"
                size="chip"
                onClick={addParticipant}
                disabled={enabledAgents.length === 0}
                className="gap-1 border-clay/30 text-clay hover:bg-clay/10"
              >
                <PlusIcon className="size-3" />
                <span>{tr("Add participant")}</span>
              </Button>
            )}
          </div>

          <DiscussionGraphCard
            graph={preview.graph}
            title={tr("Flow preview")}
            note={tr("Illustrative; the actual discussion decides")}
            buttonLabel={tr("View flow chart")}
            dialogTitle={tr("Flow preview (illustrative)")}
            error={preview.error}
            loading={preview.loading}
            className="mt-3 bg-background/60"
          />
        </>
      )}

      {nodeId && workspace && (
        <DiscussionModeCreateDialog
          open={createDialog.open}
          onOpenChange={(open) => setCreateDialog((prev) => ({ ...prev, open }))}
          initialTab={createDialog.tab}
          initialTemplate={createDialog.template}
          nodeId={nodeId}
          workspace={workspace}
          validModes={validModes}
          hasWorkspaceManifest={hasWorkspaceManifest}
          onCreated={onModesChanged}
        />
      )}
    </div>
  );
}
