// Shared primitives for the knowledge pane: search highlight, draft-backed
// single-line composer (never disabled while saving), conflict banner, and
// delayed-delete undo dock.

import { AlertTriangleIcon } from "lucide-react";
import { Fragment, useEffect, useRef, useState, type ReactNode } from "react";

import { Button } from "~/components/ui/button";
import { cn, isComposing } from "~/lib/utils";
import { unsentText, updateDraft, useDraft } from "~/state/drafts";
import { UNDO_DELETE_MS, undoKnowledgeDelete, type PendingDelete } from "~/state/knowledge";
import { tr, trx } from "~/lib/i18n";

/** Highlights all case-insensitive occurrences of `query` inside `text`. */
export function HighlightText({ text, query }: { text: string; query: string }) {
  const q = query.trim();
  if (!q) return <>{text}</>;
  const lower = text.toLowerCase();
  const needle = q.toLowerCase();
  const parts: ReactNode[] = [];
  let pos = 0;
  let idx = lower.indexOf(needle, pos);
  while (idx !== -1) {
    if (idx > pos) parts.push(<Fragment key={pos}>{text.slice(pos, idx)}</Fragment>);
    parts.push(
      <mark key={`m-${idx}`} className="rounded bg-warning-surface px-0.5 text-foreground">
        {text.slice(idx, idx + q.length)}
      </mark>,
    );
    pos = idx + q.length;
    idx = lower.indexOf(needle, pos);
  }
  if (pos < text.length) parts.push(<Fragment key={pos}>{text.slice(pos)}</Fragment>);
  return <>{parts}</>;
}

/**
 * Draft-backed top input bar for adding notes, todos or plans.
 * Persists drafts via state/drafts.ts and never disables the input while a save is in flight.
 */
export function KnowledgeComposer({
  draftScope,
  placeholder,
  multiline = false,
  buttonLabel = tr("Add"),
  readOnly = false,
  onSubmit,
}: {
  draftScope: string;
  placeholder: string;
  multiline?: boolean;
  buttonLabel?: string;
  readOnly?: boolean;
  onSubmit: (text: string) => Promise<boolean>;
}) {
  const { text } = useDraft(draftScope);
  const setText = (next: string | ((prev: string) => string)) =>
    updateDraft(draftScope, (d) => ({ ...d, text: typeof next === "function" ? next(d.text) : next }));
  const [saving, setSaving] = useState(false);
  const inFlight = useRef(false);

  const submit = async () => {
    const trimmed = text.trim();
    if (!trimmed || inFlight.current || readOnly) return;
    inFlight.current = true;
    setSaving(true);
    const sent = text;
    try {
      const ok = await onSubmit(trimmed);
      if (ok) setText((now) => unsentText(now, sent));
    } finally {
      inFlight.current = false;
      setSaving(false);
    }
  };

  return (
    <div className="mb-2.5 flex items-center gap-1.5 rounded-[10px] border border-input bg-card ps-2.5 pe-1 py-1 focus-within:border-ring">
      {multiline ? (
        <textarea
          rows={1}
          value={text}
          readOnly={readOnly}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (isComposing(e.nativeEvent)) return;
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              void submit();
            }
          }}
          placeholder={placeholder}
          aria-label={placeholder}
          className="field-sizing-content max-h-28 min-h-[26px] min-w-0 flex-1 resize-none bg-transparent py-1 text-[12.5px] text-foreground leading-snug outline-none placeholder:text-muted-foreground"
        />
      ) : (
        <input
          type="text"
          value={text}
          readOnly={readOnly}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (isComposing(e.nativeEvent)) return;
            if (e.key === "Enter") {
              e.preventDefault();
              void submit();
            }
          }}
          placeholder={placeholder}
          aria-label={placeholder}
          className="h-[26px] min-w-0 flex-1 bg-transparent text-[12.5px] text-foreground outline-none placeholder:text-muted-foreground"
        />
      )}
      <Button
        type="button"
        size="xs"
        disabled={readOnly || !text.trim() || saving}
        onClick={() => void submit()}
        className="shrink-0"
      >
        {saving ? tr("Saving…") : buttonLabel}
      </Button>
    </div>
  );
}

/** Disk modification conflict banner shown on FAILED_PRECONDITION for plans and agent memory files. */
export function ConflictBanner({
  busy,
  onReload,
  onOverwrite,
}: {
  busy: boolean;
  onReload: () => void;
  onOverwrite: () => void;
}) {
  return (
    <div
      role="alert"
      className="mx-3 mt-2.5 flex flex-col gap-2 rounded-[10px] border border-border bg-warning-surface px-3 py-2 text-[11.5px] text-warning-foreground"
    >
      <div className="flex items-center gap-1.5 font-medium">
        <AlertTriangleIcon className="size-3.5 shrink-0" />
        <span>{tr("The file on disk was changed elsewhere")}</span>
      </div>
      <p className="text-warning-foreground/90 leading-relaxed">{tr("The editor content isn't saved to disk yet. Pull the latest version from disk, or overwrite it with your changes.")}</p>
      <div className="flex items-center gap-2">
        <Button type="button" variant="outline" size="xs" disabled={busy} onClick={onReload}>{tr("Reload from disk")}</Button>
        <Button type="button" variant="destructive" size="xs" disabled={busy} onClick={onOverwrite}>{tr("Overwrite anyway")}</Button>
      </div>
    </div>
  );
}

/** Bottom dock displaying pending delayed deletes with an independent countdown bar and Undo button. */
export function UndoDeleteDock({ items }: { items: PendingDelete[] }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (items.length === 0) return;
    const t = setInterval(() => setNow(Date.now()), 100);
    return () => clearInterval(t);
  }, [items.length]);

  if (items.length === 0) return null;
  return (
    <div className="pointer-events-none absolute inset-x-3 bottom-3 z-20 flex flex-col gap-1.5">
      {items.map((item) => {
        const pct = Math.max(0, Math.min(100, ((item.expiresAt - now) / UNDO_DELETE_MS) * 100));
        return (
          <div
            key={item.id}
            role="status"
            className="pointer-events-auto rounded-xl border border-border-strong bg-popover px-3 py-2 text-popover-foreground shadow-panel"
          >
            <div className="flex items-center gap-2">
              <span className="min-w-0 flex-1 truncate text-xs">{trx("Deleted \"{0}\"", item.label)}</span>
              <Button type="button" size="xs" onClick={() => undoKnowledgeDelete(item.id)}>{tr("Undo")}</Button>
            </div>
            <div className="mt-1.5 h-0.5 overflow-hidden rounded-full bg-accent">
              <div className={cn("h-full bg-clay transition-[width] duration-100 ease-linear")} style={{ width: `${pct}%` }} />
            </div>
          </div>
        );
      })}
    </div>
  );
}
