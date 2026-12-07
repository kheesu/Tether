import { ConnectError } from "@connectrpc/connect";
import { useNavigate } from "@tanstack/react-router";
import { ArrowUpRightIcon, GitForkIcon, RotateCwIcon } from "lucide-react";
import { useEffect, useMemo, useState } from "react";

import type { DiscussionGraph } from "@trizano/proto/node/v1/item";
import type { DiscussionModeInfo } from "@trizano/proto/node/v1/session";
import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { activeEditor, editorModels } from "~/components/editor";
import { useVersion } from "~/components/panes/files/files";
import { DiscussionGraphDialog } from "~/components/session/timeline/DiscussionGraphDialog";
import { Button } from "~/components/ui/button";
import { Spinner } from "~/components/ui/spinner";
import {
  WORKSPACE_MANIFEST_PATH,
  defaultDiscussionForMode,
  parseErrorLocation,
  toDiscussionConfig,
  workspaceModeScriptPath,
} from "~/lib/discussion";
import { isExternalPath } from "~/lib/paths";
import { cn } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { panes } from "~/state/panes";
import { useNode } from "~/state/store";
import { tr, trx } from "~/lib/i18n";

function matchWorkspaceModes(modes: readonly DiscussionModeInfo[], activePath: string): DiscussionModeInfo[] {
  const wsModes = modes.filter((m) => m.source === "workspace");
  if (activePath === WORKSPACE_MANIFEST_PATH) return wsModes;
  const relToConfig = activePath.startsWith(".trizano/") ? activePath.slice(".trizano/".length) : "";
  return wsModes.filter((info) => {
    if (info.mode?.script && workspaceModeScriptPath(info.mode.script) === activePath) return true;
    if (info.error !== "") {
      if (parseErrorLocation(info.error, activePath) !== null) return true;
      if (relToConfig !== "" && info.error.includes(relToConfig)) return true;
    }
    return false;
  });
}

/**
 * Compact validation and dry-run preview bar shown below the IDE breadcrumb
 * whenever editing `.trizano/discussion-modes.json` or a workspace mode's `.star` script.
 */
export function DiscussionModePreviewBar({
  nodeId,
  workspace,
  wsKey,
  path,
  initialMode,
}: {
  nodeId: string;
  workspace: Workspace;
  wsKey: string;
  path: string;
  initialMode?: string;
}) {
  const navigate = useNavigate();
  const node = useNode(nodeId);
  const agents = node?.agents ?? [];
  const agentsKey = agents.map((a) => `${a.id}:${a.unavailableReason}:${a.defaultModel}`).join("|");
  const candidate = !isExternalPath(path) && (path === WORKSPACE_MANIFEST_PATH || path.endsWith(".star"));
  const dirty = editorModels.useDirty(wsKey, path);
  const filesVersion = useVersion(wsKey);

  const [runSeq, setRunSeq] = useState(0);
  const [modesState, setModesState] = useState<{
    forPath: string;
    seq: number;
    loading: boolean;
    matched: DiscussionModeInfo[];
    error: string | null;
  }>({ forPath: "", seq: 0, loading: false, matched: [], error: null });

  const [pickedId, setPickedId] = useState(initialMode ?? "");
  const [previewState, setPreviewState] = useState<{
    graph: DiscussionGraph | undefined;
    error: string | null;
    loading: boolean;
  }>({ graph: undefined, error: null, loading: false });
  const [dialogOpen, setDialogOpen] = useState(false);

  useEffect(() => {
    if (initialMode) setPickedId(initialMode);
  }, [initialMode]);

  useEffect(() => {
    if (!candidate) return;
    return editorModels.onSaved((savedWsKey, savedPath) => {
      if (savedWsKey !== wsKey) return;
      if (savedPath === path || savedPath === WORKSPACE_MANIFEST_PATH || savedPath.endsWith(".star")) {
        setRunSeq((n) => n + 1);
      }
    });
  }, [candidate, wsKey, path]);

  useEffect(() => {
    if (!candidate) {
      setModesState({ forPath: "", seq: 0, loading: false, matched: [], error: null });
      return;
    }
    let cancelled = false;
    setModesState((prev) => ({
      forPath: path,
      seq: prev.seq,
      loading: true,
      matched: prev.forPath === path ? prev.matched : [],
      error: null,
    }));
    void nodeApi(nodeId)
      .sessions.listDiscussionModes({ workspace: workspace.name })
      .then((res) => {
        if (cancelled) return;
        const matched = matchWorkspaceModes(res.modes, path);
        setModesState((prev) => ({ forPath: path, seq: prev.seq + 1, loading: false, matched, error: null }));
      })
      .catch((err) => {
        if (cancelled) return;
        setModesState((prev) => ({
          forPath: path,
          seq: prev.seq + 1,
          loading: false,
          matched: prev.forPath === path ? prev.matched : [],
          error: ConnectError.from(err).rawMessage,
        }));
      });
    return () => {
      cancelled = true;
    };
  }, [candidate, nodeId, workspace.name, path, runSeq, filesVersion]);

  const matched = modesState.forPath === path ? modesState.matched : [];
  const activeInfo = useMemo(
    () => matched.find((m) => m.mode?.id === pickedId) ?? matched[0],
    [matched, pickedId],
  );
  const activeMode = activeInfo && activeInfo.error === "" ? activeInfo.mode : undefined;
  const activeTitle = activeInfo?.mode?.title || activeInfo?.mode?.id || tr("Mode");

  useEffect(() => {
    if (!candidate || modesState.forPath !== path || modesState.loading) return;
    if (!activeInfo) {
      setPreviewState({ graph: undefined, error: null, loading: false });
      return;
    }
    if (activeInfo.error !== "") {
      setPreviewState({ graph: undefined, error: activeInfo.error, loading: false });
      return;
    }
    if (!activeMode) {
      setPreviewState({ graph: undefined, error: null, loading: false });
      return;
    }
    let cancelled = false;
    const draft = defaultDiscussionForMode(activeMode, agents);
    setPreviewState((prev) => ({ graph: prev.graph, error: null, loading: true }));
    void nodeApi(nodeId)
      .sessions.previewDiscussion({ workspace: workspace.name, discussion: toDiscussionConfig(draft) })
      .then((res) => {
        if (cancelled) return;
        setPreviewState({ graph: res.graph!, error: null, loading: false });
      })
      .catch((err) => {
        if (cancelled) return;
        setPreviewState({ graph: undefined, error: ConnectError.from(err).rawMessage, loading: false });
      });
    return () => {
      cancelled = true;
    };
  }, [candidate, nodeId, workspace.name, path, modesState.forPath, modesState.seq, modesState.loading, activeInfo, activeMode, agentsKey]);

  if (!candidate) return null;
  const showBar =
    matched.length > 0 ||
    (path === WORKSPACE_MANIFEST_PATH && (modesState.loading || modesState.error !== null));
  if (!showBar) return null;

  const loading = modesState.loading || previewState.loading;
  const error = modesState.error ?? previewState.error;
  const graph = !error ? previewState.graph : undefined;
  const errorLoc = error ? parseErrorLocation(error, path) : null;

  const jumpToError = (loc: { line: number; column: number }) => {
    if (activeEditor.status()?.path === path) {
      activeEditor.revealPosition(loc.line, loc.column);
    } else {
      panes.showFile(wsKey, path, loc.line);
    }
  };

  return (
    <>
      <div
        className={cn(
          "@container/mode-bar flex shrink-0 flex-col gap-1 border-b px-2.5 py-1.5 text-xs",
          error
            ? "border-destructive/30 bg-error-surface text-destructive-foreground"
            : "border-divider bg-sidebar/65 text-foreground",
        )}
      >
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          {matched.length > 1 && (
            <select
              aria-label={tr("Choose preview mode")}
              value={activeInfo?.mode?.id ?? ""}
              onChange={(e) => setPickedId(e.target.value)}
              className="max-w-40 truncate rounded-md border border-border/80 bg-background/80 px-1.5 py-0.5 text-foreground text-xs outline-none focus:border-clay/50"
            >
              {matched.map((info, idx) => {
                const id = info.mode?.id ?? "";
                const label = info.mode?.title || id || tr("Item {0}", idx + 1);
                return (
                  <option key={`${id}:${idx}`} value={id}>
                    {label}
                  </option>
                );
              })}
            </select>
          )}

          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
            {loading ? (
              <>
                <Spinner className="size-3 shrink-0" />
                <span className="text-muted-foreground">{trx("Validating and test-running \"{0}\"…", activeTitle)}</span>
              </>
            ) : error ? (
              errorLoc ? (
                <button
                  type="button"
                  onClick={() => jumpToError(errorLoc)}
                  title={tr("Go to line {0}, column {1}", errorLoc.line, errorLoc.column)}
                  className="min-w-0 cursor-pointer break-words text-left underline-offset-2 hover:underline"
                >
                  ⚠ {error}
                </button>
              ) : (
                <span className="min-w-0 break-words">⚠ {error}</span>
              )
            ) : graph ? (
              <span className="inline-flex items-center gap-1 font-medium">
                <span className="text-success-foreground">✓</span>
                <span>{activeTitle}</span>
              </span>
            ) : null}

            {dirty && (
              <span className="shrink-0 rounded-full border border-amber-500/35 bg-amber-500/12 px-1.5 py-0.5 text-[10px] text-amber-700 dark:text-amber-300">{tr("Unsaved (save to refresh the preview)")}</span>
            )}
          </div>

          <div className="ms-auto flex shrink-0 flex-wrap items-center gap-1">
            <Button
              type="button"
              variant="ghost"
              size="chip"
              disabled={loading}
              onClick={() => setRunSeq((n) => n + 1)}
              className="h-6 gap-1 px-2 text-xs"
            >
              <RotateCwIcon className="size-3" />
              <span>{tr("Run again")}</span>
            </Button>
            {!loading && !error && graph && activeMode && (
              <>
                <Button
                  type="button"
                  variant="outline"
                  size="chip"
                  onClick={() => setDialogOpen(true)}
                  className="h-6 gap-1 border-clay/35 px-2 text-clay text-xs hover:bg-clay/10"
                >
                  <GitForkIcon className="size-3" />
                  <span>{tr("View flow chart")}</span>
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="chip"
                  onClick={() =>
                    void navigate({
                      to: "/",
                      search: {
                        node: nodeId,
                        workspace: workspace.name,
                        kind: "discussion",
                        mode: activeMode.id,
                      },
                    })
                  }
                  className="h-6 gap-0.5 px-2 text-xs"
                >
                  <span>{tr("Try it in a new room")}</span>
                  <ArrowUpRightIcon className="size-3" />
                </Button>
                <span className="hidden ps-1 text-[11px] text-muted-foreground @[48rem]/mode-bar:inline">{tr("Only affects new discussion rooms")}</span>
              </>
            )}
          </div>
        </div>

        {!loading && !error && graph && graph.stages.length > 0 && (
          <div className="flex flex-wrap items-center gap-x-1 gap-y-0.5 text-[11px] text-muted-foreground">
            {graph.stages.map((stage, idx) => (
              <span key={`${idx}:${stage}`} className="inline-flex items-center gap-1">
                {idx > 0 && (
                  <span aria-hidden className="text-muted-foreground/55">
                    →
                  </span>
                )}
                <span>{stage}</span>
              </span>
            ))}
          </div>
        )}
      </div>

      {graph && (
        <DiscussionGraphDialog
          open={dialogOpen}
          onOpenChange={setDialogOpen}
          graph={graph}
          title={tr("Flow preview (illustrative)")}
        />
      )}
    </>
  );
}
