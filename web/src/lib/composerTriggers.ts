// Which menu the composer offers at the caret: slash commands at the start
// of the message, files after an @ that starts a word.
// Follows t3code (MIT License, see web/LICENSE-t3code): apps/web/src/composer-logic.ts.

import type { SlashCommand } from "@tether/proto/node/v1/agent";

/** start is the trigger character's index; end is where its word ends, which may be past the caret. */
export type Trigger = { kind: "slash" | "mention" | "delegate"; query: string; start: number; end: number };

const CJK = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u;
// CJK punctuation and full-width forms (，。：（）＃ …) end a word as a space does.
const CJK_PUNCT = /[\u3000-\u303f\uff00-\uffef]/;

/**
 * Where the word at the caret ends. Chinese is written without spaces, so a
 * word that is not CJK by the caret stops where CJK text starts: typing #cl
 * into the middle of a sentence leaves the rest of the sentence alone.
 */
function wordEnd(text: string, caret: number): number {
  const cjkWord = caret > 0 && CJK.test(text[caret - 1]!);
  let end = caret;
  for (const ch of text.slice(caret)) {
    if (/\s/.test(ch) || CJK_PUNCT.test(ch) || (!cjkWord && CJK.test(ch))) break;
    end += ch.length;
  }
  return end;
}

export function detectTrigger(text: string, caret: number): Trigger | null {
  const before = text.slice(0, caret);
  const end = wordEnd(text, caret);
  if (/^\/\S*$/.test(before)) return { kind: "slash", query: before.slice(1), start: 0, end };
  const mention = /(^|\s)@(\S*)$/.exec(before);
  if (mention) return { kind: "mention", query: mention[2]!, start: caret - mention[2]!.length - 1, end };
  // # or full-width ＃ summons agents & sessions — works directly after CJK characters without a space,
  // while avoiding URL/identifier fragments like foo#bar or http://x#y, markdown headings (##), and the
  // delegation links already written ([#claude](tether-delegate://…)).
  const delegate = /(^|[^a-zA-Z0-9_/.:#＃[])[#＃]([^\s#＃[\]()]*)$/.exec(before);
  if (delegate) return { kind: "delegate", query: delegate[2]!, start: caret - delegate[2]!.length - 1, end };
  return null;
}

/** Puts insert in place of the trigger's word; a space already after it is not doubled. */
export function applyCompletion(text: string, t: Trigger, insert: string): { text: string; caret: number } {
  const rest = text.slice(t.end);
  const after = insert.endsWith(" ") && rest.startsWith(" ") ? rest.slice(1) : rest;
  return { text: text.slice(0, t.start) + insert + after, caret: t.start + insert.length };
}

/** Commands whose name or alias starts with the query first, then those containing it, each in the agent's order. */
export function rankCommands(commands: SlashCommand[], query: string): SlashCommand[] {
  const q = query.toLowerCase();
  const names = (c: SlashCommand) => [c.name, ...c.aliases].map((n) => n.toLowerCase());
  return [
    ...commands.filter((c) => names(c).some((n) => n.startsWith(q))),
    ...commands.filter((c) => !names(c).some((n) => n.startsWith(q)) && names(c).some((n) => n.includes(q))),
  ];
}

/** UTF-8 byte offsets, as the node reports matches, turned into indices of the path's characters ([...path]). */
export function charPositions(path: string, bytes: number[]): Set<number> {
  const wanted = new Set(bytes);
  const out = new Set<number>();
  const encoder = new TextEncoder();
  let byte = 0;
  [...path].forEach((char, i) => {
    if (wanted.has(byte)) out.add(i);
    byte += encoder.encode(char).length;
  });
  return out;
}
