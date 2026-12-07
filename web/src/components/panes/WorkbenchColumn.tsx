// A column of the work area: a header level with the chat's holding the
// column's tabs, the shown pane's actions and the column's own (split,
// maximize), over the panes it keeps. A pane that retains stays mounted out
// of sight and out of reach while another tab shows (after Orca's
// RetainedPaneHost), so a terminal switched back to is there at once, still
// connected; the others mount again when shown.

import { Columns2Icon, EllipsisIcon, Maximize2Icon, Minimize2Icon, PlusIcon, XIcon } from "lucide-react";
import { useState, type ReactNode } from "react";

import type { Session } from "@trizano/proto/node/v1/session";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { NewTabLauncher } from "~/components/panes/NewTabLauncher";
import { PaneButton, PanePlacementContext } from "~/components/panes/PaneFrame";
import { PaneAreaToggle } from "~/components/panes/PaneToggle";
import { PANES } from "~/components/panes/registry";
import { StatusPill, type SessionStatus } from "~/components/SessionBits";
import { Button } from "~/components/ui/button";
import { ContextMenu, ContextMenuItem, ContextMenuPopup, ContextMenuSeparator, ContextMenuTrigger } from "~/components/ui/context-menu";
import { Hint } from "~/components/ui/hint";
import { Kbd } from "~/components/ui/kbd";
import { Menu, MenuItem, MenuPopup, MenuShortcut, MenuTrigger } from "~/components/ui/menu";
import { SidebarTrigger, useSidebar } from "~/components/ui/sidebar";
import { hasCustomTitleBar, onDesktopDragMouseDown } from "~/lib/desktop";
import { keysLabel, keysOf } from "~/lib/keybindings";
import { cn } from "~/lib/utils";
import { canMoveToOtherColumn, panes, type PaneKind, type PaneLayout } from "~/state/panes";
import { tr } from "~/lib/i18n";

interface ColumnProps {
  scope: string;
  nodeId: string;
  session: Session;
  workspace: Workspace;
  mode: "columns" | "overlay";
  layout: PaneLayout;
  index: number;
  /** Whether a pane may go to a column of its own, which needs the room for two. */
  canSplit: boolean;
  /** Shows the transient "新标签页" launcher tab in this column. */
  showLauncher?: boolean;
  /** Shows the Codex-style top-right collapse button on the rightmost column. */
  showAreaToggle?: boolean;
  /** Whether the header sits along the top edge of the window (draggable on custom titlebar). */
  flushTop?: boolean;
  /** Whether a maximized header touches the window's top-left edge. */
  flushLeft?: boolean;
  /** Whether the rightmost column touches the window's top-right edge. */
  flushRight?: boolean;
  status?: SessionStatus;
  pane: (kind: PaneKind) => ReactNode;
}

/**
 * The maximized column is lifted out to cover the chat and the other column:
 * its nearest positioned ancestor is the session's main area, or the floating column.
 */
export function WorkbenchColumn(p: ColumnProps) {
  const column = p.layout.columns[p.index]!;
  const { maximized } = p.layout;
  const lifted = maximized !== null && column.panes.includes(maximized);
  const [actions, setActions] = useState<HTMLElement | null>(null);
  // The panes shown since the column came: a pane that retains mounts when first shown, not before.
  const [seen, setSeen] = useState<PaneKind[]>([column.active]);
  if (!seen.includes(column.active)) setSeen([...seen, column.active]);
  const launcherActive = Boolean(p.showLauncher);

  return (
    <div
      // A column under the maximized one is out of reach of the keyboard and screen readers too.
      inert={maximized !== null && !lifted}
      className={cn("flex min-h-0 min-w-0 flex-1 flex-col bg-background", lifted && "absolute inset-0 z-30")}
    >
      <ColumnHeader {...p} lifted={lifted} launcherActive={launcherActive} onActions={setActions} />
      <div className="relative flex min-h-0 flex-1 flex-col">
        {column.panes.map((kind) => {
          const active = !launcherActive && kind === column.active;
          if (!active && !(PANES[kind].retain && seen.includes(kind))) return null;
          return (
            <div key={kind} inert={!active} className={cn("min-h-0 flex-1 flex-col", active ? "flex" : "hidden")}>
              <PanePlacementContext value={{ mode: p.mode, active, actions }}>{p.pane(kind)}</PanePlacementContext>
            </div>
          );
        })}
        {launcherActive && (
          <NewTabLauncher scope={p.scope} nodeId={p.nodeId} session={p.session} workspace={p.workspace} />
        )}
      </div>
    </div>
  );
}

function ColumnHeader(
  p: ColumnProps & { lifted: boolean; launcherActive: boolean; onActions: (el: HTMLElement | null) => void },
) {
  const column = p.layout.columns[p.index]!;
  const { open: sidebarOpen, isMobile } = useSidebar();
  const sidebarAway = isMobile || !sidebarOpen;
  // On desktop with a custom title bar, the header is draggable and double-click maximizes the window.
  const titleBar = hasCustomTitleBar();
  const drag = titleBar && (p.flushTop ?? true);
  const toggleMaximized = () => panes.maximize(p.scope, p.lifted ? null : column.active);
  const split = p.canSplit && !p.lifted && !p.launcherActive;
  const showToggle = p.showAreaToggle || p.lifted;
  const flushStart = (p.flushLeft ?? true) && p.lifted && sidebarAway;
  const flushEnd = (p.flushRight ?? true) && showToggle;
  return (
    <header
      data-drag-region={drag ? "" : undefined}
      onMouseDown={drag ? onDesktopDragMouseDown : undefined}
      onDoubleClick={
        drag
          ? undefined
          : (e) => {
              if (!(e.target as Element).closest("button, input, [role=tab]")) toggleMaximized();
            }
      }
      className={cn(
        "@container/pane-header hairline-b flex h-(--pane-header-height) shrink-0 items-center gap-1 border-divider border-b ps-1.5 pe-2",
        titleBar && flushStart && "titlebar-inset-start",
        titleBar && flushEnd && "titlebar-inset-end",
      )}
    >
      {flushStart && (
        <Hint
          label={
            <span className="flex items-center gap-2">{tr("Expand sidebar")}{" "}<Kbd keys={keysOf("sidebar.toggle")} />
            </span>
          }
          side="bottom"
        >
          <SidebarTrigger className="size-7 shrink-0 text-muted-foreground hover:text-foreground" />
        </Hint>
      )}
      {/* The tabs take the room they need first; only past the header's width do they scroll. */}
      <div role="tablist" aria-label={tr("Pane")} className="flex min-w-0 shrink items-center gap-0.5 overflow-x-auto [scrollbar-width:none]">
        {column.panes.map((kind) => (
          <Tab key={kind} {...p} kind={kind} active={!p.launcherActive && kind === column.active} />
        ))}
        {p.launcherActive && (
          <div
            data-selected=""
            className="flex h-7 shrink-0 items-center gap-1 rounded-lg bg-selected ps-2.5 pe-0.5 text-[13px] text-foreground"
          >
            <span role="tab" aria-selected className="truncate">{tr("New tab")}</span>
            <button
              type="button"
              aria-label={tr("Close new tab")}
              onClick={() => panes.closeLauncher(p.scope)}
              className="flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-md opacity-60 hover:bg-accent hover:opacity-100 [&_svg]:size-3"
            >
              <XIcon />
            </button>
          </div>
        )}
      </div>
      {!p.launcherActive && (
        <PaneButton icon={PlusIcon} label={tr("New tab")} onClick={() => panes.openLauncher(p.scope)} />
      )}
      {p.lifted && p.status && (
        <Hint label={tr("Back to chat")} side="bottom">
          <button
            type="button"
            onClick={() => panes.maximize(p.scope, null)}
            className="inline-flex h-7 shrink-0 cursor-pointer items-center rounded-md px-1.5 outline-none transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
          >
            <StatusPill status={p.status} />
          </button>
        </Hint>
      )}
      {/* The shown pane's actions come here, in the room the tabs leave; in a narrow column they give way first. */}
      <div ref={p.onActions} className="flex min-w-0 flex-1 items-center justify-end" />
      {split && (
        <PaneButton
          icon={Columns2Icon}
          label={splitLabel(p.layout)}
          disabled={!canMoveToOtherColumn(p.layout, column.active)}
          onClick={() => panes.moveToOtherColumn(p.scope, column.active)}
        />
      )}
      {p.lifted && p.layout.maximized === "diff" ? (
        <Button variant="ghost" size="sm" onClick={toggleMaximized} className="shrink-0 text-subtle hover:text-foreground">
          <Minimize2Icon />{tr("Exit full-screen view")}</Button>
      ) : (
        <PaneButton icon={p.lifted ? Minimize2Icon : Maximize2Icon} label={p.lifted ? tr("Restore") : tr("Maximize")} onClick={toggleMaximized} />
      )}
      <Menu>
        <Hint label={tr("Pane layout")} side="bottom">
          <MenuTrigger
            aria-label={tr("Pane layout")}
            className="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-lg text-muted-foreground outline-none transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent [&_svg]:size-4"
          >
            <EllipsisIcon />
          </MenuTrigger>
        </Hint>
        <MenuPopup align="end" className="w-60">
          <MenuItem onClick={() => panes.toggleMaximized(p.scope)}>
            {p.layout.maximized ? <Minimize2Icon /> : <Maximize2Icon />}
            {p.layout.maximized ? tr("Restore pane") : tr("Maximize pane")}
            <MenuShortcut>{keysLabel(keysOf("pane.maximize"))}</MenuShortcut>
          </MenuItem>
          <MenuItem onClick={() => panes.closeAll(p.scope)}>
            <XIcon />{tr("Close all panes")}<MenuShortcut>{keysLabel(keysOf("pane.closeAll"))}</MenuShortcut>
          </MenuItem>
        </MenuPopup>
      </Menu>
      {showToggle && <PaneAreaToggle scope={p.scope} nodeId={p.nodeId} session={p.session} expanded />}
    </header>
  );
}

const splitLabel = (layout: PaneLayout) => (layout.columns.length === 1 ? tr("Split into a new column on the right") : tr("Move to the other column"));

function Tab(p: ColumnProps & { kind: PaneKind; active: boolean }) {
  const { title, icon: Icon } = PANES[p.kind];
  const maximized = p.layout.maximized === p.kind;
  const close = () => panes.close(p.scope, p.kind);
  return (
    <ContextMenu>
      <ContextMenuTrigger
        render={
          <div
            data-selected={p.active || undefined}
            onAuxClick={(e) => e.button === 1 && close()}
            className={cn(
              "group/tab flex h-7 shrink-0 items-center rounded-lg ps-2 pe-0.5 text-[13px] transition-colors",
              p.active ? "bg-selected text-foreground" : "text-subtle hover:bg-accent hover:text-foreground",
            )}
          />
        }
      >
        <button
          type="button"
          role="tab"
          aria-selected={p.active}
          title={title}
          onClick={() => panes.open(p.scope, p.kind)}
          className="flex min-w-0 cursor-pointer items-center gap-1.5 pe-1 outline-none focus-visible:underline"
        >
          <Icon className="size-3.5 shrink-0" />
          {/* A narrow header keeps the shown tab's title longest. */}
          <span className={cn("truncate", p.active ? "@max-[16rem]/pane-header:hidden" : "@max-[26rem]/pane-header:hidden")}>{title}</span>
        </button>
        <button
          type="button"
          aria-label={tr("Close the {0}", title)}
          onClick={close}
          className={cn(
            "flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-md hover:bg-accent [&_svg]:size-3",
            // Out of reach until the tab is hovered, so a tap meant for the tab never closes it.
            p.active ? "opacity-60 hover:opacity-100" : "pointer-events-none opacity-0 group-hover/tab:pointer-events-auto group-hover/tab:opacity-60",
          )}
        >
          <XIcon />
        </button>
      </ContextMenuTrigger>
      <ContextMenuPopup>
        {p.canSplit && (
          <ContextMenuItem
            disabled={p.layout.maximized !== null || !canMoveToOtherColumn(p.layout, p.kind)}
            onClick={() => panes.moveToOtherColumn(p.scope, p.kind)}
          >
            <Columns2Icon />
            {splitLabel(p.layout)}
          </ContextMenuItem>
        )}
        <ContextMenuItem onClick={() => panes.maximize(p.scope, maximized ? null : p.kind)}>
          {maximized ? <Minimize2Icon /> : <Maximize2Icon />}
          {maximized ? tr("Restore") : tr("Maximize")}
        </ContextMenuItem>
        <ContextMenuSeparator />
        <ContextMenuItem onClick={close}>
          <XIcon />{tr("Close")}</ContextMenuItem>
      </ContextMenuPopup>
    </ContextMenu>
  );
}
