import { useCallback, useEffect, useImperativeHandle, useMemo, useRef, useState, type Ref } from "react";

import type { WebAnnotationElement, WebAnnotationRect } from "~/lib/webAnnotations";
import { forwardTabsStore, type ForwardTab } from "~/state/forwardTabs";
import { attempt } from "~/state/toast";

import { AnnotationOverlay, type HoverHit, type PendingCapture } from "./AnnotationOverlay";
import { VIEWPORT_PRESETS } from "./BrowserToolbar";
import { tr } from "~/lib/i18n";

interface BridgeHitResult {
  rect: WebAnnotationRect;
  tag: string;
  text: string;
  selector: string;
  component: string;
  source: string;
}

interface BridgeRegionResult {
  rect: WebAnnotationRect;
  ancestorSelector: string;
  items: WebAnnotationElement[];
}

export interface ForwardSurfaceHandle {
  nav: (op: "back" | "forward" | "reload") => void;
}

export interface ForwardSurfaceProps {
  ref?: Ref<ForwardSurfaceHandle>;
  scope: string;
  nodeId: string;
  tab: ForwardTab;
  title: string;
  containerSize: { width: number; height: number };
  annotating: boolean;
  spaceHeld: boolean;
}

/**
 * Desktop port-forwarded iframe surface: renders http://127.0.0.1:<port>,
 * syncs address/navigation over the postMessage forward bridge, applies CSS
 * viewport presets, and delegates annotation capture through postMessage.
 */
export function ForwardSurface({
  ref,
  scope,
  nodeId,
  tab,
  title,
  containerSize,
  annotating,
  spaceHeld,
}: ForwardSurfaceProps) {
  const [hoverHit, setHoverHit] = useState<HoverHit | null>(null);
  const iframeRef = useRef<HTMLIFrameElement>(null);

  const bridgeSeq = useRef(0);
  const latestHoverSeq = useRef(0);
  const bridgePending = useRef(
    new Map<
      number,
      { resolve: (val: unknown) => void; reject: (err: Error) => void; timer?: ReturnType<typeof setTimeout> }
    >(),
  );

  // Capture initial src once per tab mount / explicit navigation so SPA
  // pushState updates to tab.url never reload the iframe.
  const mountSrcRef = useRef<{ key: string; src: string } | null>(null);
  const iframeKey = `${tab.id}-${tab.navNonce}`;
  if (mountSrcRef.current?.key !== iframeKey) {
    mountSrcRef.current = { key: iframeKey, src: tab.url || tab.src };
  }
  const iframeMountSrc = mountSrcRef.current.src;

  const presetObj = VIEWPORT_PRESETS.find((p) => p.id === tab.viewportPreset)!;
  const pageW = presetObj.width ?? (containerSize.width || 1280);
  const pageH = presetObj.height ?? (containerSize.height || 800);

  const displayBox = useMemo(() => {
    if (containerSize.width <= 0 || containerSize.height <= 0) {
      return { width: pageW, height: pageH, scale: 1 };
    }
    if (tab.viewportPreset === "auto") {
      return { width: containerSize.width, height: containerSize.height, scale: 1 };
    }
    const scale = Math.min(1, containerSize.width / pageW, containerSize.height / pageH);
    return {
      width: Math.max(1, Math.floor(pageW * scale)),
      height: Math.max(1, Math.floor(pageH * scale)),
      scale,
    };
  }, [containerSize.width, containerSize.height, pageW, pageH, tab.viewportPreset]);

  const sendBridgeNav = useCallback((op: "back" | "forward" | "reload" | "location") => {
    iframeRef.current?.contentWindow?.postMessage({ trizano: 1, op }, "*");
  }, []);

  const callBridge = useCallback(<T,>(payload: Record<string, unknown>, timeoutMs?: number): Promise<T> => {
    const win = iframeRef.current?.contentWindow;
    if (!win) return Promise.reject(new Error(tr("The preview page hasn't loaded yet")));
    const id = ++bridgeSeq.current;
    return new Promise<T>((resolve, reject) => {
      const entry: {
        resolve: (val: unknown) => void;
        reject: (err: Error) => void;
        timer?: ReturnType<typeof setTimeout>;
      } = { resolve: resolve as (val: unknown) => void, reject };
      if (timeoutMs) {
        entry.timer = setTimeout(() => {
          bridgePending.current.delete(id);
          reject(new Error(tr("The page didn't respond to the annotation request")));
        }, timeoutMs);
      }
      bridgePending.current.set(id, entry);
      win.postMessage({ trizano: 1, id, ...payload }, "*");
    });
  }, []);

  useImperativeHandle(
    ref,
    () => ({
      nav: (op) => sendBridgeNav(op),
    }),
    [sendBridgeNav],
  );

  // Listen to postMessage location pushes and RPC replies from this iframe.
  useEffect(() => {
    setHoverHit(null);
    const onMessage = (e: MessageEvent) => {
      if (e.source !== iframeRef.current?.contentWindow) return;
      const data = e.data;
      if (!data || typeof data !== "object" || data.trizano !== 1) return;
      if (data.type === "location" && typeof data.url === "string") {
        forwardTabsStore.updateLocation(nodeId, tab.id, {
          url: data.url,
          title: typeof data.title === "string" ? data.title : "",
          canGoBack: Boolean(data.canGoBack),
          canGoForward: Boolean(data.canGoForward),
        });
        return;
      }
      if (typeof data.id === "number") {
        const pending = bridgePending.current.get(data.id);
        if (!pending) return;
        bridgePending.current.delete(data.id);
        if (pending.timer) clearTimeout(pending.timer);
        pending.resolve(data.result);
      }
    };
    window.addEventListener("message", onMessage);
    return () => {
      window.removeEventListener("message", onMessage);
      for (const [, p] of bridgePending.current) {
        if (p.timer) clearTimeout(p.timer);
        p.reject(new Error(tr("The tab changed")));
      }
      bridgePending.current.clear();
    };
  }, [nodeId, tab.id]);

  const handleHover = useCallback(
    (x: number, y: number) => {
      const seq = ++latestHoverSeq.current;
      void callBridge<BridgeHitResult | null>({ op: "hit", x, y })
        .then((res) => {
          if (seq !== latestHoverSeq.current) return;
          if (res && res.tag) {
            const label = res.component ? `<${res.tag}> (${res.component})` : `<${res.tag}>`;
            setHoverHit({ rect: res.rect, label });
          } else {
            setHoverHit(null);
          }
        })
        .catch(() => {});
    },
    [callBridge],
  );

  const handleClearHover = useCallback(() => {
    latestHoverSeq.current++;
    setHoverHit(null);
  }, []);

  const handleHit = useCallback(
    async (x: number, y: number): Promise<PendingCapture | null> => {
      const res = await attempt(tr("Couldn't capture the page annotation"), () =>
        callBridge<BridgeHitResult | null>({ op: "hit", x, y }, 4000),
      );
      if (!res || !res.tag) return null;
      return {
        tabName: tab.id,
        url: tab.url,
        viewportWidth: Math.round(pageW),
        viewportHeight: Math.round(pageH),
        dpr: window.devicePixelRatio || 1,
        bounds: res.rect,
        element: {
          tag: res.tag,
          text: res.text,
          selector: res.selector,
          component: res.component,
          source: res.source,
        },
        ancestorSelector: "",
        items: [],
      };
    },
    [callBridge, tab.id, tab.url, pageW, pageH],
  );

  const handleRegion = useCallback(
    async (rect: WebAnnotationRect): Promise<PendingCapture | null> => {
      const res = await attempt(tr("Couldn't capture the page annotation"), () =>
        callBridge<BridgeRegionResult | null>({ op: "region", rect }, 4000),
      );
      if (!res) return null;
      return {
        tabName: tab.id,
        url: tab.url,
        viewportWidth: Math.round(pageW),
        viewportHeight: Math.round(pageH),
        dpr: window.devicePixelRatio || 1,
        bounds: res.rect,
        ancestorSelector: res.ancestorSelector,
        items: res.items,
      };
    },
    [callBridge, tab.id, tab.url, pageW, pageH],
  );

  return (
    <div
      className="relative overflow-hidden shadow-sm ring-1 ring-border/70"
      style={{ width: displayBox.width, height: displayBox.height }}
    >
      <iframe
        ref={iframeRef}
        key={iframeKey}
        src={iframeMountSrc}
        title={title}
        onLoad={() => sendBridgeNav("location")}
        style={{
          width: pageW,
          height: pageH,
          transform: displayBox.scale < 1 ? `scale(${displayBox.scale})` : undefined,
          transformOrigin: "top left",
        }}
        className="block border-0 bg-white"
      />

      <AnnotationOverlay
        scope={scope}
        tabId={tab.id}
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
        region={handleRegion}
      />
    </div>
  );
}
