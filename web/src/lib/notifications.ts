// What a session's change tells the person, and how it reaches them. The rules
// follow t3code (MIT License, see web/LICENSE-t3code):
// apps/web/src/components/ThreadNotificationCoordinator.tsx and threadNotifications.ts.

import { PromptKind, PromptState, type Item } from "@trizano/proto/node/v1/item";
import { SessionState, type Session } from "@trizano/proto/node/v1/session";

import type { DeviceSettings } from "~/lib/settings";
import { tr } from "~/lib/i18n";

export type NoticeKind = "input" | "completed" | "failed";

/** Whether a session was delegated by a parent agent rather than started directly by the user. */
export function isDelegatedSession(session: Session): boolean {
  return Boolean(session.parent?.session);
}

/** Whether a delegated session has a live, non-archived, non-failed parent session managing it. */
export function hasActiveParent(
  nodeId: string,
  session: Session,
  nodes: Record<string, { sessions: Record<string, Session> }>,
): boolean {
  if (!isDelegatedSession(session)) return false;
  const parentNodeId = session.parent!.nodeId || nodeId;
  const parent = nodes[parentNodeId]?.sessions[session.parent!.session];
  return Boolean(parent && !parent.archiveTime && parent.state !== SessionState.FAILED);
}

/**
 * Counts sessions waiting for the user's own decision, excluding archived
 * sessions and delegated children whose parent session is still active.
 */
export function countWaitingSessions(nodes: Record<string, { sessions: Record<string, Session> }>): number {
  let n = 0;
  for (const [nodeId, data] of Object.entries(nodes)) {
    for (const session of Object.values(data.sessions)) {
      if (session.attention && !session.archiveTime && !hasActiveParent(nodeId, session, nodes)) {
        n += 1;
      }
    }
  }
  return n;
}

/**
 * The notice a session's change from prev to next is worth; archived sessions
 * say nothing, and delegated children waiting for parent approval stay quiet.
 */
export function noticeOf(prev: Session | undefined, next: Session): NoticeKind | null {
  if (!prev || next.archiveTime) return null;
  if (next.attention && !prev.attention && !isDelegatedSession(next)) return "input";
  if (next.state === SessionState.FAILED && prev.state !== SessionState.FAILED) return "failed";
  if (prev.state === SessionState.RUNNING && next.state === SessionState.IDLE) return "completed";
  return null;
}

/** The notice's headline; tells questions, plans and tool approvals apart once the timeline is loaded. */
export function noticeText(kind: NoticeKind, session: Session, items: Item[] | undefined): string {
  if (kind === "completed") return tr("{0} finished", session.title);
  if (kind === "failed") return tr("{0} failed", session.title);
  const prompt = pendingPromptOf(items);
  if (prompt?.kind === PromptKind.QUESTION) return tr("{0} has a question for you", session.title);
  if (prompt?.kind === PromptKind.PLAN) return tr("{0} proposed a plan and is waiting for you", session.title);
  return tr("{0} needs permission", session.title);
}

/** Detail line for a notification: includes the pending prompt title or failure message when present. */
export function noticeBody(kind: NoticeKind, session: Session, items: Item[] | undefined, location: string): string {
  if (kind === "failed") return session.error || location;
  if (kind === "input") {
    const prompt = pendingPromptOf(items);
    const detail =
      prompt?.kind === PromptKind.QUESTION
        ? prompt.questions[0]?.question || prompt.title
        : prompt?.title;
    if (detail) return `${detail} · ${location}`;
  }
  return location;
}

function pendingPromptOf(items: Item[] | undefined) {
  const body = items?.findLast((it) => it.body.case === "prompt" && it.body.value.state === PromptState.PENDING)?.body;
  return body?.case === "prompt" ? body.value : undefined;
}

export function supportsSystemNotifications(desktop: boolean): boolean {
  return desktop || (typeof window !== "undefined" && window.isSecureContext && "Notification" in window);
}

export function webNotificationPermission(): NotificationPermission {
  if (typeof window === "undefined" || !window.isSecureContext || typeof Notification === "undefined") return "denied";
  return Notification.permission;
}

export interface DeliveryContext {
  /** The page is shown. */
  visible: boolean;
  /** The window has the keyboard. */
  focused: boolean;
  /** The session is the one the page shows. */
  onScreen: boolean;
  mode: DeviceSettings["notifications"];
  inApp: boolean;
  permission: NotificationPermission;
}

/**
 * Where a notice goes: a system notification while the window is hidden or
 * unfocused, a toast in a window in front that shows another session, a
 * sound unless the person is looking at the session.
 */
export function deliveryOf(_kind: NoticeKind, s: DeliveryContext): { system: boolean; sound: boolean; toast: boolean } {
  const front = s.visible && s.focused;
  return {
    system: !front && (s.mode === "system" || s.mode === "both") && s.permission === "granted",
    sound: !(front && s.onScreen) && (s.mode === "sound" || s.mode === "both"),
    toast: front && !s.onScreen && s.inApp,
  };
}

/** How long a stop here explains the turn ending: a stop the session never answered says nothing of later turns. */
export const INTERRUPT_TTL_MS = 15_000;

/** When this tab interrupted each session, by timelineKey: their turn ending is no news. */
const interrupted = new Map<string, number>();

/** The person stopped the session's turn here; its going idle soon after notifies nothing. */
export function markInterrupted(key: string) {
  const now = Date.now();
  for (const [k, at] of interrupted) if (now - at >= INTERRUPT_TTL_MS) interrupted.delete(k);
  interrupted.set(key, now);
}

/** Whether the session's turn ended because this tab stopped it lately; asks once per stop. */
export function takeInterrupted(key: string): boolean {
  const at = interrupted.get(key);
  interrupted.delete(key);
  return at !== undefined && Date.now() - at < INTERRUPT_TTL_MS;
}

/** Forgets the stops of a device signed out. */
export function resetInterrupted() {
  interrupted.clear();
}

let audio: AudioContext | undefined;

/** The page's audio context, made again once closed. */
function audioContext(): AudioContext | undefined {
  if (typeof AudioContext === "undefined") return undefined;
  if (!audio || audio.state === "closed") audio = new AudioContext();
  return audio;
}

/** Called from a gesture (or on desktop mount): browsers let a page play sound only after one. */
export function unlockSound() {
  void audioContext()
    ?.resume()
    .catch(() => {});
}

// Finished work rises 880 → 1320 Hz; a question or a failure knocks twice at 660 Hz.
const TONES: Record<NoticeKind, number[]> = { completed: [880, 1320], input: [660, 0, 660], failed: [660, 0, 660] };
const TONE_S = 0.12;

function scheduleTone(ctx: AudioContext, kind: NoticeKind) {
  TONES[kind].forEach((hz, i) => {
    if (hz === 0) return;
    const at = ctx.currentTime + i * TONE_S;
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.frequency.value = hz;
    gain.gain.setValueAtTime(0.12, at);
    gain.gain.exponentialRampToValueAtTime(0.001, at + TONE_S);
    osc.connect(gain).connect(ctx.destination);
    osc.start(at);
    osc.stop(at + TONE_S);
  });
}

export function playSound(kind: NoticeKind) {
  const ctx = audioContext();
  if (!ctx) return;
  if (ctx.state === "running") {
    scheduleTone(ctx, kind);
    return;
  }
  // Suspended until a gesture, or interrupted (Safari after sleep or a call): ask it to go on.
  void ctx
    .resume()
    .then(() => {
      if (ctx.state === "running") scheduleTone(ctx, kind);
    })
    .catch(() => {});
}
