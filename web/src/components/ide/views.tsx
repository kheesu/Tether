// The views of the IDE window's primary sidebar (docs/ide.md §16.2):
// the workspace's files, finding a file by name, what awaits review and
// source control.

import { Code, ConnectError } from "@connectrpc/connect";
import {
  CaseSensitiveIcon,
  CheckIcon,
  ChevronRightIcon,
  ChevronsDownUpIcon,
  ChevronsUpDownIcon,
  EllipsisIcon,
  FilePlusIcon,
  RefreshCwIcon,
  RegexIcon,
  WholeWordIcon,
  XIcon,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import type { ContentMatchGroup, IntRange } from "@trizano/proto/node/v1/file";
import { ReviewAvailability } from "@trizano/proto/node/v1/review";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { FileTree } from "~/components/panes/files/FileTree";
import { baseName, dirName, filesView, listingKey, useFilesView } from "~/components/panes/files/files";
import { acceptAllReview, rejectAllReview, ReviewFileList } from "~/components/session/composer/ChangesDock";
import { Hint } from "~/components/ui/hint";
import { Spinner } from "~/components/ui/spinner";
import { consumeNewFileSignal, useNewFileSignal } from "~/lib/commands";
import { fileIcon } from "~/lib/fileIcon";
import { cn, isComposing } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { panes, wsKey } from "~/state/panes";
import type { ReviewEntry } from "~/state/review";
import { attempt } from "~/state/toast";
import { tr, trx } from "~/lib/i18n";

const SEARCH_DEBOUNCE_MS = 180;
const SEARCH_MAX_MATCHES = 500;

/** A view's title row, as VS Code's: the name in small capitals, its actions at the end. */
export function ViewHeader({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="flex h-9 shrink-0 items-center gap-0.5 ps-4 pe-2">
      <h2 className="min-w-0 flex-1 truncate font-medium text-[11px] text-muted-foreground uppercase tracking-wider">{title}</h2>
      {children}
    </div>
  );
}

/** A 22px icon button of a view's title row. */
export function ViewButton({ label, onClick, children, className }: { label: string; onClick: () => void; children: ReactNode; className?: string }) {
  return (
    <Hint label={label} side="bottom">
      <button
        type="button"
        aria-label={label}
        onClick={onClick}
        className={cn(
          "flex size-[22px] shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring [&_svg]:size-4",
          className,
        )}
      >
        {children}
      </button>
    </Hint>
  );
}

export function ExplorerView({ nodeId, workspace, active }: { nodeId: string; workspace: Workspace; active: string | null }) {
  const key = wsKey(nodeId, workspace.name);
  const [creating, setCreating] = useState<string | null>(null);
  const newFileSignal = useNewFileSignal();
  useEffect(() => {
    if (newFileSignal?.wsKey !== key) return;
    consumeNewFileSignal();
    setCreating(pickedFolder());
  }, [newFileSignal, key]);

  /** The folder a new file goes in: the one picked in the tree, or the picked file's. */
  const pickedFolder = () => {
    const cursor = useFilesView.getState().cursor[key];
    if (!cursor) return "";
    const entry = useFilesView.getState().listings[listingKey(key, dirName(cursor))]?.entries.find((e) => e.path === cursor);
    return entry?.directory ? cursor : dirName(cursor);
  };

  const create = async (path: string) => {
    setCreating(null);
    if (path === "") return;
    const made = await attempt(tr("Couldn't create the file"), () => nodeApi(nodeId).files.writeFile({ workspace: workspace.name, path, text: "", expectedSha256: "" }));
    if (!made) return;
    filesView.refresh(key);
    panes.showFile(key, path);
  };

  return (
    <div className="flex h-full min-h-0 flex-col">
      <ViewHeader title={tr("Explorer")}>
        <ViewButton label={tr("New file")} onClick={() => setCreating(pickedFolder())}>
          <FilePlusIcon />
        </ViewButton>
        <ViewButton label={tr("Refresh")} onClick={() => filesView.refresh(key)}>
          <RefreshCwIcon />
        </ViewButton>
        <ViewButton label={tr("Collapse all")} onClick={() => filesView.collapseAll(key)}>
          <ChevronsDownUpIcon />
        </ViewButton>
      </ViewHeader>
      <div className="flex h-6 shrink-0 items-center px-4 font-semibold text-[11px] uppercase tracking-wide" title={workspace.path}>
        <span className="truncate">{workspace.title}</span>
      </div>
      {creating !== null && (
        <input
          autoFocus
          aria-label={tr("Path of the new file")}
          defaultValue={creating === "" ? "" : `${creating}/`}
          placeholder={tr("Path of the new file, e.g. src/main.ts")}
          onBlur={() => setCreating(null)}
          onKeyDown={(e) => {
            if (isComposing(e.nativeEvent)) return;
            if (e.key === "Enter") void create(e.currentTarget.value.trim().replace(/^\/+/, ""));
            if (e.key === "Escape") setCreating(null);
          }}
          className="mx-2 mb-1 h-6 shrink-0 rounded border border-ring bg-background px-1.5 text-[13px] outline-none"
        />
      )}
      <div className="min-h-0 flex-1">
        <FileTree
          nodeId={nodeId}
          wsKey={key}
          workspace={workspace}
          active={active}
          onOpen={(path, preview) => (preview ? panes.previewFile(key, path) : panes.showFile(key, path))}
        />
      </div>
    </div>
  );
}

const utf8Encoder = new TextEncoder();

/** Converts UTF-8 byte ranges into UTF-16 code unit spans on text. */
function byteRangesToSpans(text: string, ranges: readonly IntRange[]): [number, number][] {
  if (ranges.length === 0) return [];
  const wanted = new Set<number>();
  for (const r of ranges) {
    wanted.add(r.start);
    wanted.add(r.end);
  }
  const map = new Map<number, number>();
  let byteOff = 0;
  let strOff = 0;
  if (wanted.has(0)) map.set(0, 0);
  for (const ch of text) {
    byteOff += utf8Encoder.encode(ch).length;
    strOff += ch.length;
    if (wanted.has(byteOff)) map.set(byteOff, strOff);
  }
  const spans: [number, number][] = [];
  for (const r of ranges) {
    const start = map.get(r.start) ?? 0;
    const end = map.get(r.end) ?? text.length;
    if (start < end) spans.push([start, end]);
  }
  return spans;
}

/** Renders a matched line with leading indentation trimmed and match spans highlighted. */
function renderLineMatches(text: string, ranges: readonly IntRange[]): ReactNode {
  const spans = byteRangesToSpans(text, ranges);
  const lead = text.length - text.trimStart().length;
  const first = spans[0]?.[0] ?? lead;
  const trim = Math.min(lead, first);
  const shift = first - trim > 24 ? first - 12 : trim;
  const prefix = shift > trim ? "…" : "";
  const shown = text.slice(shift);
  if (spans.length === 0) return shown;

  const parts: ReactNode[] = prefix ? [prefix] : [];
  let cursor = 0;
  for (let i = 0; i < spans.length; i++) {
    const start = Math.max(cursor, spans[i]![0] - shift);
    const end = Math.min(shown.length, spans[i]![1] - shift);
    if (start > cursor) parts.push(shown.slice(cursor, start));
    if (end > start) {
      parts.push(
        <mark key={i} className="rounded-[2px] bg-warning/30 text-foreground">
          {shown.slice(start, end)}
        </mark>,
      );
      cursor = end;
    }
  }
  if (cursor < shown.length) parts.push(shown.slice(cursor));
  return parts;
}

function SearchToggle({
  label,
  active,
  onToggle,
  children,
}: {
  label: string;
  active: boolean;
  onToggle: () => void;
  children: ReactNode;
}) {
  return (
    <Hint label={label} side="bottom">
      <button
        type="button"
        aria-label={label}
        aria-pressed={active}
        onClick={onToggle}
        className={cn(
          "flex size-5 shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground outline-none transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring [&_svg]:size-3.5",
          active && "bg-primary/15 text-primary ring-1 ring-primary/40 hover:bg-primary/20 hover:text-primary",
        )}
      >
        {children}
      </button>
    </Hint>
  );
}

export function SearchView({ nodeId, workspace }: { nodeId: string; workspace: Workspace }) {
  const key = wsKey(nodeId, workspace.name);
  const [query, setQuery] = useState("");
  const [caseSensitive, setCaseSensitive] = useState(false);
  const [wholeWord, setWholeWord] = useState(false);
  const [regex, setRegex] = useState(false);
  const [includeGlob, setIncludeGlob] = useState("");
  const [excludeGlob, setExcludeGlob] = useState("");
  const [showFilters, setShowFilters] = useState(false);
  const [result, setResult] = useState<{ files: ContentMatchGroup[]; truncated: boolean }>();
  const [error, setError] = useState<string | null>(null);
  const [searching, setSearching] = useState(false);
  const [collapsed, setCollapsed] = useState<Set<string>>(() => new Set());
  const [revision, setRevision] = useState(0);
  const immediateRef = useRef(false);

  useEffect(() => {
    if (query === "") {
      setResult(undefined);
      setError(null);
      setSearching(false);
      return;
    }
    const ac = new AbortController();
    const delay = immediateRef.current ? 0 : SEARCH_DEBOUNCE_MS;
    immediateRef.current = false;
    setSearching(true);
    const timer = setTimeout(async () => {
      try {
        const res = await nodeApi(nodeId).files.searchContent(
          {
            workspace: workspace.name,
            query,
            regex,
            caseSensitive,
            wholeWord,
            includeGlob,
            excludeGlob,
            maxMatches: SEARCH_MAX_MATCHES,
          },
          { signal: ac.signal },
        );
        if (ac.signal.aborted) return;
        setResult({ files: res.files, truncated: res.truncated });
        setError(null);
        setCollapsed(new Set());
      } catch (err) {
        if (ac.signal.aborted || ConnectError.from(err).code === Code.Canceled) return;
        setError(ConnectError.from(err).rawMessage);
        setResult(undefined);
      } finally {
        if (!ac.signal.aborted) setSearching(false);
      }
    }, delay);
    return () => {
      clearTimeout(timer);
      ac.abort();
    };
  }, [nodeId, workspace.name, query, regex, caseSensitive, wholeWord, includeGlob, excludeGlob, revision]);

  const totalHits = useMemo(
    () => result?.files.reduce((sum, f) => sum + f.matches.reduce((n, m) => n + m.ranges.length, 0), 0) ?? 0,
    [result],
  );
  const allCollapsed = !!result && result.files.length > 0 && collapsed.size === result.files.length;
  const hasFilters = includeGlob.trim() !== "" || excludeGlob.trim() !== "";

  const triggerNow = () => {
    if (query === "") return;
    immediateRef.current = true;
    setRevision((n) => n + 1);
  };

  const toggleAll = () => {
    if (!result) return;
    setCollapsed(allCollapsed ? new Set() : new Set(result.files.map((f) => f.path)));
  };

  const toggleFile = (path: string) => {
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(path)) next.delete(path);
      else next.add(path);
      return next;
    });
  };

  const clearAll = () => {
    setQuery("");
    setIncludeGlob("");
    setExcludeGlob("");
    setResult(undefined);
    setError(null);
  };

  return (
    <div className="flex h-full min-h-0 flex-col">
      <ViewHeader title={tr("Search")}>
        {query !== "" && (
          <ViewButton label={tr("Refresh")} onClick={triggerNow}>
            <RefreshCwIcon />
          </ViewButton>
        )}
        {result && result.files.length > 0 && (
          <ViewButton label={allCollapsed ? tr("Expand all") : tr("Collapse all")} onClick={toggleAll}>
            {allCollapsed ? <ChevronsUpDownIcon /> : <ChevronsDownUpIcon />}
          </ViewButton>
        )}
        {(query !== "" || hasFilters) && (
          <ViewButton label={tr("Clear search results")} onClick={clearAll}>
            <XIcon />
          </ViewButton>
        )}
      </ViewHeader>
      <div className="mx-2.5 mb-1.5 flex shrink-0 flex-col gap-1.5">
        <div className="flex items-center gap-1">
          <div
            className={cn(
              "flex h-7 min-w-0 flex-1 items-center gap-0.5 rounded border bg-background ps-2 pe-1 text-[13px] focus-within:border-ring",
              error ? "border-destructive" : "border-input",
            )}
          >
            <input
              autoFocus
              aria-label={tr("Search text")}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (!isComposing(e.nativeEvent) && e.key === "Enter") triggerNow();
              }}
              placeholder={tr("Search")}
              className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-muted-foreground"
            />
            <SearchToggle label={tr("Match case")} active={caseSensitive} onToggle={() => setCaseSensitive((v) => !v)}>
              <CaseSensitiveIcon />
            </SearchToggle>
            <SearchToggle label={tr("Match whole word")} active={wholeWord} onToggle={() => setWholeWord((v) => !v)}>
              <WholeWordIcon />
            </SearchToggle>
            <SearchToggle label={tr("Use regular expression")} active={regex} onToggle={() => setRegex((v) => !v)}>
              <RegexIcon />
            </SearchToggle>
          </div>
          <Hint label={tr("Files to include and exclude")} side="bottom">
            <button
              type="button"
              aria-label={tr("Files to include and exclude")}
              aria-expanded={showFilters}
              onClick={() => setShowFilters((v) => !v)}
              className={cn(
                "relative flex size-7 shrink-0 cursor-pointer items-center justify-center rounded border border-transparent text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring [&_svg]:size-3.5",
                showFilters && "bg-accent text-foreground",
              )}
            >
              <EllipsisIcon />
              {hasFilters && <span className="absolute top-1 end-1 size-1.5 rounded-full bg-primary" />}
            </button>
          </Hint>
        </div>
        {showFilters && (
          <div className="flex flex-col gap-1.5">
            <label className="flex flex-col gap-0.5">
              <span className="text-[11px] text-muted-foreground">{tr("Files to include")}</span>
              <input
                aria-label={tr("Files to include")}
                value={includeGlob}
                onChange={(e) => setIncludeGlob(e.target.value)}
                onKeyDown={(e) => {
                  if (!isComposing(e.nativeEvent) && e.key === "Enter") triggerNow();
                }}
                placeholder={tr("e.g. *.go, web/src/**")}
                className="h-6.5 rounded border border-input bg-background px-2 text-[12px] outline-none placeholder:text-muted-foreground/70 focus:border-ring"
              />
            </label>
            <label className="flex flex-col gap-0.5">
              <span className="text-[11px] text-muted-foreground">{tr("Files to exclude")}</span>
              <input
                aria-label={tr("Files to exclude")}
                value={excludeGlob}
                onChange={(e) => setExcludeGlob(e.target.value)}
                onKeyDown={(e) => {
                  if (!isComposing(e.nativeEvent) && e.key === "Enter") triggerNow();
                }}
                placeholder={tr("e.g. *_test.go, gen/**")}
                className="h-6.5 rounded border border-input bg-background px-2 text-[12px] outline-none placeholder:text-muted-foreground/70 focus:border-ring"
              />
            </label>
          </div>
        )}
      </div>
      {error && (
        <p role="alert" className="mx-2.5 mb-1.5 shrink-0 rounded border border-destructive/30 bg-error-surface px-2 py-1 text-[12px] text-destructive-foreground">
          {error}
        </p>
      )}
      {query === "" && !error && (
        <p className="px-3.5 text-[12px] text-muted-foreground">{tr("Type to search the workspace; use ⌘P to find files by name.")}</p>
      )}
      {query !== "" && !error && (searching || result) && (
        <div className="flex shrink-0 items-center gap-1.5 px-3 pb-1 text-[11px] text-muted-foreground tabular-nums">
          {searching && <Spinner className="size-3" />}
          {result ? (
            result.files.length === 0 ? (
              <span>{tr("No results found")}</span>
            ) : (
              <span>{trx("{1} results in {0} files{2}", result.files.length, totalHits, result.truncated ? tr(" (truncated)") : "")}</span>
            )
          ) : (
            <span>{tr("Searching…")}</span>
          )}
        </div>
      )}
      <div className="pane-scroll min-h-0 flex-1 overflow-y-auto px-1 pb-2">
        {result?.files.map((group) => {
          const Icon = fileIcon(group.path);
          const open = !collapsed.has(group.path);
          const dir = dirName(group.path);
          const hitCount = group.matches.reduce((n, m) => n + m.ranges.length, 0);
          return (
            <div key={group.path} className="mb-0.5">
              <button
                type="button"
                aria-expanded={open}
                title={group.path}
                onClick={() => toggleFile(group.path)}
                className="flex h-6 w-full cursor-pointer items-center gap-1 rounded px-1.5 text-left text-[13px] outline-none hover:bg-accent focus-visible:bg-accent"
              >
                <ChevronRightIcon className={cn("size-3.5 shrink-0 text-muted-foreground transition-transform", open && "rotate-90")} />
                <Icon className="size-3.5 shrink-0 opacity-80" />
                <span className="shrink-0 font-medium">{baseName(group.path)}</span>
                {dir && (
                  <span className="min-w-0 truncate text-muted-foreground text-xs [direction:rtl]">
                    <bdi>{dir}</bdi>
                  </span>
                )}
                <span className="ms-auto shrink-0 rounded-full bg-accent px-1.5 font-mono text-[10px] text-muted-foreground tabular-nums">
                  {hitCount}
                </span>
              </button>
              {open && (
                <ul className="ps-3">
                  {group.matches.map((m) => (
                    <li key={m.line}>
                      <button
                        type="button"
                        title={`${group.path}:${m.line}\n${m.text}`}
                        onClick={() => panes.showFile(key, group.path, m.line)}
                        className="flex h-5.5 w-full cursor-pointer items-center gap-1.5 rounded px-1.5 text-left outline-none hover:bg-accent focus-visible:bg-accent"
                      >
                        <span className="w-7 shrink-0 text-end font-mono text-[11px] text-muted-foreground/70 tabular-nums">{m.line}</span>
                        <span className="min-w-0 flex-1 truncate font-mono text-[12px] text-foreground/90">{renderLineMatches(m.text, m.ranges)}</span>
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

export function ReviewView({ nodeId, workspace, review }: { nodeId: string; workspace: Workspace; review: ReviewEntry | undefined }) {
  const key = wsKey(nodeId, workspace.name);
  const [busy, setBusy] = useState(false);
  const files = review?.review?.files;
  const run = async (act: () => Promise<boolean>) => {
    setBusy(true);
    await act().finally(() => setBusy(false));
  };

  return (
    <div className="flex h-full min-h-0 flex-col">
      <ViewHeader title={tr("To review")}>
        {files && files.length > 0 && (
          <>
            <ViewButton label={tr("Reject all")} className="hover:text-diff-deletion-foreground" onClick={() => !busy && void run(() => rejectAllReview(nodeId, workspace.name, files.length))}>
              <XIcon />
            </ViewButton>
            <ViewButton label={tr("Accept all")} className="hover:text-diff-addition-foreground" onClick={() => !busy && void run(() => acceptAllReview(nodeId, workspace.name))}>
              <CheckIcon />
            </ViewButton>
          </>
        )}
      </ViewHeader>
      {!review?.review ? (
        <div className="flex justify-center py-6">
          <Spinner />
        </div>
      ) : review.review.availability === ReviewAvailability.TOO_LARGE ? (
        <p className="px-4 text-muted-foreground text-xs">{tr("This directory is too large to review; the editor still works.")}</p>
      ) : files!.length === 0 ? (
        <p className="px-4 text-muted-foreground text-xs">{tr("No changes to review. Files the agent changes will be listed here.")}</p>
      ) : (
        <>
          <p className="flex shrink-0 items-center gap-2 px-4 pb-1 text-[12px] text-muted-foreground tabular-nums">{trx("{0} files", files!.length)}<span className="font-mono text-[11px] text-diff-addition-foreground">+{review.added}</span>
            <span className="font-mono text-[11px] text-diff-deletion-foreground">−{review.removed}</span>
          </p>
          <ReviewFileList files={files!} onOpen={(path) => panes.showFile(key, path)} className="pane-scroll min-h-0 flex-1 px-2 text-[13px]" />
        </>
      )}
    </div>
  );
}
