import { create, fromBinary, toBinary, type MessageInitShape } from "@bufbuild/protobuf";

import {
  AttachTabRequestSchema,
  AttachTabResponseSchema,
  BrowserKeyInputSchema,
  BrowserMouseInputSchema,
  BrowserNavActionSchema,
  BrowserRectSchema,
  BrowserViewportSchema,
  type AttachTabRequest,
  type BrowserFrame,
  type BrowserHitResult,
  type BrowserTab,
} from "@trizano/proto/node/v1/browser";
import { tr } from "~/lib/i18n";

const MIN_BACKOFF_MS = 500;
const MAX_BACKOFF_MS = 8_000;
const NORMAL_CLOSURE = 1000;
const PERMANENT_MIN = 4400;
const PERMANENT_MAX = 4499;

export type BrowserSocketStatus =
  | { kind: "connecting" }
  | { kind: "attached" }
  | { kind: "reconnecting" }
  | { kind: "closed"; reason: string };

export interface BrowserSink {
  frame(frame: BrowserFrame): void;
  state(tab: BrowserTab): void;
  hit(hit: BrowserHitResult): void;
  openUrl(tabNameOrUrl: string): void;
  notice(message: string): void;
  status(status: BrowserSocketStatus): void;
}

export interface BrowserSocket {
  setViewport(vp: MessageInitShape<typeof BrowserViewportSchema>): void;
  nav(action: MessageInitShape<typeof BrowserNavActionSchema>): void;
  mouse(input: MessageInitShape<typeof BrowserMouseInputSchema>): void;
  key(input: MessageInitShape<typeof BrowserKeyInputSchema>): void;
  insertText(text: string): void;
  hitTest(x: number, y: number): void;
  frameAck(seq: number): void;
  close(): void;
}

function closedForGood(code: number): boolean {
  return code === NORMAL_CLOSURE || (code >= PERMANENT_MIN && code <= PERMANENT_MAX);
}

/**
 * Attaches to a browser tab over the hub's WebSocket bridge to
 * BrowserService.AttachTab, carrying binary protobuf messages.
 */
export function attachBrowserTab(nodeId: string, tabName: string, sink: BrowserSink): BrowserSocket {
  const url = new URL(`/nodes/${nodeId}/trizano.node.v1.BrowserService/AttachTab`, window.location.href);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";

  let ws: WebSocket | undefined;
  let opened = false;
  let closed = false;
  let backoff = MIN_BACKOFF_MS;
  let retry: ReturnType<typeof setTimeout> | undefined;

  const send = (kind: AttachTabRequest["kind"]) => {
    if (ws?.readyState !== WebSocket.OPEN) return;
    ws.send(toBinary(AttachTabRequestSchema, create(AttachTabRequestSchema, { kind })));
  };

  const open = () => {
    sink.status({ kind: opened ? "reconnecting" : "connecting" });
    const socket = new WebSocket(url);
    ws = socket;
    socket.binaryType = "arraybuffer";
    socket.onopen = () => {
      socket.send(toBinary(AttachTabRequestSchema, create(AttachTabRequestSchema, { kind: { case: "startTab", value: tabName } })));
      opened = true;
    };
    socket.onmessage = (e: MessageEvent<ArrayBuffer>) => {
      if (closed) return;
      const res = fromBinary(AttachTabResponseSchema, new Uint8Array(e.data));
      switch (res.kind.case) {
        case "state":
          backoff = MIN_BACKOFF_MS;
          sink.status({ kind: "attached" });
          sink.state(res.kind.value);
          return;
        case "frame":
          backoff = MIN_BACKOFF_MS;
          sink.status({ kind: "attached" });
          sink.frame(res.kind.value);
          return;
        case "hit":
          sink.hit(res.kind.value);
          return;
        case "openUrl":
          sink.openUrl(res.kind.value);
          return;
        case "notice":
          sink.notice(res.kind.value);
          return;
      }
    };
    socket.onclose = (e) => {
      if (closed) return;
      if (closedForGood(e.code)) {
        closed = true;
        sink.status({ kind: "closed", reason: e.reason || tr("The browser tab connection ended") });
        return;
      }
      sink.status({ kind: "reconnecting" });
      retry = setTimeout(open, backoff);
      backoff = Math.min(backoff * 2, MAX_BACKOFF_MS);
    };
  };

  open();

  return {
    setViewport: (vp) => send({ case: "viewport", value: create(BrowserViewportSchema, vp) }),
    nav: (action) => send({ case: "nav", value: create(BrowserNavActionSchema, action) }),
    mouse: (input) => send({ case: "mouse", value: create(BrowserMouseInputSchema, input) }),
    key: (input) => send({ case: "key", value: create(BrowserKeyInputSchema, input) }),
    insertText: (text) => send({ case: "insertText", value: text }),
    hitTest: (x, y) => send({ case: "hitTest", value: create(BrowserRectSchema, { x, y }) }),
    frameAck: (seq) => send({ case: "frameAck", value: seq }),
    close: () => {
      closed = true;
      clearTimeout(retry);
      ws?.close();
    },
  };
}
