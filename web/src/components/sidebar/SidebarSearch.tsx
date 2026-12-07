import { CheckCheckIcon, SearchIcon, SlidersHorizontalIcon, XIcon } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import { Hint } from "~/components/ui/hint";
import {
  Menu,
  MenuGroup,
  MenuGroupLabel,
  MenuPopup,
  MenuRadioGroup,
  MenuRadioItem,
  MenuSeparator,
  MenuTrigger,
} from "~/components/ui/menu";
import { useSidebar } from "~/components/ui/sidebar";
import { modalOpen } from "~/lib/keybindings";
import { setSetting, useSetting } from "~/lib/settings";
import { cn, isComposing } from "~/lib/utils";

import type { SessionSort } from "./model";
import { sidebarView, useSidebarView } from "./view";
import { tr } from "~/lib/i18n";

/**
 * Compact "会话" section header with inline Search toggle and View dropdown.
 * Pressing "/" anywhere outside a text field opens and focuses the search bar.
 */
export function SidebarSearch({
  value,
  onChange,
  activityCount = 0,
  completedCount = 0,
  onMarkAllRead,
}: {
  value: string;
  onChange: (value: string) => void;
  activityCount?: number;
  completedCount?: number;
  onMarkAllRead?: () => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  const root = useRef<HTMLDivElement>(null);
  const [searchOpen, setSearchOpen] = useState(value !== "");
  const activityOnly = useSidebarView((s) => s.activityOnly);
  const sessionSort = useSetting("sessionSort");
  const hideChildSessions = useSetting("hideChildSessions");
  const { state, isMobile } = useSidebar();
  // Collapsed on a desktop, the sidebar is still mounted, out of view.
  const collapsed = useRef(false);
  collapsed.current = !isMobile && state === "collapsed";

  const openAndFocus = () => {
    setSearchOpen(true);
    requestAnimationFrame(() => input.current?.focus());
  };

  useEffect(() => {
    const focus = (e: KeyboardEvent) => {
      if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey || isComposing(e) || typing(e.target)) return;
      if (collapsed.current || modalOpen(root.current)) return;
      e.preventDefault();
      openAndFocus();
    };
    window.addEventListener("keydown", focus);
    return () => window.removeEventListener("keydown", focus);
  }, []);

  const showingInput = searchOpen || value !== "";

  return (
    <div ref={root} className="mx-2 mt-2 mb-1 flex shrink-0 flex-col gap-1.5">
      <div className="flex h-7 items-center gap-1 px-(--sidebar-row-content-inset)">
        <span className="font-medium text-xs text-sidebar-muted-foreground">
          {activityOnly ? tr("Active and pending") : tr("Sessions")}
        </span>
        <div className="ms-auto flex items-center gap-0.5">
          {!activityOnly && completedCount > 0 && onMarkAllRead && (
            <Hint label={tr("Mark all read ({0} finished)", completedCount)}>
              <button
                type="button"
                aria-label={tr("Mark all read")}
                onClick={onMarkAllRead}
                className="flex size-6.5 cursor-pointer items-center justify-center rounded-md text-sidebar-muted-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <CheckCheckIcon className="size-3.5" />
              </button>
            </Hint>
          )}
          <Hint label={tr("Search sessions (/)")}>
            <button
              type="button"
              aria-pressed={showingInput}
              aria-label={tr("Search sessions")}
              onClick={() => {
                if (showingInput && value === "") setSearchOpen(false);
                else openAndFocus();
              }}
              className={cn(
                "flex size-6.5 cursor-pointer items-center justify-center rounded-md transition-colors",
                showingInput
                  ? "bg-sidebar-selected text-sidebar-foreground"
                  : "text-sidebar-muted-foreground hover:bg-sidebar-accent hover:text-sidebar-foreground",
              )}
            >
              <SearchIcon className="size-3.5" />
            </button>
          </Hint>
          <Menu>
            <Hint label={tr("Views")}>
              <MenuTrigger
                aria-label={tr("Views")}
                className={cn(
                  "relative flex size-6.5 cursor-pointer items-center justify-center rounded-md outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-sidebar-accent",
                  activityOnly
                    ? "bg-sidebar-selected text-sidebar-foreground"
                    : "text-sidebar-muted-foreground hover:bg-sidebar-accent hover:text-sidebar-foreground",
                )}
              >
                <SlidersHorizontalIcon className="size-3.5" />
                {activityCount > 0 ? (
                  <span className="absolute -top-0.5 -right-0.5 flex size-3.5 items-center justify-center rounded-full bg-clay font-semibold text-[9px] text-white tabular-nums">
                    {activityCount > 9 ? "9+" : activityCount}
                  </span>
                ) : (
                  (activityOnly || hideChildSessions) && (
                    <span className="absolute top-0.5 right-0.5 size-1.5 rounded-full bg-clay" />
                  )
                )}
              </MenuTrigger>
            </Hint>
            <MenuPopup align="end" className="w-48">
              <MenuGroup>
                <MenuGroupLabel>{tr("Filter")}</MenuGroupLabel>
                <MenuRadioGroup
                  value={activityOnly ? "activity" : "all"}
                  onValueChange={(v) => sidebarView.setActivityOnly(v === "activity")}
                >
                  <MenuRadioItem value="all" closeOnClick>{tr("All sessions")}</MenuRadioItem>
                  <MenuRadioItem value="activity" closeOnClick>
                    <span className="flex w-full items-center justify-between gap-2">
                      <span>{tr("Active and pending")}</span>
                      {activityCount > 0 && (
                        <span className="rounded-full bg-clay/15 px-1.5 font-medium text-[11px] text-clay tabular-nums">
                          {activityCount}
                        </span>
                      )}
                    </span>
                  </MenuRadioItem>
                </MenuRadioGroup>
              </MenuGroup>
              <MenuSeparator />
              <MenuGroup>
                <MenuGroupLabel>{tr("sort")}</MenuGroupLabel>
                <MenuRadioGroup
                  value={sessionSort}
                  onValueChange={(v) => setSetting("sessionSort", v as SessionSort)}
                >
                  <MenuRadioItem value="activity" closeOnClick>{tr("Recently active")}</MenuRadioItem>
                  <MenuRadioItem value="created" closeOnClick>{tr("Created")}</MenuRadioItem>
                </MenuRadioGroup>
              </MenuGroup>
              <MenuSeparator />
              <MenuGroup>
                <MenuGroupLabel>{tr("Child session")}</MenuGroupLabel>
                <MenuRadioGroup
                  value={hideChildSessions ? "hide" : "show"}
                  onValueChange={(v) => setSetting("hideChildSessions", v === "hide")}
                >
                  <MenuRadioItem value="show" closeOnClick>{tr("Show child sessions")}</MenuRadioItem>
                  <MenuRadioItem value="hide" closeOnClick>{tr("Hide child sessions")}</MenuRadioItem>
                </MenuRadioGroup>
              </MenuGroup>
            </MenuPopup>
          </Menu>
        </div>
      </div>
      {showingInput && (
        <label className="flex h-8 min-w-0 cursor-text items-center gap-1.5 rounded-lg border border-sidebar-border bg-background/70 px-2.5 text-sidebar-muted-foreground text-xs transition-colors focus-within:border-ring/60 focus-within:bg-background focus-within:ring-1 focus-within:ring-ring/35">
          <SearchIcon className="size-3.5 shrink-0" />
          <input
            ref={input}
            type="search"
            value={value}
            onChange={(e) => onChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key !== "Escape" || isComposing(e.nativeEvent)) return;
              // Clears the search only; on a phone the sidebar's sheet would close on it too.
              e.stopPropagation();
              onChange("");
              setSearchOpen(false);
              e.currentTarget.blur();
            }}
            placeholder={tr("Filter session titles…")}
            aria-label={tr("Search sessions")}
            className="min-w-0 flex-1 bg-transparent text-sidebar-foreground text-xs outline-none placeholder:text-sidebar-muted-foreground [&::-webkit-search-cancel-button]:hidden"
          />
          <button
            type="button"
            aria-label={tr("Close search")}
            onClick={() => {
              onChange("");
              setSearchOpen(false);
            }}
            className="flex size-4 shrink-0 cursor-pointer items-center justify-center rounded text-sidebar-muted-foreground hover:text-sidebar-foreground"
          >
            <XIcon className="size-3" />
          </button>
        </label>
      )}
    </div>
  );
}

function typing(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && (target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName));
}
