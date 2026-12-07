import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ItemSchema, PromptKind, PromptState } from "@tether/proto/node/v1/item";
import { SessionSchema, SessionState } from "@tether/proto/node/v1/session";

import {
  countWaitingSessions,
  deliveryOf,
  hasActiveParent,
  isDelegatedSession,
  INTERRUPT_TTL_MS,
  markInterrupted,
  noticeBody,
  noticeOf,
  noticeText,
  resetInterrupted,
  supportsSystemNotifications,
  takeInterrupted,
  type DeliveryContext,
} from "./notifications";

import { DEFAULT_SETTINGS } from "./settings";

const session = (state: SessionState, more: MessageInitShape<typeof SessionSchema> = {}) => create(SessionSchema, { name: "sessions/s1", state, ...more });
const { IDLE, RUNNING, FAILED } = SessionState;

describe("noticeOf", () => {
  it("names each transition worth a notice", () => {
    expect(noticeOf(session(RUNNING), session(RUNNING, { attention: true }))).toBe("input");
    expect(noticeOf(session(RUNNING), session(IDLE))).toBe("completed");
    expect(noticeOf(session(RUNNING), session(FAILED, { error: "boom" }))).toBe("failed");
    expect(noticeOf(session(IDLE), session(FAILED))).toBe("failed");
  });

  it("says nothing about the rest", () => {
    expect(noticeOf(undefined, session(IDLE))).toBeNull();
    expect(noticeOf(session(IDLE), session(RUNNING))).toBeNull();
    expect(noticeOf(session(RUNNING, { attention: true }), session(RUNNING, { attention: true }))).toBeNull();
    expect(noticeOf(session(RUNNING, { attention: true }), session(RUNNING))).toBeNull();
    expect(noticeOf(session(FAILED), session(FAILED))).toBeNull();
    expect(noticeOf(session(FAILED), session(IDLE))).toBeNull();
    expect(noticeOf(session(IDLE), session(IDLE, { title: "renamed" }))).toBeNull();
  });

  it("keeps archived sessions quiet", () => {
    const archiveTime = timestampFromMs(1);
    expect(noticeOf(session(RUNNING, { archiveTime }), session(IDLE, { archiveTime }))).toBeNull();
  });

  it("suppresses input notices for delegated child sessions while keeping failure and completion notices", () => {
    const parent = { nodeId: "n1", session: "sessions/p1", hopCount: 0 };
    expect(isDelegatedSession(session(RUNNING))).toBe(false);
    expect(isDelegatedSession(session(RUNNING, { parent: { nodeId: "n1", session: "", hopCount: 0 } }))).toBe(false);
    expect(isDelegatedSession(session(RUNNING, { parent }))).toBe(true);

    // Delegated child waiting for parent approval produces no notice (no toast, system alert, or sound).
    expect(noticeOf(session(RUNNING, { parent }), session(RUNNING, { parent, attention: true }))).toBeNull();
    // Child failure and completion still notify normally.
    expect(noticeOf(session(RUNNING, { parent }), session(FAILED, { parent, error: "boom" }))).toBe("failed");
    expect(noticeOf(session(RUNNING, { parent }), session(IDLE, { parent }))).toBe("completed");
    // Top-level session waiting for human decision still notifies.
    expect(noticeOf(session(RUNNING), session(RUNNING, { attention: true }))).toBe("input");
  });
});

describe("countWaitingSessions", () => {
  it("counts only top-level sessions and orphaned children without an active parent", () => {
    const archiveTime = timestampFromMs(1);
    const parentRunning = session(RUNNING, { name: "sessions/p-run" });
    const parentIdle = session(IDLE, { name: "sessions/p-idle" });
    const parentFailed = session(FAILED, { name: "sessions/p-fail" });
    const parentArchived = session(IDLE, { name: "sessions/p-arch", archiveTime });

    const topWaiting = session(RUNNING, { name: "sessions/top", attention: true });
    const archivedWaiting = session(RUNNING, { name: "sessions/arch", attention: true, archiveTime });
    const managedByRunning = session(RUNNING, {
      name: "sessions/c-run",
      attention: true,
      parent: { nodeId: "n1", session: "sessions/p-run", hopCount: 0 },
    });
    const managedByIdle = session(RUNNING, {
      name: "sessions/c-idle",
      attention: true,
      parent: { nodeId: "", session: "sessions/p-idle", hopCount: 0 },
    });
    const remoteManaged = session(RUNNING, {
      name: "sessions/c-remote",
      attention: true,
      parent: { nodeId: "n1", session: "sessions/p-run", hopCount: 1 },
    });
    const orphanMissing = session(RUNNING, {
      name: "sessions/c-missing",
      attention: true,
      parent: { nodeId: "n1", session: "sessions/gone", hopCount: 0 },
    });
    const orphanFailedParent = session(RUNNING, {
      name: "sessions/c-pfail",
      attention: true,
      parent: { nodeId: "n1", session: "sessions/p-fail", hopCount: 0 },
    });
    const orphanArchivedParent = session(RUNNING, {
      name: "sessions/c-parch",
      attention: true,
      parent: { nodeId: "n1", session: "sessions/p-arch", hopCount: 0 },
    });

    const nodes = {
      n1: {
        sessions: Object.fromEntries(
          [
            parentRunning,
            parentIdle,
            parentFailed,
            parentArchived,
            topWaiting,
            archivedWaiting,
            managedByRunning,
            managedByIdle,
            orphanMissing,
            orphanFailedParent,
            orphanArchivedParent,
          ].map((s) => [s.name, s]),
        ),
      },
      n2: {
        sessions: {
          [remoteManaged.name]: remoteManaged,
        },
      },
    };

    expect(hasActiveParent("n1", managedByRunning, nodes)).toBe(true);
    expect(hasActiveParent("n1", managedByIdle, nodes)).toBe(true);
    expect(hasActiveParent("n2", remoteManaged, nodes)).toBe(true);
    expect(hasActiveParent("n1", orphanMissing, nodes)).toBe(false);
    expect(hasActiveParent("n1", orphanFailedParent, nodes)).toBe(false);
    expect(hasActiveParent("n1", orphanArchivedParent, nodes)).toBe(false);

    // Counted: topWaiting + orphanMissing + orphanFailedParent + orphanArchivedParent = 4.
    expect(countWaitingSessions(nodes)).toBe(4);
  });
});

describe("noticeText", () => {
  const s = session(IDLE, { title: "修复登录" });
  const prompt = (kind: PromptKind, title = "", question = "") =>
    create(ItemSchema, {
      id: "p",
      body: {
        case: "prompt",
        value: {
          kind,
          state: PromptState.PENDING,
          title,
          ...(question ? { questions: [{ question }] } : {}),
        },
      },
    });

  it("tells questions, plans and tool approvals apart", () => {
    expect(noticeText("input", s, [prompt(PromptKind.QUESTION)])).toBe("修复登录 有问题要问你");
    expect(noticeText("input", s, [prompt(PromptKind.PLAN)])).toBe("修复登录 提出了计划，等你确认");
    expect(noticeText("input", s, [prompt(PromptKind.TOOL_APPROVAL)])).toBe("修复登录 需要权限确认");
    expect(noticeText("input", s, undefined)).toBe("修复登录 需要权限确认");
    expect(noticeText("completed", s, undefined)).toBe("修复登录 已完成");
    expect(noticeText("failed", s, undefined)).toBe("修复登录 失败了");
  });

  it("includes pending prompt details in the body when available", () => {
    expect(noticeBody("input", s, [prompt(PromptKind.TOOL_APPROVAL, "允许运行 git status？")], "mac / repo")).toBe(
      "允许运行 git status？ · mac / repo",
    );
    expect(noticeBody("input", s, [prompt(PromptKind.QUESTION, "提问", "选择认证方式？")], "mac / repo")).toBe(
      "选择认证方式？ · mac / repo",
    );
    expect(noticeBody("completed", s, undefined, "mac / repo")).toBe("mac / repo");
    expect(noticeBody("failed", session(FAILED, { error: "网络断开" }), undefined, "mac / repo")).toBe("网络断开");
  });

  it("always reports desktop notifications as supported", () => {
    expect(supportsSystemNotifications(true)).toBe(true);
    expect(DEFAULT_SETTINGS.notifications).toBe("both");
    expect(DEFAULT_SETTINGS.inAppNotifications).toBe(true);
  });
});

describe("deliveryOf", () => {
  const base: DeliveryContext = { visible: true, focused: true, onScreen: false, mode: "both", inApp: true, permission: "granted" };
  const at = (more: Partial<DeliveryContext>) => deliveryOf("completed", { ...base, ...more });

  it("toasts in a window in front showing another session", () => {
    expect(at({})).toEqual({ system: false, sound: true, toast: true });
    expect(at({ inApp: false })).toEqual({ system: false, sound: true, toast: false });
  });

  it("stays quiet about the session on screen", () => {
    expect(at({ onScreen: true })).toEqual({ system: false, sound: false, toast: false });
  });

  it("goes to the system while hidden or unfocused", () => {
    expect(at({ visible: false, onScreen: true })).toEqual({ system: true, sound: true, toast: false });
    expect(at({ focused: false })).toEqual({ system: true, sound: true, toast: false });
  });

  it("follows the mode and the permission", () => {
    expect(at({ focused: false, permission: "default" })).toEqual({ system: false, sound: true, toast: false });
    expect(at({ focused: false, permission: "denied", mode: "system" })).toEqual({ system: false, sound: false, toast: false });
    expect(at({ focused: false, mode: "system" })).toEqual({ system: true, sound: false, toast: false });
    expect(at({ focused: false, mode: "sound" })).toEqual({ system: false, sound: true, toast: false });
    expect(at({ mode: "off" })).toEqual({ system: false, sound: false, toast: true });
  });
});

describe("interrupted", () => {
  afterEach(() => vi.useRealTimers());

  it("answers once per stop", () => {
    markInterrupted("n/sessions/s1");
    expect(takeInterrupted("n/sessions/s1")).toBe(true);
    expect(takeInterrupted("n/sessions/s1")).toBe(false);
  });

  it("forgets a stop the session never answered, so a later turn still notifies", () => {
    vi.useFakeTimers();
    markInterrupted("n/sessions/s1");
    vi.advanceTimersByTime(INTERRUPT_TTL_MS);
    expect(takeInterrupted("n/sessions/s1")).toBe(false);
    markInterrupted("n/sessions/s1");
    vi.advanceTimersByTime(INTERRUPT_TTL_MS - 1);
    expect(takeInterrupted("n/sessions/s1")).toBe(true);
  });

  it("forgets every stop on sign-out", () => {
    markInterrupted("n/sessions/s1");
    resetInterrupted();
    expect(takeInterrupted("n/sessions/s1")).toBe(false);
  });
});

describe("sound", () => {
  class FakeAudio {
    static made: FakeAudio[] = [];
    state: string = "running";
    tones = 0;
    currentTime = 0;
    destination = {};
    constructor() {
      FakeAudio.made.push(this);
    }
    resume = vi.fn(async () => {
      this.state = "running";
    });
    createOscillator() {
      this.tones += 1;
      const node = { connect: () => node, start() {}, stop() {}, frequency: { value: 0 } };
      return node;
    }
    createGain() {
      const node = { connect: () => node, gain: { setValueAtTime() {}, exponentialRampToValueAtTime() {} } };
      return node;
    }
  }

  afterEach(() => vi.unstubAllGlobals());

  const fresh = async () => {
    FakeAudio.made = [];
    vi.stubGlobal("AudioContext", FakeAudio);
    vi.resetModules();
    return import("./notifications");
  };

  it("asks an interrupted context to go on, then plays", async () => {
    const { playSound } = await fresh();
    playSound("completed");
    const ctx = FakeAudio.made[0]!;
    expect(ctx.tones).toBe(2);
    ctx.state = "interrupted";
    playSound("input");
    await vi.waitFor(() => expect(ctx.tones).toBe(4));
    expect(ctx.resume).toHaveBeenCalledOnce();
  });

  it("makes a new context once the old one is closed", async () => {
    const { playSound, unlockSound } = await fresh();
    unlockSound();
    FakeAudio.made[0]!.state = "closed";
    playSound("failed");
    expect(FakeAudio.made).toHaveLength(2);
    expect(FakeAudio.made[1]!.tones).toBe(2);
  });
});
