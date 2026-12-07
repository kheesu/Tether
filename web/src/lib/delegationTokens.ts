export interface DelegateToken {
  kind: "delegate";
  raw: string;
  start: number;
  end: number;
  label: string;
  nodeId: string;
  agentId: string;
  workspace?: string;
}

export interface SessionToken {
  kind: "session";
  raw: string;
  start: number;
  end: number;
  label: string;
  nodeId: string;
  sessionName: string;
}

export type DelegationToken = DelegateToken | SessionToken;

export type TextSegment = { kind: "text"; text: string } | DelegationToken;

const TOKEN_RE =
  /\[#([^\]]+)\]\(tether-delegate:\/\/([^/\s)]+)\/([^?\s)]+)(?:\?ws=([^\s)]+))?\)|\[@([^\]]+)\]\(tether-session:\/\/([^/\s)]+)\/(sessions\/[^\s)]+)\)/g;

/** Splits text into plain text spans and structured delegation / session-reference tokens. */
export function parseDelegationSegments(text: string): TextSegment[] {
  const segments: TextSegment[] = [];
  let cursor = 0;
  for (const m of text.matchAll(TOKEN_RE)) {
    const start = m.index!;
    const raw = m[0];
    const end = start + raw.length;
    if (start > cursor) {
      segments.push({ kind: "text", text: text.slice(cursor, start) });
    }
    if (m[1] !== undefined) {
      segments.push({
        kind: "delegate",
        raw,
        start,
        end,
        label: m[1],
        nodeId: m[2]!,
        agentId: m[3]!,
        ...(m[4] ? { workspace: m[4] } : {}),
      });
    } else {
      segments.push({
        kind: "session",
        raw,
        start,
        end,
        label: m[5]!,
        nodeId: m[6]!,
        sessionName: m[7]!,
      });
    }
    cursor = end;
  }
  if (cursor < text.length) {
    segments.push({ kind: "text", text: text.slice(cursor) });
  }
  return segments;
}

/** Extracts only the structured delegation / session-reference tokens from draft text. */
export function extractDelegationTokens(text: string): DelegationToken[] {
  return parseDelegationSegments(text).filter((s): s is DelegationToken => s.kind !== "text");
}

/** Removes a specific token occurrence (plus one trailing space if present) from text. */
export function removeDelegationToken(text: string, token: Pick<DelegationToken, "start" | "end">): string {
  let end = token.end;
  if (text[end] === " ") end++;
  const before = text.slice(0, token.start);
  const after = text.slice(end);
  return `${before}${after}`;
}
