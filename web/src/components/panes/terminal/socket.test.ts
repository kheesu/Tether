import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { AttachTerminalRequestSchema, AttachTerminalResponseSchema, TerminalSizeSchema } from "@tether/proto/node/v1/terminal";

import { attachTerminal, closedForGood, type TerminalSink, type TerminalStatus } from "./socket";

/** A WebSocket the test opens, answers and closes. */
class FakeSocket {
  static OPEN = 1;
  static all: FakeSocket[] = [];
  readyState = 0;
  binaryType = "";
  sent: string[] = [];
  onopen?: () => void;
  onmessage?: (e: { data: ArrayBuffer }) => void;
  onclose?: (e: { code: number; reason: string }) => void;
  constructor() {
    FakeSocket.all.push(this);
  }
  send(data: Uint8Array) {
    const req = fromBinary(AttachTerminalRequestSchema, data);
    this.sent.push(req.kind.case === "input" ? `input:${new TextDecoder().decode(req.kind.value)}` : req.kind.case!);
  }
  close() {}
  open() {
    this.readyState = 1;
    this.onopen!();
  }
  answer(kind: Parameters<typeof create<typeof AttachTerminalResponseSchema>>[1]) {
    const bytes = toBinary(AttachTerminalResponseSchema, create(AttachTerminalResponseSchema, kind));
    this.onmessage!({ data: bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer });
  }
  drop(code: number, reason = "") {
    this.readyState = 3;
    this.onclose!({ code, reason });
  }
}

let statuses: TerminalStatus["kind"][];
let shown: string[];
const sink = (): TerminalSink => ({
  size: () => create(TerminalSizeSchema, { cols: 80, rows: 24 }),
  snapshot: () => shown.push("snapshot"),
  output: (data) => shown.push(new TextDecoder().decode(data)),
  exited: () => shown.push("exited"),
  status: (s) => statuses.push(s.kind),
});
const text = (s: string) => new TextEncoder().encode(s);
const latest = () => FakeSocket.all.at(-1)!;

beforeEach(() => {
  FakeSocket.all = [];
  statuses = [];
  shown = [];
  vi.useFakeTimers();
  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal("window", { location: { href: "http://localhost:5733/s/n1/s1" } });
});

describe("attachTerminal", () => {
  it("connects once the screen is ready, and sends what was typed before right after the start", async () => {
    let ready!: () => void;
    const socket = attachTerminal("n1", "terminals/t1", sink(), new Promise<void>((r) => (ready = r)));
    socket.input(text("npm test\r"));
    expect(FakeSocket.all).toHaveLength(0);

    ready();
    await vi.waitFor(() => expect(FakeSocket.all).toHaveLength(1));
    socket.input(text("ls\r"));
    latest().open();
    socket.input(text("pwd\r"));
    expect(latest().sent).toEqual(["start", "input:npm test\r", "input:ls\r", "input:pwd\r"]);
  });

  it("reattaches after a drop, keeping input for the new connection", async () => {
    const socket = attachTerminal("n1", "terminals/t1", sink(), Promise.resolve());
    await vi.waitFor(() => expect(FakeSocket.all).toHaveLength(1));
    latest().open();
    latest().answer({ kind: { case: "snapshot", value: text("") } });
    latest().drop(1006);
    socket.input(text("echo hi\r"));
    vi.advanceTimersByTime(500);
    expect(FakeSocket.all).toHaveLength(2);
    latest().open();
    expect(latest().sent).toEqual(["start", "input:echo hi\r"]);
    expect(statuses).toEqual(["connecting", "attached", "reconnecting", "reconnecting"]);
  });

  it("stops when the hub closes it for good, and says why", async () => {
    const reasons: string[] = [];
    attachTerminal("n1", "terminals/gone", { ...sink(), status: (s) => s.kind === "closed" && reasons.push(s.reason) }, Promise.resolve());
    await vi.waitFor(() => expect(FakeSocket.all).toHaveLength(1));
    latest().open();
    latest().drop(4404, "terminals/gone not found");
    vi.advanceTimersByTime(10_000);
    expect(FakeSocket.all).toHaveLength(1);
    expect(reasons).toEqual(["terminals/gone not found"]);
  });

  it("neither reconnects nor writes once closed", async () => {
    const socket = attachTerminal("n1", "terminals/t1", sink(), Promise.resolve());
    await vi.waitFor(() => expect(FakeSocket.all).toHaveLength(1));
    latest().open();
    latest().drop(1006);
    socket.close();
    vi.advanceTimersByTime(10_000);
    expect(FakeSocket.all).toHaveLength(1);
    latest().answer({ kind: { case: "output", value: text("late") } });
    expect(shown).toEqual([]);
  });

  it("tells permanent closes from passing ones", () => {
    expect(closedForGood(1000)).toBe(true);
    expect(closedForGood(4404)).toBe(true);
    expect(closedForGood(4401)).toBe(true);
    expect(closedForGood(1006)).toBe(false);
    expect(closedForGood(1011)).toBe(false);
  });
});
