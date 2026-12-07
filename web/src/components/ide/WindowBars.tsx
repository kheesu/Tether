// The IDE window's title bar and status bar (docs/ide.md §16.2, §17.3).

import { useNavigate } from "@tanstack/react-router";
import { ArrowUpRightIcon, SettingsIcon } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";

import { MenuBar } from "~/components/ide/MenuBar";
import { agentsTarget, lastAgentsPage, type IdePlace } from "~/components/ide/route";
import { useOpenSettings } from "~/components/settings/navigation";
import { Hint } from "~/components/ui/hint";
import type { IdeCommand } from "~/lib/commands";
import { hasCustomTitleBar, onDesktopDragMouseDown } from "~/lib/desktop";
import { keysLabel, keysOf } from "~/lib/keybindings";
import { useSetting } from "~/lib/settings";
import { cn } from "~/lib/utils";
import { useAppStore } from "~/state/store";
import { tr } from "~/lib/i18n";

/**
 * The window's top row: logo, menu bar (folding to ☰ when narrow), navigation
 * arrows, centered project switcher, layout toggles, settings icon, and the
 * pill back to the Agents window.
 */
export function TitleBar({
  place,
  commands,
  nav,
  children,
  actions,
}: {
  place: IdePlace | undefined;
  commands: IdeCommand[];
  nav?: ReactNode;
  children: ReactNode;
  actions?: ReactNode;
}) {
  const navigate = useNavigate();
  const openSettings = useOpenSettings();
  const menuBarVisibility = useSetting("ideMenuBarVisibility");
  const titleBar = hasCustomTitleBar();
  const headerRef = useRef<HTMLElement>(null);
  const [compact, setCompact] = useState(false);

  useEffect(() => {
    const el = headerRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    // Measure usable inner width so left/right titlebar control insets are accounted for.
    const sync = () => {
      const cs = getComputedStyle(el);
      const pad = (Number.parseFloat(cs.paddingLeft) || 0) + (Number.parseFloat(cs.paddingRight) || 0);
      setCompact(el.clientWidth > 0 && el.clientWidth - pad < 884);
    };
    sync();
    const ro = new ResizeObserver(sync);
    ro.observe(el);
    return () => ro.disconnect();
  }, [titleBar]);

  return (
    <header
      ref={headerRef}
      data-drag-region={titleBar ? "" : undefined}
      onMouseDown={titleBar ? onDesktopDragMouseDown : undefined}
      className={cn(
        "flex h-9 shrink-0 items-center gap-1 border-divider border-b bg-sidebar px-2",
        titleBar && "titlebar-inset-start titlebar-inset-end",
      )}
    >
      <img src="/favicon.svg" alt="" className="mx-1 size-4 shrink-0" />
      {menuBarVisibility !== "hidden" && <MenuBar commands={commands} compact={menuBarVisibility === "compact" || compact} />}
      {nav && <div className="ms-1 flex shrink-0 items-center gap-0.5">{nav}</div>}
      <div className="flex min-w-0 flex-1 items-center justify-center px-2">{children}</div>
      <div className="flex shrink-0 items-center gap-0.5">
        {actions}
        <Hint label={tr("Settings · {0}", keysLabel(keysOf("settings.open")))} side="bottom">
          <button
            type="button"
            aria-label={tr("Settings")}
            data-drag-region="false"
            onClick={() => openSettings("general")}
            className="flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring [&_svg]:size-4"
          >
            <SettingsIcon />
          </button>
        </Hint>
        <button
          type="button"
          data-drag-region="false"
          onClick={() => void navigate({ href: agentsTarget(place, lastAgentsPage()) })}
          className="ms-1 inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-full bg-primary px-2.5 font-medium text-primary-foreground text-xs outline-none transition-opacity hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring"
        >{tr("Agents window")}<ArrowUpRightIcon className="size-3.5" />
        </button>
      </div>
    </header>
  );
}

/** The window's bottom row; the workbench fills it with what the open project has to say. */
export function StatusBar({ children }: { children?: ReactNode }) {
  const stream = useAppStore((s) => s.stream);
  return (
    <footer className="flex h-6 shrink-0 items-center gap-0.5 border-divider border-t bg-sidebar px-1.5 text-[12px] text-muted-foreground">
      {children ?? (
        <span className="flex items-center gap-1.5 px-1.5">
          <span className={cn("size-1.5 rounded-full", stream === "live" ? "bg-success" : "bg-warning")} />
          {stream === "live" ? tr("Connected") : tr("Connecting…")}
        </span>
      )}
    </footer>
  );
}
