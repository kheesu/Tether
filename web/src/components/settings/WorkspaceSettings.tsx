import { timestampMs } from "@bufbuild/protobuf/wkt";
import { PencilIcon, Trash2Icon } from "lucide-react";
import { useState } from "react";

import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { ScriptDialog } from "~/components/session/ScriptDialog";
import { Button } from "~/components/ui/button";
import { confirm } from "~/components/ui/confirm";
import { Hint } from "~/components/ui/hint";
import { Input } from "~/components/ui/input";
import { editorOf, openIn, useCanOpenIn } from "~/lib/openIn";
import { getSetting, useSetting } from "~/lib/settings";
import { isComposing } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { useAppStore } from "~/state/store";
import { attempt } from "~/state/toast";

import { tildePath, useOnlineNodes } from "./nodes";
import { SettingsEmpty, SettingsRow, SettingsSection } from "./SettingsSection";
import { tr, trx } from "~/lib/i18n";

export function WorkspaceSettings() {
  const online = useOnlineNodes();
  return (
    <div id="workspaces" className="flex scroll-my-6 flex-col gap-8">
      {online.length === 0 ? <SettingsEmpty>{tr("No machines online")}</SettingsEmpty> : online.map((id) => <NodeWorkspaces key={id} nodeId={id} />)}
    </div>
  );
}

function NodeWorkspaces({ nodeId }: { nodeId: string }) {
  const data = useAppStore((s) => s.nodes[nodeId]!);
  const workspaces = Object.values(data.workspaces).sort((a, b) => timestampMs(a.createTime!) - timestampMs(b.createTime!));
  return (
    <SettingsSection title={data.node.title}>
      {workspaces.length === 0 ? (
        <SettingsEmpty>{tr("No workspaces yet")}</SettingsEmpty>
      ) : (
        workspaces.map((ws) => <WorkspaceRow key={ws.name} nodeId={nodeId} workspace={ws} />)
      )}
    </SettingsSection>
  );
}

function WorkspaceRow({ nodeId, workspace }: { nodeId: string; workspace: Workspace }) {
  const node = useAppStore((s) => s.nodes[nodeId]!.node);
  const editor = editorOf(useSetting("editor"));
  const canOpenIn = useCanOpenIn();
  const [renaming, setRenaming] = useState(false);
  const [editingScripts, setEditingScripts] = useState(false);
  const api = nodeApi(nodeId).workspaces;

  const rename = (title: string) => {
    setRenaming(false);
    if (title && title !== workspace.title) void attempt(tr("Couldn't rename the workspace"), () => api.updateWorkspace({ name: workspace.name, title }));
  };

  const remove = async () => {
    const yes =
      !getSetting("confirmDelete") ||
      (await confirm({
        title: tr("Delete workspace \"{0}\"?", workspace.title),
        description: tr("It's only removed from the list; the directory and its files aren't touched. Workspaces with sessions or terminals can't be deleted."),
        action: tr("Delete"),
        destructive: true,
      }));
    if (yes) void attempt(tr("Couldn't delete the workspace"), () => api.deleteWorkspace({ name: workspace.name }));
  };

  return (
    <SettingsRow
      id={`workspace-${nodeId}-${workspace.name.slice("workspaces/".length)}`}
      title={
        renaming ? (
          // Enter or leaving keeps the name; Esc drops it, and leaves the dialog open.
          <Input
            autoFocus
            defaultValue={workspace.title}
            aria-label={tr("Workspace name")}
            className="h-7 w-full sm:w-64"
            onFocus={(e) => e.currentTarget.select()}
            onBlur={(e) => rename(e.currentTarget.value.trim())}
            onKeyDown={(e) => {
              if (isComposing(e.nativeEvent)) return;
              if (e.key === "Enter") e.currentTarget.blur();
              if (e.key !== "Escape") return;
              e.stopPropagation();
              setRenaming(false);
            }}
          />
        ) : (
          <>
            {workspace.title}
            <Hint label={tr("Rename")}>
              <Button variant="ghost" size="icon-xs" className="size-5 text-muted-foreground sm:size-5" aria-label={tr("Rename")} onClick={() => setRenaming(true)}>
                <PencilIcon className="size-3" />
              </Button>
            </Hint>
          </>
        )
      }
      description={<span className="font-mono">{tildePath(workspace.path, node.info?.homeDir)}</span>}
      control={
        <>
          <Button size="xs" variant="outline" onClick={() => setEditingScripts(true)}>{trx("Scripts ({0})", workspace.scripts.length)}</Button>
          {canOpenIn && (
            <Button size="xs" variant="outline" onClick={() => openIn(editor.id, node, workspace.path, { directory: true })}>
              <editor.icon className="size-3.5" />{trx("Open in {0}", editor.title)}</Button>
          )}
          <Hint label={tr("Delete workspace")}>
            <Button size="icon-xs" variant="ghost" className="text-muted-foreground" aria-label={tr("Delete workspace")} onClick={() => void remove()}>
              <Trash2Icon />
            </Button>
          </Hint>
          <ScriptDialog nodeId={nodeId} workspace={workspace} open={editingScripts} onOpenChange={setEditingScripts} />
        </>
      }
    />
  );
}
