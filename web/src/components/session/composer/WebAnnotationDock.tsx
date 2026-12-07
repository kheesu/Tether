import { CrosshairIcon, ImageOffIcon, XIcon } from "lucide-react";

import { attachmentUrl } from "~/lib/uploads";
import type { WebAnnotation } from "~/lib/webAnnotations";
import { tr } from "~/lib/i18n";

/**
 * Pending web annotation cards docked above the composer. Each card can be
 * removed individually or have its cropped screenshot dropped before sending.
 */
export function WebAnnotationDock({
  nodeId,
  annotations,
  onRemove,
  onRemoveScreenshot,
  onClear,
}: {
  nodeId: string;
  annotations: WebAnnotation[];
  onRemove: (id: string) => void;
  onRemoveScreenshot: (id: string) => void;
  onClear: () => void;
}) {
  if (annotations.length === 0) return null;

  return (
    <div aria-label={tr("Page annotations to send")} className="mb-1.5 flex flex-wrap items-stretch gap-1.5">
      {annotations.map((ann, idx) => {
        const title = ann.element
          ? `<${ann.element.tag}>${ann.element.text ? ` "${ann.element.text}"` : ""}`
          : tr("Selected area {0}×{1}", Math.round(ann.bounds.width), Math.round(ann.bounds.height));
        const detail = ann.element
          ? ann.element.source || ann.element.selector
          : ann.ancestorSelector && ann.ancestorSelector !== "body" && ann.ancestorSelector !== "html"
            ? ann.ancestorSelector
            : tr("{0} elements", ann.items.length);
        const hasShot = ann.includeScreenshot && !!ann.attachment;

        return (
          <div
            key={ann.id}
            className="glass-surface flex max-w-80 items-start gap-2 rounded-lg border border-border/80 p-1.5 text-xs shadow-2xs"
          >
            {hasShot && (
              <div className="relative size-11 shrink-0 overflow-hidden rounded border border-border bg-accent/40">
                <img
                  src={attachmentUrl(nodeId, ann.attachment!.id)}
                  alt={tr("Annotation #{0} screenshot", idx + 1)}
                  className="size-full object-cover"
                />
                <button
                  type="button"
                  title={tr("Remove this screenshot")}
                  aria-label={tr("Remove annotation #{0}'s screenshot", idx + 1)}
                  onClick={() => onRemoveScreenshot(ann.id)}
                  className="absolute top-0.5 right-0.5 flex size-4 cursor-pointer items-center justify-center rounded-full bg-background/90 text-muted-foreground hover:text-foreground"
                >
                  <ImageOffIcon className="size-2.5" />
                </button>
              </div>
            )}
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-1">
                <span className="inline-flex size-4 shrink-0 items-center justify-center rounded-full bg-primary/15 font-semibold text-[10px] text-primary tabular-nums">
                  {idx + 1}
                </span>
                <CrosshairIcon className="size-3 shrink-0 text-muted-foreground" />
                <span className="truncate font-medium text-foreground">{title}</span>
              </div>
              {detail && <p className="mt-0.5 truncate font-mono text-[10px] text-muted-foreground">{detail}</p>}
              {ann.comment && <p className="mt-0.5 line-clamp-2 text-[11px] text-foreground/90">{ann.comment}</p>}
            </div>
            <button
              type="button"
              aria-label={tr("Delete page annotation #{0}", idx + 1)}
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
          className="self-center cursor-pointer rounded px-1.5 py-0.5 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground"
        >{tr("Clear annotations")}</button>
      )}
    </div>
  );
}
