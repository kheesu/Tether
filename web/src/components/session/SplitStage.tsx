// Multi-pane split stage for the Agents window: renders the binary tree from
// state/split.ts with bidirectional ResizeHandles, sidebar session drag-and-drop
// (four 25% edge split zones + center replace), per-pane focus gating, and
// two-way mirroring with the `/` and `/s/$node/$session` routes.

import { useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { Columns2Icon, EllipsisIcon, Rows2Icon, XIcon } from "lucide-react";
import { createContext, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type DragEvent, type RefObject } from "react";

import { NewSession } from "~/components/NewSession";
import { ResizeHandle } from "~/components/panes/ResizeHandle";
import { SessionView } from "~/components/session/SessionView";
import { Hint } from "~/components/ui/hint";
import { Menu, MenuItem, MenuPopup, MenuSeparator, MenuShortcut, MenuTrigger } from "~/components/ui/menu";
import { useIsMobile } from "~/hooks/useMediaQuery";
import { keysLabel, keysOf, useCommand } from "~/lib/keybindings";
import { isRecord } from "~/lib/safeStorage";
import { cn } from "~/lib/utils";
import {
  MAX_PANES,
  MIN_PANE_HEIGHT,
  MIN_PANE_WIDTH,
  SPLIT_MIN_STAGE_WIDTH,
  clampRatio,
  countLeaves,
  dropZoneAt,
  focusedLeaf,
  minSize,
  splitSession,
  useSplitSession,
  type DropZone,
  type LeafContent,
  type SplitBranch,
  type SplitDir,
  type SplitLeaf,
  type SplitNode,
} from "~/state/split";
import { sessionIdOf } from "~/state/store";
import { tr } from "~/lib/i18n";

interface PaneEdges {
  top: boolean;
  left: boolean;
  right: boolean;
}

export interface SplitPaneInfo {
  paneId: string;
  isMulti: boolean;
  singleOnly: boolean;
  canSplitRight: boolean;
  canSplitDown: boolean;
  canClose: boolean;
  atTop: boolean;
  atTopLeft: boolean;
  atTopRight: boolean;
  splitRight: () => void;
  splitDown: () => void;
  closePane: () => void;
}

const DEFAULT_PANE: SplitPaneInfo = {
  paneId: "",
  isMulti: false,
  singleOnly: true,
  canSplitRight: false,
  canSplitDown: false,
  canClose: false,
  atTop: true,
  atTopLeft: true,
  atTopRight: true,
  splitRight: () => {},
  splitDown: () => {},
  closePane: () => {},
};

const SplitPaneContext = createContext<SplitPaneInfo>(DEFAULT_PANE);

export function useSplitPane(): SplitPaneInfo {
  return useContext(SplitPaneContext);
}

/** Top-right "..." menu on every pane header: split right, split down, close panel. */
export function SplitPaneMenu() {
  const pane = useSplitPane();
  if (pane.singleOnly) return null;
  return (
    <Menu>
      <Hint label={tr("Splits and panels")} side="bottom">
        <MenuTrigger
          aria-label={tr("Splits and panels")}
          className="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-lg text-muted-foreground outline-none transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent [&_svg]:size-4"
        >
          <EllipsisIcon />
        </MenuTrigger>
      </Hint>
      <MenuPopup align="end" className="w-56">
        <MenuItem disabled={!pane.canSplitRight} onClick={pane.splitRight}>
          <Columns2Icon />{tr("Split right")}<MenuShortcut>{keysLabel(keysOf("split.right"))}</MenuShortcut>
        </MenuItem>
        <MenuItem disabled={!pane.canSplitDown} onClick={pane.splitDown}>
          <Rows2Icon />{tr("Split down")}<MenuShortcut>{keysLabel(keysOf("split.down"))}</MenuShortcut>
        </MenuItem>
        <MenuSeparator />
        <MenuItem disabled={!pane.canClose} onClick={pane.closePane}>
          <XIcon />{tr("Close panel")}<MenuShortcut>{keysLabel(keysOf("split.close"))}</MenuShortcut>
        </MenuItem>
      </MenuPopup>
    </Menu>
  );
}

function contentKey(c: LeafContent): string {
  if (c.kind === "session") return `s:${c.nodeId}/${c.sessionName}`;
  return `n:${c.nodeHint ?? ""}/${c.workspaceHint ?? ""}/${c.worktreeHint ?? ""}/${c.kindHint ?? ""}/${c.modeHint ?? ""}`;
}

export function SplitStage() {
  const navigate = useNavigate();
  const params = useParams({ strict: false });
  const search = useSearch({ strict: false }) as { node?: string; workspace?: string; worktree?: string; kind?: "discussion"; mode?: string; settings?: string };
  const root = useSplitSession((s) => s.root);
  const focusedId = useSplitSession((s) => s.focusedId);
  const mobile = useIsMobile();
  const [stageEl, setStageEl] = useState<HTMLDivElement | null>(null);
  const [narrow, setNarrow] = useState(false);
  const leafSizes = useRef(new Map<string, { width: number; height: number }>());

  useEffect(() => {
    if (!stageEl) return;
    const observer = new ResizeObserver(([entry]) => {
      const w = entry!.contentRect.width;
      const next = w > 0 && w < SPLIT_MIN_STAGE_WIDTH;
      setNarrow((prev) => (prev === next ? prev : next));
    });
    observer.observe(stageEl);
    return () => observer.disconnect();
  }, [stageEl]);

  const routeTarget: LeafContent =
    params.node && params.session
      ? { kind: "session", nodeId: params.node, sessionName: `sessions/${params.session}` }
      : {
          kind: "new",
          ...(search.node ? { nodeHint: search.node } : {}),
          ...(search.workspace ? { workspaceHint: search.workspace } : {}),
          ...(search.worktree ? { worktreeHint: search.worktree } : {}),
          ...(search.kind ? { kindHint: search.kind } : {}),
          ...(search.mode ? { modeHint: search.mode } : {}),
        };
  const routeKey = contentKey(routeTarget);

  const lastRouteKey = useRef<string | null>(null);
  const pendingNavs = useRef(new Set<string>());
  const focused = focusedLeaf({ root, focusedId });
  const storeKey = contentKey(focused.content);

  // Two-way sync: incoming route changes update the focused leaf (focusing an
  // existing leaf if the session is already open); store changes mirror the
  // focused leaf back to the URL with replace: true.
  useLayoutEffect(() => {
    if (lastRouteKey.current !== routeKey) {
      lastRouteKey.current = routeKey;
      if (pendingNavs.current.delete(routeKey)) return;
      pendingNavs.current.clear();
      const cur = focusedLeaf(useSplitSession.getState());
      if (contentKey(cur.content) !== routeKey) {
        if (routeTarget.kind === "session") splitSession.openSession(routeTarget.nodeId, routeTarget.sessionName);
        else splitSession.openNew(routeTarget);
      }
      return;
    }
    if (storeKey === routeKey || pendingNavs.current.has(storeKey)) return;
    pendingNavs.current.add(storeKey);
    const done = () => pendingNavs.current.delete(storeKey);
    const keepSettings = (prev: { settings?: string }) => (prev.settings ? { settings: prev.settings } : {});
    if (focused.content.kind === "session") {
      void navigate({
        to: "/s/$node/$session",
        params: { node: focused.content.nodeId, session: sessionIdOf(focused.content.sessionName) },
        search: keepSettings,
        replace: true,
      }).finally(done);
    } else {
      const { nodeHint, workspaceHint, worktreeHint, kindHint, modeHint } = focused.content;
      void navigate({
        to: "/",
        search: (prev) => ({
          ...keepSettings(prev),
          ...(nodeHint ? { node: nodeHint } : {}),
          ...(workspaceHint ? { workspace: workspaceHint } : {}),
          ...(worktreeHint ? { worktree: worktreeHint } : {}),
          ...(kindHint ? { kind: kindHint } : {}),
          ...(modeHint ? { mode: modeHint } : {}),
        }),
        replace: true,
      }).finally(done);
    }
  }, [routeKey, storeKey, navigate]);

  const leafCount = countLeaves(root);
  const singleOnly = mobile || narrow;
  const isMulti = leafCount > 1 && !singleOnly;

  const canSplitLeaf = (paneId: string, dir: SplitDir): boolean => {
    if (singleOnly || countLeaves(useSplitSession.getState().root) >= MAX_PANES) return false;
    const size = leafSizes.current.get(paneId);
    if (!size) return true;
    return dir === "row" ? size.width >= MIN_PANE_WIDTH * 2 : size.height >= MIN_PANE_HEIGHT * 2;
  };

  useCommand(
    "split.right",
    () => {
      const id = useSplitSession.getState().focusedId;
      if (canSplitLeaf(id, "row")) splitSession.split(id, "row");
    },
    !singleOnly,
  );
  useCommand(
    "split.down",
    () => {
      const id = useSplitSession.getState().focusedId;
      if (canSplitLeaf(id, "col")) splitSession.split(id, "col");
    },
    !singleOnly,
  );
  useCommand(
    "split.close",
    () => {
      if (isMulti) splitSession.close(useSplitSession.getState().focusedId);
    },
    isMulti,
  );

  // On initial mount before the route has synced into an empty store, wait one
  // synchronous layout tick so a stale NewSession does not mount unnecessarily.
  if (lastRouteKey.current === null && storeKey !== routeKey) {
    return <div ref={setStageEl} className="flex min-h-0 min-w-0 flex-1 bg-background" />;
  }

  const fullEdges: PaneEdges = { top: true, left: true, right: true };
  return (
    <div ref={setStageEl} className="flex min-h-0 min-w-0 flex-1 bg-background">
      {singleOnly ? (
        <SplitLeafView
          key={focused.id}
          leaf={focused}
          focused
          isMulti={false}
          singleOnly
          leafCount={leafCount}
          edges={fullEdges}
          leafSizes={leafSizes}
        />
      ) : (
        <SplitNodeView
          node={root}
          focusedId={focusedId}
          isMulti={isMulti}
          singleOnly={false}
          leafCount={leafCount}
          edges={fullEdges}
          leafSizes={leafSizes}
        />
      )}
    </div>
  );
}

function SplitNodeView({
  node,
  focusedId,
  isMulti,
  singleOnly,
  leafCount,
  edges,
  leafSizes,
}: {
  node: SplitNode;
  focusedId: string;
  isMulti: boolean;
  singleOnly: boolean;
  leafCount: number;
  edges: PaneEdges;
  leafSizes: RefObject<Map<string, { width: number; height: number }>>;
}) {
  if (node.type === "leaf") {
    return (
      <SplitLeafView
        leaf={node}
        focused={node.id === focusedId}
        isMulti={isMulti}
        singleOnly={singleOnly}
        leafCount={leafCount}
        edges={edges}
        leafSizes={leafSizes}
      />
    );
  }
  return (
    <SplitBranchView
      branch={node}
      focusedId={focusedId}
      isMulti={isMulti}
      singleOnly={singleOnly}
      leafCount={leafCount}
      edges={edges}
      leafSizes={leafSizes}
    />
  );
}

function SplitBranchView({
  branch,
  focusedId,
  isMulti,
  singleOnly,
  leafCount,
  edges,
  leafSizes,
}: {
  branch: SplitBranch;
  focusedId: string;
  isMulti: boolean;
  singleOnly: boolean;
  leafCount: number;
  edges: PaneEdges;
  leafSizes: RefObject<Map<string, { width: number; height: number }>>;
}) {
  const hostRef = useRef<HTMLDivElement>(null);
  const boxA = useRef<HTMLDivElement>(null);
  const boxB = useRef<HTMLDivElement>(null);
  const isRow = branch.dir === "row";

  const ratioAt = (offset: number) => {
    const el = hostRef.current!;
    const total = (isRow ? el.clientWidth : el.clientHeight) - 1;
    if (total <= 0) return branch.ratio;
    const minA = isRow ? minSize(branch.a).width : minSize(branch.a).height;
    const minB = isRow ? minSize(branch.b).width : minSize(branch.b).height;
    return clampRatio(branch.ratio + offset / total, minA, minB, total);
  };

  const edgesA: PaneEdges = isRow ? { ...edges, right: false } : edges;
  const edgesB: PaneEdges = isRow ? { ...edges, left: false } : { ...edges, top: false };

  return (
    <div ref={hostRef} className={cn("flex min-h-0 min-w-0 flex-1", isRow ? "flex-row" : "flex-col")}>
      <div ref={boxA} className="flex min-h-0 min-w-0 basis-0" style={{ flexGrow: branch.ratio }}>
        <SplitNodeView
          node={branch.a}
          focusedId={focusedId}
          isMulti={isMulti}
          singleOnly={singleOnly}
          leafCount={leafCount}
          edges={edgesA}
          leafSizes={leafSizes}
        />
      </div>
      <ResizeHandle
        orientation={isRow ? "vertical" : "horizontal"}
        label={isRow ? tr("Resize left/right split") : tr("Resize top/bottom split")}
        onDrag={(offset) => {
          const r = ratioAt(offset);
          boxA.current!.style.flexGrow = String(r);
          boxB.current!.style.flexGrow = String(1 - r);
        }}
        onCommit={(offset) => splitSession.setRatio(branch.id, ratioAt(offset))}
      />
      <div ref={boxB} className="flex min-h-0 min-w-0 basis-0" style={{ flexGrow: 1 - branch.ratio }}>
        <SplitNodeView
          node={branch.b}
          focusedId={focusedId}
          isMulti={isMulti}
          singleOnly={singleOnly}
          leafCount={leafCount}
          edges={edgesB}
          leafSizes={leafSizes}
        />
      </div>
    </div>
  );
}

const DROP_OVERLAY_CLASS: Record<DropZone, string> = {
  left: "inset-y-1 left-1 w-[calc(50%-0.25rem)]",
  right: "inset-y-1 right-1 w-[calc(50%-0.25rem)]",
  top: "inset-x-1 top-1 h-[calc(50%-0.25rem)]",
  bottom: "inset-x-1 bottom-1 h-[calc(50%-0.25rem)]",
  center: "inset-1",
};

function parseSessionDrag(raw: string): { nodeId: string; sessionName: string } | undefined {
  try {
    const parsed: unknown = JSON.parse(raw);
    if (isRecord(parsed) && typeof parsed.nodeId === "string" && typeof parsed.sessionName === "string") {
      return { nodeId: parsed.nodeId, sessionName: parsed.sessionName };
    }
  } catch {
    // ignore malformed drag payload
  }
  return undefined;
}

function SplitLeafView({
  leaf,
  focused,
  isMulti,
  singleOnly,
  leafCount,
  edges,
  leafSizes,
}: {
  leaf: SplitLeaf;
  focused: boolean;
  isMulti: boolean;
  singleOnly: boolean;
  leafCount: number;
  edges: PaneEdges;
  leafSizes: RefObject<Map<string, { width: number; height: number }>>;
}) {
  const [box, setBox] = useState<HTMLDivElement | null>(null);
  const [fits, setFits] = useState({ row: true, col: true });
  const [dropZone, setDropZone] = useState<DropZone | null>(null);

  useEffect(() => {
    if (!box) return;
    const observer = new ResizeObserver(([entry]) => {
      const { width, height } = entry!.contentRect;
      leafSizes.current.set(leaf.id, { width, height });
      const row = width === 0 || width >= MIN_PANE_WIDTH * 2;
      const col = height === 0 || height >= MIN_PANE_HEIGHT * 2;
      setFits((prev) => (prev.row === row && prev.col === col ? prev : { row, col }));
    });
    observer.observe(box);
    return () => {
      observer.disconnect();
      leafSizes.current.delete(leaf.id);
    };
  }, [box, leaf.id, leafSizes]);

  const underCap = !singleOnly && leafCount < MAX_PANES;
  const canSplitRight = underCap && fits.row;
  const canSplitDown = underCap && fits.col;

  const info = useMemo<SplitPaneInfo>(
    () => ({
      paneId: leaf.id,
      isMulti,
      singleOnly,
      canSplitRight,
      canSplitDown,
      canClose: isMulti,
      atTop: edges.top,
      atTopLeft: edges.top && edges.left,
      atTopRight: edges.top && edges.right,
      splitRight: () => {
        if (canSplitRight) splitSession.split(leaf.id, "row");
      },
      splitDown: () => {
        if (canSplitDown) splitSession.split(leaf.id, "col");
      },
      closePane: () => splitSession.close(leaf.id),
    }),
    [leaf.id, isMulti, singleOnly, canSplitRight, canSplitDown, edges.top, edges.left, edges.right],
  );

  const hasSessionDrag = (e: DragEvent) => Array.from(e.dataTransfer.types).includes("application/x-trizano-session");

  const onDragOver = (e: DragEvent<HTMLDivElement>) => {
    if (!hasSessionDrag(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
    const zone = dropZoneAt(e.currentTarget.getBoundingClientRect(), e.clientX, e.clientY, canSplitRight, canSplitDown);
    setDropZone((prev) => (prev === zone ? prev : zone));
  };

  const onDragLeave = (e: DragEvent<HTMLDivElement>) => {
    const related = e.relatedTarget as Element | null;
    if (!related || !e.currentTarget.contains(related) || related.closest("[data-composer]")) {
      setDropZone(null);
    }
  };

  const onDrop = (e: DragEvent<HTMLDivElement>) => {
    const zone = dropZone;
    setDropZone(null);
    const raw = e.dataTransfer.getData("application/x-trizano-session");
    if (!raw) return;
    e.preventDefault();
    const target = parseSessionDrag(raw);
    if (!target) return;
    const content: LeafContent = { kind: "session", nodeId: target.nodeId, sessionName: target.sessionName };
    const resolved =
      zone ?? dropZoneAt(e.currentTarget.getBoundingClientRect(), e.clientX, e.clientY, canSplitRight, canSplitDown);
    if (resolved === "center") splitSession.replace(leaf.id, content);
    else if (resolved === "left") splitSession.split(leaf.id, "row", { content, before: true });
    else if (resolved === "right") splitSession.split(leaf.id, "row", { content });
    else if (resolved === "top") splitSession.split(leaf.id, "col", { content, before: true });
    else splitSession.split(leaf.id, "col", { content });
  };

  return (
    <SplitPaneContext value={info}>
      <div
        ref={setBox}
        data-split-pane={leaf.id}
        data-focused={focused || undefined}
        onPointerDownCapture={isMulti ? () => splitSession.focus(leaf.id) : undefined}
        onFocusCapture={isMulti ? () => splitSession.focus(leaf.id) : undefined}
        onDragOver={onDragOver}
        onDragLeave={onDragLeave}
        onDrop={onDrop}
        className="relative flex min-h-0 min-w-0 flex-1 bg-background"
      >
        {isMulti && focused && (
          <div aria-hidden className="pointer-events-none absolute inset-x-0 top-0 z-30 h-0.5 bg-primary" />
        )}
        {leaf.content.kind === "session" ? (
          <SessionView
            key={`${leaf.content.nodeId}/${leaf.content.sessionName}`}
            nodeId={leaf.content.nodeId}
            sessionName={leaf.content.sessionName}
            paneId={leaf.id}
          />
        ) : (
          <NewSession
            key={contentKey(leaf.content)}
            nodeHint={leaf.content.nodeHint}
            workspaceHint={leaf.content.workspaceHint}
            worktreeHint={leaf.content.worktreeHint}
            kindHint={leaf.content.kindHint}
            modeHint={leaf.content.modeHint}
            paneId={leaf.id}
            embedded={isMulti}
            onCreated={(nodeId, sessionName) => splitSession.replace(leaf.id, { kind: "session", nodeId, sessionName })}
          />
        )}
        {dropZone && (
          <div
            aria-hidden
            className={cn(
              "pointer-events-none absolute z-40 rounded-lg border-2 border-primary/60 bg-primary/15 transition-all duration-100",
              DROP_OVERLAY_CLASS[dropZone],
            )}
          />
        )}
      </div>
    </SplitPaneContext>
  );
}
