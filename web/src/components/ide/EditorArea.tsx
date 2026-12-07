// The IDE window's editor group: the open files as tabs, the open file's
// path, and the file in the editor; with none open, the shortcuts to start
// from, as VS Code's empty editor shows them.

import { EllipsisIcon, LocateFixedIcon, WrapTextIcon } from "lucide-react";
import { useMemo } from "react";

import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { DiscussionModePreviewBar } from "~/components/ide/DiscussionModePreviewBar";
import { ideLayout } from "~/components/ide/layout";
import { FileBreadcrumb } from "~/components/panes/files/FileBreadcrumb";
import { FileMenuItems } from "~/components/panes/files/FileMenuItems";
import { FileTabs } from "~/components/panes/files/FileTabs";
import { RunButton } from "~/components/panes/files/RunButton";
import { closeFileTab, ExternalPath, OpenFile, saveFile, useEditsFile } from "~/components/panes/files/FileEditor";
import { filesView } from "~/components/panes/files/files";
import { Hint } from "~/components/ui/hint";
import { Kbd } from "~/components/ui/kbd";
import { Menu, MenuCheckboxItem, MenuPopup, MenuSeparator, MenuTrigger } from "~/components/ui/menu";
import { isIdeSettingsPath } from "~/lib/ideSettings";
import { keysOf, useCommand } from "~/lib/keybindings";
import { isExternalPath } from "~/lib/paths";
import { setSetting, useSetting } from "~/lib/settings";
import { cn } from "~/lib/utils";
import { panes, useFiles, useFollowAgent, wsKey } from "~/state/panes";
import type { ReviewEntry } from "~/state/review";
import { tr } from "~/lib/i18n";

const HINTS: { title: string; keys: string }[] = [
  { title: tr("Go to file"), keys: keysOf("file.picker") },
  { title: tr("Command palette"), keys: keysOf("palette.toggle") },
  { title: tr("Toggle terminal"), keys: keysOf("pane.terminal") },
  { title: tr("Show/hide sidebar"), keys: keysOf("sidebar.toggle") },
  { title: tr("Add selection to chat"), keys: "mod+l" },
  { title: tr("Save file"), keys: keysOf("file.save") },
];

export function EditorArea(props: {
  nodeId: string;
  workspace: Workspace;
  /** The agent panel's session: quotes and "拒绝并说明原因" go to it, its agent is followed. */
  scope: string | undefined;
  worktreePath: string;
  review: ReviewEntry | undefined;
  editingPath: string | null;
  initialMode?: string;
  onCursor: (at: { path: string; line: number; column: number }) => void;
}) {
  const { nodeId, workspace, review } = props;
  const key = wsKey(nodeId, workspace.name);
  const files = useFiles(key);
  const reviewList = review?.review?.files ?? [];
  const reviewFiles = useMemo(() => new Map(reviewList.map((f) => [f.path, f])), [reviewList]);
  const edits = useEditsFile(files.active);
  useCommand("file.save", () => saveFile(key, files.active!), edits);

  const showInTree = (path: string) => {
    ideLayout.set({ view: "files", sidebar: true });
    requestAnimationFrame(() => filesView.reveal(key, path, path !== files.active));
  };

  return (
    <section aria-label={tr("Editor")} className="flex min-h-0 min-w-0 flex-1 flex-col bg-background">
      {files.tabs.length > 0 && (
        <div className="flex h-9 shrink-0 items-center gap-1 border-divider border-b bg-sidebar ps-1 pe-1.5">
          <FileTabs
            wsKey={key}
            tabs={files.tabs}
            active={files.active}
            editingPath={props.editingPath}
            reviewFiles={reviewFiles}
            onSelect={(path) => panes.selectFile(key, path)}
            onClose={(path) => void closeFileTab(key, path)}
          />
          {files.active && !isExternalPath(files.active) && !isIdeSettingsPath(files.active) && (
            <RunButton nodeId={nodeId} scope={props.scope ?? `ide:${key}`} workspace={workspace} path={files.active} active />
          )}
          {props.scope !== undefined && <FollowToggle scope={props.scope} />}
        </div>
      )}
      {files.active ? (
        <>
          <div className="flex h-6 shrink-0 items-center gap-1 ps-2.5 pe-1">
            {isIdeSettingsPath(files.active) ? (
              <div className="flex min-w-0 items-center gap-2" title={files.active}>
                <span className="shrink-0 rounded-md border border-border bg-accent/60 px-1.5 py-0.5 text-[11px] text-muted-foreground">{tr("Device settings")}</span>
                <span className="min-w-0 truncate text-[13px] text-subtle">settings.json</span>
              </div>
            ) : isExternalPath(files.active) ? (
              <ExternalPath path={files.active} worktree={props.worktreePath} />
            ) : (
              <FileBreadcrumb path={files.active} workspaceTitle={workspace.title} onPick={showInTree} />
            )}
            <FileMenu nodeId={nodeId} workspace={workspace} path={files.active} line={files.line} />
          </div>
          <DiscussionModePreviewBar
            nodeId={nodeId}
            workspace={workspace}
            wsKey={key}
            path={files.active}
            initialMode={props.initialMode}
          />
          <div className="relative min-h-0 flex-1">
            <OpenFile
              nodeId={nodeId}
              workspace={workspace}
              files={{ ...files, active: files.active }}
              scope={props.scope}
              review={review}
              source={files.line !== undefined}
              onOpen={(path, line) => panes.showFile(key, path, line)}
              onUserEdit={() => props.scope !== undefined && panes.setFollowAgent(props.scope, false)}
              onCursor={(line, column) => props.onCursor({ path: files.active!, line, column })}
            />
          </div>
        </>
      ) : (
        <div className="flex flex-1 flex-col items-center justify-center gap-6 text-muted-foreground text-[13px]">
          <img src="/favicon.svg" alt="" className="size-20 opacity-15 grayscale" />
          <dl className="grid grid-cols-[auto_auto] items-center gap-x-6 gap-y-2.5">
            {HINTS.map((h) => (
              <div key={h.title} className="contents">
                <dt className="text-end">{h.title}</dt>
                <dd>
                  <Kbd keys={h.keys} />
                </dd>
              </div>
            ))}
          </dl>
        </div>
      )}
    </section>
  );
}

/** "跟随": whether the editor goes to each file the agent changes; picking a file by hand pauses it. */
function FollowToggle({ scope }: { scope: string }) {
  const on = useFollowAgent(scope);
  return (
    <Hint label={on ? tr("Following the files the agent edits (click to pause)") : tr("Paused following the agent (click to resume)")} side="bottom">
      <button
        type="button"
        aria-pressed={on}
        onClick={() => panes.setFollowAgent(scope, !on)}
        className={cn(
          "inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md px-1.5 text-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring",
          on ? "bg-accent text-foreground" : "text-muted-foreground hover:bg-accent/70 hover:text-foreground",
        )}
      >
        <LocateFixedIcon className={cn("size-3.5", on && "text-primary")} />{tr("Follow")}</button>
    </Hint>
  );
}

function FileMenu(props: { nodeId: string; workspace: Workspace; path: string; line?: number }) {
  const wrap = useSetting("codeWrap");
  return (
    <Menu>
      <MenuTrigger
        aria-label={tr("More file actions")}
        className="ms-auto flex size-5 shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground outline-none hover:bg-accent hover:text-foreground data-popup-open:bg-accent [&_svg]:size-3.5"
      >
        <EllipsisIcon />
      </MenuTrigger>
      <MenuPopup align="end" className="w-56">
        {!isExternalPath(props.path) && !isIdeSettingsPath(props.path) && (
          <>
            <FileMenuItems nodeId={props.nodeId} workspace={props.workspace} path={props.path} line={props.line} />
            <MenuSeparator />
          </>
        )}
        <MenuCheckboxItem variant="switch" checked={wrap} onCheckedChange={(on) => setSetting("codeWrap", on)}>
          <span className="flex items-center gap-2">
            <WrapTextIcon className="-mx-0.5 size-4 opacity-80" />{tr("Word wrap")}</span>
        </MenuCheckboxItem>
      </MenuPopup>
    </Menu>
  );
}
