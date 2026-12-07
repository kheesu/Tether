// What was written and not yet sent, per conversation: the composer's text,
// its attachments and the answers of a question the agent asks. A view that
// unmounts (another session opened, the split closed) finds them as left
// when it shows the conversation again. They live in memory for the page's
// life and in sessionStorage across a reload of this tab only, so another
// tab does not send them twice.

import { useSyncExternalStore } from "react";

import { isRecord, readJSON, removeItem, writeJSON } from "~/lib/safeStorage";
import type { UploadedAttachment } from "~/lib/uploads";

export interface DraftAttachment {
  key: string;
  name: string;
  mimeType: string;
  size: number;
  /** A local object URL shown until the upload is done; not kept across a reload. */
  previewUrl?: string;
  uploaded?: UploadedAttachment;
}

/** The answers of a prompt with several questions, while they are being written. */
export interface PromptDraft {
  item: string;
  /** The question shown. */
  index: number;
  /** Labels picked, per question. */
  chosen: string[][];
  /** Free answers of the questions not shown; the shown one's is the composer text. */
  own: string[];
  collapsed: boolean;
}

export interface Draft {
  text: string;
  attachments: DraftAttachment[];
  prompt?: PromptDraft;
}

const EMPTY: Draft = { text: "", attachments: [] };

const drafts = new Map<string, Draft>();
const listeners = new Set<() => void>();

const storageKey = (scope: string) => `tether:draft:${scope}`;

const isStrings = (v: unknown): v is string[] => Array.isArray(v) && v.every((x) => typeof x === "string");

function attachmentOf(raw: unknown): DraftAttachment[] {
  if (!isRecord(raw) || typeof raw.key !== "string" || !isRecord(raw.uploaded) || typeof raw.uploaded.id !== "string") return [];
  const uploaded = raw.uploaded as unknown as UploadedAttachment;
  return [{ key: raw.key, name: uploaded.name, mimeType: uploaded.mimeType, size: uploaded.size, uploaded }];
}

function promptOf(raw: unknown): PromptDraft | undefined {
  if (!isRecord(raw) || typeof raw.item !== "string" || typeof raw.index !== "number") return undefined;
  if (!Array.isArray(raw.chosen) || !raw.chosen.every(isStrings) || !isStrings(raw.own)) return undefined;
  return { item: raw.item, index: raw.index, chosen: raw.chosen, own: raw.own, collapsed: raw.collapsed === true };
}

/** A stored draft as this version reads it; uploads that had not finished are gone. */
export function draftShape(raw: unknown): Draft | undefined {
  if (!isRecord(raw) || typeof raw.text !== "string") return undefined;
  const attachments = Array.isArray(raw.attachments) ? raw.attachments.flatMap(attachmentOf) : [];
  const prompt = promptOf(raw.prompt);
  return { text: raw.text, attachments, ...(prompt ? { prompt } : {}) };
}

export function draftOf(scope: string): Draft {
  let draft = drafts.get(scope);
  if (!draft) {
    draft = readJSON(storageKey(scope), draftShape, "session") ?? EMPTY;
    drafts.set(scope, draft);
  }
  return draft;
}

function isEmpty(d: Draft): boolean {
  return d.text === "" && d.attachments.length === 0 && d.prompt === undefined;
}

export function updateDraft(scope: string, f: (d: Draft) => Draft) {
  const next = f(draftOf(scope));
  drafts.set(scope, next);
  if (isEmpty(next)) removeItem(storageKey(scope), "session");
  else
    writeJSON(
      storageKey(scope),
      { ...next, attachments: next.attachments.filter((a) => a.uploaded).map(({ previewUrl: _, ...a }) => a) },
      "session",
    );
  for (const l of listeners) l();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => void listeners.delete(listener);
}

export function useDraft(scope: string): Draft {
  const get = () => draftOf(scope);
  return useSyncExternalStore(subscribe, get, get);
}

/**
 * What stays in the composer once text went: nothing when it still holds
 * just that, what was typed after it while it was on its way, and all of it
 * when it was edited meanwhile, as then nothing tells what went.
 */
export function unsentText(now: string, sent: string): string {
  if (now === sent) return "";
  return now.startsWith(sent) ? now.slice(sent.length).replace(/^\s+/, "") : now;
}
