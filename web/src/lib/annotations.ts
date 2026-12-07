import { tr } from "~/lib/i18n";
export interface AnnotationLocation {
  path: string;
  /** 1-based, both included. */
  startLine: number;
  endLine: number;
}

export interface TextAnnotation {
  id: string;
  itemId: string;
  quote: string;
  note: string;
  location?: AnnotationLocation;
}

/** Formats a file location as "path:Lstart-Lend" (or "path:Lline" for a single line). */
export function formatAnnotationLocation(loc: AnnotationLocation): string {
  return loc.startLine === loc.endLine ? `${loc.path}:L${loc.startLine}` : `${loc.path}:L${loc.startLine}-L${loc.endLine}`;
}

function codeFence(text: string): string {
  let max = 2;
  for (const m of text.matchAll(/`{3,}/g)) max = Math.max(max, m[0].length);
  return "`".repeat(max + 1);
}

/** Short single-line excerpt for numbered annotation chips. */
export function annotationExcerpt(quote: string, maxChars = 42): string {
  const flat = quote.replace(/\s+/g, " ").trim();
  if (flat.length <= maxChars) return flat;
  return `${flat.slice(0, maxChars - 1)}…`;
}

/**
 * Formats attached quotes/annotations cleanly ahead of the user's message so
 * agents see exact excerpts and per-quote instructions.
 */
export function formatAnnotationsForPrompt(annotations: TextAnnotation[], userText: string): string {
  const trimmed = userText.trim();
  if (annotations.length === 0) return trimmed;
  const blocks = annotations.map((a, idx) => {
    const header = annotations.length > 1 ? tr("[Reference #{0}]", idx + 1) : tr("[Reference]");
    const note = a.note.trim();
    if (a.location) {
      const loc = formatAnnotationLocation(a.location);
      const code = a.quote.replace(/\n$/, "");
      const fence = codeFence(code);
      const block = `${header} ${loc}\n${fence}\n${code}\n${fence}`;
      return note ? tr("{0}\nAnnotation: {1}", block, note) : block;
    }
    const quoted = a.quote
      .trim()
      .split("\n")
      .map((line) => `> ${line}`)
      .join("\n");
    return note ? tr("{0}\n{1}\nAnnotation: {2}", header, quoted, note) : `${header}\n${quoted}`;
  });
  const body = blocks.join("\n\n");
  return trimmed ? `${body}\n\n${trimmed}` : body;
}
