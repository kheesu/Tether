import { DownloadIcon, FolderOpenIcon, ImageOffIcon, RefreshCwIcon, XIcon, ZoomInIcon, ZoomOutIcon } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import { Dialog, DialogPopup } from "~/components/ui/dialog";
import { Spinner } from "~/components/ui/spinner";
import { cn } from "~/lib/utils";
import { tr } from "~/lib/i18n";

export interface ImageLightboxTarget {
  src: string;
  title: string;
  subtitle?: string;
  downloadUrl?: string;
  onOpenInFiles?: () => void;
}

/** The URL a retry loads: a query string defeats the cache, except on data: and blob: URLs, which have none to take. */
export function retryUrl(src: string, attempt: number): string {
  if (attempt === 0 || /^(?:data|blob):/i.test(src)) return src;
  return `${src}${src.includes("?") ? "&" : "?"}_r=${attempt}`;
}

/**
 * The width to draw the image at: zoom is relative to the size it fits the
 * viewport at (fitWidth), so 50% halves what is on screen and 200% doubles it,
 * however large the image itself is. At 100% it simply fits.
 */
export function zoomedWidth(fitWidth: number, zoom: number): number | undefined {
  return Math.abs(zoom - 1) < 0.01 ? undefined : Math.round(fitWidth * zoom);
}

/** Interactive modal image preview with fit/actual-size toggle, zoom controls, download, and error recovery. */
export function ImageLightbox({
  target,
  onClose,
}: {
  target: ImageLightboxTarget | null;
  onClose: () => void;
}) {
  const [status, setStatus] = useState<"loading" | "loaded" | "error">("loading");
  const [dims, setDims] = useState<{ w: number; h: number } | null>(null);
  const [zoom, setZoom] = useState<number>(1);
  // The image's width when it fits, taken as zoom leaves 100%, which zoom scales.
  const [fitWidth, setFitWidth] = useState(0);
  const [attempt, setAttempt] = useState(0);
  const img = useRef<HTMLImageElement>(null);

  useEffect(() => {
    if (!target) return;
    setStatus("loading");
    setDims(null);
    setZoom(1);
    setAttempt(0);
  }, [target?.src]);

  if (!target) return null;

  const imgSrc = retryUrl(target.src, attempt);
  const isZoomed = zoom > 1.01;
  const zoomTo = (next: (z: number) => number) => {
    if (Math.abs(zoom - 1) < 0.01) setFitWidth(img.current!.clientWidth);
    setZoom(next);
  };
  const width = zoomedWidth(fitWidth, zoom);

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogPopup
        showCloseButton={false}
        bottomStickOnMobile={false}
        className="w-[min(94vw,1200px)] max-w-[min(94vw,1200px)] overflow-hidden p-0"
      >
        {/* Header bar */}
        <div className="flex items-center justify-between gap-3 border-divider border-b bg-card/90 px-4 py-2.5">
          <div className="min-w-0 flex-1">
            <div className="truncate font-medium text-foreground text-sm">{target.title || tr("Image preview")}</div>
            {(target.subtitle || dims) && (
              <div className="flex items-center gap-2 truncate font-mono text-2xs text-muted-foreground">
                {dims && (
                  <span className="shrink-0 tabular-nums">
                    {dims.w} × {dims.h}
                  </span>
                )}
                {dims && target.subtitle && <span aria-hidden>·</span>}
                {target.subtitle && <span className="truncate">{target.subtitle}</span>}
              </div>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-1">
            {status === "loaded" && (
              <>
                <button
                  type="button"
                  aria-label={tr("Zoom out")}
                  title={tr("Zoom out")}
                  disabled={zoom <= 0.25}
                  onClick={() => zoomTo((z) => Math.max(0.25, Math.round((z - 0.25) * 100) / 100))}
                  className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground disabled:cursor-not-allowed disabled:opacity-40"
                >
                  <ZoomOutIcon className="size-3.5" />
                </button>
                <button
                  type="button"
                  title={tr("Reset zoom")}
                  onClick={() => zoomTo((z) => (Math.abs(z - 1) < 0.05 ? 2 : 1))}
                  className="inline-flex h-7 min-w-11 cursor-pointer items-center justify-center rounded-md px-1.5 font-mono text-2xs text-muted-foreground tabular-nums transition-colors hover:bg-accent hover:text-foreground"
                >
                  {Math.round(zoom * 100)}%
                </button>
                <button
                  type="button"
                  aria-label={tr("Zoom in")}
                  title={tr("Zoom in")}
                  disabled={zoom >= 4}
                  onClick={() => zoomTo((z) => Math.min(4, Math.round((z + 0.25) * 100) / 100))}
                  className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground disabled:cursor-not-allowed disabled:opacity-40"
                >
                  <ZoomInIcon className="size-3.5" />
                </button>
              </>
            )}
            {target.onOpenInFiles && (
              <button
                type="button"
                title={tr("Open in the Files panel")}
                onClick={() => {
                  onClose();
                  target.onOpenInFiles?.();
                }}
                className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-md px-2 text-muted-foreground text-xs transition-colors hover:bg-accent hover:text-foreground"
              >
                <FolderOpenIcon className="size-3.5" />
                <span className="hidden sm:inline">{tr("Files panel")}</span>
              </button>
            )}
            {target.downloadUrl && (
              <a
                href={target.downloadUrl}
                download={target.title || ""}
                title={tr("Download image")}
                className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-muted-foreground text-xs transition-colors hover:bg-accent hover:text-foreground"
              >
                <DownloadIcon className="size-3.5" />
                <span className="hidden sm:inline">{tr("Download")}</span>
              </a>
            )}
            <button
              type="button"
              aria-label={tr("Close preview")}
              onClick={onClose}
              className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
            >
              <XIcon className="size-4" />
            </button>
          </div>
        </div>

        {/* Viewport */}
        <div
          className={cn(
            "relative flex max-h-[82vh] min-h-[260px] items-center justify-center overflow-auto bg-neutral-950/90 p-4",
            isZoomed && "items-start justify-start",
          )}
          style={{
            backgroundImage:
              "linear-gradient(45deg, rgba(255,255,255,0.04) 25%, transparent 25%), linear-gradient(-45deg, rgba(255,255,255,0.04) 25%, transparent 25%), linear-gradient(45deg, transparent 75%, rgba(255,255,255,0.04) 75%), linear-gradient(-45deg, transparent 75%, rgba(255,255,255,0.04) 75%)",
            backgroundSize: "20px 20px",
            backgroundPosition: "0 0, 0 10px, 10px -10px, -10px 0",
          }}
        >
          {status === "loading" && (
            <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-2 text-muted-foreground text-xs">
              <Spinner className="size-5" />
              <span>{tr("Loading image…")}</span>
            </div>
          )}

          {status === "error" ? (
            <div className="flex max-w-md flex-col items-center gap-3 px-4 py-8 text-center">
              <ImageOffIcon className="size-8 text-muted-foreground/70" />
              <div className="font-medium text-foreground text-sm">{tr("Couldn't load the image")}</div>
              <div className="break-all font-mono text-2xs text-muted-foreground">{target.subtitle || target.src}</div>
              <button
                type="button"
                onClick={() => {
                  setStatus("loading");
                  setAttempt((a) => a + 1);
                }}
                className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg border border-border bg-card px-3 text-foreground text-xs transition-colors hover:bg-accent"
              >
                <RefreshCwIcon className="size-3.5" />
                <span>{tr("Retry")}</span>
              </button>
            </div>
          ) : (
            <img
              key={attempt}
              ref={img}
              src={imgSrc}
              alt={target.title}
              onLoad={(e) => {
                const el = e.currentTarget;
                setDims({ w: el.naturalWidth, h: el.naturalHeight });
                setStatus("loaded");
              }}
              onError={() => setStatus("error")}
              onClick={() => status === "loaded" && zoomTo((z) => (Math.abs(z - 1) < 0.05 ? 2 : 1))}
              style={width === undefined ? undefined : { width: `${width}px`, maxWidth: "none", maxHeight: "none" }}
              className={cn(
                "rounded-md object-contain shadow-md transition-opacity duration-150",
                status === "loading" ? "opacity-0" : "opacity-100",
                isZoomed ? "cursor-zoom-out" : "max-h-[76vh] max-w-full cursor-zoom-in",
              )}
            />
          )}
        </div>
      </DialogPopup>
    </Dialog>
  );
}
