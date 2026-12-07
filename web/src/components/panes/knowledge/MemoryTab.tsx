// Memory & Rules tab: lists each detected agent's native instruction, rule and
// memory files in two independent scopes (当前项目 / 全局), grouped by agent.
// Files inside the workspace use FileService.ReadFile/WriteFile; files outside
// use ReadExternalFile/WriteExternalFile, with expected_sha256 conflict handling.

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { ArrowLeftIcon, RefreshCwIcon } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";

import { AgentMemoryKind, AgentMemoryScope, type AgentMemoryFile } from "@trizano/proto/node/v1/knowledge";

import { AgentIcon } from "~/components/AgentIcon";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { Spinner } from "~/components/ui/spinner";
import { formatRelativeTime } from "~/lib/format";
import { cn } from "~/lib/utils";
import { nodeApi } from "~/rpc/client";
import { refreshAgentMemory, type MemoryEntry } from "~/state/knowledge";
import { useNode } from "~/state/store";
import { toast } from "~/state/toast";

import { displayMemoryPath, isMemoryFileInWorkspace } from "./logic";
import { ConflictBanner, HighlightText } from "./shared";
import { tr } from "~/lib/i18n";

const KIND_LABEL: Record<AgentMemoryKind, string> = {
  [AgentMemoryKind.UNSPECIFIED]: tr("Files"),
  [AgentMemoryKind.INSTRUCTIONS]: tr("Instructions"),
  [AgentMemoryKind.RULE]: tr("Rules"),
  [AgentMemoryKind.MEMORY]: tr("Auto memory"),
};

function baseNameOf(path: string): string {
  const idx = path.lastIndexOf("/");
  return idx >= 0 ? path.slice(idx + 1) : path;
}

export function MemoryTab({
  nodeId,
  workspaceName,
  workspacePath,
  memory,
  filteredFiles,
  query,
  wide,
  selectedPath,
  onSelect,
  readOnly,
}: {
  nodeId: string;
  workspaceName: string;
  workspacePath: string;
  memory: MemoryEntry;
  filteredFiles: AgentMemoryFile[];
  query: string;
  wide: boolean;
  selectedPath: string | null;
  onSelect: (path: string | null) => void;
  readOnly: boolean;
}) {
  const node = useNode(nodeId);
  const [scope, setScope] = useState<AgentMemoryScope>(AgentMemoryScope.PROJECT);

  const projectFiles = useMemo(
    () => filteredFiles.filter((f) => f.scope === AgentMemoryScope.PROJECT),
    [filteredFiles],
  );
  const globalFiles = useMemo(
    () => filteredFiles.filter((f) => f.scope === AgentMemoryScope.GLOBAL),
    [filteredFiles],
  );

  // If searching and the active scope has 0 hits while the other scope has hits, switch scopes automatically.
  useEffect(() => {
    if (!query.trim()) return;
    if (scope === AgentMemoryScope.PROJECT && projectFiles.length === 0 && globalFiles.length > 0) {
      setScope(AgentMemoryScope.GLOBAL);
    } else if (scope === AgentMemoryScope.GLOBAL && globalFiles.length === 0 && projectFiles.length > 0) {
      setScope(AgentMemoryScope.PROJECT);
    }
  }, [query, scope, projectFiles.length, globalFiles.length]);

  const activeFiles = scope === AgentMemoryScope.PROJECT ? projectFiles : globalFiles;
  const groups = useMemo(() => {
    const order: string[] = [];
    const map = new Map<string, AgentMemoryFile[]>();
    for (const f of activeFiles) {
      if (!map.has(f.agent)) {
        order.push(f.agent);
        map.set(f.agent, []);
      }
      map.get(f.agent)!.push(f);
    }
    return order.map((agent) => ({
      agent,
      title: node?.agents.find((a) => a.id === agent)?.title ?? agent[0]!.toUpperCase() + agent.slice(1),
      files: map.get(agent)!,
    }));
  }, [activeFiles, node?.agents]);

  const selected = selectedPath ? (activeFiles.find((f) => f.path === selectedPath) ?? null) : null;

  const listPane = (
    <div
      className={cn(
        "pane-scroll flex min-h-0 flex-1 flex-col overflow-y-auto px-3 pt-2.5 pb-4",
        wide ? "w-[360px] flex-none border-divider border-r" : selected ? "hidden" : "flex",
      )}
    >
      {memory.error && (
        <div className="mb-2.5 flex items-center gap-2 rounded-[10px] bg-error-surface px-2.5 py-2 text-[11.5px] text-destructive-foreground">
          <span className="min-w-0 flex-1">
            {memory.loaded
              ? tr("Couldn't refresh memory and rules ({0}); kept the last content", memory.error)
              : tr("Couldn't load memory and rules: {0}", memory.error)}
          </span>
          <Button type="button" variant="outline" size="xs" onClick={() => void refreshAgentMemory(nodeId, workspaceName)}>{tr("Retry")}</Button>
        </div>
      )}

      <div className="mb-2.5 flex items-center gap-2">
        <div className="inline-flex items-center gap-0.5 rounded-lg bg-accent p-0.5" role="tablist" aria-label={tr("Memory and rules scope")}>
          <button
            type="button"
            role="tab"
            aria-selected={scope === AgentMemoryScope.PROJECT}
            onClick={() => setScope(AgentMemoryScope.PROJECT)}
            className={cn(
              "inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-2.5 text-[11.5px] transition-colors",
              scope === AgentMemoryScope.PROJECT
                ? "bg-card font-medium text-foreground shadow-xs"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            <span>{tr("Current project")}</span>
            <span className="font-mono text-[10px] text-muted-foreground tabular-nums">{projectFiles.length}</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={scope === AgentMemoryScope.GLOBAL}
            onClick={() => setScope(AgentMemoryScope.GLOBAL)}
            className={cn(
              "inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-2.5 text-[11.5px] transition-colors",
              scope === AgentMemoryScope.GLOBAL
                ? "bg-card font-medium text-foreground shadow-xs"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            <span>{tr("Global")}</span>
            <span className="font-mono text-[10px] text-muted-foreground tabular-nums">{globalFiles.length}</span>
          </button>
        </div>
        <span className="flex-1" />
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label={tr("Refresh memory and rules")}
          title={tr("Refresh")}
          onClick={() => void refreshAgentMemory(nodeId, workspaceName)}
        >
          <RefreshCwIcon className={cn("size-3.5", memory.loading && "animate-spin")} />
        </Button>
      </div>

      {!memory.loaded && memory.loading ? (
        <div className="flex flex-1 items-center justify-center py-8">
          <Spinner />
        </div>
      ) : groups.length === 0 ? (
        <p className="py-8 text-center text-muted-foreground text-xs">
          {query.trim() ? tr("No matching memory or rule files") : tr("No agent rule or memory files detected in this scope")}
        </p>
      ) : (
        <div className="flex flex-col gap-3">
          {groups.map((g) => (
            <section key={g.agent}>
              <div className="mb-1 flex items-center gap-1.5 px-1 font-semibold text-[11px] text-muted-foreground">
                <AgentIcon agent={g.agent} className="size-3.5 shrink-0" />
                <span>{g.title}</span>
              </div>
              <div className="flex flex-col gap-1.5">
                {g.files.map((f) => {
                  const name = baseNameOf(f.path);
                  const shownPath = displayMemoryPath(f.path, workspacePath);
                  const mtime = f.exists && f.modifyTime ? formatRelativeTime(timestampDate(f.modifyTime)) : "";
                  const isSelected = selected?.path === f.path;
                  return (
                    <button
                      key={f.path}
                      type="button"
                      onClick={() => onSelect(f.path)}
                      className={cn(
                        "flex w-full cursor-pointer flex-col rounded-[10px] bg-accent px-2.5 py-2 text-left outline-none transition-colors hover:bg-selected focus-visible:ring-2 focus-visible:ring-ring",
                        isSelected && "bg-selected ring-1 ring-inset ring-border-strong",
                        !f.exists && "opacity-75",
                      )}
                    >
                      <div className="flex items-center gap-1.5">
                        <span className="truncate font-semibold text-xs text-foreground">
                          <HighlightText text={name} query={query} />
                        </span>
                        {f.kind !== AgentMemoryKind.INSTRUCTIONS && (
                          <Badge variant="outline" size="sm">
                            {KIND_LABEL[f.kind]}
                          </Badge>
                        )}
                        {!f.exists && (
                          <Badge variant="outline" size="sm">{tr("Not created")}</Badge>
                        )}
                        <span className="flex-1" />
                        <span className="shrink-0 text-[10.5px] text-muted-foreground tabular-nums">
                          {f.exists ? mtime : tr("Click to create")}
                        </span>
                      </div>
                      <div className="mt-0.5 truncate font-mono text-[10.5px] text-muted-foreground">
                        <HighlightText text={shownPath} query={query} />
                      </div>
                    </button>
                  );
                })}
              </div>
            </section>
          ))}
        </div>
      )}
    </div>
  );

  return (
    <div className="flex min-h-0 flex-1 overflow-hidden">
      {listPane}
      {selected ? (
        <MemoryEditor
          key={selected.path}
          nodeId={nodeId}
          workspaceName={workspaceName}
          workspacePath={workspacePath}
          file={selected}
          wide={wide}
          readOnly={readOnly}
          onBack={() => onSelect(null)}
        />
      ) : (
        wide && (
          <div className="flex min-h-0 flex-1 items-center justify-center text-muted-foreground text-xs">{tr("Choose a rule or memory file to view and edit")}</div>
        )
      )}
    </div>
  );
}

function MemoryEditor({
  nodeId,
  workspaceName,
  workspacePath,
  file,
  wide,
  readOnly,
  onBack,
}: {
  nodeId: string;
  workspaceName: string;
  workspacePath: string;
  file: AgentMemoryFile;
  wide: boolean;
  readOnly: boolean;
  onBack: () => void;
}) {
  const inWorkspace = isMemoryFileInWorkspace(file.path, workspacePath);
  const [loading, setLoading] = useState(file.exists);
  const [loadError, setLoadError] = useState<string>();
  const [text, setText] = useState("");
  const [savedText, setSavedText] = useState("");
  const [sha256, setSha256] = useState("");
  const [existsOnDisk, setExistsOnDisk] = useState(file.exists);
  const [saving, setSaving] = useState(false);
  const [conflict, setConflict] = useState(false);

  const dirty = text !== savedText;

  const readFile = useCallback(async () => {
    setLoading(true);
    setLoadError(undefined);
    try {
      const api = nodeApi(nodeId).files;
      if (inWorkspace) {
        const res = await api.readFile({ workspace: workspaceName, path: file.path });
        setText(res.text);
        setSavedText(res.text);
        setSha256(res.sha256);
        setExistsOnDisk(true);
      } else {
        const res = await api.readExternalFile({ path: file.path });
        setText(res.text);
        setSavedText(res.text);
        setSha256(res.sha256);
        setExistsOnDisk(true);
      }
      setConflict(false);
    } catch (err) {
      const ce = ConnectError.from(err);
      if (ce.code === Code.NotFound) {
        setText("");
        setSavedText("");
        setSha256("");
        setExistsOnDisk(false);
        setConflict(false);
      } else {
        setLoadError(ce.rawMessage);
      }
    } finally {
      setLoading(false);
    }
  }, [nodeId, workspaceName, file.path, inWorkspace]);

  useEffect(() => {
    if (file.exists) {
      void readFile();
    } else {
      setLoading(false);
      setText("");
      setSavedText("");
      setSha256("");
      setExistsOnDisk(false);
    }
  }, [file.exists, readFile]);

  const saveFile = async (overwrite = false) => {
    if (readOnly || saving) return;
    setSaving(true);
    try {
      const api = nodeApi(nodeId).files;
      let nextSha = "";
      if (inWorkspace) {
        const res = await api.writeFile({
          workspace: workspaceName,
          path: file.path,
          text,
          expectedSha256: overwrite ? "" : sha256,
          force: overwrite,
        });
        nextSha = res.sha256;
      } else {
        let expected = sha256;
        if (overwrite) {
          try {
            const cur = await api.readExternalFile({ path: file.path });
            expected = cur.sha256;
          } catch (err) {
            if (ConnectError.from(err).code === Code.NotFound) expected = "";
            else throw err;
          }
        }
        const res = await api.writeExternalFile({
          path: file.path,
          text,
          expectedSha256: expected,
        });
        nextSha = res.sha256;
      }
      setSavedText(text);
      setSha256(nextSha);
      setExistsOnDisk(true);
      setConflict(false);
      void refreshAgentMemory(nodeId, workspaceName);
      toast(tr("File saved"), undefined, { tone: "success", duration: 1800 });
    } catch (err) {
      const ce = ConnectError.from(err);
      if (ce.code === Code.FailedPrecondition) {
        setConflict(true);
      } else {
        toast(tr("Couldn't save the file"), ce.rawMessage, { tone: "error" });
      }
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col">
      <div className="flex shrink-0 items-center gap-1.5 border-divider border-b px-3 py-2">
        {!wide && (
          <Button type="button" variant="ghost" size="icon-xs" aria-label={tr("Back to memory list")} onClick={onBack}>
            <ArrowLeftIcon className="size-3.5" />
          </Button>
        )}
        <span className="truncate font-semibold text-[13px] text-foreground">{baseNameOf(file.path)}</span>
        <Badge variant="outline" size="sm">
          {file.scope === AgentMemoryScope.GLOBAL ? tr("Global") : tr("Current project")}
        </Badge>
        {dirty && (
          <Badge variant="warning" size="sm">{tr("Changed")}</Badge>
        )}
        {!existsOnDisk && !dirty && (
          <Badge variant="outline" size="sm">{tr("New")}</Badge>
        )}
        <span className="flex-1" />
        {!readOnly && (
          <Button
            type="button"
            size="xs"
            disabled={saving || (!dirty && existsOnDisk)}
            onClick={() => void saveFile(false)}
          >
            {saving ? tr("Saving…") : existsOnDisk ? tr("Save") : tr("Create and save")}
          </Button>
        )}
        {existsOnDisk && (
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={tr("Reload file")}
            title={tr("Reload from disk")}
            onClick={() => void readFile()}
          >
            <RefreshCwIcon className="size-3.5" />
          </Button>
        )}
      </div>

      <div className="flex shrink-0 items-center gap-2 border-divider border-b px-3 py-1.5 text-[11px] text-muted-foreground">
        <span className="min-w-0 flex-1 truncate font-mono" title={file.path}>
          {displayMemoryPath(file.path, workspacePath)}
        </span>
        <span className="shrink-0">
          {file.agent} · {KIND_LABEL[file.kind]}
        </span>
      </div>

      {conflict && (
        <ConflictBanner
          busy={saving}
          onReload={() => void readFile()}
          onOverwrite={() => void saveFile(true)}
        />
      )}

      {loading ? (
        <div className="flex flex-1 items-center justify-center">
          <Spinner />
        </div>
      ) : loadError ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-2 p-4 text-center text-xs">
          <p className="text-destructive-foreground">{loadError}</p>
          <Button type="button" variant="outline" size="xs" onClick={() => void readFile()}>{tr("Retry")}</Button>
        </div>
      ) : (
        <textarea
          value={text}
          readOnly={readOnly}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s") {
              e.preventDefault();
              void saveFile(false);
            }
          }}
          placeholder={existsOnDisk ? "" : tr("Type the content, then click \"Create and save\" to create this file…")}
          spellCheck={false}
          aria-label={tr("Edit {0}", baseNameOf(file.path))}
          className="pane-scroll min-h-0 flex-1 resize-none bg-transparent px-3.5 py-3 font-mono text-xs text-foreground leading-relaxed outline-none placeholder:text-muted-foreground"
        />
      )}
    </div>
  );
}
