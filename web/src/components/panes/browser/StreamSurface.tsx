import { useCallback, useEffect, useImperativeHandle, useMemo, useRef, useState, type KeyboardEvent, type Ref } from "react";

import {
  BrowserKeyKind,
  BrowserMouseKind,
  type BrowserFrame,
  type BrowserNavKind,
  type BrowserTab,
} from "@trizano/proto/node/v1/browser";

import { Spinner } from "~/components/ui/spinner";
import { useIsMobile } from "~/hooks/useMediaQuery";
import { isMac } from "~/lib/platform";
import { isComposing } from "~/lib/utils";
import type { WebAnnotationRect } from "~/lib/webAnnotations";
import { nodeApi } from "~/rpc/client";
import type { ForwardViewportPreset } from "~/state/forwardTabs";
import { panes } from "~/state/panes";
import { attempt, toast } from "~/state/toast";

import { AnnotationOverlay, type HoverHit, type PendingCapture } from "./AnnotationOverlay";
import { VIEWPORT_PRESETS } from "./BrowserToolbar";
import { attachBrowserTab, type BrowserSocket, type BrowserSocketStatus } from "./socket";
import { tr } from "~/lib/i18n";

const SPECIAL_KEYS = new Set([
  "Enter", "Backspace", "Tab", "Escape", "Delete",
  "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight",
  "Home", "End", "PageUp", "PageDown",
  "F1", "F2", "F3", "F4", "F5", "F6", "F7", "F8", "F9", "F10", "F11", "F12",
]);

function cdpModifiers(e: { altKey: boolean; ctrlKey: boolean; metaKey: boolean; shiftKey: boolean }): number {
  return (e.altKey ? 1 : 0) | (e.ctrlKey ? 2 : 0) | (e.metaKey ? 4 : 0) | (e.shiftKey ? 8 : 0);
}

export interface StreamSurfaceHandle {
  nav: (kind: BrowserNavKind, url?: string) => void;
  applyPreset: (id: ForwardViewportPreset) => void;
}

export interface StreamSurfaceProps {
  ref?: Ref<StreamSurfaceHandle>;
  scope: string;
  nodeId: string;
  tab: BrowserTab;
  containerSize: { width: number; height: number };
  annotating: boolean;
  spaceHeld: boolean;
  onLiveState: (tab: BrowserTab | undefined) => void;
}

/**
 * Node-hosted Chromium screencast surface: WebSocket frame decoding, pointer /
 * touch / wheel / IME input forwarding, auto viewport syncing, and node-backed
 * annotation capture.
 */
export function StreamSurface({
  ref,
  scope,
  nodeId,
  tab,
  containerSize,
  annotating,
  spaceHeld,
  onLiveState,
}: StreamSurfaceProps) {
  const isMobile = useIsMobile();
  const [socketStatus, setSocketStatus] = useState<BrowserSocketStatus>({ kind: "connecting" });
  const [hoverHit, setHoverHit] = useState<HoverHit | null>(null);

  const canvasRef = useRef<HTMLCanvasElement>(null);
  const imeRef = useRef<HTMLTextAreaElement>(null);
  const socketRef = useRef<BrowserSocket | null>(null);
  const decodingFrame = useRef(false);
  const latestFrame = useRef<BrowserFrame | null>(null);
  const touchState = useRef<{ id: number; startX: number; startY: number; lastX: number; lastY: number; scrolled: boolean } | null>(null);

  const tabName = tab.name;
  const pageW = tab.width || 1280;
  const pageH = tab.height || 800;

  const displayBox = useMemo(() => {
    if (containerSize.width <= 0 || containerSize.height <= 0) {
      return { width: pageW, height: pageH, scale: 1 };
    }
    const scale = Math.min(containerSize.width / pageW, containerSize.height / pageH);
    return {
      width: Math.max(1, Math.floor(pageW * scale)),
      height: Math.max(1, Math.floor(pageH * scale)),
      scale,
    };
  }, [containerSize.width, containerSize.height, pageW, pageH]);

  const toPageCoords = useCallback(
    (clientX: number, clientY: number) => {
      const canvas = canvasRef.current;
      if (!canvas) return { x: 0, y: 0 };
      const r = canvas.getBoundingClientRect();
      return {
        x: Math.max(0, Math.min(pageW, ((clientX - r.left) / Math.max(1, r.width)) * pageW)),
        y: Math.max(0, Math.min(pageH, ((clientY - r.top) / Math.max(1, r.height)) * pageH)),
      };
    },
    [pageW, pageH],
  );

  const drawFrame = useCallback(async (frame: BrowserFrame) => {
    if (decodingFrame.current) {
      latestFrame.current = frame;
      socketRef.current?.frameAck(frame.seq);
      return;
    }
    decodingFrame.current = true;
    try {
      const mime = frame.format === 2 ? "image/png" : "image/jpeg";
      const blob = new Blob([new Uint8Array(frame.data)], { type: mime });
      const bmp = await createImageBitmap(blob);
      const canvas = canvasRef.current;
      if (canvas) {
        if (canvas.width !== bmp.width || canvas.height !== bmp.height) {
          canvas.width = bmp.width;
          canvas.height = bmp.height;
        }
        canvas.getContext("2d")?.drawImage(bmp, 0, 0);
      }
      bmp.close();
    } finally {
      socketRef.current?.frameAck(frame.seq);
      decodingFrame.current = false;
      const queued = latestFrame.current;
      if (queued) {
        latestFrame.current = null;
        void drawFrame(queued);
      }
    }
  }, []);

  useEffect(() => {
    setHoverHit(null);
    onLiveState(undefined);
    const sock = attachBrowserTab(nodeId, tabName, {
      frame: (frame) => void drawFrame(frame),
      state: (next) => onLiveState(next),
      hit: (hit) => setHoverHit(hit.tag && hit.rect ? { rect: hit.rect, label: hit.label } : null),
      openUrl: (newTabName) => {
        if (newTabName.startsWith("tabs/")) panes.setBrowserTab(nodeId, newTabName);
      },
      notice: (msg) => toast(tr("Browser prompt"), msg, { tone: "info", duration: 3500 }),
      status: (st) => setSocketStatus(st),
    });
    socketRef.current = sock;
    return () => {
      sock.close();
      if (socketRef.current === sock) socketRef.current = null;
      onLiveState(undefined);
    };
  }, [nodeId, tabName, drawFrame, onLiveState]);

  // Send auto viewport size when unlocked and container changes.
  useEffect(() => {
    if (tab.viewportLocked || socketStatus.kind !== "attached") return;
    if (containerSize.width <= 0 || containerSize.height <= 0) return;
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const timer = setTimeout(() => {
      socketRef.current?.setViewport({
        width: containerSize.width,
        height: containerSize.height,
        dpr,
        locked: false,
        mobile: isMobile,
      });
    }, 120);
    return () => clearTimeout(timer);
  }, [tabName, tab.viewportLocked, socketStatus.kind, containerSize.width, containerSize.height, isMobile]);

  // Non-passive wheel listener for smooth scroll forwarding.
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const onWheel = (e: WheelEvent) => {
      if (annotating && !spaceHeld) return;
      e.preventDefault();
      const { x, y } = toPageCoords(e.clientX, e.clientY);
      socketRef.current?.mouse({ kind: BrowserMouseKind.WHEEL, x, y, dx: e.deltaX, dy: e.deltaY, modifiers: cdpModifiers(e) });
    };
    canvas.addEventListener("wheel", onWheel, { passive: false });
    return () => canvas.removeEventListener("wheel", onWheel);
  }, [annotating, spaceHeld, toPageCoords, tabName]);

  useImperativeHandle(
    ref,
    () => ({
      nav(kind, url) {
        socketRef.current?.nav(url !== undefined ? { kind, url } : { kind });
      },
      applyPreset(id) {
        const preset = VIEWPORT_PRESETS.find((p) => p.id === id);
        if (!preset || !socketRef.current) return;
        if (preset.id === "auto") {
          if (containerSize.width <= 0 || containerSize.height <= 0) return;
          socketRef.current.setViewport({
            width: containerSize.width,
            height: containerSize.height,
            dpr: Math.min(window.devicePixelRatio || 1, 2),
            locked: false,
            mobile: isMobile,
          });
          return;
        }
        socketRef.current.setViewport({
          width: preset.width!,
          height: preset.height!,
          dpr: preset.dpr!,
          locked: true,
          mobile: preset.mobile!,
        });
      },
    }),
    [containerSize.width, containerSize.height, isMobile],
  );

  const captureStream = useCallback(
    async (rect: WebAnnotationRect): Promise<PendingCapture | null> => {
      const res = await attempt(tr("Couldn't capture the page annotation"), () =>
        nodeApi(nodeId).browser.captureAnnotation({ tab: tabName, rect, withScreenshot: true }),
      );
      if (!res) return null;
      const b = res.bounds ?? { x: 0, y: 0, width: 0, height: 0 };
      const shot = res.screenshot;
      const mapEl = (it: { tag: string; text: string; selector: string; component: string; source: string }) => ({
        tag: it.tag,
        text: it.text,
        selector: it.selector,
        component: it.component,
        source: it.source,
      });
      return {
        tabName,
        url: res.url,
        viewportWidth: res.viewportWidth,
        viewportHeight: res.viewportHeight,
        dpr: res.dpr || 1,
        bounds: { x: b.x, y: b.y, width: b.width, height: b.height },
        ...(res.element ? { element: mapEl(res.element) } : {}),
        ancestorSelector: res.ancestorSelector,
        items: res.items.map(mapEl),
        ...(shot
          ? { attachment: { id: shot.id, name: shot.name, mimeType: shot.mimeType, size: Number(shot.size) } }
          : {}),
      };
    },
    [nodeId, tabName],
  );

  const handleHover = useCallback((x: number, y: number) => socketRef.current?.hitTest(x, y), []);
  const handleClearHover = useCallback(() => setHoverHit(null), []);
  const handleHit = useCallback((x: number, y: number) => captureStream({ x, y, width: 0, height: 0 }), [captureStream]);

  const forwardKey = (kind: BrowserKeyKind, e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (isComposing(e.nativeEvent) || e.key === "Process") return;
    if (kind === BrowserKeyKind.DOWN && (isMac ? e.metaKey : e.ctrlKey) && e.key.toLowerCase() === "v") return;
    if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) return;
    if (SPECIAL_KEYS.has(e.key) || e.ctrlKey || e.metaKey || e.altKey) {
      e.preventDefault();
      socketRef.current?.key({ kind, key: e.key, code: e.code, keyCode: e.keyCode, modifiers: cdpModifiers(e) });
    }
  };

  const showOverlay = annotating && !spaceHeld;

  return (
    <>
      {/* Hidden textarea for IME composition and clipboard paste */}
      <textarea
        ref={imeRef}
        aria-label={tr("Page input")}
        autoCapitalize="off"
        autoComplete="off"
        autoCorrect="off"
        spellCheck={false}
        className="pointer-events-none fixed -top-96 -left-96 size-px opacity-0"
        onCompositionEnd={(e) => {
          if (e.data) socketRef.current?.insertText(e.data);
          e.currentTarget.value = "";
        }}
        onInput={(e) => {
          if ((e.nativeEvent as InputEvent).isComposing || !e.currentTarget.value) return;
          socketRef.current?.insertText(e.currentTarget.value);
          e.currentTarget.value = "";
        }}
        onPaste={(e) => {
          e.preventDefault();
          const text = e.clipboardData.getData("text/plain");
          if (text) socketRef.current?.insertText(text);
        }}
        onKeyDown={(e) => forwardKey(BrowserKeyKind.DOWN, e)}
        onKeyUp={(e) => forwardKey(BrowserKeyKind.UP, e)}
      />

      <div
        className="relative overflow-hidden shadow-sm ring-1 ring-border/70"
        style={{ width: displayBox.width, height: displayBox.height }}
      >
        <canvas
          ref={canvasRef}
          className="block size-full touch-none bg-white"
          onContextMenu={(e) => e.preventDefault()}
          onPointerDown={(e) => {
            if (showOverlay) return;
            e.currentTarget.setPointerCapture(e.pointerId);
            const { x, y } = toPageCoords(e.clientX, e.clientY);
            if (e.pointerType === "touch") {
              touchState.current = { id: e.pointerId, startX: e.clientX, startY: e.clientY, lastX: e.clientX, lastY: e.clientY, scrolled: false };
              return;
            }
            imeRef.current?.focus({ preventScroll: true });
            socketRef.current?.mouse({ kind: BrowserMouseKind.DOWN, x, y, button: e.button, clicks: e.detail || 1, modifiers: cdpModifiers(e) });
          }}
          onPointerMove={(e) => {
            if (showOverlay) return;
            const { x, y } = toPageCoords(e.clientX, e.clientY);
            if (e.pointerType === "touch") {
              const st = touchState.current;
              if (!st || st.id !== e.pointerId) return;
              if (Math.hypot(e.clientX - st.startX, e.clientY - st.startY) > 6) st.scrolled = true;
              if (st.scrolled) {
                const dx = (st.lastX - e.clientX) / Math.max(0.1, displayBox.scale);
                const dy = (st.lastY - e.clientY) / Math.max(0.1, displayBox.scale);
                st.lastX = e.clientX;
                st.lastY = e.clientY;
                socketRef.current?.mouse({ kind: BrowserMouseKind.WHEEL, x, y, dx, dy });
              }
              return;
            }
            socketRef.current?.mouse({ kind: BrowserMouseKind.MOVE, x, y, modifiers: cdpModifiers(e) });
          }}
          onPointerUp={(e) => {
            if (showOverlay) return;
            const { x, y } = toPageCoords(e.clientX, e.clientY);
            if (e.pointerType === "touch") {
              const st = touchState.current;
              touchState.current = null;
              if (st && !st.scrolled) {
                imeRef.current?.focus({ preventScroll: true });
                socketRef.current?.mouse({ kind: BrowserMouseKind.DOWN, x, y, button: 0, clicks: 1 });
                socketRef.current?.mouse({ kind: BrowserMouseKind.UP, x, y, button: 0, clicks: 1 });
              }
              return;
            }
            socketRef.current?.mouse({ kind: BrowserMouseKind.UP, x, y, button: e.button, clicks: e.detail || 1, modifiers: cdpModifiers(e) });
          }}
        />

        <AnnotationOverlay
          scope={scope}
          tabId={tabName}
          url={tab.url}
          pageW={pageW}
          pageH={pageH}
          scale={displayBox.scale}
          annotating={annotating}
          spaceHeld={spaceHeld}
          hoverHit={hoverHit}
          onHover={handleHover}
          onClearHover={handleClearHover}
          hit={handleHit}
          region={captureStream}
        />

        {(socketStatus.kind === "connecting" ||
          socketStatus.kind === "reconnecting" ||
          socketStatus.kind === "closed") && (
          <div className="pointer-events-none absolute inset-x-0 top-2 z-30 flex justify-center">
            <div className="inline-flex items-center gap-1.5 rounded-full border border-border bg-popover/95 px-2.5 py-1 text-popover-foreground text-xs shadow-sm backdrop-blur-xs">
              {(socketStatus.kind === "connecting" || socketStatus.kind === "reconnecting") && (
                <Spinner className="size-3" />
              )}
              <span>
                {socketStatus.kind === "connecting"
                  ? tr("Connecting to the browser…")
                  : socketStatus.kind === "reconnecting"
                    ? tr("Reconnecting to the browser…")
                    : socketStatus.reason}
              </span>
            </div>
          </div>
        )}
      </div>
    </>
  );
}
