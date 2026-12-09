import { ArchiveIcon, ExternalLinkIcon, LaptopIcon, Link2Icon, Settings2Icon } from "lucide-react";
import { useEffect } from "react";

import { undoArchive } from "~/components/session/SessionActions";
import { useOpenSettings } from "~/components/settings/navigation";
import { AccountQuotaSlot } from "~/plugins/QuotaPluginSlot";
import { Hint } from "~/components/ui/hint";
import { Kbd } from "~/components/ui/kbd";
import { SidebarFooter as SidebarFooterSlot, useSidebar } from "~/components/ui/sidebar";
import { desktopOpenExternal, getDesktopState, isDesktop } from "~/lib/desktop";
import { isMac } from "~/lib/platform";
import { cn, isComposing } from "~/lib/utils";
import { useAppStore } from "~/state/store";

import { archiveUndo, useArchiveUndo } from "./archiveUndo";
import { tr, trx } from "~/lib/i18n";

const STREAM = {
  live: { label: tr("Connected"), dot: "bg-success" },
  connecting: { label: tr("Connecting to hub…"), dot: "bg-muted-foreground" },
  reconnecting: { label: tr("Reconnecting…"), dot: "bg-warning" },
} as const;

export function SidebarFooter() {
  const streamKey = useAppStore((s) => s.stream);
  const stream = STREAM[streamKey];
  const entries = useAppStore((s) => s.entries);
  const desktopState = useAppStore((s) => s.desktopState);
  const openSettings = useOpenSettings();
  const desktop = isDesktop();

  useEffect(() => {
    if (!desktop) return;
    let alive = true;
    const refresh = () => {
      void getDesktopState()
        .then((s) => {
          if (alive) useAppStore.setState({ desktopState: s });
        })
        .catch(() => {});
    };
    refresh();
    const timer = setInterval(refresh, 15_000);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  }, [desktop]);

  const activeRemote = desktopState?.hubs.find((h) => h.id === desktopState.activeId);
  const multiEntry = desktopState?.mode === "remote" && Boolean(activeRemote) && entries.length > 1;
  const remoteHint = multiEntry
    ? `${activeRemote!.title} · ${activeRemote!.currentOrigin}`
    : tr("Switch desktop mode or manage hub connections");
  const streamHint =
    streamKey === "live" && multiEntry ? tr("Connected · via {0}", activeRemote!.currentTitle) : stream.label;

  return (
    <SidebarFooterSlot className="hairline-t flex-col gap-1 border-sidebar-border/80 border-t px-2 py-1.5">
      {desktop && desktopState && (
        <div className="flex items-center gap-1 rounded-lg border border-sidebar-border/70 bg-card/50 px-2 py-1 text-[11px]">
          <Hint label={remoteHint}>
            <button
              type="button"
              onClick={() => openSettings("devices")}
              className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left text-sidebar-foreground/85 hover:text-sidebar-foreground"
            >
              {desktopState.mode === "standalone" ? (
                <>
                  <LaptopIcon className="size-3 shrink-0 text-primary" />
                  <span className="truncate font-mono">{trx("Local endpoint :{0}", desktopState.standalone.port)}</span>
                </>
              ) : (
                <>
                  <Link2Icon className="size-3 shrink-0 text-primary" />
                  <span className="truncate">{trx("Sync · {0}", multiEntry ? activeRemote!.currentTitle : (activeRemote?.title ?? tr("Remote hub")))}</span>
                </>
              )}
            </button>
          </Hint>
          {desktopState.mode === "standalone" && desktopState.standalone.running && (
            <Hint label={tr("Open the local web in a browser ({0})", desktopState.standalone.webUrl)}>
              <button
                type="button"
                onClick={() => void desktopOpenExternal(desktopState.standalone.webUrl)}
                className="flex size-5 shrink-0 cursor-pointer items-center justify-center rounded text-sidebar-muted-foreground hover:bg-sidebar-accent hover:text-sidebar-foreground"
                aria-label={tr("Open local web")}
              >
                <ExternalLinkIcon className="size-3" />
              </button>
            </Hint>
          )}
        </div>
      )}
      <AccountQuotaSlot surface="sidebar" />
      <div className="relative flex items-center gap-1">
        <UndoBar />
        <Hint
          label={
            <span className="flex items-center gap-2">{tr("Open settings")}{" "}<Kbd keys="mod+," />
            </span>
          }
        >
          <button
            type="button"
            onClick={() => openSettings("general")}
            className="flex h-8 flex-1 cursor-pointer items-center gap-2 rounded-lg px-(--sidebar-row-content-inset) text-[13px] text-sidebar-foreground/85 outline-none transition-colors hover:bg-sidebar-accent hover:text-sidebar-foreground focus-visible:ring-2 focus-visible:ring-ring"
          >
            <Settings2Icon className="size-4 shrink-0 text-sidebar-muted-foreground" />
            <span>{tr("Settings")}</span>
          </button>
        </Hint>
        <Hint label={streamHint}>
          <span
            className="flex h-8 shrink-0 items-center gap-1.5 px-2 text-[11px] text-sidebar-muted-foreground"
            role="status"
            aria-label={streamHint}
          >
            <span className={cn("size-1.5 rounded-full", stream.dot)} />
            <span className="hidden sm:inline">{stream.label}</span>
          </span>
        </Hint>
      </div>
    </SidebarFooterSlot>
  );
}

/**
 * The undo of the archive made last, laid over the settings row so nothing
 * above it moves; it registers as on screen while the sidebar shows.
 */
function UndoBar() {
  const pending = useArchiveUndo((s) => s.pending);
  const { open, isMobile } = useSidebar();
  // A phone mounts the sidebar only while its sheet shows.
  const onScreen = isMobile || open;
  useEffect(() => (onScreen ? archiveUndo.show() : undefined), [onScreen]);
  if (!pending) return null;
  return (
    <div
      role="status"
      className="absolute inset-0 z-10 flex items-center gap-2 rounded-lg bg-sidebar-accent ps-(--sidebar-row-content-inset) pe-1 text-[13px] text-sidebar-foreground"
    >
      <ArchiveIcon className="size-3.5 shrink-0 text-sidebar-muted-foreground" />
      <span className="min-w-0 flex-1 truncate">{trx("Archived “{0}”", pending.session.title)}</span>
      <Hint
        label={
          <span className="flex items-center gap-2">{tr("Undo archive")}{" "}<Kbd keys="mod+z" />
          </span>
        }
      >
        <button
          type="button"
          onClick={undoArchive}
          className="h-6 shrink-0 cursor-pointer rounded-md px-2 font-medium text-primary text-xs outline-none hover:bg-sidebar focus-visible:ring-2 focus-visible:ring-ring"
        >{tr("Undo")}</button>
      </Hint>
    </div>
  );
}

/** Mod+Z undoes the archive on offer, unless the keys are a field's own undo or a terminal's. */
export function useArchiveUndoShortcut() {
  const pending = useArchiveUndo((s) => s.pending !== null);
  useEffect(() => {
    if (!pending) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key.toLowerCase() !== "z" || !(isMac ? e.metaKey : e.ctrlKey) || e.shiftKey || e.altKey || isComposing(e)) return;
      const target = e.target as HTMLElement;
      if (target.isContentEditable || target.closest("input, textarea, select, [data-terminal]")) return;
      e.preventDefault();
      undoArchive();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [pending]);
}
