// The workspace's folders as a lazily loaded tree, after Claude Desktop's
// file tree (research2/desktop-panes.md §6.4): folders show only a chevron,
// files their kind's icon in the same column, ignored entries are dimmed.

import { ChevronRightIcon } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";

import type { FileInfo } from "@trizano/proto/node/v1/file";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { FileMenuItems } from "~/components/panes/files/FileMenuItems";
import { baseName, dirName, filesView, listingKey, useExpanded, useFilesView, useVersion } from "~/components/panes/files/files";
import { ContextMenu, ContextMenuPopup, ContextMenuTrigger } from "~/components/ui/context-menu";
import { fileIcon } from "~/lib/fileIcon";
import { isIdeSettingsPath } from "~/lib/ideSettings";
import { transferFiles } from "~/lib/uploads";
import { cn } from "~/lib/utils";
import { tr } from "~/lib/i18n";

type Row = { kind: "entry"; entry: FileInfo; depth: number } | { kind: "more"; dir: string; depth: number };

/** The rows on screen: each listed entry, followed by its contents while it is open. */
function visibleRows(listings: Record<string, { entries: FileInfo[]; truncated: boolean }>, key: string, open: Set<string>): Row[] {
  const rows: Row[] = [];
  const walk = (dir: string, depth: number) => {
    const listing = listings[listingKey(key, dir)];
    if (!listing) return;
    for (const entry of listing.entries) {
      rows.push({ kind: "entry", entry, depth });
      if (entry.directory && open.has(entry.path)) walk(entry.path, depth + 1);
    }
    if (listing.truncated) rows.push({ kind: "more", dir, depth });
  };
  walk("", 0);
  return rows;
}

export function FileTree(props: {
  nodeId: string;
  wsKey: string;
  workspace: Workspace;
  active: string | null;
  onOpen: (path: string, preview: boolean) => void;
  onPickUpload?: (dir: string) => void;
}) {
  const { nodeId, wsKey: key, workspace, active, onPickUpload } = props;
  const expanded = useExpanded(key);
  const version = useVersion(key);
  const listings = useFilesView((s) => s.listings);
  const cursor = useFilesView((s) => s.cursor[key]);
  const id = useId();
  const tree = useRef<HTMLDivElement>(null);
  const scrollPending = useRef(true);
  const scrolledTo = useRef<string | undefined>(undefined);
  const [menuFor, setMenuFor] = useState<FileInfo>();
  const [dropDir, setDropDir] = useState<string | null>(null);

  const open = useMemo(() => new Set(expanded), [expanded]);
  const rows = useMemo(() => visibleRows(listings, key, open), [listings, key, open]);
  const entries = rows.flatMap((r) => (r.kind === "entry" ? [r.entry] : []));
  const at = entries.findIndex((e) => e.path === cursor);

  // Folders listed before the pane was last open may have changed since.
  useEffect(() => {
    filesView.expire(key);
  }, [key]);

  useEffect(() => {
    for (const dir of ["", ...expanded]) void filesView.load(nodeId, key, workspace.name, dir);
  }, [nodeId, key, workspace.name, expanded, version]);

  useEffect(() => {
    if (active === null || isIdeSettingsPath(active)) return;
    filesView.reveal(key, active);
    scrollPending.current = true;
  }, [key, active]);

  // Scroll to the cursor once it moved (a folder shown from the path row too),
  // as soon as its row is drawn, not again on every refresh.
  useEffect(() => {
    if (at === -1 || (!scrollPending.current && scrolledTo.current === cursor)) return;
    tree.current?.querySelector("[data-cursor]")?.scrollIntoView({ block: "nearest" });
    scrollPending.current = false;
    scrolledTo.current = cursor;
  }, [at, cursor]);

  const activate = (entry: FileInfo, preview: boolean) => {
    filesView.setCursor(key, entry.path);
    if (entry.directory) filesView.toggle(key, entry.path);
    else props.onOpen(entry.path, preview);
  };

  const move = (to: string) => {
    filesView.setCursor(key, to);
    scrollPending.current = true;
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    const current = entries[at];
    const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
    if (step !== undefined) {
      const next = entries[at === -1 ? 0 : Math.max(0, Math.min(entries.length - 1, at + step))];
      if (next) move(next.path);
    } else if (!current) {
      return;
    } else if (e.key === "ArrowRight") {
      if (!current.directory) return;
      if (!open.has(current.path)) filesView.toggle(key, current.path);
      else if (entries[at + 1] && dirName(entries[at + 1]!.path) === current.path) move(entries[at + 1]!.path);
    } else if (e.key === "ArrowLeft") {
      if (current.directory && open.has(current.path)) filesView.collapse(key, current.path);
      else if (dirName(current.path) !== "") move(dirName(current.path));
    } else if (e.key === "Enter") {
      activate(current, false);
    } else {
      return;
    }
    e.preventDefault();
  };

  let index = 0;
  return (
    <ContextMenu>
      <ContextMenuTrigger
        render={
          <div
            ref={tree}
            role="tree"
            aria-label={tr("File tree")}
            tabIndex={0}
            aria-activedescendant={at === -1 ? undefined : `${id}-${at}`}
            onKeyDown={onKeyDown}
            onContextMenu={(e) => {
              const path = (e.target as Element).closest<HTMLElement>("[data-path]")?.dataset.path;
              setMenuFor(entries.find((entry) => entry.path === path));
            }}
            className="group/tree pane-scroll h-full overflow-y-auto py-1 outline-none"
          />
        }
      >
        {rows.map((row) => {
          if (row.kind === "more") {
            return (
              <div
                key={`more:${row.dir}`}
                className="mx-1 flex h-7 items-center text-muted-foreground text-xs"
                style={{ paddingInlineStart: 8 + row.depth * 12 }}
              >{tr("More entries aren't listed")}</div>
            );
          }
          const { entry, depth } = row;
          const i = index++;
          const Icon = entry.directory ? ChevronRightIcon : fileIcon(entry.path);
          return (
            <div
              key={entry.path}
              id={`${id}-${i}`}
              role="treeitem"
              aria-level={depth + 1}
              aria-expanded={entry.directory ? open.has(entry.path) : undefined}
              aria-selected={entry.path === active}
              data-path={entry.path}
              data-cursor={entry.path === cursor || undefined}
              title={entry.path}
              draggable={!entry.directory}
              onDragStart={
                entry.directory
                  ? undefined
                  : (e) => {
                      e.dataTransfer.setData("application/x-trizano-file", entry.path);
                      e.dataTransfer.setData("text/plain", `@${entry.path}`);
                      e.dataTransfer.effectAllowed = "copy";
                    }
              }
            onClick={() => activate(entry, true)}
            onDoubleClick={() => !entry.directory && props.onOpen(entry.path, false)}
            onDragOver={(e) => {
              if (!Array.from(e.dataTransfer.types).includes("Files")) return;
              e.preventDefault();
              e.dataTransfer.dropEffect = "copy";
              setDropDir(entry.directory ? entry.path : dirName(entry.path));
            }}
            onDragLeave={(e) => {
              // Moving onto the row's own icon or name leaves nothing.
              if (e.currentTarget.contains(e.relatedTarget as Node | null)) return;
              setDropDir((prev) => (prev === (entry.directory ? entry.path : dirName(entry.path)) ? null : prev));
            }}
            // Bubbles on to the pane, which ends its drop overlay; preventDefault tells it the row took the files.
            onDrop={(e) => {
              if (!Array.from(e.dataTransfer.types).includes("Files")) return;
              e.preventDefault();
              const dir = entry.directory ? entry.path : dirName(entry.path);
              setDropDir(null);
              void filesView.upload(nodeId, key, workspace.name, dir, transferFiles(e.dataTransfer));
            }}
            style={{ paddingInlineStart: 8 + depth * 12 }}
            className={cn(
              "mx-1 flex h-7 cursor-default select-none items-center gap-1.5 rounded-md pe-2 text-[14px] hover:bg-accent group-focus-visible/tree:data-cursor:ring-1 group-focus-visible/tree:data-cursor:ring-ring group-focus-visible/tree:data-cursor:ring-inset",
              entry.ignored && "text-subtle",
              entry.path === active && "bg-foreground/10",
              entry.directory && dropDir === entry.path && "bg-primary/15 ring-1 ring-primary/60",
            )}
            >
              <span className="flex size-4 shrink-0 items-center justify-center text-subtle">
                <Icon className={cn(entry.directory ? "size-3.5 transition-transform" : "size-4", open.has(entry.path) && "rotate-90")} />
              </span>
              <span className="min-w-0 truncate">{baseName(entry.path)}</span>
            </div>
          );
        })}
      </ContextMenuTrigger>
      <ContextMenuPopup>
        <FileMenuItems
          nodeId={nodeId}
          workspace={workspace}
          path={menuFor?.path ?? ""}
          directory={menuFor?.directory ?? true}
          onUpload={onPickUpload ? () => onPickUpload(menuFor?.directory ? menuFor.path : dirName(menuFor?.path ?? "")) : undefined}
        />
      </ContextMenuPopup>
    </ContextMenu>
  );
}
