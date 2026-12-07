import { create, fromBinary, toBinary } from "@bufbuild/protobuf";

import {
  AttachTerminalRequestSchema,
  AttachTerminalResponseSchema,
  AttachTerminalStartSchema,
  type AttachTerminalRequest,
  type TerminalSize,
} from "@trizano/proto/node/v1/terminal";
import { tr } from "~/lib/i18n";

const MIN_BACKOFF_MS = 500;
const MAX_BACKOFF_MS = 8_000;
/** Close codes the hub gives a request that fails the same way each time (4400 + the HTTP status), and 1000 when the stream ended. */
const NORMAL_CLOSURE = 1000;
const PERMANENT_MIN = 4400;
const PERMANENT_MAX = 4499;

/** How the connection to the terminal stands: attached, trying to (again), or given up on with why. */
export type TerminalStatus = { kind: "connecting" } | { kind: "attached" } | { kind: "reconnecting" } | { kind: "closed"; reason: string };

export interface TerminalSink {
  /** The size of the screen, sent when (re)attaching. */
  size(): TerminalSize;
  /** Replaces the screen with the terminal's recent output. */
  snapshot(data: Uint8Array): void;
  output(data: Uint8Array): void;
  exited(code: number): void;
  status(status: TerminalStatus): void;
}

export interface TerminalSocket {
  input(data: Uint8Array): void;
  resize(size: TerminalSize): void;
  close(): void;
}

/** Whether the hub closed the socket for good: the stream ended, or the request will fail again (no such terminal, refused). */
export function closedForGood(code: number): boolean {
  return code === NORMAL_CLOSURE || (code >= PERMANENT_MIN && code <= PERMANENT_MAX);
}

/**
 * Attaches to a terminal over the WebSocket the hub bridges to the node's
 * AttachTerminal stream once ready settles (the screen has its size), and
 * reattaches after the connection drops, until the shell exits, the hub
 * closes it for good or close is called. Each reattach starts from a
 * snapshot. Input typed or sent while detached waits and goes right after
 * the start; a resize meanwhile is carried by the start itself. A device
 * signed out is unmounted by the app, which closes the socket.
 */
export function attachTerminal(nodeId: string, name: string, sink: TerminalSink, ready: Promise<unknown>): TerminalSocket {
  const url = new URL(`/nodes/${nodeId}/trizano.node.v1.TerminalService/AttachTerminal`, window.location.href);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  let ws: WebSocket | undefined;
  let opened = false;
  let closed = false;
  let exited = false;
  let backoff = MIN_BACKOFF_MS;
  let retry: ReturnType<typeof setTimeout> | undefined;
  const waiting: Uint8Array[] = [];

  const frame = (kind: AttachTerminalRequest["kind"]) => toBinary(AttachTerminalRequestSchema, create(AttachTerminalRequestSchema, { kind }));

  const open = () => {
    sink.status({ kind: opened ? "reconnecting" : "connecting" });
    const socket = new WebSocket(url);
    ws = socket;
    socket.binaryType = "arraybuffer";
    socket.onopen = () => {
      socket.send(frame({ case: "start", value: create(AttachTerminalStartSchema, { name, size: sink.size() }) }));
      for (const data of waiting.splice(0)) socket.send(frame({ case: "input", value: data }));
      opened = true;
    };
    socket.onmessage = (e: MessageEvent<ArrayBuffer>) => {
      if (closed) return;
      const res = fromBinary(AttachTerminalResponseSchema, new Uint8Array(e.data));
      switch (res.kind.case) {
        case "snapshot":
          backoff = MIN_BACKOFF_MS;
          sink.status({ kind: "attached" });
          sink.snapshot(res.kind.value);
          return;
        case "output":
          sink.output(res.kind.value);
          return;
        case "exited":
          exited = true;
          sink.exited(res.kind.value.exitCode);
          return;
      }
    };
    socket.onclose = (e) => {
      if (closed || exited) return;
      if (closedForGood(e.code)) {
        closed = true;
        sink.status({ kind: "closed", reason: e.reason || tr("Terminal connection ended") });
        return;
      }
      sink.status({ kind: "reconnecting" });
      retry = setTimeout(open, backoff);
      backoff = Math.min(backoff * 2, MAX_BACKOFF_MS);
    };
  };
  void ready.then(() => !closed && open());

  return {
    input: (data) => {
      // Open means started: the start and what waited go out in the open event, before anything typed after.
      if (ws?.readyState === WebSocket.OPEN) ws.send(frame({ case: "input", value: data }));
      else waiting.push(data);
    },
    resize: (size) => {
      if (ws?.readyState === WebSocket.OPEN) ws.send(frame({ case: "resize", value: size }));
    },
    close: () => {
      closed = true;
      clearTimeout(retry);
      ws?.close();
    },
  };
}
