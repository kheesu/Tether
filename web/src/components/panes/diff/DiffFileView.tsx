// One file of the diff pane: a sticky header, then its hunks unified or side
// by side, with optional per-file/per-hunk Git staging controls and per-line
// code review comments wired to AnnotationDock.

import {
  ChevronRightIcon,
  FileTextIcon,
  MessageSquarePlusIcon,
  MinusIcon,
  PlusIcon,
  RotateCcwIcon,
  SquareArrowOutUpRightIcon,
} from "lucide-react";
import { Fragment, useEffect, useMemo, useState, type ReactNode } from "react";

import { PaneButton } from "~/components/panes/PaneFrame";
import { DiffStat } from "~/components/session/timeline/DiffView";
import { Button } from "~/components/ui/button";
import { splitRows, type DiffFile, type DiffHunk, type DiffLine } from "~/lib/diff";
import { fileIcon, langOf } from "~/lib/fileIcon";
import { renderTokens, useHighlightedTokens, type HighlightToken } from "~/lib/highlight";
import { useSetting } from "~/lib/settings";
import { cn, isComposing } from "~/lib/utils";
import { hunkWordDiffs, overlayRanges, renderDiffSpans } from "~/lib/wordDiff";
import { tr, trx } from "~/lib/i18n";

/** Past this many changed lines a file is shown plain, and only once asked for. */
const HIGHLIGHT_MAX = 2000;
/** How tall a file's header and a one-line note are, to guess the height of a file not drawn yet. */
const HEADER_PX = 34;
const NOTE_PX = 32;

/** A file's change as a letter, its color and its name; the file tree marks its rows the same way. */
export const BADGE = {
  modified: ["M", "text-warning-foreground", tr("Modified")],
  added: ["A", "text-success-foreground", tr("Added")],
  deleted: ["D", "text-destructive-foreground", tr("Deleted")],
  renamed: ["R", "text-info-foreground", tr("Renamed")],
  untracked: ["U", "text-muted-foreground", tr("Untracked")],
} as const;

const NUMBER = "min-w-10 select-none pe-2 text-end text-muted-foreground/70 tabular-nums";
const LINE_BG = { add: "bg-diff-addition", del: "bg-diff-deletion", ctx: "" } as const;
const SIGN = { add: "+", del: "−", ctx: "" } as const;
const SIGN_COLOR = { add: "text-(--diff-addition-sign)", del: "text-(--diff-deletion-sign)", ctx: "" } as const;

export interface DiffFileProps {
  file: DiffFile;
  /** The path as shown: relative to the workspace when inside it. */
  shown: string;
  untracked: boolean;
  collapsed: boolean;
  split: boolean;
  /** The element the files scroll in. */
  scroller: HTMLElement | null;
  editorTitle: string;
  onToggle(): void;
  /** Absent for a deleted file. */
  onOpenFile?: () => void;
  onOpenEditor?: () => void;
  onStageFile?: () => void;
  onUnstageFile?: () => void;
  onDiscardFile?: () => void;
  onStageHunk?: (hunk: DiffHunk) => void;
  onUnstageHunk?: (hunk: DiffHunk) => void;
  onAnnotateLine?: (lineNo: number, text: string, note: string) => void;
  /** Disables the staging controls while a git write runs. */
  busy: boolean;
}

/** The line a review note is being written for (keyed o<old> or n<new> by the side it was picked on), and the note so far. */
interface Comment {
  key: string;
  lineNo: number;
  text: string;
  note: string;
}

interface Commenting {
  comment: Comment | null;
  setComment(c: Comment | null): void;
}

export function DiffFileView(p: DiffFileProps) {
  const { file } = p;
  const slash = p.shown.lastIndexOf("/");
  const Icon = fileIcon(file.path);
  const [letter, color, title] = BADGE[p.untracked ? "untracked" : file.change];
  const [asked, setAsked] = useState(false);
  const changed = file.adds + file.dels;
  const large = changed > HIGHLIGHT_MAX && !asked;
  const rows = useMemo(() => file.hunks.reduce((n, h) => n + (p.split ? splitRows(h).length : h.lines.length), 0), [file, p.split]);
  // Code rows are 1.5 times the font size; a hunk's header is a row and its padding.
  const row = useSetting("codeFontSize") * 1.5;
  const body = large || rows === 0 ? NOTE_PX : rows * row + file.hunks.length * (row + 4);
  // Held here, above NearView: a note being written outlives its line scrolling away.
  const [comment, setComment] = useState<Comment | null>(null);

  return (
    <section data-diff-file={file.path} className="border-divider border-b">
      <NearView root={p.scroller} guess={HEADER_PX + (p.collapsed ? 0 : body)} keep={comment !== null}>
        <header className="sticky top-0 z-10 flex h-8 items-center gap-1.5 border-divider border-b bg-background ps-2 pe-1.5 text-[13px]">
          <button
            type="button"
            aria-expanded={!p.collapsed}
            aria-label={p.collapsed ? tr("Expand {0}", p.shown) : tr("Collapse {0}", p.shown)}
            onClick={p.onToggle}
            className="flex size-5 shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
          >
            <ChevronRightIcon className={cn("size-3.5 transition-transform", !p.collapsed && "rotate-90")} />
          </button>
          <button
            type="button"
            onClick={p.onOpenFile ?? p.onToggle}
            title={file.fromPath ? `${file.fromPath} → ${file.path}` : p.onOpenFile ? tr("Open {0} in the editor", file.path) : file.path}
            className={cn(
              "flex min-w-0 cursor-pointer items-center gap-2 rounded-md text-start outline-none focus-visible:ring-2 focus-visible:ring-ring",
              p.onOpenFile && "hover:underline",
            )}
          >
            <Icon className="size-3.5 shrink-0 text-subtle" />
            <span className="min-w-0 truncate">
              <span className="text-muted-foreground">{p.shown.slice(0, slash + 1)}</span>
              {p.shown.slice(slash + 1)}
            </span>
          </button>
          <span title={title} className={cn("w-3 shrink-0 text-center font-mono font-semibold text-[11px]", color)}>
            {letter}
          </span>
          <button
            type="button"
            aria-label={p.collapsed ? tr("Expand {0}", p.shown) : tr("Collapse {0}", p.shown)}
            onClick={p.onToggle}
            className="flex h-full min-w-2 flex-1 cursor-pointer items-center justify-end outline-none"
          >
            {!file.binary && <DiffStat adds={file.adds} dels={file.dels} className="shrink-0 ps-2" />}
          </button>
          {p.onStageFile && <PaneButton icon={PlusIcon} label={tr("Stage this file")} disabled={p.busy} onClick={p.onStageFile} />}
          {p.onUnstageFile && <PaneButton icon={MinusIcon} label={tr("Unstage this file")} disabled={p.busy} onClick={p.onUnstageFile} />}
          {p.onDiscardFile && <PaneButton icon={RotateCcwIcon} label={tr("Discard changes to this file")} disabled={p.busy} onClick={p.onDiscardFile} />}
          {p.onOpenFile && <PaneButton icon={FileTextIcon} label={tr("Open in the Files pane")} onClick={p.onOpenFile} />}
          {p.onOpenEditor && <PaneButton icon={SquareArrowOutUpRightIcon} label={tr("Open in {0}", p.editorTitle)} onClick={p.onOpenEditor} />}
        </header>
        {!p.collapsed &&
          (large ? (
            <button
              type="button"
              onClick={() => setAsked(true)}
              className="w-full cursor-pointer px-3 py-2 text-start text-muted-foreground text-xs hover:text-foreground"
            >{trx("{0} changed lines, click to show", changed)}</button>
          ) : (
            <FileBody
              file={file}
              split={p.split}
              busy={p.busy}
              onStageHunk={p.onStageHunk}
              onUnstageHunk={p.onUnstageHunk}
              onAnnotateLine={p.onAnnotateLine}
              comment={comment}
              setComment={setComment}
            />
          ))}
      </NearView>
    </section>
  );
}

/**
 * Draws its children only while they are near the visible part of root, so a
 * diff of many files opens and refreshes without drawing all of them. Away
 * from it an empty box stands in: as tall as the children were when last
 * drawn, unless the guess at their height changed since, then the guess.
 * With keep they stay drawn wherever they are.
 */
function NearView({ root, guess, keep, children }: { root: HTMLElement | null; guess: number; keep: boolean; children: ReactNode }) {
  const [box, setBox] = useState<HTMLDivElement | null>(null);
  const [near, setNear] = useState(false);
  const [drawn, setDrawn] = useState<{ guess: number; height: number }>();
  useEffect(() => {
    if (!box) return;
    const observer = new IntersectionObserver(
      ([entry]) => {
        if (box.childElementCount > 0) setDrawn({ guess, height: box.offsetHeight });
        setNear(entry!.isIntersecting);
      },
      { root, rootMargin: "100% 0px" },
    );
    observer.observe(box);
    return () => observer.disconnect();
  }, [box, root, guess]);
  const shown = near || keep;
  return (
    <div ref={setBox} style={shown ? undefined : { height: drawn?.guess === guess ? drawn.height : guess }}>
      {shown && children}
    </div>
  );
}

interface HunksProps extends Commenting {
  file: DiffFile;
  busy: boolean;
  onStageHunk?: (hunk: DiffHunk) => void;
  onUnstageHunk?: (hunk: DiffHunk) => void;
  onAnnotateLine?: (lineNo: number, text: string, note: string) => void;
}

function FileBody({ split, ...p }: HunksProps & { split: boolean }) {
  if (p.file.binary) return <Note>{tr("Binary file; can't show a diff")}</Note>;
  if (p.file.truncated) return <Note>{tr("File too large to show a diff")}</Note>;
  if (p.file.hunks.length === 0) return <Note>{p.file.change === "renamed" ? tr("Renamed only; content unchanged") : tr("Content unchanged")}</Note>;
  return split ? <SplitHunks {...p} /> : <UnifiedHunks {...p} />;
}

function Note({ children }: { children: string }) {
  return <p className="px-3 py-2 text-muted-foreground text-xs">{children}</p>;
}

function useLineHtml(file: DiffFile): { old: Map<DiffLine, string>; new: Map<DiffLine, string> } {
  const wordDiff = useSetting("diffWordDiff");
  const { oldLines, newLines, oldCode, newCode } = useMemo(() => {
    const all = file.hunks.flatMap((h) => h.lines);
    const oldLines = all.filter((l) => l.kind !== "add");
    const newLines = all.filter((l) => l.kind !== "del");
    return {
      oldLines,
      newLines,
      oldCode: oldLines.map((l) => l.text).join("\n"),
      newCode: newLines.map((l) => l.text).join("\n"),
    };
  }, [file]);
  const lang = file.adds + file.dels > HIGHLIGHT_MAX ? undefined : langOf(file.path);
  const oldTokens = useHighlightedTokens(oldCode, oldLines.length > 0 ? lang : undefined);
  const newTokens = useHighlightedTokens(newCode, newLines.length > 0 ? lang : undefined);
  const ranges = useMemo(() => (wordDiff ? hunkWordDiffs(file.hunks) : undefined), [file, wordDiff]);

  return useMemo(() => {
    const render = (lines: DiffLine[], tokens: HighlightToken[][], side: "del" | "add") =>
      new Map(
        lines.map((l, i) => {
          const lineTokens = tokens[i]!;
          const diff = l.kind === side ? ranges?.get(l) : undefined;
          return [l, diff ? renderDiffSpans(overlayRanges(lineTokens, diff), side) : renderTokens(lineTokens)];
        }),
      );
    return {
      old: render(oldLines, oldTokens, "del"),
      new: render(newLines, newTokens, "add"),
    };
  }, [oldLines, newLines, oldTokens, newTokens, ranges]);
}

function HunkHeader({
  hunk,
  span,
  busy,
  onStageHunk,
  onUnstageHunk,
}: {
  hunk: DiffHunk;
  span: string;
  busy: boolean;
  onStageHunk?: (hunk: DiffHunk) => void;
  onUnstageHunk?: (hunk: DiffHunk) => void;
}) {
  return (
    <div className={cn(span, "flex items-center justify-between gap-2 bg-info-surface/40 px-3 py-0.5 text-muted-foreground")}>
      <span className="min-w-0 truncate">{hunk.header}</span>
      {(onStageHunk || onUnstageHunk) && (
        <span className="flex shrink-0 items-center gap-1 font-sans">
          {onStageHunk && (
            <button
              type="button"
              disabled={busy}
              onClick={() => onStageHunk(hunk)}
              className="cursor-pointer rounded px-1.5 py-0.5 text-[11px] text-foreground/80 hover:bg-accent hover:text-foreground disabled:pointer-events-none disabled:opacity-50"
            >{tr("+ Stage hunk")}</button>
          )}
          {onUnstageHunk && (
            <button
              type="button"
              disabled={busy}
              onClick={() => onUnstageHunk(hunk)}
              className="cursor-pointer rounded px-1.5 py-0.5 text-[11px] text-foreground/80 hover:bg-accent hover:text-foreground disabled:pointer-events-none disabled:opacity-50"
            >{tr("− Unstage")}</button>
          )}
        </span>
      )}
    </div>
  );
}

/**
 * Whether the note being written is for the line numbered old on the old side or new on the new:
 * each side numbers a file's lines once, so the note keeps to its line across a refetch or a change
 * of layout.
 */
function isLineOf(comment: Comment | null, old: number | undefined, nu: number | undefined): comment is Comment {
  return comment !== null && (comment.key === `o${old}` || comment.key === `n${nu}`);
}

/** The note being written for comment's line; submitting hands it to onAnnotateLine. */
function InlineCommentRow({
  span,
  comment,
  setComment,
  onAnnotateLine,
}: {
  span: string;
  comment: Comment;
  setComment(c: Comment | null): void;
  onAnnotateLine: (lineNo: number, text: string, note: string) => void;
}) {
  const { lineNo, note } = comment;
  const setNote = (note: string) => setComment({ ...comment, note });
  const onCancel = () => setComment(null);
  const submit = () => {
    const trimmed = note.trim();
    if (!trimmed) return;
    onAnnotateLine(lineNo, comment.text, trimmed);
    setComment(null);
  };
  return (
    <div className={cn(span, "flex items-center gap-2 border-divider border-y bg-card px-3 py-2 font-sans")}>
      <span className="shrink-0 font-mono text-[11px] text-muted-foreground">L{lineNo}</span>
      <input
        autoFocus
        value={note}
        onChange={(e) => setNote(e.target.value)}
        onKeyDown={(e) => {
          if (isComposing(e.nativeEvent)) return;
          if (e.key === "Enter") {
            e.preventDefault();
            submit();
          } else if (e.key === "Escape") {
            e.preventDefault();
            onCancel();
          }
        }}
        placeholder={tr("Write a review comment; Enter adds it to the session's annotations…")}
        className="h-7 min-w-0 flex-1 rounded-md border border-input bg-background px-2 text-xs outline-none focus:border-ring"
      />
      <Button size="xs" disabled={!note.trim()} onClick={submit}>{tr("Add comment")}</Button>
      <Button size="xs" variant="ghost" onClick={onCancel}>{tr("Cancel")}</Button>
    </div>
  );
}

function UnifiedHunks({ file, busy, onStageHunk, onUnstageHunk, onAnnotateLine, comment, setComment }: HunksProps) {
  const html = useLineHtml(file);
  const wrap = useSetting("codeWrap");

  return (
    <div className="overflow-x-auto pane-scroll">
      <div className={cn("code-surface grid grid-cols-[auto_auto_1fr]", wrap ? "w-full" : "w-max min-w-full")}>
        {file.hunks.map((h, i) => (
          <Fragment key={i}>
            <HunkHeader hunk={h} span="col-span-3" busy={busy} onStageHunk={onStageHunk} onUnstageHunk={onUnstageHunk} />
            {h.lines.map((l, j) => {
              const key = l.new !== undefined ? `n${l.new}` : `o${l.old}`;
              const lineNo = l.new ?? l.old ?? 0;
              return (
                <Fragment key={`${i}:${j}`}>
                  <div data-old={l.old} data-new={l.new} className={cn("group/dline col-span-3 grid grid-cols-subgrid", LINE_BG[l.kind])}>
                    <div className={cn(NUMBER, "relative flex items-center justify-end gap-0.5 ps-1")}>
                      {onAnnotateLine && lineNo > 0 && (
                        <button
                          type="button"
                          aria-label={tr("Annotate line {0}", lineNo)}
                          title={tr("Add review comment to the input")}
                          onClick={() => setComment(comment?.key === key ? null : { key, lineNo, text: l.text, note: "" })}
                          className="flex size-4 shrink-0 cursor-pointer items-center justify-center rounded bg-clay/15 text-clay opacity-0 transition-opacity hover:bg-clay hover:text-white group-hover/dline:opacity-100 focus-visible:opacity-100"
                        >
                          <MessageSquarePlusIcon className="size-2.5" />
                        </button>
                      )}
                      <span>{l.old}</span>
                    </div>
                    <div className={NUMBER}>{l.new}</div>
                    <div className="min-w-0 pe-3">
                      <span className={cn("inline-block w-4 select-none text-center", SIGN_COLOR[l.kind])}>{SIGN[l.kind]}</span>
                      <span className="shiki" dangerouslySetInnerHTML={{ __html: (l.kind === "del" ? html.old : html.new).get(l)! }} />
                    </div>
                  </div>
                  {isLineOf(comment, l.old, l.new) && onAnnotateLine && (
                    <InlineCommentRow span="col-span-3" comment={comment} setComment={setComment} onAnnotateLine={onAnnotateLine} />
                  )}
                </Fragment>
              );
            })}
          </Fragment>
        ))}
      </div>
    </div>
  );
}

function SplitHunks({ file, busy, onStageHunk, onUnstageHunk, onAnnotateLine, comment, setComment }: HunksProps) {
  const html = useLineHtml(file);

  return (
    <div className="code-surface grid grid-cols-[auto_minmax(0,1fr)_auto_minmax(0,1fr)]">
      {file.hunks.map((h, i) => (
        <Fragment key={i}>
          <HunkHeader hunk={h} span="col-span-4" busy={busy} onStageHunk={onStageHunk} onUnstageHunk={onUnstageHunk} />
          {splitRows(h).map((row, j) => {
            return (
              <Fragment key={`${i}:${j}`}>
                <div data-old={row.left?.old} data-new={row.right?.new} className="group/dline col-span-4 grid grid-cols-subgrid">
                  <Side
                    line={row.left}
                    number={row.left?.old}
                    html={html.old}
                    onComment={
                      onAnnotateLine && row.left?.old
                        ? () => setComment({ key: `o${row.left!.old}`, lineNo: row.left!.old!, text: row.left!.text, note: "" })
                        : undefined
                    }
                  />
                  <Side
                    line={row.right}
                    number={row.right?.new}
                    html={html.new}
                    divided
                    onComment={
                      onAnnotateLine && row.right?.new
                        ? () => setComment({ key: `n${row.right!.new}`, lineNo: row.right!.new!, text: row.right!.text, note: "" })
                        : undefined
                    }
                  />
                </div>
                {isLineOf(comment, row.left?.old, row.right?.new) && onAnnotateLine && (
                  <InlineCommentRow span="col-span-4" comment={comment} setComment={setComment} onAnnotateLine={onAnnotateLine} />
                )}
              </Fragment>
            );
          })}
        </Fragment>
      ))}
    </div>
  );
}

/** One half of a side-by-side row; long lines wrap, as both halves share the width. */
function Side({
  line,
  number,
  html,
  divided,
  onComment,
}: {
  line?: DiffLine;
  number?: number;
  html: Map<DiffLine, string>;
  divided?: boolean;
  onComment?: () => void;
}) {
  const bg = line ? LINE_BG[line.kind] : "bg-muted/40";
  return (
    <>
      <div className={cn(NUMBER, bg, divided && "border-divider border-s", "flex items-center justify-end gap-0.5 ps-1")}>
        {onComment && (
          <button
            type="button"
            aria-label={tr("Annotate line {0}", number)}
            title={tr("Add review comment to the input")}
            onClick={onComment}
            className="flex size-4 shrink-0 cursor-pointer items-center justify-center rounded bg-clay/15 text-clay opacity-0 transition-opacity hover:bg-clay hover:text-white group-hover/dline:opacity-100 focus-visible:opacity-100"
          >
            <MessageSquarePlusIcon className="size-2.5" />
          </button>
        )}
        <span>{number}</span>
      </div>
      <div className={cn("min-w-0 whitespace-pre-wrap break-all pe-3", bg)}>
        {line && (
          <>
            <span className={cn("inline-block w-4 select-none text-center", SIGN_COLOR[line.kind])}>{SIGN[line.kind]}</span>
            <span className="shiki" dangerouslySetInnerHTML={{ __html: html.get(line)! }} />
          </>
        )}
      </div>
    </>
  );
}
