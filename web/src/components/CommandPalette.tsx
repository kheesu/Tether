// Groups and keyboard handling follow t3code (MIT License, see web/LICENSE-t3code):
// apps/web/src/components/CommandPalette.tsx, CommandPalette.logic.ts and CommandPaletteResults.tsx.

import { Dialog as DialogPrimitive } from "@base-ui/react/dialog";
import { useLocation, useMatches, useNavigate, useParams } from "@tanstack/react-router";
import {
  Columns2Icon,
  CommandIcon,
  FileSearchIcon,
  FolderPlusIcon,
  GaugeIcon,
  KeyboardIcon,
  MoonIcon,
  PanelRightCloseIcon,
  PanelRightIcon,
  PencilIcon,
  PlayIcon,
  Rows2Icon,
  SearchIcon,
  ServerIcon,
  Settings2Icon,
  SquarePenIcon,
  SunIcon,
  TerminalIcon,
  XIcon,
  type LucideIcon,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { NodeState } from "@trizano/proto/hub/v1/node";
import type { Session } from "@trizano/proto/node/v1/session";

import { useStartSession } from "~/components/AppSidebar";
import { AgentIcon } from "~/components/AgentIcon";
import { PANE_KINDS, PANES } from "~/components/panes/registry";
import { StatusPill, useSessionStatus } from "~/components/SessionBits";
import { showContext } from "~/components/session/context/ContextPopover";
import { renameSession, useSessionActions } from "~/components/session/SessionActions";
import { useOpenSettings } from "~/components/settings/navigation";
import { SETTINGS_INDEX, sectionOf } from "~/components/settings/settingsIndex";
import { allSessions, sortPlaced, sortedWorkspaces } from "~/components/sidebar/model";
import { Kbd } from "~/components/ui/kbd";
import { setTheme, useTheme } from "~/hooks/useTheme";
import { IDE_MENUS, useIdeCommands, type IdeMenuId } from "~/lib/commands";
import { fuzzyMatch } from "~/lib/fuzzy";
import { keysOf, matches, run as runCommand, useCommand, type CommandId } from "~/lib/keybindings";
import { runScript, SCRIPT_ICONS, SCRIPT_SOURCE_LABELS, useScripts, workspaceScripts } from "~/lib/scripts";
import { useSetting } from "~/lib/settings";
import { cn, isComposing } from "~/lib/utils";
import { panes, wsKey } from "~/state/panes";
import { MAX_PANES, countLeaves, useFocusedContent, useSplitSession } from "~/state/split";
import { sessionIdOf, timelineKey, useAppStore, useNode } from "~/state/store";
import { tr, trx } from "~/lib/i18n";

interface Item {
  id: string;
  title: string;
  /** Muted text after the title; searched too. */
  hint?: string;
  keywords?: string[];
  icon: ReactNode;
  /** The shortcut that does the same, shown at the end of the row. */
  keys?: string;
  trailing?: ReactNode;
  disabled?: boolean;
  run(): void;
}

interface Hit {
  item: Item;
  score: number;
  /** Matched characters of the title. */
  positions: number[];
}

/** Runs an item once the palette has closed and given focus back. */
type Run = (action: () => void) => void;

/** Sessions on every machine, actions, places to start a session and settings rows, one keystroke away (mod+k). */
export function CommandPalette() {
  const [open, setOpen] = useState(false);
  const pending = useRef<(() => void) | undefined>(undefined);
  // An item picked just before reopening runs only if the palette closes for it, not on the next close.
  const change = (o: boolean) => {
    if (o) pending.current = undefined;
    setOpen(o);
  };
  useCommand("palette.toggle", () => change(!open));
  const run: Run = (action) => {
    pending.current = action;
    setOpen(false);
  };
  return (
    <DialogPrimitive.Root
      open={open}
      onOpenChange={change}
      onOpenChangeComplete={(o) => {
        if (o) return;
        pending.current?.();
        pending.current = undefined;
      }}
    >
      <DialogPrimitive.Portal>
        <DialogPrimitive.Backdrop className="fixed inset-0 z-50 bg-black/16 transition-opacity duration-150 data-ending-style:opacity-0 data-starting-style:opacity-0 dark:bg-black/32" />
        <DialogPrimitive.Popup
          aria-label={tr("Command palette")}
          // The page's shortcuts are off under a dialog, so its own one closes it here.
          onKeyDown={(e) => {
            if (!matches(e.nativeEvent, keysOf("palette.toggle"))) return;
            e.preventDefault();
            change(false);
          }}
          className="fixed top-[12dvh] left-1/2 z-50 flex w-[min(640px,92vw)] -translate-x-1/2 flex-col overflow-hidden rounded-2xl bg-popover text-popover-foreground shadow-panel outline-none transition-[opacity,scale] duration-150 data-ending-style:scale-98 data-ending-style:opacity-0 data-starting-style:scale-98 data-starting-style:opacity-0"
        >
          <Palette run={run} />
        </DialogPrimitive.Popup>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}

/** The palette's contents: with a focused session or IDE route open, its commands and scripts too. */
function Palette({ run }: { run: Run }) {
  const params = useParams({ strict: false });
  const pathname = useLocation({ select: (l) => l.pathname });
  const inIde = useMatches({ select: (ms) => ms.some((m) => m.routeId.startsWith("/ide")) });
  const inStage = pathname === "/" || pathname.startsWith("/s/");
  const focused = useFocusedContent();
  const leafCount = useSplitSession((s) => countLeaves(s.root));
  const nodeId = inStage ? (focused.kind === "session" ? focused.nodeId : undefined) : params.node;
  const sessionName = inStage && focused.kind === "session" ? focused.sessionName : undefined;
  const session = useAppStore((s) => (nodeId && sessionName ? s.nodes[nodeId]?.sessions[sessionName] : undefined));
  const [renaming, setRenaming] = useState<Session>();
  const splitItems: Item[] = inStage
    ? [
        { ...commandItem("split.right", tr("Split right"), Columns2Icon, [tr("Multi-pane"), tr("Split")]), disabled: leafCount >= MAX_PANES },
        { ...commandItem("split.down", tr("Split down"), Rows2Icon, [tr("Multi-pane"), tr("Split")]), disabled: leafCount >= MAX_PANES },
        { ...commandItem("split.close", tr("Close current pane"), XIcon, [tr("Multi-pane"), tr("Split")]), disabled: leafCount <= 1 },
      ]
    : [];
  if (inIde) return <IdePalette nodeId={params.node} workspaceId={params.workspace} run={run} />;
  if (nodeId && renaming) return <Rename session={renaming} onDone={(title) => run(() => renameSession(nodeId, renaming, title))} />;
  if (nodeId && session) return <SessionPalette nodeId={nodeId} session={session} extra={splitItems} run={run} onRename={() => setRenaming(session)} />;
  return <Results here={splitItems} run={run} />;
}

const MENU_LABELS = new Map(IDE_MENUS.map((m) => [m.id, m.label]));

function ideMenuIcon(menu: IdeMenuId): ReactNode {
  if (menu === "run") return <PlayIcon />;
  if (menu === "terminal") return <TerminalIcon />;
  if (menu === "help") return <Settings2Icon />;
  return <CommandIcon />;
}

function IdePalette({ nodeId, workspaceId, run }: { nodeId: string | undefined; workspaceId: string | undefined; run: Run }) {
  const workspace = useAppStore((s) => (nodeId && workspaceId ? s.nodes[nodeId]?.workspaces[`workspaces/${workspaceId}`] : undefined));
  const target = useMemo(
    () => (nodeId && workspace ? { nodeId, workspace, scope: `ide:${wsKey(nodeId, workspace.name)}` } : undefined),
    [nodeId, workspace],
  );
  const commands = useIdeCommands(target);
  const here: Item[] = commands
    .filter((c) => c.palette !== false && !c.disabled)
    .map((c) => {
      const menuLabel = MENU_LABELS.get(c.menu)!;
      return {
        id: `ide:${c.id}`,
        title: `${menuLabel}: ${c.title}`,
        hint: c.hint,
        keywords: [menuLabel, ...(c.keywords ?? [])],
        icon: ideMenuIcon(c.menu),
        keys: c.keys,
        trailing: c.badge ? <span className="rounded bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground">{c.badge}</span> : undefined,
        run: c.run,
      };
    });
  return <Results here={here} run={run} omitSettingsShortcuts />;
}

function SessionPalette({ nodeId, session, extra, run, onRename }: { nodeId: string; session: Session; extra: Item[]; run: Run; onRename: () => void }) {
  const actions = useSessionActions(nodeId, session, { onRename });
  // A workspace removed under its sessions takes its scripts with it.
  const workspace = useNode(nodeId)!.workspaces[session.workspace];
  const { scripts: allScripts } = useScripts(nodeId, workspace?.name);
  const wsScripts = workspaceScripts(allScripts);
  const scope = timelineKey(nodeId, session.name);
  const here: Item[] = [
    commandItem("session.search", tr("Search in session"), SearchIcon, [tr("Find")]),
    ...extra,
    ...PANE_KINDS.map((kind) => {
      const { title, icon: Icon, command } = PANES[kind];
      return {
        id: `pane:${kind}`,
        title: kind === "knowledge" ? tr("Open project knowledge") : tr("Show {0} pane", title),
        ...(kind === "knowledge" ? { keywords: [tr("Knowledge"), tr("Notes"), tr("Project to-dos"), tr("Plan"), tr("Memory"), tr("Rules"), "knowledge"] } : {}),
        icon: <Icon />,
        keys: keysOf(command),
        run: () => panes.open(scope, kind),
      };
    }),
    { id: "pane:area", title: tr("Show/hide workspace"), keywords: [tr("Workbar"), tr("Pane"), tr("Panel")], icon: <PanelRightIcon />, keys: keysOf("pane.toggleArea"), run: () => panes.toggleArea(scope) },
    { id: "pane:close-all", title: tr("Close all panes"), icon: <PanelRightCloseIcon />, keys: keysOf("pane.closeAll"), run: () => panes.closeAll(scope) },
    { id: "context", title: tr("Show context"), keywords: [tr("Environment"), tr("Branch"), "token"], icon: <GaugeIcon />, run: showContext },
    commandItem("file.picker", tr("Go to file"), FileSearchIcon),
    ...actions.map((a) => ({
      id: `session:${a.id}`,
      title: a.label,
      icon: <a.icon />,
      keys: a.id === "open-in" ? keysOf("editor.open") : undefined,
      disabled: a.disabled,
      run: a.run,
    })),
    ...(workspace
      ? wsScripts.map((script) => {
          const Icon = SCRIPT_ICONS[script.icon];
          const source = SCRIPT_SOURCE_LABELS[script.source];
          return {
            id: `script:${script.id}`,
            title: tr("Run {0}", script.name),
            hint: script.command,
            keywords: source ? [source] : undefined,
            trailing: source ? <span className="rounded bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground">{source}</span> : undefined,
            icon: <Icon />,
            run: () => void runScript(nodeId, scope, workspace, script),
          };
        })
      : []),
  ];
  return <Results here={here} run={run} />;
}

const RECENT = 8;
const LIMIT = 10;

function Results({ here, run, omitSettingsShortcuts }: { here: Item[]; run: Run; omitSettingsShortcuts?: boolean }) {
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const list = useRef<HTMLDivElement>(null);
  const sessions = useSessionItems();
  const workspaces = useWorkspaceItems();
  const settings = useSettingItems();
  const general = useGeneralItems();
  const actions = [
    ...(omitSettingsShortcuts ? general.filter((i) => i.id !== "command:settings.open" && i.id !== "command:shortcuts.show") : general),
    ...here,
  ];

  const q = query.trim();
  const groups = (
    q === ""
      ? [
          { label: tr("Recent sessions"), hits: search(sessions.slice(0, RECENT), "") },
          { label: tr("Actions"), hits: search(actions, "") },
        ]
      : [
          { label: tr("Sessions"), hits: search(sessions, q).slice(0, LIMIT) },
          { label: tr("Actions"), hits: search(actions, q) },
          { label: tr("Workspaces"), hits: search(workspaces, q).slice(0, LIMIT) },
          { label: tr("Settings"), hits: search(settings, q).slice(0, LIMIT) },
        ]
  ).filter((g) => g.hits.length > 0);
  const flat = groups.flatMap((g) => g.hits);
  const current = Math.min(active, flat.length - 1);

  useEffect(() => {
    list.current?.querySelector("[data-active]")?.scrollIntoView({ block: "nearest" });
  }, [current, query]);

  const execute = (item: Item) => {
    if (item.disabled) return;
    if (item.id === "session:rename") item.run();
    else run(item.run);
  };

  let index = 0;
  return (
    <>
      <label className="flex h-12 shrink-0 items-center gap-2.5 border-divider border-b px-4 text-[15px]">
        <SearchIcon className="size-4 shrink-0 text-muted-foreground" />
        <input
          autoFocus
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
            setActive(0);
          }}
          onKeyDown={(e) => {
            if (isComposing(e.nativeEvent) || flat.length === 0) return;
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
              e.preventDefault();
              setActive((current + (e.key === "ArrowDown" ? 1 : flat.length - 1)) % flat.length);
            } else if (e.key === "Enter") {
              e.preventDefault();
              execute(flat[current]!.item);
            }
          }}
          placeholder={tr("Search sessions, actions and settings…")}
          aria-label={tr("Search sessions, actions and settings")}
          role="combobox"
          aria-expanded
          aria-controls="command-palette-list"
          aria-activedescendant={flat.length > 0 ? `command-palette-${current}` : undefined}
          className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-muted-foreground"
        />
      </label>
      <div ref={list} id="command-palette-list" role="listbox" className="pane-scroll max-h-[60dvh] overflow-y-auto p-2">
        {groups.length === 0 && <p className="py-10 text-center text-muted-foreground text-sm">{tr("No matching results")}</p>}
        {groups.map((g) => (
          <div key={g.label} role="group" aria-label={g.label}>
            <div className="px-2.5 pt-2 pb-1 text-muted-foreground text-xs">{g.label}</div>
            {g.hits.map((hit) => {
              const i = index++;
              return <Row key={hit.item.id} id={`command-palette-${i}`} hit={hit} active={i === current} onHover={() => setActive(i)} onRun={() => execute(hit.item)} />;
            })}
          </div>
        ))}
      </div>
    </>
  );
}

function Row({ id, hit, active, onHover, onRun }: { id: string; hit: Hit; active: boolean; onHover: () => void; onRun: () => void }) {
  const { item } = hit;
  return (
    <div
      id={id}
      role="option"
      aria-selected={active}
      aria-disabled={item.disabled}
      data-active={active || undefined}
      onMouseMove={active ? undefined : onHover}
      onClick={onRun}
      className={cn(
        "flex h-9 cursor-default select-none items-center gap-2.5 rounded-lg px-2.5 text-sm data-[active]:bg-accent [&>svg]:size-4 [&>svg]:shrink-0 [&>svg]:text-muted-foreground",
        item.disabled && "opacity-50",
      )}
    >
      {item.icon}
      <span className="min-w-0 shrink truncate">
        <Highlight text={item.title} positions={hit.positions} />
      </span>
      {item.hint && <span className="min-w-0 flex-1 truncate text-muted-foreground text-xs">{item.hint}</span>}
      <span className="ms-auto flex shrink-0 items-center gap-2">
        {item.trailing}
        {item.keys && <Kbd keys={item.keys} />}
      </span>
    </div>
  );
}

export function Highlight({ text, positions }: { text: string; positions: number[] }) {
  if (positions.length === 0) return text;
  const hit = new Set(positions);
  return text.split("").map((c, i) =>
    hit.has(i) ? (
      <span key={i} className="font-semibold text-foreground">
        {c}
      </span>
    ) : (
      c
    ),
  );
}

/** Renaming the open session in place of the results; Enter saves, Esc leaves. */
function Rename({ session, onDone }: { session: Session; onDone: (title: string) => void }) {
  return (
    <>
      <label className="flex h-12 shrink-0 items-center gap-2.5 border-divider border-b px-4 text-[15px]">
        <PencilIcon className="size-4 shrink-0 text-muted-foreground" />
        <input
          autoFocus
          defaultValue={session.title}
          onFocus={(e) => e.currentTarget.select()}
          onKeyDown={(e) => {
            if (isComposing(e.nativeEvent) || e.key !== "Enter") return;
            e.preventDefault();
            onDone(e.currentTarget.value.trim());
          }}
          aria-label={tr("Session title")}
          className="min-w-0 flex-1 bg-transparent outline-none"
        />
      </label>
      <p className="px-4 py-2.5 text-muted-foreground text-xs">{trx("Rename \"{0}\": Enter to save, Esc to cancel", session.title)}</p>
    </>
  );
}

/** The items matching query, best first; without a query, all of them in their order. */
function search(items: Item[], query: string): Hit[] {
  if (query === "") return items.map((item) => ({ item, score: 0, positions: [] }));
  return items
    .flatMap((item) => {
      const title = fuzzyMatch(query, item.title);
      if (title) return [{ item, score: title.score, positions: title.positions }];
      // Hints and keywords find an item too, below the title hits.
      const other = Math.max(...[item.hint, ...(item.keywords ?? [])].map((t) => (t ? (fuzzyMatch(query, t)?.score ?? -1) : -1)));
      return other >= 0 ? [{ item, score: other / 2, positions: [] }] : [];
    })
    // Equal scores put the shorter title first, as the node's file search does.
    .sort((a, b) => b.score - a.score || a.item.title.length - b.item.title.length);
}

function commandItem(command: CommandId, title: string, Icon: LucideIcon, keywords?: string[]): Item {
  return { id: `command:${command}`, title, icon: <Icon />, keys: keysOf(command), keywords, run: () => runCommand(command) };
}

function useGeneralItems(): Item[] {
  const { resolvedTheme } = useTheme();
  const startSession = useStartSession();
  const navigate = useNavigate();
  const dark = resolvedTheme === "dark";
  return [
    { id: "session-new", title: tr("New session"), icon: <SquarePenIcon />, keys: keysOf("session.new"), run: startSession },
    {
      id: "machines-overview",
      title: tr("Machines overview"),
      keywords: [tr("Server"), tr("Probe"), tr("Topology"), tr("Telemetry")],
      icon: <ServerIcon />,
      run: () => void navigate({ to: "/machines" }),
    },
    commandItem("settings.open", tr("Open settings"), Settings2Icon, [tr("Preferences"), tr("Options")]),
    commandItem("shortcuts.show", tr("Keyboard shortcuts"), KeyboardIcon),
    {
      id: "theme",
      title: dark ? tr("Switch to light") : tr("Switch to dark"),
      icon: dark ? <SunIcon /> : <MoonIcon />,
      keywords: [tr("Theme"), tr("Appearance"), tr("Color theme")],
      run: () => setTheme(dark ? "light" : "dark"),
    },
  ];
}

function useSessionItems(): Item[] {
  const nodes = useAppStore((s) => s.nodes);
  const nodeOrder = useAppStore((s) => s.nodeOrder);
  const sort = useSetting("sessionSort");
  const navigate = useNavigate();
  return useMemo(
    () =>
      sortPlaced(allSessions(nodes, nodeOrder), sort).map(({ nodeId, session }) => {
        const data = nodes[nodeId]!;
        return {
          id: `session:${nodeId}/${session.name}`,
          title: session.title,
          hint: `${data.node.title} / ${data.workspaces[session.workspace]?.title ?? session.workspace}`,
          icon: <AgentIcon agent={session.agent} />,
          trailing: <Status nodeId={nodeId} session={session} />,
          run: () => void navigate({ to: "/s/$node/$session", params: { node: nodeId, session: sessionIdOf(session.name) } }),
        };
      }),
    [nodes, nodeOrder, sort, navigate],
  );
}

function Status({ nodeId, session }: { nodeId: string; session: Session }) {
  const status = useSessionStatus(nodeId, session);
  return status && <StatusPill status={status} />;
}

function useWorkspaceItems(): Item[] {
  const nodes = useAppStore((s) => s.nodes);
  const nodeOrder = useAppStore((s) => s.nodeOrder);
  const navigate = useNavigate();
  return nodeOrder
    .filter((id) => nodes[id]!.node.state === NodeState.ONLINE)
    .flatMap((nodeId) =>
      sortedWorkspaces(nodes[nodeId]!).map((ws) => ({
        id: `workspace:${nodeId}/${ws.name}`,
        title: tr("New session in {0}", ws.title),
        hint: nodes[nodeId]!.node.title,
        keywords: [ws.path],
        icon: <FolderPlusIcon />,
        run: () => void navigate({ to: "/", search: { node: nodeId, workspace: ws.name } }),
      })),
    );
}

function useSettingItems(): Item[] {
  const openSettings = useOpenSettings();
  return SETTINGS_INDEX.map((entry) => {
    const section = sectionOf(entry.section)!;
    return {
      id: `setting:${entry.id}`,
      title: section.title === entry.title ? entry.title : `${section.title} · ${entry.title}`,
      // Typing 设置 finds the settings rows too, not only the action that opens them.
      keywords: [...entry.keywords, tr("Settings")],
      icon: <section.icon />,
      run: () => openSettings(entry.section, entry.id),
    };
  });
}
