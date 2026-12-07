// Reusable live execution trace of a native subagent (thoughts, tool calls,
// intermediate/final text), used by TasksPane TaskRow.

import {
  BotIcon,
  BrainIcon,
  ChevronRightIcon,
  EyeIcon,
  GlobeIcon,
  SearchIcon,
  SparklesIcon,
  SquarePenIcon,
  TerminalIcon,
  WrenchIcon,
  XIcon,
  type LucideIcon,
} from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";

import { ToolKind, ToolStatus, type Item, type ToolCall } from "@trizano/proto/node/v1/item";

import { Markdown, type MediaUrlResolver } from "~/components/Markdown";
import { Spinner } from "~/components/ui/spinner";
import { cn } from "~/lib/utils";
import { changesOf, entryLabel, sumStats, thoughtPreview } from "~/lib/workLog";

import { DiffStat } from "./DiffView";
import { ToolDetail } from "./ToolDetail";
import { tr } from "~/lib/i18n";

function toolIconFor(call: ToolCall): LucideIcon {
  switch (call.kind) {
    case ToolKind.SHELL:
      return TerminalIcon;
    case ToolKind.READ:
      return EyeIcon;
    case ToolKind.EDIT:
      return SquarePenIcon;
    case ToolKind.SEARCH:
      return SearchIcon;
    case ToolKind.FETCH:
      return GlobeIcon;
    case ToolKind.TASK:
      return BotIcon;
    case ToolKind.SKILL:
      return SparklesIcon;
    default:
      return WrenchIcon;
  }
}

export function SubagentTrace({
  childrenItems,
  running,
  summary,
  output,
  onOpenFile,
  resolveMediaUrl,
  maxHeightClass = "max-h-96",
}: {
  childrenItems: Item[];
  running: boolean;
  summary?: string;
  output?: string;
  onOpenFile?: (path: string, line?: number) => void;
  resolveMediaUrl?: MediaUrlResolver;
  maxHeightClass?: string;
}) {
  const scrollerRef = useRef<HTMLDivElement>(null);
  const pinnedRef = useRef(true);

  useEffect(() => {
    const el = scrollerRef.current;
    if (el && running && pinnedRef.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [childrenItems, running, summary]);

  const handleScroll = () => {
    const el = scrollerRef.current;
    if (!el) return;
    pinnedRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 36;
  };

  const lastChildText = childrenItems.findLast((it) => it.body.case === "text");
  const lastTextContent = lastChildText?.body.case === "text" ? lastChildText.body.value.text.trim() : "";
  const trimmedOutput = (output ?? "").trim();
  const showSeparateOutput = !running && trimmedOutput !== "" && trimmedOutput !== lastTextContent;

  return (
    <div className="space-y-2">
      {childrenItems.length > 0 ? (
        <div
          ref={scrollerRef}
          onScroll={handleScroll}
          className={cn(
            "ms-1 space-y-1 overflow-y-auto border-divider border-s ps-3 pane-scroll",
            maxHeightClass,
          )}
        >
          {childrenItems.map((child, idx) => (
            <div key={child.id} data-item-id={child.id}>
              <SubagentStepRow
                item={child}
                isLast={idx === childrenItems.length - 1}
                onOpenFile={onOpenFile}
                resolveMediaUrl={resolveMediaUrl}
              />
            </div>
          ))}
        </div>
      ) : (
        <div className="flex items-center gap-2 text-muted-foreground text-xs">
          {running && <Spinner className="size-3 shrink-0" />}
          {summary ? (
            <Markdown text={summary} onOpenFile={onOpenFile} resolveMediaUrl={resolveMediaUrl} className="text-xs" />
          ) : (
            <span>{running ? tr("The subagent is working…") : tr("No detailed record yet")}</span>
          )}
        </div>
      )}

      {showSeparateOutput && (
        <div className="space-y-1 border-divider/60 border-t pt-2 select-text">
          <div className="font-medium text-[11px] text-muted-foreground">{tr("Result")}</div>
          <div className="max-h-72 overflow-auto pane-scroll">
            <Markdown text={trimmedOutput} onOpenFile={onOpenFile} resolveMediaUrl={resolveMediaUrl} className="text-sm" />
          </div>
        </div>
      )}
    </div>
  );
}

function TraceRow({
  icon,
  label,
  trailing,
  chevron,
  details,
}: {
  icon: ReactNode;
  label: ReactNode;
  trailing?: ReactNode;
  chevron?: boolean;
  details?: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const line = (
    <div className="flex min-h-6 min-w-0 items-center gap-1.5 text-sm leading-relaxed">
      <span className="flex size-6 shrink-0 items-center justify-center text-muted-foreground [&_svg]:size-4">{icon}</span>
      <div className="min-w-0 flex-1 truncate text-subtle">{label}</div>
      {trailing}
      {details && chevron && (
        <ChevronRightIcon className={cn("size-3.5 shrink-0 text-muted-foreground transition-transform duration-150", open && "rotate-90")} />
      )}
    </div>
  );
  if (details === undefined) {
    return <div className="w-full min-w-0 rounded-md px-0.5 py-0.5 text-left">{line}</div>;
  }
  return (
    <div className="w-full min-w-0 rounded-md px-0.5 py-0.5 text-left">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="w-full cursor-pointer rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/70"
      >
        {line}
      </button>
      {open && details}
    </div>
  );
}

function SubagentStepRow({
  item,
  isLast,
  onOpenFile,
  resolveMediaUrl,
}: {
  item: Item;
  isLast: boolean;
  onOpenFile?: (path: string, line?: number) => void;
  resolveMediaUrl?: MediaUrlResolver;
}) {
  const b = item.body;
  if (b.case === "reasoning") {
    const preview = thoughtPreview(b.value.text);
    const streaming = b.value.streaming;
    const label = (
      <span className={cn(streaming && "shimmer-text")}>
        <span>{streaming ? tr("Thinking it over…") : tr("Reasoning")}</span>
        {preview && <span className={cn(!streaming && "text-foreground/75")}> {preview}</span>}
      </span>
    );
    return (
      <div>
        <TraceRow
          icon={<BrainIcon />}
          label={label}
          chevron={b.value.text.length > 0}
          details={
            b.value.text ? (
              <div className="ms-7 max-h-96 overflow-auto px-0.5 py-1 select-text">
                <Markdown text={b.value.text} onOpenFile={onOpenFile} resolveMediaUrl={resolveMediaUrl} className="text-muted-foreground text-xs" />
              </div>
            ) : undefined
          }
        />
        {streaming && isLast && b.value.text && (
          <div className="ms-7 line-clamp-3 whitespace-pre-wrap text-muted-foreground/85 text-xs leading-relaxed">
            {b.value.text.trim()}
          </div>
        )}
      </div>
    );
  }

  if (b.case === "tool") {
    const call = b.value;
    const Icon = toolIconFor(call);
    const lbl = entryLabel(item);
    const active = call.status === ToolStatus.RUNNING;
    const failed = call.status === ToolStatus.FAILED;
    const stat = sumStats(changesOf(call));
    return (
      <TraceRow
        icon={active ? <Spinner className="size-3.5 text-info" /> : <Icon />}
        label={
          <span className={cn(active && "shimmer-text")}>
            <span className={cn(failed && "text-destructive-foreground")}>{lbl.verb}</span>
            {lbl.target && (
              <>
                {" "}
                <span className={cn(lbl.code && "font-mono text-[0.9em]", !active && "text-foreground/80")}>{lbl.target}</span>
              </>
            )}
          </span>
        }
        trailing={
          <>
            {stat.adds + stat.dels > 0 && <DiffStat adds={stat.adds} dels={stat.dels} />}
            {failed && <XIcon className="size-3 shrink-0 text-destructive-foreground" />}
          </>
        }
        details={<ToolDetail call={call} />}
      />
    );
  }

  if (b.case === "text" && b.value.text.trim()) {
    return (
      <div className="rounded-lg bg-background/60 px-2.5 py-2 text-sm select-text">
        <Markdown text={b.value.text} onOpenFile={onOpenFile} resolveMediaUrl={resolveMediaUrl} className="text-sm" />
      </div>
    );
  }

  return null;
}
