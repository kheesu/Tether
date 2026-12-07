// The IDE window's project switcher (docs/ide.md §16.2): every workspace of
// every machine, the one an agent worked in last first, found by typing.

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { useNavigate } from "@tanstack/react-router";
import { ChevronDownIcon, FolderIcon, FolderPlusIcon, SearchIcon } from "lucide-react";
import { useMemo, useState } from "react";

import { NodeState } from "@trizano/proto/hub/v1/node";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { ideLink } from "~/components/ide/route";
import { listed } from "~/components/sidebar/model";
import { Popover, PopoverPopup, PopoverTrigger } from "~/components/ui/popover";
import { openAddWorkspace } from "~/lib/commands";
import { cn, isComposing } from "~/lib/utils";
import { useAppStore, type NodeData } from "~/state/store";
import { tr } from "~/lib/i18n";

export interface Project {
  nodeId: string;
  nodeTitle: string;
  online: boolean;
  workspace: Workspace;
  /** When a session of it was last active, or else when it was added, in ms. */
  active: number;
}

/** Every workspace of every machine, the one with the latest session activity first. */
export function projectsByRecency(nodes: Record<string, NodeData>, nodeOrder: string[]): Project[] {
  return nodeOrder
    .flatMap((nodeId) => {
      const data = nodes[nodeId]!;
      const latest = new Map<string, number>();
      for (const s of Object.values(data.sessions)) {
        if (listed(s)) latest.set(s.workspace, Math.max(latest.get(s.workspace) ?? 0, timestampMs(s.updateTime!)));
      }
      return Object.values(data.workspaces).map((workspace) => ({
        nodeId,
        nodeTitle: data.node.title,
        online: data.node.state === NodeState.ONLINE,
        workspace,
        active: latest.get(workspace.name) ?? timestampMs(workspace.createTime!),
      }));
    })
    .sort((a, b) => b.active - a.active);
}

export function useProjects(): Project[] {
  const nodes = useAppStore((s) => s.nodes);
  const nodeOrder = useAppStore((s) => s.nodeOrder);
  return useMemo(() => projectsByRecency(nodes, nodeOrder), [nodes, nodeOrder]);
}

/** The title bar's "repo · 节点名" button and the list it drops down. */
export function ProjectPicker(props: { label: string; open: boolean; onOpenChange: (open: boolean) => void }) {
  return (
    <Popover open={props.open} onOpenChange={props.onOpenChange}>
      <PopoverTrigger className="flex h-6 min-w-0 cursor-pointer items-center gap-1 rounded-md px-2 text-[13px] text-foreground/90 outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring data-popup-open:bg-accent">
        <span className="min-w-0 truncate">{props.label}</span>
        <ChevronDownIcon className="size-3.5 shrink-0 text-muted-foreground" />
      </PopoverTrigger>
      <PopoverPopup align="start" className="w-[min(480px,90vw)] [&_[data-slot=popover-viewport]]:p-0">
        <ProjectList onDone={() => props.onOpenChange(false)} />
      </PopoverPopup>
    </Popover>
  );
}

function ProjectList({ onDone }: { onDone: () => void }) {
  const navigate = useNavigate();
  const projects = useProjects();
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const q = query.trim().toLowerCase();
  const shown = q === "" ? projects : projects.filter((p) => `${p.workspace.title} ${p.nodeTitle} ${p.workspace.path}`.toLowerCase().includes(q));
  const current = Math.min(active, shown.length - 1);
  const pick = (p: Project) => {
    onDone();
    void navigate(ideLink(p.nodeId, p.workspace.name));
  };

  return (
    <div className="flex flex-col">
      <label className="flex h-10 shrink-0 items-center gap-2 border-divider border-b px-3 text-[13px]">
        <SearchIcon className="size-3.5 shrink-0 text-muted-foreground" />
        <input
          autoFocus
          value={query}
          placeholder={tr("Search projects or machines")}
          onChange={(e) => {
            setQuery(e.target.value);
            setActive(0);
          }}
          onKeyDown={(e) => {
            if (isComposing(e.nativeEvent) || shown.length === 0) return;
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
              e.preventDefault();
              setActive((current + (e.key === "ArrowDown" ? 1 : shown.length - 1)) % shown.length);
            } else if (e.key === "Enter") {
              e.preventDefault();
              pick(shown[current]!);
            }
          }}
          className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-muted-foreground"
        />
      </label>
      <div role="listbox" aria-label={tr("Projects")} className="pane-scroll max-h-[50dvh] overflow-y-auto p-1">
        {shown.length === 0 && <p className="py-6 text-center text-muted-foreground text-xs">{tr("No matching projects")}</p>}
        {shown.map((p, i) => (
          <button
            key={`${p.nodeId}/${p.workspace.name}`}
            type="button"
            role="option"
            aria-selected={i === current}
            onMouseMove={() => setActive(i)}
            onClick={() => pick(p)}
            className={cn("flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px] outline-none", i === current && "bg-accent")}
          >
            <FolderIcon className="size-3.5 shrink-0 text-muted-foreground" />
            <span className="shrink-0 truncate">{p.workspace.title}</span>
            <span className={cn("shrink-0 text-muted-foreground text-xs", !p.online && "opacity-60")}>[{p.nodeTitle}]</span>
            <span className="ml-auto min-w-0 truncate text-muted-foreground text-xs [direction:rtl]">
              <bdi>{p.workspace.path}</bdi>
            </span>
          </button>
        ))}
      </div>
      <div className="border-divider border-t p-1">
        <button
          type="button"
          onClick={() => {
            onDone();
            openAddWorkspace();
          }}
          className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px] text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:bg-accent focus-visible:text-foreground"
        >
          <FolderPlusIcon className="size-3.5 shrink-0" />
          <span>{tr("Add workspace…")}</span>
        </button>
      </div>
    </div>
  );
}
