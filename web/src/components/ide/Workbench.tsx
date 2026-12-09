// The IDE window on a project, laid out as VS Code's workbench (docs/ide.md
// §16.2): the activity bar and the primary sidebar on one side, the agent's
// chat on the other, the editor between them over the terminal panel, and
// the status bar below it all.

import { useNavigate } from "@tanstack/react-router";
import {
  ArrowLeftIcon,
  ArrowLeftRightIcon,
  ArrowRightIcon,
  BlocksIcon,
  CircleDotIcon,
  EllipsisIcon,
  FilesIcon,
  GitBranchIcon,
  PanelBottomIcon,
  PanelLeftIcon,
  PanelRightIcon,
  SearchIcon,
  XIcon,
  type LucideIcon,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { NodeState } from "@tether/proto/hub/v1/node";
import type { Item } from "@tether/proto/node/v1/item";
import { SessionState, type Session } from "@tether/proto/node/v1/session";
import type { Workspace } from "@tether/proto/node/v1/workspace";

import { activeEditor, EDITOR_LANGUAGES, languageLabel, useEditorStatus, type EditorStatus, type EolKind } from "~/components/editor";
import { EditorArea } from "~/components/ide/EditorArea";
import { ExtensionsView } from "~/components/ide/ExtensionsView";
import { navHistory, useNavHistory, type NavLocation } from "~/components/ide/history";
import { IdeAgentPanel } from "~/components/ide/IdeAgentPanel";
import { StatusBar, TitleBar } from "~/components/ide/WindowBars";
import { ideLayout, useIdeLayout, type IdeLayout, type IdeView } from "~/components/ide/layout";
import { ideLink, type IdePlace } from "~/components/ide/route";
import { ScmView } from "~/components/ide/ScmView";
import { ExplorerView, ReviewView, SearchView } from "~/components/ide/views";
import { latestFileChange, useEditingPath, useRefreshes } from "~/components/panes/files/FileEditor";
import { filesView } from "~/components/panes/files/files";
import { ResizeHandle } from "~/components/panes/ResizeHandle";
import { TerminalsPane } from "~/components/panes/terminal/TerminalsPane";
import { PanePlacementContext } from "~/components/panes/PaneFrame";
import { Hint } from "~/components/ui/hint";
import { Menu, MenuCheckboxItem, MenuPopup, MenuRadioGroup, MenuRadioItem, MenuSeparator, MenuTrigger } from "~/components/ui/menu";
import { Popover, PopoverPopup, PopoverTrigger } from "~/components/ui/popover";
import { AccountQuotaSlot } from "~/plugins/QuotaPluginSlot";
import { useWidth } from "~/hooks/useWidth";
import { useIdeCommands } from "~/lib/commands";
import { useGitStatus } from "~/lib/git";
import { keysOf, useCommand, keysLabel } from "~/lib/keybindings";
import { openIn, useCanOpenIn } from "~/lib/openIn";
import { getSetting, setSetting, useSetting } from "~/lib/settings";
import { cn, isComposing } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { panes, useDiffJump, useFiles, usePendingTerminalCommand, wsKey } from "~/state/panes";
import { useReview } from "~/state/review";
import { timelineKey, useAppStore, useNode, useSession, useTimeline } from "~/state/store";
import { openTimeline } from "~/state/sync";
import { attempt } from "~/state/toast";
import { tr, trx } from "~/lib/i18n";

const SIDEBAR = { min: 170, max: 640 };
const AUX = { min: 340, max: 900 };
const EDITOR_MIN = 280;
const ACTIVITY_BAR_WIDTH = 44;
const PANEL_MIN = 100;

function clamp(v: number, min: number, max: number): number {
  return Math.round(Math.max(min, Math.min(max, v)));
}

/** Fits the two sidebars inside available row width while keeping at least EDITOR_MIN for the editor. */
function fitSidebarWidths(
  availWidth: number,
  sidebarOpen: boolean,
  auxOpen: boolean,
  sidebarRaw: number,
  auxRaw: number,
): { sidebar: number; aux: number } {
  let sidebar = clamp(sidebarRaw, SIDEBAR.min, SIDEBAR.max);
  let aux = clamp(auxRaw, AUX.min, AUX.max);
  if (availWidth <= 0) return { sidebar, aux };
  const room = Math.max(0, availWidth - EDITOR_MIN);
  if (sidebarOpen && auxOpen) {
    const excess = sidebar + aux - room;
    if (excess > 0) {
      const cutSide = Math.min(excess, sidebar - SIDEBAR.min);
      sidebar -= cutSide;
      const cutAux = Math.min(excess - cutSide, aux - AUX.min);
      aux -= cutAux;
      const rem = excess - cutSide - cutAux;
      if (rem > 0) {
        const total = sidebar + aux;
        const ratio = total > 0 ? Math.max(0, (total - rem) / total) : 0;
        sidebar = Math.floor(sidebar * ratio);
        aux = Math.floor(aux * ratio);
      }
    }
  } else if (sidebarOpen) {
    sidebar = Math.min(sidebar, room);
  } else if (auxOpen) {
    aux = Math.min(aux, room);
  }
  return { sidebar, aux };
}

const VIEWS: { view: IdeView; title: string; icon: LucideIcon; keys?: string }[] = [
  { view: "files", title: tr("Explorer"), icon: FilesIcon, keys: keysOf("pane.files") },
  { view: "search", title: tr("Search"), icon: SearchIcon },
  { view: "review", title: tr("To review"), icon: CircleDotIcon },
  { view: "git", title: tr("Source control"), icon: GitBranchIcon, keys: keysOf("pane.diff") },
  { view: "extensions", title: tr("Extensions"), icon: BlocksIcon },
];

export function Workbench({ place, workspace, picker }: { place: IdePlace; workspace: Workspace; picker: ReactNode }) {
  const { nodeId } = place;
  const key = wsKey(nodeId, workspace.name);
  const navigate = useNavigate();
  const node = useNode(nodeId)!;
  const layout = useIdeLayout();
  const activityBarLocation = useSetting("ideActivityBarLocation");
  const sideBarLocation = useSetting("ideSideBarLocation");
  const statusBarVisible = useSetting("ideStatusBarVisible");
  const swapped = sideBarLocation === "right";
  const session = useSession(nodeId, place.session ?? "");
  // The chat the panel shows: quotes and notes go to it, its agent is followed. The panes need a scope even with none.
  const scope = place.session && timelineKey(nodeId, place.session);
  const paneScope = scope ?? `ide:${key}`;
  const review = useReview(nodeId, workspace.name);
  const git = useGitStatus(nodeId, workspace.name, "").status;
  const active = useFiles(key).active;
  const [cursor, setCursor] = useState<{ path: string; line: number; column: number }>();
  const editorStatus = useEditorStatus();
  const activeEditorStatus = editorStatus && editorStatus.wsKey === key && editorStatus.path === active ? editorStatus : null;
  const canOpenIn = useCanOpenIn();
  const nav = useNavHistory(key);
  const navSuppressRef = useRef<{ loc: NavLocation; until: number } | null>(null);
  const ideTarget = useMemo(() => ({ nodeId, workspace, scope: paneScope }), [nodeId, workspace, paneScope]);
  const commands = useIdeCommands(ideTarget);

  const handleCursor = (at: { path: string; line: number; column: number }) => {
    setCursor(at);
    const sup = navSuppressRef.current;
    if (sup && Date.now() < sup.until && sup.loc.path === at.path) {
      navSuppressRef.current = null;
      return;
    }
    navHistory.record(key, at);
  };

  const jumpHistory = (loc: NavLocation | undefined) => {
    if (!loc) return;
    navSuppressRef.current = { loc, until: Date.now() + 500 };
    if (loc.path === active && activeEditor.status()?.path === loc.path) {
      activeEditor.revealPosition(loc.line, loc.column);
    } else {
      panes.showFile(key, loc.path, loc.line);
    }
  };

  useEffect(() => panes.showIde(key, scope), [key, scope]);
  useEffect(() => {
    if (!place.file) return;
    filesView.refresh(key);
    panes.showFile(key, place.file, place.line);
  }, [key, place.file, place.line]);
  // The chat's "在终端运行" and its notes on diff lines come here, to the terminal panel and source control.
  const pendingCommand = usePendingTerminalCommand(key);
  useEffect(() => {
    if (pendingCommand) ideLayout.set({ panel: true });
  }, [pendingCommand]);
  const diffJump = useDiffJump((s) => s[key]);
  useEffect(() => {
    if (diffJump) ideLayout.set({ view: "git", sidebar: true });
  }, [diffJump]);
  useRefreshes(nodeId, workspace.name, key);
  const items = useTimeline(nodeId, place.session ?? "")?.items;
  useFollow(place, workspace, items);
  const running = session?.state === SessionState.RUNNING;
  const editingPath = useEditingPath(items, workspace, session?.worktreePath ?? "", running);

  // Once shown, the terminals stay mounted while the panel is folded, as their connections do.
  const [panelMounted, setPanelMounted] = useState(layout.panel);
  if (layout.panel && !panelMounted) setPanelMounted(true);

  const newTerminal = () => {
    const had = Object.values(useAppStore.getState().nodes[nodeId]?.terminals ?? {}).some(
      (t) => t.docked && t.workspace === workspace.name && t.agent === "",
    );
    ideLayout.set({ panel: true });
    if (!panelMounted && !had) return;
    void attempt(tr("Couldn't open a new terminal"), () => nodeApi(nodeId).terminals.createTerminal({ workspace: workspace.name, docked: true })).then((res) => {
      if (res?.terminal) panes.setTerminal(key, res.terminal.name);
    });
  };

  useCommand("sidebar.toggle", () => ideLayout.toggle("sidebar"));
  useCommand("pane.terminal", () => ideLayout.toggle("panel"));
  useCommand("pane.toggleArea", () => ideLayout.toggle("aux"));
  useCommand("pane.files", () => ideLayout.set({ view: "files", sidebar: true }));
  useCommand("pane.diff", () => ideLayout.set({ view: "git", sidebar: true }));
  useCommand("editor.open", () => openIn(getSetting("editor"), node.node, workspace.path, { directory: true }), canOpenIn);
  useCommand("nav.back", () => jumpHistory(navHistory.back(key)));
  useCommand("nav.forward", () => jumpHistory(navHistory.forward(key)));
  useCommand("terminal.new", newTerminal, !layout.panel);

  const sidebarRef = useRef<HTMLDivElement>(null);
  const auxRef = useRef<HTMLDivElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const [rowEl, setRowEl] = useState<HTMLDivElement | null>(null);
  const rowWidth = useWidth(rowEl);
  const availWidth =
    rowWidth > 0
      ? rowWidth - (activityBarLocation === "default" ? ACTIVITY_BAR_WIDTH : 0) - (layout.sidebar ? 1 : 0) - (layout.aux ? 1 : 0)
      : 0;
  const fitted = fitSidebarWidths(availWidth, layout.sidebar, layout.aux, layout.sidebarWidth, layout.auxWidth);
  const sidebarMax =
    availWidth > 0 ? Math.min(SIDEBAR.max, Math.max(SIDEBAR.min, availWidth - EDITOR_MIN - (layout.aux ? fitted.aux : 0))) : SIDEBAR.max;
  const auxMax =
    availWidth > 0 ? Math.min(AUX.max, Math.max(AUX.min, availWidth - EDITOR_MIN - (layout.sidebar ? fitted.sidebar : 0))) : AUX.max;
  // Dragged right or down is positive; a sidebar on the right grows when dragged left.
  const sidebarAt = (offset: number) => clamp(fitted.sidebar + (swapped ? -offset : offset), SIDEBAR.min, sidebarMax);
  const auxAt = (offset: number) => clamp(fitted.aux + (swapped ? offset : -offset), AUX.min, auxMax);
  const panelAt = (offset: number) => clamp(layout.panelHeight - offset, PANEL_MIN, bodyRef.current!.clientHeight * 0.75);

  const layoutButton = (label: string, Icon: LucideIcon, on: boolean, run: () => void, keys?: string) => (
    <Hint label={keys ? `${label} · ${keysLabel(keys)}` : label} side="bottom">
      <button
        type="button"
        aria-label={label}
        aria-pressed={on}
        data-drag-region="false"
        onClick={run}
        className="flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring aria-pressed:text-foreground [&_svg]:size-4"
      >
        <Icon />
      </button>
    </Hint>
  );
  const [PrimaryIcon, AuxIcon] = swapped ? [PanelRightIcon, PanelLeftIcon] : [PanelLeftIcon, PanelRightIcon];

  return (
    <>
      <TitleBar
        place={place}
        commands={commands}
        nav={
          <>
            <Hint label={tr("Back · {0}", keysLabel(keysOf("nav.back")))} side="bottom">
              <button
                type="button"
                aria-label={tr("Back")}
                data-drag-region="false"
                disabled={!nav.canBack}
                onClick={() => jumpHistory(navHistory.back(key))}
                className="flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-35 [&_svg]:size-3.5"
              >
                <ArrowLeftIcon />
              </button>
            </Hint>
            <Hint label={tr("Forward · {0}", keysLabel(keysOf("nav.forward")))} side="bottom">
              <button
                type="button"
                aria-label={tr("Forward")}
                data-drag-region="false"
                disabled={!nav.canForward}
                onClick={() => jumpHistory(navHistory.forward(key))}
                className="flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-35 [&_svg]:size-3.5"
              >
                <ArrowRightIcon />
              </button>
            </Hint>
          </>
        }
        actions={
          <>
            {layoutButton(tr("Primary sidebar"), PrimaryIcon, layout.sidebar, () => ideLayout.toggle("sidebar"), keysOf("sidebar.toggle"))}
            {layoutButton(tr("Terminal panel"), PanelBottomIcon, layout.panel, () => ideLayout.toggle("panel"), keysOf("pane.terminal"))}
            {layoutButton(tr("Agent chat"), AuxIcon, layout.aux, () => ideLayout.toggle("aux"), keysOf("pane.toggleArea"))}
            <Menu>
              <MenuTrigger
                aria-label={tr("Layout options")}
                data-drag-region="false"
                className="flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-accent hover:text-foreground data-popup-open:bg-accent [&_svg]:size-4"
              >
                <EllipsisIcon />
              </MenuTrigger>
              <MenuPopup align="end" className="w-60">
                <MenuCheckboxItem
                  variant="switch"
                  checked={swapped}
                  onCheckedChange={(on) => setSetting("ideSideBarLocation", on ? "right" : "left")}
                >
                  <span className="flex items-center gap-2">
                    <ArrowLeftRightIcon className="-mx-0.5 size-4 opacity-80" />{tr("Chat on the left, files on the right")}</span>
                </MenuCheckboxItem>
              </MenuPopup>
            </Menu>
          </>
        }
      >
        {picker}
      </TitleBar>
      <div ref={setRowEl} className={cn("flex min-h-0 flex-1 overflow-hidden", swapped && "flex-row-reverse")}>
        {activityBarLocation === "default" && (
          <ActivityBar layout={layout} orientation="side" swapped={swapped} reviewFiles={review?.files ?? 0} gitFiles={git?.files.length ?? 0} />
        )}
        {layout.sidebar && (
          <>
            <div ref={sidebarRef} className="flex min-w-0 shrink-0 flex-col bg-sidebar" style={{ width: fitted.sidebar }}>
              {activityBarLocation === "top" && (
                <ActivityBar layout={layout} orientation="top" swapped={swapped} reviewFiles={review?.files ?? 0} gitFiles={git?.files.length ?? 0} />
              )}
              <div className="min-h-0 flex-1">
                {layout.view === "files" && <ExplorerView nodeId={nodeId} workspace={workspace} active={active} />}
                {layout.view === "search" && <SearchView nodeId={nodeId} workspace={workspace} />}
                {layout.view === "review" && <ReviewView nodeId={nodeId} workspace={workspace} review={review} />}
                {layout.view === "git" && <ScmView nodeId={nodeId} workspace={workspace} />}
                {layout.view === "extensions" && <ExtensionsView scope={paneScope} nodeId={nodeId} workspace={workspace} active={active} />}
              </div>
            </div>
            <ResizeHandle
              orientation="vertical"
              label={tr("Resize primary sidebar")}
              onDrag={(offset) => (sidebarRef.current!.style.width = `${sidebarAt(offset)}px`)}
              onCommit={(offset) => ideLayout.set({ sidebarWidth: sidebarAt(offset) })}
            />
          </>
        )}
        <div ref={bodyRef} className="flex min-w-0 flex-1 flex-col">
          <EditorArea
            nodeId={nodeId}
            workspace={workspace}
            scope={scope}
            worktreePath={session?.worktreePath ?? ""}
            review={review}
            editingPath={editingPath}
            initialMode={place.mode}
            onCursor={handleCursor}
          />
          {panelMounted && (
            <div className={cn("flex shrink-0 flex-col", !layout.panel && "hidden")}>
              <ResizeHandle
                orientation="horizontal"
                label={tr("Resize terminal panel")}
                onDrag={(offset) => (panelRef.current!.style.height = `${panelAt(offset)}px`)}
                onCommit={(offset) => ideLayout.set({ panelHeight: panelAt(offset) })}
              />
              <div ref={panelRef} className="flex min-h-0 flex-col" style={{ height: layout.panelHeight }}>
                <TerminalPanel scope={paneScope} nodeId={nodeId} workspace={workspace} session={session} />
              </div>
            </div>
          )}
        </div>
        {layout.aux && (
          <ResizeHandle
            orientation="vertical"
            label={tr("Resize chat")}
            onDrag={(offset) => (auxRef.current!.style.width = `${auxAt(offset)}px`)}
            onCommit={(offset) => ideLayout.set({ auxWidth: auxAt(offset) })}
          />
        )}
        <aside
          ref={auxRef}
          aria-label={tr("Agent chat")}
          className={cn(
            "flex min-w-0 shrink-0 flex-col overflow-hidden bg-background",
            swapped ? "border-border-strong/60 border-r" : "border-border-strong/60 border-l",
            !layout.aux && "hidden",
          )}
          style={{ width: fitted.aux }}
        >
          <IdeAgentPanel
            nodeId={nodeId}
            workspace={workspace.name}
            session={place.session}
            onSession={(s) => void navigate({ ...ideLink(nodeId, workspace.name, s), replace: true })}
          />
        </aside>
      </div>
      {statusBarVisible && (
        <StatusBar>
          <span className="flex items-center gap-1.5 px-1.5" title={node.node.transport}>
            <span className={cn("size-1.5 rounded-full", node.node.state === NodeState.ONLINE ? "bg-success" : "bg-muted-foreground/50")} />
            {node.node.title}
          </span>
          {git?.repository && git.branch && (
            <span className="flex items-center gap-1 px-1.5">
              <GitBranchIcon className="size-3" />
              {git.branch}
            </span>
          )}
          {review !== undefined && review.files > 0 && (
            <button
              type="button"
              onClick={() => ideLayout.set({ view: "review", sidebar: true })}
              className="flex h-full cursor-pointer items-center gap-1 px-1.5 hover:bg-accent hover:text-foreground"
            >
              <CircleDotIcon className="size-3" />{trx("{0} files to review", review.files)}</button>
          )}
          {running && (
            <span className="flex items-center gap-1.5 px-1.5">
              <span className="size-1.5 rounded-full bg-clay status-pulse" />{tr("The agent is working")}</span>
          )}
          <span className="flex-1" />
          {activeEditorStatus ? (
            <EditorStatusItems status={activeEditorStatus} />
          ) : (
            cursor &&
            cursor.path === active && (
              <span className="px-1.5 tabular-nums">{trx("Ln {0}, Col {1}", cursor.line, cursor.column)}</span>
            )
          )}
          <AccountQuotaSlot surface="statusBar" />
        </StatusBar>
      )}
    </>
  );
}

/** Goes to each file the agent of the panel's session changes, unless following is paused; not to what it changed before. */
function useFollow(place: IdePlace, workspace: Workspace, items: Item[] | undefined) {
  const key = wsKey(place.nodeId, workspace.name);
  const live = useAppStore((s) => s.stream === "live");
  const session = useSession(place.nodeId, place.session ?? "");
  // Followed even when it lands with the turn's end, as a quick agent's edits do.
  const latest = useMemo(
    () => (session ? latestFileChange(items, workspace, session.worktreePath, false) : null),
    [items, workspace, session],
  );
  const seen = useRef<{ of: string; key: string | null }>(undefined);
  useEffect(() => {
    if (live && place.session) void attempt(tr("Couldn't open the session"), () => openTimeline(place.nodeId, place.session!));
  }, [live, place.nodeId, place.session]);
  useEffect(() => {
    if (!place.session || !items) return;
    const now = latest?.key ?? null;
    if (seen.current?.of !== place.session) {
      seen.current = { of: place.session, key: now };
      return;
    }
    if (now === seen.current.key) return;
    seen.current.key = now;
    if (latest) panes.followFile(timelineKey(place.nodeId, place.session), key, latest.path);
  }, [key, place.session, items, latest]);
}

function ActivityBar(p: { layout: IdeLayout; orientation: "top" | "side"; swapped: boolean; reviewFiles: number; gitFiles: number }) {
  const badge = (view: IdeView) => (view === "review" ? p.reviewFiles : view === "git" ? p.gitFiles : 0);
  const vertical = p.orientation === "side";
  return (
    <nav
      aria-label={tr("Activity bar")}
      className={cn(
        "flex shrink-0 items-center gap-0.5 border-divider bg-sidebar",
        vertical ? cn("w-11 flex-col py-1.5", p.swapped ? "border-l" : "border-r") : "h-9 border-b px-1.5",
      )}
    >
      {VIEWS.map(({ view, title, icon: Icon, keys }) => {
        const on = p.layout.sidebar && p.layout.view === view;
        const count = badge(view);
        return (
          <Hint key={view} label={keys ? `${title} · ${keysLabel(keys)}` : title} side={vertical ? (p.swapped ? "left" : "right") : "bottom"}>
            <button
              type="button"
              aria-label={title}
              aria-pressed={on}
              onClick={() => ideLayout.showView(view)}
              className={cn(
                "relative flex cursor-pointer items-center justify-center text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset [&_svg]:size-4",
                vertical ? "h-10 w-11" : "h-9 w-8",
                on && "text-foreground",
              )}
            >
              <Icon strokeWidth={1.6} />
              {on && (
                <span
                  className={cn(
                    "absolute rounded-full bg-foreground",
                    vertical ? cn("inset-y-2 w-0.5", p.swapped ? "right-0" : "left-0") : "inset-x-1.5 bottom-0 h-0.5",
                  )}
                />
              )}
              {count > 0 && (
                <span
                  className={cn(
                    "absolute flex h-3.5 min-w-3.5 items-center justify-center rounded-full bg-info px-1 font-semibold text-[9px] text-white tabular-nums",
                    vertical ? "end-1.5 top-1.5" : "end-0.5 top-1",
                  )}
                >
                  {count > 99 ? "99+" : count}
                </span>
              )}
            </button>
          </Hint>
        );
      })}
    </nav>
  );
}

const STATUS_BTN =
  "flex h-full cursor-pointer items-center px-1.5 outline-none transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent data-popup-open:text-foreground";

function EditorStatusItems({ status }: { status: EditorStatus }) {
  return (
    <>
      <button
        type="button"
        title={tr("Go to line (⌃G)")}
        onClick={() => activeEditor.trigger("editor.action.gotoLine")}
        className={cn(STATUS_BTN, "tabular-nums")}
      >{trx("Ln {0}, Col {1}", status.line, status.column)}</button>
      <Menu>
        <MenuTrigger aria-label={tr("Change indentation")} title={tr("Indentation settings")} className={cn(STATUS_BTN, "tabular-nums")}>
          {status.insertSpaces ? tr("Spaces: {0}", status.tabSize) : tr("Tab size: {0}", status.tabSize)}
        </MenuTrigger>
        <MenuPopup side="top" align="end" className="w-44">
          <MenuRadioGroup
            value={status.insertSpaces ? "spaces" : "tabs"}
            onValueChange={(v) => activeEditor.setIndentation({ insertSpaces: v === "spaces" })}
          >
            <MenuRadioItem value="spaces" closeOnClick className="min-h-7 py-1 text-[13px]">{tr("Indent using spaces")}</MenuRadioItem>
            <MenuRadioItem value="tabs" closeOnClick className="min-h-7 py-1 text-[13px]">{tr("Indent using tabs")}</MenuRadioItem>
          </MenuRadioGroup>
          <MenuSeparator />
          <MenuRadioGroup
            value={String(status.tabSize)}
            onValueChange={(v) => activeEditor.setIndentation({ tabSize: Number(v) })}
          >
            {[2, 4, 8].map((n) => (
              <MenuRadioItem key={n} value={String(n)} closeOnClick className="min-h-7 py-1 text-[13px] tabular-nums">{trx("Indent size: {0}", n)}</MenuRadioItem>
            ))}
          </MenuRadioGroup>
        </MenuPopup>
      </Menu>
      <span className="px-1.5" title={tr("File encoding (always UTF-8)")}>
        UTF-8
      </span>
      <Menu>
        <MenuTrigger aria-label={tr("Change line endings")} title={tr("End of line sequence")} className={STATUS_BTN}>
          {status.eol}
        </MenuTrigger>
        <MenuPopup side="top" align="end" className="w-32">
          <MenuRadioGroup value={status.eol} onValueChange={(v) => activeEditor.setEol(v as EolKind)}>
            <MenuRadioItem value="LF" closeOnClick className="min-h-7 py-1 text-[13px]">
              LF
            </MenuRadioItem>
            <MenuRadioItem value="CRLF" closeOnClick className="min-h-7 py-1 text-[13px]">
              CRLF
            </MenuRadioItem>
          </MenuRadioGroup>
        </MenuPopup>
      </Menu>
      <LanguagePicker language={status.language} />
    </>
  );
}

function LanguagePicker({ language }: { language: string }) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const q = query.trim().toLowerCase();
  const shown = q === "" ? EDITOR_LANGUAGES : EDITOR_LANGUAGES.filter((l) => l.label.toLowerCase().includes(q) || l.id.includes(q));
  const current = Math.min(active, shown.length - 1);

  const pick = (id: string) => {
    setOpen(false);
    setQuery("");
    void activeEditor.setLanguage(id);
  };

  return (
    <Popover
      open={open}
      onOpenChange={(o) => {
        setOpen(o);
        if (o) {
          setQuery("");
          setActive(0);
        }
      }}
    >
      <PopoverTrigger aria-label={tr("Change language mode")} title={tr("Select language mode")} className={STATUS_BTN}>
        {languageLabel(language)}
      </PopoverTrigger>
      <PopoverPopup side="top" align="end" className="w-60 [&_[data-slot=popover-viewport]]:p-0">
        <div className="flex flex-col">
          <label className="flex h-9 shrink-0 items-center gap-2 border-divider border-b px-2.5 text-[13px]">
            <SearchIcon className="size-3.5 shrink-0 text-muted-foreground" />
            <input
              autoFocus
              value={query}
              placeholder={tr("Search language modes…")}
              onChange={(e) => {
                setQuery(e.target.value);
                setActive(0);
              }}
              onKeyDown={(e) => {
                if (isComposing(e.nativeEvent) || shown.length === 0) return;
                if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                  e.preventDefault();
                  setActive((current + (e.key === "ArrowDown" ? 1 : shown.length - 1)) % shown.length);
                } else if (e.key === "Enter") {
                  e.preventDefault();
                  pick(shown[current]!.id);
                }
              }}
              className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-muted-foreground"
            />
          </label>
          <div role="listbox" aria-label={tr("Language mode")} className="pane-scroll max-h-64 overflow-y-auto p-1">
            {shown.length === 0 && <p className="py-4 text-center text-muted-foreground text-xs">{tr("No matching languages")}</p>}
            {shown.map((l, i) => (
              <button
                key={l.id}
                type="button"
                role="option"
                aria-selected={i === current}
                onMouseMove={() => setActive(i)}
                onClick={() => pick(l.id)}
                className={cn(
                  "flex w-full cursor-pointer items-center justify-between gap-2 rounded-md px-2 py-1 text-left text-[13px] outline-none",
                  i === current && "bg-accent",
                )}
              >
                <span className="truncate">{l.label}</span>
                <span className="shrink-0 font-mono text-[11px] text-muted-foreground">{l.id}</span>
              </button>
            ))}
          </div>
        </div>
      </PopoverPopup>
    </Popover>
  );
}

/** The bottom panel: the workspace's terminals, their actions in the panel's title row. */
function TerminalPanel(p: { scope: string; nodeId: string; workspace: Workspace; session: Session | undefined }) {
  const [actions, setActions] = useState<HTMLElement | null>(null);
  return (
    <section aria-label={tr("Terminal panel")} className="flex min-h-0 flex-1 flex-col bg-background">
      <div className="flex h-8 shrink-0 items-center gap-2 ps-3 pe-1.5">
        <span className="border-foreground border-b py-1 font-medium text-[11px] uppercase tracking-wider">{tr("Terminal")}</span>
        <div className="flex-1" />
        <div ref={setActions} className="flex items-center gap-0.5" />
        <Hint label={tr("Collapse panel")} side="top">
          <button
            type="button"
            aria-label={tr("Collapse panel")}
            onClick={() => ideLayout.set({ panel: false })}
            className="flex size-7 cursor-pointer items-center justify-center rounded-lg text-subtle outline-none hover:bg-accent hover:text-foreground [&_svg]:size-4"
          >
            <XIcon />
          </button>
        </Hint>
      </div>
      <PanePlacementContext value={{ mode: "columns", active: true, actions }}>
        <TerminalsPane scope={p.scope} nodeId={p.nodeId} workspace={p.workspace} session={p.session} />
      </PanePlacementContext>
    </section>
  );
}
