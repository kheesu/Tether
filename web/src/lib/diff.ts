// Git patches as files, hunks and lines, for the diff pane and the timeline.

import { FileChangeKind, ToolStatus, type FileChange, type Item } from "@tether/proto/node/v1/item";
import type { GetReviewFileResponse, ReviewFile } from "@tether/proto/node/v1/review";

import { changesOf } from "~/lib/workLog";

export interface DiffLine {
  kind: "add" | "del" | "ctx";
  old?: number;
  new?: number;
  text: string;
  /** The patch marked the line "\ No newline at end of file". */
  noNewline?: true;
}
export interface DiffHunk {
  header: string;
  lines: DiffLine[];
  /** The hunk as the patch wrote it, with its "\ No newline at end of file" lines. */
  raw: string;
}
export interface DiffFile {
  path: string;
  fromPath?: string;
  change: "modified" | "added" | "deleted" | "renamed";
  /** The lines before the file's first hunk as the patch wrote them: names, modes, renames. */
  header: string;
  binary: boolean;
  truncated?: true;
  hunks: DiffHunk[];
  adds: number;
  dels: number;
}

/**
 * Splits a patch into files. Takes git's "diff --git" sections, combined
 * "diff --cc" ones (merges), and bare "--- / +++" sections as agents write
 * them. A hunk's lines are counted off its header, so a deleted line that
 * reads "-- x" is never taken for a file header.
 */
export function parsePatch(patch: string): DiffFile[] {
  const files: DiffFile[] = [];
  let file: DiffFile | undefined;
  let hunk: DiffHunk | undefined;
  // A combined diff has one sign column per parent and no usable counts.
  let combined = false;
  let oldLine = 0;
  let newLine = 0;
  let oldLeft = 0;
  let newLeft = 0;

  const start = (path: string, isCombined = false) => {
    file = { path, change: "modified", header: "", binary: false, hunks: [], adds: 0, dels: 0 };
    files.push(file);
    hunk = undefined;
    combined = isCombined;
  };
  const inHunk = (line: string) => (combined ? /^[ +-]{2}/.test(line) : oldLeft > 0 || newLeft > 0);

  for (const line of patch.split("\n")) {
    // "\ No newline at end of file" belongs to the line before it, which may be the hunk's last.
    if (hunk && (inHunk(line) || line.startsWith("\\"))) {
      hunk.raw += `${line}\n`;
      if (line.startsWith("\\")) {
        const last = hunk.lines.at(-1);
        if (last) last.noNewline = true;
        continue;
      }
      const width = combined ? 2 : 1;
      const signs = line.slice(0, width);
      const text = line.slice(width);
      if (signs.includes("+")) {
        hunk.lines.push({ kind: "add", new: newLine++, text });
        newLeft--;
        file!.adds++;
      } else if (signs.includes("-")) {
        hunk.lines.push({ kind: "del", old: oldLine++, text });
        oldLeft--;
        file!.dels++;
      } else {
        hunk.lines.push({ kind: "ctx", old: oldLine++, new: newLine++, text });
        oldLeft--;
        newLeft--;
      }
      continue;
    }
    if (line.startsWith("diff --git ")) {
      start(gitHeaderPath(line.slice("diff --git ".length)));
    } else if (line.startsWith("diff --cc ") || line.startsWith("diff --combined ")) {
      start(unquote(line.slice(line.indexOf(" ", 5) + 1)), true);
    } else if (line.startsWith("--- ") && (!file || file.hunks.length > 0)) {
      // A bare section: no "diff --git" line opened it.
      start(stripPrefix(unquote(trimTab(line.slice(4)))));
      if (line === "--- /dev/null") file!.change = "added";
    } else if (!file) {
      continue;
    } else if (line.startsWith("@@")) {
      // A header without both spans opens no hunk: its lines are not counted off it.
      const spans = hunkSpans(line);
      if (!spans) {
        hunk = undefined;
        continue;
      }
      const [from, to] = spans;
      [oldLine, oldLeft, newLine, newLeft] = [from.start, from.count, to.start, to.count];
      hunk = { header: line, lines: [], raw: `${line}\n` };
      file.hunks.push(hunk);
    } else if (line.startsWith("new file mode")) {
      file.change = "added";
    } else if (line.startsWith("deleted file mode")) {
      file.change = "deleted";
    } else if (line.startsWith("rename from ")) {
      file.change = "renamed";
      file.fromPath = unquote(line.slice("rename from ".length));
    } else if (line.startsWith("rename to ")) {
      file.path = unquote(line.slice("rename to ".length));
    } else if (line.startsWith("Binary files ") || line === "GIT binary patch") {
      file.binary = true;
    } else if (line === "--- /dev/null") {
      file.change = "added";
    } else if (line === "+++ /dev/null") {
      file.change = "deleted";
    } else if (line.startsWith("+++ ") && file.change !== "renamed") {
      file.path = stripPrefix(unquote(trimTab(line.slice(4))));
    }
    if (line && file!.hunks.length === 0) file!.header += `${line}\n`;
  }
  return files;
}

/** A git patch's sections, one per file: "diff --git", or "diff --cc" and "diff --combined" of a merge. */
export function patchSections(patch: string): string[] {
  return patch.split(/^(?=diff --(?:git|cc|combined) )/m).filter(Boolean);
}

type Span = { start: number; count: number };

/** "@@ -12,3 +12,4 @@ f()" → its old and new spans; undefined when either is missing or not numbers. */
function hunkSpans(header: string): [Span, Span] | undefined {
  const spans = /^@+ (.*?) @+/.exec(header)?.[1]?.split(" ") ?? [];
  const from = range(spans.find((s) => s.startsWith("-")));
  const to = range(spans.findLast((s) => s.startsWith("+")));
  return from && to ? [from, to] : undefined;
}

/** "-12,3" → line 12, 3 lines; a missing count means one line. */
function range(span: string | undefined): Span | undefined {
  const m = span && /^[-+](\d+)(?:,(\d+))?$/.exec(span);
  return m ? { start: Number(m[1]), count: m[2] === undefined ? 1 : Number(m[2]) } : undefined;
}

/** "a/x b/x": both halves name the same path unless renamed, and then "rename to" names it. */
function gitHeaderPath(rest: string): string {
  if (rest.startsWith('"')) return stripPrefix(unquote(rest.slice(0, rest.indexOf('" ') + 1)));
  return rest.slice(2, 2 + (rest.length - 5) / 2);
}

/** git appends a tab to ---/+++ names holding a space. */
function trimTab(s: string): string {
  return s.endsWith("\t") ? s.slice(0, -1) : s;
}

function stripPrefix(path: string): string {
  return path.startsWith("a/") || path.startsWith("b/") ? path.slice(2) : path;
}

const ESCAPES: Record<string, number> = { n: 10, t: 9, r: 13, a: 7, b: 8, f: 12, v: 11, '"': 34, "\\": 92 };

/** git C-quotes a name holding control characters, quotes or backslashes, other bytes as octal. */
function unquote(s: string): string {
  if (!s.startsWith('"')) return s;
  const bytes: number[] = [];
  for (let i = 1; i < s.length - 1; i++) {
    if (s[i] !== "\\") bytes.push(...new TextEncoder().encode(s[i]));
    else if (/[0-7]/.test(s[i + 1]!)) {
      bytes.push(parseInt(s.slice(i + 1, i + 4), 8));
      i += 3;
    } else bytes.push(ESCAPES[s[++i]!]!);
  }
  return new TextDecoder().decode(new Uint8Array(bytes));
}

/** Side-by-side rows: context on both sides, each run of deletions paired in order with the additions after it. */
export function splitRows(h: DiffHunk): { left?: DiffLine; right?: DiffLine }[] {
  const rows: { left?: DiffLine; right?: DiffLine }[] = [];
  let dels: DiffLine[] = [];
  let adds: DiffLine[] = [];
  const flush = () => {
    for (let i = 0; i < Math.max(dels.length, adds.length); i++) rows.push({ left: dels[i], right: adds[i] });
    dels = [];
    adds = [];
  };
  for (const line of h.lines) {
    if (line.kind === "ctx") {
      flush();
      rows.push({ left: line, right: line });
    } else if (line.kind === "del") {
      if (adds.length > 0) flush();
      dels.push(line);
    } else {
      adds.push(line);
    }
  }
  flush();
  return rows;
}

const SIGN = { add: "+", del: "-", ctx: " " } as const;
const NO_NEWLINE = "\n\\ No newline at end of file";

/**
 * One hunk of a file as a patch for `git apply --cached` (or `-R`): the file's
 * header and the hunk, both as git wrote them.
 */
export function hunkPatch(file: DiffFile, hunk: DiffHunk): string {
  return file.header + hunk.raw;
}

/**
 * The session's own changes as one patch, one section per path holding the
 * hunks of all its FileChanges in order. A path the session created counts
 * as added, one it deleted last as deleted.
 */
export function sessionPatch(items: Item[]): string {
  const byPath = new Map<string, { kinds: FileChangeKind[]; hunks: DiffHunk[] }>();
  for (const it of items) {
    // A failed or canceled edit changed nothing.
    if (it.body.case !== "tool" || it.body.value.status === ToolStatus.FAILED || it.body.value.status === ToolStatus.CANCELED) continue;
    for (const c of changesOf(it.body.value)) {
      const entry = byPath.get(c.path) ?? { kinds: [], hunks: [] };
      entry.kinds.push(c.kind);
      entry.hunks.push(...parsePatch(patchOf(c)).flatMap((f) => f.hunks));
      byPath.set(c.path, entry);
    }
  }
  return [...byPath]
    .map(([path, { kinds, hunks }]) => {
      const from = kinds[0] === FileChangeKind.ADD ? "/dev/null" : `a/${path}`;
      const to = kinds.at(-1) === FileChangeKind.DELETE ? "/dev/null" : `b/${path}`;
      const body = hunks
        .map((h) => [h.header, ...h.lines.map((l) => SIGN[l.kind] + l.text + (l.noNewline ? NO_NEWLINE : ""))].join("\n"))
        .join("\n");
      return `diff --git a/${path} b/${path}\n--- ${from}\n+++ ${to}\n${body}\n`;
    })
    .join("");
}

/**
 * A FileChange as a bare section. Some agents give hunks without file headers,
 * and an added file's content instead of a diff. Only how it starts tells
 * them apart: the content of a file may hold lines that read like headers.
 */
export function patchOf(c: FileChange): string {
  const diff = c.unifiedDiff;
  if (diff === "") return "";
  if (/^(---|diff) /.test(diff)) return diff;
  if (diff.startsWith("@@ ")) return `--- a/${c.path}\n+++ b/${c.path}\n${diff}`;
  const lines = diff.replace(/\n$/, "").split("\n");
  return `--- /dev/null\n+++ b/${c.path}\n@@ -0,0 +1,${lines.length} @@\n${lines.map((l) => `+${l}`).join("\n")}\n`;
}

/** The annotation a line of the diff pane adds names it "diff:<path as shown>:<line>". */
export function diffAnnotationId(path: string, line: number): string {
  return `diff:${path}:${line}`;
}

/** The path and line a diff pane annotation names; undefined for one of the timeline. */
export function diffAnnotationLine(id: string): { path: string; line: number } | undefined {
  const m = /^diff:(.+):(\d+)$/.exec(id);
  return m ? { path: m[1]!, line: Number(m[2]) } : undefined;
}

const CONTEXT_LINES = 3;
/** Edit distance cap for Myers diff; past this, the changed middle shows as one replace block. */
const MYERS_MAX_D = 1000;

function splitTextLines(text: string): { lines: string[]; noEol: boolean } {
  if (text === "") return { lines: [], noEol: false };
  const noEol = !text.endsWith("\n");
  return { lines: (noEol ? text : text.slice(0, -1)).split("\n"), noEol };
}

function myersOps(n: number, m: number, same: (i: number, j: number) => boolean): ("ctx" | "del" | "add")[] {
  const maxD = Math.min(n + m, MYERS_MAX_D);
  const off = maxD;
  const v = new Int32Array(2 * maxD + 1);
  const trace: Int32Array[] = [];

  for (let d = 0; d <= maxD; d++) {
    trace.push(v.slice(off - d, off + d + 1));
    for (let k = -d; k <= d; k += 2) {
      let x = k === -d || (k !== d && v[off + k - 1]! < v[off + k + 1]!) ? v[off + k + 1]! : v[off + k - 1]! + 1;
      let y = x - k;
      while (x < n && y < m && same(x, y)) {
        x++;
        y++;
      }
      v[off + k] = x;
      if (x === n && y === m) {
        const ops: ("ctx" | "del" | "add")[] = [];
        for (let step = d; step > 0; step--) {
          const snap = trace[step]!;
          const diag = x - y;
          const prevK = diag === -step || (diag !== step && snap[diag - 1 + step]! < snap[diag + 1 + step]!) ? diag + 1 : diag - 1;
          const prevX = snap[prevK + step]!;
          const prevY = prevX - prevK;
          while (x > prevX && y > prevY) {
            ops.push("ctx");
            x--;
            y--;
          }
          ops.push(x === prevX ? "add" : "del");
          x = prevX;
          y = prevY;
        }
        while (x > 0 && y > 0) {
          ops.push("ctx");
          x--;
          y--;
        }
        return ops.reverse();
      }
    }
  }
  return [...Array<"del">(n).fill("del"), ...Array<"add">(m).fill("add")];
}

function diffTextLines(baseText: string, text: string): DiffLine[] {
  const a = splitTextLines(baseText);
  const b = splitTextLines(text);
  const same = (i: number, j: number) =>
    a.lines[i] === b.lines[j] && (a.noEol && i === a.lines.length - 1) === (b.noEol && j === b.lines.length - 1);

  let prefix = 0;
  const minLen = Math.min(a.lines.length, b.lines.length);
  while (prefix < minLen && same(prefix, prefix)) prefix++;

  let suffix = 0;
  while (suffix < minLen - prefix && same(a.lines.length - 1 - suffix, b.lines.length - 1 - suffix)) suffix++;

  const aMid = a.lines.length - prefix - suffix;
  const bMid = b.lines.length - prefix - suffix;
  const midOps: ("ctx" | "del" | "add")[] =
    aMid === 0
      ? Array<"add">(bMid).fill("add")
      : bMid === 0
        ? Array<"del">(aMid).fill("del")
        : myersOps(aMid, bMid, (i, j) => same(prefix + i, prefix + j));

  const out: DiffLine[] = [];
  let ai = 0;
  let bi = 0;
  const push = (kind: "ctx" | "del" | "add") => {
    if (kind === "ctx") {
      const noNewline = (a.noEol && ai === a.lines.length - 1) || (b.noEol && bi === b.lines.length - 1);
      out.push({ kind: "ctx", old: ai + 1, new: bi + 1, text: a.lines[ai]!, ...(noNewline ? { noNewline: true } : {}) });
      ai++;
      bi++;
    } else if (kind === "del") {
      const noNewline = a.noEol && ai === a.lines.length - 1;
      out.push({ kind: "del", old: ai + 1, text: a.lines[ai]!, ...(noNewline ? { noNewline: true } : {}) });
      ai++;
    } else {
      const noNewline = b.noEol && bi === b.lines.length - 1;
      out.push({ kind: "add", new: bi + 1, text: b.lines[bi]!, ...(noNewline ? { noNewline: true } : {}) });
      bi++;
    }
  };
  for (let i = 0; i < prefix; i++) push("ctx");
  for (const op of midOps) push(op);
  for (let i = 0; i < suffix; i++) push("ctx");
  return out;
}

function groupHunks(all: DiffLine[]): DiffHunk[] {
  const ranges: [number, number][] = [];
  for (let i = 0; i < all.length; i++) {
    if (all[i]!.kind === "ctx") continue;
    const start = Math.max(0, i - CONTEXT_LINES);
    const end = Math.min(all.length - 1, i + CONTEXT_LINES);
    const last = ranges.at(-1);
    if (last && start <= last[1] + 1) last[1] = end;
    else ranges.push([start, end]);
  }
  return ranges.map(([start, end]) => {
    const lines = all.slice(start, end + 1);
    let oldCount = 0;
    let newCount = 0;
    let oldStart = 0;
    let newStart = 0;
    for (const l of lines) {
      if (l.old !== undefined) {
        if (oldCount === 0) oldStart = l.old;
        oldCount++;
      }
      if (l.new !== undefined) {
        if (newCount === 0) newStart = l.new;
        newCount++;
      }
    }
    const header = `@@ -${oldStart},${oldCount} +${newStart},${newCount} @@`;
    const raw = `${[header, ...lines.map((l) => SIGN[l.kind] + l.text + (l.noNewline ? NO_NEWLINE : ""))].join("\n")}\n`;
    return { header, lines, raw };
  });
}

function reviewChange(file: Pick<ReviewFile, "kind">, content: Pick<GetReviewFileResponse, "baseExists" | "exists">): DiffFile["change"] {
  if (!content.baseExists && content.exists) return "added";
  if (content.baseExists && !content.exists) return "deleted";
  if (file.kind === FileChangeKind.ADD) return "added";
  if (file.kind === FileChangeKind.DELETE) return "deleted";
  return "modified";
}

/** Converts a review file's baseline and current texts into a DiffFile for DiffPane. */
export function reviewDiffFile(
  file: Pick<ReviewFile, "path" | "kind" | "added" | "removed" | "binary">,
  content: Pick<GetReviewFileResponse, "baseText" | "baseExists" | "text" | "exists" | "binary" | "truncated">,
): DiffFile {
  const change = reviewChange(file, content);
  if (file.binary || content.binary) {
    return { path: file.path, change, header: "", binary: true, hunks: [], adds: 0, dels: 0 };
  }
  if (content.truncated) {
    return { path: file.path, change, header: "", binary: false, truncated: true, hunks: [], adds: file.added, dels: file.removed };
  }
  const all = diffTextLines(content.baseExists ? content.baseText : "", content.exists ? content.text : "");
  const hunks = groupHunks(all);
  let adds = 0;
  let dels = 0;
  for (const l of all) {
    if (l.kind === "add") adds++;
    else if (l.kind === "del") dels++;
  }
  return { path: file.path, change, header: "", binary: false, hunks, adds, dels };
}
