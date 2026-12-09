// Codex App inspired "New Tab" launcher for the right panel:
// centered workspace file search + Quick Open pane cards + optional workspace scripts.

import { GlobeIcon, SearchIcon } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";

import { TaskState, type Session } from "@tether/proto/node/v1/session";
import { TerminalState } from "@tether/proto/node/v1/terminal";
import type { Workspace } from "@tether/proto/node/v1/workspace";

import { openBrowserUrl } from "~/components/panes/browser/open";
import { parseLauncherUrl } from "~/components/panes/browser/url";
import { baseName, charPositions, dirName } from "~/components/panes/files/files";
import { PANES } from "~/components/panes/registry";
import { portAddress, portNamed, portSecondaryLabel, sortListeningPorts, useListeningPorts } from "~/components/panes/services/usePorts";
import { Kbd } from "~/components/ui/kbd";
import { fileIcon } from "~/lib/fileIcon";
import { useCachedGitStatus } from "~/lib/git";
import { keysOf } from "~/lib/keybindings";
import { runScript, SCRIPT_ICONS, SCRIPT_SOURCE_LABELS, useScripts, workspaceScripts } from "~/lib/scripts";
import { cn, isComposing } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { useForwardTabs } from "~/state/forwardTabs";
import { useKnowledge } from "~/state/knowledge";
import { isOpen, panes, useFiles, useLayout, wsKey, type PaneKind } from "~/state/panes";
import { useAppStore, useTasks } from "~/state/store";
import { attempt } from "~/state/toast";
import { tr } from "~/lib/i18n";

const DEBOUNCE_MS = 80;
const LIMIT = 20;

const QUICK_OPEN_ORDER: PaneKind[] = ["terminal", "files", "diff", "knowledge", "browser", "services", "tasks", "sidechat"];

interface Hit {
  path: string;
  positions: number[];
}

export function NewTabLauncher({
  scope,
  nodeId,
  session,
  workspace,
}: {
  scope: string;
  nodeId: string;
  session: Session;
  workspace: Workspace;
}) {
  const key = wsKey(nodeId, session.workspace);
  const layout = useLayout(scope);
  const files = useFiles(key);
  const knowledge = useKnowledge(nodeId, session.workspace);
  const git = useCachedGitStatus(nodeId, session.workspace, session.worktreePath);
  const runningTasks = useTasks(nodeId, session.name).filter((t) => t.state === TaskState.RUNNING).length;
  const activeTerminals = useAppStore((s) =>
    Object.values(s.nodes[nodeId]?.terminals ?? {}).filter(
      (t) => t.docked && t.workspace === session.workspace && t.state === TerminalState.RUNNING,
    ).length,
  );
  const streamTabCount = useAppStore((s) => Object.keys(s.nodes[nodeId]?.browserTabs ?? {}).length);
  const forwardTabCount = useForwardTabs(nodeId).length;
  const browserTabCount = streamTabCount + forwardTabCount;
  const workspaces = useAppStore((s) => s.nodes[nodeId]?.workspaces ?? {});
  const { ports } = useListeningPorts(nodeId);
  const sortedPorts = useMemo(() => sortListeningPorts(ports, session.workspace), [ports, session.workspace]);
  const { scripts: allScripts } = useScripts(nodeId, workspace.name);
  const wsScripts = useMemo(() => workspaceScripts(allScripts), [allScripts]);

  const [query, setQuery] = useState("");
  const [hits, setHits] = useState<Hit[]>([]);
  const [activeIdx, setActiveIdx] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const q = query.trim();
  const parsedUrl = useMemo(() => parseLauncherUrl(q), [q]);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  useEffect(() => {
    if (q === "") {
      setHits([]);
      return;
    }
    let live = true;
    const timer = setTimeout(async () => {
      const res = await attempt(tr("Couldn't find files"), () =>
        nodeApi(nodeId).files.searchFiles({ workspace: session.workspace, query: q, limit: LIMIT }),
      );
      if (!live || !res) return;
      setHits(res.matches.filter((m) => !m.directory).map((m) => ({ path: m.path, positions: charPositions(m.path, m.positions) })));
      setActiveIdx(0);
    }, DEBOUNCE_MS);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [nodeId, session.workspace, q]);

  const currentIdx = Math.min(activeIdx, Math.max(0, hits.length - 1));

  const openFile = (path: string) => {
    panes.openFile(scope, key, path);
  };

  const openUrl = async (url: string, wsName = session.workspace, opts?: { title?: string; navigateExisting?: boolean }) => {
    await openBrowserUrl(scope, nodeId, wsName, url, opts);
  };

  const badgeOf = (kind: PaneKind): { dot?: string; text?: string } => {
    if (kind === "diff" && git && git.files.length > 0) {
      const text =
        git.insertions > 0 || git.deletions > 0 ? `+${git.insertions} −${git.deletions}` : tr("{0} files", git.files.length);
      return { dot: "bg-warning", text };
    }
    if (kind === "tasks" && runningTasks > 0) {
      return { dot: "bg-info", text: tr("{0} running", runningTasks) };
    }
    if (kind === "terminal" && activeTerminals > 0) {
      return { dot: "bg-success", text: tr("{0} active", activeTerminals) };
    }
    if (kind === "browser" && browserTabCount > 0) {
      return { text: tr("{0} tabs", browserTabCount) };
    }
    if (kind === "services" && sortedPorts.length > 0) {
      return { dot: "bg-success", text: tr("{0} services", sortedPorts.length) };
    }
    if (kind === "files" && files.tabs.length > 0) {
      return { text: tr("{0} tabs", files.tabs.length) };
    }
    if (kind === "knowledge" && knowledge.loaded) {
      const parts: string[] = [];
      if (knowledge.notes.length > 0) parts.push(tr("{0} notes", knowledge.notes.length));
      const undone = knowledge.todos.filter((t) => !t.done).length;
      if (undone > 0) parts.push(tr("{0} project to-dos", undone));
      else if (knowledge.plans.length > 0) parts.push(tr("{0} plans", knowledge.plans.length));
      if (parts.length > 0) return { dot: "bg-info", text: parts.join(" · ") };
    }
    return {};
  };

  return (
    <div className="pane-scroll flex min-h-0 flex-1 flex-col overflow-y-auto px-5 py-8 sm:px-7">
      <div className="mx-auto my-auto flex w-full max-w-lg flex-col gap-6">
        {/* Centered search input */}
        <div className="relative">
          <label className="flex h-11 items-center gap-2.5 rounded-full border border-border bg-card px-4 text-sm shadow-xs transition-colors focus-within:border-border-strong focus-within:ring-2 focus-within:ring-ring/25">
            <SearchIcon className="size-4 shrink-0 text-muted-foreground" />
            <input
              ref={inputRef}
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setActiveIdx(0);
              }}
              onKeyDown={(e) => {
                if (isComposing(e.nativeEvent)) return;
                if (e.key === "Enter" && parsedUrl && hits.length === 0) {
                  e.preventDefault();
                  void openUrl(parsedUrl, session.workspace, { navigateExisting: true });
                  return;
                }
                if (hits.length === 0) return;
                if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                  e.preventDefault();
                  setActiveIdx((currentIdx + (e.key === "ArrowDown" ? 1 : hits.length - 1)) % hits.length);
                } else if (e.key === "Enter") {
                  e.preventDefault();
                  if (parsedUrl) void openUrl(parsedUrl, session.workspace, { navigateExisting: true });
                  else openFile(hits[currentIdx]!.path);
                }
              }}
              placeholder={tr("Search files or enter a URL…")}
              aria-label={tr("Search files or enter a URL")}
              className="min-w-0 flex-1 bg-transparent text-foreground outline-none placeholder:text-muted-foreground"
            />
          </label>
        </div>

        {/* Search results mode */}
        {q !== "" ? (
          <div className="flex flex-col gap-1 rounded-xl border border-border bg-card p-1.5" role="listbox" aria-label={tr("Search results")}>
            {parsedUrl && (
              <button
                type="button"
                role="option"
                aria-selected={hits.length === 0}
                onClick={() => void openUrl(parsedUrl, session.workspace, { navigateExisting: true })}
                className="flex h-8 w-full cursor-pointer items-center gap-2 rounded-lg bg-accent/80 px-2.5 text-left text-foreground text-xs transition-colors hover:bg-accent"
              >
                <GlobeIcon className="size-3.5 shrink-0 text-primary" />
                <span className="shrink-0 font-medium">{tr("Open in browser")}</span>
                <span className="min-w-0 flex-1 truncate font-mono text-muted-foreground">{parsedUrl}</span>
              </button>
            )}
            {hits.length === 0 && !parsedUrl ? (
              <p className="py-6 text-center text-muted-foreground text-xs">{tr("No matching files")}</p>
            ) : (
              hits.map((hit, i) => {
                const Icon = fileIcon(hit.path);
                const nameChars = [...baseName(hit.path)];
                const start = [...hit.path].length - nameChars.length;
                const matched = new Set(hit.positions.filter((p) => p >= start).map((p) => p - start));
                const active = i === currentIdx;
                return (
                  <button
                    key={hit.path}
                    type="button"
                    role="option"
                    aria-selected={active}
                    onMouseEnter={() => setActiveIdx(i)}
                    onClick={() => openFile(hit.path)}
                    className={cn(
                      "flex h-8 w-full cursor-pointer items-center gap-2 rounded-lg px-2.5 text-left text-xs transition-colors",
                      active ? "bg-accent text-foreground" : "text-foreground/90 hover:bg-accent/60",
                    )}
                  >
                    <Icon className="size-3.5 shrink-0 text-subtle" />
                    <span className="shrink-0 font-medium">
                      {nameChars.map((c, idx) =>
                        matched.has(idx) ? (
                          <span key={idx} className="font-semibold text-foreground underline decoration-primary/50">
                            {c}
                          </span>
                        ) : (
                          c
                        ),
                      )}
                    </span>
                    <span className="min-w-0 flex-1 truncate text-muted-foreground">{dirName(hit.path)}</span>
                  </button>
                );
              })
            )}
          </div>
        ) : (
          <>
            {/* Quick Open cards */}
            <section className="flex flex-col gap-2.5">
              <div className="flex items-center justify-between px-0.5">
                <h3 className="font-medium text-muted-foreground text-xs">{tr("Quick open")}</h3>
              </div>
              <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3">
                {QUICK_OPEN_ORDER.map((kind) => {
                  const { title, icon: Icon, command } = PANES[kind];
                  const opened = isOpen(layout, kind);
                  const badge = badgeOf(kind);
                  return (
                    <button
                      key={kind}
                      type="button"
                      onClick={() => panes.open(scope, kind)}
                      className="group relative flex h-24 cursor-pointer flex-col justify-between rounded-xl border border-border/70 bg-muted/45 p-3 text-left outline-none transition-all hover:border-border-strong hover:bg-accent/60 focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="relative flex size-7 shrink-0 items-center justify-center rounded-lg bg-background text-foreground/85 shadow-xs/5">
                          <Icon className="size-4" />
                          {badge.dot && <span className={cn("absolute -top-0.5 -right-0.5 size-2 rounded-full ring-2 ring-background", badge.dot)} />}
                        </span>
                        <div className="flex min-w-0 items-center gap-1.5">
                          <Kbd keys={keysOf(command)} className="hidden group-hover:inline-flex" />
                          {opened && (
                            <span title={tr("Opened")} className="size-1.5 shrink-0 rounded-full bg-foreground/45" />
                          )}
                        </div>
                      </div>
                      <div className="flex min-w-0 flex-col gap-0.5">
                        <span className="truncate font-medium text-foreground text-xs">{title}</span>
                        {badge.text && (
                          <span className="truncate font-mono text-[10px] text-muted-foreground tabular-nums">{badge.text}</span>
                        )}
                      </div>
                    </button>
                  );
                })}
              </div>
            </section>

            {/* Recent open files in this workspace */}
            {files.tabs.length > 0 && (
              <section className="flex flex-col gap-2">
                <h3 className="px-0.5 font-medium text-muted-foreground text-xs">{tr("Recently opened files")}</h3>
                <div className="flex flex-wrap gap-1.5">
                  {files.tabs.slice(-6).reverse().map((path) => {
                    const Icon = fileIcon(path);
                    return (
                      <button
                        key={path}
                        type="button"
                        title={path}
                        onClick={() => openFile(path)}
                        className="inline-flex max-w-full cursor-pointer items-center gap-1.5 rounded-lg border border-border bg-card px-2.5 py-1 text-foreground/90 text-xs transition-colors hover:bg-accent"
                      >
                        <Icon className="size-3.5 shrink-0 text-subtle" />
                        <span className="truncate">{baseName(path)}</span>
                      </button>
                    );
                  })}
                </div>
              </section>
            )}

            {/* Workspace scripts when configured */}
            {wsScripts.length > 0 && (
              <section className="flex flex-col gap-2">
                <h3 className="px-0.5 font-medium text-muted-foreground text-xs">{tr("Workspace scripts")}</h3>
                <div className="flex flex-wrap gap-1.5">
                  {wsScripts.map((script) => {
                    const Icon = SCRIPT_ICONS[script.icon];
                    const source = SCRIPT_SOURCE_LABELS[script.source];
                    return (
                      <button
                        key={script.id}
                        type="button"
                        title={script.command}
                        onClick={() => void runScript(nodeId, scope, workspace, script)}
                        className="inline-flex cursor-pointer items-center gap-1.5 rounded-lg border border-border bg-card px-2.5 py-1 text-foreground/90 text-xs transition-colors hover:bg-accent"
                      >
                        <Icon className="size-3.5 shrink-0 text-muted-foreground" />
                        <span>{script.name}</span>
                        {source && <span className="rounded bg-muted px-1 py-0.5 text-[10px] text-muted-foreground">{source}</span>}
                      </button>
                    );
                  })}
                </div>
              </section>
            )}

            {/* Dev servers listening on this node */}
            {sortedPorts.length > 0 && (
              <section className="flex flex-col gap-2">
                <h3 className="px-0.5 font-medium text-muted-foreground text-xs">{tr("Dev servers")}</h3>
                <div className="flex flex-col gap-1 rounded-xl border border-border bg-card p-1.5">
                  {sortedPorts.map((p) => {
                    const secondary = portSecondaryLabel(p, workspaces);
                    return (
                      <button
                        key={`${p.port}-${p.pid}`}
                        type="button"
                        onClick={() =>
                          void openUrl(`http://127.0.0.1:${p.port}/`, p.workspace || session.workspace, {
                            title: p.name,
                          })
                        }
                        className="flex h-8 w-full cursor-pointer items-center gap-2 rounded-lg px-2.5 text-left text-xs transition-colors hover:bg-accent"
                      >
                        <GlobeIcon className="size-3.5 shrink-0 text-subtle" />
                        <span className="truncate font-medium text-foreground">{p.name}</span>
                        {portNamed(p) && (
                          <span className="shrink-0 font-mono text-muted-foreground tabular-nums">{portAddress(p)}</span>
                        )}
                        {secondary && (
                          <span className="ms-auto min-w-0 truncate text-[11px] text-muted-foreground">{secondary}</span>
                        )}
                      </button>
                    );
                  })}
                </div>
              </section>
            )}
          </>
        )}
      </div>
    </div>
  );
}
