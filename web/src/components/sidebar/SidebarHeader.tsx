import { Link } from "@tanstack/react-router";

import { Hint } from "~/components/ui/hint";
import { SidebarHeader as SidebarHeaderSlot, SidebarTrigger } from "~/components/ui/sidebar";
import { hasCustomTitleBar, onDesktopDragMouseDown } from "~/lib/desktop";
import { cn } from "~/lib/utils";
import { tr } from "~/lib/i18n";

export function SidebarHeader() {
  const titleBar = hasCustomTitleBar();
  return (
    <SidebarHeaderSlot
      data-drag-region={titleBar ? "" : undefined}
      onMouseDown={titleBar ? onDesktopDragMouseDown : undefined}
      className={cn(
        "h-(--workspace-topbar-height) shrink-0 flex-row items-center justify-between gap-2 px-3 py-0",
        titleBar && "titlebar-inset-start",
      )}
    >
      <Link
        to="/"
        className="flex min-w-0 items-center gap-2 rounded-lg px-1 py-1 outline-none transition-colors hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-ring"
      >
        <img src="/favicon.svg" alt="" className="size-5 shrink-0" />
        <span className="truncate font-semibold text-[15px] tracking-tight text-sidebar-foreground">Trizano</span>
      </Link>
      <Hint label={tr("Collapse sidebar (⌘B)")} side="bottom">
        <SidebarTrigger className="size-7 text-sidebar-muted-foreground hover:text-sidebar-foreground" />
      </Hint>
    </SidebarHeaderSlot>
  );
}
