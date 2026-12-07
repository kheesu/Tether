import { FileCodeIcon, QuoteIcon, XIcon } from "lucide-react";

import { annotationExcerpt, formatAnnotationLocation, type TextAnnotation } from "~/lib/annotations";
import { tr } from "~/lib/i18n";

/**
 * Numbered quote & annotation chips docked above the composer.
 * Hovering highlights the source message; clicking scrolls directly to it.
 */
export function AnnotationDock({
  annotations,
  onJump,
  onHover,
  onRemove,
  onClear,
}: {
  annotations: TextAnnotation[];
  onJump: (itemId: string) => void;
  onHover: (itemId: string | undefined) => void;
  onRemove: (id: string) => void;
  onClear: () => void;
}) {
  if (annotations.length === 0) return null;

  return (
    <div aria-label={tr("Added references and annotations")} className="mb-1.5 flex flex-wrap items-center gap-1.5">
      {annotations.map((ann, idx) => {
        const loc = ann.location ? formatAnnotationLocation(ann.location) : undefined;
        const label = loc ?? annotationExcerpt(ann.quote, 36);
        const tooltip = loc ? `${loc}\n${ann.quote}` : ann.note ? tr("References: {0}\nAnnotations: {1}", ann.quote, ann.note) : ann.quote;
        return (
          <div
            key={ann.id}
            onMouseEnter={() => !ann.location && onHover(ann.itemId)}
            onMouseLeave={() => !ann.location && onHover(undefined)}
            className="glass-surface inline-flex max-w-full items-center gap-1.5 rounded-lg border border-border/80 py-1 ps-2 pe-1 text-xs shadow-2xs"
          >
            <button
              type="button"
              onClick={() => onJump(ann.itemId)}
              title={tooltip}
              className="inline-flex min-w-0 cursor-pointer items-center gap-1.5 text-left"
            >
              <span className="inline-flex size-4 shrink-0 items-center justify-center rounded-full bg-clay/15 font-semibold text-[10px] text-clay-foreground tabular-nums">
                {idx + 1}
              </span>
              {loc ? (
                <FileCodeIcon className="size-3 shrink-0 text-muted-foreground" />
              ) : (
                <QuoteIcon className="size-3 shrink-0 text-muted-foreground" />
              )}
              <span className={loc ? "max-w-52 truncate font-mono text-[11px] text-foreground/90" : "max-w-40 truncate text-foreground/90"}>
                {label}
              </span>
              {ann.note && (
                <span className="max-w-36 truncate rounded bg-accent px-1.5 py-0.5 text-[11px] text-muted-foreground">
                  {ann.note}
                </span>
              )}
            </button>
            <button
              type="button"
              aria-label={tr("Remove reference #{0}", idx + 1)}
              onClick={() => onRemove(ann.id)}
              className="flex size-5 shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground hover:bg-accent hover:text-foreground"
            >
              <XIcon className="size-3" />
            </button>
          </div>
        );
      })}
      {annotations.length > 1 && (
        <button
          type="button"
          onClick={onClear}
          className="cursor-pointer rounded px-1.5 py-0.5 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground"
        >{tr("Clear references")}</button>
      )}
    </div>
  );
}
