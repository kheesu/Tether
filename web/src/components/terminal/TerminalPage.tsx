import { CheckIcon, ChevronDownIcon, FolderIcon, PencilIcon, PlusIcon, SearchIcon, ServerIcon, SquareTerminalIcon, XIcon } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { useNavigate } from "@tanstack/react-router";

import { TerminalState, type Shell } from "@trizano/proto/node/v1/terminal";

import { AgentIcon } from "~/components/AgentIcon";
import { IdeButton } from "~/components/ide/IdeButton";
import { FindBar } from "~/components/panes/terminal/FindBar";
import { MobileTerminalBar } from "~/components/panes/terminal/MobileTerminalBar";
import { XtermView, type XtermApi } from "~/components/panes/terminal/XtermView";
import { Button } from "~/components/ui/button";
import { confirm } from "~/components/ui/confirm";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "~/components/ui/menu";
import { SidebarTrigger, useSidebar } from "~/components/ui/sidebar";
import { Spinner } from "~/components/ui/spinner";
import { hasCustomTitleBar, onDesktopDragMouseDown } from "~/lib/desktop";
import { keysLabel, TERMINAL_FIND_KEYS } from "~/lib/keybindings";
import { getSetting } from "~/lib/settings";
import { cn, isComposing } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { panes, useTerminalShell } from "~/state/panes";
import { useAppStore, useNode } from "~/state/store";
import { attempt } from "~/state/toast";
import { tr } from "~/lib/i18n";

/** A live shell or agent CLI terminal, full page. */
export function TerminalPage({ nodeId, name }: { nodeId: string; name: string }) {
  const node = useNode(nodeId);
  const terminal = node?.terminals[name];
  const live = useAppStore((s) => s.stream === "live");
  const navigate = useNavigate();
  const [api, setApi] = useState<XtermApi>();
  const [finding, setFinding] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [shells, setShells] = useState<Shell[]>([]);
  const savedShell = useTerminalShell(nodeId);

  useEffect(() => {
    setRenaming(false);
  }, [nodeId, name]);

  useEffect(() => {
    if (!node) return;
    let alive = true;
    setShells([]);
    void attempt(tr("Couldn't get the shell list"), () => nodeApi(nodeId).terminals.listShells({})).then((res) => {
      if (alive && res) setShells(res.shells);
    });
    return () => {
      alive = false;
    };
  }, [nodeId, node !== undefined]);

  if (!node || !terminal) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        <PageHeader />
        <main className="flex flex-1 flex-col items-center justify-center gap-3 p-4 text-muted-foreground text-sm">
          {live ? (
            <>
              <p>{tr("This terminal is closed")}</p>
              <Button variant="outline" onClick={() => void navigate({ to: "/" })}>{tr("Back to home")}</Button>
            </>
          ) : (
            <Spinner />
          )}
        </main>
      </div>
    );
  }
  const workspace = node.workspaces[terminal.workspace];
  const activeShellId = (savedShell && shells.some((s) => s.id === savedShell) ? savedShell : "") || shells.find((s) => s.isDefault)?.id || "";

  const createShell = async (shell?: string) => {
    if (shell) panes.setTerminalShell(nodeId, shell);
    const chosen = shell ?? (savedShell && shells.some((s) => s.id === savedShell) ? savedShell : "");
    const res = await attempt(tr("Couldn't open a new terminal"), () =>
      nodeApi(nodeId).terminals.createTerminal({ workspace: terminal.workspace, shell: chosen }),
    );
    if (res) void navigate({ to: "/t/$node/$terminal", params: { node: nodeId, terminal: res.terminal!.name.slice("terminals/".length) } });
  };

  const rename = (title: string) => {
    setRenaming(false);
    if (!title || title === terminal.title) return;
    void attempt(tr("Couldn't rename the terminal"), () => nodeApi(nodeId).terminals.updateTerminal({ name, title }));
  };

  const close = async () => {
    if (getSetting("confirmTerminalClose") && terminal.state === TerminalState.RUNNING) {
      const ok = await confirm({ title: tr("Close terminal \"{0}\"?", terminal.title), description: tr("Processes running in it will be ended."), action: tr("Close"), destructive: true });
      if (!ok) return;
    }
    const done = await attempt(tr("Couldn't close the terminal"), () => nodeApi(nodeId).terminals.killTerminal({ name }));
    if (done) void navigate({ to: "/" });
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <PageHeader>
        {terminal.agent ? <AgentIcon agent={terminal.agent} /> : <SquareTerminalIcon className="size-4 shrink-0 text-muted-foreground" />}
        {renaming ? (
          <input
            autoFocus
            aria-label={tr("Terminal name")}
            defaultValue={terminal.title}
            onFocus={(e) => e.currentTarget.select()}
            onBlur={(e) => rename(e.currentTarget.value.trim())}
            onKeyDown={(e) => {
              if (isComposing(e.nativeEvent) || (e.key !== "Enter" && e.key !== "Escape")) return;
              if (e.key === "Escape") e.currentTarget.value = terminal.title;
              e.currentTarget.blur();
            }}
            className="w-40 rounded-sm bg-transparent px-1 font-medium text-sm outline-none ring-1 ring-ring/50 ring-inset focus:ring-ring"
          />
        ) : (
          <h1
            className="min-w-0 truncate font-medium text-sm"
            title={tr("Double-click to rename")}
            onDoubleClick={() => setRenaming(true)}
          >
            {terminal.title}
          </h1>
        )}
        {terminal.state === TerminalState.EXITED && <span className="text-muted-foreground text-xs">{tr("Exited")}</span>}
        <span className="ml-1 hidden min-w-0 items-center gap-1.5 truncate text-muted-foreground text-xs sm:flex">
          <ServerIcon className="size-3" />
          {node.node.title}
          <FolderIcon className="ml-1 size-3" />
          <span className="truncate" title={workspace?.path}>
            {workspace?.title}
          </span>
        </span>
        <div className="flex-1" />
        <div className="flex items-center">
          <Button variant="ghost" size="icon-sm" onClick={() => void createShell()} aria-label={tr("New terminal")} title={tr("New terminal")}>
            <PlusIcon />
          </Button>
          {shells.length > 1 && (
            <Menu>
              <MenuTrigger
                aria-label={tr("Choose terminal shell")}
                title={tr("Choose a shell for a new terminal")}
                className="flex h-7 w-4 cursor-pointer items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent [&_svg]:size-3.5"
              >
                <ChevronDownIcon />
              </MenuTrigger>
              <MenuPopup align="end" className="w-52">
                {shells.map((sh) => (
                  <MenuItem key={sh.id} onClick={() => void createShell(sh.id)}>
                    <CheckIcon className={sh.id === activeShellId ? "opacity-100" : "opacity-0"} />
                    <span className="min-w-0 flex-1 truncate">{sh.title}</span>
                    {sh.isDefault && <span className="text-2xs text-muted-foreground">{tr("Default")}</span>}
                  </MenuItem>
                ))}
              </MenuPopup>
            </Menu>
          )}
        </div>
        <Button variant="ghost" size="icon-sm" onClick={() => setRenaming(true)} aria-label={tr("Rename terminal")} title={tr("Rename terminal")}>
          <PencilIcon />
        </Button>
        <IdeButton nodeId={nodeId} workspace={terminal.workspace} />
        <Button
          variant="ghost"
          size="icon-sm"
          disabled={!api}
          onClick={() => setFinding(true)}
          aria-label={tr("Find in terminal")}
          title={tr("Find in terminal · {0}", keysLabel(TERMINAL_FIND_KEYS))}
        >
          <SearchIcon />
        </Button>
        <Button variant="ghost" size="icon-sm" onClick={() => void close()} aria-label={tr("Close terminal")} title={tr("Close terminal")}>
          <XIcon />
        </Button>
      </PageHeader>
      {finding && api && <FindBar api={api} onClose={() => setFinding(false)} />}
      <div className="min-h-0 flex-1 bg-background">
        <XtermView key={name} nodeId={nodeId} name={name} autoFocus onApi={setApi} onFind={() => setFinding(true)} />
      </div>
      <MobileTerminalBar api={api} />
    </div>
  );
}

/** The page's header: title bar on a Mac, past the traffic lights and with the sidebar's toggle while the sidebar is away. */
function PageHeader({ children }: { children?: ReactNode }) {
  const { isMobile, open } = useSidebar();
  const sidebarAway = isMobile || !open;
  const titleBar = hasCustomTitleBar();
  return (
    <header
      data-drag-region={titleBar ? "" : undefined}
      onMouseDown={titleBar ? onDesktopDragMouseDown : undefined}
      className={cn(
        "flex h-(--workspace-topbar-height) shrink-0 items-center gap-2 border-divider border-b px-3",
        titleBar && sidebarAway && "titlebar-inset-start",
        titleBar && "titlebar-inset-end",
      )}
    >
      {sidebarAway && <SidebarTrigger className="size-7 text-muted-foreground hover:text-foreground" />}
      {children}
    </header>
  );
}
