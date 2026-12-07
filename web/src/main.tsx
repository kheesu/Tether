import {
  Outlet,
  RouterProvider,
  createRootRoute,
  createRoute,
  createRouter,
  redirect,
  useLocation,
  useMatches,
  useNavigate,
} from "@tanstack/react-router";
import { StrictMode, useEffect } from "react";
import { createRoot } from "react-dom/client";

import { AppSidebar, SidebarCommands } from "~/components/AppSidebar";
import { CommandPalette } from "~/components/CommandPalette";
import { EntryFallbackBanner } from "~/components/EntryFallbackBanner";
import { FilePicker } from "~/components/FilePicker";
import { IdeWindow } from "~/components/ide/IdeWindow";
import { idePlace, ideSearch, rememberAgentsPage } from "~/components/ide/route";
import { NotificationCoordinator } from "~/components/NotificationCoordinator";
import { PairingRequests } from "~/components/PairingRequests";
import { SignIn } from "~/components/SignIn";
import { SplitStage } from "~/components/session/SplitStage";
import { useOpenSettings } from "~/components/settings/navigation";
import { SettingsModal } from "~/components/settings/SettingsModal";
import { TerminalPage } from "~/components/terminal/TerminalPage";
import { MachinesView } from "~/components/machines/MachinesView";
import { UsageView } from "~/components/usage/UsageView";
import { Toaster } from "~/components/Toaster";
import { Button } from "~/components/ui/button";
import { ConfirmHost } from "~/components/ui/confirm";
import { HintHost } from "~/components/ui/hint";
import { Sidebar, SidebarInset, SidebarProvider, SidebarRail, SidebarTrigger, useSidebar } from "~/components/ui/sidebar";
import { Spinner } from "~/components/ui/spinner";
import { useSettingsEffects } from "~/hooks/useSettingsEffects";
import { getDesktopState, hasCustomTitleBar, isDesktop, onDesktopDragMouseDown } from "~/lib/desktop";
import { bootAndConnectStandalone, connectDesktopHub } from "~/lib/desktopAuth";
import { useCommand } from "~/lib/keybindings";
import { cn } from "~/lib/utils";
import { checkSignIn, useAuth } from "~/state/auth";
import { resetAppStore } from "~/state/store";
import { runSync } from "~/state/sync";

import "~/hooks/useTheme";
import "./index.css";
import { tr, trx } from "~/lib/i18n";

const SIDEBAR_WIDTH_KEY = "trizano:sidebar-width";
const SIDEBAR_MIN_WIDTH = 13 * 16;
const MAIN_MIN_WIDTH = 40 * 16;

interface RootSearch {
  /** The settings page shown over the current page. */
  settings?: string;
}

const rootRoute = createRootRoute({
  validateSearch: (search: Record<string, unknown>): RootSearch =>
    typeof search.settings === "string" ? { settings: search.settings } : {},
  component: function Root() {
    const { settings } = rootRoute.useSearch();
    const openSettings = useOpenSettings();
    const href = useLocation({ select: (l) => l.href });
    // The IDE window is the whole window: it has no app sidebar (docs/ide.md §16.1).
    const ide = useMatches({ select: (matches) => matches.some((m) => m.routeId.startsWith("/ide")) });
    // The IDE window goes back to the Agents window's page shown last.
    useEffect(() => rememberAgentsPage(href), [href]);
    useCommand("settings.open", () => openSettings("general"));
    useCommand("shortcuts.show", () => openSettings("keybindings"));
    return (
      <SidebarProvider className="min-h-0! flex-1" defaultOpen>
        {ide ? (
          <div className="flex min-h-0 min-w-0 flex-1 flex-col">
            {!isDesktop() && <EntryFallbackBanner />}
            <Outlet />
          </div>
        ) : (
          <>
            <Sidebar
              side="left"
              collapsible="offcanvas"
              className="border-sidebar-border border-r bg-sidebar text-sidebar-foreground"
              resizable={{
                minWidth: SIDEBAR_MIN_WIDTH,
                shouldAcceptWidth: ({ nextWidth, wrapper }) => wrapper.clientWidth - nextWidth >= MAIN_MIN_WIDTH,
                storageKey: SIDEBAR_WIDTH_KEY,
              }}
            >
              <AppSidebar />
              <SidebarRail />
            </Sidebar>
            <SidebarInset className="min-h-0">
              {!isDesktop() && <EntryFallbackBanner />}
              <Outlet />
            </SidebarInset>
            <SidebarCommands />
          </>
        )}
        <PairingRequests />
        <CommandPalette />
        <FilePicker />
        <NotificationCoordinator />
        {settings !== undefined && <SettingsModal section={settings} />}
      </SidebarProvider>
    );
  },
});

interface NewSessionSearch {
  node?: string;
  workspace?: string;
  worktree?: string;
  kind?: "discussion";
  mode?: string;
}

// Pathless layout route shared by `/` and `/s/$node/$session` so switching
// focus between a session pane and a new-session pane never unmounts SplitStage.
const stageRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "_stage",
  component: SplitStage,
});

const indexRoute = createRoute({
  getParentRoute: () => stageRoute,
  path: "/",
  validateSearch: (search: Record<string, unknown>): NewSessionSearch => ({
    ...(typeof search.node === "string" ? { node: search.node } : {}),
    ...(typeof search.workspace === "string" ? { workspace: search.workspace } : {}),
    ...(typeof search.worktree === "string" && search.worktree !== "" ? { worktree: search.worktree } : {}),
    ...(search.kind === "discussion" ? { kind: "discussion" as const } : {}),
    ...(typeof search.mode === "string" && search.mode !== "" ? { mode: search.mode } : {}),
  }),
  component: () => null,
});

const sessionRoute = createRoute({
  getParentRoute: () => stageRoute,
  path: "/s/$node/$session",
  component: () => null,
});

const terminalRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/t/$node/$terminal",
  component: function TerminalRoute() {
    const { node, terminal } = terminalRoute.useParams();
    return <TerminalPage nodeId={node} name={`terminals/${terminal}`} />;
  },
});

const ideWelcomeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/ide",
  component: () => <IdeWindow place={undefined} />,
});

const ideRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/ide/$node/$workspace",
  validateSearch: ideSearch,
  component: function IdePage() {
    return <IdeWindow place={idePlace(ideRoute.useParams(), ideRoute.useSearch())} />;
  },
});

const usageRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/usage",
  component: UsageView,
});

const machinesRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/machines",
  component: MachinesView,
});

// Settings live over whatever page is open; their old paths open them over the new-session page.
const settingsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/settings",
  beforeLoad: () => {
    throw redirect({ to: "/", search: { settings: "general" } });
  },
});

const settingsSectionRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/settings/$section",
  beforeLoad: ({ params }) => {
    throw redirect({ to: "/", search: { settings: params.section } });
  },
});

/** A path no route takes, e.g. an old link; the sidebar stays, with a way home. */
function NotFound() {
  const navigate = useNavigate();
  const { isMobile, open } = useSidebar();
  const sidebarAway = isMobile || !open;
  const titleBar = hasCustomTitleBar();
  return (
    <div className="flex min-h-0 flex-1 flex-col bg-background">
      <header
        data-drag-region={titleBar ? "" : undefined}
        onMouseDown={titleBar ? onDesktopDragMouseDown : undefined}
        className={cn(
          "glass-header hairline-b flex h-(--workspace-topbar-height) shrink-0 items-center gap-2 border-divider border-b px-3",
          titleBar && sidebarAway && "titlebar-inset-start",
          titleBar && "titlebar-inset-end",
        )}
      >
        {sidebarAway && <SidebarTrigger className="size-7 text-muted-foreground hover:text-foreground" />}
      </header>
      <main className="flex flex-1 flex-col items-center justify-center gap-3 p-4 text-sm">
        <p className="text-muted-foreground">{tr("Page not found")}</p>
        <Button variant="outline" onClick={() => void navigate({ to: "/" })}>{tr("Back to home")}</Button>
      </main>
    </div>
  );
}

const router = createRouter({
  routeTree: rootRoute.addChildren([
    stageRoute.addChildren([indexRoute, sessionRoute]),
    terminalRoute,
    ideWelcomeRoute,
    ideRoute,
    usageRoute,
    machinesRoute,
    settingsRoute,
    settingsSectionRoute,
  ]),
  defaultNotFoundComponent: NotFound,
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

/** Shows the app to a signed-in device, kept in sync while it stays signed in. */
function AuthGate() {
  const me = useAuth((s) => s.me);
  const error = useAuth((s) => s.error);
  const connection = useAuth((s) => s.connection);
  const signedIn = me?.name;
  useSettingsEffects();
  useEffect(() => {
    if (!isDesktop()) {
      void checkSignIn();
      return;
    }
    void (async () => {
      try {
        const st = await getDesktopState();
        if (st.mode === "unset") {
          // First launch: go straight to dual-mode onboarding (Standalone vs Remote Sync).
          useAuth.setState({ me: null, error: undefined });
          return;
        }
        // A remote hub whose token expired takes the DeviceKey of its pairing, as the local endpoint does.
        const signIn =
          st.mode === "standalone"
            ? await bootAndConnectStandalone({
                port: st.standalone.port,
                listenAll: st.standalone.listenAll,
                deviceTitle: st.deviceTitle,
              })
            : await connectDesktopHub(st);
        useAuth.setState({ me: signIn?.device ?? null, error: undefined });
      } catch (err) {
        useAuth.setState({ me: undefined, error: err instanceof Error ? err.message : String(err) });
      }
    })();
  }, []);
  // A new connection (the desktop moved hubs) starts the sync over even for the same device.
  useEffect(() => {
    if (!signedIn) return;
    const abort = new AbortController();
    void runSync(abort.signal);
    return () => {
      abort.abort();
      resetAppStore();
    };
  }, [signedIn, connection]);

  if (me === undefined) {
    if (error && isDesktop()) {
      return <SignIn connectionError={error} />;
    }
    return error ? (
      <main className="flex flex-1 flex-col items-center justify-center gap-3 p-4 text-sm">
        <p>{trx("Can't connect to the hub: {0}", error)}</p>
        <Button variant="outline" onClick={() => void checkSignIn()}>{tr("Retry")}</Button>
      </main>
    ) : (
      <Connecting />
    );
  }
  return me ? <RouterProvider router={router} /> : <SignIn />;
}

/** What shows while the hub has not yet said who this device is. */
function Connecting() {
  return (
    <main className="relative flex flex-1 flex-col items-center justify-center gap-3 bg-background p-4">
      {hasCustomTitleBar() && (
        <div data-drag-region onMouseDown={onDesktopDragMouseDown} className="fixed inset-x-0 top-0 h-10" />
      )}
      <div className="flex items-center gap-2">
        <img src="/favicon.svg" alt="" className="size-7" />
        <span className="font-semibold text-base tracking-tight">Trizano</span>
      </div>
      <p className="flex items-center gap-2 text-muted-foreground text-xs">
        <Spinner className="size-3.5" />{tr("Connecting…")}</p>
    </main>
  );
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <HintHost>
      <AuthGate />
      <Toaster />
      <ConfirmHost />
    </HintHost>
  </StrictMode>,
);
