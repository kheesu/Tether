// Adapted from t3code (MIT License, see web/LICENSE-t3code): apps/web/src/components/chat/ComposerCommandMenu.tsx.

import { MessageSquareIcon, ServerIcon } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

import { NodeState } from "@trizano/proto/hub/v1/node";
import type { SlashCommand } from "@trizano/proto/node/v1/agent";
import type { FileMatch } from "@trizano/proto/node/v1/file";
import type { DiscussionMode, DiscussionParticipant } from "@trizano/proto/node/v1/session";

import { AgentIcon } from "~/components/AgentIcon";
import { applyCompletion, charPositions, detectTrigger, rankCommands, type Trigger } from "~/lib/composerTriggers";
import { roleLabel } from "~/lib/discussion";
import { fileIcon } from "~/lib/fileIcon";
import { nodeApi } from "~/rpc/client";
import { useAppStore } from "~/state/store";
import { attempt } from "~/state/toast";
import { tr } from "~/lib/i18n";

/** What the composer's /, @ and # menus draw from. */
export interface MenuSource {
  nodeId: string;
  workspace: string;
  commands: SlashCommand[];
  participants?: DiscussionParticipant[];
  discussionMode?: DiscussionMode;
}

interface Option {
  key: string;
  insert: string;
  row: ReactNode;
}

const SEARCH_DELAY_MS = 80;

/** Files of the workspace matching an @ word, best first; none while the word is not one. */
function useMatches(source: MenuSource | undefined, trigger: Trigger | null): FileMatch[] {
  const [matches, setMatches] = useState<FileMatch[]>([]);
  const query = trigger?.kind === "mention" ? trigger.query : null;
  useEffect(() => {
    if (query === null) return setMatches([]);
    const { nodeId, workspace } = source!;
    let current = true;
    const timer = setTimeout(async () => {
      const res = await attempt(tr("Couldn't search files"), () => nodeApi(nodeId).files.searchFiles({ workspace, query, limit: 20 }));
      if (current && res) setMatches(res.matches);
    }, SEARCH_DELAY_MS);
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [source?.nodeId, source?.workspace, query]);
  return matches;
}

/** Local agents, remote online nodes' agents, and recent sessions matching a # query. */
function useDelegateOptions(source: MenuSource | undefined, trigger: Trigger | null): Option[] {
  const nodes = useAppStore((s) => s.nodes);
  const nodeOrder = useAppStore((s) => s.nodeOrder);
  const query = trigger?.kind === "delegate" ? trigger.query.toLowerCase() : null;

  return useMemo(() => {
    if (query === null || !source) return [];
    const options: Option[] = [];
    const local = nodes[source.nodeId];

    // 1. Local enabled agents.
    for (const a of local?.agents ?? []) {
      if (a.unavailableReason !== "") continue;
      if (query && !`${a.id} ${a.title}`.toLowerCase().includes(query)) continue;
      options.push({
        key: `agent:local:${a.id}`,
        insert: `[#${a.title}](trizano-delegate://local-self/${a.id}) `,
        row: (
          <>
            <AgentIcon agent={a.id} className="size-4 shrink-0" />
            <span className="min-w-0 flex-1 truncate font-medium">{a.title}</span>
            <span className="shrink-0 text-muted-foreground text-xs">{tr("Local delegation")}</span>
          </>
        ),
      });
    }

    // 2. Remote online machines' enabled agents.
    for (const nid of nodeOrder) {
      if (nid === source.nodeId) continue;
      const n = nodes[nid];
      if (!n || n.node.state !== NodeState.ONLINE) continue;
      for (const a of n.agents) {
        if (a.unavailableReason !== "") continue;
        const hay = `${nid} ${n.node.title} ${a.id} ${a.title}`.toLowerCase();
        if (query && !hay.includes(query)) continue;
        options.push({
          key: `agent:${nid}:${a.id}`,
          insert: `[#${a.title} · ${n.node.title}](trizano-delegate://${nid}/${a.id}) `,
          row: (
            <>
              <AgentIcon agent={a.id} className="size-4 shrink-0" />
              <span className="min-w-0 flex-1 truncate">{a.title}</span>
              <span className="inline-flex shrink-0 items-center gap-1 rounded bg-accent px-1.5 py-0.5 text-muted-foreground text-xs">
                <ServerIcon className="size-3" />
                {n.node.title}
              </span>
            </>
          ),
        });
      }
    }

    // 3. Matching sessions across machines (up to 6) for referencing context.
    let sessionCount = 0;
    for (const nid of [source.nodeId, ...nodeOrder.filter((id) => id !== source.nodeId)]) {
      const n = nodes[nid];
      if (!n) continue;
      for (const s of Object.values(n.sessions)) {
        if (s.archiveTime !== undefined) continue;
        if (query && !`${s.title} ${s.agent} ${n.node.title}`.toLowerCase().includes(query)) continue;
        options.push({
          key: `session:${nid}/${s.name}`,
          insert: `[@${s.title.replace(/[[\]()]/g, "")}](trizano-session://${nid}/${s.name}) `,
          row: (
            <>
              <MessageSquareIcon className="size-3.5 shrink-0 text-muted-foreground" />
              <AgentIcon agent={s.agent} className="size-3.5 shrink-0" />
              <span className="min-w-0 flex-1 truncate">{s.title}</span>
              <span className="shrink-0 text-muted-foreground text-xs">{nid === source.nodeId ? tr("Referenced sessions") : n.node.title}</span>
            </>
          ),
        });
        sessionCount++;
        if (sessionCount >= 6) break;
      }
      if (sessionCount >= 6) break;
    }

    return options.slice(0, 24);
  }, [nodes, nodeOrder, source?.nodeId, query]);
}

function commandOption(c: SlashCommand): Option {
  return {
    key: c.name,
    insert: `/${c.name} `,
    row: (
      <>
        <span className="shrink-0 font-mono">/{c.name}</span>
        {c.argumentHint && <span className="min-w-0 max-w-[40%] truncate text-muted-foreground text-xs">{c.argumentHint}</span>}
        <span className="min-w-0 flex-1 truncate text-end text-muted-foreground text-xs">{c.description}</span>
      </>
    ),
  };
}

function participantOption(p: DiscussionParticipant, mode: DiscussionMode): Option {
  const label = p.name || p.id;
  return {
    key: `participant:${p.id}`,
    insert: `@${label} `,
    row: (
      <>
        <AgentIcon agent={p.agent} className="size-4 shrink-0" />
        <span className="min-w-0 flex-1 truncate font-medium">{label}</span>
        <span className="shrink-0 rounded-full bg-clay/10 px-1.5 py-0.5 text-[11px] text-clay">
          {roleLabel(mode, p.role)}
        </span>
      </>
    ),
  };
}

function fileOption(m: FileMatch): Option {
  const Icon = fileIcon(m.path);
  const bold = charPositions(m.path, m.positions);
  return {
    key: m.path,
    insert: `@${m.path} `,
    row: (
      <>
        <Icon className="size-4 shrink-0 text-subtle" />
        <span className="min-w-0 truncate">
          {[...m.path].map((ch, i) => (bold.has(i) ? <b key={i} className="font-semibold text-foreground">{ch}</b> : ch))}
        </span>
      </>
    ),
  };
}

/** What a key does in an open menu of count options: the option to make active, pick the active one, close, or nothing. */
export function menuKey(key: string, active: number, count: number): number | "pick" | "close" | null {
  switch (key) {
    case "ArrowDown":
      return (active + 1) % count;
    case "ArrowUp":
      return (active - 1 + count) % count;
    case "Enter":
    case "Tab":
      return "pick";
    case "Escape":
      return "close";
    default:
      return null;
  }
}

/**
 * The /, @, and # menus over the composer. onKeyDown takes the keys the open
 * menu answers to and says whether it did; complete puts the chosen option
 * into the text.
 */
export function useCommandMenu(
  source: MenuSource | undefined,
  text: string,
  caret: number,
  complete: (next: { text: string; caret: number }) => void,
) {
  const trigger = source ? detectTrigger(text, caret) : null;
  // Esc closes the menu for the word it was on, until the caret leaves that word.
  const [dismissed, setDismissed] = useState<number | null>(null);
  if (dismissed !== null && trigger?.start !== dismissed) setDismissed(null);
  const shown = trigger && trigger.start !== dismissed ? trigger : null;
  const matches = useMatches(source, shown);
  const delegateOptions = useDelegateOptions(source, shown);
  const participantOptions = useMemo(() => {
    if (shown?.kind !== "mention" || !source?.participants?.length || !source.discussionMode) return [];
    const mode = source.discussionMode;
    const q = shown.query.toLowerCase();
    return source.participants
      .filter((p) => !q || `${p.name} ${p.id} ${p.agent} ${p.role}`.toLowerCase().includes(q))
      .map((p) => participantOption(p, mode));
  }, [shown?.kind, shown?.query, source?.participants, source?.discussionMode]);
  const options =
    shown?.kind === "slash"
      ? rankCommands(source!.commands, shown.query).map(commandOption)
      : shown?.kind === "delegate"
        ? delegateOptions
        : shown
          ? [...participantOptions, ...matches.map(fileOption)]
          : [];

  // The first option is active for each new query; fewer search results than before keep it in range.
  const [chosen, setActive] = useState(0);
  const at = `${shown?.kind}:${shown?.query}`;
  const [activeAt, setActiveAt] = useState(at);
  if (activeAt !== at) {
    setActiveAt(at);
    setActive(0);
  }
  const active = Math.min(chosen, options.length - 1);
  const open = options.length > 0;
  const pick = (o: Option) => complete(applyCompletion(text, shown!, o.insert));

  const onKeyDown = (e: KeyboardEvent): boolean => {
    const act = open ? menuKey(e.key, active, options.length) : null;
    if (act === null) return false;
    e.preventDefault();
    if (act === "pick") pick(options[active]!);
    else if (act === "close") setDismissed(shown!.start);
    else setActive(act);
    return true;
  };

  const label =
    shown?.kind === "slash"
      ? tr("Command")
      : shown?.kind === "delegate"
        ? tr("Delegate agents and referenced sessions")
        : source?.participants?.length
          ? tr("Participants and files")
          : tr("Files");
  return {
    open,
    onKeyDown,
    popup: open && <CommandMenuList label={label} options={options} active={active} onActive={setActive} onPick={pick} />,
  };
}

function CommandMenuList({
  label,
  options,
  active,
  onActive,
  onPick,
}: {
  label: string;
  options: Option[];
  active: number;
  onActive: (i: number) => void;
  onPick: (o: Option) => void;
}) {
  const activeRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    activeRef.current?.scrollIntoView({ block: "nearest" });
  }, [active]);
  return (
    <div
      role="listbox"
      aria-label={label}
      className="pane-scroll absolute inset-x-0 bottom-full z-30 mb-2 max-h-72 overflow-y-auto rounded-menu bg-popover p-1 shadow-panel"
    >
      <div className="px-2.5 pt-1 pb-1.5 font-medium text-[11px] text-muted-foreground">{label}</div>
      {options.map((o, i) => (
        <div
          key={o.key}
          ref={i === active ? activeRef : undefined}
          role="option"
          aria-selected={i === active}
          data-active={i === active ? "" : undefined}
          onMouseDown={(e) => e.preventDefault()}
          onMouseEnter={() => onActive(i)}
          onClick={() => onPick(o)}
          className="flex cursor-default items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-sm data-[active]:bg-accent"
        >
          {o.row}
        </div>
      ))}
    </div>
  );
}
