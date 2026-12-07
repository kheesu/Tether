// Safely plans inserting text into a terminal without ever executing it.

import { tr } from "~/lib/i18n";

export type TerminalInsertPlan =
  | { kind: "paste"; text: string }
  | { kind: "send"; text: string }
  | { kind: "refuse"; reason: string };

/**
 * Decides how to safely insert text into a terminal without ever executing it:
 * - When bracketed paste mode (DECSET 2004) is active, xterm.js paste wraps the
 *   payload so newlines stay editable.
 * - Otherwise, single-line text has any trailing newlines stripped and is sent
 *   verbatim without CR, while multi-line text is refused rather than risking
 *   line-by-line execution.
 */
export function planTerminalInsert(text: string, bracketedPasteMode: boolean): TerminalInsertPlan {
  if (bracketedPasteMode) return { kind: "paste", text };
  const stripped = text.replace(/[\r\n]+$/, "");
  if (/[\r\n]/.test(stripped)) {
    return { kind: "refuse", reason: tr("Bracketed paste is off in this terminal, so multi-line commands can't be inserted safely") };
  }
  return { kind: "send", text: stripped };
}
