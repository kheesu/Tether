// Work groups after t3code apps/web/src/components/chat/TimelineWorkGroupRows.tsx and
// TimelineWorkEntryRow.tsx (MIT, see web/LICENSE-t3code).

import { XIcon } from "lucide-react";
import { use, type ReactNode } from "react";

import { ToolKind, ToolStatus, type Item } from "@trizano/proto/node/v1/item";

import { InIdeWindow } from "~/components/ide/context";
import { Markdown } from "~/components/Markdown";
import { useSetting } from "~/lib/settings";
import { cn } from "~/lib/utils";
import { changesOf, entryLabel, sumStats, type EntryLabel, type WorkRow } from "~/lib/workLog";

import { AnsweredRow } from "./AnsweredRow";
import { useTimelineCtx } from "./context";
import { DiffStat } from "./DiffView";
import { TodoList } from "./TodosCard";
import { ToolDetail, toolFileOf } from "./ToolDetail";
import { useDisclosureHold } from "./useDisclosureHold";
import { Chevron, LogRow, useFold, WorkDetails, WorkLine } from "./WorkLog";
import { trx } from "~/lib/i18n";

/** A work group; the entry a search or a link jumps to opens, with the group around it. */
export function WorkGroup({ row, forceOpenItemId }: { row: WorkRow; forceOpenItemId?: string }) {
  if (row.bucket === "reasoning") {
    return <ReasoningGroup row={row} forceOpenItemId={forceOpenItemId} />;
  }
  if (row.entries.length === 1) {
    const only = row.entries[0]!;
    return <EntryRow item={only} labelOverride={row.summary} active={row.live} forceOpen={only.id === forceOpenItemId} />;
  }
  return <GroupHeader row={row} forceOpenItemId={forceOpenItemId} />;
}

/** One or more adjacent reasoning entries shown under a single "已思考 …" row. */
function ReasoningGroup({ row, forceOpenItemId }: { row: WorkRow; forceOpenItemId?: string }) {
  const segments = row.entries.flatMap((it) =>
    it.body.case === "reasoning" && it.body.value.text ? [{ id: it.id, text: it.body.value.text }] : [],
  );
  return (
    <LogRow
      label={<WorkLabel label={row.summary} active={row.live} />}
      details={segments.length > 0 ? <ReasoningDetails segments={segments} /> : undefined}
      forceOpen={row.entries.some((e) => e.id === forceOpenItemId)}
    />
  );
}

/** A group's summary, opening to its entries; open from the start when the settings say so. */
function GroupHeader({ row, forceOpenItemId }: { row: WorkRow; forceOpenItemId?: string }) {
  const expand = useSetting("expandWorkGroups");
  const [open, toggle] = useFold(row.entries.some((e) => e.id === forceOpenItemId), expand);
  const hold = useDisclosureHold(toggle);
  return (
    <Foldable open={open} onToggle={hold} entries={row.entries} forceOpenItemId={forceOpenItemId}>
      <WorkLine
        label={
          <>
            <WorkLabel label={row.summary} active={row.live} failed={row.failed > 0 && !row.live} />
            {row.failed > 0 && <span className="text-destructive-foreground">{trx(" ({0} failed)", row.failed)}</span>}
          </>
        }
        inlineTrailing={<Chevron open={open} hoverOnly />}
        trailing={row.adds + row.dels > 0 ? <DiffStat adds={row.adds} dels={row.dels} /> : undefined}
      />
    </Foldable>
  );
}

/** A group's lines as one button over its entries. */
function Foldable(props: {
  open: boolean;
  onToggle: (e: { currentTarget: Element }) => void;
  entries: Item[];
  forceOpenItemId?: string;
  children: ReactNode;
}) {
  return (
    <div className="group/timeline-row relative w-full min-w-0 rounded-md py-0.5 text-left">
      <button
        type="button"
        aria-expanded={props.open}
        onClick={props.onToggle}
        className="flex w-full cursor-pointer flex-col rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/70"
      >
        {props.children}
      </button>
      {props.open && <EntryList entries={props.entries} forceOpenItemId={props.forceOpenItemId} />}
    </div>
  );
}

function EntryList({ entries, forceOpenItemId }: { entries: Item[]; forceOpenItemId?: string }) {
  return (
    <div className="flex flex-col gap-0.5 pt-0.5">
      {entries.map((it) => (
        <div key={it.id} data-item-id={it.id}>
          <EntryRow item={it} active={isActive(it)} forceOpen={it.id === forceOpenItemId} />
        </div>
      ))}
    </div>
  );
}

/** One work entry: its line, and what it opens to. */
function EntryRow({
  item,
  labelOverride,
  active = false,
  forceOpen = false,
}: {
  item: Item;
  labelOverride?: EntryLabel;
  active?: boolean;
  forceOpen?: boolean;
}) {
  const { onOpenFile } = useTimelineCtx();
  const ide = use(InIdeWindow);
  const b = item.body;
  if (b.case === "prompt") return <AnsweredRow item={item} prompt={b.value} />;
  const failed = b.case === "tool" && b.value.status === ToolStatus.FAILED;
  const stat = b.case === "tool" ? sumStats(changesOf(b.value)) : { adds: 0, dels: 0 };
  const file = ide && onOpenFile && b.case === "tool" ? toolFileOf(b.value) : undefined;
  const label = labelOverride ?? entryLabel(item);
  return (
    <LogRow
      label={<WorkLabel label={label} active={active && isActive(item)} failed={failed} />}
      trailing={
        stat.adds + stat.dels > 0 || failed ? (
          <>
            {stat.adds + stat.dels > 0 && <DiffStat adds={stat.adds} dels={stat.dels} />}
            {failed && <XIcon className="size-3 shrink-0 text-destructive-foreground" />}
          </>
        ) : undefined
      }
      details={detailsOf(item)}
      forceOpen={forceOpen}
      onClick={file ? () => onOpenFile!(file.path, file.line) : undefined}
    />
  );
}

function detailsOf(item: Item): ReactNode {
  const b = item.body;
  switch (b.case) {
    case "tool":
      if (b.value.kind === ToolKind.SKILL && !b.value.output && (!b.value.input || Object.keys(b.value.input).length === 0)) {
        return undefined;
      }
      return <ToolDetail call={b.value} />;
    case "reasoning":
      return b.value.text ? <ReasoningDetails segments={[{ id: item.id, text: b.value.text }]} /> : undefined;
    case "todos":
      return (
        <WorkDetails>
          <TodoList todos={b.value.todos} />
        </WorkDetails>
      );
    default:
      return undefined;
  }
}

function ReasoningDetails({ segments }: { segments: { id: string; text: string }[] }) {
  const { onOpenFile, resolveMediaUrl } = useTimelineCtx();
  return (
    <WorkDetails>
      {segments.map((seg, i) => (
        <div
          key={seg.id}
          data-item-id={segments.length > 1 ? seg.id : undefined}
          className={cn(i > 0 && "mt-2 border-divider/60 border-t pt-2")}
        >
          <Markdown text={seg.text} onOpenFile={onOpenFile} resolveMediaUrl={resolveMediaUrl} className="text-muted-foreground text-sm" />
        </div>
      ))}
    </WorkDetails>
  );
}

/** Dual-gray hierarchy: lighter verb, darker target. A live label shimmers as one run of text. */
function WorkLabel({ label, active = false, failed = false }: { label: EntryLabel; active?: boolean; failed?: boolean }) {
  return (
    <span className={cn(active && "shimmer-text")}>
      <span className={cn(failed ? "text-destructive-foreground" : !active && "text-subtle")}>{label.verb}</span>
      {label.target && (
        <>
          {" "}
          <span className={cn(!active && "text-muted-foreground")}>{label.target}</span>
        </>
      )}
    </span>
  );
}

/** A tool still running or a thought still streaming. */
function isActive(it: Item): boolean {
  const b = it.body;
  return (b.case === "tool" && b.value.status === ToolStatus.RUNNING) || (b.case === "reasoning" && b.value.streaming);
}
