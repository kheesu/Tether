// The diff pane's changed files as a collapsible folder tree beside the
// hunks (after t3code's DiffFileTree, MIT, see web/LICENSE-t3code): folders of
// one folder merged into one row, each file with its change and +/− counts,
// the file at the top of the diff marked as it scrolls by, and a grip on its
// left edge to make it wider.

import { ChevronRightIcon, MinusIcon, PlusIcon } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";

import { BADGE } from "~/components/panes/diff/DiffFileView";
import { buildDiffTree, sectionAt, type TreeEntry, type TreeNode } from "~/components/panes/diff/diffTree";
import { DiffStat } from "~/components/session/timeline/DiffView";
import { fileIcon } from "~/lib/fileIcon";
import { readNumber, writeNumber } from "~/lib/storage";
import { cn } from "~/lib/utils";
import { tr } from "~/lib/i18n";

const WIDTH_KEY = "trizano:diff-tree-width";
const WIDTH_MIN = 180;
const WIDTH_MAX = 480;
const KEY_STEP = 16;
const clampWidth = (w: number) => Math.round(Math.min(WIDTH_MAX, Math.max(WIDTH_MIN, w)));

export interface TreeFile {
  change: keyof typeof BADGE;
  adds: number;
  dels: number;
}

export interface TreeSection {
  title: string;
  entries: TreeEntry[];
  /** What each file's button does to it, if it has one. */
  action?: { kind: "stage" | "unstage"; run: (id: string) => void };
}

export function DiffFileTree(p: {
  sections: TreeSection[];
  /** The diff's files by their path, for their change and counts. */
  files: Map<string, TreeFile>;
  untracked: Set<string>;
  filter: string;
  onFilter: (filter: string) => void;
  /** The diff's scroller, whose sections ([data-diff-file], children of a positioned scroller) say which file is at the top. */
  scroller: HTMLElement | null;
  /** Explicit active file in single-file mode; when unset, the file at the top of scroller is marked. */
  active?: string;
  busy: boolean;
  note?: ReactNode;
  onSelect: (id: string) => void;
}) {
  const [width, setWidth] = useState(() => clampWidth(readNumber(WIDTH_KEY) ?? 224));
  const aside = useRef<HTMLElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const drag = useRef<{ x: number; width: number } | null>(null);
  // Folded folders by section and path; a filter shows every match, folded or not.
  const [folded, setFolded] = useState<ReadonlySet<string>>(new Set());
  const toggle = (key: string) =>
    setFolded((f) => {
      const next = new Set(f);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  const top = useTopFile(p.active !== undefined ? null : p.scroller, p.files);
  const current = p.active ?? top;

  const commit = (w: number) => {
    setWidth(w);
    writeNumber(WIDTH_KEY, w);
  };

  // The current file's row scrolls into the list's sight, and only the list scrolls.
  useEffect(() => {
    const box = list.current!;
    const row = box.querySelector<HTMLElement>("[aria-current=true]");
    if (!row) return;
    const above = row.offsetTop - box.scrollTop;
    const below = row.offsetTop + row.offsetHeight - box.scrollTop - box.clientHeight;
    if (above < 0) box.scrollTop += above;
    else if (below > 0) box.scrollTop += below;
  }, [current]);

  return (
    <aside ref={aside} className="relative flex shrink-0 flex-col border-divider border-l bg-card/30" style={{ width }}>
      {/* Dragged, the width goes straight to the page, and to the state once let go. */}
      <div
        role="separator"
        aria-orientation="vertical"
        aria-label={tr("Resize file list")}
        aria-valuemin={WIDTH_MIN}
        aria-valuemax={WIDTH_MAX}
        aria-valuenow={width}
        tabIndex={0}
        className="absolute inset-y-0 -left-[3px] z-10 w-1.5 cursor-col-resize touch-none outline-none hover:bg-ring/50 focus-visible:bg-ring active:bg-ring"
        onPointerDown={(e) => {
          if (e.button !== 0) return;
          e.preventDefault();
          e.currentTarget.setPointerCapture(e.pointerId);
          drag.current = { x: e.clientX, width };
        }}
        onPointerMove={(e) => {
          const d = drag.current;
          if (d) aside.current!.style.width = `${clampWidth(d.width - (e.clientX - d.x))}px`;
        }}
        onLostPointerCapture={() => {
          drag.current = null;
          commit(clampWidth(aside.current!.offsetWidth));
        }}
        onKeyDown={(e) => {
          const step = e.key === "ArrowLeft" ? KEY_STEP : e.key === "ArrowRight" ? -KEY_STEP : 0;
          if (step === 0) return;
          e.preventDefault();
          commit(clampWidth(width + step));
        }}
      />
      <div className="border-divider border-b p-2">
        <input
          value={p.filter}
          onChange={(e) => p.onFilter(e.target.value)}
          placeholder={tr("Filter files…")}
          aria-label={tr("Filter changed files")}
          className="h-7 w-full rounded-md border border-input bg-background/80 px-2 text-xs outline-none placeholder:text-placeholder focus:border-ring"
        />
      </div>
      <div ref={list} className="pane-scroll relative min-h-0 flex-1 overflow-y-auto py-1.5">
        {p.note && <p className="mx-2 mb-2 rounded-md bg-accent/60 px-2 py-1.5 text-[11px] text-muted-foreground leading-relaxed">{p.note}</p>}
        {p.sections.map((section, i) => (
          <div key={section.title} role="tree" aria-label={section.title} className="mb-2">
            <div className="px-2.5 py-1 font-medium text-[11px] text-muted-foreground">{section.title}</div>
            <Nodes
              nodes={buildDiffTree(section.entries)}
              depth={0}
              isOpen={(path) => p.filter !== "" || !folded.has(`${i}:${path}`)}
              onToggle={(path) => toggle(`${i}:${path}`)}
              tree={p}
              current={current}
              action={section.action}
            />
          </div>
        ))}
      </div>
    </aside>
  );
}

/**
 * The file whose section is at the top of the scroller, looked up once a
 * frame while it scrolls; it changes, and the tree draws again, only when
 * another file comes to the top.
 */
function useTopFile(scroller: HTMLElement | null, files: Map<string, TreeFile>): string | undefined {
  const [top, setTop] = useState<string>();
  useEffect(() => {
    if (!scroller) return;
    let frame = 0;
    let last: string | undefined;
    const look = () => {
      frame = 0;
      const sections = scroller.querySelectorAll<HTMLElement>(":scope > [data-diff-file]");
      if (sections.length === 0) return;
      const at = sections[sectionAt(sections.length, (i) => sections[i]!.offsetTop, scroller.scrollTop + 1)]!.dataset.diffFile;
      if (at === last) return;
      last = at;
      setTop(at);
    };
    const onScroll = () => {
      frame ||= requestAnimationFrame(look);
    };
    look();
    scroller.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      cancelAnimationFrame(frame);
      scroller.removeEventListener("scroll", onScroll);
    };
  }, [scroller, files]);
  return top;
}

type TreeProps = Parameters<typeof DiffFileTree>[0];

function Nodes(p: {
  nodes: TreeNode[];
  depth: number;
  isOpen: (path: string) => boolean;
  onToggle: (path: string) => void;
  tree: TreeProps;
  current: string | undefined;
  action: TreeSection["action"];
}) {
  const indent = { paddingInlineStart: 6 + p.depth * 12 };
  return p.nodes.map((node) => {
    if (node.kind === "dir") {
      const open = p.isOpen(node.path);
      return (
        <div key={node.path} role="group">
          <button
            type="button"
            role="treeitem"
            aria-expanded={open}
            title={node.path}
            onClick={() => p.onToggle(node.path)}
            style={indent}
            className="flex w-full cursor-pointer items-center gap-1 rounded-md py-1 pe-1.5 text-left text-muted-foreground text-xs hover:bg-accent hover:text-foreground"
          >
            <ChevronRightIcon className={cn("size-3.5 shrink-0 transition-transform", open && "rotate-90")} />
            <span className="min-w-0 truncate">{node.name}</span>
          </button>
          {open && <Nodes {...p} nodes={node.children} depth={p.depth + 1} />}
        </div>
      );
    }
    const file = p.tree.files.get(node.id)!;
    const [letter, color, title] = BADGE[p.tree.untracked.has(node.id) ? "untracked" : file.change];
    const Icon = fileIcon(node.name);
    const current = node.id === p.current;
    return (
      <div
        key={node.id}
        role="treeitem"
        aria-current={current}
        style={indent}
        className={cn(
          "group/ft flex items-center gap-1 rounded-md py-1 pe-1.5 text-xs hover:bg-accent",
          current && "bg-accent text-foreground",
        )}
      >
        <button
          type="button"
          title={node.path}
          onClick={() => p.tree.onSelect(node.id)}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left"
        >
          {/* Lines up with the folders' chevrons. */}
          <Icon className="ms-[18px] size-3.5 shrink-0 text-subtle" />
          <span className={cn("min-w-0 truncate", current ? "text-foreground" : "text-foreground/85")}>{node.name}</span>
        </button>
        {(file.adds > 0 || file.dels > 0) && <DiffStat adds={file.adds} dels={file.dels} className="shrink-0 text-[10px] opacity-80" />}
        <span title={title} className={cn("w-3 shrink-0 text-center font-mono text-[10px]", color)}>
          {letter}
        </span>
        {p.action && (
          <button
            type="button"
            aria-label={p.action.kind === "stage" ? tr("Stage {0}", node.path) : tr("Unstage {0}", node.path)}
            title={p.action.kind === "stage" ? tr("Stage") : tr("Unstage")}
            disabled={p.tree.busy}
            onClick={() => p.action!.run(node.id)}
            className="flex size-4 shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground opacity-0 hover:bg-background hover:text-foreground disabled:pointer-events-none group-hover/ft:opacity-100 group-hover/ft:disabled:opacity-40 pointer-coarse:opacity-100"
          >
            {p.action.kind === "stage" ? <PlusIcon className="size-3" /> : <MinusIcon className="size-3" />}
          </button>
        )}
      </div>
    );
  });
}
