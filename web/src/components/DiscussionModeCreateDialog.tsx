import { ConnectError } from "@connectrpc/connect";
import { useNavigate } from "@tanstack/react-router";
import { FileCode2Icon, SparklesIcon } from "lucide-react";
import { useState } from "react";

import type { DiscussionMode } from "@trizano/proto/node/v1/session";

import { ideLayout } from "~/components/ide/layout";
import { ideLink } from "~/components/ide/route";
import { Button } from "~/components/ui/button";
import {
  Dialog,
  DialogFooter,
  DialogHeader,
  DialogPanel,
  DialogPopup,
  DialogTitle,
} from "~/components/ui/dialog";
import { Input } from "~/components/ui/input";
import { WORKSPACE_MANIFEST_PATH, buildAuthorModePrompt } from "~/lib/discussion";
import { cn } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { updateDraft } from "~/state/drafts";
import { wsKey } from "~/state/panes";
import { acceptUnreviewedPaths, pendingReviewPaths } from "~/state/review";
import { tr } from "~/lib/i18n";

export type CreateModeTab = "agent" | "manual";

function defaultModeId(templateId: string, modes: readonly DiscussionMode[]): string {
  const base = templateId ? `${templateId}-custom` : "my-mode";
  const taken = new Set(modes.map((m) => m.id));
  let id = base;
  for (let n = 2; taken.has(id); n++) id = `${base}-${n}`;
  return id;
}

export function DiscussionModeCreateDialog({
  open,
  onOpenChange,
  initialTab,
  initialTemplate,
  nodeId,
  workspace,
  validModes,
  hasWorkspaceManifest,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  initialTab: CreateModeTab;
  initialTemplate: string;
  nodeId: string;
  workspace: string;
  validModes: readonly DiscussionMode[];
  hasWorkspaceManifest: boolean;
  onCreated: () => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{tr("New discussion mode")}</DialogTitle>
        </DialogHeader>
        {open && (
          <CreateModeForm
            key={`${initialTab}:${initialTemplate}`}
            initialTab={initialTab}
            initialTemplate={initialTemplate}
            nodeId={nodeId}
            workspace={workspace}
            validModes={validModes}
            hasWorkspaceManifest={hasWorkspaceManifest}
            onCancel={() => onOpenChange(false)}
            onCreated={onCreated}
          />
        )}
      </DialogPopup>
    </Dialog>
  );
}

function CreateModeForm({
  initialTab,
  initialTemplate,
  nodeId,
  workspace,
  validModes,
  hasWorkspaceManifest,
  onCancel,
  onCreated,
}: {
  initialTab: CreateModeTab;
  initialTemplate: string;
  nodeId: string;
  workspace: string;
  validModes: readonly DiscussionMode[];
  hasWorkspaceManifest: boolean;
  onCancel: () => void;
  onCreated: () => void;
}) {
  const navigate = useNavigate();
  const [tab, setTab] = useState<CreateModeTab>(initialTab);

  // Agent authoring tab state
  const [description, setDescription] = useState("");

  // Manual template tab state
  const [template, setTemplate] = useState(initialTemplate);
  const [title, setTitle] = useState("");
  const [modeId, setModeId] = useState(() => defaultModeId(initialTemplate, validModes));
  const [idTouched, setIdTouched] = useState(false);
  const [creating, setCreating] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleTemplateChange = (nextTemplate: string) => {
    setTemplate(nextTemplate);
    if (!idTouched || modeId === defaultModeId(template, validModes)) {
      setModeId(defaultModeId(nextTemplate, validModes));
      setIdTouched(false);
    }
    setError(null);
  };

  const startWithAgent = () => {
    const trimmed = description.trim();
    if (!trimmed) return;
    const prompt = buildAuthorModePrompt(trimmed);
    updateDraft(`ide-new:${wsKey(nodeId, workspace)}`, (d) => ({ ...d, text: prompt }));
    ideLayout.set({ aux: true });
    onCancel();
    void navigate(
      ideLink(
        nodeId,
        workspace,
        undefined,
        hasWorkspaceManifest ? { file: WORKSPACE_MANIFEST_PATH } : undefined,
      ),
    );
  };

  const createManually = async () => {
    const trimmedId = modeId.trim();
    const trimmedTitle = title.trim();
    if (!trimmedId || !trimmedTitle || creating) return;
    setCreating(true);
    setError(null);
    try {
      const pendingBefore = await pendingReviewPaths(nodeId, workspace);
      const res = await nodeApi(nodeId).sessions.createDiscussionMode({
        workspace,
        from: template,
        override: false,
        id: trimmedId,
        title: trimmedTitle,
      });
      await acceptUnreviewedPaths(nodeId, workspace, pendingBefore, [res.manifestPath, res.scriptPath]);
      onCreated();
      onCancel();
      void navigate(ideLink(nodeId, workspace, undefined, { file: res.scriptPath, mode: res.id }));
    } catch (err) {
      setError(ConnectError.from(err).rawMessage);
    } finally {
      setCreating(false);
    }
  };

  return (
    <>
      <DialogPanel className="flex flex-col gap-4">
        <div className="grid grid-cols-2 gap-1 rounded-lg border border-border/80 bg-muted/50 p-1 text-xs">
          <button
            type="button"
            onClick={() => setTab("agent")}
            className={cn(
              "inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-md px-2.5 py-1.5 font-medium transition-colors",
              tab === "agent"
                ? "bg-background text-foreground shadow-xs"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            <SparklesIcon className="size-3.5 text-clay" />
            <span>{tr("Have an agent write it")}</span>
          </button>
          <button
            type="button"
            onClick={() => setTab("manual")}
            className={cn(
              "inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-md px-2.5 py-1.5 font-medium transition-colors",
              tab === "manual"
                ? "bg-background text-foreground shadow-xs"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            <FileCode2Icon className="size-3.5" />
            <span>{tr("Create from a template")}</span>
          </button>
        </div>

        {tab === "agent" ? (
          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-foreground text-xs">{tr("Discussion flow description")}</span>
            <textarea
              rows={4}
              autoFocus
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder={tr("Describe the discussion flow you want, e.g. a red/blue security exercise, a three-round design review…")}
              className="w-full resize-none rounded-lg border border-input bg-background px-3 py-2 text-foreground text-sm outline-none placeholder:text-muted-foreground focus:border-ring dark:bg-input/32"
            />
          </label>
        ) : (
          <form
            id="create-discussion-mode-form"
            className="flex flex-col gap-3"
            onSubmit={(e) => {
              e.preventDefault();
              void createManually();
            }}
          >
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-foreground text-xs">{tr("Template")}</span>
              <select
                value={template}
                onChange={(e) => handleTemplateChange(e.target.value)}
                className="h-9 rounded-lg border border-input bg-background px-2.5 text-foreground text-sm outline-none focus:border-ring dark:bg-input/32"
              >
                <option value="">{tr("Blank skeleton")}</option>
                {validModes.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.title}
                  </option>
                ))}
              </select>
            </label>

            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-foreground text-xs">{tr("Mode name")}</span>
              <Input
                autoFocus
                value={title}
                onChange={(e) => {
                  setTitle(e.target.value);
                  setError(null);
                }}
                placeholder={tr("e.g. Red/blue security exercise")}
              />
            </label>

            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-foreground text-xs">{tr("Mode ID")}</span>
              <Input
                value={modeId}
                onChange={(e) => {
                  setModeId(e.target.value);
                  setIdTouched(true);
                  setError(null);
                }}
                placeholder={defaultModeId(template, validModes)}
                className="font-mono"
              />
            </label>

            <p className="text-muted-foreground text-xs">{tr("Files are written to this repo's .trizano/")}</p>

            {error && <p className="text-destructive text-xs">{error}</p>}
          </form>
        )}
      </DialogPanel>

      <DialogFooter>
        <Button type="button" variant="ghost" onClick={onCancel}>{tr("Cancel")}</Button>
        {tab === "agent" ? (
          <Button type="button" disabled={description.trim() === ""} onClick={startWithAgent}>{tr("Open the IDE to write it")}</Button>
        ) : (
          <Button
            type="submit"
            form="create-discussion-mode-form"
            disabled={creating || title.trim() === "" || modeId.trim() === ""}
          >
            {creating ? tr("Creating…") : tr("Create and open in IDE")}
          </Button>
        )}
      </DialogFooter>
    </>
  );
}
