import { timestampMs } from "@bufbuild/protobuf/wkt";
import {
  CheckIcon,
  ChevronDownIcon,
  EllipsisIcon,
  EraserIcon,
  PencilIcon,
  PictureInPicture2Icon,
  PlusIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SearchIcon,
  TypeIcon,
  XIcon,
} from "lucide-react";
import { use, useEffect, useMemo, useRef, useState } from "react";

import { TerminalState, type Shell, type Terminal } from "@trizano/proto/node/v1/terminal";

import { PaneEmpty } from "~/components/panes/PaneEmpty";
import { FindBar } from "~/components/panes/terminal/FindBar";
import { PaneButton, PaneFrame, PanePlacementContext } from "~/components/panes/PaneFrame";
import { PaneTabs } from "~/components/panes/PaneTabs";
import type { PaneProps } from "~/components/panes/registry";
import { MobileTerminalBar } from "~/components/panes/terminal/MobileTerminalBar";
import type { TerminalStatus } from "~/components/panes/terminal/socket";
import { XtermView, type XtermApi } from "~/components/panes/terminal/XtermView";
import { useSessionHandlers } from "~/components/session/useSessionHandlers";
import { Button } from "~/components/ui/button";
import { confirm } from "~/components/ui/confirm";
import { Input } from "~/components/ui/input";
import { Spinner } from "~/components/ui/spinner";
import {
  Menu,
  MenuItem,
  MenuPopup,
  MenuRadioGroup,
  MenuRadioItem,
  MenuSeparator,
  MenuShortcut,
  MenuSub,
  MenuSubPopup,
  MenuSubTrigger,
  MenuTrigger,
} from "~/components/ui/menu";
import { keysLabel, TERMINAL_FIND_KEYS, useCommand } from "~/lib/keybindings";
import { getSetting, setSetting, useSetting } from "~/lib/settings";
import { isComposing } from "~/lib/utils";
import { isExternalPath, slashPath } from "~/lib/paths";
import { nodeApi } from "~/rpc/client";
import { panes, usePaneViewOf, usePendingTerminalCommand, useTerminal, useTerminalShell, wsKey } from "~/state/panes";
import { useAppStore } from "~/state/store";
import { attempt, toast } from "~/state/toast";
import { tr, trx } from "~/lib/i18n";

/** Fallback shell titles for legacy terminals persisted before Terminal.shell existed. */
const LEGACY_SHELLS = new Set(["bash", "zsh", "sh", "fish", "dash", "ksh", "tcsh", "nu", "pwsh", "powershell", "cmd"]);
const FONT_SIZES = [12, 13, 14, 16];
const NONE: Record<string, Terminal> = {};

function terminalLabel(t: Terminal, i: number, shells: Shell[]): string {
  if (t.script) return t.title;
  const defaultShell = shells.find((s) => s.isDefault);
  const matchedShell = t.shell ? shells.find((s) => s.id === t.shell) : undefined;
  // When a node offers multiple shells, keep non-default shell titles (e.g. "Git Bash", "Ubuntu (WSL)") visible on the tab.
  if (matchedShell) {
    if (t.title !== matchedShell.title) return t.title;
    if (shells.length > 1 && defaultShell && matchedShell.id !== defaultShell.id) return t.title;
    return tr("Terminal {0}", i + 1);
  }
  if (t.shell !== "" && t.title === t.shell) return tr("Terminal {0}", i + 1);
  if (t.shell === "" && LEGACY_SHELLS.has(t.title)) return tr("Terminal {0}", i + 1);
  return t.title;
}
const idOf = (name: string) => name.slice("terminals/".length);

/** Workspaces whose first terminal is being made, so a pane mounted twice makes one. */
const autoCreating = new Set<string>();

/**
 * The workspace's shells, in tabs: Claude Desktop's terminal pane. A pane
 * opened on a workspace without one starts one. The IDE window may show it
 * with no session, whose worktree paths it would otherwise open.
 */
export function TerminalsPane({
  scope,
  nodeId,
  session,
  workspace,
}: Pick<PaneProps, "scope" | "nodeId" | "workspace"> & { session: PaneProps["session"] | undefined }) {
  const key = wsKey(nodeId, workspace.name);
  const all = useAppStore((s) => s.nodes[nodeId]?.terminals ?? NONE);
  // A restarted terminal keeps the place of the one it replaced.
  const [placeOf, setPlaceOf] = useState<Record<string, number>>({});
  const terminals = useMemo(() => {
    const place = (t: Terminal) => placeOf[t.name] ?? timestampMs(t.createTime!);
    return Object.values(all)
      .filter((t) => t.docked && t.workspace === workspace.name && t.agent === "")
      .sort((a, b) => place(a) - place(b));
  }, [all, workspace.name, placeOf]);
  const chosen = useTerminal(key);
  const current = terminals.find((t) => t.name === chosen) ?? terminals.at(-1);
  const [api, setApi] = useState<XtermApi>();
  // Bumped by "重新连接", which attaches the shown terminal afresh after the hub closed it for good.
  const [attachment, setAttachment] = useState(0);
  // Of the view it came from: a terminal switched to starts with no notice.
  const [status, setStatus] = useState<{ of: string; status: TerminalStatus }>();
  // View key whose XtermView has attached and rendered its initial snapshot or prompt output.
  const [readyView, setReadyView] = useState<string>();
  const pendingInsertCreate = useRef<number | null>(null);
  const { onOpenFile } = useSessionHandlers(nodeId, session?.name ?? "", scope);
  const [renaming, setRenaming] = useState(false);
  const [finding, setFinding] = useState(false);
  const [starting, setStarting] = useState(false);
  // The shell takes the keyboard when the pane, or a terminal in it, is asked for; not when the pane mounts again.
  const asked = usePaneViewOf(scope).asked === "terminal";
  const [picked, setPicked] = useState(false);
  const fontSize = useSetting("terminalFontSize");
  const savedShell = useTerminalShell(nodeId);
  const [shells, setShells] = useState<Shell[]>([]);
  const [shellsLoaded, setShellsLoaded] = useState(false);
  // A phone has no windows to pop a terminal out to.
  const sheet = use(PanePlacementContext).mode === "sheet";
  const rpc = nodeApi(nodeId).terminals;

  useEffect(() => {
    let alive = true;
    setShells([]);
    setShellsLoaded(false);
    void attempt(tr("Couldn't get the shell list"), () => rpc.listShells({}))
      .then((res) => {
        if (alive && res) setShells(res.shells);
      })
      .finally(() => {
        if (alive) setShellsLoaded(true);
      });
    return () => {
      alive = false;
    };
  }, [nodeId, rpc]);

  const preferredShell = useMemo(() => {
    if (!savedShell) return "";
    if (!shellsLoaded) return savedShell;
    return shells.some((s) => s.id === savedShell) ? savedShell : "";
  }, [savedShell, shells, shellsLoaded]);
  const activeShellId = preferredShell || shells.find((s) => s.isDefault)?.id || "";
  const labelOf = (t: Terminal, i: number) => terminalLabel(t, i, shells);

  const show = (name: string) => {
    panes.setTerminal(key, name);
    setPicked(true);
  };

  const create = async (from?: Terminal, command?: string, shellOverride?: string) => {
    const shell = shellOverride ?? (from ? from.shell : preferredShell);
    const res = await attempt(tr("Couldn't open a new terminal"), () =>
      rpc.createTerminal({
        workspace: workspace.name,
        size: api?.size(),
        script: from?.script ?? "",
        command: command ?? "",
        shell,
        docked: true,
      }),
    );
    if (!res) return;
    const made = res.terminal!;
    show(made.name);
    return made;
  };

  const pickShell = (shellId: string) => {
    panes.setTerminalShell(nodeId, shellId);
    void create(undefined, undefined, shellId);
  };

  // Opening the pane on a workspace without terminals starts one; switching workspaces counts as opening.
  const pendingCmd = usePendingTerminalCommand(key);
  useEffect(() => {
    if (!shellsLoaded || terminals.length > 0 || autoCreating.has(key) || pendingCmd) return;
    autoCreating.add(key);
    setStarting(true);
    void create().finally(() => {
      autoCreating.delete(key);
      setStarting(false);
    });
  }, [key, shellsLoaded]);

  const view = current && `${current.name}#${attachment}`;
  const terminalReady = !!api && !!view && readyView === view;

  // Handles a command sent from a Markdown code block ("插入" or "运行").
  useEffect(() => {
    if (!pendingCmd) return;
    const { command, mode, nonce } = pendingCmd;
    if (mode === "insert") {
      if (current && current.state === TerminalState.RUNNING) {
        if (!terminalReady || !api) return;
        pendingInsertCreate.current = null;
        panes.consumeTerminalCommand(key);
        const result = api.insert(command);
        if (!result.ok) toast(tr("Couldn't insert the command"), result.reason, { tone: "error" });
        api.focus();
        return;
      }
      if (shellsLoaded && !autoCreating.has(key) && pendingInsertCreate.current !== nonce) {
        pendingInsertCreate.current = nonce;
        void create().then((made) => {
          if (!made) {
            pendingInsertCreate.current = null;
            panes.consumeTerminalCommand(key);
          }
        });
      }
      return;
    }
    if (current && current.state === TerminalState.RUNNING && api) {
      panes.consumeTerminalCommand(key);
      api.send(`${command}\r`);
      api.focus();
      return;
    }
    if ((!current || current.state !== TerminalState.RUNNING) && shellsLoaded && !autoCreating.has(key)) {
      panes.consumeTerminalCommand(key);
      void create(undefined, command);
    }
  }, [pendingCmd, current, api, terminalReady, shellsLoaded, key]);

  useCommand("terminal.new", () => void create());

  const close = async (list: Terminal[]) => {
    if (getSetting("confirmTerminalClose") && list.some((t) => t.state === TerminalState.RUNNING)) {
      const title = list.length > 1 ? tr("Close {0} terminals?", list.length) : tr("Close terminal \"{0}\"?", labelOf(list[0]!, terminals.indexOf(list[0]!)));
      if (!(await confirm({ title, description: tr("Processes running in it will be ended."), action: tr("Close"), destructive: true }))) return;
    }
    for (const t of list) await attempt(tr("Couldn't close the terminal"), () => rpc.killTerminal({ name: t.name }));
  };

  const restart = async (t: Terminal) => {
    if (!(await attempt(tr("Couldn't restart the terminal"), () => rpc.killTerminal({ name: t.name })))) return;
    const made = await create(t);
    if (!made) return;
    setPlaceOf((p) => ({ ...p, [made.name]: p[t.name] ?? timestampMs(t.createTime!) }));
    const isDefaultTitle = t.title === made.title || (t.shell === "" && LEGACY_SHELLS.has(t.title));
    if (!t.script && !isDefaultTitle) await attempt(tr("Couldn't rename the terminal"), () => rpc.updateTerminal({ name: made.name, title: t.title }));
  };

  const rename = async (title: string) => {
    setRenaming(false);
    if (title && title !== current!.title) await attempt(tr("Couldn't rename the terminal"), () => rpc.updateTerminal({ name: current!.name, title }));
  };

  // The shell runs in the workspace: its relative paths are the workspace's; absolute ones open wherever they lie.
  const openPath = (path: string, line?: number) => {
    path = slashPath(path);
    if (isExternalPath(path)) onOpenFile(path, line);
    else panes.openFile(scope, key, path.replace(/^\.\//, ""), line);
  };

  const notice = status && status.of === view ? status.status : undefined;

  const tabs =
    renaming && current ? (
      <RenameField title={current.title} onDone={(title) => void rename(title)} />
    ) : terminals.length > 0 ? (
      <PaneTabs
        label={tr("Terminal")}
        active={current?.name ?? null}
        tabs={terminals.map((t, i) => ({
          id: t.name,
          label: labelOf(t, i),
          className: t.state === TerminalState.EXITED ? "text-muted-foreground line-through" : undefined,
        }))}
        onSelect={show}
        onClose={(name) => void close([all[name]!])}
      />
    ) : undefined;

  const actions = (
    <>
      <div className="flex items-center">
        <PaneButton icon={PlusIcon} label={tr("New terminal · {0}", keysLabel("ctrl+shift+`"))} onClick={() => void create()} />
        {shells.length > 1 && (
          <Menu>
            <MenuTrigger
              aria-label={tr("Choose terminal shell")}
              title={tr("Choose a shell for a new terminal")}
              className="flex h-7 w-4 cursor-pointer items-center justify-center rounded-md text-subtle outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent [&_svg]:size-3.5"
            >
              <ChevronDownIcon />
            </MenuTrigger>
            <MenuPopup align="end" className="w-52">
              {shells.map((sh) => (
                <MenuItem key={sh.id} onClick={() => pickShell(sh.id)}>
                  <CheckIcon className={sh.id === activeShellId ? "opacity-100" : "opacity-0"} />
                  <span className="min-w-0 flex-1 truncate">{sh.title}</span>
                  {sh.isDefault && <span className="text-2xs text-muted-foreground">{tr("Default")}</span>}
                </MenuItem>
              ))}
            </MenuPopup>
          </Menu>
        )}
      </div>
      <Menu>
        <MenuTrigger
          aria-label={tr("More terminal actions")}
          className="flex size-7 cursor-pointer items-center justify-center rounded-lg text-subtle outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent [&_svg]:size-4"
        >
          <EllipsisIcon />
        </MenuTrigger>
        <MenuPopup align="end" className="w-48">
          <MenuItem disabled={!current} onClick={() => setRenaming(true)}>
            <PencilIcon />{tr("Rename terminal")}</MenuItem>
          <MenuItem disabled={!api} onClick={() => api!.clear()}>
            <EraserIcon />{tr("Clear terminal")}</MenuItem>
          <MenuItem disabled={!current} onClick={() => void restart(current!)}>
            <RotateCcwIcon />{tr("Restart terminal")}</MenuItem>
          <MenuItem disabled={!api} onClick={() => setFinding(true)}>
            <SearchIcon />{tr("Find in terminal…")}<MenuShortcut>{keysLabel(TERMINAL_FIND_KEYS)}</MenuShortcut>
          </MenuItem>
          <MenuSub>
            <MenuSubTrigger>
              <TypeIcon />{tr("Font size")}</MenuSubTrigger>
            <MenuSubPopup>
              <MenuRadioGroup value={fontSize} onValueChange={(size: number) => setSetting("terminalFontSize", size)}>
                {FONT_SIZES.map((size) => (
                  <MenuRadioItem key={size} value={size}>
                    {size}
                  </MenuRadioItem>
                ))}
              </MenuRadioGroup>
            </MenuSubPopup>
          </MenuSub>
          <MenuSeparator />
          <MenuItem
            disabled={terminals.length < 2}
            onClick={() => void close(terminals.filter((t) => t !== current))}
          >
            <XIcon />{tr("Close other terminals")}</MenuItem>
        </MenuPopup>
      </Menu>
      {current && !sheet && (
        <PaneButton
          icon={PictureInPicture2Icon}
          label={tr("Open in a new window")}
          onClick={() => window.open(`/t/${nodeId}/${idOf(current.name)}`, "_blank", "popup,width=960,height=640")}
        />
      )}
    </>
  );

  return (
    <PaneFrame
      scope={scope}
      kind="terminal"
      tabs={tabs}
      actions={actions}
      toolbar={finding && api && <FindBar api={api} onClose={() => setFinding(false)} />}
    >
      {current ? (
        <div className="flex min-h-0 flex-1 flex-col">
          <div className="relative min-h-0 flex-1">
            {(notice?.kind === "reconnecting" || notice?.kind === "closed") && (
              <div
                role="status"
                className="absolute inset-x-2 top-2 z-10 flex items-center gap-2 rounded-lg border border-border bg-popover/95 px-3 py-1.5 text-popover-foreground text-xs shadow-sm"
              >
                {notice.kind === "reconnecting" ? (
                  <>
                    <Spinner className="size-3" />{tr("Disconnected, reconnecting…")}</>
                ) : (
                  <>
                    <span className="min-w-0 flex-1 truncate">{trx("Terminal connection ended: {0}", notice.reason)}</span>
                    <Button size="xs" variant="outline" onClick={() => setAttachment((n) => n + 1)}>
                      <RefreshCwIcon />{tr("Reconnect")}</Button>
                  </>
                )}
              </div>
            )}
            <XtermView
              key={view}
              nodeId={nodeId}
              name={current.name}
              onStatus={(s) => setStatus({ of: view!, status: s })}
              onReady={() => setReadyView(view)}
              autoFocus={asked || picked}
              onFocused={() => {
                if (asked) panes.focused(scope);
                setPicked(false);
              }}
              onApi={setApi}
              onOpenPath={openPath}
              onFind={() => setFinding(true)}
            />
          </div>
          <MobileTerminalBar api={api} />
        </div>
      ) : (
        !starting && (
          <PaneEmpty action={{ label: tr("New terminal"), run: () => void create() }}>{tr("No terminals in this workspace yet.")}</PaneEmpty>
        )
      )}
    </PaneFrame>
  );
}

/** The current tab, while it is renamed: Enter keeps the name, Esc or leaving drops it. */
function RenameField({ title, onDone }: { title: string; onDone: (title: string) => void }) {
  return (
    <Input
      size="sm"
      autoFocus
      defaultValue={title}
      aria-label={tr("Terminal name")}
      className="min-w-0 flex-1 text-[15px]"
      onFocus={(e) => e.currentTarget.select()}
      onBlur={() => onDone("")}
      onKeyDown={(e) => {
        if (isComposing(e.nativeEvent)) return;
        if (e.key === "Enter") onDone(e.currentTarget.value.trim());
        // Esc ends the renaming only, not the floating column or a maximized pane too.
        if (e.key === "Escape") {
          e.preventDefault();
          onDone("");
        }
      }}
    />
  );
}
