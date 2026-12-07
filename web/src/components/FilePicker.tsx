// Go to a file of the open session's or IDE window's workspace by name (mod+p), after t3code's
// ProjectFilePicker (MIT License, see web/LICENSE-t3code):
// apps/web/src/components/files/ProjectFilePicker.tsx.

import { Dialog as DialogPrimitive } from "@base-ui/react/dialog";
import { useLocation, useParams } from "@tanstack/react-router";
import { SearchIcon } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { absolutePath, baseName, charPositions, dirName } from "~/components/panes/files/files";
import { fileIcon } from "~/lib/fileIcon";
import { keysOf, matches, useCommand } from "~/lib/keybindings";
import { openIn } from "~/lib/openIn";
import { isMac } from "~/lib/platform";
import { getSetting } from "~/lib/settings";
import { isComposing } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { panes, useFiles, wsKey } from "~/state/panes";
import { useFocusedContent } from "~/state/split";
import { timelineKey, useAppStore, type NodeData } from "~/state/store";
import { attempt, toast } from "~/state/toast";
import { tr } from "~/lib/i18n";

const DEBOUNCE_MS = 80;
const LIMIT = 50;

interface Hit {
  path: string;
  /** Matched characters of path, counted in code points. */
  positions: number[];
}

export function FilePicker() {
  const params = useParams({ strict: false });
  const pathname = useLocation({ select: (l) => l.pathname });
  const inStage = pathname === "/" || pathname.startsWith("/s/");
  const focused = useFocusedContent();
  const nodeId = inStage ? (focused.kind === "session" ? focused.nodeId : undefined) : params.node;
  const sessionName = inStage ? (focused.kind === "session" ? focused.sessionName : undefined) : undefined;
  const sessionWorkspace = useAppStore((s) => (nodeId && sessionName ? s.nodes[nodeId]?.sessions[sessionName]?.workspace : undefined));
  // The IDE window names its workspace; the split stage names the focused session.
  const workspace = params.workspace ? `workspaces/${params.workspace}` : sessionWorkspace;
  const here = nodeId && workspace && `${nodeId}/${sessionName ?? workspace}`;
  // Open for the session or IDE window it was opened in: leaving that closes it, also for coming back.
  const [openFor, setOpenFor] = useState<string>();
  if (openFor !== undefined && openFor !== here) setOpenFor(undefined);
  const open = openFor !== undefined && openFor === here;
  const toggle = () => setOpenFor(open ? undefined : here);
  useCommand("file.picker", () => (here ? toggle() : toast(tr("Open a session or project first"))));

  return (
    <DialogPrimitive.Root open={open} onOpenChange={(o) => setOpenFor(o ? here : undefined)}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Backdrop className="fixed inset-0 z-50 bg-black/16 transition-opacity duration-150 data-ending-style:opacity-0 data-starting-style:opacity-0 dark:bg-black/32" />
        <DialogPrimitive.Popup
          aria-label={tr("Go to file")}
          // The page's shortcuts are off under a dialog, so its own one closes it here.
          onKeyDown={(e) => {
            if (!matches(e.nativeEvent, keysOf("file.picker"))) return;
            e.preventDefault();
            setOpenFor(undefined);
          }}
          className="fixed top-[14dvh] left-1/2 z-50 flex w-[min(560px,92vw)] -translate-x-1/2 flex-col overflow-hidden rounded-2xl bg-popover text-popover-foreground shadow-panel outline-none transition-[opacity,scale] duration-150 data-ending-style:scale-98 data-ending-style:opacity-0 data-starting-style:scale-98 data-starting-style:opacity-0"
        >
          {nodeId && workspace && (
            <Picker
              nodeId={nodeId}
              workspaceName={workspace}
              // In the IDE window a file opens in its editor; on a session's page, in the session's files pane.
              onOpen={(key, path) => (sessionName ? panes.openFile(timelineKey(nodeId, sessionName), key, path) : panes.showFile(key, path))}
              onDone={() => setOpenFor(undefined)}
            />
          )}
        </DialogPrimitive.Popup>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}

function Picker(props: { nodeId: string; workspaceName: string; onOpen: (key: string, path: string) => void; onDone: () => void }) {
  const node = useAppStore((s) => s.nodes[props.nodeId]!);
  const workspace = node.workspaces[props.workspaceName];
  if (!workspace) return <p className="py-8 text-center text-muted-foreground text-sm">{tr("This workspace no longer exists, so there are no files to find")}</p>;
  return <Search nodeId={props.nodeId} node={node} workspace={workspace} onOpen={props.onOpen} onDone={props.onDone} />;
}

function Search({
  nodeId,
  node,
  workspace,
  onOpen,
  onDone,
}: {
  nodeId: string;
  node: NodeData;
  workspace: Workspace;
  onOpen: (key: string, path: string) => void;
  onDone: () => void;
}) {
  const key = wsKey(nodeId, workspace.name);
  const tabs = useFiles(key).tabs;
  const [query, setQuery] = useState("");
  const [found, setFound] = useState<Hit[]>([]);
  const [active, setActive] = useState(0);
  const list = useRef<HTMLDivElement>(null);
  const q = query.trim();

  useEffect(() => {
    if (q === "") return;
    let live = true;
    const timer = setTimeout(async () => {
      const res = await attempt(tr("Couldn't find files"), () => nodeApi(nodeId).files.searchFiles({ workspace: workspace.name, query: q, limit: LIMIT }));
      if (!live || !res) return;
      setFound(res.matches.filter((m) => !m.directory).map((m) => ({ path: m.path, positions: charPositions(m.path, m.positions) })));
      setActive(0);
    }, DEBOUNCE_MS);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [nodeId, workspace.name, q]);

  const hits: Hit[] = q === "" ? tabs.map((path) => ({ path, positions: [] })) : found;
  const current = Math.min(active, hits.length - 1);

  useEffect(() => {
    list.current?.querySelector("[data-active]")?.scrollIntoView({ block: "nearest" });
  }, [current, hits]);

  const pick = (hit: Hit, inEditor: boolean) => {
    onDone();
    if (inEditor) openIn(getSetting("editor"), node.node, absolutePath(workspace, hit.path), {});
    else onOpen(key, hit.path);
  };

  return (
    <>
      <label className="flex h-12 shrink-0 items-center gap-2.5 border-divider border-b px-4 text-[15px]">
        <SearchIcon className="size-4 shrink-0 text-muted-foreground" />
        <input
          autoFocus
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
            setActive(0);
            // Typing again after clearing shows no stale matches while the next search runs.
            if (e.target.value.trim() === "") setFound([]);
          }}
          onKeyDown={(e) => {
            if (isComposing(e.nativeEvent) || hits.length === 0) return;
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
              e.preventDefault();
              setActive((current + (e.key === "ArrowDown" ? 1 : hits.length - 1)) % hits.length);
            } else if (e.key === "Enter") {
              e.preventDefault();
              pick(hits[current]!, isMac ? e.metaKey : e.ctrlKey);
            }
          }}
          placeholder={tr("Find files by name…")}
          aria-label={tr("Find files by name")}
          role="combobox"
          aria-expanded
          aria-controls="file-picker-list"
          aria-activedescendant={hits.length > 0 ? `file-picker-${current}` : undefined}
          className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-muted-foreground"
        />
      </label>
      <div ref={list} id="file-picker-list" role="listbox" className="pane-scroll max-h-[50dvh] overflow-y-auto p-1.5">
        {hits.length === 0 && (
          <p className="py-8 text-center text-muted-foreground text-sm">{q === "" ? tr("Type a file name to search") : tr("No matching files")}</p>
        )}
        {hits.map((hit, i) => (
          <Row key={hit.path} id={`file-picker-${i}`} hit={hit} active={i === current} onHover={() => setActive(i)} onPick={() => pick(hit, false)} />
        ))}
      </div>
    </>
  );
}

function Row({ id, hit, active, onHover, onPick }: { id: string; hit: Hit; active: boolean; onHover: () => void; onPick: () => void }) {
  const Icon = fileIcon(hit.path);
  const name = [...baseName(hit.path)];
  const start = [...hit.path].length - name.length;
  const matched = new Set(hit.positions.filter((p) => p >= start).map((p) => p - start));
  return (
    <div
      id={id}
      role="option"
      aria-selected={active}
      data-active={active || undefined}
      title={hit.path}
      onMouseMove={active ? undefined : onHover}
      onClick={onPick}
      className="flex h-8 cursor-default select-none items-center gap-2 rounded-lg px-2.5 text-sm data-[active]:bg-accent"
    >
      <Icon className="size-4 shrink-0 text-subtle" />
      <span className="shrink-0">
        {name.map((c, i) =>
          matched.has(i) ? (
            <span key={i} className="font-semibold text-foreground">
              {c}
            </span>
          ) : (
            c
          ),
        )}
      </span>
      <span className="min-w-0 truncate text-muted-foreground text-xs">{dirName(hit.path)}</span>
    </div>
  );
}
