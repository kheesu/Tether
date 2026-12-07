// The files pane, after Claude Desktop's (research2/desktop-panes.md §6,
// the owner's image-6): open files as tabs, a path row with the tree's
// controls, then the preview beside the workspace's tree.

import {
  ChevronsDownUpIcon,
  CodeIcon,
  CopyIcon,
  DownloadIcon,
  EllipsisIcon,
  EyeIcon,
  FolderTreeIcon,
  ListTreeIcon,
  PanelsLeftRightIcon,
  RefreshCwIcon,
  UploadIcon,
  WrapTextIcon,
} from "lucide-react";
import { use, useEffect, useMemo, useRef, useState, type DragEvent } from "react";

import { useWidth } from "~/hooks/useWidth";

import { SessionState } from "@trizano/proto/node/v1/session";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { PaneEmpty } from "~/components/panes/PaneEmpty";
import { PaneButton, PaneFrame, PanePlacementContext } from "~/components/panes/PaneFrame";
import type { PaneProps } from "~/components/panes/registry";
import { ResizeHandle } from "~/components/panes/ResizeHandle";
import { FileBreadcrumb } from "~/components/panes/files/FileBreadcrumb";
import { FileMenuItems } from "~/components/panes/files/FileMenuItems";
import { FileTabs } from "~/components/panes/files/FileTabs";
import { FileTree } from "~/components/panes/files/FileTree";
import { RunButton } from "~/components/panes/files/RunButton";
import { closeFileTab, ExternalPath, OpenFile, saveFile, useEditingPath, useEditsFile, useRefreshes } from "~/components/panes/files/FileEditor";
import { dirName, filesView, rawUrl, useFilesView } from "~/components/panes/files/files";
import { copyText } from "~/components/session/SessionActions";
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
import { isMarkdown } from "~/lib/fileIcon";
import { useCommand } from "~/lib/keybindings";
import { editorOf, openIn, useCanOpenIn } from "~/lib/openIn";
import { setSetting, useSetting } from "~/lib/settings";
import { transferFiles } from "~/lib/uploads";
import { cn } from "~/lib/utils";
import { isExternalPath } from "~/lib/paths";
import { DEFAULT_FILES, panes, useFiles, usePanes, wsKey, type FilesState } from "~/state/panes";
import { useReview } from "~/state/review";
import { timelineKey, useAppStore, useNode } from "~/state/store";
import { tr, trx } from "~/lib/i18n";

const TREE_MIN = 160;
const TREE_MAX = 640;
/** Below this (a phone) the preview and the tree do not both fit: the tree floats over the preview while asked for. */
const SIDE_BY_SIDE_MIN = 440;

export function FilesPane({ scope, nodeId, session, workspace }: PaneProps) {
  const key = wsKey(nodeId, workspace.name);
  const files = useFiles(key);
  const placement = use(PanePlacementContext);
  const review = useReview(nodeId, workspace.name);
  const reviewList = review?.review?.files ?? [];
  const reviewFiles = useMemo(() => new Map(reviewList.map((f) => [f.path, f])), [reviewList]);
  const items = useAppStore((s) => s.timelines[timelineKey(nodeId, session.name)]?.items);
  const editingPath = useEditingPath(items, workspace, session.worktreePath, session.state === SessionState.RUNNING);
  // A file outside the workspace shows read-only, apart from the tree.
  const external = files.active !== null && isExternalPath(files.active);
  const [sourceAsked, setSourceAsked] = useState(false);
  // A file opened at a line shows its source, a Markdown file too, until its rendering is asked for.
  const source = sourceAsked || files.line !== undefined;
  const setSource = (on: boolean) => {
    setSourceAsked(on);
    if (!on) set({ line: undefined });
  };
  const [dragging, setDragging] = useState(false);
  const dragDepth = useRef(0);
  const uploadInput = useRef<HTMLInputElement>(null);
  const uploadDir = useRef("");
  const set = (patch: Partial<FilesState>) => panes.setFiles(key, patch);
  useRefreshes(nodeId, workspace.name, key);

  const defaultUploadDir = () => {
    const cursor = useFilesView.getState().cursor[key];
    if (cursor) {
      const parent = dirName(cursor);
      const listing = useFilesView.getState().listings[`${key}:${parent}`];
      const entry = listing?.entries.find((e) => e.path === cursor);
      if (entry) return entry.directory ? entry.path : parent;
    }
    return files.active && !external ? dirName(files.active) : "";
  };

  const pickUpload = (dir: string) => {
    uploadDir.current = dir;
    uploadInput.current?.click();
  };

  const hasDraggedFiles = (e: DragEvent) => Array.from(e.dataTransfer.types).includes("Files");

  // The tree goes beside the editor, unless the pane is too narrow (a phone): the tree folds into its toggle
  // button and floats over the editor when opened.
  const [body, setBody] = useState<HTMLDivElement | null>(null);
  const width = useWidth(body);
  const narrow = width > 0 && width < SIDE_BY_SIDE_MIN;
  const [floating, setFloating] = useState(false);
  useEffect(() => {
    setFloating(false);
  }, [narrow]);
  const treeShown = narrow ? floating || !files.active : files.tree;
  const place = !narrow ? "beside" : files.active ? "over" : "alone";
  const showTree = (shown: boolean) => (narrow ? setFloating(shown) : set({ tree: shown }));

  const paneActive = placement.mode === "sheet" || placement.active;
  useCommand("file.save", () => saveFile(key, files.active!), useEditsFile(files.active) && paneActive);

  const showInTree = (path: string) => {
    const reveal = () => filesView.reveal(key, path, path !== files.active);
    if (treeShown) return reveal();
    // A tree coming up first shows the open file; this comes after.
    showTree(true);
    requestAnimationFrame(reveal);
  };

  const open = (path: string, line?: number) => {
    panes.openFile(scope, key, path, line);
    setFloating(false);
  };

  // The tree is drawn no wider than its max-w lets it: the drag starts from what shows and stops where it stops.
  // While dragged the width goes to the tree directly; the store takes the final one.
  const treeRef = useRef<HTMLDivElement>(null);
  const treeWidthAt = (offset: number) => {
    const { treeWidth, treeSide, active } = usePanes.getState().files[key] ?? DEFAULT_FILES;
    const max = Math.min(TREE_MAX, width * (active ? 0.7 : 0.85));
    return Math.max(TREE_MIN, Math.min(max, Math.min(treeWidth, max) + (treeSide === "right" ? -offset : offset)));
  };

  const tabs =
    files.tabs.length > 0 ? (
      <div className="flex min-w-0 flex-1 items-center gap-1">
        <FileTabs
          wsKey={key}
          tabs={files.tabs}
          active={files.active}
          editingPath={editingPath}
          reviewFiles={reviewFiles}
          onSelect={(path) => panes.selectFile(key, path)}
          onClose={(path) => void closeFileTab(key, path)}
        />
        {files.active && !external && <RunButton nodeId={nodeId} scope={scope} workspace={workspace} path={files.active} active={paneActive} />}
      </div>
    ) : undefined;

  const toolbar = (
    <div className="flex h-8 shrink-0 items-center gap-1 border-divider border-b ps-2 pe-1.5">
      {external ? (
        <ExternalPath path={files.active!} worktree={session.worktreePath} />
      ) : (
        <FileBreadcrumb path={files.active} workspaceTitle={workspace.title} onPick={showInTree} />
      )}
      <div className="ms-auto flex shrink-0 items-center gap-1">
        <input
          ref={uploadInput}
          type="file"
          multiple
          className="hidden"
          onChange={(e) => {
            const list = Array.from(e.target.files ?? []);
            e.target.value = "";
            void filesView.upload(nodeId, key, workspace.name, uploadDir.current, list);
          }}
        />
        <PaneButton icon={UploadIcon} label={tr("Upload files to the workspace")} onClick={() => pickUpload(defaultUploadDir())} />
        {files.active && !external && (
          <PaneButton
            icon={DownloadIcon}
            label={tr("Download")}
            render={<a href={rawUrl(nodeId, workspace.name, files.active, { download: true })} download />}
          />
        )}
        {treeShown && <PaneButton icon={ChevronsDownUpIcon} label={tr("Collapse all")} onClick={() => filesView.collapseAll(key)} />}
        <PaneButton
          icon={ListTreeIcon}
          label={treeShown ? tr("Hide file tree") : tr("Show file tree")}
          aria-pressed={treeShown}
          disabled={narrow && !files.active}
          className="aria-pressed:bg-accent aria-pressed:text-foreground"
          onClick={() => showTree(!treeShown)}
        />
        <FilesMenu nodeId={nodeId} workspace={workspace} files={files} source={source} onSource={setSource} onRefresh={() => filesView.refresh(key)} />
      </div>
    </div>
  );

  return (
    <PaneFrame scope={scope} kind="files" tabs={tabs} toolbar={toolbar}>
      <div
        ref={setBody}
        onDragEnter={(e) => {
          if (!hasDraggedFiles(e)) return;
          e.preventDefault();
          dragDepth.current++;
          setDragging(true);
        }}
        onDragOver={(e) => {
          if (!hasDraggedFiles(e)) return;
          e.preventDefault();
          e.dataTransfer.dropEffect = "copy";
        }}
        onDragLeave={(e) => {
          if (!hasDraggedFiles(e)) return;
          dragDepth.current = Math.max(0, dragDepth.current - 1);
          if (dragDepth.current === 0) setDragging(false);
        }}
        onDrop={(e) => {
          if (!hasDraggedFiles(e)) return;
          dragDepth.current = 0;
          setDragging(false);
          // Dropped on a row of the tree, which uploads into that row's folder.
          if (e.isDefaultPrevented()) return;
          e.preventDefault();
          void filesView.upload(nodeId, key, workspace.name, defaultUploadDir(), transferFiles(e.dataTransfer));
        }}
        className={cn("relative flex h-full min-h-0", files.treeSide === "left" && "flex-row-reverse")}
      >
        {dragging && (
          <div className="pointer-events-none absolute inset-2 z-20 flex items-center justify-center rounded-xl border-2 border-primary/60 border-dashed bg-background/85 text-foreground text-sm font-medium backdrop-blur-[1px]">{trx("Release to upload to {0}", defaultUploadDir() || workspace.title)}</div>
        )}
        {(files.active || !narrow) && (
          <div className="relative min-w-0 flex-1" onPointerDown={() => setFloating(false)}>
            {files.active ? (
              <OpenFile nodeId={nodeId} workspace={workspace} files={{ ...files, active: files.active }} scope={scope} review={review} source={source} onOpen={open} />
            ) : (
              <PaneEmpty icon={FolderTreeIcon} action={files.tree ? undefined : { label: tr("Show file tree"), run: () => showTree(true) }}>
                {files.tree ? tr("Choose a file in the file tree.") : tr("No open files.")}
              </PaneEmpty>
            )}
          </div>
        )}
        {treeShown && place === "beside" && (
          <ResizeHandle
            orientation="vertical"
            label={tr("Resize file tree")}
            onDrag={(offset) => (treeRef.current!.style.width = `${treeWidthAt(offset)}px`)}
            onCommit={(offset) => set({ treeWidth: treeWidthAt(offset) })}
          />
        )}
        {treeShown && (
          <div
            ref={treeRef}
            className={cn(
              "min-w-0 shrink-0",
              {
                beside: files.active ? "max-w-[70%]" : "max-w-[85%]",
                over: cn(
                  "absolute inset-y-0 z-10 border-divider bg-background shadow-panel",
                  files.treeSide === "left" ? "left-0 border-r" : "right-0 border-l",
                ),
                alone: "flex-1",
              }[place],
            )}
            style={{ width: { beside: `${files.treeWidth}px`, over: `min(${files.treeWidth}px, 85%)`, alone: undefined }[place] }}
          >
            <FileTree
              nodeId={nodeId}
              wsKey={key}
              workspace={workspace}
              active={files.active}
              onOpen={(path, preview) => {
                if (preview) panes.previewFile(key, path);
                else open(path);
                setFloating(false);
              }}
              onPickUpload={pickUpload}
            />
          </div>
        )}
      </div>
    </PaneFrame>
  );
}

const menuTriggerClass =
  "flex size-7 cursor-pointer items-center justify-center rounded-lg text-subtle outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent [&_svg]:size-4";

function FilesMenu(props: {
  nodeId: string;
  workspace: Workspace;
  files: FilesState;
  source: boolean;
  onSource: (source: boolean) => void;
  onRefresh: () => void;
}) {
  const { files } = props;
  const wrap = useSetting("codeWrap");
  const key = wsKey(props.nodeId, props.workspace.name);
  return (
    <Menu>
      <MenuTrigger aria-label={tr("More file actions")} className={menuTriggerClass}>
        <EllipsisIcon />
      </MenuTrigger>
      <MenuPopup align="end" className="w-56">
        {files.active && (
          <>
            {isExternalPath(files.active) ? (
              <ExternalFileMenuItems nodeId={props.nodeId} path={files.active} line={files.line} />
            ) : (
              <FileMenuItems nodeId={props.nodeId} workspace={props.workspace} path={files.active} line={files.line} />
            )}
            <MenuSeparator />
          </>
        )}
        <MenuCheckboxItem variant="switch" checked={wrap} onCheckedChange={(on) => setSetting("codeWrap", on)}>
          <span className="flex items-center gap-2">
            <WrapTextIcon className="-mx-0.5 size-4 opacity-80" />{tr("Word wrap")}</span>
        </MenuCheckboxItem>
        {files.active && isMarkdown(files.active) && (
          <MenuItem onClick={() => props.onSource(!props.source)}>
            {props.source ? <EyeIcon /> : <CodeIcon />}
            {props.source ? tr("Show rendered") : tr("Show source")}
          </MenuItem>
        )}
        <MenuSub>
          <MenuSubTrigger>
            <PanelsLeftRightIcon className="-mx-0.5" />{tr("File tree position")}</MenuSubTrigger>
          <MenuSubPopup>
            <MenuRadioGroup value={files.treeSide} onValueChange={(side: FilesState["treeSide"]) => panes.setFiles(key, { treeSide: side })}>
              <MenuRadioItem value="left">{tr("Left side")}</MenuRadioItem>
              <MenuRadioItem value="right">{tr("Right side")}</MenuRadioItem>
            </MenuRadioGroup>
          </MenuSubPopup>
        </MenuSub>
        <MenuItem onClick={props.onRefresh}>
          <RefreshCwIcon />{tr("Refresh")}</MenuItem>
      </MenuPopup>
    </Menu>
  );
}

/** What can be done with a file outside the workspace: open it in the editor or copy its path. */
function ExternalFileMenuItems({ nodeId, path, line }: { nodeId: string; path: string; line?: number }) {
  const node = useNode(nodeId)!.node;
  const editor = editorOf(useSetting("editor"));
  const home = node.info?.homeDir;
  const full = path.startsWith("~/") && home ? `${home}${path.slice(1)}` : path;
  return (
    <>
      {useCanOpenIn() && (
        <MenuItem onClick={() => openIn(editor.id, node, full, { line })}>
          <editor.icon className="size-4" />{trx("Open in {0}", editor.title)}</MenuItem>
      )}
      <MenuItem onClick={() => void copyText(full, tr("Path copied"))}>
        <CopyIcon />{tr("Copy path")}</MenuItem>
    </>
  );
}
