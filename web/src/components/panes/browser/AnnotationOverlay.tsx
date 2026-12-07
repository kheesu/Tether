import { XIcon } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { Button } from "~/components/ui/button";
import { Spinner } from "~/components/ui/spinner";
import { isMac } from "~/lib/platform";
import type { UploadedAttachment } from "~/lib/uploads";
import { cn, isComposing } from "~/lib/utils";
import type { WebAnnotationElement, WebAnnotationRect } from "~/lib/webAnnotations";
import { useScopeWebAnnotations, webAnnotationsStore } from "~/state/webAnnotations";
import { tr } from "~/lib/i18n";

export interface HoverHit {
  rect: WebAnnotationRect;
  label: string;
}

export interface PendingCapture {
  tabName: string;
  url: string;
  viewportWidth: number;
  viewportHeight: number;
  dpr: number;
  bounds: WebAnnotationRect;
  element?: WebAnnotationElement;
  ancestorSelector: string;
  items: WebAnnotationElement[];
  attachment?: UploadedAttachment;
}

/** Tracks whether the user is holding Space to pass pointer input through while annotating. */
export function useSpaceHold(active: boolean): boolean {
  const [held, setHeld] = useState(false);

  useEffect(() => {
    if (!active) {
      setHeld(false);
      return;
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.code !== "Space") return;
      const el = document.activeElement;
      if (el?.tagName === "INPUT" || el?.tagName === "TEXTAREA") return;
      e.preventDefault();
      setHeld(true);
    };
    const onKeyUp = (e: KeyboardEvent) => {
      if (e.code === "Space") setHeld(false);
    };
    const onBlur = () => setHeld(false);
    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("keyup", onKeyUp);
    window.addEventListener("blur", onBlur);
    return () => {
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("keyup", onKeyUp);
      window.removeEventListener("blur", onBlur);
    };
  }, [active]);

  return held;
}

export interface AnnotationOverlayProps {
  scope: string;
  tabId: string;
  url: string;
  pageW: number;
  pageH: number;
  scale: number;
  annotating: boolean;
  spaceHeld: boolean;
  hoverHit: HoverHit | null;
  onHover: (x: number, y: number) => void;
  onClearHover: () => void;
  hit: (x: number, y: number) => Promise<PendingCapture | null>;
  region: (rect: WebAnnotationRect) => Promise<PendingCapture | null>;
}

/**
 * Shared web-annotation layer placed over either the streaming canvas or the
 * desktop forwarded iframe: numbered pins, hover highlight, click/drag capture,
 * spacebar pass-through, and the comment popover.
 */
export function AnnotationOverlay(p: AnnotationOverlayProps) {
  const [dragBox, setDragBox] = useState<WebAnnotationRect | null>(null);
  const [capturing, setCapturing] = useState(false);
  const [pendingCapture, setPendingCapture] = useState<PendingCapture | null>(null);
  const [commentText, setCommentText] = useState("");

  const lastHitSent = useRef(0);
  const dragOrigin = useRef<{ x: number; y: number } | null>(null);
  const commentRef = useRef<HTMLTextAreaElement>(null);

  const scopeAnnotations = useScopeWebAnnotations(p.scope);
  const tabAnnotations = useMemo(
    () =>
      scopeAnnotations
        .map((ann, globalIdx) => ({ ann, number: globalIdx + 1 }))
        .filter(({ ann }) => ann.tabName === p.tabId && ann.url === p.url),
    [scopeAnnotations, p.tabId, p.url],
  );

  // Clear transient capture UI when switching tabs or leaving annotation mode.
  useEffect(() => {
    setDragBox(null);
    setPendingCapture(null);
    setCommentText("");
  }, [p.tabId, p.annotating]);

  useEffect(() => {
    if (p.spaceHeld) p.onClearHover();
  }, [p.spaceHeld, p.onClearHover]);

  useEffect(() => {
    if (pendingCapture) commentRef.current?.focus();
  }, [pendingCapture]);

  const toPageCoords = useCallback(
    (el: HTMLElement, clientX: number, clientY: number) => {
      const r = el.getBoundingClientRect();
      return {
        x: Math.max(0, Math.min(p.pageW, ((clientX - r.left) / Math.max(1, r.width)) * p.pageW)),
        y: Math.max(0, Math.min(p.pageH, ((clientY - r.top) / Math.max(1, r.height)) * p.pageH)),
      };
    },
    [p.pageW, p.pageH],
  );

  const runCapture = async (capture: () => Promise<PendingCapture | null>) => {
    if (capturing) return;
    setCapturing(true);
    try {
      const res = await capture();
      if (res) {
        setPendingCapture(res);
        setCommentText("");
      }
    } finally {
      setCapturing(false);
    }
  };

  const submitAnnotation = () => {
    if (!pendingCapture) return;
    webAnnotationsStore.add(p.scope, {
      tabName: pendingCapture.tabName,
      url: pendingCapture.url,
      viewportWidth: pendingCapture.viewportWidth,
      viewportHeight: pendingCapture.viewportHeight,
      dpr: pendingCapture.dpr,
      bounds: pendingCapture.bounds,
      ...(pendingCapture.element ? { element: pendingCapture.element } : {}),
      ancestorSelector: pendingCapture.ancestorSelector,
      items: pendingCapture.items,
      comment: commentText.trim(),
      ...(pendingCapture.attachment ? { attachment: pendingCapture.attachment } : {}),
      includeScreenshot: Boolean(pendingCapture.attachment),
    });
    setPendingCapture(null);
    setCommentText("");
  };

  return (
    <>
      {/* Numbered pins for submitted annotations on this tab & URL */}
      {tabAnnotations.map(({ ann, number }) => {
        const left = ann.bounds.x * p.scale;
        const top = ann.bounds.y * p.scale;
        return (
          <div
            key={ann.id}
            title={ann.comment || (ann.element ? `<${ann.element.tag}>` : tr("Box annotation"))}
            style={{ left: Math.max(4, left), top: Math.max(4, top) }}
            className="pointer-events-none absolute z-10 flex size-5 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full bg-primary font-semibold text-[11px] text-primary-foreground shadow ring-2 ring-background tabular-nums"
          >
            {number}
          </div>
        );
      })}

      {/* Annotation capture overlay */}
      {p.annotating && (
        <div
          aria-label={tr("Page annotation overlay")}
          className={cn("absolute inset-0 z-20", p.spaceHeld ? "pointer-events-none" : "cursor-crosshair")}
          onPointerMove={(e) => {
            if (p.spaceHeld) return;
            const pt = toPageCoords(e.currentTarget, e.clientX, e.clientY);
            if (dragOrigin.current) {
              const ox = dragOrigin.current.x;
              const oy = dragOrigin.current.y;
              setDragBox({
                x: Math.min(ox, pt.x),
                y: Math.min(oy, pt.y),
                width: Math.abs(pt.x - ox),
                height: Math.abs(pt.y - oy),
              });
              return;
            }
            const now = performance.now();
            if (now - lastHitSent.current >= 60) {
              lastHitSent.current = now;
              p.onHover(pt.x, pt.y);
            }
          }}
          onPointerLeave={() => {
            if (!dragOrigin.current) p.onClearHover();
          }}
          onPointerDown={(e) => {
            if (p.spaceHeld || e.button !== 0) return;
            e.preventDefault();
            e.currentTarget.setPointerCapture(e.pointerId);
            setPendingCapture(null);
            dragOrigin.current = toPageCoords(e.currentTarget, e.clientX, e.clientY);
            setDragBox(null);
          }}
          onPointerUp={(e) => {
            if (p.spaceHeld || !dragOrigin.current) return;
            const origin = dragOrigin.current;
            dragOrigin.current = null;
            const pt = toPageCoords(e.currentTarget, e.clientX, e.clientY);
            const dx = Math.abs(pt.x - origin.x);
            const dy = Math.abs(pt.y - origin.y);
            setDragBox(null);
            if (dx > 6 || dy > 6) {
              const rect = { x: Math.min(origin.x, pt.x), y: Math.min(origin.y, pt.y), width: dx, height: dy };
              void runCapture(() => p.region(rect));
            } else {
              void runCapture(() => p.hit(pt.x, pt.y));
            }
          }}
        >
          {/* Hover highlight box */}
          {!dragBox && p.hoverHit?.rect && (
            <div
              style={{
                left: p.hoverHit.rect.x * p.scale,
                top: p.hoverHit.rect.y * p.scale,
                width: p.hoverHit.rect.width * p.scale,
                height: p.hoverHit.rect.height * p.scale,
              }}
              className="pointer-events-none absolute rounded-xs border-2 border-primary bg-primary/12"
            >
              {p.hoverHit.label && (
                <span className="absolute -top-5 left-0 max-w-60 truncate rounded bg-primary px-1.5 py-0.5 font-mono text-[10px] text-primary-foreground shadow">
                  {p.hoverHit.label}
                </span>
              )}
            </div>
          )}

          {/* Active region drag box */}
          {dragBox && (
            <div
              style={{
                left: dragBox.x * p.scale,
                top: dragBox.y * p.scale,
                width: dragBox.width * p.scale,
                height: dragBox.height * p.scale,
              }}
              className="pointer-events-none absolute border-2 border-primary border-dashed bg-primary/15"
            >
              <span className="absolute -top-5 left-0 rounded bg-primary px-1.5 py-0.5 font-mono text-[10px] text-primary-foreground tabular-nums shadow">
                {Math.round(dragBox.width)}×{Math.round(dragBox.height)}
              </span>
            </div>
          )}
        </div>
      )}

      {/* Comment popover after element click or region drag */}
      {pendingCapture && (
        <div
          role="dialog"
          aria-label={tr("Add page annotation")}
          onPointerDown={(e) => e.stopPropagation()}
          className="absolute right-3 bottom-3 left-3 z-30 mx-auto max-w-sm rounded-xl border border-border bg-popover p-3 text-popover-foreground shadow-panel"
        >
          <div className="mb-2 flex items-start justify-between gap-2">
            <div className="min-w-0">
              <div className="truncate font-medium text-xs">
                {pendingCapture.element
                  ? `<${pendingCapture.element.tag}>${pendingCapture.element.text ? ` "${pendingCapture.element.text}"` : ""}`
                  : tr("Selected area {0}×{1}", Math.round(pendingCapture.bounds.width), Math.round(pendingCapture.bounds.height))}
              </div>
              <div className="mt-0.5 truncate font-mono text-[10px] text-muted-foreground">
                {pendingCapture.element
                  ? pendingCapture.element.source || pendingCapture.element.selector
                  : pendingCapture.ancestorSelector &&
                      pendingCapture.ancestorSelector !== "body" &&
                      pendingCapture.ancestorSelector !== "html"
                    ? pendingCapture.ancestorSelector
                    : tr("{0} matching elements", pendingCapture.items.length)}
              </div>
            </div>
            <button
              type="button"
              aria-label={tr("Cancel annotation")}
              onClick={() => setPendingCapture(null)}
              className="flex size-5 shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground hover:bg-accent hover:text-foreground"
            >
              <XIcon className="size-3.5" />
            </button>
          </div>
          <textarea
            ref={commentRef}
            rows={2}
            value={commentText}
            onChange={(e) => setCommentText(e.target.value)}
            onKeyDown={(e) => {
              if (isComposing(e.nativeEvent)) return;
              if (e.key === "Escape") {
                e.preventDefault();
                setPendingCapture(null);
                return;
              }
              if (e.key === "Enter" && (isMac ? e.metaKey : e.ctrlKey)) {
                e.preventDefault();
                submitAnnotation();
              }
            }}
            placeholder={tr("Write what to change… ({0}+Enter to submit)", isMac ? "⌘" : "Ctrl")}
            className="w-full resize-none rounded-lg border border-border bg-card px-2.5 py-1.5 text-xs text-foreground outline-none focus:border-border-strong focus:ring-2 focus:ring-ring/25"
          />
          <div className="mt-2 flex items-center justify-end gap-1.5">
            <Button type="button" variant="ghost" size="xs" onClick={() => setPendingCapture(null)}>{tr("Cancel")}</Button>
            <Button type="button" size="xs" onClick={submitAnnotation}>{tr("Add annotation")}</Button>
          </div>
        </div>
      )}

      {/* Capture progress pill */}
      {capturing && (
        <div className="pointer-events-none absolute inset-x-0 top-2 z-30 flex justify-center">
          <div className="inline-flex items-center gap-1.5 rounded-full border border-border bg-popover/95 px-2.5 py-1 text-popover-foreground text-xs shadow-sm backdrop-blur-xs">
            <Spinner className="size-3" />
            <span>{tr("Capturing the annotation…")}</span>
          </div>
        </div>
      )}
    </>
  );
}
