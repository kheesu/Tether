import { Link } from "@tanstack/react-router";
import { HouseIcon } from "lucide-react";

import { Button } from "~/components/ui/button";
import { SidebarTrigger, useSidebar } from "~/components/ui/sidebar";
import { Spinner } from "~/components/ui/spinner";
import { hasCustomTitleBar, onDesktopDragMouseDown } from "~/lib/desktop";
import { cn } from "~/lib/utils";
import { tr } from "~/lib/i18n";

/**
 * A page whose thing is not there (yet): a spinner while the store loads,
 * then the message with a way home. Its header keeps the sidebar's toggle,
 * the only other way out on a phone.
 */
export function MissingView({ loading, message }: { loading: boolean; message: string }) {
  const { open, isMobile } = useSidebar();
  const sidebarAway = isMobile || !open;
  const titleBar = hasCustomTitleBar();
  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col">
      <header
        data-drag-region={titleBar ? "" : undefined}
        onMouseDown={titleBar ? onDesktopDragMouseDown : undefined}
        className={cn(
          "glass-header flex h-(--workspace-topbar-height) shrink-0 items-center border-divider border-b px-3",
          titleBar && sidebarAway && "titlebar-inset-start",
          titleBar && "titlebar-inset-end",
        )}
      >
        {sidebarAway && <SidebarTrigger className="-ms-1 size-7 text-muted-foreground hover:text-foreground" />}
      </header>
      <div className="flex flex-1 flex-col items-center justify-center gap-3 text-muted-foreground text-sm">
        {loading ? (
          <Spinner />
        ) : (
          <>
            <p>{message}</p>
            <Button size="sm" variant="outline" render={<Link to="/" />}>
              <HouseIcon />{tr("Back to home")}</Button>
          </>
        )}
      </div>
    </div>
  );
}
