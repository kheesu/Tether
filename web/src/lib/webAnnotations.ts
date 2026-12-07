import type { UploadedAttachment } from "~/lib/uploads";
import { tr } from "~/lib/i18n";

export interface WebAnnotationRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface WebAnnotationElement {
  tag: string;
  text: string;
  selector: string;
  component: string;
  source: string;
}

export interface WebAnnotation {
  id: string;
  tabName: string;
  url: string;
  viewportWidth: number;
  viewportHeight: number;
  dpr: number;
  bounds: WebAnnotationRect;
  /** Set for point-click element annotations; omitted for region drag annotations. */
  element?: WebAnnotationElement;
  ancestorSelector: string;
  items: WebAnnotationElement[];
  comment: string;
  attachment?: UploadedAttachment;
  includeScreenshot: boolean;
}

function formatDpr(dpr: number): string {
  const rounded = Math.round((dpr > 0 ? dpr : 1) * 100) / 100;
  return `${rounded}x`;
}

function meaningfulAncestor(selector: string): string {
  const s = selector.trim();
  const lower = s.toLowerCase();
  if (lower === "body" || lower === "html") return "";
  return s;
}

/**
 * Formats pending web annotations into the structured prompt block sent to
 * agents, paired with any screenshots that remain enabled.
 */
export function formatWebAnnotationsForPrompt(
  annotations: WebAnnotation[],
  userText: string,
): { text: string; attachments: UploadedAttachment[] } {
  const trimmed = userText.trim();
  if (annotations.length === 0) {
    return { text: trimmed, attachments: [] };
  }

  const attachments: UploadedAttachment[] = [];
  const sections: string[] = [];
  let lastHeader = "";
  let currentEntries: string[] = [];

  const flushSection = () => {
    if (!lastHeader) return;
    sections.push(`${lastHeader}\n\n${currentEntries.join("\n\n")}`);
    currentEntries = [];
  };

  annotations.forEach((ann, idx) => {
    const header = tr("[Page annotation] {0} ({1}×{2}@{3})", ann.url, ann.viewportWidth, ann.viewportHeight, formatDpr(ann.dpr));
    if (header !== lastHeader) {
      flushSection();
      lastHeader = header;
    }

    let imgSuffix = "";
    if (ann.includeScreenshot && ann.attachment) {
      attachments.push(ann.attachment);
      imgSuffix = tr(" (see attached image #{0})", attachments.length);
    }

    const lines: string[] = [];
    if (ann.element) {
      const el = ann.element;
      const textPart = el.text ? ` "${el.text}"` : "";
      lines.push(`#${idx + 1} <${el.tag}>${textPart}${imgSuffix}`);
      if (el.source) {
        lines.push(tr("- Source: {0}{1}", el.source, el.component ? ` (${el.component})` : ""));
      } else if (el.component) {
        lines.push(tr("- Component: {0}", el.component));
      }
      if (el.selector) {
        lines.push(tr("- Selector: {0}", el.selector));
      }
    } else {
      const w = Math.round(ann.bounds.width);
      const h = Math.round(ann.bounds.height);
      lines.push(tr("#{0} [selected area {1}×{2}]{3}", idx + 1, w, h, imgSuffix));
      const itemSummary = ann.items
        .map((item) => (item.text ? `${item.tag} "${item.text}"` : item.tag))
        .join(tr(","));
      const ancestor = meaningfulAncestor(ann.ancestorSelector);
      if (ancestor && itemSummary) {
        lines.push(tr("- Matches: {0} ({1})", ancestor, itemSummary));
      } else if (ancestor) {
        lines.push(tr("- Matches: {0}", ancestor));
      } else if (itemSummary) {
        lines.push(tr("- Matches: {0}", itemSummary));
      }
    }

    const comment = ann.comment.trim();
    if (comment) {
      lines.push(tr("- Comment: {0}", comment));
    }
    currentEntries.push(lines.join("\n"));
  });
  flushSection();

  const body = sections.join("\n\n");
  return {
    text: trimmed ? `${body}\n\n${trimmed}` : body,
    attachments,
  };
}
