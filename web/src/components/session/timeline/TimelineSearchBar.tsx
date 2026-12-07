import { ChevronDownIcon, ChevronUpIcon, SearchIcon, XIcon } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";

import type { Item } from "@trizano/proto/node/v1/item";

import { Button } from "~/components/ui/button";
import { useSetting } from "~/lib/settings";
import { isComposing } from "~/lib/utils";
import { useOverlay } from "~/state/overlay";
import { paneFocused } from "~/state/split";
import { tr } from "~/lib/i18n";

function searchableText(it: Item): string {
  switch (it.body.case) {
    case "user":
      return it.body.value.text;
    case "text":
      return it.body.value.text;
    case "reasoning":
      return it.body.value.text;
    case "tool": {
      const sub = it.body.value.detail.case === "subagent" ? it.body.value.detail.value : undefined;
      return `${it.body.value.title} ${it.body.value.name} ${it.body.value.output} ${sub ? `${sub.subagentType} ${sub.prompt} ${sub.progress}` : ""}`;
    }
    case "notice":
      return it.body.value.text;
    case "prompt":
      return `${it.body.value.title} ${it.body.value.body}`;
    case "discussion":
      return `${it.body.value.participantName} ${it.body.value.stance} ${it.body.value.text}`;
    default:
      return "";
  }
}

/**
 * The items holding the query, in timeline order. Thoughts the timeline leaves out are not searched: a match
 * there could not be shown. A subagent's own thoughts stay, as its card shows them.
 */
export function searchMatches(items: Item[], query: string, showReasoning: boolean): string[] {
  const q = query.trim().toLowerCase();
  if (!q) return [];
  const ids: string[] = [];
  for (const it of items) {
    if (!showReasoning && !it.parentToolId && it.body.case === "reasoning") continue;
    if (searchableText(it).toLowerCase().includes(q)) ids.push(it.id);
  }
  return ids;
}

/** The selected match's place among the matches; once it is gone, the place it had, kept within them. -1 for none. */
export function matchIndex(matches: string[], selected: { id: string; at: number } | undefined): number {
  if (!selected || matches.length === 0) return -1;
  const at = matches.indexOf(selected.id);
  return at >= 0 ? at : Math.min(selected.at, matches.length - 1);
}

export function TimelineSearchBar({
  open,
  items,
  paneId,
  onClose,
  onSelectMatch,
}: {
  open: boolean;
  items: Item[] | undefined;
  paneId?: string;
  onClose: () => void;
  onSelectMatch: (itemId: string) => void;
}) {
  const inputRef = useRef<HTMLInputElement>(null);
  const showReasoning = useSetting("showReasoning");
  const [query, setQuery] = useState("");
  // Selected by item, so earlier turns loading in front of it keep it selected at its new place.
  const [selected, setSelected] = useState<{ id: string; at: number }>();

  const matches = useMemo(() => (items ? searchMatches(items, query, showReasoning) : []), [items, query, showReasoning]);
  const idx = matchIndex(matches, selected);

  useEffect(() => {
    if (open) {
      requestAnimationFrame(() => {
        inputRef.current?.focus();
        inputRef.current?.select();
      });
    }
  }, [open]);

  useEffect(() => {
    const first = matches[0];
    setSelected(first === undefined ? undefined : { id: first, at: 0 });
    if (open && first !== undefined) onSelectMatch(first);
  }, [query, open]);

  // Esc closes the bar from anywhere in the focused pane, once whatever is open over it has closed.
  useOverlay("bar", open, onClose, () => paneFocused(paneId));

  if (!open) return null;

  const step = (delta: number) => {
    if (matches.length === 0) return;
    const next = idx < 0 ? (delta > 0 ? 0 : matches.length - 1) : (idx + delta + matches.length) % matches.length;
    setSelected({ id: matches[next]!, at: next });
    onSelectMatch(matches[next]!);
  };

  return (
    <div
      role="search"
      aria-label={tr("Search in session")}
      className="absolute top-2 right-4 z-30 flex w-72 max-w-[calc(100%-2rem)] items-center gap-1 rounded-xl border border-border bg-card/95 px-2.5 py-1.5 shadow-panel backdrop-blur-md"
    >
      <SearchIcon className="size-3.5 shrink-0 text-muted-foreground" />
      <input
        ref={inputRef}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => {
          if (isComposing(e.nativeEvent)) return;
          if (e.key === "Enter") {
            e.preventDefault();
            step(e.shiftKey ? -1 : 1);
          }
        }}
        placeholder={tr("Find in this session…")}
        className="min-w-0 flex-1 bg-transparent text-xs outline-none placeholder:text-placeholder"
      />
      {query && (
        <span className="shrink-0 text-[11px] text-muted-foreground tabular-nums">
          {`${idx + 1}/${matches.length}`}
        </span>
      )}
      <Button type="button" variant="ghost" size="icon-xs" disabled={matches.length === 0} aria-label={tr("Previous change")} onClick={() => step(-1)}>
        <ChevronUpIcon className="size-3.5" />
      </Button>
      <Button type="button" variant="ghost" size="icon-xs" disabled={matches.length === 0} aria-label={tr("Next change")} onClick={() => step(1)}>
        <ChevronDownIcon className="size-3.5" />
      </Button>
      <Button type="button" variant="ghost" size="icon-xs" aria-label={tr("Close search")} onClick={onClose}>
        <XIcon className="size-3.5" />
      </Button>
    </div>
  );
}
